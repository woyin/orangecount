// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package report

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"orangecount/internal/ledger"
	"orangecount/internal/query"
)

const coreReportFixture = `option "operating_currency" "USD"
2000-01-01 open Assets:Cash USD
2000-01-01 open Assets:Broker SH
2000-01-01 open Equity:Opening USD
2000-01-01 open Expenses:Food USD
2000-01-01 commodity SH
2000-01-02 * "seed"
  Assets:Cash 100 USD
  Equity:Opening -100 USD
2000-01-03 * "buy"
  Assets:Broker 2 SH {10 USD}
  Assets:Cash -20 USD
2000-01-04 price SH 15 USD
2000-01-05 * "lunch" #food
  Expenses:Food 5 USD
  Assets:Cash -5 USD
2000-01-06 event "location" "Paris"
2000-02-01 event "location" "London"
2000-01-07 document Assets:Cash "receipt.pdf" #proof ^doc
`

func TestNewCoreRegistryRegistersEveryCoreReportDeterministically(t *testing.T) {
	evaluation := evaluateReportText(t, "core-provider.bean", coreReportFixture)
	registry, err := NewCoreRegistry(*evaluation)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []string{"accounts", "balance-sheet", "commodities", "documents", "events", "holdings", "income-statement", "journal", "portfolio", "prices", "statistics", "trial-balance"}
	if got := CoreReportIDs(); !reflect.DeepEqual(got, wantIDs) {
		t.Fatalf("CoreReportIDs=%v want=%v", got, wantIDs)
	}
	if got := registry.IDs(); !reflect.DeepEqual(got, wantIDs) {
		t.Fatalf("registry IDs=%v want=%v", got, wantIDs)
	}
	for _, id := range wantIDs {
		request := Request{Report: id}
		first, err := registry.Build(request)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if first.ID != id || len(first.Tables) == 0 {
			t.Fatalf("%s report=%+v", id, first)
		}
		wantFirstID := "main"
		if id == "portfolio" {
			wantFirstID = "positions"
		}
		if first.Tables[0].ID != wantFirstID || first.Tables[0].Title == "" {
			t.Fatalf("%s table metadata=%+v", id, first.Tables[0])
		}
		second, err := registry.Build(request)
		if err != nil {
			t.Fatalf("%s second build: %v", id, err)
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
			t.Fatalf("%s builds are not deterministic: %s != %s", id, firstJSON, secondJSON)
		}
	}
	if _, err := registry.Build(Request{Report: "missing"}); err == nil || !strings.Contains(err.Error(), "unknown report") {
		t.Fatalf("unknown report error=%v", err)
	}
}

func TestCoreProvidersMatchBaselineReportsWithoutParameters(t *testing.T) {
	evaluation := evaluateReportText(t, "core-baseline.bean", coreReportFixture)
	registry, err := NewCoreRegistry(*evaluation)
	if err != nil {
		t.Fatal(err)
	}
	baselines := map[string]query.Result{
		"accounts":         Accounts(*evaluation),
		"balance-sheet":    BalanceSheet(*evaluation),
		"commodities":      Commodities(*evaluation),
		"documents":        Documents(*evaluation),
		"events":           Events(*evaluation),
		"holdings":         Holdings(*evaluation),
		"income-statement": IncomeStatement(*evaluation),
		"journal":          Journal(*evaluation),
		"prices":           Prices(*evaluation),
		"statistics":       Statistics(*evaluation),
		"trial-balance":    TrialBalance(*evaluation),
	}
	for id, baseline := range baselines {
		built, err := registry.Build(Request{Report: id})
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		want := TableFromQueryResult(baseline)
		got := built.Tables[0]
		if !reflect.DeepEqual(got.Fields, want.Fields) || !reflect.DeepEqual(got.Rows, want.Rows) {
			t.Fatalf("%s table drifted from baseline\n got=%+v\nwant=%+v", id, got, want)
		}
	}
}

