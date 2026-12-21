// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import "context"

// Manual serves an explicit in-memory set of dated quotes. Lookups select the
// most recent quote on or before the requested date.
type Manual struct {
	name string
	book *quoteBook
}

// NewManual validates quotes and builds an offline manual source.
func NewManual(name string, quotes []Quote) (*Manual, error) {
	normalized, err := normalizeSourceName(name)
	if err != nil {
		return nil, err
	}
	book, err := newQuoteBook(quotes)
	if err != nil {
		return nil, err
	}
	return &Manual{name: normalized, book: book}, nil
}

// Name returns the registered source name.
func (m *Manual) Name() string { return m.name }

// Lookup returns the latest quote for the pair on or before the request date.
func (m *Manual) Lookup(ctx context.Context, request Request) (Quote, error) {
	if err := checkContext(ctx); err != nil {
		return Quote{}, err
	}
	if err := request.Validate(); err != nil {
		return Quote{}, err
	}
	return m.book.lookup(request)
}
