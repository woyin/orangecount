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
	"math/big"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultCFETSEndpoint      = "https://www.chinamoney.com.cn/ags/ms/cm-u-bk-ccpr/CcprHisNew"
	defaultCFETSTimeout       = 15 * time.Second
	defaultCFETSMaxAttempts   = 3
	defaultCFETSRetryDelay    = 100 * time.Millisecond
	defaultCFETSMaxRetryDelay = 2 * time.Second
	cfetsMaxResponseBytes     = 2 << 20
	cfetsPageSize             = 50
	cfetsLookbackDays         = 10
	cfetsMaxPages             = 200
	cfetsPairColumn           = "CNY"
)

// cfetsPair maps one currency to the CFETS published column that quotes it
// against CNY, plus the number of currency units that column is expressed in.
// CFETS publishes JPY as "100JPY/CNY", so its value must be divided by exactly
// 100 to obtain CNY per JPY; a binary float would introduce drift, so the
// divisor is a *big.Rat.
type cfetsPair struct {
	column  string
	divisor *big.Rat
}

// CFETS retrieves the official China Foreign Exchange Trade System (CFETS /
// chinamoney.com.cn) RMB central parity rates. CFETS publishes each currency
// against CNY, so any cross pair is derived through CNY with exact rational
// arithmetic and a bounded decimal output.
//
// When the requested date is not a CFETS publication day (weekend or holiday)
// the source queries a bounded historical window and uses the most recent
// observation on or before the requested date. Quote.Date always reports the
// real observation date, never the requested date.
type CFETS struct {
	name             string
	endpoint         string
	client           *http.Client
	maxResponseBytes int64
	maxAttempts      int
	retryDelay       time.Duration
	maxRetryDelay    time.Duration
	lookbackDays     int

	now func() time.Time

	// retryWait is nil in production; tests may inject it to observe retry delays.
	retryWait func(context.Context, time.Duration) error
}

// CFETSOptions configures a CFETS source. Endpoint, Timeout, MaxResponseBytes,
// and the retry settings exist for deterministic tests and local mirrors.
type CFETSOptions struct {
	Endpoint         string
	Client           *http.Client
	Timeout          time.Duration
	MaxResponseBytes int64
	MaxAttempts      int
	RetryDelay       time.Duration
	MaxRetryDelay    time.Duration
	LookbackDays     int
}

// NewCFETS creates a CFETS central parity source. A blank endpoint uses the
// official chinamoney.com.cn history endpoint. The endpoint argument is
// injectable for deterministic tests and local mirrors.
func NewCFETS(name, endpoint string, client *http.Client) (*CFETS, error) {
	return NewCFETSWithOptions(name, CFETSOptions{Endpoint: endpoint, Client: client})
}

// NewCFETSWithOptions creates a CFETS source with explicit timeout,
// response-size, lookback, and retry settings.
func NewCFETSWithOptions(name string, options CFETSOptions) (*CFETS, error) {
	normalized, err := normalizeSourceName(name)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimSpace(options.Endpoint)
	if endpoint == "" {
		endpoint = defaultCFETSEndpoint
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("%w: invalid CFETS endpoint", ErrInvalidSource)
	}
	timeout := options.Timeout
	if timeout == 0 {
		timeout = defaultCFETSTimeout
	}
	if timeout < 0 {
		return nil, fmt.Errorf("%w: CFETS timeout must be positive", ErrInvalidSource)
	}
	maxResponseBytes := options.MaxResponseBytes
	if maxResponseBytes == 0 {
		maxResponseBytes = cfetsMaxResponseBytes
	}
	if maxResponseBytes < 0 {
		return nil, fmt.Errorf("%w: CFETS max response bytes must be positive", ErrInvalidSource)
	}
	maxAttempts := options.MaxAttempts
	if maxAttempts == 0 {
		maxAttempts = defaultCFETSMaxAttempts
	}
	if maxAttempts < 1 {
		return nil, fmt.Errorf("%w: CFETS max attempts must be positive", ErrInvalidSource)
	}
	retryDelay := options.RetryDelay
	if retryDelay == 0 {
		retryDelay = defaultCFETSRetryDelay
	}
	if retryDelay < 0 {
		return nil, fmt.Errorf("%w: CFETS retry delay cannot be negative", ErrInvalidSource)
	}
	maxRetryDelay := options.MaxRetryDelay
	if maxRetryDelay == 0 {
		maxRetryDelay = defaultCFETSMaxRetryDelay
	}
	if maxRetryDelay < 0 {
		return nil, fmt.Errorf("%w: CFETS max retry delay cannot be negative", ErrInvalidSource)
	}
	lookbackDays := options.LookbackDays
	if lookbackDays == 0 {
		lookbackDays = cfetsLookbackDays
	}
	if lookbackDays < 0 {
		return nil, fmt.Errorf("%w: CFETS lookback days cannot be negative", ErrInvalidSource)
	}
	client := &http.Client{Timeout: timeout}
	if options.Client != nil {
		copied := *options.Client
		copied.Timeout = timeout
		client = &copied
	}
	return &CFETS{
		name:             normalized,
		endpoint:         strings.TrimRight(endpoint, "/"),
		client:           client,
		maxResponseBytes: maxResponseBytes,
		maxAttempts:      maxAttempts,
		retryDelay:       retryDelay,
		maxRetryDelay:    maxRetryDelay,
		lookbackDays:     lookbackDays,
		now:              time.Now,
	}, nil
}

