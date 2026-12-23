// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Sample frequencies accepted by SampleQuotes.
const (
	SampleDaily   = "daily"
	SampleWeekly  = "weekly"
	SampleMonthly = "monthly"
)

// RangeRequest asks one source for every daily observation inside the
// inclusive [StartDate, EndDate] window. Dates use the Beancount YYYY-MM-DD
// spelling.
type RangeRequest struct {
	Base      string `json:"base"`
	Quote     string `json:"quote"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

// RangeSource supplies a whole daily series for one commodity pair. Sources
// that implement it keep the single-date Source contract unchanged.
type RangeSource interface {
	LookupRange(ctx context.Context, req RangeRequest) ([]Quote, error)
}

// ValidateRangeRequest checks the currency pair and the inclusive date window
// and returns the trimmed request. StartDate must not be after EndDate.
func ValidateRangeRequest(req RangeRequest) (RangeRequest, error) {
	normalized := RangeRequest{
		Base:      strings.TrimSpace(req.Base),
		Quote:     strings.TrimSpace(req.Quote),
		StartDate: strings.TrimSpace(req.StartDate),
		EndDate:   strings.TrimSpace(req.EndDate),
	}
	if err := validateCurrency(normalized.Base); err != nil {
		return RangeRequest{}, fmt.Errorf("%w: base: %v", ErrInvalidRequest, err)
	}
	if err := validateCurrency(normalized.Quote); err != nil {
		return RangeRequest{}, fmt.Errorf("%w: quote: %v", ErrInvalidRequest, err)
	}
	if err := validateDate(normalized.StartDate); err != nil {
		return RangeRequest{}, fmt.Errorf("%w: start date: %v", ErrInvalidRequest, err)
	}
	if err := validateDate(normalized.EndDate); err != nil {
		return RangeRequest{}, fmt.Errorf("%w: end date: %v", ErrInvalidRequest, err)
	}
	// Both dates are validated YYYY-MM-DD strings, so lexical order matches
	// calendar order.
	if normalized.StartDate > normalized.EndDate {
		return RangeRequest{}, fmt.Errorf("%w: start date %s is after end date %s", ErrInvalidRequest, normalized.StartDate, normalized.EndDate)
	}
	return normalized, nil
}

// SampleQuotes reduces a daily quote series to the requested sampling
// frequency. Output is always ascending by date with duplicate dates removed
// (the first occurrence in the input wins).
//
//   - "daily" keeps every distinct trading day.
//   - "weekly" keeps the last available trading day of each ISO year-week.
//   - "monthly" keeps the last available trading day of each YYYY-MM month.
func SampleQuotes(quotes []Quote, freq string) ([]Quote, error) {
	mode := strings.ToLower(strings.TrimSpace(freq))
	if mode != SampleDaily && mode != SampleWeekly && mode != SampleMonthly {
		return nil, fmt.Errorf("%w: unsupported sample frequency %q: want %q, %q, or %q", ErrInvalidRequest, freq, SampleDaily, SampleWeekly, SampleMonthly)
	}
	trimmed := make([]Quote, 0, len(quotes))
	for index, quote := range quotes {
		date := strings.TrimSpace(quote.Date)
		if err := validateDate(date); err != nil {
			return nil, fmt.Errorf("%w: quote %d: %v", ErrInvalidQuote, index+1, err)
		}
		quote.Date = date
		trimmed = append(trimmed, quote)
	}
	sort.SliceStable(trimmed, func(i, j int) bool { return trimmed[i].Date < trimmed[j].Date })
	unique := make([]Quote, 0, len(trimmed))
	for _, quote := range trimmed {
		if len(unique) > 0 && unique[len(unique)-1].Date == quote.Date {
			continue
		}
		unique = append(unique, quote)
	}
	if mode == SampleDaily {
		return unique, nil
	}
	buckets := make(map[string]int, len(unique))
	sampled := make([]Quote, 0, len(unique))
	for _, quote := range unique {
		key, err := sampleBucketKey(quote.Date, mode)
		if err != nil {
			return nil, err
		}
		if position, ok := buckets[key]; ok {
			// Input is ascending, so the later date is the last trading day of
			// the bucket and replaces the earlier sample in place.
			sampled[position] = quote
			continue
		}
		buckets[key] = len(sampled)
		sampled = append(sampled, quote)
	}
	return sampled, nil
}

// sampleBucketKey maps a validated date to its weekly (ISO year-week) or
// monthly (YYYY-MM) bucket.
func sampleBucketKey(date, mode string) (string, error) {
	parsed, err := time.Parse("2006-01-02", date)
	if err != nil {
		return "", fmt.Errorf("%w: invalid date %q", ErrInvalidRequest, date)
	}
	if mode == SampleMonthly {
		return date[:7], nil
	}
	year, week := parsed.ISOWeek()
	return fmt.Sprintf("%04d-W%02d", year, week), nil
}
