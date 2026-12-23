// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultTencentEndpoint         = "https://web.ifzq.gtimg.cn/appstock/app/fqkline/get"
	defaultTencentTimeout          = 15 * time.Second
	defaultTencentMaxResponseBytes = 1 << 20
	defaultTencentMaxAttempts      = 3
	defaultTencentRetryDelay       = 100 * time.Millisecond
	defaultTencentMaxRetryDelay    = 2 * time.Second
	tencentLookbackDays            = 15
	tencentDailyPageSize           = 20
)

// Tencent retrieves one daily close price from Tencent's public fqkline JSON
// endpoint. It is an explicit, experimental online source: construction and
// lookups only run when a caller requests this source, and ledger files are
// never modified.
type Tencent struct {
	name             string
	endpoint         string
	symbol           string
	client           *http.Client
	maxResponseBytes int64
	maxAttempts      int
	retryDelay       time.Duration
	maxRetryDelay    time.Duration
}

// TencentOptions configures a Tencent fqkline source. Symbol is optional: when
// blank it is derived from each lookup's Base commodity. Endpoint, Timeout,
// MaxResponseBytes, and retry settings exist for deterministic tests and local
// mirrors.
type TencentOptions struct {
	Symbol           string
	Endpoint         string
	Client           *http.Client
	Timeout          time.Duration
	MaxResponseBytes int64
	MaxAttempts      int
	RetryDelay       time.Duration
	MaxRetryDelay    time.Duration
}

// NewTencent creates a Tencent daily close source with default limits.
func NewTencent(name, endpoint string, client *http.Client) (*Tencent, error) {
	return NewTencentWithOptions(name, TencentOptions{Endpoint: endpoint, Client: client})
}

// NewTencentWithOptions creates a Tencent daily close source with explicit
// symbol, timeout, response-size, and retry settings.
func NewTencentWithOptions(name string, options TencentOptions) (*Tencent, error) {
	normalized, err := normalizeSourceName(name)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimSpace(options.Endpoint)
	if endpoint == "" {
		endpoint = defaultTencentEndpoint
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("%w: invalid Tencent endpoint", ErrInvalidSource)
	}
	timeout := options.Timeout
	if timeout == 0 {
		timeout = defaultTencentTimeout
	}
	if timeout < 0 {
		return nil, fmt.Errorf("%w: Tencent timeout must be positive", ErrInvalidSource)
	}
	maxResponseBytes := options.MaxResponseBytes
	if maxResponseBytes == 0 {
		maxResponseBytes = defaultTencentMaxResponseBytes
	}
	if maxResponseBytes < 0 {
		return nil, fmt.Errorf("%w: Tencent max response bytes must be positive", ErrInvalidSource)
	}
	symbol := strings.TrimSpace(options.Symbol)
	if symbol != "" {
		normalizedSymbol, err := normalizeTencentSymbol(symbol)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidSource, err)
		}
		symbol = normalizedSymbol
	}
	maxAttempts := options.MaxAttempts
	if maxAttempts == 0 {
		maxAttempts = defaultTencentMaxAttempts
	}
	if maxAttempts < 1 {
		return nil, fmt.Errorf("%w: Tencent max attempts must be positive", ErrInvalidSource)
	}
	retryDelay := options.RetryDelay
	if retryDelay == 0 {
		retryDelay = defaultTencentRetryDelay
	}
	if retryDelay < 0 {
		return nil, fmt.Errorf("%w: Tencent retry delay cannot be negative", ErrInvalidSource)
	}
	maxRetryDelay := options.MaxRetryDelay
	if maxRetryDelay == 0 {
		maxRetryDelay = defaultTencentMaxRetryDelay
	}
	if maxRetryDelay < 0 {
		return nil, fmt.Errorf("%w: Tencent max retry delay cannot be negative", ErrInvalidSource)
	}
	client := &http.Client{Timeout: timeout}
	if options.Client != nil {
		copied := *options.Client
		copied.Timeout = timeout
		client = &copied
	}
	return &Tencent{
		name:             normalized,
		endpoint:         strings.TrimRight(endpoint, "/"),
		symbol:           symbol,
		client:           client,
		maxResponseBytes: maxResponseBytes,
		maxAttempts:      maxAttempts,
		retryDelay:       retryDelay,
		maxRetryDelay:    maxRetryDelay,
	}, nil
}

func (t *Tencent) Name() string { return t.name }

