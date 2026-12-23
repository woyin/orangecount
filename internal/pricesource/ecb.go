// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultECBEndpoint      = "https://data-api.ecb.europa.eu/service/data/EXR"
	defaultECBTimeout       = 15 * time.Second
	defaultECBMaxAttempts   = 3
	defaultECBRetryDelay    = 100 * time.Millisecond
	defaultECBCacheTTL      = 6 * time.Hour
	defaultECBCacheCapacity = 256
	// defaultECBLookbackDays bounds the historical window queried when the
	// requested date falls on a weekend or ECB holiday. Ten calendar days always
	// covers a weekend plus adjacent TARGET holidays.
	defaultECBLookbackDays = 10
	// ecbMaxRetryAfter caps any honored Retry-After delay so a hostile or
	// misconfigured upstream cannot stall a lookup for an unbounded time.
	ecbMaxRetryAfter = 30 * time.Second
	ecbMaxResponse   = 1 << 20
)

// ecbCacheEntry is one cached observation for a requested (currency, date).
// observed is the real ECB reference date that supplied rate.
type ecbCacheEntry struct {
	rate     *big.Rat
	observed string
	expires  time.Time
}

// ECB retrieves daily reference rates from the ECB Data API. ECB publishes
// currencies as units of currency per EUR, so non-EUR pairs are calculated
// through EUR with exact rational arithmetic and a bounded decimal output.
//
// When the requested date is not an ECB publication day (weekend or holiday)
// the source queries a bounded historical window and uses the most recent
// observation on or before the requested date. Quote.Date always reports the
// real observation date, never the requested date.
type ECB struct {
	name         string
	endpoint     string
	client       *http.Client
	maxAttempts  int
	retryDelay   time.Duration
	lookbackDays int
	cacheTTL     time.Duration
	cacheCap     int

	now func() time.Time

	// retryWait is nil in production; tests may inject it to observe retry delays.
	retryWait func(context.Context, time.Duration) error

	cacheMu sync.Mutex
	cache   map[string]ecbCacheEntry
	order   []string
}

// ECBOptions configures an ECB source. RetryDelay, MaxAttempts, CacheTTL,
// CacheCapacity, and LookbackDays are useful for tests and local mirrors.
// Successful observations are cached for this source instance only and are
// never written to the ledger automatically.
type ECBOptions struct {
	Endpoint      string
	Client        *http.Client
	MaxAttempts   int
	RetryDelay    time.Duration
	CacheTTL      time.Duration
	CacheCapacity int
	LookbackDays  int
}

// NewECB creates an ECB source. A blank endpoint uses the official ECB API.
// The endpoint argument is injectable for deterministic tests and local mirrors.
func NewECB(name, endpoint string, client *http.Client) (*ECB, error) {
	return NewECBWithOptions(name, ECBOptions{Endpoint: endpoint, Client: client})
}

// NewECBWithOptions creates an ECB source with explicit retry and cache settings.
func NewECBWithOptions(name string, options ECBOptions) (*ECB, error) {
	normalized, err := normalizeSourceName(name)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimSpace(options.Endpoint)
	if endpoint == "" {
		endpoint = defaultECBEndpoint
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("%w: invalid ECB endpoint", ErrInvalidSource)
	}
	if options.Client == nil {
		options.Client = &http.Client{Timeout: defaultECBTimeout}
	}
	if options.MaxAttempts == 0 {
		options.MaxAttempts = defaultECBMaxAttempts
	}
	if options.MaxAttempts < 1 {
		return nil, fmt.Errorf("%w: ECB max attempts must be positive", ErrInvalidSource)
	}
	if options.RetryDelay == 0 {
		options.RetryDelay = defaultECBRetryDelay
	}
	if options.RetryDelay < 0 {
		return nil, fmt.Errorf("%w: ECB retry delay cannot be negative", ErrInvalidSource)
	}
	if options.CacheTTL == 0 {
		options.CacheTTL = defaultECBCacheTTL
	}
	if options.CacheTTL < 0 {
		return nil, fmt.Errorf("%w: ECB cache TTL cannot be negative", ErrInvalidSource)
	}
	if options.CacheCapacity == 0 {
		options.CacheCapacity = defaultECBCacheCapacity
	}
	if options.CacheCapacity < 0 {
		return nil, fmt.Errorf("%w: ECB cache capacity cannot be negative", ErrInvalidSource)
	}
	if options.LookbackDays == 0 {
		options.LookbackDays = defaultECBLookbackDays
	}
	if options.LookbackDays < 0 {
		return nil, fmt.Errorf("%w: ECB lookback days cannot be negative", ErrInvalidSource)
	}
	return &ECB{
		name:         normalized,
		endpoint:     strings.TrimRight(endpoint, "/"),
		client:       options.Client,
		maxAttempts:  options.MaxAttempts,
		retryDelay:   options.RetryDelay,
		lookbackDays: options.LookbackDays,
		cacheTTL:     options.CacheTTL,
		cacheCap:     options.CacheCapacity,
		now:          time.Now,
		cache:        make(map[string]ecbCacheEntry),
	}, nil
}

