// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

// Package pricebatch also owns historical price backfill planning: it resolves
// routed commodities to range-capable price sources, samples the fetched
// series, drops quotes that already exist in the ledger evaluation, and
// renders one canonical directive block.
package pricebatch

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"orangecount/internal/authoring"
	"orangecount/internal/ledger"
	"orangecount/internal/pricesource"
)

// Backfill frequency and concurrency defaults.
const (
	DefaultBackfillFreq        = "weekly"
	defaultBackfillConcurrency = 4
	maxBackfillConcurrency     = 16
)

// BackfillOptions configures one historical backfill plan.
type BackfillOptions struct {
	// FromDate and ToDate bound the inclusive lookup window (YYYY-MM-DD).
	// FromDate is required; an empty ToDate means today.
	FromDate string
	ToDate   string
	// Freq is the sampling frequency: daily, weekly (default), or monthly.
	Freq string
	// Commodities restricts the plan to explicit symbols. Empty selects every
	// routed holding commodity from the evaluation as of ToDate.
	Commodities []string
	// Concurrency bounds concurrent range lookups (1..16).
	Concurrency int
	// Endpoint overrides the online price source endpoint (tests or mirrors).
	Endpoint string

	// resolveRange overrides source construction for offline tests. It reports
	// whether the constructed source supports range lookups.
	resolveRange func(pricesource.Spec) (pricesource.RangeSource, bool, error)
}

// BackfillSkip records one candidate quote that was not added to the plan.
type BackfillSkip struct {
	Base   string `json:"base"`
	Quote  string `json:"quote,omitempty"`
	Date   string `json:"date,omitempty"`
	Reason string `json:"reason"`
}

// BackfillFailure records one commodity whose range lookup failed.
type BackfillFailure struct {
	Base   string `json:"base"`
	Quote  string `json:"quote,omitempty"`
	Source string `json:"source,omitempty"`
	Error  string `json:"error"`
}

// BackfillPlan is the deterministic, reviewable result of BuildBackfillPlan.
type BackfillPlan struct {
	FromDate    string              `json:"from"`
	ToDate      string              `json:"to"`
	Freq        string              `json:"freq"`
	Commodities []string            `json:"commodities"`
	Quotes      []pricesource.Quote `json:"quotes"`
	Directive   string              `json:"directive"`
	Skipped     []BackfillSkip      `json:"skipped"`
	Failed      []BackfillFailure   `json:"failed"`
}

func backfillPriceKey(base, quote, date string) string {
	return base + "\x00" + quote + "\x00" + date
}

// BuildBackfillPlan resolves each commodity route to a range-capable price
// source, fetches [FromDate, ToDate] once per commodity, samples the series at
// opts.Freq, drops quotes already present in the evaluation, and returns the
// canonical price directive block sorted by (Date, Base, Quote).
func BuildBackfillPlan(ctx context.Context, ev ledger.Evaluation, config *pricesource.RouteConfig, opts BackfillOptions) (BackfillPlan, error) {
	if config == nil {
		return BackfillPlan{}, fmt.Errorf("%w: route config is required", pricesource.ErrInvalidRoute)
	}
	fromDate := strings.TrimSpace(opts.FromDate)
	toDate := strings.TrimSpace(opts.ToDate)
	if fromDate == "" {
		return BackfillPlan{}, fmt.Errorf("backfill from date is required")
	}
	if _, err := time.Parse("2006-01-02", fromDate); err != nil {
		return BackfillPlan{}, fmt.Errorf("invalid backfill from date %q: expected YYYY-MM-DD", fromDate)
	}
	if toDate == "" {
		toDate = time.Now().Format("2006-01-02")
	}
	if _, err := time.Parse("2006-01-02", toDate); err != nil {
		return BackfillPlan{}, fmt.Errorf("invalid backfill to date %q: expected YYYY-MM-DD", toDate)
	}
	if fromDate > toDate {
		return BackfillPlan{}, fmt.Errorf("backfill from date %s is after to date %s", fromDate, toDate)
	}
	freq := strings.ToLower(strings.TrimSpace(opts.Freq))
	if freq == "" {
		freq = DefaultBackfillFreq
	}
	switch freq {
	case pricesource.SampleDaily, pricesource.SampleWeekly, pricesource.SampleMonthly:
	default:
		return BackfillPlan{}, fmt.Errorf("%w: unsupported sample frequency %q: want daily, weekly, or monthly", pricesource.ErrInvalidRequest, opts.Freq)
	}
	concurrency := opts.Concurrency
	if concurrency <= 0 {
		concurrency = defaultBackfillConcurrency
	}
	if concurrency > maxBackfillConcurrency {
		concurrency = maxBackfillConcurrency
	}

	commodities := normalizeCommodities(opts.Commodities)
	if len(commodities) == 0 {
		commodities = Commodities(ev, toDate)
	}

	plan := BackfillPlan{
		FromDate:    fromDate,
		ToDate:      toDate,
		Freq:        freq,
		Commodities: append([]string(nil), commodities...),
		Quotes:      make([]pricesource.Quote, 0),
		Skipped:     make([]BackfillSkip, 0),
		Failed:      make([]BackfillFailure, 0),
	}

	defaultQuote := backfillDefaultQuote(ev, config)
	existing := existingPriceDates(ev)

	outcomes := make([]backfillOutcome, len(commodities))
	semaphore := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for index, commodity := range commodities {
		wg.Add(1)
		go func(index int, commodity string) {
			defer wg.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			outcomes[index] = backfillCommodity(ctx, config, opts, commodity, defaultQuote, fromDate, toDate, freq, existing)
		}(index, commodity)
	}
	wg.Wait()

	seen := make(map[string]struct{})
	quotes := make([]pricesource.Quote, 0)
	for _, result := range outcomes {
		plan.Skipped = append(plan.Skipped, result.skipped...)
		plan.Failed = append(plan.Failed, result.failed...)
		for _, quote := range result.quotes {
			key := backfillPriceKey(quote.Base, quote.Quote, quote.Date)
			if _, exists := seen[key]; exists {
				plan.Skipped = append(plan.Skipped, BackfillSkip{Base: quote.Base, Quote: quote.Quote, Date: quote.Date, Reason: "duplicate"})
				continue
			}
			seen[key] = struct{}{}
			quotes = append(quotes, quote)
		}
	}
	sort.SliceStable(quotes, func(i, j int) bool {
		if quotes[i].Date != quotes[j].Date {
			return quotes[i].Date < quotes[j].Date
		}
		if quotes[i].Base != quotes[j].Base {
			return quotes[i].Base < quotes[j].Base
		}
		return quotes[i].Quote < quotes[j].Quote
	})
	plan.Quotes = quotes
	if len(quotes) > 0 {
		entries := make([]authoring.Entry, 0, len(quotes))
		for _, quote := range quotes {
			entries = append(entries, authoring.PriceEntry(quote.Date, quote.Base, quote.Rate, quote.Quote))
		}
		directive, err := authoring.SerializeEntries(entries)
		if err != nil {
			return BackfillPlan{}, fmt.Errorf("render backfill directive: %w", err)
		}
		plan.Directive = directive
	}
	return plan, nil
}