func TestCoreProvidersApplySafeParameters(t *testing.T) {
	evaluation := evaluateReportText(t, "core-params.bean", coreReportFixture)
	registry, err := NewCoreRegistry(*evaluation)
	if err != nil {
		t.Fatal(err)
	}
	build := func(t *testing.T, id string, params map[string]string) Table {
		t.Helper()
		built, err := registry.Build(Request{Report: id, Params: params})
		if err != nil {
			t.Fatalf("%s %v: %v", id, params, err)
		}
		return built.Tables[0]
	}

	journal := build(t, "journal", map[string]string{"from": "2000-01-05", "to": "2000-01-05"})
	if len(journal.Rows) != 2 {
		t.Fatalf("journal date range rows=%d want 2", len(journal.Rows))
	}
	for _, row := range journal.Rows {
		if row[0] != "2000-01-05" {
			t.Fatalf("journal date range leaked row=%+v", row)
		}
	}
	tagged := build(t, "journal", map[string]string{"tag": "FOOD", "filter": "narration:lunch"})
	if len(tagged.Rows) != 2 {
		t.Fatalf("journal tag/filter rows=%d want 2", len(tagged.Rows))
	}
	seedOnly := build(t, "journal", map[string]string{"narration": "seed"})
	if len(seedOnly.Rows) != 2 {
		t.Fatalf("journal narration rows=%d want 2", len(seedOnly.Rows))
	}

	assets := build(t, "accounts", map[string]string{"account": "Assets"})
	if len(assets.Rows) != 2 {
		t.Fatalf("accounts account filter rows=%d want 2", len(assets.Rows))
	}
	for _, row := range assets.Rows {
		account, _ := row[0].(string)
		if account != "Assets:Cash" && account != "Assets:Broker" {
			t.Fatalf("accounts account filter leaked %q", account)
		}
	}

	januaryEvents := build(t, "events", map[string]string{"time": "2000-01"})
	if len(januaryEvents.Rows) != 1 || januaryEvents.Rows[0][2] != "Paris" {
		t.Fatalf("events time filter=%+v", januaryEvents.Rows)
	}
	quarterEvents := build(t, "events", map[string]string{"time": "2000-Q1"})
	if len(quarterEvents.Rows) != 2 {
		t.Fatalf("events quarter filter rows=%d want 2", len(quarterEvents.Rows))
	}
	latestMonth := build(t, "events", map[string]string{"period": "month"})
	if len(latestMonth.Rows) != 1 || latestMonth.Rows[0][2] != "London" {
		t.Fatalf("events period filter=%+v", latestMonth.Rows)
	}

	holdings := build(t, "holdings", map[string]string{"as_of": "2000-01-04", "valuation": "market-value", "currency": "USD"})
	holdingsJSON, err := json.Marshal(holdings)
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{`"SH"`, `"2"`, `"30"`, `"USD"`, `"market"`} {
		if !strings.Contains(string(holdingsJSON), needle) {
			t.Fatalf("holdings market valuation missing %s: %s", needle, holdingsJSON)
		}
	}
	aggregated := build(t, "holdings", map[string]string{"aggregation": "by_commodity"})
	if len(aggregated.Fields) != 4 || aggregated.Fields[0].Name != "currency" {
		t.Fatalf("holdings aggregation fields=%+v", aggregated.Fields)
	}
}

func TestCoreProvidersRejectInvalidParameters(t *testing.T) {
	evaluation := evaluateReportText(t, "core-errors.bean", coreReportFixture)
	registry, err := NewCoreRegistry(*evaluation)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		report string
		params map[string]string
		want   string
	}{
		{name: "unknown parameter", report: "accounts", params: map[string]string{"bogus": "1"}, want: "unsupported parameter"},
		{name: "invalid filter", report: "accounts", params: map[string]string{"filter": "("}, want: "invalid filter"},
		{name: "invalid period", report: "accounts", params: map[string]string{"period": "week"}, want: "invalid period filter"},
		{name: "relative time", report: "accounts", params: map[string]string{"time": "year"}, want: "invalid time filter"},
		{name: "bad quarter", report: "accounts", params: map[string]string{"time": "2025-Q5"}, want: "invalid time filter"},
		{name: "bad journal from", report: "journal", params: map[string]string{"from": "tomorrow"}, want: "invalid from date"},
		{name: "journal reversed range", report: "journal", params: map[string]string{"from": "2000-02-01", "to": "2000-01-01"}, want: "must not be after"},
		{name: "bad holdings valuation", report: "holdings", params: map[string]string{"valuation": "units"}, want: "invalid valuation"},
		{name: "bad holdings as-of", report: "holdings", params: map[string]string{"as_of": "2000-13-01"}, want: "invalid as-of date"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := registry.Build(Request{Report: tc.report, Params: tc.params}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Build(%s, %v) error=%v want substring %q", tc.report, tc.params, err, tc.want)
			}
		})
	}
}

