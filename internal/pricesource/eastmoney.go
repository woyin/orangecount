// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultEastmoneyEndpoint = "https://api.fund.eastmoney.com/f10/lsjz"
	eastmoneyReferer         = "https://fundf10.eastmoney.com/"
	eastmoneyPageSize        = 20
)

var eastmoneyFundPattern = regexp.MustCompile(`\AFUND_([0-9]{6})\z`)

// EastmoneyFund retrieves historical unit NAV (DWJZ) for a Chinese fund from
// Eastmoney's undocumented fund history JSON endpoint. It is an explicit,
// experimental online source: it is never selected by default and performs no
// network access unless a caller constructs or requests this source.
type EastmoneyFund struct {
	name        string
	endpoint    string
	client      *http.Client
	maxAttempts int
	retryDelay  time.Duration
	cacheMu     sync.RWMutex
	cached      map[string]Quote
}

// EastmoneyOptions configures an Eastmoney fund NAV source. Endpoint and
// Client are injectable for deterministic tests and local mirrors.
type EastmoneyOptions struct {
	Endpoint    string
	Client      *http.Client
	MaxAttempts int
	RetryDelay  time.Duration
}

// NewEastmoneyFund creates an Eastmoney fund NAV source. A blank endpoint uses
// the Eastmoney F10 fund history API. The endpoint is configurable for tests
// or local mirrors.
func NewEastmoneyFund(name, endpoint string, client *http.Client) (*EastmoneyFund, error) {
	return NewEastmoneyFundWithOptions(name, EastmoneyOptions{Endpoint: endpoint, Client: client})
}

// NewEastmoneyFundWithOptions creates an Eastmoney fund NAV source with
// explicit retry settings.
func NewEastmoneyFundWithOptions(name string, options EastmoneyOptions) (*EastmoneyFund, error) {
	normalized, err := normalizeSourceName(name)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimSpace(options.Endpoint)
	if endpoint == "" {
		endpoint = defaultEastmoneyEndpoint
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("%w: invalid eastmoney endpoint", ErrInvalidSource)
	}
	if options.Client == nil {
		options.Client = &http.Client{Timeout: 15 * time.Second}
	}
	if options.MaxAttempts == 0 {
		options.MaxAttempts = 3
	}
	if options.MaxAttempts < 1 {
		return nil, fmt.Errorf("%w: eastmoney max attempts must be positive", ErrInvalidSource)
	}
	if options.RetryDelay == 0 {
		options.RetryDelay = 100 * time.Millisecond
	}
	if options.RetryDelay < 0 {
		return nil, fmt.Errorf("%w: eastmoney retry delay cannot be negative", ErrInvalidSource)
	}
	return &EastmoneyFund{
		name:        normalized,
		endpoint:    strings.TrimRight(endpoint, "/"),
		client:      options.Client,
		maxAttempts: options.MaxAttempts,
		retryDelay:  options.RetryDelay,
		cached:      make(map[string]Quote),
	}, nil
}

func (e *EastmoneyFund) Name() string { return e.name }

