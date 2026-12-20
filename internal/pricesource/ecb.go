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
	"time"
)

const defaultECBEndpoint = "https://data-api.ecb.europa.eu/service/data/EXR"

// ECB retrieves daily reference rates from the ECB Data API. ECB publishes
// currencies as units of currency per EUR, so non-EUR pairs are calculated
// through EUR with exact rational arithmetic and a bounded decimal output.
type ECB struct {
	name     string
	endpoint string
	client   *http.Client
}

// NewECB creates an ECB source. A blank endpoint uses the official ECB API.
// The endpoint argument is injectable for deterministic tests and local mirrors.
func NewECB(name, endpoint string, client *http.Client) (*ECB, error) {
	normalized, err := normalizeSourceName(name)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(endpoint) == "" {
		endpoint = defaultECBEndpoint
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Host == "" {
		return nil, fmt.Errorf("%w: invalid ECB endpoint %q", ErrInvalidSource, endpoint)
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &ECB{name: normalized, endpoint: strings.TrimRight(endpoint, "/"), client: client}, nil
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
	endpoint := fmt.Sprintf("%s/D.%s.EUR.SP00.A", e.endpoint, url.PathEscape(currency))
	query := url.Values{}
	query.Set("startPeriod", date)
	query.Set("endPeriod", date)
	query.Set("format", "csvdata")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("ECB request: %w", err)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ECB request %s: %w", currency, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ECB request %s: HTTP %s", currency, resp.Status)
	}
	reader := csv.NewReader(io.LimitReader(resp.Body, 1<<20))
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
	if valueIndex < 0 {
		return nil, fmt.Errorf("ECB response %s: OBS_VALUE column missing", currency)
	}
	for {
		row, readErr := reader.Read()
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, fmt.Errorf("ECB response %s: read row: %w", currency, readErr)
		}
		if valueIndex >= len(row) || dateIndex >= len(row) && dateIndex >= 0 {
			continue
		}
		if dateIndex >= 0 && strings.TrimSpace(row[dateIndex]) != date {
			continue
		}
		raw := strings.TrimSpace(row[valueIndex])
		if err := validateRate(raw); err != nil {
			return nil, fmt.Errorf("ECB response %s: invalid rate %q: %w", currency, raw, err)
		}
		rate, ok := new(big.Rat).SetString(raw)
		if !ok {
			return nil, fmt.Errorf("ECB response %s: invalid rate %q", currency, raw)
		}
		return rate, nil
	}
	return nil, fmt.Errorf("ECB response %s: no quote for %s", currency, date)
}
