// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"fmt"
)

// Fixed serves one configured pair at the same rate for every requested date.
type Fixed struct {
	name  string
	base  string
	quote string
	rate  string
}

// NewFixed constructs an offline source for one fixed exchange rate.
func NewFixed(name, base, quote, rate string) (*Fixed, error) {
	normalized, err := normalizeSourceName(name)
	if err != nil {
		return nil, err
	}
	if err := validateCurrency(base); err != nil {
		return nil, fmt.Errorf("%w: base: %v", ErrInvalidSource, err)
	}
	if err := validateCurrency(quote); err != nil {
		return nil, fmt.Errorf("%w: quote: %v", ErrInvalidSource, err)
	}
	if err := validateRate(rate); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSource, err)
	}
	return &Fixed{name: normalized, base: base, quote: quote, rate: rate}, nil
}

// Name returns the registered source name.
func (f *Fixed) Name() string { return f.name }

// Lookup returns the fixed rate for requests matching its configured pair.
func (f *Fixed) Lookup(ctx context.Context, request Request) (Quote, error) {
	if err := checkContext(ctx); err != nil {
		return Quote{}, err
	}
	if err := request.Validate(); err != nil {
		return Quote{}, err
	}
	if request.Base != f.base || request.Quote != f.quote {
		return Quote{}, fmt.Errorf("%w: %s/%s is not configured on fixed source %q", ErrNoQuote, request.Base, request.Quote, f.name)
	}
	return Quote{Base: f.base, Quote: f.quote, Date: request.Date, Rate: f.rate}, nil
}
