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
	"sync/atomic"
	"testing"
	"time"

	"orangecount/internal/pricebatch"
	"orangecount/internal/snapshot"
)

func setupPriceStatusServer(t *testing.T) (*Server, *snapshot.Snapshot, string) {
	t.Helper()
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	content := strings.Join([]string{
		`option "operating_currency" "CNY"`,
		`option "operating_currency" "USD"`,
		"2026-01-01 open Assets:Cash CNY",
		"2026-01-01 open Assets:FX USD",
		"2026-01-01 open Assets:Stock AAPL",
		"2026-01-01 open Equity:Opening",
		"2026-01-02 * \"Init\"",
		"  Assets:Cash 1000 CNY",
		"  Assets:FX 100 USD",
		"  Assets:Stock 10 AAPL",
		"  Equity:Opening",
		"2026-12-17 price USD 7.18 CNY",
		"2026-12-18 price AAPL 245.50 USD",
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
	return server, built.Snapshot, entry
}

func getPriceStatus(t *testing.T, server *Server, snapshot *snapshot.Snapshot, rawQuery string) *httptest.ResponseRecorder {
	t.Helper()
	target := "/api/v1/prices/status"
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, target, nil)
	server.handlePriceStatus(recorder, request, snapshot)
	return recorder
}

func decodePriceStatus(t *testing.T, recorder *httptest.ResponseRecorder) priceStatusResponse {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response priceStatusResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v body=%s", err, recorder.Body.String())
	}
	return response
}

func TestHandlePriceStatusDefaultState(t *testing.T) {
	server, current, _ := setupPriceStatusServer(t)
	recorder := getPriceStatus(t, server, current, "")
	response := decodePriceStatus(t, recorder)

	if response.SnapshotID != current.ID {
		t.Fatalf("snapshot_id=%q want %q", response.SnapshotID, current.ID)
	}
	if response.Date != time.Now().Format("2006-01-02") {
		t.Fatalf("date=%q want today", response.Date)
	}
	if response.DefaultQuote != "CNY" {
		t.Fatalf("default_quote=%q want CNY", response.DefaultQuote)
	}
	if response.MaxAgeDays != 3 {
		t.Fatalf("max_age_days=%d want 3", response.MaxAgeDays)
	}
	if response.HasConfig {
		t.Fatalf("has_config=true without route config")
	}
	if response.Items == nil {
		t.Fatalf("items must be an array, got null")
	}

	byCommodity := make(map[string]pricebatch.CommodityStatus, len(response.Items))
	for _, item := range response.Items {
		byCommodity[item.Commodity] = item
	}
	if _, ok := byCommodity["CNY"]; ok {
		t.Fatalf("default quote currency CNY should be omitted")
	}
	if got := byCommodity["USD"]; got.QuoteCurrency != "CNY" || got.LastPrice != "7.18" {
		t.Fatalf("USD=%+v", got)
	}
	// Without a route config, AAPL has no CNY price and is reported MISSING.
	if got := byCommodity["AAPL"]; got.Status != pricebatch.StatusMissing || got.QuoteCurrency != "CNY" {
		t.Fatalf("AAPL=%+v", got)
	}

	// An explicit date is echoed and changes freshness evaluation.
	recorder = getPriceStatus(t, server, current, "date=2026-12-18")
	response = decodePriceStatus(t, recorder)
	if response.Date != "2026-12-18" {
		t.Fatalf("date=%q want 2026-12-18", response.Date)
	}
	byCommodity = make(map[string]pricebatch.CommodityStatus, len(response.Items))
	for _, item := range response.Items {
		byCommodity[item.Commodity] = item
	}
	if got := byCommodity["USD"]; got.Status != pricebatch.StatusOK || got.AgeDays == nil || *got.AgeDays != 1 {
		t.Fatalf("USD at 2026-12-18=%+v", got)
	}
}

