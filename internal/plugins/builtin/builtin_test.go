// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package builtin

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"orangecount/internal/authoring"
	"orangecount/internal/diagnostic"
	"orangecount/internal/ledger"
	"orangecount/internal/plugin"
	"orangecount/internal/pricesource"
	"orangecount/internal/report"
	"orangecount/internal/snapshot"
)

func descriptorByName(t *testing.T, name string) plugin.Descriptor {
	t.Helper()
	descriptor, ok := Lookup(name)
	if !ok {
		t.Fatalf("built-in descriptor %q is missing", name)
	}
	return descriptor
}

func TestDescriptorsAreStableSortedAndValid(t *testing.T) {
	first := Descriptors()
	second := Descriptors()
	if len(first) == 0 {
		t.Fatal("built-in manifest is empty")
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("manifest is not stable across calls: %+v vs %+v", first, second)
	}
	seen := make(map[string]bool, len(first))
	for index, descriptor := range first {
		if index > 0 && first[index-1].Name >= descriptor.Name {
			t.Fatalf("descriptors are not sorted by name: %q then %q", first[index-1].Name, descriptor.Name)
		}
		if seen[descriptor.Name] {
			t.Fatalf("duplicate descriptor name %q", descriptor.Name)
		}
		seen[descriptor.Name] = true
		if err := descriptor.Validate(); err != nil {
			t.Fatalf("descriptor %q is invalid: %v", descriptor.Name, err)
		}
		if descriptor.Version != Version {
			t.Fatalf("descriptor %q version=%q want=%q", descriptor.Name, descriptor.Version, Version)
		}
		if descriptor.Description == "" {
			t.Fatalf("descriptor %q has no description", descriptor.Name)
		}
	}

	first[0].Name = "mutated"
	first[0].Capabilities[0] = "mutated"
	after := Descriptors()
	if !reflect.DeepEqual(after, second) {
		t.Fatalf("descriptor accessor leaked mutable state: %+v", after)
	}
	manifest := CurrentManifest()
	manifest.Plugins[0].Name = "mutated"
	if got := CurrentManifest(); !reflect.DeepEqual(got.Plugins, second) {
		t.Fatalf("manifest accessor leaked mutable state: %+v", got)
	}
}

func TestManifestCoversCurrentBuiltinCapabilities(t *testing.T) {
	byKind := make(map[plugin.Kind][]string)
	for _, descriptor := range Descriptors() {
		byKind[descriptor.Kind] = append(byKind[descriptor.Kind], descriptor.Name)
	}
	if got := byKind[plugin.KindValidator]; len(got) != 1 || got[0] != validatorName {
		t.Fatalf("validator descriptors=%v", got)
	}

	for _, id := range report.CoreReportIDs() {
		descriptor := descriptorByName(t, "builtin.report."+id)
		if descriptor.Kind != plugin.KindReport {
			t.Fatalf("report descriptor %q kind=%q", descriptor.Name, descriptor.Kind)
		}
	}
	if got, want := len(byKind[plugin.KindReport]), len(report.CoreReportIDs()); got != want {
		t.Fatalf("report descriptor count=%d want=%d", got, want)
	}

	for _, kind := range []string{"csv", "eastmoney", "ecb", "fixed", "manual", "sge", "tencent", "yahoo"} {
		descriptor := descriptorByName(t, "builtin.pricesource."+kind)
		if descriptor.Kind != plugin.KindPriceSource {
			t.Fatalf("price source descriptor %q kind=%q", descriptor.Name, descriptor.Kind)
		}
		spec := pricesource.Spec{
			Kind:     kind,
			Base:     "USD",
			Quote:    "EUR",
			Date:     "2026-01-01",
			Rate:     "0.9",
			Quotes:   []pricesource.Quote{{Date: "2026-01-01", Base: "USD", Quote: "EUR", Rate: "0.9"}},
			CSV:      "date,base,quote,rate\n2026-01-01,USD,EUR,0.9\n",
			Endpoint: "http://127.0.0.1:1",
			Symbol:   "AAPL",
		}
		if kind == "tencent" {
			spec.Symbol = "sh600519"
		}
		if _, _, err := spec.Source(); err != nil {
			t.Fatalf("price source kind %q is no longer supported: %v", kind, err)
		}
	}
	if got, want := len(byKind[plugin.KindPriceSource]), 8; got != want {
		t.Fatalf("price source descriptor count=%d want=%d", got, want)
	}
	if descriptor := descriptorByName(t, "builtin.pricesource.eastmoney"); !strings.Contains(descriptor.Description, "experimental") {
		t.Fatalf("eastmoney price source description=%q, want experimental marker", descriptor.Description)
	}

	authoringEntries := map[string]authoring.Entry{
		"balance":     {Type: "balance", Date: "2026-01-01", Account: "Assets:Cash", Amount: "1", Currency: "USD"},
		"note":        {Type: "note", Date: "2026-01-01", Account: "Assets:Cash", Comment: "memo"},
		"price":       authoring.PriceEntry("2026-01-01", "EUR", "1.10", "USD"),
		"transaction": {Type: "transaction", Date: "2026-01-01", Narration: "entry", Postings: []authoring.Posting{{Account: "Assets:Cash", Amount: "1", Currency: "USD"}}},
	}
	for entryType, entry := range authoringEntries {
		descriptor := descriptorByName(t, "builtin.authoring."+entryType)
		if descriptor.Kind != plugin.KindAuthoring {
			t.Fatalf("authoring descriptor %q kind=%q", descriptor.Name, descriptor.Kind)
		}
		if _, err := authoring.SerializeEntries([]authoring.Entry{entry}); err != nil {
			t.Fatalf("authoring entry type %q is no longer supported: %v", entryType, err)
		}
	}
	if got, want := len(byKind[plugin.KindAuthoring]), len(authoringEntries); got != want {
		t.Fatalf("authoring descriptor count=%d want=%d", got, want)
	}

	for _, adapter := range []string{"beancount", "csv"} {
		descriptor := descriptorByName(t, "builtin.importer."+adapter)
		if descriptor.Kind != plugin.KindImporter {
			t.Fatalf("importer descriptor %q kind=%q", descriptor.Name, descriptor.Kind)
		}
	}
	if got, want := len(byKind[plugin.KindImporter]), 2; got != want {
		t.Fatalf("importer descriptor count=%d want=%d", got, want)
	}
}