type backfillOutcome struct {
	quotes  []pricesource.Quote
	skipped []BackfillSkip
	failed  []BackfillFailure
}

func backfillCommodity(
	ctx context.Context,
	config *pricesource.RouteConfig,
	opts BackfillOptions,
	commodity, defaultQuote, fromDate, toDate, freq string,
	existing map[string]struct{},
) (result backfillOutcome) {
	routes := matchingRoutes(config, commodity)
	if len(routes) == 0 {
		// The default quote currency is not a priced commodity; skip silently.
		if commodity != defaultQuote {
			result.skipped = append(result.skipped, BackfillSkip{Base: commodity, Quote: defaultQuote, Reason: "unrouted"})
		}
		return result
	}
	quoteCurrency := strings.TrimSpace(routes[0].Quote)
	if quoteCurrency == "" {
		quoteCurrency = defaultQuote
	}
	if quoteCurrency == "" {
		result.failed = append(result.failed, BackfillFailure{Base: commodity, Source: routes[0].Source, Error: "quote currency is required"})
		return result
	}
	if commodity == quoteCurrency {
		result.skipped = append(result.skipped, BackfillSkip{Base: commodity, Quote: quoteCurrency, Reason: "self-quote"})
		return result
	}

	var lastErr error
	lastSource := strings.TrimSpace(routes[0].Source)
	for _, route := range routes {
		if err := ctx.Err(); err != nil {
			lastErr = err
			break
		}
		lastSource = strings.TrimSpace(route.Source)
		spec := route.Spec(commodity, quoteCurrency, fromDate)
		if endpoint := strings.TrimSpace(opts.Endpoint); endpoint != "" {
			spec.Endpoint = endpoint
		}
		source, err := opts.rangeSource(spec)
		if err != nil {
			lastErr = err
			continue
		}
		quotes, err := source.LookupRange(ctx, pricesource.RangeRequest{
			Base:      commodity,
			Quote:     quoteCurrency,
			StartDate: fromDate,
			EndDate:   toDate,
		})
		if err != nil {
			lastErr = err
			continue
		}
		sampled, err := pricesource.SampleQuotes(quotes, freq)
		if err != nil {
			lastErr = err
			continue
		}
		lastErr = nil
		for _, quote := range sampled {
			if err := quote.Validate(); err != nil {
				result.failed = append(result.failed, BackfillFailure{Base: commodity, Quote: quoteCurrency, Source: lastSource, Error: err.Error()})
				continue
			}
			if _, exists := existing[backfillPriceKey(quote.Base, quote.Quote, quote.Date)]; exists {
				result.skipped = append(result.skipped, BackfillSkip{Base: quote.Base, Quote: quote.Quote, Date: quote.Date, Reason: "existing"})
				continue
			}
			result.quotes = append(result.quotes, quote)
		}
		return result
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("%w: no route produced quotes for %s", pricesource.ErrNoQuote, commodity)
	}
	result.failed = append(result.failed, BackfillFailure{Base: commodity, Quote: quoteCurrency, Source: lastSource, Error: lastErr.Error()})
	return result
}

