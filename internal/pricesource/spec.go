// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

var yahooRetryDelayTestOverride atomic.Int64

// SetYahooRetryDelayForTest overrides the retry delay used when Spec.Source
// builds a Yahoo source. The returned function restores the production default.
func SetYahooRetryDelayForTest(delay time.Duration) (restore func()) {
	previous := yahooRetryDelayTestOverride.Swap(int64(delay))
	return func() { yahooRetryDelayTestOverride.Store(previous) }
}

// Spec describes one price source lookup for CLI and web callers. Network
// sources are still explicit and are never resolved implicitly.
type Spec struct {
	Kind     string  `json:"source"`
	Name     string  `json:"name,omitempty"`
	Symbol   string  `json:"symbol,omitempty"`
	Product  string  `json:"product,omitempty"`
	Base     string  `json:"base"`
	Quote    string  `json:"quote"`
	Date     string  `json:"date"`
	Rate     string  `json:"rate,omitempty"`
	Quotes   []Quote `json:"quotes,omitempty"`
	CSV      string  `json:"csv,omitempty"`
	Endpoint string  `json:"endpoint,omitempty"`
}

// Source builds the configured price source and its lookup request.
func (s Spec) Source() (Source, Request, error) {
	request := Request{
		Base:  strings.TrimSpace(s.Base),
		Quote: strings.TrimSpace(s.Quote),
		Date:  strings.TrimSpace(s.Date),
	}
	kind := strings.ToLower(strings.TrimSpace(s.Kind))
	name := strings.TrimSpace(s.Name)
	switch kind {
	case "":
		return nil, Request{}, fmt.Errorf("%w: source is required (manual, fixed, csv, ecb, eastmoney, yahoo, sge, or tencent)", ErrInvalidSource)
	case "fixed":
		if name == "" {
			name = "fixed"
		}
		source, err := NewFixed(name, request.Base, request.Quote, strings.TrimSpace(s.Rate))
		return source, request, err
	case "manual":
		if name == "" {
			name = "manual"
		}
		source, err := NewManual(name, s.Quotes)
		return source, request, err
	case "csv":
		if name == "" {
			name = "csv"
		}
		source, err := ParseCSV(name, strings.NewReader(s.CSV))
		return source, request, err
	case "ecb":
		if name == "" {
			name = "ecb"
		}
		source, err := NewECB(name, s.Endpoint, nil)
		return source, request, err
	case "eastmoney":
		if name == "" {
			name = "eastmoney"
		}
		source, err := NewEastmoneyFund(name, s.Endpoint, nil)
		return source, request, err
	case "yahoo":
		if name == "" {
			name = "yahoo"
		}
		options := YahooOptions{Symbol: s.Symbol, Endpoint: s.Endpoint}
		if delay := time.Duration(yahooRetryDelayTestOverride.Load()); delay > 0 {
			options.RetryDelay = delay
		}
		source, err := NewYahooWithOptions(name, options)
		return source, request, err
	case "sge":
		if name == "" {
			name = "sge"
		}
		source, err := NewSGEWithOptions(name, SGEOptions{Endpoint: s.Endpoint, Product: s.Product})
		return source, request, err
	case "tencent":
		if name == "" {
			name = "tencent"
		}
		source, err := NewTencentWithOptions(name, TencentOptions{Symbol: s.Symbol, Endpoint: s.Endpoint})
		return source, request, err
	default:
		return nil, Request{}, fmt.Errorf("%w: unsupported source %q (manual, fixed, csv, ecb, eastmoney, yahoo, sge, or tencent)", ErrInvalidSource, s.Kind)
	}
}

// Fetch resolves spec against an offline source and returns one quote.
func Fetch(ctx context.Context, spec Spec) (Quote, error) {
	source, request, err := spec.Source()
	if err != nil {
		return Quote{}, err
	}
	return source.Lookup(ctx, request)
}
