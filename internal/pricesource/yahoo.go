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
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	defaultYahooEndpoint         = "https://query1.finance.yahoo.com/v8/finance/chart"
	defaultYahooTimeout          = 15 * time.Second
	defaultYahooMaxResponseBytes = 1 << 20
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
}

// YahooOptions configures a Yahoo Finance chart source. Endpoint, Timeout,
// and MaxResponseBytes exist for deterministic tests and local mirrors.
type YahooOptions struct {
	Symbol           string
	Endpoint         string
	Client           *http.Client
	Timeout          time.Duration
	MaxResponseBytes int64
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
		return nil, fmt.Errorf("%w: invalid Yahoo endpoint %q", ErrInvalidSource, endpoint)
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
	query := url.Values{}
	query.Set("period1", strconv.FormatInt(date.Unix(), 10))
	query.Set("period2", strconv.FormatInt(date.Add(24*time.Hour).Unix(), 10))
	query.Set("interval", "1d")
	requestURL := y.endpoint + "/" + url.PathEscape(symbol) + "?" + query.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return "", fmt.Errorf("yahoo request %s: %w", symbol, err)
	}
	resp, err := y.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("yahoo request %s: %w", symbol, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("yahoo request %s: HTTP %s", symbol, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, y.maxResponseBytes+1))
	if err != nil {
		return "", fmt.Errorf("yahoo response %s: read: %w", symbol, err)
	}
	if int64(len(body)) > y.maxResponseBytes {
		return "", fmt.Errorf("yahoo response %s: exceeds %d bytes", symbol, y.maxResponseBytes)
	}

	var payload yahooChartResponse
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return "", fmt.Errorf("%w: yahoo response %s: %v", ErrInvalidQuote, symbol, err)
	}
	if payload.Chart.Error != nil {
		message := strings.TrimSpace(payload.Chart.Error.Description)
		if message == "" {
			message = strings.TrimSpace(payload.Chart.Error.Code)
		}
		if message == "" {
			message = "unknown error"
		}
		return "", fmt.Errorf("%w: yahoo chart %s: %s", ErrNoQuote, symbol, message)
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
				return "", fmt.Errorf("%w: yahoo %s on %s has no close", ErrNoQuote, symbol, dateText)
			}
			raw := strings.TrimSpace(closes[index].String())
			if err := validateRate(raw); err != nil {
				return "", fmt.Errorf("%w: yahoo close %q: %w", ErrInvalidQuote, raw, err)
			}
			return raw, nil
		}
	}
	return "", fmt.Errorf("%w: yahoo %s on %s", ErrNoQuote, symbol, dateText)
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
