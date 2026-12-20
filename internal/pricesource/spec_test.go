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

func TestSpecResolvesManualFixedAndCSVOfflineSources(t *testing.T) {
	cases := []struct {
		name  string
		spec  Spec
		rate  string
		date  string
		sname string
	}{
		{
			name:  "fixed",
			spec:  Spec{Kind: "fixed", Base: "EUR", Quote: "USD", Date: "2026-08-06", Rate: "1.10"},
			rate:  "1.10",
			date:  "2026-08-06",
			sname: "fixed",
		},
		{
			name:  "manual",
			spec:  Spec{Kind: "manual", Base: "USD", Quote: "EUR", Date: "2026-01-20", Quotes: []Quote{{Base: "USD", Quote: "EUR", Date: "2026-01-01", Rate: "0.90"}}},
			rate:  "0.90",
			date:  "2026-01-01",
			sname: "manual",
		},
		{
			name:  "csv",
			spec:  Spec{Kind: "csv", Base: "USD", Quote: "EUR", Date: "2026-03-01", CSV: "date,base,quote,rate\n2026-02-01,USD,EUR,0.91\n"},
			rate:  "0.91",
			date:  "2026-02-01",
			sname: "csv",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source, request, err := tc.spec.Source()
			if err != nil {
				t.Fatal(err)
			}
			if source.Name() != tc.sname || request.Base != tc.spec.Base || request.Quote != tc.spec.Quote || request.Date != tc.spec.Date {
				t.Fatalf("source=%q request=%+v", source.Name(), request)
			}
			quote, err := Fetch(context.Background(), tc.spec)
			if err != nil {
				t.Fatal(err)
			}
			if quote.Rate != tc.rate || quote.Date != tc.date {
				t.Fatalf("quote=%+v", quote)
			}
		})
	}
}

func TestSpecRejectsNetworkAndInvalidOfflineSources(t *testing.T) {
	for _, kind := range []string{"", "http", "https", "network", "url"} {
		if _, err := Fetch(context.Background(), Spec{Kind: kind, Base: "USD", Quote: "EUR", Date: "2026-01-01", Rate: "1"}); !errors.Is(err, ErrInvalidSource) {
			t.Errorf("kind %q err=%v, want ErrInvalidSource", kind, err)
		}
	}
	if _, err := Fetch(context.Background(), Spec{Kind: "fixed", Base: "USD", Quote: "EUR", Date: "2026-01-01"}); !errors.Is(err, ErrInvalidSource) || !errors.Is(err, ErrInvalidRate) {
		t.Fatalf("fixed missing rate err=%v", err)
	}
	if _, err := Fetch(context.Background(), Spec{Kind: "manual", Base: "USD", Quote: "EUR", Date: "2026-01-01"}); !errors.Is(err, ErrInvalidQuote) {
		t.Fatalf("manual without quotes err=%v", err)
	}
	if _, err := Fetch(context.Background(), Spec{Kind: "csv", Base: "USD", Quote: "EUR", Date: "2026-01-01"}); !errors.Is(err, ErrInvalidQuote) {
		t.Fatalf("csv without header err=%v", err)
	}
	if _, err := Fetch(context.Background(), Spec{Kind: "fixed", Base: "USD", Quote: "EUR", Date: "2026-02-30", Rate: "1"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("invalid date err=%v", err)
	}
}
