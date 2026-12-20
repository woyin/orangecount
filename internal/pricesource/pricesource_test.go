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

func TestValidateDecimalRejectsNonDecimalSpellings(t *testing.T) {
	for _, raw := range []string{"0", "1", "123.45", "-1.5", "001.20"} {
		if err := ValidateDecimal(raw); err != nil {
			t.Fatalf("ValidateDecimal(%q) = %v", raw, err)
		}
	}
	for _, raw := range []string{"", " 1", "1 ", "+1", ".5", "1.", "1e3", "1/2", "1,000", "NaN", "Inf", "--1", "1_000"} {
		if err := ValidateDecimal(raw); !errors.Is(err, ErrInvalidDecimal) {
			t.Fatalf("ValidateDecimal(%q) = %v, want ErrInvalidDecimal", raw, err)
		}
	}
}

func TestRequestAndQuoteValidateStrictFields(t *testing.T) {
	request := Request{Base: "USD", Quote: "EUR", Date: "2026-08-06"}
	if err := request.Validate(); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	for _, invalid := range []Request{
		{Base: "usd", Quote: "EUR", Date: "2026-08-06"},
		{Base: "USD", Quote: "", Date: "2026-08-06"},
		{Base: "USD", Quote: "EUR", Date: "2026-8-6"},
		{Base: "USD", Quote: "EUR", Date: "2026-02-30"},
	} {
		if err := invalid.Validate(); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("Validate(%+v) = %v, want ErrInvalidRequest", invalid, err)
		}
	}
	quote := Quote{Base: "USD", Quote: "EUR", Date: "2026-08-06", Rate: "0.92"}
	if err := quote.Validate(); err != nil {
		t.Fatalf("valid quote rejected: %v", err)
	}
	for _, invalid := range []Quote{
		{Base: "USD", Quote: "EUR", Date: "2026-08-06", Rate: "0"},
		{Base: "USD", Quote: "EUR", Date: "2026-08-06", Rate: "-0.92"},
		{Base: "USD", Quote: "EUR", Date: "2026-08-06", Rate: "9.2e-1"},
		{Base: "USD", Quote: "eur", Date: "2026-08-06", Rate: "0.92"},
		{Base: "USD", Quote: "EUR", Date: "bad", Rate: "0.92"},
	} {
		if err := invalid.Validate(); !errors.Is(err, ErrInvalidQuote) {
			t.Fatalf("Validate(%+v) = %v, want ErrInvalidQuote", invalid, err)
		}
		if err := invalid.Validate(); invalid.Rate == "0" || invalid.Rate == "-0.92" || invalid.Rate == "9.2e-1" {
			if !errors.Is(err, ErrInvalidRate) {
				t.Fatalf("Validate(%+v) = %v, want ErrInvalidRate", invalid, err)
			}
		}
	}
}

func TestFixedSourceServesConfiguredPairOnly(t *testing.T) {
	source, err := NewFixed("peg", "USD", "HKD", "7.80")
	if err != nil {
		t.Fatal(err)
	}
	if source.Name() != "peg" {
		t.Fatalf("name=%q", source.Name())
	}
	request := Request{Base: "USD", Quote: "HKD", Date: "2026-08-06"}
	quote, err := source.Lookup(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	want := Quote{Base: "USD", Quote: "HKD", Date: "2026-08-06", Rate: "7.80"}
	if quote != want {
		t.Fatalf("quote=%+v want=%+v", quote, want)
	}
	if _, err := source.Lookup(context.Background(), Request{Base: "USD", Quote: "EUR", Date: "2026-08-06"}); !errors.Is(err, ErrNoQuote) {
		t.Fatalf("mismatched pair err=%v", err)
	}
	if _, err := NewFixed("bad", "USD", "EUR", "1e3"); !errors.Is(err, ErrInvalidSource) || !errors.Is(err, ErrInvalidRate) {
		t.Fatalf("invalid rate err=%v", err)
	}
	if _, err := NewFixed(" ", "USD", "EUR", "1"); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("blank name err=%v", err)
	}
}