// Lookup returns the latest unit NAV on or before the requested date for a
// FUND_XXXXXX commodity quoted in CNY.
func (e *EastmoneyFund) Lookup(ctx context.Context, request Request) (Quote, error) {
	if err := checkContext(ctx); err != nil {
		return Quote{}, err
	}
	if err := request.Validate(); err != nil {
		return Quote{}, err
	}
	if request.Quote != "CNY" {
		return Quote{}, fmt.Errorf("%w: eastmoney fund NAV quote must be CNY, got %q", ErrInvalidRequest, request.Quote)
	}
	code, err := eastmoneyFundCode(request.Base)
	if err != nil {
		return Quote{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	key := request.Base + "\x00" + request.Quote + "\x00" + request.Date
	e.cacheMu.RLock()
	cached, ok := e.cached[key]
	e.cacheMu.RUnlock()
	if ok {
		return cached, nil
	}
	quote, err := e.lookup(ctx, code, request)
	if err != nil {
		return Quote{}, err
	}
	e.cacheMu.Lock()
	e.cached[key] = quote
	e.cacheMu.Unlock()
	return quote, nil
}

func eastmoneyFundCode(base string) (string, error) {
	match := eastmoneyFundPattern.FindStringSubmatch(base)
	if match == nil {
		return "", fmt.Errorf("base %q must use the FUND_XXXXXX commodity form (for example FUND_110022)", base)
	}
	return match[1], nil
}

func (e *EastmoneyFund) lookup(ctx context.Context, code string, request Request) (Quote, error) {
	query := url.Values{}
	query.Set("fundCode", code)
	query.Set("pageIndex", "1")
	query.Set("pageSize", strconv.Itoa(eastmoneyPageSize))
	query.Set("startDate", "")
	query.Set("endDate", request.Date)
	requestURL := e.endpoint + "?" + query.Encode()

	var lastErr error
	for attempt := 1; attempt <= e.maxAttempts; attempt++ {
		quote, retry, err := e.fetchQuote(ctx, requestURL, code, request)
		if err == nil {
			return quote, nil
		}
		lastErr = err
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Quote{}, ctxErr
		}
		if !retry || attempt == e.maxAttempts {
			break
		}
		delay := e.retryDelay * time.Duration(1<<(attempt-1))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return Quote{}, ctx.Err()
		case <-timer.C:
		}
	}
	return Quote{}, lastErr
}

func (e *EastmoneyFund) fetchQuote(ctx context.Context, requestURL, code string, request Request) (Quote, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return Quote{}, false, fmt.Errorf("eastmoney request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", eastmoneyReferer)
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; OrangeCount)")
	resp, err := e.client.Do(req)
	if err != nil {
		return Quote{}, true, upstreamRequestError(fmt.Sprintf("eastmoney request %s", code), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retry := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		return Quote{}, retry, &UpstreamHTTPError{Operation: fmt.Sprintf("eastmoney request %s", code), Code: resp.StatusCode, Status: resp.Status}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return Quote{}, true, fmt.Errorf("eastmoney response %s: read body: %w", code, err)
	}
	quote, err := parseEastmoneyQuote(body, code, request)
	return quote, false, err
}

type eastmoneyPayload struct {
	Data    json.RawMessage `json:"Data"`
	ErrCode int             `json:"ErrCode"`
	ErrMsg  *string         `json:"ErrMsg"`
}

type eastmoneyData struct {
	LSJZList   []eastmoneyNAV `json:"LSJZList"`
	FundType   string         `json:"FundType"`
	SYType     *string        `json:"SYType"`
	TotalCount int            `json:"TotalCount"`
}

type eastmoneyNAV struct {
	FSRQ string `json:"FSRQ"`
	DWJZ string `json:"DWJZ"`
}

// Range lookups reuse the same F10 history endpoint with an explicit date
// window and automatic paging.
const (
	eastmoneyRangePageSize = 200
	eastmoneyRangeMaxPages = 100
)

