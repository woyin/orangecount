// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestRegistryRegistersSourcesAndRoutesLookups(t *testing.T) {
	registry := NewRegistry()
	peg, err := NewFixed("peg", "USD", "HKD", "7.80")
	if err != nil {
		t.Fatal(err)
	}
	book, err := NewManual("book", []Quote{{Base: "USD", Quote: "EUR", Date: "2026-01-01", Rate: "0.90"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(peg); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(book); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(peg); !errors.Is(err, ErrDuplicateSource) {
		t.Fatalf("duplicate err=%v", err)
	}
	if got := registry.Names(); !reflect.DeepEqual(got, []string{"book", "peg"}) {
		t.Fatalf("names=%v", got)
	}
	if _, ok := registry.Get("peg"); !ok {
		t.Fatal("peg source missing")
	}
	quote, err := registry.Lookup(context.Background(), "peg", Request{Base: "USD", Quote: "HKD", Date: "2026-08-06"})
	if err != nil || quote.Rate != "7.80" {
		t.Fatalf("quote=%+v err=%v", quote, err)
	}
	if _, err := registry.Lookup(context.Background(), "missing", Request{Base: "USD", Quote: "EUR", Date: "2026-08-06"}); !errors.Is(err, ErrSourceNotFound) {
		t.Fatalf("missing source err=%v", err)
	}
	if err := registry.Register(nil); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("nil source err=%v", err)
	}
}
