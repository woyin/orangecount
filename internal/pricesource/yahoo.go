// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultYahooEndpoint         = "https://query1.finance.yahoo.com/v8/finance/chart"
	defaultYahooTimeout          = 15 * time.Second
	defaultYahooMaxResponseBytes = 1 << 20
	defaultYahooMaxAttempts      = 3
	defaultYahooRetryDelay       = 100 * time.Millisecond
	defaultYahooMaxRetryDelay    = 2 * time.Second
	defaultYahooCacheTTL         = 5 * time.Minute
	defaultYahooCacheCapacity    = 128
)

var yahooSymbolPattern = regexp.MustCompile(`\A[A-Za-z0-9^=._-]{1,64}\z`)

// Yahoo retrieves one daily close price from the public Yahoo Finance chart
// endpoint. It is an explicit online source: it never runs for offline
// sources and never rewrites ledger files.
type Yahoo struct {
	name             string
	endpoint         string
	symbol           string
	client           *http.Client
	maxResponseBytes int64
	maxAttempts      int
	retryDelay       time.Duration
	maxRetryDelay    time.Duration
	cacheTTL         time.Duration
	cacheCapacity    int
	cacheMu          sync.Mutex
	cache            map[string]*list.Element
	cacheOrder       *list.List
}

// YahooOptions configures a Yahoo Finance chart source. Endpoint, Timeout,
// MaxResponseBytes, retry, and cache settings exist for deterministic tests
// and local mirrors.
type YahooOptions struct {
	Symbol           string
	Endpoint         string
	Client           *http.Client
	Timeout          time.Duration
	MaxResponseBytes int64
	MaxAttempts      int
	RetryDelay       time.Duration
	MaxRetryDelay    time.Duration
	CacheTTL         time.Duration
	CacheCapacity    int
}

// NewYahoo creates a Yahoo Finance chart source for one symbol with default
// limits.
func NewYahoo(name, symbol, endpoint string, client *http.Client) (*Yahoo, error) {
	return NewYahooWithOptions(name, YahooOptions{Symbol: symbol, Endpoint: endpoint, Client: client})
}

// NewYahooWithOptions creates a Yahoo Finance chart source with explicit
// timeout, response-size, and optional default-symbol settings.
func NewYahooWithOptions(name string, options YahooOptions) (*Yahoo, error) {
	normalized, err := normalizeSourceName(name)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimSpace(options.Endpoint)
	if endpoint == "" {
		endpoint = defaultYahooEndpoint
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("%w: invalid Yahoo endpoint", ErrInvalidSource)
	}
	timeout := options.Timeout
	if timeout == 0 {
		timeout = defaultYahooTimeout
	}
	if timeout < 0 {
		return nil, fmt.Errorf("%w: Yahoo timeout must be positive", ErrInvalidSource)
	}
	maxResponseBytes := options.MaxResponseBytes
	if maxResponseBytes == 0 {
		maxResponseBytes = defaultYahooMaxResponseBytes
	}
	if maxResponseBytes < 0 {
		return nil, fmt.Errorf("%w: Yahoo max response bytes must be positive", ErrInvalidSource)
	}
	symbol := strings.TrimSpace(options.Symbol)
	if symbol == "" {
		return nil, fmt.Errorf("%w: Yahoo symbol is required", ErrInvalidSource)
	}
	if err := validateYahooSymbol(symbol); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSource, err)
	}
	maxAttempts := options.MaxAttempts
	if maxAttempts == 0 {
		maxAttempts = defaultYahooMaxAttempts
	}
	if maxAttempts < 1 {
		return nil, fmt.Errorf("%w: Yahoo max attempts must be positive", ErrInvalidSource)
	}
	retryDelay := options.RetryDelay
	if retryDelay == 0 {
		retryDelay = defaultYahooRetryDelay
	}
	if retryDelay < 0 {
		return nil, fmt.Errorf("%w: Yahoo retry delay cannot be negative", ErrInvalidSource)
	}
	maxRetryDelay := options.MaxRetryDelay
	if maxRetryDelay == 0 {
		maxRetryDelay = defaultYahooMaxRetryDelay
	}
	if maxRetryDelay < 0 {
		return nil, fmt.Errorf("%w: Yahoo max retry delay cannot be negative", ErrInvalidSource)
	}
	cacheTTL := options.CacheTTL
	if cacheTTL == 0 {
		cacheTTL = defaultYahooCacheTTL
	}
	if cacheTTL < 0 {
		return nil, fmt.Errorf("%w: Yahoo cache TTL cannot be negative", ErrInvalidSource)
	}
	cacheCapacity := options.CacheCapacity
	if cacheCapacity == 0 {
		cacheCapacity = defaultYahooCacheCapacity
	}
	if cacheCapacity < 1 {
		return nil, fmt.Errorf("%w: Yahoo cache capacity must be positive", ErrInvalidSource)
	}
	client := &http.Client{Timeout: timeout}
	if options.Client != nil {
		copied := *options.Client
		copied.Timeout = timeout
		client = &copied
	}
	return &Yahoo{
		name:             normalized,
		endpoint:         strings.TrimRight(endpoint, "/"),
		symbol:           symbol,
		client:           client,
		maxResponseBytes: maxResponseBytes,
		maxAttempts:      maxAttempts,
		retryDelay:       retryDelay,
		maxRetryDelay:    maxRetryDelay,
		cacheTTL:         cacheTTL,
		cacheCapacity:    cacheCapacity,
		cache:            make(map[string]*list.Element),
		cacheOrder:       list.New(),
	}, nil
}