func (e *ECB) Name() string { return e.name }

func (e *ECB) Lookup(ctx context.Context, request Request) (Quote, error) {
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

	baseRate, baseDate, err := e.rateOnOrBefore(ctx, request.Base, request.Date)
	if err != nil {
		return Quote{}, err
	}
	quoteRate, quoteDate, err := e.rateOnOrBefore(ctx, request.Quote, request.Date)
	if err != nil {
		return Quote{}, err
	}

	var observed string
	switch {
	case request.Base == "EUR" && request.Quote == "EUR":
		observed = request.Date
	case request.Base == "EUR":
		observed = quoteDate
	case request.Quote == "EUR":
		observed = baseDate
	case baseDate == quoteDate:
		observed = baseDate
	default:
		// The two legs observed on different days (rare, e.g. a currency-specific
		// holiday). Align both to the latest date they share within the window.
		baseRate, quoteRate, observed, err = e.commonObservation(ctx, request.Base, request.Quote, request.Date)
		if err != nil {
			return Quote{}, err
		}
	}

	rate := new(big.Rat).Quo(quoteRate, baseRate)
	// ECB rates have substantially fewer than 12 significant decimal places.
	// The bounded representation keeps generated Beancount source readable.
	rateText := strings.TrimRight(strings.TrimRight(rate.FloatString(12), "0"), ".")
	result := Quote{Base: request.Base, Quote: request.Quote, Date: observed, Rate: rateText}
	if err := result.Validate(); err != nil {
		return Quote{}, err
	}
	return result, nil
}

// LookupRange returns one cross rate per date that both legs publish inside the
// inclusive [StartDate, EndDate] window, ascending by date. Each leg is fetched
// once for the whole window and combined with exact rational arithmetic. A
// same-currency pair is rejected because a range of identity rates carries no
// information.
func (e *ECB) LookupRange(ctx context.Context, request RangeRequest) ([]Quote, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	normalized, err := ValidateRangeRequest(request)
	if err != nil {
		return nil, err
	}
	if normalized.Base == normalized.Quote {
		return nil, fmt.Errorf("%w: ECB range lookup needs distinct base and quote currencies, got %q", ErrInvalidRequest, normalized.Base)
	}
	baseObs, err := e.rangeObservations(ctx, normalized.Base, normalized.StartDate, normalized.EndDate)
	if err != nil {
		return nil, err
	}
	quoteObs, err := e.rangeObservations(ctx, normalized.Quote, normalized.StartDate, normalized.EndDate)
	if err != nil {
		return nil, err
	}
	dates := make([]string, 0, len(baseObs)+len(quoteObs))
	switch {
	case baseObs == nil:
		for date := range quoteObs {
			dates = append(dates, date)
		}
	case quoteObs == nil:
		for date := range baseObs {
			dates = append(dates, date)
		}
	default:
		for date := range baseObs {
			if _, ok := quoteObs[date]; ok {
				dates = append(dates, date)
			}
		}
	}
	if len(dates) == 0 {
		return nil, fmt.Errorf("%w: ECB has no shared %s/%s reference rates between %s and %s", ErrNoQuote, normalized.Base, normalized.Quote, normalized.StartDate, normalized.EndDate)
	}
	sort.Strings(dates)
	quotes := make([]Quote, 0, len(dates))
	for _, date := range dates {
		baseRate := big.NewRat(1, 1)
		if baseObs != nil {
			baseRate = baseObs[date]
		}
		quoteRate := big.NewRat(1, 1)
		if quoteObs != nil {
			quoteRate = quoteObs[date]
		}
		rate := new(big.Rat).Quo(quoteRate, baseRate)
		rateText := strings.TrimRight(strings.TrimRight(rate.FloatString(12), "0"), ".")
		quote := Quote{Base: normalized.Base, Quote: normalized.Quote, Date: date, Rate: rateText}
		if err := quote.Validate(); err != nil {
			return nil, upstreamResponseError(fmt.Errorf("ECB response: %w", err))
		}
		quotes = append(quotes, quote)
	}
	return quotes, nil
}

