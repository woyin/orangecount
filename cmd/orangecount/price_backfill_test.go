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

func backfillTestLedger(t *testing.T, priceBody string) (entryPath, pricePath string) {
	t.Helper()
	dir := t.TempDir()
	pricePath = filepath.Join(dir, "prices.bean")
	if err := os.WriteFile(pricePath, []byte(priceBody), 0o600); err != nil {
		t.Fatal(err)
	}
	entryPath = filepath.Join(dir, "main.bean")
	entryBody := strings.Join([]string{
		`option "operating_currency" "CNY"`,
		`include "prices.bean"`,
		"2026-01-01 open Assets:Cash CNY",
		"2026-01-01 open Assets:Stock STOCKA_600000",
		"2026-01-01 open Equity:Opening",
		"2026-01-02 * \"Init\"",
		"  Assets:Cash 1000 CNY",
		"  Assets:Stock 10 STOCKA_600000",
		"  Equity:Opening",
		"",
	}, "\n")
	if err := os.WriteFile(entryPath, []byte(entryBody), 0o600); err != nil {
		t.Fatal(err)
	}
	return entryPath, pricePath
}

func backfillTencentConfig(t *testing.T, dir string) string {
	t.Helper()
	return writeRouteConfig(t, dir, `{
  "version": 2,
  "default_quote": "CNY",
  "target": "prices.bean",
  "max_age_days": 3,
  "concurrency": 2,
  "routes": [
    {"pattern": "STOCKA_*", "source": "tencent"}
  ]
}`)
}