// LookupRange returns every unit NAV (DWJZ) inside the inclusive
// [StartDate, EndDate] window for a FUND_XXXXXX commodity quoted in CNY,
// ascending by date. Pages are requested until the window is exhausted.
func (e *EastmoneyFund) LookupRange(ctx context.Context, request RangeRequest) ([]Quote, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	normalized, err := ValidateRangeRequest(request)
	if err != nil {
		return nil, err
	}
	if normalized.Quote != "CNY" {
		return nil, fmt.Errorf("%w: eastmoney fund NAV quote must be CNY, got %q", ErrInvalidRequest, normalized.Quote)
	}
	code, err := eastmoneyFundCode(normalized.Base)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	navs := make(map[string]string)
	for page := 1; page <= eastmoneyRangeMaxPages; page++ {
		rows, total, err := e.fetchRangePage(ctx, code, normalized, page)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			break
		}
		reachedStart := false
		for _, row := range rows {
			date := strings.TrimSpace(row.FSRQ)
			if date == "" {
				continue
			}
			if err := validateDate(date); err != nil {
				return nil, upstreamResponseError(fmt.Errorf("eastmoney response %s: %v", code, err))
			}
			// Rows are returned newest first, so the first row before the
			// window means no later page can add anything.
			if date < normalized.StartDate {
				reachedStart = true
				continue
			}
			if date > normalized.EndDate {
				continue
			}
			navs[date] = strings.TrimSpace(row.DWJZ)
		}
		if reachedStart || len(rows) < eastmoneyRangePageSize {
			break
		}
		if total > 0 && page*eastmoneyRangePageSize >= total {
			break
		}
	}
	if len(navs) == 0 {
		return nil, fmt.Errorf("%w: eastmoney fund %s has no NAV between %s and %s", ErrNoQuote, code, normalized.StartDate, normalized.EndDate)
	}
	dates := make([]string, 0, len(navs))
	for date := range navs {
		dates = append(dates, date)
	}
	sort.Strings(dates)
	quotes := make([]Quote, 0, len(dates))
	for _, date := range dates {
		if err := validateRate(navs[date]); err != nil {
			return nil, upstreamResponseError(fmt.Errorf("eastmoney response %s: invalid DWJZ %q on %s: %w", code, navs[date], date, err))
		}
		quote := Quote{Base: normalized.Base, Quote: normalized.Quote, Date: date, Rate: navs[date]}
		if err := quote.Validate(); err != nil {
			return nil, upstreamResponseError(fmt.Errorf("eastmoney response %s: %w", code, err))
		}
		quotes = append(quotes, quote)
	}
	return quotes, nil
}

// fetchRangePage retrieves one page of the windowed history, retrying
// transient failures.
func (e *EastmoneyFund) fetchRangePage(ctx context.Context, code string, request RangeRequest, page int) ([]eastmoneyNAV, int, error) {
	query := url.Values{}
	query.Set("fundCode", code)
	query.Set("pageIndex", strconv.Itoa(page))
	query.Set("pageSize", strconv.Itoa(eastmoneyRangePageSize))
	query.Set("startDate", request.StartDate)
	query.Set("endDate", request.EndDate)
	requestURL := e.endpoint + "?" + query.Encode()

	var lastErr error
	for attempt := 1; attempt <= e.maxAttempts; attempt++ {
		if err := checkContext(ctx); err != nil {
			return nil, 0, err
		}
		rows, total, retry, err := e.fetchRangePageOnce(ctx, requestURL, code)
		if err == nil {
			return rows, total, nil
		}
		lastErr = err
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, 0, ctxErr
		}
		if !retry || attempt == e.maxAttempts {
			break
		}
		delay := e.retryDelay * time.Duration(1<<(attempt-1))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, 0, ctx.Err()
		case <-timer.C:
		}
	}
	return nil, 0, lastErr
}

func (e *EastmoneyFund) fetchRangePageOnce(ctx context.Context, requestURL, code string) ([]eastmoneyNAV, int, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, 0, false, fmt.Errorf("eastmoney request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", eastmoneyReferer)
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; OrangeCount)")
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, 0, true, upstreamRequestError(fmt.Sprintf("eastmoney request %s", code), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retry := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		return nil, 0, retry, &UpstreamHTTPError{Operation: fmt.Sprintf("eastmoney request %s", code), Code: resp.StatusCode, Status: resp.Status}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, 0, true, fmt.Errorf("eastmoney response %s: read body: %w", code, err)
	}
	rows, total, err := parseEastmoneyRangePage(body, code)
	return rows, total, false, err
}