// rangeObservations fetches the daily ECB series for currency across the whole
// window. EUR is the API's base unit, so it is reported as nil, meaning an
// identity rate on every date observed for the other leg.
func (e *ECB) rangeObservations(ctx context.Context, currency, start, end string) (map[string]*big.Rat, error) {
	if currency == "EUR" {
		return nil, nil
	}
	return e.observations(ctx, currency, start, end)
}

// rateOnOrBefore returns the rate for currency observed on the latest ECB
// publication day on or before date, together with that real observation date.
// EUR is the API's base unit and needs no lookup.
func (e *ECB) rateOnOrBefore(ctx context.Context, currency, date string) (*big.Rat, string, error) {
	if currency == "EUR" {
		return big.NewRat(1, 1), date, nil
	}
	key := currency + "\x00" + date
	if entry, ok := e.cacheGet(key); ok {
		return new(big.Rat).Set(entry.rate), entry.observed, nil
	}
	requestDate, err := time.Parse("2006-01-02", date)
	if err != nil {
		return nil, "", fmt.Errorf("%w: invalid date %q", ErrInvalidRequest, date)
	}
	start := requestDate.AddDate(0, 0, -e.lookbackDays).Format("2006-01-02")
	observations, err := e.observations(ctx, currency, start, date)
	if err != nil {
		return nil, "", err
	}
	bestDate := ""
	for obsDate := range observations {
		if obsDate <= date && obsDate > bestDate {
			bestDate = obsDate
		}
	}
	if bestDate == "" {
		return nil, "", fmt.Errorf("%w: ECB %s has no reference rate on or before %s", ErrNoQuote, currency, date)
	}
	rate := observations[bestDate]
	e.cachePut(key, ecbCacheEntry{
		rate:     new(big.Rat).Set(rate),
		observed: bestDate,
		expires:  e.now().Add(e.cacheTTL),
	})
	return rate, bestDate, nil
}

// commonObservation aligns two non-EUR legs to the latest observation date they
// share within the lookback window and returns both rates on that date.
func (e *ECB) commonObservation(ctx context.Context, base, quote, date string) (*big.Rat, *big.Rat, string, error) {
	requestDate, err := time.Parse("2006-01-02", date)
	if err != nil {
		return nil, nil, "", fmt.Errorf("%w: invalid date %q", ErrInvalidRequest, date)
	}
	start := requestDate.AddDate(0, 0, -e.lookbackDays).Format("2006-01-02")
	baseObs, err := e.observations(ctx, base, start, date)
	if err != nil {
		return nil, nil, "", err
	}
	quoteObs, err := e.observations(ctx, quote, start, date)
	if err != nil {
		return nil, nil, "", err
	}
	bestDate := ""
	for obsDate := range baseObs {
		if obsDate > date {
			continue
		}
		if _, ok := quoteObs[obsDate]; !ok {
			continue
		}
		if obsDate > bestDate {
			bestDate = obsDate
		}
	}
	if bestDate == "" {
		return nil, nil, "", fmt.Errorf("%w: ECB has no shared %s/%s reference rate on or before %s", ErrNoQuote, base, quote, date)
	}
	return baseObs[bestDate], quoteObs[bestDate], bestDate, nil
}

// observations fetches every ECB reference rate for currency within the
// inclusive [start, end] window, retrying transient failures.
func (e *ECB) observations(ctx context.Context, currency, start, end string) (map[string]*big.Rat, error) {
	endpoint := fmt.Sprintf("%s/D.%s.EUR.SP00.A", e.endpoint, url.PathEscape(currency))
	query := url.Values{}
	query.Set("startPeriod", start)
	query.Set("endPeriod", end)
	query.Set("format", "csvdata")
	requestURL := endpoint + "?" + query.Encode()

	var lastErr error
	for attempt := 1; attempt <= e.maxAttempts; attempt++ {
		if err := checkContext(ctx); err != nil {
			return nil, err
		}
		rates, retryAfter, retry, err := e.fetchObservations(ctx, requestURL, currency)
		if err == nil {
			return rates, nil
		}
		lastErr = err
		if !retry || attempt == e.maxAttempts {
			break
		}
		delay := e.backoff(attempt)
		if retryAfter > delay {
			delay = retryAfter
		}
		if delay > ecbMaxRetryAfter {
			delay = ecbMaxRetryAfter
		}
		if delay < 0 {
			delay = 0
		}
		if err := e.waitRetry(ctx, delay); err != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

func (e *ECB) waitRetry(ctx context.Context, delay time.Duration) error {
	if e.retryWait != nil {
		return e.retryWait(ctx, delay)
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

// backoff returns the bounded exponential delay before the next attempt.
func (e *ECB) backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	// Cap the shift so an oversized MaxAttempts cannot overflow the duration.
	shift := attempt - 1
	if shift > 16 {
		shift = 16
	}
	return e.retryDelay * time.Duration(1<<shift)
}

func (e *ECB) fetchObservations(ctx context.Context, requestURL, currency string) (map[string]*big.Rat, time.Duration, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, 0, false, fmt.Errorf("ECB request: %w", err)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, 0, true, upstreamRequestError(fmt.Sprintf("ECB request %s", currency), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retry := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		retryAfter := time.Duration(0)
		if retry {
			retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), e.now())
		}
		return nil, retryAfter, retry, &UpstreamHTTPError{Operation: fmt.Sprintf("ECB request %s", currency), Code: resp.StatusCode, Status: resp.Status}
	}
	rates, err := parseECBObservations(resp.Body, currency)
	if err != nil {
		return nil, 0, false, upstreamResponseError(err)
	}
	return rates, 0, false, nil
}

// parseRetryAfter interprets an HTTP Retry-After value expressed either as a
// non-negative number of seconds or as an HTTP date. It returns zero for empty,
// malformed, negative, or already-elapsed values.
func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds <= 0 {
			return 0
		}
		return time.Duration(seconds) * time.Second
	}
	if deadline, err := http.ParseTime(value); err == nil {
		delay := deadline.Sub(now)
		if delay <= 0 {
			return 0
		}
		return delay
	}
	return 0
}

