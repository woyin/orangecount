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

func setupDashboardReportServer(t *testing.T) (*Server, *snapshot.Snapshot) {
	t.Helper()
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	content := strings.Join([]string{
		`option "operating_currency" "CNY"`,
		"2026-01-01 open Assets:Cash CNY",
		"2026-01-01 open Liabilities:CreditCard:CMB CNY",
		"2026-01-01 open Income:Salary CNY",
		"2026-01-01 open Expenses:Food CNY",
		"2026-01-01 open Equity:Opening CNY",
		`2026-01-01 * "seed"`,
		"  Assets:Cash 10000 CNY",
		"  Equity:Opening -10000 CNY",
		`2026-02-01 * "salary"`,
		"  Assets:Cash 5000 CNY",
		"  Income:Salary -5000 CNY",
		`2026-02-10 * "food"`,
		"  Expenses:Food 1000 CNY",
		"  Liabilities:CreditCard:CMB -1000 CNY",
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

func getDashboardReport(t *testing.T, server *Server, current *snapshot.Snapshot, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(method, target, nil)
	server.handleDashboardReport(recorder, request, current)
	return recorder
}

func decodeDashboardReport(t *testing.T, recorder *httptest.ResponseRecorder) dashboardReportResponse {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response dashboardReportResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v body=%s", err, recorder.Body.String())
	}
	return response
}

func TestHandleDashboardReportSuccess(t *testing.T) {
	server, current := setupDashboardReportServer(t)
	recorder := getDashboardReport(t, server, current, http.MethodGet, "/api/v1/reports/dashboard")
	response := decodeDashboardReport(t, recorder)

	if response.SnapshotID != current.ID {
		t.Fatalf("snapshot_id=%q want %q", response.SnapshotID, current.ID)
	}
	if response.Dashboard.Month != "2026-02" || response.Dashboard.Currency != "CNY" {
		t.Fatalf("dashboard header=%q/%q", response.Dashboard.Month, response.Dashboard.Currency)
	}
	if response.Dashboard.KPIs.MonthIncome != 5000 || response.Dashboard.KPIs.MonthExpense != 1000 {
		t.Fatalf("dashboard KPIs=%+v", response.Dashboard.KPIs)
	}
	if len(response.Dashboard.CreditCards) != 1 || response.Dashboard.CreditCards[0].Balance != 1000 {
		t.Fatalf("dashboard credit cards=%+v", response.Dashboard.CreditCards)
	}
	if response.Dashboard.Sankey.Nodes == nil || response.Dashboard.TopExpenses == nil {
		t.Fatalf("dashboard collections missing: %+v", response.Dashboard)
	}

	var payload map[string]json.RawMessage
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if _, ok := payload["snapshot_id"]; !ok {
		t.Fatalf("response missing snapshot_id: %s", recorder.Body.String())
	}
	if _, ok := payload["dashboard"]; !ok {
		t.Fatalf("response missing dashboard: %s", recorder.Body.String())
	}
}

func TestHandleDashboardReportParams(t *testing.T) {
	server, current := setupDashboardReportServer(t)
	targets := []string{
		"/api/v1/reports/dashboard?month=2026-02",
		"/api/v1/reports/dashboard?month=2026-02&currency=CNY",
		"/api/v1/reports/dashboard?month=2026-02&period=month",
		"/api/v1/reports/dashboard?month=2026-02&period=year",
		"/api/v1/reports/dashboard?period=YEAR",
	}
	for _, target := range targets {
		recorder := getDashboardReport(t, server, current, http.MethodGet, target)
		response := decodeDashboardReport(t, recorder)
		if response.SnapshotID != current.ID {
			t.Fatalf("%s snapshot_id=%q", target, response.SnapshotID)
		}
	}

	year := decodeDashboardReport(t, getDashboardReport(t, server, current, http.MethodGet,
		"/api/v1/reports/dashboard?month=2026-02&period=year"))
	if year.Dashboard.Period != "year" {
		t.Fatalf("year period=%q want year", year.Dashboard.Period)
	}
}

func TestHandleDashboardReportRejectsInvalidRequests(t *testing.T) {
	server, current := setupDashboardReportServer(t)

	recorder := getDashboardReport(t, server, current, http.MethodPost, "/api/v1/reports/dashboard")
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status=%d want 405 body=%s", recorder.Code, recorder.Body.String())
	}
	if allow := recorder.Header().Get("Allow"); allow != "GET" {
		t.Fatalf("Allow=%q want GET", allow)
	}

	for _, target := range []string{
		"/api/v1/reports/dashboard?unknown=1",
		"/api/v1/reports/dashboard?date=2026-02-01",
		"/api/v1/reports/dashboard?month=2026-2",
		"/api/v1/reports/dashboard?month=2026-13",
		"/api/v1/reports/dashboard?month=2026-02-01",
		"/api/v1/reports/dashboard?period=quarter",
	} {
		recorder = getDashboardReport(t, server, current, http.MethodGet, target)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s status=%d want 400 body=%s", target, recorder.Code, recorder.Body.String())
		}
	}

	recorder = getDashboardReport(t, server, nil, http.MethodGet, "/api/v1/reports/dashboard")
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil snapshot status=%d want 503 body=%s", recorder.Code, recorder.Body.String())
	}
}