// Lookup returns the close price on or before the requested date. Base and
// Quote label the resulting ledger pair; Quote.Date reports the real trading
// date supplied by Tencent, not necessarily the requested date.
func (t *Tencent) Lookup(ctx context.Context, request Request) (Quote, error) {
	if err := checkContext(ctx); err != nil {
		return Quote{}, err
	}
	if err := request.Validate(); err != nil {
		return Quote{}, err
	}
	symbol := t.symbol
	if symbol == "" {
		derived, err := tencentSymbolForBase(request.Base)
		if err != nil {
			return Quote{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
		}
		symbol = derived
	}
	quote, err := t.fetchQuote(ctx, symbol, request)
	if err != nil {
		return Quote{}, err
	}
	return quote, nil
}

func normalizeTencentSymbol(symbol string) (string, error) {
	trimmed := strings.TrimSpace(symbol)
	lower := strings.ToLower(trimmed)
	for _, prefix := range []string{"sh", "sz", "bj"} {
		if strings.HasPrefix(lower, prefix) && len(lower) == len(prefix)+6 && allASCIIDigits(lower[len(prefix):]) {
			return prefix + lower[len(prefix):], nil
		}
	}
	if strings.HasPrefix(lower, "hk") && len(lower) == 7 && allASCIIDigits(lower[2:]) {
		return "hk" + lower[2:], nil
	}
	return "", fmt.Errorf("invalid Tencent symbol %q", symbol)
}

func tencentSymbolForBase(base string) (string, error) {
	trimmed := strings.TrimSpace(base)
	lower := strings.ToLower(trimmed)
	for _, prefix := range []string{"sh", "sz", "bj"} {
		if strings.HasPrefix(lower, prefix) && len(lower) == len(prefix)+6 && allASCIIDigits(lower[len(prefix):]) {
			return prefix + lower[len(prefix):], nil
		}
	}
	if strings.HasPrefix(lower, "hk") && len(lower) == 7 && allASCIIDigits(lower[2:]) {
		return "hk" + lower[2:], nil
	}
	upper := strings.ToUpper(trimmed)
	if strings.HasPrefix(upper, "STOCKA_") && len(upper) == len("STOCKA_")+6 && allASCIIDigits(upper[len("STOCKA_"):]) {
		digits := upper[len("STOCKA_"):]
		switch digits[0] {
		case '5', '6':
			return "sh" + digits, nil
		case '0', '1', '2', '3':
			return "sz" + digits, nil
		case '4', '8', '9':
			return "bj" + digits, nil
		}
		return "", fmt.Errorf("base %q has unsupported STOCKA market digit", base)
	}
	if strings.HasPrefix(upper, "STOCKHK_") && len(upper) == len("STOCKHK_")+5 && allASCIIDigits(upper[len("STOCKHK_"):]) {
		return "hk" + upper[len("STOCKHK_"):], nil
	}
	if strings.HasPrefix(upper, "HK_") && len(upper) == len("HK_")+5 && allASCIIDigits(upper[len("HK_"):]) {
		return "hk" + upper[len("HK_"):], nil
	}
	return "", fmt.Errorf("base %q cannot be mapped to a Tencent symbol", base)
}

func allASCIIDigits(value string) bool {
	if value == "" {
		return false
	}
	for index := 0; index < len(value); index++ {
		if value[index] < '0' || value[index] > '9' {
			return false
		}
	}
	return true
}

func (t *Tencent) fetchQuote(ctx context.Context, symbol string, request Request) (Quote, error) {
	date, err := time.Parse("2006-01-02", request.Date)
	if err != nil {
		return Quote{}, fmt.Errorf("%w: invalid date %q", ErrInvalidRequest, request.Date)
	}
	startDate := date.AddDate(0, 0, -tencentLookbackDays).Format("2006-01-02")
	param := symbol + ",day," + startDate + "," + request.Date + "," + strconv.Itoa(tencentDailyPageSize) + ","
	query := url.Values{}
	query.Set("param", param)
	requestURL := t.endpoint + "?" + query.Encode()

	var lastErr error
	for attempt := 1; attempt <= t.maxAttempts; attempt++ {
		if err := checkContext(ctx); err != nil {
			return Quote{}, err
		}
		result, err := t.fetchQuoteOnce(ctx, symbol, requestURL, request)
		if err == nil {
			return result.quote, nil
		}
		lastErr = err
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Quote{}, ctxErr
		}
		if !result.retry || attempt == t.maxAttempts {
			break
		}
		delay := t.retryDelayFor(attempt, result.retryAfter, result.hasRetryAfter)
		if err := waitForTencentRetry(ctx, delay); err != nil {
			return Quote{}, err
		}
	}
	return Quote{}, lastErr
}

type tencentFetchResult struct {
	quote         Quote
	retry         bool
	retryAfter    time.Duration
	hasRetryAfter bool
}