func TestCoreTrialBalanceProviderSupportsWebTreeCompatibilityView(t *testing.T) {
	evaluation := evaluateReportText(t, "core-trial-tree.bean", coreReportFixture)
	registry, err := NewCoreRegistry(*evaluation)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := registry.Build(Request{Report: "trial-balance", Params: map[string]string{"view": "tree"}})
	if err != nil {
		t.Fatal(err)
	}
	wantTree := TableFromQueryResult(TrialBalanceTree(*evaluation))
	if !reflect.DeepEqual(tree.Tables[0].Fields, wantTree.Fields) || !reflect.DeepEqual(tree.Tables[0].Rows, wantTree.Rows) {
		t.Fatalf("trial-balance tree view drifted from baseline\n got=%+v\nwant=%+v", tree.Tables[0], wantTree)
	}
	filtered, err := registry.Build(Request{Report: "trial-balance", Params: map[string]string{"view": "tree", "account": "Assets"}})
	if err != nil {
		t.Fatal(err)
	}
	wantFiltered := TableFromQueryResult(Filter(TrialBalanceTree(*evaluation), Filters{Account: "Assets"}))
	if !reflect.DeepEqual(filtered.Tables[0].Rows, wantFiltered.Rows) {
		t.Fatalf("trial-balance tree view ignored filters: %+v", filtered.Tables[0].Rows)
	}
	flat, err := registry.Build(Request{Report: "trial-balance", Params: map[string]string{"view": "flat"}})
	if err != nil {
		t.Fatal(err)
	}
	wantFlat := TableFromQueryResult(TrialBalance(*evaluation))
	if !reflect.DeepEqual(flat.Tables[0].Fields, wantFlat.Fields) || !reflect.DeepEqual(flat.Tables[0].Rows, wantFlat.Rows) {
		t.Fatalf("trial-balance flat view drifted from baseline: %+v", flat.Tables[0])
	}
	if _, err := registry.Build(Request{Report: "trial-balance", Params: map[string]string{"view": "bogus"}}); err == nil || !strings.Contains(err.Error(), "unsupported view") {
		t.Fatalf("invalid trial-balance view error=%v", err)
	}
	if _, err := registry.Build(Request{Report: "accounts", Params: map[string]string{"view": "tree"}}); err == nil || !strings.Contains(err.Error(), "unsupported parameter") {
		t.Fatalf("view parameter accepted for accounts: %v", err)
	}
}

func TestCoreProvidersKeepEvaluationUnchanged(t *testing.T) {
	evaluation := evaluateReportText(t, "core-immutable.bean", coreReportFixture)
	before := Accounts(*evaluation)
	registry, err := NewCoreRegistry(*evaluation)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Build(Request{Report: "holdings", Params: map[string]string{"valuation": "market-value"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Build(Request{Report: "journal", Params: map[string]string{"from": "2000-01-05", "to": "2000-01-05"}}); err != nil {
		t.Fatal(err)
	}
	after := Accounts(*evaluation)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("evaluation changed after provider builds:\nbefore=%+v\nafter=%+v", before, after)
	}
	for _, row := range after.Rows {
		if _, ok := row["balance"].(ledger.Decimal); !ok {
			t.Fatalf("balance type changed=%T", row["balance"])
		}
	}
}
