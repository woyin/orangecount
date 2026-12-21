// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package main

import (
	"errors"
	"os"
	"strings"
	"testing"

	"orangecount/internal/authoring"
	"orangecount/internal/pricesource"
	"orangecount/internal/snapshot"
)

func priceBatchFixture(t *testing.T) (*snapshot.Store, string, string, string) {
	t.Helper()
	entry, original := priceTestLedger(t)
	built := snapshot.Build(entry)
	if built.Snapshot == nil {
		t.Fatalf("build failed: %+v", built.Diagnostics)
	}
	store := snapshot.NewStore(built.Snapshot)
	return store, entry, original, built.Snapshot.ID
}

func TestPriceBatchDirectiveRendersAllQuotes(t *testing.T) {
	quotes := []pricesource.Quote{
		{Date: "2026-08-06", Base: "EUR", Quote: "USD", Rate: "1.10"},
		{Date: "2026-08-06", Base: "USD", Quote: "JPY", Rate: "150.25"},
	}
	got, err := priceBatchDirective(quotes)
	if err != nil {
		t.Fatal(err)
	}
	want := "2026-08-06 price EUR 1.10 USD\n\n2026-08-06 price USD 150.25 JPY"
	if got != want {
		t.Fatalf("directive=%q, want %q", got, want)
	}
}

func TestPriceBatchDirectiveRejectsInvalidBatches(t *testing.T) {
	valid := pricesource.Quote{Date: "2026-08-06", Base: "EUR", Quote: "USD", Rate: "1.10"}
	cases := []struct {
		name   string
		quotes []pricesource.Quote
	}{
		{name: "empty", quotes: nil},
		{name: "invalid rate", quotes: []pricesource.Quote{{Date: "2026-08-06", Base: "EUR", Quote: "USD", Rate: "-1"}}},
		{name: "invalid date", quotes: []pricesource.Quote{{Date: "2026-13-01", Base: "EUR", Quote: "USD", Rate: "1.10"}}},
		{name: "invalid currency", quotes: []pricesource.Quote{{Date: "2026-08-06", Base: "eur", Quote: "USD", Rate: "1.10"}}},
		{name: "duplicate", quotes: []pricesource.Quote{valid, valid}},
		{name: "duplicate different rate", quotes: []pricesource.Quote{valid, {Date: "2026-08-06", Base: "EUR", Quote: "USD", Rate: "1.20"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if directive, err := priceBatchDirective(tc.quotes); !errors.Is(err, pricesource.ErrInvalidQuote) || directive != "" {
				t.Fatalf("directive=%q err=%v, want ErrInvalidQuote", directive, err)
			}
		})
	}
}

func TestPublishPriceBatchAppendsAllQuotesAtomically(t *testing.T) {
	store, entry, original, oldID := priceBatchFixture(t)
	quotes := []pricesource.Quote{
		{Date: "2026-08-06", Base: "EUR", Quote: "USD", Rate: "1.10"},
		{Date: "2026-08-06", Base: "USD", Quote: "JPY", Rate: "150.25"},
	}
	newID, backup, err := publishPriceBatch(store, oldID, "main.bean", quotes)
	if err != nil {
		t.Fatal(err)
	}
	if newID == "" || newID == oldID {
		t.Fatalf("newID=%q oldID=%q", newID, oldID)
	}
	if backup != "main.bean.orangecount.bak" {
		t.Fatalf("backup=%q", backup)
	}
	if current := store.Current(); current == nil || current.ID != newID {
		t.Fatalf("current=%+v newID=%q", current, newID)
	}
	written, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"2026-08-06 price EUR 1.10 USD",
		"2026-08-06 price USD 150.25 JPY",
	} {
		if strings.Count(string(written), want) != 1 {
			t.Fatalf("written=%q missing %q", written, want)
		}
	}
	backupBytes, err := os.ReadFile(entry + ".orangecount.bak")
	if err != nil || string(backupBytes) != original {
		t.Fatalf("backup=%q err=%v, want original %q", backupBytes, err, original)
	}
	rebuilt := snapshot.Build(entry)
	if rebuilt.Snapshot == nil {
		t.Fatalf("rebuilt diagnostics=%+v", rebuilt.Diagnostics)
	}
	prices := rebuilt.Snapshot.Evaluation().Prices
	if len(prices["EUR"]) != 1 || len(prices["USD"]) != 1 {
		t.Fatalf("prices=%+v", prices)
	}
}

func TestPublishPriceBatchFailuresDoNotWrite(t *testing.T) {
	valid := pricesource.Quote{Date: "2026-08-06", Base: "EUR", Quote: "USD", Rate: "1.10"}
	cases := []struct {
		name       string
		snapshotID func(string) string
		target     string
		quotes     []pricesource.Quote
		wantErr    error
	}{
		{
			name:       "empty batch",
			snapshotID: func(id string) string { return id },
			target:     "main.bean",
			quotes:     nil,
			wantErr:    pricesource.ErrInvalidQuote,
		},
		{
			name:       "duplicate quote",
			snapshotID: func(id string) string { return id },
			target:     "main.bean",
			quotes:     []pricesource.Quote{valid, valid},
			wantErr:    pricesource.ErrInvalidQuote,
		},
		{
			name:       "invalid quote",
			snapshotID: func(id string) string { return id },
			target:     "main.bean",
			quotes:     []pricesource.Quote{{Date: "2026-08-06", Base: "EUR", Quote: "USD", Rate: "0"}},
			wantErr:    pricesource.ErrInvalidQuote,
		},
		{
			name:       "stale snapshot",
			snapshotID: func(string) string { return "stale" },
			target:     "main.bean",
			quotes:     []pricesource.Quote{valid},
			wantErr:    authoring.ErrSnapshotChanged,
		},
		{
			name:       "target outside graph",
			snapshotID: func(id string) string { return id },
			target:     "missing.bean",
			quotes:     []pricesource.Quote{valid},
			wantErr:    authoring.ErrTargetMissing,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, entry, original, id := priceBatchFixture(t)
			newID, backup, err := publishPriceBatch(store, tc.snapshotID(id), tc.target, tc.quotes)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err=%v, want %v", err, tc.wantErr)
			}
			if newID != "" || backup != "" {
				t.Fatalf("newID=%q backup=%q, want empty", newID, backup)
			}
			if got, readErr := os.ReadFile(entry); readErr != nil || string(got) != original {
				t.Fatalf("ledger=%q err=%v, want unchanged %q", got, readErr, original)
			}
			if _, statErr := os.Stat(entry + ".orangecount.bak"); !os.IsNotExist(statErr) {
				t.Fatalf("failure created backup: %v", statErr)
			}
			if current := store.Current(); current == nil || current.ID != id {
				t.Fatalf("store current changed: %+v", current)
			}
		})
	}
}