func (t *Tencent) fetchQuoteOnce(ctx context.Context, symbol, requestURL string, request Request) (tencentFetchResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return tencentFetchResult{}, upstreamRequestError(fmt.Sprintf("tencent request %s", symbol), err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return tencentFetchResult{retry: true}, upstreamRequestError(fmt.Sprintf("tencent request %s", symbol), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retry := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		result := tencentFetchResult{retry: retry}
		if retry {
			result.retryAfter, result.hasRetryAfter = tencentRetryAfter(resp.Header.Get("Retry-After"), time.Now(), t.maxRetryDelay)
		}
		return result, &UpstreamHTTPError{Operation: fmt.Sprintf("tencent request %s", symbol), Code: resp.StatusCode, Status: resp.Status}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, t.maxResponseBytes+1))
	if err != nil {
		return tencentFetchResult{retry: true}, fmt.Errorf("tencent response %s: read: %w", symbol, err)
	}
	if int64(len(body)) > t.maxResponseBytes {
		return tencentFetchResult{}, fmt.Errorf("tencent response %s: exceeds %d bytes", symbol, t.maxResponseBytes)
	}
	quote, err := parseTencentQuote(body, symbol, request)
	if err != nil {
		return tencentFetchResult{}, err
	}
	return tencentFetchResult{quote: quote}, nil
}

func parseTencentQuote(body []byte, symbol string, request Request) (Quote, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return Quote{}, upstreamResponseError(fmt.Errorf("%w: tencent response %s: %v", ErrInvalidQuote, symbol, err))
	}
	dataRaw, ok := envelope["data"]
	if !ok || isJSONNull(dataRaw) {
		return Quote{}, fmt.Errorf("%w: tencent returned no data for %s", ErrNoQuote, symbol)
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(dataRaw, &data); err != nil {
		return Quote{}, upstreamResponseError(fmt.Errorf("%w: tencent response %s: decode data: %v", ErrInvalidQuote, symbol, err))
	}
	symbolRaw, ok := data[symbol]
	if !ok || isJSONNull(symbolRaw) {
		return Quote{}, fmt.Errorf("%w: tencent returned no data for %s", ErrNoQuote, symbol)
	}
	var series struct {
		Day []json.RawMessage `json:"day"`
	}
	if err := json.Unmarshal(symbolRaw, &series); err != nil {
		return Quote{}, upstreamResponseError(fmt.Errorf("%w: tencent response %s: decode series: %v", ErrInvalidQuote, symbol, err))
	}
	if len(series.Day) == 0 {
		return Quote{}, fmt.Errorf("%w: tencent returned no daily rows for %s", ErrNoQuote, symbol)
	}
	bestDate, bestCloseRaw := "", ""
	for index, rowRaw := range series.Day {
		var row []json.RawMessage
		if err := json.Unmarshal(rowRaw, &row); err != nil || len(row) < 6 {
			return Quote{}, upstreamResponseError(fmt.Errorf("%w: tencent response %s: invalid row %d", ErrInvalidQuote, symbol, index+1))
		}
		date, err := tencentJSONString(row[0])
		if err != nil {
			return Quote{}, upstreamResponseError(fmt.Errorf("%w: tencent response %s: row %d date: %v", ErrInvalidQuote, symbol, index+1, err))
		}
		if err := validateDate(date); err != nil {
			return Quote{}, upstreamResponseError(fmt.Errorf("%w: tencent response %s: row %d: %v", ErrInvalidQuote, symbol, index+1, err))
		}
		if date > request.Date {
			continue
		}
		if date > bestDate {
			closeRaw, err := tencentJSONString(row[2])
			if err != nil {
				return Quote{}, upstreamResponseError(fmt.Errorf("%w: tencent response %s: row %d close: %v", ErrInvalidQuote, symbol, index+1, err))
			}
			bestDate = date
			bestCloseRaw = closeRaw
		}
	}
	if bestDate == "" {
		return Quote{}, fmt.Errorf("%w: tencent %s has no quote on or before %s", ErrNoQuote, symbol, request.Date)
	}
	if err := validateRate(bestCloseRaw); err != nil {
		return Quote{}, upstreamResponseError(fmt.Errorf("%w: tencent response %s: invalid close %q on %s: %v", ErrInvalidQuote, symbol, bestCloseRaw, bestDate, err))
	}
	quote := Quote{Base: request.Base, Quote: request.Quote, Date: bestDate, Rate: bestCloseRaw}
	if err := quote.Validate(); err != nil {
		return Quote{}, upstreamResponseError(fmt.Errorf("tencent response %s: %w", symbol, err))
	}
	return quote, nil
}

