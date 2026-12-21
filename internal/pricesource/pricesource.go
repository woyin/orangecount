// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

// Package pricesource defines offline price quote sources and their registry.
// It performs no network access and never rewrites ledger files.
package pricesource

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	ErrInvalidSource   = errors.New("invalid price source")
	ErrInvalidRequest  = errors.New("invalid price request")
	ErrInvalidQuote    = errors.New("invalid price quote")
	ErrInvalidDecimal  = errors.New("invalid decimal")
	ErrInvalidRate     = errors.New("invalid price rate")
	ErrNoQuote         = errors.New("no price quote available")
	ErrSourceNotFound  = errors.New("price source not found")
	ErrDuplicateSource = errors.New("price source already registered")
)

// ErrUpstreamResponse marks a malformed or unparseable response from an online
// price provider. Web callers map it to 502 even when the parse failure also
// wraps a request-shaped sentinel such as ErrInvalidQuote or ErrInvalidRate.
var ErrUpstreamResponse = errors.New("invalid upstream price response")

var (
	decimalPattern  = regexp.MustCompile(`\A-?[0-9]+(?:\.[0-9]+)?\z`)
	currencyPattern = regexp.MustCompile(`\A[A-Z][A-Z0-9'._-]{0,23}\z`)
	datePattern     = regexp.MustCompile(`\A[0-9]{4}-[0-9]{2}-[0-9]{2}\z`)
)

// Request asks one source for the rate converting Base into Quote on Date.
// Date uses the Beancount YYYY-MM-DD spelling.
type Request struct {
	Base  string `json:"base"`
	Quote string `json:"quote"`
	Date  string `json:"date"`
}

// Quote is one dated exchange rate. Rate is a strict, positive base-10
// decimal string so callers never acquire binary floating-point drift.
type Quote struct {
	Base  string `json:"base"`
	Quote string `json:"quote"`
	Date  string `json:"date"`
	Rate  string `json:"rate"`
}

// UpstreamHTTPError records a non-2xx HTTP response from an online price
// provider. Keeping the status typed lets Web callers map rate limiting
// deterministically instead of scanning free-form error text that may include
// upstream-controlled strings.
type UpstreamHTTPError struct {
	Operation string
	Code      int
	Status    string
}

func (e *UpstreamHTTPError) Error() string {
	status := strings.TrimSpace(e.Status)
	if status == "" {
		status = fmt.Sprintf("%d", e.Code)
	}
	return fmt.Sprintf("%s: HTTP %s", e.Operation, status)
}

// Source supplies offline price quotes by configured name.
type Source interface {
	Name() string
	Lookup(context.Context, Request) (Quote, error)
}

// ValidateDecimal accepts only plain base-10 decimal strings: an optional
// minus sign, ASCII digits, and an optional fractional part with digits on
// both sides. Exponents, fractions, grouping commas, spaces, NaN, and Inf are
// rejected.
func ValidateDecimal(raw string) error {
	if !decimalPattern.MatchString(raw) {
		return fmt.Errorf("%w: %q", ErrInvalidDecimal, raw)
	}
	return nil
}

func validateRate(raw string) error {
	if err := ValidateDecimal(raw); err != nil {
		return fmt.Errorf("%w: %q", ErrInvalidRate, raw)
	}
	value, ok := new(big.Rat).SetString(raw)
	if !ok || value.Sign() <= 0 {
		return fmt.Errorf("%w: %q must be positive", ErrInvalidRate, raw)
	}
	return nil
}

func validateCurrency(value string) error {
	if !currencyPattern.MatchString(value) {
		return fmt.Errorf("invalid currency %q", value)
	}
	return nil
}

func validateDate(value string) error {
	if !datePattern.MatchString(value) {
		return fmt.Errorf("invalid date %q", value)
	}
	if _, err := time.Parse("2006-01-02", value); err != nil {
		return fmt.Errorf("invalid date %q", value)
	}
	return nil
}

// Validate checks that the request names valid currencies and a calendar date.
func (r Request) Validate() error {
	if err := validateCurrency(r.Base); err != nil {
		return fmt.Errorf("%w: base: %v", ErrInvalidRequest, err)
	}
	if err := validateCurrency(r.Quote); err != nil {
		return fmt.Errorf("%w: quote: %v", ErrInvalidRequest, err)
	}
	if err := validateDate(r.Date); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	return nil
}

// Validate checks the quote pair, date, and strict positive decimal rate.
func (q Quote) Validate() error {
	if err := validateCurrency(q.Base); err != nil {
		return fmt.Errorf("%w: base: %v", ErrInvalidQuote, err)
	}
	if err := validateCurrency(q.Quote); err != nil {
		return fmt.Errorf("%w: quote: %v", ErrInvalidQuote, err)
	}
	if err := validateDate(q.Date); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidQuote, err)
	}
	if err := validateRate(q.Rate); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidQuote, err)
	}
	return nil
}

func normalizeSourceName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", fmt.Errorf("%w: name is required", ErrInvalidSource)
	}
	return trimmed, nil
}

func checkContext(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

func upstreamResponseError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %w", ErrUpstreamResponse, err)
}

// upstreamRequestError wraps a transport failure without echoing the request
// URL, since an endpoint override may embed credentials or access tokens and
// *url.Error includes the full URL in its message.
func upstreamRequestError(operation string, err error) error {
	if err == nil {
		return fmt.Errorf("%s failed", operation)
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if urlErr.Err == nil {
			return fmt.Errorf("%s failed", operation)
		}
		err = urlErr.Err
	}
	return fmt.Errorf("%s: %w", operation, err)
}
