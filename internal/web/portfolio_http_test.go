// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orangecount/internal/snapshot"
)

func setupPortfolioReportServer(t *testing.T) (*Server, *snapshot.Snapshot) {
	t.Helper()
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	content := strings.Join([]string{
		`option "operating_currency" "CNY"`,
		"2026-01-01 open Assets:Cash CNY",
		"2026-01-01 open Assets:Broker AAPL",
		"2026-01-01 open Assets:Other MSFT",
		"2026-01-01 open Equity:Opening",
		`2026-01-02 * "Cash"`,
		"  Assets:Cash 1000 CNY",
		"  Equity:Opening -1000 CNY",
		`2026-01-03 * "Buy AAPL"`,
		"  Assets:Broker 10 AAPL {100 USD}",
		"  Equity:Opening -1000 USD",
		`2026-01-04 * "Buy MSFT"`,
		"  Assets:Other 5 MSFT {50 USD}",
		"  Equity:Opening -250 USD",
		"2026-01-10 price AAPL 120 USD",
		"2026-01-10 price USD 7 CNY",
		"",
	}, "\n")
	if err := os.WriteFile(entry, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	built := snapshot.Build(entry)
	if built.Snapshot == nil {
		t.Fatalf("build diagnostics=%+v", built.Diagnostics)
	}
	server, err := NewServer(Config{Store: snapshot.NewStore(built.Snapshot), Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	return server, built.Snapshot
}

func getPortfolioReport(t *testing.T, server *Server, current *snapshot.Snapshot, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(method, target, nil)
	server.handlePortfolioReport(recorder, request, current)
	return recorder
}

func decodePortfolioReport(t *testing.T, recorder *httptest.ResponseRecorder) portfolioReportResponse {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response portfolioReportResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v body=%s", err, recorder.Body.String())
	}
	return response
}

func TestHandlePortfolioReportSuccess(t *testing.T) {
	server, current := setupPortfolioReportServer(t)
	recorder := getPortfolioReport(t, server, current, http.MethodGet, "/api/v1/reports/portfolio")
	response := decodePortfolioReport(t, recorder)

	if response.SnapshotID != current.ID {
		t.Fatalf("snapshot_id=%q want %q", response.SnapshotID, current.ID)
	}
	if response.Report.ID != "portfolio" || response.Report.Title != "Portfolio" {
		t.Fatalf("report=%+v", response.Report)
	}
	if len(response.Report.Tables) != 3 {
		t.Fatalf("tables=%d want 3", len(response.Report.Tables))
	}
	if classes := response.Report.Tables[2]; classes.ID != "asset_classes" {
		t.Fatalf("third table id=%q want asset_classes", classes.ID)
	}
	positions := response.Report.Tables[0]
	if positions.ID != "positions" {
		t.Fatalf("first table id=%q want positions", positions.ID)
	}
	// Default portfolio covers Assets and Liabilities, with the first
	// operating currency CNY as quote.
	if len(positions.Rows) != 3 {
		t.Fatalf("positions rows=%d want 3: %+v", len(positions.Rows), positions.Rows)
	}
	summary := response.Report.Tables[1]
	if len(summary.Rows) != 1 || summary.Rows[0][0] != "CNY" {
		t.Fatalf("summary rows=%+v", summary.Rows)
	}
}

func TestHandlePortfolioReportFilters(t *testing.T) {
	server, current := setupPortfolioReportServer(t)
	recorder := getPortfolioReport(t, server, current, http.MethodGet,
		"/api/v1/reports/portfolio?date=2026-01-10&currency=CNY&account=Assets:Broker")
	response := decodePortfolioReport(t, recorder)

	positions := response.Report.Tables[0]
	if len(positions.Rows) != 1 {
		t.Fatalf("filtered positions rows=%d want 1: %+v", len(positions.Rows), positions.Rows)
	}
	if positions.Rows[0][0] != "AAPL" {
		t.Fatalf("filtered commodity=%v want AAPL", positions.Rows[0][0])
	}
	summary := response.Report.Tables[1]
	if len(summary.Rows) != 1 || summary.Rows[0][0] != "CNY" {
		t.Fatalf("filtered summary rows=%+v", summary.Rows)
	}
}

func TestHandlePortfolioReportRejectsInvalidRequests(t *testing.T) {
	server, current := setupPortfolioReportServer(t)

	recorder := getPortfolioReport(t, server, current, http.MethodPost, "/api/v1/reports/portfolio")
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status=%d want 405 body=%s", recorder.Code, recorder.Body.String())
	}
	if allow := recorder.Header().Get("Allow"); allow != "GET" {
		t.Fatalf("Allow=%q want GET", allow)
	}

	recorder = getPortfolioReport(t, server, current, http.MethodGet, "/api/v1/reports/portfolio?period=year")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unknown param status=%d want 400 body=%s", recorder.Code, recorder.Body.String())
	}

	recorder = getPortfolioReport(t, server, current, http.MethodGet, "/api/v1/reports/portfolio?date=not-a-date")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid date status=%d want 400 body=%s", recorder.Code, recorder.Body.String())
	}

	recorder = getPortfolioReport(t, server, nil, http.MethodGet, "/api/v1/reports/portfolio")
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil snapshot status=%d want 503 body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestHandlePortfolioReportNewQueryParams(t *testing.T) {
	server, current := setupPortfolioReportServer(t)
	targets := []string{
		"/api/v1/reports/portfolio?exclude_cash=true",
		"/api/v1/reports/portfolio?exclude_cash=false",
		"/api/v1/reports/portfolio?fallback=none",
		"/api/v1/reports/portfolio?fallback=cost",
		"/api/v1/reports/portfolio?targets=A-Shares=40,Funds=30",
		"/api/v1/reports/portfolio?date=2026-01-10&currency=CNY&account=Assets:Broker&exclude_cash=true&fallback=cost&targets=Funds=30",
	}
	for _, target := range targets {
		recorder := getPortfolioReport(t, server, current, http.MethodGet, target)
		decodePortfolioReport(t, recorder)
	}
}

