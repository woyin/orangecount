// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"errors"
	"testing"
)

func TestManualSourceSelectsLatestQuoteOnOrBeforeDate(t *testing.T) {
	source, err := NewManual("book", []Quote{
		{Base: "USD", Quote: "EUR", Date: "2026-02-01", Rate: "0.91"},
		{Base: "USD", Quote: "EUR", Date: "2026-01-01", Rate: "0.90"},
		{Base: "EUR", Quote: "USD", Date: "2026-01-15", Rate: "1.10"},
	})
	if err != nil {
		t.Fatal(err)
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "USD", Quote: "EUR", Date: "2026-01-20"})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "0.90" || quote.Date != "2026-01-01" {
		t.Fatalf("quote=%+v", quote)
	}
	quote, err = source.Lookup(context.Background(), Request{Base: "USD", Quote: "EUR", Date: "2026-02-01"})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "0.91" || quote.Date != "2026-02-01" {
		t.Fatalf("quote=%+v", quote)
	}
	if _, err := source.Lookup(context.Background(), Request{Base: "USD", Quote: "EUR", Date: "2025-12-31"}); !errors.Is(err, ErrNoQuote) {
		t.Fatalf("quote before history err=%v", err)
	}
	if _, err := source.Lookup(context.Background(), Request{Base: "USD", Quote: "JPY", Date: "2026-01-20"}); !errors.Is(err, ErrNoQuote) {
		t.Fatalf("unknown pair err=%v", err)
	}
}

func TestManualSourceRejectsInvalidQuotesAndCanceledContext(t *testing.T) {
	quote := Quote{Base: "USD", Quote: "EUR", Date: "2026-01-01", Rate: "0.90"}
	if _, err := NewManual("dupes", []Quote{quote, quote}); !errors.Is(err, ErrInvalidQuote) {
		t.Fatalf("duplicate quote err=%v", err)
	}
	badRate := quote
	badRate.Rate = "1e3"
	if _, err := NewManual("bad", []Quote{badRate}); !errors.Is(err, ErrInvalidQuote) || !errors.Is(err, ErrInvalidRate) {
		t.Fatalf("bad rate err=%v", err)
	}
	if _, err := NewManual("empty", nil); !errors.Is(err, ErrInvalidQuote) {
		t.Fatalf("empty quotes err=%v", err)
	}
	source, err := NewManual("book", []Quote{quote})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := source.Lookup(ctx, Request{Base: "USD", Quote: "EUR", Date: "2026-01-01"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context err=%v", err)
	}
}