func (c *CFETS) Name() string { return c.name }

// cfetsPairForCurrency maps a currency code to its CFETS CNY column. CNY itself
// is the API's quote unit and needs no lookup, so it is reported separately.
func cfetsPairForCurrency(currency string) (cfetsPair, bool) {
	switch strings.ToUpper(strings.TrimSpace(currency)) {
	case "USD":
		return cfetsPair{column: "USD/CNY", divisor: big.NewRat(1, 1)}, true
	case "EUR":
		return cfetsPair{column: "EUR/CNY", divisor: big.NewRat(1, 1)}, true
	case "JPY":
		// CFETS publishes 100 JPY per CNY leg, so one JPY is value/100 CNY.
		return cfetsPair{column: "100JPY/CNY", divisor: big.NewRat(100, 1)}, true
	case "HKD":
		return cfetsPair{column: "HKD/CNY", divisor: big.NewRat(1, 1)}, true
	case "GBP":
		return cfetsPair{column: "GBP/CNY", divisor: big.NewRat(1, 1)}, true
	case "AUD":
		return cfetsPair{column: "AUD/CNY", divisor: big.NewRat(1, 1)}, true
	case "NZD":
		return cfetsPair{column: "NZD/CNY", divisor: big.NewRat(1, 1)}, true
	case "SGD":
		return cfetsPair{column: "SGD/CNY", divisor: big.NewRat(1, 1)}, true
	case "CHF":
		return cfetsPair{column: "CHF/CNY", divisor: big.NewRat(1, 1)}, true
	case "CAD":
		return cfetsPair{column: "CAD/CNY", divisor: big.NewRat(1, 1)}, true
	}
	return cfetsPair{}, false
}

// Lookup returns the central parity rate on the latest CFETS publication day on
// or before the requested date. Base and Quote label the resulting ledger pair;
// Quote.Date reports the real observation date, not necessarily the request.
func (c *CFETS) Lookup(ctx context.Context, request Request) (Quote, error) {
	if err := checkContext(ctx); err != nil {
		return Quote{}, err
	}
	if err := request.Validate(); err != nil {
		return Quote{}, err
	}
	if request.Base == request.Quote {
		result := Quote{Base: request.Base, Quote: request.Quote, Date: request.Date, Rate: "1"}
		if err := result.Validate(); err != nil {
			return Quote{}, err
		}
		return result, nil
	}
	requestDate, err := time.Parse("2006-01-02", request.Date)
	if err != nil {
		return Quote{}, fmt.Errorf("%w: invalid date %q", ErrInvalidRequest, request.Date)
	}
	start := requestDate.AddDate(0, 0, -c.lookbackDays).Format("2006-01-02")
	baseObs, err := c.legObservations(ctx, request.Base, start, request.Date)
	if err != nil {
		return Quote{}, err
	}
	quoteObs, err := c.legObservations(ctx, request.Quote, start, request.Date)
	if err != nil {
		return Quote{}, err
	}
	observed, ok := cfetsCommonDate(baseObs, quoteObs)
	if !ok {
		return Quote{}, fmt.Errorf("%w: CFETS has no %s/%s central parity rate on or before %s", ErrNoQuote, request.Base, request.Quote, request.Date)
	}
	baseRate := cfetsLegRate(baseObs, observed)
	quoteRate := cfetsLegRate(quoteObs, observed)
	rate := new(big.Rat).Quo(baseRate, quoteRate)
	result := Quote{Base: request.Base, Quote: request.Quote, Date: observed, Rate: formatCFETSRate(rate)}
	if err := result.Validate(); err != nil {
		return Quote{}, err
	}
	return result, nil
}

