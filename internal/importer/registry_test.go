// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package importer

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"orangecount/internal/authoring"
)

type fixtureImporter struct {
	descriptor Descriptor
	detect     func(DetectInput) bool
	convert    func(Input) (Result, error)
}

func (f fixtureImporter) Descriptor() Descriptor { return f.descriptor }

func (f fixtureImporter) Detect(input DetectInput) bool {
	if f.detect == nil {
		return false
	}
	return f.detect(input)
}

func (f fixtureImporter) Import(input Input) (Result, error) {
	if f.convert == nil {
		return Result{}, nil
	}
	return f.convert(input)
}

func fixtureDescriptor(id string) Descriptor {
	return Descriptor{ID: id, Label: strings.ToUpper(id), Extensions: []string{"." + id}}
}

func TestRegistryRegistersDeterministicallyAndRejectsInvalidEntries(t *testing.T) {
	alpha := fixtureImporter{descriptor: fixtureDescriptor("alpha")}
	beta := fixtureImporter{descriptor: fixtureDescriptor("beta")}
	registry := &Registry{}
	for _, implementation := range []Importer{beta, alpha} {
		if err := registry.Register(implementation); err != nil {
			t.Fatalf("register %s: %v", implementation.Descriptor().ID, err)
		}
	}
	if got := registry.IDs(); !reflect.DeepEqual(got, []string{"alpha", "beta"}) {
		t.Fatalf("IDs=%v", got)
	}
	if implementation, ok := registry.Lookup(" ALPHA "); !ok || implementation.Descriptor().ID != "alpha" {
		t.Fatalf("lookup case-insensitive=%v ok=%v", implementation, ok)
	}
	if _, ok := registry.Lookup("missing"); ok {
		t.Fatal("missing importer found")
	}
	if err := registry.Register(alpha); !errors.Is(err, ErrDuplicateImporter) {
		t.Fatalf("duplicate err=%v", err)
	}
	if err := registry.Register(nil); !errors.Is(err, ErrInvalidImporter) {
		t.Fatalf("nil importer err=%v", err)
	}
	for _, descriptor := range []Descriptor{
		{ID: "", Label: "missing id", Extensions: []string{".x"}},
		{ID: "padded ", Label: "padded id", Extensions: []string{".x"}},
		{ID: "no-label", Extensions: []string{".x"}},
		{ID: "no-ext", Label: "no ext"},
		{ID: "bad-ext", Label: "bad ext", Extensions: []string{"csv"}},
		{ID: "bad-output", Label: "bad output", Extensions: []string{".x"}, OutputExtension: "bean"},
	} {
		err := registry.Register(fixtureImporter{descriptor: descriptor})
		if !errors.Is(err, ErrInvalidImporter) {
			t.Fatalf("descriptor %+v err=%v", descriptor, err)
		}
	}
	if got := registry.IDs(); !reflect.DeepEqual(got, []string{"alpha", "beta"}) {
		t.Fatalf("invalid registrations mutated registry: %v", got)
	}

	var zero Registry
	if err := zero.Register(alpha); err != nil {
		t.Fatalf("zero registry rejected importer: %v", err)
	}
	var nilRegistry *Registry
	if _, ok := nilRegistry.Lookup("alpha"); ok {
		t.Fatal("nil registry lookup succeeded")
	}
	if got := nilRegistry.IDs(); len(got) != 0 {
		t.Fatalf("nil registry IDs=%v", got)
	}
	if got := nilRegistry.Descriptors(); len(got) != 0 {
		t.Fatalf("nil registry descriptors=%v", got)
	}
	if err := nilRegistry.Register(alpha); !errors.Is(err, ErrInvalidImporter) {
		t.Fatalf("nil registry register err=%v", err)
	}
	if _, err := NewRegistry(alpha, alpha); !errors.Is(err, ErrDuplicateImporter) {
		t.Fatalf("NewRegistry duplicate err=%v", err)
	}
}

func TestCoreRegistryDescriptorsAreStableAndDefensive(t *testing.T) {
	registry := NewCoreRegistry()
	if got := registry.IDs(); !reflect.DeepEqual(got, []string{"alipay", "beancount", "cgb-credit", "cmb-credit", "csv", "wechat"}) {
		t.Fatalf("core IDs=%v", got)
	}
	descriptors := registry.Descriptors()
	if len(descriptors) != 6 {
		t.Fatalf("descriptors=%+v", descriptors)
	}
	byID := make(map[string]Descriptor, len(descriptors))
	for _, d := range descriptors {
		byID[d.ID] = d
	}
	beancount, csvDescriptor := byID["beancount"], byID["csv"]
	if beancount.ID != "beancount" || beancount.Label != "Beancount source" || !reflect.DeepEqual(beancount.Extensions, []string{".bean", ".beancount"}) {
		t.Fatalf("beancount descriptor=%+v", beancount)
	}
	if csvDescriptor.ID != "csv" || csvDescriptor.Label != "Generic CSV" ||
		!reflect.DeepEqual(csvDescriptor.Extensions, []string{".csv"}) ||
		!reflect.DeepEqual(csvDescriptor.Columns, []string{"date", "payee", "account", "amount", "currency", "narration"}) ||
		csvDescriptor.DateLayout != "strftime layout of the date column; blank means %Y-%m-%d" ||
		csvDescriptor.OutputExtension != ".bean" {
		t.Fatalf("csv descriptor=%+v", csvDescriptor)
	}
	descriptors[0].Extensions[0] = ".mutated"
	if got := registry.Descriptors()[0].Extensions[0]; got != ".csv" {
		t.Fatalf("descriptor mutation leaked: %q", got)
	}
}