func validateYahooSymbol(symbol string) error {
	if !yahooSymbolPattern.MatchString(symbol) {
		return fmt.Errorf("invalid Yahoo symbol %q", symbol)
	}
	return nil
}

func (y *Yahoo) Name() string { return y.name }

// Lookup returns the close price for the configured symbol on the requested
// date. Base and Quote label the resulting ledger pair; the source never
// infers currencies from response metadata.
func (y *Yahoo) Lookup(ctx context.Context, request Request) (Quote, error) {
	if err := checkContext(ctx); err != nil {
		return Quote{}, err
	}
	if err := request.Validate(); err != nil {
		return Quote{}, err
	}
	closeRaw, err := y.fetchClose(ctx, y.symbol, request.Date)
	if err != nil {
		return Quote{}, err
	}
	quote := Quote{Base: request.Base, Quote: request.Quote, Date: request.Date, Rate: closeRaw}
	if err := quote.Validate(); err != nil {
		return Quote{}, err
	}
	return quote, nil
}

func (y *Yahoo) fetchClose(ctx context.Context, symbol, dateText string) (string, error) {
	date, err := time.Parse("2006-01-02", dateText)
	if err != nil {
		return "", fmt.Errorf("%w: invalid date %q", ErrInvalidRequest, dateText)
	}
	cacheKey := symbol + "\x00" + dateText
	if cached, ok := y.cachedClose(cacheKey, time.Now()); ok {
		return cached, nil
	}
	query := url.Values{}
	query.Set("period1", strconv.FormatInt(date.Unix(), 10))
	query.Set("period2", strconv.FormatInt(date.Add(24*time.Hour).Unix(), 10))
	query.Set("interval", "1d")
	requestURL := y.endpoint + "/" + url.PathEscape(symbol) + "?" + query.Encode()

	var lastErr error
	for attempt := 1; attempt <= y.maxAttempts; attempt++ {
		if err := checkContext(ctx); err != nil {
			return "", err
		}
		result, err := y.fetchCloseOnce(ctx, symbol, requestURL, dateText)
		if err == nil {
			y.storeClose(cacheKey, result.closeRaw, time.Now())
			return result.closeRaw, nil
		}
		lastErr = err
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		if !result.retry || attempt == y.maxAttempts {
			break
		}
		delay := y.retryDelayFor(attempt, result.retryAfter, result.hasRetryAfter)
		if err := waitForYahooRetry(ctx, delay); err != nil {
			return "", err
		}
	}
	return "", lastErr
}

type yahooFetchResult struct {
	closeRaw      string
	retry         bool
	retryAfter    time.Duration
	hasRetryAfter bool
}

