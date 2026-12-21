// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseCSVServesLatestQuoteOnOrBeforeDate(t *testing.T) {
	source, err := ParseCSV("offline", strings.NewReader("date,base,quote,rate\n2026-02-01,USD,EUR,0.91\n2026-01-01,USD,EUR,0.90\n"))
	if err != nil {
		t.Fatal(err)
	}
	if source.Name() != "offline" {
		t.Fatalf("name=%q", source.Name())
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "USD", Quote: "EUR", Date: "2026-01-31"})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "0.90" || quote.Date != "2026-01-01" {
		t.Fatalf("quote=%+v", quote)
	}
	quote, err = source.Lookup(context.Background(), Request{Base: "USD", Quote: "EUR", Date: "2026-03-01"})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "0.91" || quote.Date != "2026-02-01" {
		t.Fatalf("quote=%+v", quote)
	}
}

func TestParseCSVRejectsMalformedDocuments(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{"empty", ""},
		{"wrong header", "date,base,rate,quote\n2026-01-01,USD,EUR,0.90\n"},
		{"missing column", "date,base,quote\n2026-01-01,USD,EUR\n"},
		{"short row", "date,base,quote,rate\n2026-01-01,USD,EUR\n"},
		{"invalid decimal", "date,base,quote,rate\n2026-01-01,USD,EUR,1e3\n"},
		{"zero rate", "date,base,quote,rate\n2026-01-01,USD,EUR,0\n"},
		{"negative rate", "date,base,quote,rate\n2026-01-01,USD,EUR,-0.90\n"},
		{"invalid date", "date,base,quote,rate\n2026-02-30,USD,EUR,0.90\n"},
		{"invalid currency", "date,base,quote,rate\n2026-01-01,usd,EUR,0.90\n"},
		{"duplicate date", "date,base,quote,rate\n2026-01-01,USD,EUR,0.90\n2026-01-01,USD,EUR,0.91\n"},
		{"header only", "date,base,quote,rate\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseCSV("offline", strings.NewReader(tc.text)); !errors.Is(err, ErrInvalidQuote) {
				t.Fatalf("ParseCSV err=%v, want ErrInvalidQuote", err)
			}
		})
	}
}

func TestLoadCSVReadsLocalFileOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "prices.csv")
	if err := os.WriteFile(path, []byte("date,base,quote,rate\n2026-01-01,USD,EUR,0.90\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	source, err := LoadCSV("file", path)
	if err != nil {
		t.Fatal(err)
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "USD", Quote: "EUR", Date: "2026-01-01"})
	if err != nil || quote.Rate != "0.90" {
		t.Fatalf("quote=%+v err=%v", quote, err)
	}
	if _, err := LoadCSV("missing", filepath.Join(dir, "missing.csv")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file err=%v", err)
	}
}
