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
	// FallbackSource optionally names a second online source that is tried
	// automatically when the primary source fails. It is never resolved
	// implicitly: an empty value keeps the primary source alone.
	FallbackSource string `json:"fallback_source,omitempty"`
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
	source, err := s.buildSource(kind, name)
	if err != nil {
		return nil, Request{}, err
	}
	fallbackKind := strings.ToLower(strings.TrimSpace(s.FallbackSource))
	if fallbackKind == "" {
		return source, request, nil
	}
	fallback, err := s.buildFallbackSource(fallbackKind)
	if err != nil {
		return nil, Request{}, err
	}
	return &fallbackSource{primary: source, fallback: fallback, name: source.Name()}, request, nil
}

// buildSource constructs the source named by kind. It never wraps a fallback,
// so callers can build both legs without recursion.
func (s Spec) buildSource(kind, name string) (Source, error) {
	switch kind {
	case "":
		return nil, fmt.Errorf("%w: source is required (manual, fixed, csv, ecb, cfets, eastmoney, yahoo, sge, or tencent)", ErrInvalidSource)
	case "fixed":
		if name == "" {
			name = "fixed"
		}
		return NewFixed(name, strings.TrimSpace(s.Base), strings.TrimSpace(s.Quote), strings.TrimSpace(s.Rate))
	case "manual":
		if name == "" {
			name = "manual"
		}
		return NewManual(name, s.Quotes)
	case "csv":
		if name == "" {
			name = "csv"
		}
		return ParseCSV(name, strings.NewReader(s.CSV))
	case "ecb":
		if name == "" {
			name = "ecb"
		}
		return NewECB(name, s.Endpoint, nil)
	case "cfets":
		if name == "" {
			name = "cfets"
		}
		return NewCFETSWithOptions(name, CFETSOptions{Endpoint: s.Endpoint})
	case "eastmoney":
		if name == "" {
			name = "eastmoney"
		}
		return NewEastmoneyFund(name, s.Endpoint, nil)
	case "yahoo":
		if name == "" {
			name = "yahoo"
		}
		options := YahooOptions{Symbol: s.Symbol, Endpoint: s.Endpoint}
		if delay := time.Duration(yahooRetryDelayTestOverride.Load()); delay > 0 {
			options.RetryDelay = delay
		}
		return NewYahooWithOptions(name, options)
	case "sge":
		if name == "" {
			name = "sge"
		}
		return NewSGEWithOptions(name, SGEOptions{Endpoint: s.Endpoint, Product: s.Product})
	case "tencent":
		if name == "" {
			name = "tencent"
		}
		return NewTencentWithOptions(name, TencentOptions{Symbol: s.Symbol, Endpoint: s.Endpoint})
	default:
		return nil, fmt.Errorf("%w: unsupported source %q (manual, fixed, csv, ecb, cfets, eastmoney, yahoo, sge, or tencent)", ErrInvalidSource, s.Kind)
	}
}

// buildFallbackSource constructs the configured fallback source using the same
// pair, date, symbol, product, and endpoint override as the primary lookup.
func (s Spec) buildFallbackSource(kind string) (Source, error) {
	fallback := s
	fallback.Kind = kind
	fallback.Name = ""
	fallback.FallbackSource = ""
	return fallback.buildSource(kind, "")
}

// fallbackSource wraps a primary online source and a fallback source. When the
// primary Lookup or LookupRange fails, the fallback source is tried
// automatically. Name reports the primary source identity so caching and
// diagnostics attribute quotes to the configured route source.
type fallbackSource struct {
	primary  Source
	fallback Source
	name     string
}

func (f *fallbackSource) Name() string { return f.name }

func (f *fallbackSource) Lookup(ctx context.Context, request Request) (Quote, error) {
	quote, err := f.primary.Lookup(ctx, request)
	if err == nil {
		return quote, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return Quote{}, err
	}
	quote, fallbackErr := f.fallback.Lookup(ctx, request)
	if fallbackErr != nil {
		return Quote{}, fmt.Errorf("price lookup failed: primary: %w; fallback %s: %v", err, f.fallback.Name(), fallbackErr)
	}
	return quote, nil
}

func (f *fallbackSource) LookupRange(ctx context.Context, request RangeRequest) ([]Quote, error) {
	primaryRange, primaryOK := f.primary.(RangeSource)
	fallbackRange, fallbackOK := f.fallback.(RangeSource)
	if primaryOK {
		quotes, err := primaryRange.LookupRange(ctx, request)
		if err == nil {
			return quotes, nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, err
		}
		if fallbackOK {
			quotes, fallbackErr := fallbackRange.LookupRange(ctx, request)
			if fallbackErr == nil {
				return quotes, nil
			}
			return nil, fmt.Errorf("price range lookup failed: primary: %w; fallback %s: %v", err, f.fallback.Name(), fallbackErr)
		}
		return nil, err
	}
	if fallbackOK {
		return fallbackRange.LookupRange(ctx, request)
	}
	return nil, fmt.Errorf("%w: source %s does not support range lookups", ErrInvalidSource, f.name)
}

// Fetch resolves spec against an offline source and returns one quote.
func Fetch(ctx context.Context, spec Spec) (Quote, error) {
	source, request, err := spec.Source()
	if err != nil {
		return Quote{}, err
	}
	return source.Lookup(ctx, request)
}
