// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func batchPriceTestLedger(t *testing.T) (entryPath, pricePath string) {
	t.Helper()
	dir := t.TempDir()
	pricePath = filepath.Join(dir, "prices.bean")
	priceBody := "2026-12-17 price USD 7.10 CNY\n2026-12-10 price FUND_019305 1.5000 CNY\n"
	if err := os.WriteFile(pricePath, []byte(priceBody), 0o600); err != nil {
		t.Fatal(err)
	}
	entryPath = filepath.Join(dir, "main.bean")
	entryBody := strings.Join([]string{
		`option "operating_currency" "CNY"`,
		`include "prices.bean"`,
		"2026-01-01 open Assets:Cash CNY",
		"2026-01-01 open Assets:FX USD",
		"2026-01-01 open Assets:Funds FUND_019305",
		"2026-01-01 open Assets:Stock AAPL",
		"2026-01-01 open Equity:Opening",
		"2026-01-02 * \"Init\"",
		"  Assets:Cash 1000 CNY",
		"  Assets:FX 100 USD",
		"  Assets:Funds 500 FUND_019305",
		"  Assets:Stock 10 AAPL",
		"  Equity:Opening",
		"",
	}, "\n")
	if err := os.WriteFile(entryPath, []byte(entryBody), 0o600); err != nil {
		t.Fatal(err)
	}
	return entryPath, pricePath
}

