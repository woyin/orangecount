// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
)

var csvPriceHeader = []string{"date", "base", "quote", "rate"}

// CSV serves dated quotes read from a local CSV document with the exact
// header date,base,quote,rate. Rows may appear in any order.
type CSV struct {
	name string
	book *quoteBook
}

// ParseCSV parses an offline CSV price document from reader.
func ParseCSV(name string, reader io.Reader) (*CSV, error) {
	normalized, err := normalizeSourceName(name)
	if err != nil {
		return nil, err
	}
	if reader == nil {
		return nil, fmt.Errorf("%w: CSV reader is required", ErrInvalidSource)
	}
	input := csv.NewReader(reader)
	input.FieldsPerRecord = len(csvPriceHeader)
	header, err := input.Read()
	if errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: CSV header is required", ErrInvalidQuote)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: CSV header: %v", ErrInvalidQuote, err)
	}
	if len(header) != len(csvPriceHeader) {
		return nil, fmt.Errorf("%w: CSV header must be %q", ErrInvalidQuote, "date,base,quote,rate")
	}
	for index, column := range csvPriceHeader {
		if header[index] != column {
			return nil, fmt.Errorf("%w: CSV header must be %q", ErrInvalidQuote, "date,base,quote,rate")
		}
	}
	var quotes []Quote
	for row := 2; ; row++ {
		record, err := input.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var parseErr *csv.ParseError
			if errors.As(err, &parseErr) {
				row = parseErr.Line
			}
			return nil, fmt.Errorf("%w: CSV row %d: %v", ErrInvalidQuote, row, err)
		}
		line, _ := input.FieldPos(0)
		quote := Quote{Date: record[0], Base: record[1], Quote: record[2], Rate: record[3]}
		if err := quote.Validate(); err != nil {
			return nil, fmt.Errorf("CSV row %d: %w", line, err)
		}
		quotes = append(quotes, quote)
	}
	book, err := newQuoteBook(quotes)
	if err != nil {
		return nil, err
	}
	return &CSV{name: normalized, book: book}, nil
}

// LoadCSV reads an offline CSV price document from a local file path.
func LoadCSV(name, path string) (*CSV, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open CSV price source: %w", err)
	}
	defer file.Close()
	source, err := ParseCSV(name, file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return source, nil
}

// Name returns the registered source name.
func (c *CSV) Name() string { return c.name }

// Lookup returns the latest quote for the pair on or before the request date.
func (c *CSV) Lookup(ctx context.Context, request Request) (Quote, error) {
	if err := checkContext(ctx); err != nil {
		return Quote{}, err
	}
	if err := request.Validate(); err != nil {
		return Quote{}, err
	}
	return c.book.lookup(request)
}
