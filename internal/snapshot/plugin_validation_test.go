// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package snapshot

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"orangecount/internal/diagnostic"
	"orangecount/internal/ledger"
	"orangecount/internal/plugin"
	"orangecount/internal/source"
)

type pluginValidatorFunc func(plugin.ValidationInput) []diagnostic.Diagnostic

func (f pluginValidatorFunc) Validate(input plugin.ValidationInput) []diagnostic.Diagnostic {
	return f(input)
}

type pluginEntry struct {
	descriptor plugin.Descriptor
	validator  plugin.Validator
}

func buildPluginSetFrom(t *testing.T, entries ...pluginEntry) plugin.PluginSet {
	t.Helper()
	registry := plugin.NewRegistry()
	for _, entry := range entries {
		if err := registry.Register(entry.descriptor, entry.validator); err != nil {
			t.Fatalf("register %s: %v", entry.descriptor.Name, err)
		}
	}
	return registry.Set()
}

func diagnosticsWithCode(list []diagnostic.Diagnostic, code string) []diagnostic.Diagnostic {
	var out []diagnostic.Diagnostic
	for _, d := range list {
		if d.Code == code {
			out = append(out, d)
		}
	}
	return out
}

func writeSnapshotLedger(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPluginValidatorWarningKeepsSnapshotAndBaselineAccounting(t *testing.T) {
	entry := "../../testdata/fixtures/semantics/lifo-explicit.bean"
	baseline := Build(entry)
	if baseline.Snapshot == nil {
		t.Fatalf("baseline build failed: %+v", baseline.Diagnostics)
	}
	warningSet := buildPluginSetFrom(t, pluginEntry{
		descriptor: testPluginDescriptor("example.warning", "1.0.0"),
		validator: pluginValidatorFunc(func(plugin.ValidationInput) []diagnostic.Diagnostic {
			return []diagnostic.Diagnostic{diagnostic.New("W-PLUGIN-TEST", diagnostic.Warning, source.Span{Start: 1, StartLine: 1, StartColumn: 1}, "validator warning")}
		}),
	})
	warned := BuildWithOptions(entry, BuildOptions{Plugins: warningSet})
	if warned.Snapshot == nil {
		t.Fatalf("warning blocked snapshot: %+v", warned.Diagnostics)
	}
	got := diagnosticsWithCode(warned.Diagnostics, "W-PLUGIN-TEST")
	if len(got) != 1 || got[0].Severity != diagnostic.Warning {
		t.Fatalf("build warning diagnostics=%+v", got)
	}
	if got := diagnosticsWithCode(warned.Snapshot.Diagnostics(), "W-PLUGIN-TEST"); len(got) != 1 {
		t.Fatalf("snapshot warning diagnostics=%+v", got)
	}
	if warned.Snapshot.ID == baseline.Snapshot.ID {
		t.Fatal("plugin set was not bound into the snapshot identity")
	}
	if !reflect.DeepEqual(warned.Snapshot.Evaluation().Accounts, baseline.Snapshot.Evaluation().Accounts) ||
		!reflect.DeepEqual(warned.Snapshot.Evaluation().Entries, baseline.Snapshot.Evaluation().Entries) {
		t.Fatal("warning validator changed accounting results")
	}

	errorSet := buildPluginSetFrom(t, pluginEntry{
		descriptor: testPluginDescriptor("example.error", "1.0.0"),
		validator: pluginValidatorFunc(func(plugin.ValidationInput) []diagnostic.Diagnostic {
			return []diagnostic.Diagnostic{diagnostic.New("E-PLUGIN-TEST", diagnostic.Error, source.Span{Start: 1, StartLine: 1, StartColumn: 1}, "validator error")}
		}),
	})
	blocked := BuildWithOptions(entry, BuildOptions{Plugins: errorSet})
	if blocked.Snapshot != nil {
		t.Fatal("validator error published a snapshot")
	}
	if blocked.Graph == nil {
		t.Fatal("failed plugin build lost its source graph")
	}
	if got := diagnosticsWithCode(blocked.Diagnostics, "E-PLUGIN-TEST"); len(got) != 1 || got[0].Severity != diagnostic.Error {
		t.Fatalf("build error diagnostics=%+v", got)
	}
}

func TestPluginValidatorExecutionOrderIsDeterministic(t *testing.T) {
	entry := "../../testdata/fixtures/semantics/lifo-explicit.bean"
	build := func(t *testing.T, calls *[]string, registrations []string) BuildResult {
		t.Helper()
		entries := make([]pluginEntry, 0, len(registrations))
		for _, label := range registrations {
			label := label
			entries = append(entries, pluginEntry{
				descriptor: testPluginDescriptor("example."+label, "1.0.0"),
				validator: pluginValidatorFunc(func(plugin.ValidationInput) []diagnostic.Diagnostic {
					*calls = append(*calls, label)
					return []diagnostic.Diagnostic{diagnostic.New("W-PLUGIN-ORDER", diagnostic.Warning, source.Span{Start: 1, StartLine: 1, StartColumn: 1}, label)}
				}),
			})
		}
		return BuildWithOptions(entry, BuildOptions{Plugins: buildPluginSetFrom(t, entries...)})
	}

	var firstCalls []string
	first := build(t, &firstCalls, []string{"beta", "alpha"})
	if first.Snapshot == nil {
		t.Fatalf("first build failed: %+v", first.Diagnostics)
	}
	if want := []string{"alpha", "beta"}; !reflect.DeepEqual(firstCalls, want) {
		t.Fatalf("validator call order=%v want=%v", firstCalls, want)
	}
	firstDiagnostics := diagnosticsWithCode(first.Diagnostics, "W-PLUGIN-ORDER")
	if len(firstDiagnostics) != 2 || firstDiagnostics[0].Message != "alpha" || firstDiagnostics[1].Message != "beta" {
		t.Fatalf("ordered diagnostics=%+v", firstDiagnostics)
	}

	var secondCalls []string
	second := build(t, &secondCalls, []string{"alpha", "beta"})
	if second.Snapshot == nil {
		t.Fatalf("second build failed: %+v", second.Diagnostics)
	}
	if !reflect.DeepEqual(secondCalls, firstCalls) {
		t.Fatalf("registration order changed execution order: %v vs %v", secondCalls, firstCalls)
	}
	if second.Snapshot.ID != first.Snapshot.ID {
		t.Fatalf("snapshot ID depends on registration order: %s vs %s", second.Snapshot.ID, first.Snapshot.ID)
	}
	secondDiagnostics := diagnosticsWithCode(second.Diagnostics, "W-PLUGIN-ORDER")
	if !reflect.DeepEqual(secondDiagnostics, firstDiagnostics) {
		t.Fatalf("diagnostics depend on registration order: %+v vs %+v", secondDiagnostics, firstDiagnostics)
	}
}

func TestPluginValidatorReceivesDefensiveInputCopies(t *testing.T) {
	entry := "../../testdata/fixtures/semantics/lifo-explicit.bean"
	graph, err := source.LoadGraph(entry)
	if err != nil {
		t.Fatal(err)
	}
	originalData := append([]byte(nil), graph.File(graph.Entry).Data...)
	baseline := BuildGraphWithOptions(graph, BuildOptions{})
	if baseline.Snapshot == nil {
		t.Fatalf("baseline build failed: %+v", baseline.Diagnostics)
	}

	set := buildPluginSetFrom(t,
		pluginEntry{
			descriptor: testPluginDescriptor("example.a.mutator", "1.0.0"),
			validator: pluginValidatorFunc(func(input plugin.ValidationInput) []diagnostic.Diagnostic {
				if input.Graph != nil {
					for _, id := range input.Graph.Order {
						if file := input.Graph.File(id); file != nil && len(file.Data) > 0 {
							file.Data[0] = 'X'
						}
					}
					for id := range input.Graph.Files {
						delete(input.Graph.Files, id)
					}
					input.Graph.Order = nil
				}
				for id, file := range input.Parsed {
					if file != nil {
						file.Directives = nil
					}
					delete(input.Parsed, id)
				}
				input.Evaluation.Accounts["Assets:Cash"] = ledger.AccountState{Name: "mutated"}
				delete(input.Evaluation.Accounts, "Income:Gains")
				input.Evaluation.Options["operating_currency"] = "mutated"
				input.Evaluation.Entries = nil
				input.Evaluation.Valid = false
				return nil
			}),
		},
		pluginEntry{
			descriptor: testPluginDescriptor("example.b.observer", "1.0.0"),
			validator: pluginValidatorFunc(func(input plugin.ValidationInput) []diagnostic.Diagnostic {
				var violations []string
				if input.Graph == nil || input.Graph.File(input.Graph.Entry) == nil {
					violations = append(violations, "graph missing")
				} else if string(input.Graph.File(input.Graph.Entry).Data) != string(originalData) {
					violations = append(violations, "graph data mutated")
				}
				if input.Graph != nil && len(input.Graph.Files) != len(baseline.Graph.Files) {
					violations = append(violations, "graph files mutated")
				}
				if len(input.Parsed) != len(baseline.Snapshot.Parsed()) {
					violations = append(violations, "parsed files mutated")
				}
				if !input.Evaluation.Valid {
					violations = append(violations, "evaluation validity mutated")
				}
				if state, ok := input.Evaluation.Accounts["Assets:Cash"]; !ok || state.Name == "mutated" {
					violations = append(violations, "account mutated")
				}
				if _, ok := input.Evaluation.Accounts["Income:Gains"]; !ok {
					violations = append(violations, "account deleted")
				}
				if input.Evaluation.Options["operating_currency"] == "mutated" {
					violations = append(violations, "option mutated")
				}
				if len(input.Evaluation.Entries) == 0 {
					violations = append(violations, "entries mutated")
				}
				if len(violations) > 0 {
					return []diagnostic.Diagnostic{diagnostic.New("E-PLUGIN-INPUT", diagnostic.Error, source.Span{}, strings.Join(violations, "; "))}
				}
				return nil
			}),
		},
	)

	result := BuildGraphWithOptions(graph, BuildOptions{Plugins: set})
	if result.Snapshot == nil {
		t.Fatalf("mutating validator affected the build: %+v", result.Diagnostics)
	}
	if got := string(graph.File(graph.Entry).Data); got != string(originalData) {
		t.Fatal("validator mutated the caller's source graph")
	}
	if !reflect.DeepEqual(result.Snapshot.Evaluation().Accounts, baseline.Snapshot.Evaluation().Accounts) {
		t.Fatal("validator mutated published accounting results")
	}
	if !reflect.DeepEqual(result.Snapshot.Parsed(), baseline.Snapshot.Parsed()) {
		t.Fatal("validator mutated published parsed directives")
	}
}

func TestStoreReloadAndPublishBindPluginSet(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	valid := `2000-01-01 open Assets:Cash USD
2000-01-01 open Equity:Opening USD
2000-01-02 * "opening"
  Assets:Cash 1 USD
  Equity:Opening -1 USD
`
	writeSnapshotLedger(t, entry, valid)

	pluginSet := buildPluginSetFrom(t,
		pluginEntry{
			descriptor: testPluginDescriptor("example.warning", "1.0.0"),
			validator: pluginValidatorFunc(func(plugin.ValidationInput) []diagnostic.Diagnostic {
				return []diagnostic.Diagnostic{diagnostic.New("W-PLUGIN-RELOAD", diagnostic.Warning, source.Span{Start: 1, StartLine: 1, StartColumn: 1})}
			}),
		},
		pluginEntry{
			descriptor: testPluginDescriptor("example.forbidden", "1.0.0"),
			validator: pluginValidatorFunc(func(input plugin.ValidationInput) []diagnostic.Diagnostic {
				if _, ok := input.Evaluation.Accounts["Assets:Forbidden"]; ok {
					return []diagnostic.Diagnostic{diagnostic.New("E-PLUGIN-FORBIDDEN", diagnostic.Error, source.Span{Start: 1, StartLine: 1, StartColumn: 1})}
				}
				return nil
			}),
		},
	)

	initial := BuildWithOptions(entry, BuildOptions{Plugins: pluginSet})
	if initial.Snapshot == nil {
		t.Fatalf("initial build failed: %+v", initial.Diagnostics)
	}
	if got := diagnosticsWithCode(initial.Diagnostics, "W-PLUGIN-RELOAD"); len(got) != 1 {
		t.Fatalf("initial warning diagnostics=%+v", got)
	}
	store := NewStore(initial.Snapshot)

	implicit := store.Reload(entry, BuildOptions{})
	if implicit.Snapshot == nil || implicit.Snapshot.ID != initial.Snapshot.ID {
		t.Fatalf("implicit reload changed plugin-bound snapshot: %+v", implicit.Diagnostics)
	}
	if got := diagnosticsWithCode(implicit.Diagnostics, "W-PLUGIN-RELOAD"); len(got) != 1 {
		t.Fatalf("implicit reload dropped plugin set: %+v", implicit.Diagnostics)
	}
	explicit := store.Reload(entry, BuildOptions{Evaluation: initial.Snapshot.EvalOptions()})
	if explicit.Snapshot == nil {
		t.Fatalf("explicit profile reload failed: %+v", explicit.Diagnostics)
	}
	if got := diagnosticsWithCode(explicit.Diagnostics, "W-PLUGIN-RELOAD"); len(got) != 1 {
		t.Fatalf("explicit profile reload dropped plugin set: %+v", explicit.Diagnostics)
	}

	currentBeforeFailure := store.Current()
	writeSnapshotLedger(t, entry, valid+"2000-01-01 open Assets:Forbidden USD\n")
	failed := store.Reload(entry, BuildOptions{})
	if failed.Snapshot != nil {
		t.Fatal("plugin error published a reload snapshot")
	}
	if got := diagnosticsWithCode(failed.Diagnostics, "E-PLUGIN-FORBIDDEN"); len(got) != 1 || got[0].Severity != diagnostic.Error {
		t.Fatalf("failed reload diagnostics=%+v", got)
	}
	if store.Current() != currentBeforeFailure {
		t.Fatal("failed plugin reload replaced the current snapshot")
	}
	if got := diagnosticsWithCode(store.Diagnostics(), "E-PLUGIN-FORBIDDEN"); len(got) != 1 {
		t.Fatalf("store diagnostics lost failed plugin error: %+v", got)
	}
	if store.LatestGraph() == nil {
		t.Fatal("store lost the attempted graph after plugin failure")
	}

	writeSnapshotLedger(t, entry, valid)
	recovered := store.Reload(entry, BuildOptions{})
	if recovered.Snapshot == nil || recovered.Snapshot.ID != initial.Snapshot.ID {
		t.Fatalf("reload did not recover after plugin error cleared: %+v", recovered.Diagnostics)
	}
	if got := diagnosticsWithCode(recovered.Diagnostics, "W-PLUGIN-RELOAD"); len(got) != 1 {
		t.Fatalf("recovered reload lost warning: %+v", recovered.Diagnostics)
	}

	unbound := BuildWithOptions(entry, BuildOptions{}).Snapshot
	if unbound == nil {
		t.Fatal("baseline build failed")
	}
	if store.Publish(unbound, nil) {
		t.Fatal("store published a snapshot with a different plugin set")
	}
	otherSet := buildPluginSetFrom(t, pluginEntry{
		descriptor: testPluginDescriptor("example.warning", "2.0.0"),
		validator: pluginValidatorFunc(func(plugin.ValidationInput) []diagnostic.Diagnostic {
			return nil
		}),
	})
	other := BuildWithOptions(entry, BuildOptions{Plugins: otherSet}).Snapshot
	if other == nil {
		t.Fatal("other plugin build failed")
	}
	if store.Publish(other, nil) {
		t.Fatal("store published a snapshot with a changed plugin version")
	}
	matching := BuildWithOptions(entry, BuildOptions{Plugins: pluginSet}).Snapshot
	if matching == nil {
		t.Fatal("matching plugin build failed")
	}
	if !store.Publish(matching, matching.Diagnostics()) || store.Current() != matching {
		t.Fatal("store rejected a snapshot with the bound plugin set")
	}

	switched := store.Reload(entry, BuildOptions{Plugins: otherSet})
	if switched.Err == nil || switched.Snapshot != nil {
		t.Fatalf("plugin switch reload=%+v", switched)
	}
	if store.Current() != matching {
		t.Fatal("rejected plugin switch changed the current snapshot")
	}
}

func TestEmptyPluginSetMatchesBaselineDiagnosticsAndEvaluation(t *testing.T) {
	entry := "../../testdata/fixtures/semantics/lifo-explicit.bean"
	baseline := Build(entry)
	explicit := BuildWithOptions(entry, BuildOptions{Plugins: plugin.PluginSet{}})
	if baseline.Snapshot == nil || explicit.Snapshot == nil {
		t.Fatalf("build failed: %+v / %+v", baseline.Diagnostics, explicit.Diagnostics)
	}
	if baseline.Snapshot.ID != explicit.Snapshot.ID {
		t.Fatalf("empty plugin set changed snapshot ID: %s vs %s", explicit.Snapshot.ID, baseline.Snapshot.ID)
	}
	if !reflect.DeepEqual(baseline.Diagnostics, explicit.Diagnostics) {
		t.Fatalf("empty plugin set changed diagnostics: %+v vs %+v", explicit.Diagnostics, baseline.Diagnostics)
	}
	if !reflect.DeepEqual(baseline.Snapshot.Evaluation(), explicit.Snapshot.Evaluation()) {
		t.Fatal("empty plugin set changed evaluated accounting state")
	}
	if !reflect.DeepEqual(baseline.Snapshot.Parsed(), explicit.Snapshot.Parsed()) {
		t.Fatal("empty plugin set changed parsed directives")
	}
}