func TestRegisterPopulatesRegistryAndSet(t *testing.T) {
	if err := Register(nil); !errors.Is(err, plugin.ErrInvalidDescriptor) {
		t.Fatalf("nil registry error=%v want %v", err, plugin.ErrInvalidDescriptor)
	}
	registry, err := NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if err := Register(registry); err != nil {
		t.Fatalf("same built-in registration is not idempotent: %v", err)
	}
	set := registry.Set()
	want := Descriptors()
	if !reflect.DeepEqual(set.Descriptors(), want) {
		t.Fatalf("registered descriptors=%+v want=%+v", set.Descriptors(), want)
	}
	if set.Empty() || set.Version() == "" {
		t.Fatalf("built-in plugin set is empty or unversioned: %+v", set.Descriptors())
	}
	validators := set.Validators()
	if len(validators) != len(want) {
		t.Fatalf("validator slots=%d want=%d", len(validators), len(want))
	}
	for index, descriptor := range want {
		if descriptor.Kind == plugin.KindValidator {
			if validators[index] == nil {
				t.Fatalf("validator %q has no implementation", descriptor.Name)
			}
			continue
		}
		if validators[index] != nil {
			t.Fatalf("non-validator %q registered a validator", descriptor.Name)
		}
	}
	direct, err := Set()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(direct.Descriptors(), want) || direct.Version() != set.Version() {
		t.Fatalf("Set()=%+v want=%+v", direct.Descriptors(), want)
	}
}

func TestBuiltinValidatorPreservesBaselineLedgerResults(t *testing.T) {
	entry := "../../../testdata/fixtures/semantics/lifo-explicit.bean"
	baseline := snapshot.Build(entry)
	if baseline.Snapshot == nil {
		t.Fatalf("baseline build failed: %+v", baseline.Diagnostics)
	}
	explicitEmpty := snapshot.BuildWithOptions(entry, snapshot.BuildOptions{Plugins: plugin.PluginSet{}})
	if explicitEmpty.Snapshot == nil {
		t.Fatalf("explicit empty plugin build failed: %+v", explicitEmpty.Diagnostics)
	}
	if explicitEmpty.Snapshot.ID != baseline.Snapshot.ID {
		t.Fatalf("empty plugin set changed snapshot ID: %s vs %s", explicitEmpty.Snapshot.ID, baseline.Snapshot.ID)
	}
	if !reflect.DeepEqual(explicitEmpty.Diagnostics, baseline.Diagnostics) ||
		!reflect.DeepEqual(explicitEmpty.Snapshot.Evaluation(), baseline.Snapshot.Evaluation()) ||
		!reflect.DeepEqual(explicitEmpty.Snapshot.Parsed(), baseline.Snapshot.Parsed()) {
		t.Fatal("explicit empty plugin set changed baseline ledger results")
	}

	set, err := Set()
	if err != nil {
		t.Fatal(err)
	}
	built := snapshot.BuildWithOptions(entry, snapshot.BuildOptions{Plugins: set})
	if built.Snapshot == nil {
		t.Fatalf("built-in plugin build failed: %+v", built.Diagnostics)
	}
	if !reflect.DeepEqual(built.Diagnostics, baseline.Diagnostics) {
		t.Fatalf("built-in validator changed diagnostics: %+v vs %+v", built.Diagnostics, baseline.Diagnostics)
	}
	if !reflect.DeepEqual(built.Snapshot.Evaluation(), baseline.Snapshot.Evaluation()) {
		t.Fatal("built-in validator changed evaluated accounting state")
	}
	if !reflect.DeepEqual(built.Snapshot.Parsed(), baseline.Snapshot.Parsed()) {
		t.Fatal("built-in validator changed parsed directives")
	}
	if built.Snapshot.ID == baseline.Snapshot.ID {
		t.Fatal("non-empty built-in plugin set was not bound into snapshot identity")
	}
}

func TestCoreValidatorRejectsInvalidEvaluation(t *testing.T) {
	validator := coreValidator{}
	if got := validator.Validate(plugin.ValidationInput{Evaluation: ledger.Evaluation{Valid: true}}); len(got) != 0 {
		t.Fatalf("valid evaluation produced diagnostics: %+v", got)
	}
	got := validator.Validate(plugin.ValidationInput{Evaluation: ledger.Evaluation{Valid: false}})
	if len(got) != 1 || got[0].Code != "E-PLUGIN-VALIDATOR" || got[0].Severity != diagnostic.Error {
		t.Fatalf("invalid evaluation diagnostics=%+v", got)
	}
	if strings.TrimSpace(got[0].Message) == "" {
		t.Fatal("validator diagnostic has no message")
	}
}