func isJSONNull(raw json.RawMessage) bool {
	return strings.TrimSpace(string(raw)) == "null"
}

func tencentJSONString(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", fmt.Errorf("empty value")
	}
	if trimmed[0] == '"' {
		var value string
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return "", err
		}
		return value, nil
	}
	return string(trimmed), nil
}

func (t *Tencent) retryDelayFor(attempt int, retryAfter time.Duration, hasRetryAfter bool) time.Duration {
	if hasRetryAfter {
		if retryAfter < 0 {
			retryAfter = 0
		}
		if retryAfter > t.maxRetryDelay {
			return t.maxRetryDelay
		}
		return retryAfter
	}
	delay := t.retryDelay
	for step := 1; step < attempt; step++ {
		if delay >= t.maxRetryDelay {
			return t.maxRetryDelay
		}
		delay *= 2
	}
	if delay > t.maxRetryDelay {
		return t.maxRetryDelay
	}
	if delay < 0 {
		return t.maxRetryDelay
	}
	return delay
}

func tencentRetryAfter(value string, now time.Time, max time.Duration) (time.Duration, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0, false
	}
	if seconds, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		if seconds < 0 {
			return 0, false
		}
		if seconds > int64(max/time.Second) {
			return max, true
		}
		delay := time.Duration(seconds) * time.Second
		if delay > max {
			return max, true
		}
		return delay, true
	}
	if parsed, err := http.ParseTime(trimmed); err == nil {
		delay := parsed.Sub(now)
		if delay < 0 {
			delay = 0
		}
		if delay > max {
			return max, true
		}
		return delay, true
	}
	return 0, false
}

// Range lookups page the same fqkline endpoint in bounded calendar windows so a
// single upstream request never asks for a multi-year history.
const (
	tencentRangeMaxChunkDays = 600
	tencentRangePageSize     = 640
)

// LookupRange returns every daily close price inside the inclusive
// [StartDate, EndDate] window, ascending by date. The window is split into
// chunks of at most tencentRangeMaxChunkDays calendar days.
func (t *Tencent) LookupRange(ctx context.Context, request RangeRequest) ([]Quote, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	normalized, err := ValidateRangeRequest(request)
	if err != nil {
		return nil, err
	}
	symbol := t.symbol
	if symbol == "" {
		derived, err := tencentSymbolForBase(normalized.Base)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
		}
		symbol = derived
	}
	start, err := time.Parse("2006-01-02", normalized.StartDate)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid date %q", ErrInvalidRequest, normalized.StartDate)
	}
	end, err := time.Parse("2006-01-02", normalized.EndDate)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid date %q", ErrInvalidRequest, normalized.EndDate)
	}
	closes := make(map[string]string)
	for chunkStart := start; !chunkStart.After(end); {
		chunkEnd := chunkStart.AddDate(0, 0, tencentRangeMaxChunkDays-1)
		if chunkEnd.After(end) {
			chunkEnd = end
		}
		rows, err := t.fetchRangeChunk(ctx, symbol, chunkStart.Format("2006-01-02"), chunkEnd.Format("2006-01-02"))
		if err != nil {
			return nil, err
		}
		for date, closeRaw := range rows {
			if date < normalized.StartDate || date > normalized.EndDate {
				continue
			}
			closes[date] = closeRaw
		}
		chunkStart = chunkEnd.AddDate(0, 0, 1)
	}
	if len(closes) == 0 {
		return nil, fmt.Errorf("%w: tencent %s has no daily rows between %s and %s", ErrNoQuote, symbol, normalized.StartDate, normalized.EndDate)
	}
	dates := make([]string, 0, len(closes))
	for date := range closes {
		dates = append(dates, date)
	}
	sort.Strings(dates)
	quotes := make([]Quote, 0, len(dates))
	for _, date := range dates {
		quote := Quote{Base: normalized.Base, Quote: normalized.Quote, Date: date, Rate: closes[date]}
		if err := quote.Validate(); err != nil {
			return nil, upstreamResponseError(fmt.Errorf("tencent response %s: %w", symbol, err))
		}
		quotes = append(quotes, quote)
	}
	return quotes, nil
}