// backfillTencentServer serves the Tencent fqkline day rows for the requested
// symbol and calendar window, entirely offline.
func backfillTencentServer(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	rows := []struct {
		date  string
		close string
	}{
		{"2026-01-02", "7.10"},
		{"2026-01-05", "7.20"},
		{"2026-01-09", "7.30"},
		{"2026-01-12", "7.40"},
		{"2026-01-16", "7.50"},
		{"2026-01-19", "7.60"},
		{"2026-01-23", "7.70"},
		{"2026-01-26", "7.80"},
		{"2026-01-30", "7.90"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls != nil {
			calls.Add(1)
		}
		parts := strings.Split(r.URL.Query().Get("param"), ",")
		if len(parts) < 4 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		symbol, start, end := parts[0], parts[2], parts[3]
		dayRows := make([]string, 0, len(rows))
		for _, row := range rows {
			if row.date < start || row.date > end {
				continue
			}
			dayRows = append(dayRows, fmt.Sprintf(`["%s","0","%s","0","0","0"]`, row.date, row.close))
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"code":0,"data":{"%s":{"day":[%s]}}}`, symbol, strings.Join(dayRows, ","))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestRunPriceBackfillDryRunAndApplyWorkflow(t *testing.T) {
	entry, pricePath := backfillTestLedger(t, "2026-01-09 price STOCKA_600000 1.00 CNY\n")
	var calls atomic.Int32
	server := backfillTencentServer(t, &calls)
	backfillTencentConfig(t, filepath.Dir(entry))

	code, out, errOut := runPriceCommand(t,
		"price", "backfill",
		"--from", "2026-01-01",
		"--to", "2026-01-31",
		"--freq", "weekly",
		"--endpoint", server.URL,
		"--json",
		entry,
	)
	if code != 0 || errOut != "" {
		t.Fatalf("dry-run code=%d out=%q err=%q", code, out, errOut)
	}
	var dryRun struct {
		DryRun     bool   `json:"dry_run"`
		SnapshotID string `json:"snapshot_id"`
		Target     string `json:"target"`
		Freq       string `json:"freq"`
		Count      int    `json:"count"`
		Directive  string `json:"directive"`
		Quotes     []struct {
			Base  string `json:"base"`
			Quote string `json:"quote"`
			Date  string `json:"date"`
			Rate  string `json:"rate"`
		} `json:"quotes"`
		Skipped []struct {
			Date   string `json:"date"`
			Reason string `json:"reason"`
		} `json:"skipped"`
		Failed []struct {
			Base string `json:"base"`
		} `json:"failed"`
	}
	if err := json.Unmarshal([]byte(out), &dryRun); err != nil {
		t.Fatalf("unmarshal dry-run: %v out=%s", err, out)
	}
	if !dryRun.DryRun || dryRun.Target != "prices.bean" || dryRun.Freq != "weekly" {
		t.Fatalf("dry-run payload = %+v", dryRun)
	}
	// Weekly sampling keeps the last trading day per ISO week: 01-02, 01-09,
	// 01-16, 01-23, 01-30. The 01-09 quote already exists in prices.bean.
	wantDates := []string{"2026-01-02", "2026-01-16", "2026-01-23", "2026-01-30"}
	gotDates := make([]string, 0, len(dryRun.Quotes))
	for _, quote := range dryRun.Quotes {
		gotDates = append(gotDates, quote.Date)
	}
	if strings.Join(gotDates, ",") != strings.Join(wantDates, ",") {
		t.Fatalf("quote dates = %v, want %v", gotDates, wantDates)
	}
	if dryRun.Count != 4 || len(dryRun.Failed) != 0 {
		t.Fatalf("count=%d failed=%+v", dryRun.Count, dryRun.Failed)
	}
	if len(dryRun.Skipped) != 1 || dryRun.Skipped[0].Reason != "existing" || dryRun.Skipped[0].Date != "2026-01-09" {
		t.Fatalf("skipped = %+v", dryRun.Skipped)
	}
	wantDirective := strings.Join([]string{
		"2026-01-02 price STOCKA_600000 7.10 CNY",
		"2026-01-16 price STOCKA_600000 7.50 CNY",
		"2026-01-23 price STOCKA_600000 7.70 CNY",
		"2026-01-30 price STOCKA_600000 7.90 CNY",
	}, "\n\n")
	if dryRun.Directive != wantDirective {
		t.Fatalf("directive = %q, want %q", dryRun.Directive, wantDirective)
	}
	if calls.Load() == 0 {
		t.Fatal("expected at least one range request to the local stub")
	}

	beforeApply, err := os.ReadFile(pricePath)
	if err != nil {
		t.Fatal(err)
	}

	// A mismatched expected directive must not touch the ledger.
	code, _, errOut = runPriceCommand(t,
		"price", "backfill",
		"--from", "2026-01-01", "--to", "2026-01-31", "--freq", "weekly",
		"--endpoint", server.URL,
		"--apply", "--snapshot-id", dryRun.SnapshotID,
		"--expected-directive", "2026-01-02 price STOCKA_600000 0.00 CNY",
		entry,
	)
	if code != 1 || !strings.Contains(errOut, "expected-directive does not match") {
		t.Fatalf("mismatch code=%d err=%q", code, errOut)
	}
	unchanged, err := os.ReadFile(pricePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(unchanged) != string(beforeApply) {
		t.Fatal("ledger changed after rejected apply")
	}

	code, out, errOut = runPriceCommand(t,
		"price", "backfill",
		"--from", "2026-01-01", "--to", "2026-01-31", "--freq", "weekly",
		"--endpoint", server.URL,
		"--apply", "--snapshot-id", dryRun.SnapshotID,
		"--expected-directive", wantDirective,
		entry,
	)
	if code != 0 || errOut != "" {
		t.Fatalf("apply code=%d out=%q err=%q", code, out, errOut)
	}
	var applied struct {
		Published  bool   `json:"published"`
		SnapshotID string `json:"snapshot_id"`
		Backup     string `json:"backup"`
		Count      int    `json:"count"`
	}
	if err := json.Unmarshal([]byte(out), &applied); err != nil {
		t.Fatalf("unmarshal apply: %v out=%s", err, out)
	}
	if !applied.Published || applied.Count != 4 || applied.SnapshotID == dryRun.SnapshotID {
		t.Fatalf("apply payload = %+v", applied)
	}
	afterApply, err := os.ReadFile(pricePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(wantDirective, "\n\n") {
		if !strings.Contains(string(afterApply), line) {
			t.Fatalf("applied ledger missing %q:\n%s", line, afterApply)
		}
	}
}

func TestRunPriceBackfillValidationErrors(t *testing.T) {
	entry, _ := backfillTestLedger(t, "")
	backfillTencentConfig(t, filepath.Dir(entry))
	cases := []struct {
		name string
		args []string
		want string
	}{
		{name: "missing from", args: []string{"--to", "2026-01-31"}, want: "--from is required"},
		{name: "bad from", args: []string{"--from", "2026-1-1"}, want: "invalid --from"},
		{name: "bad to", args: []string{"--from", "2026-01-01", "--to", "nope"}, want: "invalid --to"},
		{name: "reversed", args: []string{"--from", "2026-02-01", "--to", "2026-01-01"}, want: "--from must not be after --to"},
		{name: "bad freq", args: []string{"--from", "2026-01-01", "--freq", "hourly"}, want: "invalid --freq"},
		{name: "apply without snapshot", args: []string{"--from", "2026-01-01", "--apply"}, want: "--snapshot-id is required"},
		{name: "dry-run and apply", args: []string{"--from", "2026-01-01", "--dry-run", "--apply"}, want: "cannot be combined"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, errOut := runPriceCommand(t, append([]string{"price", "backfill"}, append(tc.args, entry)...)...)
			if code != 2 || !strings.Contains(errOut, tc.want) {
				t.Fatalf("code=%d err=%q, want %q", code, errOut, tc.want)
			}
		})
	}
}

func TestRunPriceBackfillSortTarget(t *testing.T) {
	body := strings.Join([]string{
		"; header comment",
		"2026-01-05 price STOCKA_600000 2.00 CNY",
		"2026-01-02 price STOCKA_600000 1.00 CNY",
		"2026-01-05 price STOCKA_600000 2.50 CNY",
		"",
	}, "\n")
	entry, pricePath := backfillTestLedger(t, body)
	server := backfillTencentServer(t, nil)
	backfillTencentConfig(t, filepath.Dir(entry))

	// Restrict to an unrouted commodity so the plan holds no new quotes and
	// only the sort runs.
	code, out, errOut := runPriceCommand(t,
		"price", "backfill",
		"--from", "2026-01-01", "--to", "2026-01-31",
		"--commodities", "UNROUTED",
		"--sort-target", "--json",
		entry,
	)
	if code != 0 || errOut != "" {
		t.Fatalf("dry-run code=%d out=%q err=%q", code, out, errOut)
	}
	var dryRun struct {
		SnapshotID  string `json:"snapshot_id"`
		Count       int    `json:"count"`
		SortTarget  bool   `json:"sort_target"`
		SortChanged bool   `json:"sort_changed"`
	}
	if err := json.Unmarshal([]byte(out), &dryRun); err != nil {
		t.Fatalf("unmarshal: %v out=%s", err, out)
	}
	if !dryRun.SortTarget || !dryRun.SortChanged || dryRun.Count != 0 {
		t.Fatalf("payload = %+v", dryRun)
	}
	original, err := os.ReadFile(pricePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(original) != body {
		t.Fatal("dry-run modified the target file")
	}

	code, out, errOut = runPriceCommand(t,
		"price", "backfill",
		"--from", "2026-01-01", "--to", "2026-01-31",
		"--commodities", "UNROUTED",
		"--sort-target", "--apply", "--snapshot-id", dryRun.SnapshotID,
		"--endpoint", server.URL,
		entry,
	)
	if code != 0 || errOut != "" {
		t.Fatalf("apply code=%d out=%q err=%q", code, out, errOut)
	}
	sorted, err := os.ReadFile(pricePath)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"; header comment",
		"",
		"2026-01-02 price STOCKA_600000 1.00 CNY",
		"2026-01-05 price STOCKA_600000 2.50 CNY",
		"",
	}, "\n")
	if string(sorted) != want {
		t.Fatalf("sorted =\n%s\nwant:\n%s", sorted, want)
	}
}

func TestRunPriceBackfillRequiresRouteConfig(t *testing.T) {
	entry, _ := backfillTestLedger(t, "")
	code, _, errOut := runPriceCommand(t, "price", "backfill", "--from", "2026-01-01", entry)
	if code != 1 || !strings.Contains(errOut, "route config is required") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}

func TestRunPriceBackfillReportsSourceFailure(t *testing.T) {
	entry, _ := backfillTestLedger(t, "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	writeRouteConfig(t, filepath.Dir(entry), `{
  "version": 2,
  "default_quote": "CNY",
  "target": "prices.bean",
  "max_age_days": 3,
  "concurrency": 1,
  "routes": [
    {"pattern": "STOCKA_*", "source": "tencent"}
  ]
}`)
	code, out, errOut := runPriceCommand(t,
		"price", "backfill",
		"--from", "2026-01-01", "--to", "2026-01-05",
		"--endpoint", server.URL, "--json",
		entry,
	)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	var payload struct {
		Count  int `json:"count"`
		Failed []struct {
			Base   string `json:"base"`
			Source string `json:"source"`
			Error  string `json:"error"`
		} `json:"failed"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("unmarshal: %v out=%s", err, out)
	}
	if payload.Count != 0 || len(payload.Failed) != 1 || payload.Failed[0].Base != "STOCKA_600000" {
		t.Fatalf("payload = %+v", payload)
	}
}