// LookupRange returns every central parity observation for the pair within the
// inclusive [StartDate, EndDate] window, ordered by observation date ascending.
// Pagination is followed until CFETS reports no further pages.
func (c *CFETS) LookupRange(ctx context.Context, request RangeRequest) ([]Quote, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	normalized, err := ValidateRangeRequest(request)
	if err != nil {
		return nil, err
	}
	base, quote := normalized.Base, normalized.Quote
	start, end := normalized.StartDate, normalized.EndDate
	if base == quote {
		return nil, nil
	}
	baseObs, err := c.legObservations(ctx, base, start, end)
	if err != nil {
		return nil, err
	}
	quoteObs, err := c.legObservations(ctx, quote, start, end)
	if err != nil {
		return nil, err
	}
	dates := cfetsRangeDates(baseObs, quoteObs)
	if len(dates) == 0 {
		return nil, nil
	}
	sort.Strings(dates)
	quotes := make([]Quote, 0, len(dates))
	for _, observed := range dates {
		baseRate := cfetsLegRate(baseObs, observed)
		quoteRate := cfetsLegRate(quoteObs, observed)
		rate := new(big.Rat).Quo(baseRate, quoteRate)
		result := Quote{Base: base, Quote: quote, Date: observed, Rate: formatCFETSRate(rate)}
		if err := result.Validate(); err != nil {
			return nil, upstreamResponseError(err)
		}
		quotes = append(quotes, result)
	}
	return quotes, nil
}

// cfetsCommonDate returns the latest date present in every non-empty leg map.
// A leg map is nil for CNY, which needs no CFETS observation and never
// constrains the observed date.
func cfetsCommonDate(baseObs, quoteObs map[string]*big.Rat) (string, bool) {
	switch {
	case baseObs == nil && quoteObs == nil:
		return "", false
	case baseObs == nil:
		return latestCFETSDate(quoteObs)
	case quoteObs == nil:
		return latestCFETSDate(baseObs)
	}
	best := ""
	for observed := range baseObs {
		if _, ok := quoteObs[observed]; !ok {
			continue
		}
		if observed > best {
			best = observed
		}
	}
	return best, best != ""
}

// cfetsRangeDates returns every date observed by all non-empty legs. A nil leg
// map is CNY, which needs no CFETS observation and never constrains the dates.
func cfetsRangeDates(baseObs, quoteObs map[string]*big.Rat) []string {
	switch {
	case baseObs == nil && quoteObs == nil:
		return nil
	case baseObs == nil:
		dates := make([]string, 0, len(quoteObs))
		for observed := range quoteObs {
			dates = append(dates, observed)
		}
		return dates
	case quoteObs == nil:
		dates := make([]string, 0, len(baseObs))
		for observed := range baseObs {
			dates = append(dates, observed)
		}
		return dates
	}
	dates := make([]string, 0, len(baseObs))
	for observed := range baseObs {
		if _, ok := quoteObs[observed]; ok {
			dates = append(dates, observed)
		}
	}
	return dates
}

func latestCFETSDate(observations map[string]*big.Rat) (string, bool) {
	best := ""
	for observed := range observations {
		if observed > best {
			best = observed
		}
	}
	return best, best != ""
}

// cfetsLegRate returns CNY per one unit of the leg currency on the observed
// date, or 1 for CNY itself.
func cfetsLegRate(observations map[string]*big.Rat, observed string) *big.Rat {
	if observations == nil {
		return big.NewRat(1, 1)
	}
	rate, ok := observations[observed]
	if !ok || rate == nil {
		return big.NewRat(1, 1)
	}
	return new(big.Rat).Set(rate)
}

