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
	"strings"
	"sync"
	"time"
)

const defaultECBEndpoint = "https://data-api.ecb.europa.eu/service/data/EXR"

// ECB retrieves daily reference rates from the ECB Data API. ECB publishes
// currencies as units of currency per EUR, so non-EUR pairs are calculated
// through EUR with exact rational arithmetic and a bounded decimal output.
type ECB struct {
	name        string
	endpoint    string
	client      *http.Client
	maxAttempts int
	retryDelay  time.Duration
	cacheMu     sync.RWMutex
	cachedRates map[string]*big.Rat
}

// ECBOptions configures an ECB source. RetryDelay and MaxAttempts are useful
// for tests and local mirrors. Successful rates are cached for this source
// instance only and are never written to the ledger automatically.
type ECBOptions struct {
	Endpoint    string
	Client      *http.Client
	MaxAttempts int
	RetryDelay  time.Duration
}

// NewECB creates an ECB source. A blank endpoint uses the official ECB API.
// The endpoint argument is injectable for deterministic tests and local mirrors.
func NewECB(name, endpoint string, client *http.Client) (*ECB, error) {
	return NewECBWithOptions(name, ECBOptions{Endpoint: endpoint, Client: client})
}

// NewECBWithOptions creates an ECB source with explicit retry settings.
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
		return nil, fmt.Errorf("%w: invalid ECB endpoint %q", ErrInvalidSource, endpoint)
	}
	if options.Client == nil {
		options.Client = &http.Client{Timeout: 15 * time.Second}
	}
	if options.MaxAttempts == 0 {
		options.MaxAttempts = 3
	}
	if options.MaxAttempts < 1 {
		return nil, fmt.Errorf("%w: ECB max attempts must be positive", ErrInvalidSource)
	}
	if options.RetryDelay == 0 {
		options.RetryDelay = 100 * time.Millisecond
	}
	if options.RetryDelay < 0 {
		return nil, fmt.Errorf("%w: ECB retry delay cannot be negative", ErrInvalidSource)
	}
	return &ECB{
		name:        normalized,
		endpoint:    strings.TrimRight(endpoint, "/"),
		client:      options.Client,
		maxAttempts: options.MaxAttempts,
		retryDelay:  options.RetryDelay,
		cachedRates: make(map[string]*big.Rat),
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
		return Quote{Base: request.Base, Quote: request.Quote, Date: request.Date, Rate: "1"}, nil
	}
	base, err := e.ratePerEUR(ctx, request.Base, request.Date)
	if err != nil {
		return Quote{}, err
	}
	quote, err := e.ratePerEUR(ctx, request.Quote, request.Date)
	if err != nil {
		return Quote{}, err
	}
	rate := new(big.Rat).Quo(quote, base)
	// ECB rates have substantially fewer than 12 significant decimal places.
	// The bounded representation keeps generated Beancount source readable.
	rateText := strings.TrimRight(strings.TrimRight(rate.FloatString(12), "0"), ".")
	result := Quote{Base: request.Base, Quote: request.Quote, Date: request.Date, Rate: rateText}
	if err := result.Validate(); err != nil {
		return Quote{}, err
	}
	return result, nil
}

func (e *ECB) ratePerEUR(ctx context.Context, currency, date string) (*big.Rat, error) {
	if currency == "EUR" {
		return big.NewRat(1, 1), nil
	}
	key := currency + "\x00" + date
	e.cacheMu.RLock()
	cached := e.cachedRates[key]
	e.cacheMu.RUnlock()
	if cached != nil {
		return new(big.Rat).Set(cached), nil
	}

	endpoint := fmt.Sprintf("%s/D.%s.EUR.SP00.A", e.endpoint, url.PathEscape(currency))
	query := url.Values{}
	query.Set("startPeriod", date)
	query.Set("endPeriod", date)
	query.Set("format", "csvdata")
	var lastErr error
	for attempt := 1; attempt <= e.maxAttempts; attempt++ {
		rate, retry, err := e.fetchRate(ctx, endpoint+"?"+query.Encode(), currency, date)
		if err == nil {
			e.cacheMu.Lock()
			e.cachedRates[key] = new(big.Rat).Set(rate)
			e.cacheMu.Unlock()
			return rate, nil
		}
		lastErr = err
		if !retry || attempt == e.maxAttempts {
			break
		}
		delay := e.retryDelay * time.Duration(1<<(attempt-1))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return nil, lastErr
}

func (e *ECB) fetchRate(ctx context.Context, requestURL, currency, date string) (*big.Rat, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, false, fmt.Errorf("ECB request: %w", err)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, true, fmt.Errorf("ECB request %s: %w", currency, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retry := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		return nil, retry, fmt.Errorf("ECB request %s: HTTP %s", currency, resp.Status)
	}
	reader := csv.NewReader(io.LimitReader(resp.Body, 1<<20))
	headers, err := reader.Read()
	if err != nil {
		return nil, false, fmt.Errorf("ECB response %s: read header: %w", currency, err)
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
	if valueIndex < 0 {
		return nil, false, fmt.Errorf("ECB response %s: OBS_VALUE column missing", currency)
	}
	for {
		row, readErr := reader.Read()
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, false, fmt.Errorf("ECB response %s: read row: %w", currency, readErr)
		}
		if valueIndex >= len(row) || (dateIndex >= 0 && dateIndex >= len(row)) {
			continue
		}
		if dateIndex >= 0 && strings.TrimSpace(row[dateIndex]) != date {
			continue
		}
		raw := strings.TrimSpace(row[valueIndex])
		if err := validateRate(raw); err != nil {
			return nil, false, fmt.Errorf("ECB response %s: invalid rate %q: %w", currency, raw, err)
		}
		rate, ok := new(big.Rat).SetString(raw)
		if !ok {
			return nil, false, fmt.Errorf("ECB response %s: invalid rate %q", currency, raw)
		}
		return rate, false, nil
	}
	return nil, false, fmt.Errorf("ECB response %s: no quote for %s", currency, date)
}
