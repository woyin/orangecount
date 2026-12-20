// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"orangecount/internal/report"
	"orangecount/internal/snapshot"
)

const providerReportFixture = `option "operating_currency" "USD"
2000-01-01 open Assets:Cash USD
2000-01-01 open Assets:Bank USD
2000-01-01 open Assets:Broker SH
2000-01-01 open Equity:Opening USD
2000-01-01 open Income:Salary USD
2000-01-01 open Expenses:Food USD
2000-01-01 commodity SH
2000-01-02 * "seed" #seed
  Assets:Cash 100 USD
  Equity:Opening -100 USD
2000-01-03 * "payday" #income
  Assets:Bank 50 USD
  Income:Salary -50 USD
2000-01-04 * "buy" #invest
  Assets:Broker 2 SH {10 USD}
  Assets:Cash -20 USD
2000-01-05 price SH 15 USD
2000-01-06 * "lunch" #food ^receipt
  Expenses:Food 5 USD
  Assets:Cash -5 USD
`

func newProviderReportServer(t *testing.T) (*Server, *snapshot.Snapshot) {
	t.Helper()
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	if err := os.WriteFile(entry, []byte(providerReportFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	built := snapshot.Build(entry)
	if built.Snapshot == nil || built.Err != nil {
		t.Fatalf("build diagnostics=%+v err=%v", built.Diagnostics, built.Err)
	}
	server, err := NewServer(Config{Store: snapshot.NewStore(built.Snapshot), Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	return server, built.Snapshot
}

// TestReportAPIAndFavaAdapterMatchCoreProviderResults proves both web report
// surfaces serve the migrated reports through the same core Provider registry
// used by the report CLI, preserving columns and row values.
func TestReportAPIAndFavaAdapterMatchCoreProviderResults(t *testing.T) {
	server, current := newProviderReportServer(t)
	registry, err := report.NewCoreRegistry(current.Evaluation())
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		path    string
		request report.Request
	}{
		{
			name:    "accounts filtered",
			path:    "/api/v1/reports/accounts?account=Assets&time=2000",
			request: report.Request{Report: "accounts", Params: map[string]string{"account": "Assets", "time": "2000"}},
		},
		{
			name:    "accounts alias",
			path:    "/api/v1/reports/account",
			request: report.Request{Report: "accounts"},
		},
		{
			name:    "balance sheet",
			path:    "/api/v1/reports/balance-sheet?account=Assets",
			request: report.Request{Report: "balance-sheet", Params: map[string]string{"account": "Assets"}},
		},
		{
			name:    "income statement period and time",
			path:    "/api/v1/reports/income-statement?period=year&time=2000",
			request: report.Request{Report: "income-statement", Params: map[string]string{"period": "year", "time": "2000"}},
		},
		{
			name:    "trial balance compatibility tree view",
			path:    "/api/v1/reports/trial-balance?period=year&time=2000",
			request: report.Request{Report: "trial-balance", Params: map[string]string{"period": "year", "time": "2000", "view": "tree"}},
		},
		{
			name:    "journal range and filters",
			path:    "/api/v1/reports/journal?from=2000-01-04&to=2000-01-06&tag=food&filter=narration%3Alunch",
			request: report.Request{Report: "journal", Params: map[string]string{"from": "2000-01-04", "to": "2000-01-06", "tag": "food", "filter": "narration:lunch"}},
		},
		{
			name:    "fava adapter balance sheet",
			path:    "/__orangecount/fava/reports/balance-sheet?period=year&time=2000",
			request: report.Request{Report: "balance-sheet", Params: map[string]string{"period": "year", "time": "2000"}},
		},
		{
			name:    "fava adapter journal",
			path:    "/__orangecount/fava/reports/journal?account=Assets%3ACash&filter=narration%3Alunch",
			request: report.Request{Report: "journal", Params: map[string]string{"account": "Assets:Cash", "filter": "narration:lunch"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := get(t, server, tc.path)
			if response.Code != http.StatusOK {
				t.Fatalf("status=%d body=%q", response.Code, response.Body.String())
			}
			built, err := registry.Build(tc.request)
			if err != nil {
				t.Fatal(err)
			}
			providerResult, err := report.QueryResultFromReport(built)
			if err != nil {
				t.Fatal(err)
			}
			providerResult = redactQueryPaths(providerResult, current.Graph())
			expectedJSON, err := json.Marshal(report.Present(providerResult))
			if err != nil {
				t.Fatal(err)
			}
			var expected struct {
				Columns any `json:"columns"`
				Rows    any `json:"rows"`
			}
			if err := json.Unmarshal(expectedJSON, &expected); err != nil {
				t.Fatal(err)
			}
			actual := extractReportColumnsRows(t, response.Body.Bytes())
			if !reflect.DeepEqual(actual, expected) {
				t.Fatalf("web result drifted from core provider\n actual=%s\n expected=%s\n body=%s", mustJSON(t, actual), mustJSON(t, expected), response.Body.String())
			}
		})
	}
}

func extractReportColumnsRows(t *testing.T, body []byte) struct {
	Columns any `json:"columns"`
	Rows    any `json:"rows"`
} {
	t.Helper()
	var direct struct {
		Columns any `json:"columns"`
		Rows    any `json:"rows"`
	}
	if err := json.Unmarshal(body, &direct); err == nil && direct.Columns != nil && direct.Rows != nil {
		return direct
	}
	var envelope struct {
		Data struct {
			Columns any `json:"columns"`
			Rows    any `json:"rows"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("body=%s err=%v", body, err)
	}
	return struct {
		Columns any `json:"columns"`
		Rows    any `json:"rows"`
	}{Columns: envelope.Data.Columns, Rows: envelope.Data.Rows}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestProviderBackedReportsResolveRelativeTimeFilters keeps the Fava edge
// vocabulary working even though providers require deterministic explicit
// prefixes for their Request parameters.
func TestProviderBackedReportsResolveRelativeTimeFilters(t *testing.T) {
	server, _ := newProviderReportServer(t)
	for _, path := range []string{
		"/api/v1/reports/accounts?time=month",
		"/api/v1/reports/journal?time=year",
		"/api/v1/reports/balance-sheet?time=month&period=month",
		"/api/v1/reports/income-statement?time=year&period=year",
		"/api/v1/reports/trial-balance?time=month&period=month",
	} {
		response := get(t, server, path)
		if response.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%q", path, response.Code, response.Body.String())
		}
	}
}

// TestTrialBalanceWebResponseKeepsHierarchyColumns pins the compatibility
// adapter: migrating trial-balance to the Provider registry must not drop the
// explicit ancestor columns the Fava-facing report API already shipped.
func TestTrialBalanceWebResponseKeepsHierarchyColumns(t *testing.T) {
	server, _ := newProviderReportServer(t)
	response := get(t, server, "/api/v1/reports/trial-balance")
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%q", response.Code, response.Body.String())
	}
	var payload struct {
		Columns []string `json:"columns"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	want := []string{"account", "currency", "balance", "own_balance", "total_balance", "_tree_depth", "_tree_parent", "_tree_has_child", "_tree_role", "_tree_has_direct", "_tree_explicit"}
	if !reflect.DeepEqual(payload.Columns, want) {
		t.Fatalf("columns=%v want=%v", payload.Columns, want)
	}
}