// legObservations fetches CNY-per-unit rates for currency within [start, end].
// CNY returns a nil map: it is the API's quote unit and needs no request.
func (c *CFETS) legObservations(ctx context.Context, currency, start, end string) (map[string]*big.Rat, error) {
	if strings.EqualFold(strings.TrimSpace(currency), cfetsPairColumn) {
		return nil, nil
	}
	pair, ok := cfetsPairForCurrency(currency)
	if !ok {
		return nil, fmt.Errorf("%w: CFETS does not publish %s against CNY", ErrInvalidRequest, currency)
	}
	raw, err := c.pairObservations(ctx, pair, start, end)
	if err != nil {
		return nil, err
	}
	rates := make(map[string]*big.Rat, len(raw))
	for observed, value := range raw {
		rates[observed] = new(big.Rat).Quo(value, pair.divisor)
	}
	return rates, nil
}

// pairObservations fetches every CFETS observation for pair within [start, end],
// following pagination until pageTotal is exhausted.
func (c *CFETS) pairObservations(ctx context.Context, pair cfetsPair, start, end string) (map[string]*big.Rat, error) {
	rates := make(map[string]*big.Rat)
	pageTotal := 1
	for page := 1; page <= pageTotal; page++ {
		if page > cfetsMaxPages {
			return nil, fmt.Errorf("%w: CFETS pageTotal %d exceeds %d pages", ErrUpstreamResponse, pageTotal, cfetsMaxPages)
		}
		records, total, err := c.fetchPage(ctx, pair.column, start, end, page)
		if err != nil {
			return nil, err
		}
		if total > pageTotal {
			pageTotal = total
		}
		for observed, value := range records {
			if _, exists := rates[observed]; !exists {
				rates[observed] = value
			}
		}
	}
	return rates, nil
}

// fetchPage retrieves one CFETS history page, retrying transient failures.
func (c *CFETS) fetchPage(ctx context.Context, column, start, end string, page int) (map[string]*big.Rat, int, error) {
	var lastErr error
	for attempt := 1; attempt <= c.maxAttempts; attempt++ {
		if err := checkContext(ctx); err != nil {
			return nil, 0, err
		}
		records, total, retry, retryAfter, err := c.fetchPageOnce(ctx, column, start, end, page)
		if err == nil {
			return records, total, nil
		}
		lastErr = err
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, 0, ctxErr
		}
		if !retry || attempt == c.maxAttempts {
			break
		}
		delay := c.retryDelayFor(attempt, retryAfter)
		if err := c.waitRetry(ctx, delay); err != nil {
			return nil, 0, err
		}
	}
	return nil, 0, lastErr
}

func (c *CFETS) fetchPageOnce(ctx context.Context, column, start, end string, page int) (map[string]*big.Rat, int, bool, time.Duration, error) {
	query := url.Values{}
	query.Set("startDate", start)
	query.Set("endDate", end)
	query.Set("currency", column)
	query.Set("pageNum", strconv.Itoa(page))
	query.Set("pageSize", strconv.Itoa(cfetsPageSize))
	requestURL := c.endpoint + "?" + query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, 0, false, 0, upstreamRequestError(fmt.Sprintf("CFETS request %s", column), err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", "https://www.chinamoney.com.cn/chinese/bkccpr/")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, 0, true, 0, upstreamRequestError(fmt.Sprintf("CFETS request %s", column), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retry := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		retryAfter := time.Duration(0)
		if retry {
			retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), c.now())
		}
		return nil, 0, retry, retryAfter, &UpstreamHTTPError{Operation: fmt.Sprintf("CFETS request %s", column), Code: resp.StatusCode, Status: resp.Status}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, c.maxResponseBytes+1))
	if err != nil {
		return nil, 0, true, 0, fmt.Errorf("CFETS response %s: read: %w", column, err)
	}
	if int64(len(body)) > c.maxResponseBytes {
		return nil, 0, false, 0, fmt.Errorf("CFETS response %s: exceeds %d bytes", column, c.maxResponseBytes)
	}
	records, total, err := parseCFETSPage(body, column)
	if err != nil {
		return nil, 0, false, 0, upstreamResponseError(err)
	}
	return records, total, false, 0, nil
}

// cfetsPageResponse is the CFETS CcprHisNew history envelope. data.searchlist
// names the value columns in order and records[].values aligns with it.
type cfetsPageResponse struct {
	Data struct {
		SearchList []json.RawMessage `json:"searchlist"`
		PageTotal  json.RawMessage   `json:"pageTotal"`
	} `json:"data"`
	Records []struct {
		Date   json.RawMessage   `json:"date"`
		Values []json.RawMessage `json:"values"`
	} `json:"records"`
}