// rangeSource builds the range-capable source for one spec. When the source
// does not implement pricesource.RangeSource the commodity cannot be backfilled
// and the caller moves on to the next matching route.
func (o BackfillOptions) rangeSource(spec pricesource.Spec) (pricesource.RangeSource, error) {
	if o.resolveRange != nil {
		source, ok, err := o.resolveRange(spec)
		if err != nil {
			return nil, err
		}
		if !ok || source == nil {
			return nil, fmt.Errorf("%w: source %q does not support range lookups", pricesource.ErrInvalidSource, spec.Kind)
		}
		return source, nil
	}
	source, _, err := spec.Source()
	if err != nil {
		return nil, err
	}
	rangeSource, ok := source.(pricesource.RangeSource)
	if !ok {
		return nil, fmt.Errorf("%w: source %q does not support range lookups", pricesource.ErrInvalidSource, spec.Kind)
	}
	return rangeSource, nil
}

// matchingRoutes returns every route whose pattern matches commodity in config
// order. The first match is the primary source; later matches act as
// fallbacks when the primary cannot serve a range lookup.
func matchingRoutes(config *pricesource.RouteConfig, commodity string) []pricesource.Route {
	target := strings.ToLower(strings.TrimSpace(commodity))
	matched := make([]pricesource.Route, 0, 1)
	for _, route := range config.Routes {
		ok, err := path.Match(strings.ToLower(strings.TrimSpace(route.Pattern)), target)
		if err != nil || !ok {
			continue
		}
		matched = append(matched, route)
	}
	return matched
}

func normalizeCommodities(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	normalized := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		normalized = append(normalized, trimmed)
	}
	sort.Strings(normalized)
	return normalized
}

func backfillDefaultQuote(ev ledger.Evaluation, config *pricesource.RouteConfig) string {
	if config != nil {
		if quote := strings.TrimSpace(config.DefaultQuote); quote != "" {
			return quote
		}
	}
	raw := strings.TrimSpace(ev.Options["operating_currency"])
	if raw == "" {
		return ""
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	if len(parts) == 0 {
		return ""
	}
	return strings.TrimSpace(parts[0])
}

func existingPriceDates(ev ledger.Evaluation) map[string]struct{} {
	existing := make(map[string]struct{})
	for base, quotes := range ev.Prices {
		for _, quote := range quotes {
			existing[backfillPriceKey(base, quote.Currency, quote.Date.Raw)] = struct{}{}
		}
	}
	return existing
}

// SortAndDedupPriceFile rewrites the price directives of one ledger file into
// a stable (date, base, quote) order, dropping duplicate directives for the
// same pair and date (the last occurrence wins). Leading comments and blank
// lines are preserved as the file header, and any non-price line is kept in
// its original order after the sorted price block.
func SortAndDedupPriceFile(content string) string {
	if content == "" {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	header := make([]string, 0)
	index := 0
	for index < len(lines) {
		trimmed := strings.TrimSpace(lines[index])
		if trimmed == "" || strings.HasPrefix(trimmed, ";") || strings.HasPrefix(trimmed, "#") {
			header = append(header, lines[index])
			index++
			continue
		}
		break
	}
	for len(header) > 0 && strings.TrimSpace(header[len(header)-1]) == "" {
		header = header[:len(header)-1]
	}

	type priceLine struct {
		date  string
		base  string
		quote string
		line  string
	}
	byKey := make(map[string]priceLine)
	others := make([]string, 0)
	for _, raw := range lines[index:] {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 5 && fields[1] == "price" {
			key := backfillPriceKey(fields[0], fields[4], fields[2])
			byKey[key] = priceLine{
				date:  fields[0],
				base:  fields[2],
				quote: fields[4],
				line:  fmt.Sprintf("%s price %s %s %s", fields[0], fields[2], fields[3], fields[4]),
			}
			continue
		}
		others = append(others, raw)
	}

	prices := make([]priceLine, 0, len(byKey))
	for _, item := range byKey {
		prices = append(prices, item)
	}
	sort.SliceStable(prices, func(i, j int) bool {
		if prices[i].date != prices[j].date {
			return prices[i].date < prices[j].date
		}
		if prices[i].base != prices[j].base {
			return prices[i].base < prices[j].base
		}
		return prices[i].quote < prices[j].quote
	})

	out := make([]string, 0, len(header)+len(prices)+len(others)+2)
	out = append(out, header...)
	if len(prices) > 0 {
		if len(out) > 0 {
			out = append(out, "")
		}
		for _, item := range prices {
			out = append(out, item.line)
		}
	}
	if len(others) > 0 {
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, others...)
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n") + "\n"
}