func (y *Yahoo) fetchCloseOnce(ctx context.Context, symbol, requestURL, dateText string) (yahooFetchResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return yahooFetchResult{}, fmt.Errorf("yahoo request %s: %w", symbol, err)
	}
	resp, err := y.client.Do(req)
	if err != nil {
		return yahooFetchResult{retry: true}, upstreamRequestError(fmt.Sprintf("yahoo request %s", symbol), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retry := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		result := yahooFetchResult{retry: retry}
		if retry {
			result.retryAfter, result.hasRetryAfter = yahooRetryAfter(resp.Header.Get("Retry-After"), time.Now(), y.maxRetryDelay)
		}
		return result, &UpstreamHTTPError{Operation: fmt.Sprintf("yahoo request %s", symbol), Code: resp.StatusCode, Status: resp.Status}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, y.maxResponseBytes+1))
	if err != nil {
		return yahooFetchResult{retry: true}, fmt.Errorf("yahoo response %s: read: %w", symbol, err)
	}
	if int64(len(body)) > y.maxResponseBytes {
		return yahooFetchResult{}, fmt.Errorf("yahoo response %s: exceeds %d bytes", symbol, y.maxResponseBytes)
	}

	var payload yahooChartResponse
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return yahooFetchResult{}, upstreamResponseError(fmt.Errorf("%w: yahoo response %s: %v", ErrInvalidQuote, symbol, err))
	}
	if payload.Chart.Error != nil {
		message := strings.TrimSpace(payload.Chart.Error.Description)
		if message == "" {
			message = strings.TrimSpace(payload.Chart.Error.Code)
		}
		if message == "" {
			message = "unknown error"
		}
		return yahooFetchResult{}, fmt.Errorf("%w: yahoo chart %s: %s", ErrNoQuote, symbol, message)
	}
	for _, result := range payload.Chart.Result {
		if len(result.Indicators.Quote) == 0 {
			continue
		}
		closes := result.Indicators.Quote[0].Close
		for index, timestamp := range result.Timestamp {
			if time.Unix(timestamp, 0).UTC().Format("2006-01-02") != dateText {
				continue
			}
			if index >= len(closes) || closes[index] == nil {
				return yahooFetchResult{}, fmt.Errorf("%w: yahoo %s on %s has no close", ErrNoQuote, symbol, dateText)
			}
			raw := strings.TrimSpace(closes[index].String())
			if err := validateRate(raw); err != nil {
				return yahooFetchResult{}, upstreamResponseError(fmt.Errorf("%w: yahoo close %q: %w", ErrInvalidQuote, raw, err))
			}
			return yahooFetchResult{closeRaw: raw}, nil
		}
	}
	return yahooFetchResult{}, fmt.Errorf("%w: yahoo %s on %s", ErrNoQuote, symbol, dateText)
}

func (y *Yahoo) retryDelayFor(attempt int, retryAfter time.Duration, hasRetryAfter bool) time.Duration {
	if hasRetryAfter {
		if retryAfter < 0 {
			retryAfter = 0
		}
		if retryAfter > y.maxRetryDelay {
			return y.maxRetryDelay
		}
		return retryAfter
	}
	delay := y.retryDelay
	for step := 1; step < attempt; step++ {
		if delay >= y.maxRetryDelay {
			return y.maxRetryDelay
		}
		delay *= 2
	}
	if delay > y.maxRetryDelay {
		return y.maxRetryDelay
	}
	if delay < 0 {
		return y.maxRetryDelay
	}
	return delay
}

func yahooRetryAfter(value string, now time.Time, max time.Duration) (time.Duration, bool) {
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

func waitForYahooRetry(ctx context.Context, delay time.Duration) error {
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

type yahooCacheEntry struct {
	key       string
	closeRaw  string
	expiresAt time.Time
}

func (y *Yahoo) cachedClose(key string, now time.Time) (string, bool) {
	y.cacheMu.Lock()
	defer y.cacheMu.Unlock()
	element, ok := y.cache[key]
	if !ok {
		return "", false
	}
	entry := element.Value.(*yahooCacheEntry)
	if !now.Before(entry.expiresAt) {
		y.cacheOrder.Remove(element)
		delete(y.cache, key)
		return "", false
	}
	y.cacheOrder.MoveToFront(element)
	return entry.closeRaw, true
}

func (y *Yahoo) storeClose(key, closeRaw string, now time.Time) {
	y.cacheMu.Lock()
	defer y.cacheMu.Unlock()
	if element, ok := y.cache[key]; ok {
		entry := element.Value.(*yahooCacheEntry)
		entry.closeRaw = closeRaw
		entry.expiresAt = now.Add(y.cacheTTL)
		y.cacheOrder.MoveToFront(element)
		return
	}
	for element := y.cacheOrder.Back(); element != nil; {
		previous := element.Prev()
		entry := element.Value.(*yahooCacheEntry)
		if !now.Before(entry.expiresAt) {
			y.cacheOrder.Remove(element)
			delete(y.cache, entry.key)
		}
		element = previous
	}
	for y.cacheOrder.Len() >= y.cacheCapacity {
		oldest := y.cacheOrder.Back()
		if oldest == nil {
			break
		}
		entry := oldest.Value.(*yahooCacheEntry)
		y.cacheOrder.Remove(oldest)
		delete(y.cache, entry.key)
	}
	entry := &yahooCacheEntry{key: key, closeRaw: closeRaw, expiresAt: now.Add(y.cacheTTL)}
	y.cache[key] = y.cacheOrder.PushFront(entry)
}

type yahooChartResponse struct {
	Chart struct {
		Result []yahooChartResult `json:"result"`
		Error  *yahooChartError   `json:"error"`
	} `json:"chart"`
}

type yahooChartResult struct {
	Timestamp  []int64 `json:"timestamp"`
	Indicators struct {
		Quote []struct {
			Close []*json.Number `json:"close"`
		} `json:"quote"`
	} `json:"indicators"`
}

type yahooChartError struct {
	Code        string `json:"code"`
	Description string `json:"description"`
}