func TestRunPriceStatusOfflineAndNoConfig(t *testing.T) {
	entry, _ := batchPriceTestLedger(t)
	code, out, errOut := runPriceCommand(t, "price", "status", "--date", "2026-12-18", "--json", entry)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	var payload struct {
		Date         string `json:"date"`
		DefaultQuote string `json:"default_quote"`
		MaxAgeDays   int    `json:"max_age_days"`
		Items        []struct {
			Commodity string `json:"commodity"`
			Status    string `json:"status"`
			AgeDays   *int   `json:"age_days"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("unmarshal: %v out=%s", err, out)
	}
	if payload.DefaultQuote != "CNY" || payload.MaxAgeDays != 3 {
		t.Fatalf("payload=%+v", payload)
	}
	byName := make(map[string]string)
	for _, item := range payload.Items {
		byName[item.Commodity] = item.Status
	}
	if byName["USD"] != "OK" || byName["FUND_019305"] != "STALE" || byName["AAPL"] != "MISSING" {
		t.Fatalf("statuses=%+v", byName)
	}
	if _, hasCNY := byName["CNY"]; hasCNY {
		t.Fatalf("base quote currency CNY should be omitted: %+v", byName)
	}
}

func TestRunPriceStatusWithV2RouteConfig(t *testing.T) {
	entry, _ := batchPriceTestLedger(t)
	cfg := `{
  "version": 2,
  "default_quote": "CNY",
  "target": "prices.bean",
  "max_age_days": 3,
  "concurrency": 2,
  "routes": [
    {"pattern": "FUND_*", "source": "eastmoney"},
    {"pattern": "USD", "source": "ecb"}
  ]
}`
	writeRouteConfig(t, filepath.Dir(entry), cfg)
	code, out, errOut := runPriceCommand(t, "price", "status", "--date", "2026-12-18", entry)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	for _, want := range []string{"USD", "ecb", "OK", "FUND_019305", "eastmoney", "STALE", "AAPL", "UNROUTED"} {
		if !strings.Contains(out, want) {
			t.Fatalf("table missing %q:\n%s", want, out)
		}
	}
}

func TestRunPriceUpdateRequiresConfigAndDoesNotNetwork(t *testing.T) {
	entry, _ := batchPriceTestLedger(t)
	code, _, errOut := runPriceCommand(t, "price", "update", "--dry-run", "--date", "2026-12-18", entry)
	if code != 1 || !strings.Contains(errOut, "route config is required") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}

func TestRunPriceUpdateDryRunAndApplyWorkflow(t *testing.T) {
	var ecbCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ecbCalls.Add(1)
		w.Header().Set("Content-Type", "text/csv")
		switch {
		case strings.Contains(r.URL.Path, "D.USD.EUR"):
			fmt.Fprint(w, "KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,1.0000\n")
		case strings.Contains(r.URL.Path, "D.CNY.EUR"):
			fmt.Fprint(w, "KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.CNY.EUR.SP00.A,D,CNY,EUR,2026-12-18,7.2500\n")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	entry, pricePath := batchPriceTestLedger(t)
	origPrice, err := os.ReadFile(pricePath)
	if err != nil {
		t.Fatal(err)
	}
	cfg := `{
  "version": 2,
  "default_quote": "CNY",
  "target": "prices.bean",
  "max_age_days": 3,
  "concurrency": 2,
  "routes": [
    {"pattern": "USD", "source": "ecb"}
  ]
}`
	writeRouteConfig(t, filepath.Dir(entry), cfg)
	cacheDir := t.TempDir()

	// Dry-run fetches and does not write.
	code, out, errOut := runPriceCommand(t,
		"price", "update", "--dry-run", "--json",
		"--date", "2026-12-18",
		"--endpoint", server.URL,
		"--cache-dir", cacheDir,
		entry,
	)
	if code != 0 || errOut != "" {
		t.Fatalf("dry-run code=%d out=%q err=%q", code, out, errOut)
	}
	var preview struct {
		DryRun     bool   `json:"dry_run"`
		SnapshotID string `json:"snapshot_id"`
		Target     string `json:"target"`
		Count      int    `json:"count"`
		Directive  string `json:"directive"`
		Skipped    []struct {
			Commodity string `json:"commodity"`
			Reason    string `json:"reason"`
		} `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		t.Fatalf("unmarshal dry-run: %v out=%s", err, out)
	}
	if !preview.DryRun || preview.Target != "prices.bean" || preview.Count != 1 {
		t.Fatalf("preview=%+v", preview)
	}
	if !strings.Contains(preview.Directive, "2026-12-18 price USD 7.25 CNY") {
		t.Fatalf("directive=%q", preview.Directive)
	}
	afterDryRun, err := os.ReadFile(pricePath)
	if err != nil || string(afterDryRun) != string(origPrice) {
		t.Fatalf("dry-run modified prices.bean")
	}

	// Apply without expected-directive is rejected (exit 2).
	code, _, errOut = runPriceCommand(t,
		"price", "update", "--apply",
		"--date", "2026-12-18",
		"--endpoint", server.URL,
		"--snapshot-id", preview.SnapshotID,
		entry,
	)
	if code != 2 || !strings.Contains(errOut, "--expected-directive") {
		t.Fatalf("missing expected-directive: code=%d err=%q", code, errOut)
	}

	// Apply with wrong expected-directive is rejected and does not write.
	code, _, errOut = runPriceCommand(t,
		"price", "update", "--apply",
		"--date", "2026-12-18",
		"--endpoint", server.URL,
		"--snapshot-id", preview.SnapshotID,
		"--expected-directive", "2026-12-18 price USD 9.99 CNY",
		entry,
	)
	if code != 1 || !strings.Contains(errOut, "expected-directive") {
		t.Fatalf("drift check: code=%d err=%q", code, errOut)
	}

	// Apply with matching snapshot-id and expected-directive succeeds and creates backup.
	code, out, errOut = runPriceCommand(t,
		"price", "update", "--apply",
		"--date", "2026-12-18",
		"--endpoint", server.URL,
		"--snapshot-id", preview.SnapshotID,
		"--expected-directive", strings.TrimSpace(preview.Directive),
		entry,
	)
	if code != 0 || errOut != "" {
		t.Fatalf("apply code=%d out=%q err=%q", code, out, errOut)
	}
	var applied struct {
		Published bool   `json:"published"`
		Backup    string `json:"backup"`
		Target    string `json:"target"`
		Count     int    `json:"count"`
	}
	if err := json.Unmarshal([]byte(out), &applied); err != nil {
		t.Fatalf("unmarshal apply: %v out=%s", err, out)
	}
	if !applied.Published || applied.Target != "prices.bean" || applied.Count != 1 || applied.Backup == "" {
		t.Fatalf("applied=%+v", applied)
	}
	updated, err := os.ReadFile(pricePath)
	if err != nil || !strings.Contains(string(updated), "2026-12-18 price USD 7.25 CNY") {
		t.Fatalf("updated prices.bean=%q err=%v", string(updated), err)
	}

	// Re-running dry-run now skips USD as unchanged.
	code, out, errOut = runPriceCommand(t,
		"price", "update", "--dry-run", "--json",
		"--date", "2026-12-18",
		"--endpoint", server.URL,
		"--cache-dir", cacheDir,
		entry,
	)
	if code != 0 || errOut != "" {
		t.Fatalf("second dry-run code=%d out=%q err=%q", code, out, errOut)
	}
	var second struct {
		Count   int `json:"count"`
		Skipped []struct {
			Commodity string `json:"commodity"`
			Reason    string `json:"reason"`
		} `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(out), &second); err != nil {
		t.Fatal(err)
	}
	if second.Count != 0 {
		t.Fatalf("expected 0 updates on re-run, got %+v", second)
	}
	foundUnchanged := false
	for _, s := range second.Skipped {
		if s.Commodity == "USD" && s.Reason == "unchanged" {
			foundUnchanged = true
		}
	}
	if !foundUnchanged {
		t.Fatalf("expected USD to be skipped as unchanged, got %+v", second.Skipped)
	}
}