// parseCFETSPage extracts the pair's rate per record date plus the page total.
// Blank values (non-publication days) are skipped rather than treated as zero.
func parseCFETSPage(body []byte, column string) (map[string]*big.Rat, int, error) {
	var envelope cfetsPageResponse
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, 0, fmt.Errorf("%w: CFETS response %s: %v", ErrInvalidQuote, column, err)
	}
	pageTotal := 1
	if raw := envelope.Data.PageTotal; len(raw) > 0 {
		parsed, err := cfetsInt(raw)
		if err != nil {
			return nil, 0, fmt.Errorf("%w: CFETS response %s: pageTotal: %v", ErrInvalidQuote, column, err)
		}
		if parsed > 0 {
			pageTotal = parsed
		}
	}
	index := -1
	for position, raw := range envelope.Data.SearchList {
		value, err := cfetsScalarString(raw)
		if err != nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(value), column) {
			index = position
			break
		}
	}
	if index < 0 {
		if len(envelope.Data.SearchList) == 0 {
			index = 0
		} else if len(envelope.Data.SearchList) == 1 {
			index = 0
		} else {
			return nil, 0, fmt.Errorf("%w: CFETS response %s: searchlist has no %s column", ErrInvalidQuote, column, column)
		}
	}
	rates := make(map[string]*big.Rat)
	for row, record := range envelope.Records {
		observed, err := cfetsScalarString(record.Date)
		if err != nil {
			return nil, 0, fmt.Errorf("%w: CFETS response %s: row %d date: %v", ErrInvalidQuote, column, row+1, err)
		}
		observed = strings.TrimSpace(observed)
		if err := validateDate(observed); err != nil {
			return nil, 0, fmt.Errorf("%w: CFETS response %s: row %d: %v", ErrInvalidQuote, column, row+1, err)
		}
		if index >= len(record.Values) {
			continue
		}
		raw, err := cfetsScalarString(record.Values[index])
		if err != nil {
			return nil, 0, fmt.Errorf("%w: CFETS response %s: row %d value: %v", ErrInvalidQuote, column, row+1, err)
		}
		raw = strings.TrimSpace(raw)
		if raw == "" || raw == "-" {
			continue
		}
		if err := validateRate(raw); err != nil {
			return nil, 0, fmt.Errorf("%w: CFETS response %s: invalid rate %q on %s: %v", ErrInvalidQuote, column, raw, observed, err)
		}
		value, ok := new(big.Rat).SetString(raw)
		if !ok {
			return nil, 0, fmt.Errorf("%w: CFETS response %s: invalid rate %q on %s", ErrInvalidQuote, column, raw, observed)
		}
		rates[observed] = value
	}
	return rates, pageTotal, nil
}

func cfetsScalarString(raw json.RawMessage) (string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "", fmt.Errorf("empty value")
	}
	if trimmed[0] == '"' {
		var value string
		if err := json.Unmarshal([]byte(trimmed), &value); err != nil {
			return "", err
		}
		return value, nil
	}
	return trimmed, nil
}

func cfetsInt(raw json.RawMessage) (int, error) {
	value, err := cfetsScalarString(raw)
	if err != nil {
		return 0, err
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("invalid integer %q", value)
	}
	return parsed, nil
}

// formatCFETSRate renders rate with bounded decimal precision, dropping
// trailing zeros so generated Beancount source stays readable.
func formatCFETSRate(rate *big.Rat) string {
	text := strings.TrimRight(strings.TrimRight(rate.FloatString(12), "0"), ".")
	if text == "" || strings.HasSuffix(text, ".") || text == "-" {
		return rate.FloatString(12)
	}
	return text
}

func (c *CFETS) retryDelayFor(attempt int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		if retryAfter > c.maxRetryDelay {
			return c.maxRetryDelay
		}
		return retryAfter
	}
	delay := c.retryDelay
	for step := 1; step < attempt; step++ {
		if delay >= c.maxRetryDelay {
			return c.maxRetryDelay
		}
		delay *= 2
	}
	if delay > c.maxRetryDelay {
		return c.maxRetryDelay
	}
	if delay < 0 {
		return 0
	}
	return delay
}

func (c *CFETS) waitRetry(ctx context.Context, delay time.Duration) error {
	if c.retryWait != nil {
		return c.retryWait(ctx, delay)
	}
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