func parseECBObservations(body io.Reader, currency string) (map[string]*big.Rat, error) {
	reader := csv.NewReader(io.LimitReader(body, ecbMaxResponse))
	headers, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("ECB response %s: read header: %w", currency, err)
	}
	valueIndex, dateIndex := -1, -1
	for i, header := range headers {
		switch strings.TrimSpace(header) {
		case "OBS_VALUE":
			valueIndex = i
		case "TIME_PERIOD":
			dateIndex = i
		}
	}
	if valueIndex < 0 || dateIndex < 0 {
		return nil, fmt.Errorf("ECB response %s: OBS_VALUE or TIME_PERIOD column missing", currency)
	}
	rates := make(map[string]*big.Rat)
	for {
		row, readErr := reader.Read()
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, fmt.Errorf("ECB response %s: read row: %w", currency, readErr)
		}
		if valueIndex >= len(row) || dateIndex >= len(row) {
			continue
		}
		observed := strings.TrimSpace(row[dateIndex])
		if err := validateDate(observed); err != nil {
			return nil, fmt.Errorf("ECB response %s: invalid observation date %q: %w", currency, observed, err)
		}
		raw := strings.TrimSpace(row[valueIndex])
		if err := validateRate(raw); err != nil {
			return nil, fmt.Errorf("ECB response %s: invalid rate %q on %s: %w", currency, raw, observed, err)
		}
		rate, ok := new(big.Rat).SetString(raw)
		if !ok {
			return nil, fmt.Errorf("ECB response %s: invalid rate %q on %s", currency, raw, observed)
		}
		rates[observed] = rate
	}
	return rates, nil
}

func (e *ECB) cacheGet(key string) (ecbCacheEntry, bool) {
	e.cacheMu.Lock()
	defer e.cacheMu.Unlock()
	entry, ok := e.cache[key]
	if !ok {
		return ecbCacheEntry{}, false
	}
	if !e.now().Before(entry.expires) {
		delete(e.cache, key)
		e.order = slices.DeleteFunc(e.order, func(k string) bool { return k == key })
		return ecbCacheEntry{}, false
	}
	return entry, true
}

func (e *ECB) cachePut(key string, entry ecbCacheEntry) {
	e.cacheMu.Lock()
	defer e.cacheMu.Unlock()
	if _, exists := e.cache[key]; !exists {
		if len(e.cache) >= e.cacheCap {
			e.evictLocked()
		}
		e.order = append(e.order, key)
	}
	e.cache[key] = entry
}

// evictLocked drops expired entries, then the oldest inserted entries, until
// the cache is below capacity. Callers must hold cacheMu.
func (e *ECB) evictLocked() {
	now := e.now()
	for key, entry := range e.cache {
		if !now.Before(entry.expires) {
			delete(e.cache, key)
		}
	}
	e.order = slices.DeleteFunc(e.order, func(k string) bool { _, ok := e.cache[k]; return !ok })
	for len(e.order) > 0 && len(e.cache) >= e.cacheCap {
		key := e.order[0]
		e.order = e.order[1:]
		if _, ok := e.cache[key]; ok {
			delete(e.cache, key)
		}
	}
}
