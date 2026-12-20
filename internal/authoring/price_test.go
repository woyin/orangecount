// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package authoring

import (
	"testing"

	"orangecount/internal/ledger"
)

func TestSerializeEntriesRendersAndRoundTripsPrice(t *testing.T) {
	text, err := SerializeEntries([]Entry{{
		Type: "price", Date: "2026-08-06", Currency: "EUR", Amount: "1.10", QuoteCurrency: "USD",
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := "2026-08-06 price EUR 1.10 USD"
	if text != want {
		t.Fatalf("text=%q want=%q", text, want)
	}
	file, diagnostics := ledger.ParseText("price.bean", []byte(text))
	if diagnostics.HasErrors() || len(file.Directives) != 1 {
		t.Fatalf("diagnostics=%v directives=%d", diagnostics.All(), len(file.Directives))
	}
	price, ok := file.Directives[0].(ledger.Price)
	if !ok {
		t.Fatalf("directive type=%T", file.Directives[0])
	}
	if price.Date.Raw != "2026-08-06" || price.Currency != "EUR" || price.Amount.Currency != "USD" || price.Amount.Number.Raw != "1.10" {
		t.Fatalf("round-tripped price=%+v", price)
	}
}

func TestPriceEntryBuildsSerializableEntry(t *testing.T) {
	entry := PriceEntry("2026-08-06", "EUR", "1.10", "USD")
	if entry.Type != "price" || entry.Date != "2026-08-06" || entry.Currency != "EUR" || entry.Amount != "1.10" || entry.QuoteCurrency != "USD" {
		t.Fatalf("entry=%+v", entry)
	}
	text, err := SerializeEntries([]Entry{entry})
	if err != nil {
		t.Fatal(err)
	}
	if text != "2026-08-06 price EUR 1.10 USD" {
		t.Fatalf("text=%q", text)
	}
}

func TestSerializeEntriesRejectsInvalidPrice(t *testing.T) {
	cases := []Entry{
		{Type: "price", Date: "2026-08-06", Amount: "1.10", QuoteCurrency: "USD"},
		{Type: "price", Date: "2026-08-06", Currency: "eur", Amount: "1.10", QuoteCurrency: "USD"},
		{Type: "price", Date: "2026-08-06", Currency: "EUR", Amount: "1.10", QuoteCurrency: "usd"},
		{Type: "price", Date: "2026-08-06", Currency: "EUR", Amount: "1.10"},
		{Type: "price", Date: "2026-08-06", Currency: "EUR", QuoteCurrency: "USD"},
		{Type: "price", Date: "2026-08-06", Currency: "EUR", Amount: "1e3", QuoteCurrency: "USD"},
		{Type: "price", Date: "2026-08-06", Currency: "EUR", Amount: ".5", QuoteCurrency: "USD"},
		{Type: "price", Date: "2026-08-06", Currency: "EUR", Amount: "1,000", QuoteCurrency: "USD"},
	}
	for _, entry := range cases {
		if _, err := SerializeEntries([]Entry{entry}); err == nil {
			t.Fatalf("accepted invalid price entry: %+v", entry)
		}
	}
}
