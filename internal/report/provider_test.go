// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package report

import (
	"encoding/json"
	stderrors "errors"
	"reflect"
	"testing"

	"orangecount/internal/ledger"
)

type testProvider struct {
	id    string
	build func(Request) (Report, error)
}

func (p testProvider) ID() string { return p.id }

func (p testProvider) Build(request Request) (Report, error) {
	if p.build != nil {
		return p.build(request)
	}
	return Report{ID: p.id}, nil
}

func TestRegistryRegisterLookupAndDeterministicIDs(t *testing.T) {
	alpha := testProvider{id: "alpha"}
	beta := testProvider{id: "beta"}
	registry, err := NewRegistry(beta, alpha)
	if err != nil {
		t.Fatal(err)
	}
	if ids := registry.IDs(); !reflect.DeepEqual(ids, []string{"alpha", "beta"}) {
		t.Fatalf("IDs=%v", ids)
	}
	if provider, ok := registry.Lookup("alpha"); !ok || provider.ID() != "alpha" {
		t.Fatalf("lookup alpha=%v ok=%v", provider, ok)
	}
	if _, ok := registry.Lookup("missing"); ok {
		t.Fatal("missing report found")
	}
	if err := registry.Register(alpha); err == nil {
		t.Fatal("duplicate provider accepted")
	}
	if err := registry.Register(nil); err == nil {
		t.Fatal("nil provider accepted")
	}
	if err := registry.Register(testProvider{}); err == nil {
		t.Fatal("empty provider ID accepted")
	}
	var zero Registry
	if err := zero.Register(alpha); err != nil {
		t.Fatalf("zero-value registry rejected provider: %v", err)
	}
	if ids := zero.IDs(); !reflect.DeepEqual(ids, []string{"alpha"}) {
		t.Fatalf("zero-value IDs=%v", ids)
	}
	var nilRegistry *Registry
	if _, ok := nilRegistry.Lookup("alpha"); ok {
		t.Fatal("nil registry lookup succeeded")
	}
	if ids := nilRegistry.IDs(); len(ids) != 0 {
		t.Fatalf("nil registry IDs=%v", ids)
	}
	if err := nilRegistry.Register(alpha); err == nil {
		t.Fatal("nil registry register succeeded")
	}
}

func TestRegistryBuildDispatchesAndIsDeterministic(t *testing.T) {
	var seen []Request
	provider := testProvider{id: "trial", build: func(request Request) (Report, error) {
		seen = append(seen, request)
		return Report{ID: "trial", Title: "Trial", Tables: []Table{{
			ID:     "main",
			Fields: []Field{{Name: "account", Kind: KindString}, {Name: "balance", Kind: KindDecimal}},
			Rows:   [][]any{{"Assets:Cash", exactOneThird()}, {"Equity", ledger.Zero()}},
		}}}, nil
	}}
	registry, err := NewRegistry(provider)
	if err != nil {
		t.Fatal(err)
	}
	request := Request{Report: "trial", Params: map[string]string{"period": "2026-01"}}
	first, err := registry.Build(request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := registry.Build(request)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("builds differ: %#v != %#v", first, second)
	}
	if len(seen) != 2 || !reflect.DeepEqual(seen[0], request) || !reflect.DeepEqual(seen[1], request) {
		t.Fatalf("requests=%#v", seen)
	}
	if request.Param("period") != "2026-01" || request.Param("missing") != "" {
		t.Fatalf("Param lookup failed")
	}
	firstJSON, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	secondJSON, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if string(firstJSON) != string(secondJSON) {
		t.Fatalf("JSON differs: %s != %s", firstJSON, secondJSON)
	}
}

func TestRegistryBuildReportsErrors(t *testing.T) {
	providerErr := stderrors.New("boom")
	registry, err := NewRegistry(
		testProvider{id: "failing", build: func(Request) (Report, error) { return Report{}, providerErr }},
		testProvider{id: "mismatch", build: func(Request) (Report, error) { return Report{ID: "other"}, nil }},
		testProvider{id: "invalid", build: func(Request) (Report, error) {
			return Report{ID: "invalid", Tables: []Table{{Fields: []Field{{Name: "a"}}, Rows: [][]any{{1, 2}}}}}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Build(Request{Report: "missing"}); !stderrors.Is(err, ErrUnknownReport) {
		t.Fatalf("unknown report error=%v", err)
	}
	if _, err := registry.Build(Request{}); !stderrors.Is(err, ErrUnknownReport) {
		t.Fatalf("empty report error=%v", err)
	}
	if _, err := registry.Build(Request{Report: "failing"}); !stderrors.Is(err, providerErr) {
		t.Fatalf("provider error=%v", err)
	}
	if _, err := registry.Build(Request{Report: "mismatch"}); err == nil {
		t.Fatal("mismatched report ID accepted")
	}
	if _, err := registry.Build(Request{Report: "invalid"}); err == nil {
		t.Fatal("invalid report accepted")
	}
}