func TestResolvePortfolioTargetsLoadsConfig(t *testing.T) {
	server, current := setupPortfolioReportServer(t)
	configPath := filepath.Join(filepath.Dir(current.EntryPath), portfolioConfigFileName)
	if err := os.WriteFile(configPath, []byte(`{"targets": {"A-Shares": 40, "Funds": 30}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	defaults, err := resolvePortfolioTargets(current.EntryPath, "")
	if err != nil {
		t.Fatalf("resolve defaults: %v", err)
	}
	if len(defaults) != 2 || defaults["A-Shares"] != 40 || defaults["Funds"] != 30 {
		t.Fatalf("default targets=%v want A-Shares=40,Funds=30", defaults)
	}

	override, err := resolvePortfolioTargets(current.EntryPath, "Funds=10")
	if err != nil {
		t.Fatalf("resolve override: %v", err)
	}
	if len(override) != 1 || override["Funds"] != 10 {
		t.Fatalf("override targets=%v want Funds=10", override)
	}

	recorder := getPortfolioReport(t, server, current, http.MethodGet, "/api/v1/reports/portfolio")
	decodePortfolioReport(t, recorder)
}

func TestResolvePortfolioTargetsIgnoresMissingConfig(t *testing.T) {
	_, current := setupPortfolioReportServer(t)
	targets, err := resolvePortfolioTargets(current.EntryPath, "")
	if err != nil {
		t.Fatalf("missing config error=%v want nil", err)
	}
	if len(targets) != 0 {
		t.Fatalf("missing config targets=%v want empty", targets)
	}
}

func TestHandlePortfolioReportRejectsInvalidNewParams(t *testing.T) {
	server, current := setupPortfolioReportServer(t)
	targets := []string{
		"/api/v1/reports/portfolio?exclude_cash=yes",
		"/api/v1/reports/portfolio?exclude_cash=1",
		"/api/v1/reports/portfolio?fallback=market",
		"/api/v1/reports/portfolio?targets=A-Shares",
		"/api/v1/reports/portfolio?targets==40",
		"/api/v1/reports/portfolio?targets=Funds=abc",
		"/api/v1/reports/portfolio?targets=Funds=10,Funds=20",
		"/api/v1/reports/portfolio?targets=Funds=10,",
		"/api/v1/reports/portfolio?unknown=1",
	}
	for _, target := range targets {
		recorder := getPortfolioReport(t, server, current, http.MethodGet, target)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("target=%s status=%d want 400 body=%s", target, recorder.Code, recorder.Body.String())
		}
	}
}

func TestHandlePortfolioReportRejectsCorruptConfig(t *testing.T) {
	server, current := setupPortfolioReportServer(t)
	configPath := filepath.Join(filepath.Dir(current.EntryPath), portfolioConfigFileName)
	if err := os.WriteFile(configPath, []byte(`{"targets": {`), 0o600); err != nil {
		t.Fatal(err)
	}
	recorder := getPortfolioReport(t, server, current, http.MethodGet, "/api/v1/reports/portfolio")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("corrupt config status=%d want 400 body=%s", recorder.Code, recorder.Body.String())
	}
	if _, err := resolvePortfolioTargets(current.EntryPath, ""); err == nil {
		t.Fatalf("corrupt config error=nil want non-nil")
	}
}