func TestRegistryConvertAcceptsSourceOrEntriesAndRejectsBoth(t *testing.T) {
	sourceImporter := fixtureImporter{
		descriptor: fixtureDescriptor("source"),
		convert: func(Input) (Result, error) {
			return Result{Source: "2000-01-01 open Assets:Cash USD\n"}, nil
		},
	}
	entriesImporter := fixtureImporter{
		descriptor: fixtureDescriptor("entries"),
		convert: func(Input) (Result, error) {
			return Result{Entries: []authoring.Entry{{
				Type:      "transaction",
				Date:      "2000-01-02",
				Payee:     "Cafe",
				Narration: "Lunch",
				Postings: []authoring.Posting{
					{Account: "Assets:Cash", Amount: "5", Currency: "USD"},
					{Account: "Equity:Imported", Amount: "-5", Currency: "USD"},
				},
			}}}, nil
		},
	}
	bothImporter := fixtureImporter{
		descriptor: fixtureDescriptor("both"),
		convert: func(Input) (Result, error) {
			return Result{Source: "x", Entries: []authoring.Entry{{Type: "note", Date: "2000-01-01", Account: "Assets:Cash", Comment: "x"}}}, nil
		},
	}
	failingImporter := fixtureImporter{
		descriptor: fixtureDescriptor("failing"),
		convert: func(Input) (Result, error) {
			return Result{}, errors.New("boom")
		},
	}
	registry, err := NewRegistry(sourceImporter, entriesImporter, bothImporter, failingImporter)
	if err != nil {
		t.Fatal(err)
	}
	result, err := registry.Convert("source", Input{})
	if err != nil {
		t.Fatal(err)
	}
	if source, err := result.CanonicalSource(); err != nil || source != "2000-01-01 open Assets:Cash USD\n" {
		t.Fatalf("source=%q err=%v", source, err)
	}
	result, err = registry.Convert("entries", Input{})
	if err != nil {
		t.Fatal(err)
	}
	source, err := result.CanonicalSource()
	if err != nil {
		t.Fatal(err)
	}
	wantEntries := "2000-01-02 * \"Cafe\" \"Lunch\"\n  Assets:Cash 5 USD\n  Equity:Imported -5 USD"
	if source != wantEntries {
		t.Fatalf("entries source=%q want %q", source, wantEntries)
	}
	if _, err := registry.Convert("both", Input{}); !errors.Is(err, ErrInvalidResult) {
		t.Fatalf("both result err=%v", err)
	}
	if _, err := registry.Convert("failing", Input{}); err == nil || err.Error() != "boom" {
		t.Fatalf("failing result err=%v", err)
	}
	if _, err := registry.Convert("missing", Input{}); !errors.Is(err, ErrUnknownImporter) {
		t.Fatalf("unknown adapter err=%v", err)
	}
}

func TestRegistryDetectRecognizesExtensionsContentAndSortedPrecedence(t *testing.T) {
	registry := NewCoreRegistry()
	for _, tc := range []struct {
		input DetectInput
		want  string
	}{
		{DetectInput{Path: "ledger.bean"}, "beancount"},
		{DetectInput{Path: "ledger.BEANCOUNT"}, "beancount"},
		{DetectInput{Path: "bank.csv"}, "csv"},
		{DetectInput{Path: "bank.CSV"}, "csv"},
		{DetectInput{Path: "statement", Content: "date,account,amount\n2000-01-01,Assets:Cash,1\n"}, "csv"},
		{DetectInput{Path: "statement", Content: "; comment\n2000-01-01 open Assets:Cash USD\n"}, "beancount"},
	} {
		implementation, err := registry.Detect(tc.input)
		if err != nil {
			t.Fatalf("detect %+v: %v", tc.input, err)
		}
		if got := implementation.Descriptor().ID; got != tc.want {
			t.Fatalf("detect %+v=%q want %q", tc.input, got, tc.want)
		}
	}
	for _, input := range []DetectInput{
		{Path: "statement.txt", Content: "date,account,amount\n2000-01-01,Assets:Cash,1\n"},
		{Path: "statement", Content: "unrecognized"},
		{Path: ""},
	} {
		if _, err := registry.Detect(input); !errors.Is(err, ErrUndetected) {
			t.Fatalf("detect %+v err=%v", input, err)
		}
	}
	if _, err := (*Registry)(nil).Detect(DetectInput{Path: "bank.csv"}); !errors.Is(err, ErrInvalidImporter) {
		t.Fatalf("nil registry detect err=%v", err)
	}

	overlapRegistry, err := NewRegistry(
		fixtureImporter{descriptor: fixtureDescriptor("beta"), detect: func(DetectInput) bool { return true }},
		fixtureImporter{descriptor: fixtureDescriptor("alpha"), detect: func(DetectInput) bool { return true }},
	)
	if err != nil {
		t.Fatal(err)
	}
	detected, err := overlapRegistry.Detect(DetectInput{Path: "overlap"})
	if err != nil || detected.Descriptor().ID != "alpha" {
		t.Fatalf("overlap detected=%v err=%v", detected, err)
	}
}