// fetchRangeChunk retrieves one bounded window, retrying transient failures.
func (t *Tencent) fetchRangeChunk(ctx context.Context, symbol, start, end string) (map[string]string, error) {
	param := symbol + ",day," + start + "," + end + "," + strconv.Itoa(tencentRangePageSize) + ","
	query := url.Values{}
	query.Set("param", param)
	requestURL := t.endpoint + "?" + query.Encode()

	var lastErr error
	for attempt := 1; attempt <= t.maxAttempts; attempt++ {
		if err := checkContext(ctx); err != nil {
			return nil, err
		}
		rows, result, err := t.fetchRangeChunkOnce(ctx, symbol, requestURL)
		if err == nil {
			return rows, nil
		}
		lastErr = err
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if !result.retry || attempt == t.maxAttempts {
			break
		}
		delay := t.retryDelayFor(attempt, result.retryAfter, result.hasRetryAfter)
		if err := waitForTencentRetry(ctx, delay); err != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

func (t *Tencent) fetchRangeChunkOnce(ctx context.Context, symbol, requestURL string) (map[string]string, tencentFetchResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, tencentFetchResult{}, upstreamRequestError(fmt.Sprintf("tencent request %s", symbol), err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, tencentFetchResult{retry: true}, upstreamRequestError(fmt.Sprintf("tencent request %s", symbol), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retry := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		result := tencentFetchResult{retry: retry}
		if retry {
			result.retryAfter, result.hasRetryAfter = tencentRetryAfter(resp.Header.Get("Retry-After"), time.Now(), t.maxRetryDelay)
		}
		return nil, result, &UpstreamHTTPError{Operation: fmt.Sprintf("tencent request %s", symbol), Code: resp.StatusCode, Status: resp.Status}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, t.maxResponseBytes+1))
	if err != nil {
		return nil, tencentFetchResult{retry: true}, fmt.Errorf("tencent response %s: read: %w", symbol, err)
	}
	if int64(len(body)) > t.maxResponseBytes {
		return nil, tencentFetchResult{}, fmt.Errorf("tencent response %s: exceeds %d bytes", symbol, t.maxResponseBytes)
	}
	rows, err := parseTencentRangeRows(body, symbol)
	if err != nil {
		return nil, tencentFetchResult{}, err
	}
	return rows, tencentFetchResult{}, nil
}

// parseTencentRangeRows decodes every daily row of one chunk into a date to
// close-price map. A chunk without data for the symbol yields an empty map so
// the caller can continue with the remaining chunks.
func parseTencentRangeRows(body []byte, symbol string) (map[string]string, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, upstreamResponseError(fmt.Errorf("%w: tencent response %s: %v", ErrInvalidQuote, symbol, err))
	}
	dataRaw, ok := envelope["data"]
	if !ok || isJSONNull(dataRaw) {
		return map[string]string{}, nil
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(dataRaw, &data); err != nil {
		return nil, upstreamResponseError(fmt.Errorf("%w: tencent response %s: decode data: %v", ErrInvalidQuote, symbol, err))
	}
	symbolRaw, ok := data[symbol]
	if !ok || isJSONNull(symbolRaw) {
		return map[string]string{}, nil
	}
	var series struct {
		Day    []json.RawMessage `json:"day"`
		QFQDay []json.RawMessage `json:"qfqday"`
	}
	if err := json.Unmarshal(symbolRaw, &series); err != nil {
		return nil, upstreamResponseError(fmt.Errorf("%w: tencent response %s: decode series: %v", ErrInvalidQuote, symbol, err))
	}
	rawRows := series.Day
	if len(rawRows) == 0 {
		rawRows = series.QFQDay
	}
	rows := make(map[string]string, len(rawRows))
	for index, rowRaw := range rawRows {
		var row []json.RawMessage
		if err := json.Unmarshal(rowRaw, &row); err != nil || len(row) < 6 {
			return nil, upstreamResponseError(fmt.Errorf("%w: tencent response %s: invalid row %d", ErrInvalidQuote, symbol, index+1))
		}
		date, err := tencentJSONString(row[0])
		if err != nil {
			return nil, upstreamResponseError(fmt.Errorf("%w: tencent response %s: row %d date: %v", ErrInvalidQuote, symbol, index+1, err))
		}
		if err := validateDate(date); err != nil {
			return nil, upstreamResponseError(fmt.Errorf("%w: tencent response %s: row %d: %v", ErrInvalidQuote, symbol, index+1, err))
		}
		closeRaw, err := tencentJSONString(row[2])
		if err != nil {
			return nil, upstreamResponseError(fmt.Errorf("%w: tencent response %s: row %d close: %v", ErrInvalidQuote, symbol, index+1, err))
		}
		if err := validateRate(closeRaw); err != nil {
			return nil, upstreamResponseError(fmt.Errorf("%w: tencent response %s: invalid close %q on %s: %v", ErrInvalidQuote, symbol, closeRaw, date, err))
		}
		rows[date] = closeRaw
	}
	return rows, nil
}

func waitForTencentRetry(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return checkContext(ctx)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
