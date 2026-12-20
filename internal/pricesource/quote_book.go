// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"fmt"
	"sort"
)

// quoteBook indexes validated dated quotes by pair for latest-on-or-before lookup.
type quoteBook struct {
	byPair map[string][]Quote
}

func quotePairKey(base, quote string) string {
	return base + "\x00" + quote
}

func newQuoteBook(quotes []Quote) (*quoteBook, error) {
	if len(quotes) == 0 {
		return nil, fmt.Errorf("%w: no quotes", ErrInvalidQuote)
	}
	book := &quoteBook{byPair: make(map[string][]Quote)}
	seen := make(map[string]struct{}, len(quotes))
	for index, quote := range quotes {
		if err := quote.Validate(); err != nil {
			return nil, fmt.Errorf("quote %d: %w", index+1, err)
		}
		key := quotePairKey(quote.Base, quote.Quote)
		slot := key + "\x00" + quote.Date
		if _, exists := seen[slot]; exists {
			return nil, fmt.Errorf("%w: duplicate quote for %s/%s on %s", ErrInvalidQuote, quote.Base, quote.Quote, quote.Date)
		}
		seen[slot] = struct{}{}
		book.byPair[key] = append(book.byPair[key], quote)
	}
	for key := range book.byPair {
		sort.Slice(book.byPair[key], func(i, j int) bool {
			return book.byPair[key][i].Date < book.byPair[key][j].Date
		})
	}
	return book, nil
}

func (b *quoteBook) lookup(request Request) (Quote, error) {
	quotes := b.byPair[quotePairKey(request.Base, request.Quote)]
	if len(quotes) == 0 {
		return Quote{}, fmt.Errorf("%w: %s/%s", ErrNoQuote, request.Base, request.Quote)
	}
	index := sort.Search(len(quotes), func(i int) bool {
		return quotes[i].Date > request.Date
	})
	if index == 0 {
		return Quote{}, fmt.Errorf("%w: %s/%s on or before %s", ErrNoQuote, request.Base, request.Quote, request.Date)
	}
	return quotes[index-1], nil
}