func TestHandlePriceStatusWithRouteConfig(t *testing.T) {
	server, current, entry := setupPriceStatusServer(t)
	configPath := filepath.Join(filepath.Dir(entry), "orangecount.prices.json")
	configText := `{
		"version": 2,
		"default_quote": "CNY",
		"max_age_days": 3,
		"routes": [
			{"pattern": "USD", "source": "ecb"},
			{"pattern": "AAPL", "source": "yahoo", "quote": "USD"}
		]
	}`
	if err := os.WriteFile(configPath, []byte(configText), 0o600); err != nil {
		t.Fatal(err)
	}
	ledgerBefore, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}

	recorder := getPriceStatus(t, server, current, "date=2026-12-18")
	response := decodePriceStatus(t, recorder)
	if !response.HasConfig {
		t.Fatalf("has_config=false with route config present")
	}
	if response.DefaultQuote != "CNY" || response.MaxAgeDays != 3 || response.Date != "2026-12-18" {
		t.Fatalf("header=%+v", response)
	}
	byCommodity := make(map[string]pricebatch.CommodityStatus, len(response.Items))
	for _, item := range response.Items {
		byCommodity[item.Commodity] = item
	}
	if got := byCommodity["USD"]; got.Status != pricebatch.StatusOK || got.Source != "ecb" || got.AgeDays == nil || *got.AgeDays != 1 {
		t.Fatalf("USD=%+v", got)
	}
	if got := byCommodity["AAPL"]; got.Status != pricebatch.StatusOK || got.QuoteCurrency != "USD" || got.Source != "yahoo" || got.AgeDays == nil || *got.AgeDays != 0 {
		t.Fatalf("AAPL=%+v", got)
	}

	// Query overrides take precedence over route config defaults.
	recorder = getPriceStatus(t, server, current, "date=2026-12-18&quote=USD&max_age_days=0")
	response = decodePriceStatus(t, recorder)
	if response.DefaultQuote != "USD" || response.MaxAgeDays != 0 {
		t.Fatalf("override header=%+v", response)
	}
	byCommodity = make(map[string]pricebatch.CommodityStatus, len(response.Items))
	for _, item := range response.Items {
		byCommodity[item.Commodity] = item
	}
	if _, ok := byCommodity["USD"]; ok {
		t.Fatalf("USD should be omitted when it is the default quote")
	}
	if got := byCommodity["AAPL"]; got.Status != pricebatch.StatusOK || got.QuoteCurrency != "USD" {
		t.Fatalf("AAPL with quote override=%+v", got)
	}

	// The handler must not modify the ledger or route config.
	ledgerAfter, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}
	if string(ledgerAfter) != string(ledgerBefore) {
		t.Fatalf("ledger modified by status handler")
	}
	configAfter, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(configAfter) != configText {
		t.Fatalf("route config modified by status handler")
	}
}

func TestHandlePriceStatusInvalidRouteConfigReturns400(t *testing.T) {
	server, current, entry := setupPriceStatusServer(t)
	configPath := filepath.Join(filepath.Dir(entry), "orangecount.prices.json")
	if err := os.WriteFile(configPath, []byte(`{"version": 2, "default_quote": "CNY", "routes": [{"pattern": "*", "source": "unknown"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	recorder := getPriceStatus(t, server, current, "date=2026-12-18")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s want 400", recorder.Code, recorder.Body.String())
	}
}

func TestHandlePriceStatusInvalidParametersAndMethods(t *testing.T) {
	server, current, _ := setupPriceStatusServer(t)

	badQueries := []struct {
		name  string
		query string
	}{
		{name: "invalid date", query: "date=2026/12/18"},
		{name: "invalid date day", query: "date=2026-02-30"},
		{name: "negative max_age_days", query: "max_age_days=-1"},
		{name: "non-integer max_age_days", query: "max_age_days=abc"},
		{name: "empty max_age_days", query: "max_age_days="},
		{name: "custom endpoint rejected", query: "endpoint=http://127.0.0.1:1/prices"},
		{name: "unknown parameter rejected", query: "source=http"},
	}
	for _, tc := range badQueries {
		t.Run(tc.name, func(t *testing.T) {
			recorder := getPriceStatus(t, server, current, tc.query)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s want 400", recorder.Code, recorder.Body.String())
			}
		})
	}

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead} {
		t.Run(method, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(method, "/api/v1/prices/status", nil)
			server.handlePriceStatus(recorder, request, current)
			if recorder.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status=%d body=%s want 405", recorder.Code, recorder.Body.String())
			}
			if got := recorder.Header().Get("Allow"); got != "GET" {
				t.Fatalf("Allow=%q want GET", got)
			}
		})
	}

	recorder := httptest.NewRecorder()
	server.handlePriceStatus(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/prices/status", nil), nil)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil snapshot status=%d body=%s want 503", recorder.Code, recorder.Body.String())
	}
}

type priceStatusCountingTransport struct {
	calls atomic.Int32
}

func (t *priceStatusCountingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	t.calls.Add(1)
	return nil, os.ErrPermission
}

func TestHandlePriceStatusReadOnlyAndNoNetwork(t *testing.T) {
	server, current, entry := setupPriceStatusServer(t)
	configPath := filepath.Join(filepath.Dir(entry), "orangecount.prices.json")
	configText := `{"version": 2, "default_quote": "CNY", "max_age_days": 3, "routes": [{"pattern": "USD", "source": "ecb"}]}`
	if err := os.WriteFile(configPath, []byte(configText), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(entry)
	beforeEntries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	originalTransport := http.DefaultTransport
	transport := &priceStatusCountingTransport{}
	http.DefaultTransport = transport
	defer func() { http.DefaultTransport = originalTransport }()

	recorder := getPriceStatus(t, server, current, "date=2026-12-18")
	_ = decodePriceStatus(t, recorder)
	if calls := transport.calls.Load(); calls != 0 {
		t.Fatalf("status handler made %d network calls, want 0", calls)
	}

	afterEntries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterEntries) != len(beforeEntries) {
		t.Fatalf("directory entries changed: before=%d after=%d", len(beforeEntries), len(afterEntries))
	}
	for i := range beforeEntries {
		if beforeEntries[i].Name() != afterEntries[i].Name() {
			t.Fatalf("directory entry changed: before=%q after=%q", beforeEntries[i].Name(), afterEntries[i].Name())
		}
	}
	ledgerAfter, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ledgerAfter), "2026-12-18 price AAPL 245.50 USD") {
		t.Fatalf("unexpected ledger content after status request")
	}
	configAfter, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(configAfter) != configText {
		t.Fatalf("route config modified by status handler")
	}
}