// parseEastmoneyRangePage decodes one LSJZ page, rejecting payloads that carry
// no unit NAV (money-market funds) exactly like the single-date parser.
func parseEastmoneyRangePage(body []byte, code string) ([]eastmoneyNAV, int, error) {
	var payload eastmoneyPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, 0, upstreamResponseError(fmt.Errorf("eastmoney response %s: decode JSON: %w", code, err))
	}
	if payload.ErrCode != 0 {
		message := ""
		if payload.ErrMsg != nil {
			message = strings.TrimSpace(*payload.ErrMsg)
		}
		return nil, 0, fmt.Errorf("eastmoney response %s: ErrCode %d %s", code, payload.ErrCode, message)
	}
	rawData := strings.TrimSpace(string(payload.Data))
	if rawData == "" || rawData == "null" {
		return nil, 0, fmt.Errorf("%w: eastmoney returned no data for fund %s", ErrNoQuote, code)
	}
	if !strings.HasPrefix(rawData, "{") {
		return nil, 0, upstreamResponseError(fmt.Errorf("eastmoney response %s: unexpected Data payload", code))
	}
	var data eastmoneyData
	if err := json.Unmarshal(payload.Data, &data); err != nil {
		return nil, 0, upstreamResponseError(fmt.Errorf("eastmoney response %s: decode Data: %w", code, err))
	}
	if data.FundType == "005" || (data.SYType != nil && strings.TrimSpace(*data.SYType) != "") {
		return nil, 0, fmt.Errorf("%w: eastmoney fund %s is a money-market/income-display fund without unit NAV", ErrNoQuote, code)
	}
	return data.LSJZList, data.TotalCount, nil
}

func parseEastmoneyQuote(body []byte, code string, request Request) (Quote, error) {
	var payload eastmoneyPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return Quote{}, upstreamResponseError(fmt.Errorf("eastmoney response %s: decode JSON: %w", code, err))
	}
	if payload.ErrCode != 0 {
		message := ""
		if payload.ErrMsg != nil {
			message = strings.TrimSpace(*payload.ErrMsg)
		}
		return Quote{}, fmt.Errorf("eastmoney response %s: ErrCode %d %s", code, payload.ErrCode, message)
	}
	rawData := strings.TrimSpace(string(payload.Data))
	if rawData == "" || rawData == "null" {
		return Quote{}, fmt.Errorf("%w: eastmoney returned no data for fund %s", ErrNoQuote, code)
	}
	if !strings.HasPrefix(rawData, "{") {
		return Quote{}, upstreamResponseError(fmt.Errorf("eastmoney response %s: unexpected Data payload", code))
	}
	var data eastmoneyData
	if err := json.Unmarshal(payload.Data, &data); err != nil {
		return Quote{}, upstreamResponseError(fmt.Errorf("eastmoney response %s: decode Data: %w", code, err))
	}
	if data.FundType == "005" || (data.SYType != nil && strings.TrimSpace(*data.SYType) != "") {
		return Quote{}, fmt.Errorf("%w: eastmoney fund %s is a money-market/income-display fund without unit NAV", ErrNoQuote, code)
	}
	bestDate, bestRaw := "", ""
	for index, row := range data.LSJZList {
		navDate := strings.TrimSpace(row.FSRQ)
		if navDate == "" {
			continue
		}
		if err := validateDate(navDate); err != nil {
			return Quote{}, upstreamResponseError(fmt.Errorf("eastmoney response %s: row %d: %w", code, index+1, err))
		}
		if navDate > request.Date {
			continue
		}
		if navDate > bestDate {
			bestDate = navDate
			bestRaw = strings.TrimSpace(row.DWJZ)
		}
	}
	if bestDate == "" {
		return Quote{}, fmt.Errorf("%w: eastmoney fund %s has no NAV on or before %s", ErrNoQuote, code, request.Date)
	}
	if err := validateRate(bestRaw); err != nil {
		return Quote{}, upstreamResponseError(fmt.Errorf("eastmoney response %s: invalid DWJZ %q on %s: %w", code, bestRaw, bestDate, err))
	}
	quote := Quote{Base: request.Base, Quote: request.Quote, Date: bestDate, Rate: bestRaw}
	if err := quote.Validate(); err != nil {
		return Quote{}, upstreamResponseError(fmt.Errorf("eastmoney response %s: %w", code, err))
	}
	return quote, nil
}
