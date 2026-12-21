// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func runBackfill(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := runPriceBackfill(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func backfillTestLedger(t *testing.T, pricesBody string) (entryPath, pricePath string) {
	t.Helper()
	dir := t.TempDir()
	pricePath = filepath.Join(dir, "prices.bean")
	if err := os.WriteFile(pricePath, []byte(pricesBody), 0o600); err != nil {
		t.Fatal(err)
	}
	entryPath = filepath.Join(dir, "main.bean")
	entryBody := strings.Join([]string{
		`option "operating_currency" "CNY"`,
		`include "prices.bean"`,
		"2026-01-01 open Assets:Cash USD",
		"2026-01-01 open Equity:Opening",
		"2026-01-02 * \"Init\"",
		"  Assets:Cash 10 USD",
		"  Equity:Opening",
		"",
	}, "\n")
	if err := os.WriteFile(entryPath, []byte(entryBody), 0o600); err != nil {
		t.Fatal(err)
	}
	return entryPath, pricePath
}

func backfillYahooServer(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls != nil {
			calls.Add(1)
		}
		period1, err := strconv.ParseInt(r.URL.Query().Get("period1"), 10, 64)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		date := time.Unix(period1, 0).UTC().Format("2006-01-02")
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"chart":{"result":[{"meta":{"currency":"USD"},"timestamp":[%d],"indicators":{"quote":[{"close":[7.25]}]}}],"error":null}}`, period1)
		_ = date
	}))
	t.Cleanup(server.Close)
	return server
}

func TestBackfillDateSequence(t *testing.T) {
	parse := func(value string) time.Time {
		t.Helper()
		parsed, err := time.Parse("2006-01-02", value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	cases := []struct {
		name string
		from string
		to   string
		step string
		want []string
	}{
		{
			name: "daily weekdays only",
			from: "2026-01-02",
			to:   "2026-01-06",
			step: "daily",
			want: []string{"2026-01-02", "2026-01-05", "2026-01-06"},
		},
		{
			name: "weekly includes to",
			from: "2026-01-05",
			to:   "2026-01-16",
			step: "weekly",
			want: []string{"2026-01-05", "2026-01-12", "2026-01-16"},
		},
		{
			name: "weekly exact multiple does not duplicate to",
			from: "2026-01-05",
			to:   "2026-01-19",
			step: "weekly",
			want: []string{"2026-01-05", "2026-01-12", "2026-01-19"},
		},
		{
			name: "monthly month ends includes to",
			from: "2026-01-15",
			to:   "2026-03-10",
			step: "monthly",
			want: []string{"2026-01-31", "2026-02-28", "2026-03-10"},
		},
		{
			name: "monthly exact month end does not duplicate to",
			from: "2026-01-31",
			to:   "2026-02-28",
			step: "monthly",
			want: []string{"2026-01-31", "2026-02-28"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := backfillDateSequence(parse(tc.from), parse(tc.to), tc.step)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("dates=%v, want %v", got, tc.want)
			}
		})
	}
	if _, err := backfillDateSequence(parse("2026-01-02"), parse("2026-01-01"), "daily"); err == nil {
		t.Fatal("expected from > to error")
	}
	if _, err := backfillDateSequence(parse("2025-01-01"), parse("2026-01-02"), "weekly"); err == nil {
		t.Fatal("expected range limit error")
	}
}

func TestRunPriceBackfillValidationAndNoConfigNoNetwork(t *testing.T) {
	entry, _ := backfillTestLedger(t, "")
	var calls atomic.Int32
	server := backfillYahooServer(t, &calls)

	cases := []struct {
		name string
		args []string
		code int
		want string
	}{
		{name: "missing from", args: []string{"--to", "2026-01-09", entry}, code: 2, want: "--from"},
		{name: "missing to", args: []string{"--from", "2026-01-05", entry}, code: 2, want: "--to"},
		{name: "invalid from", args: []string{"--from", "2026-13-01", "--to", "2026-01-09", entry}, code: 2, want: "invalid --from"},
		{name: "invalid to", args: []string{"--from", "2026-01-05", "--to", "bad", entry}, code: 2, want: "invalid --to"},
		{name: "from after to", args: []string{"--from", "2026-01-09", "--to", "2026-01-05", entry}, code: 2, want: "must not be after"},
		{name: "invalid step", args: []string{"--from", "2026-01-05", "--to", "2026-01-09", "--step", "yearly", entry}, code: 2, want: "invalid --step"},
		{name: "too many days", args: []string{"--from", "2025-01-01", "--to", "2026-01-02", entry}, code: 2, want: "exceeding"},
		{name: "dry-run and apply", args: []string{"--from", "2026-01-05", "--to", "2026-01-09", "--dry-run", "--apply", entry}, code: 2, want: "cannot be combined"},
		{name: "apply missing snapshot", args: []string{"--from", "2026-01-05", "--to", "2026-01-09", "--apply", entry}, code: 2, want: "--snapshot-id"},
		{name: "apply missing directive", args: []string{"--from", "2026-01-05", "--to", "2026-01-09", "--apply", "--snapshot-id", "abc", entry}, code: 2, want: "--expected-directive"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, errOut := runBackfill(t, tc.args...)
			if code != tc.code || !strings.Contains(errOut, tc.want) {
				t.Fatalf("code=%d err=%q, want code=%d containing %q", code, errOut, tc.code, tc.want)
			}
		})
	}

	code, _, errOut := runBackfill(t,
		"--from", "2026-01-05", "--to", "2026-01-09",
		"--endpoint", server.URL, "--cache-dir", "", entry)
	if code != 1 || !strings.Contains(errOut, "route config is required") {
		t.Fatalf("no config code=%d err=%q", code, errOut)
	}
	if calls.Load() != 0 {
		t.Fatalf("no config performed %d network calls", calls.Load())
	}
}

func TestRunPriceBackfillDryRunApplyWorkflow(t *testing.T) {
	var calls atomic.Int32
	server := backfillYahooServer(t, &calls)
	entry, pricePath := backfillTestLedger(t, "")
	cfg := `{
  "version": 2,
  "default_quote": "CNY",
  "target": "prices.bean",
  "max_age_days": 3,
  "concurrency": 2,
  "routes": [
    {"pattern": "USD", "source": "yahoo", "symbol": "USD=X"}
  ]
}`
	writeRouteConfig(t, filepath.Dir(entry), cfg)
	cacheDir := t.TempDir()
	rangeArgs := []string{
		"--from", "2026-01-05", "--to", "2026-01-16", "--step", "weekly",
		"--endpoint", server.URL, "--cache-dir", cacheDir,
	}

	code, out, errOut := runBackfill(t, append(append([]string{"--json"}, rangeArgs...), entry)...)
	if code != 0 || errOut != "" {
		t.Fatalf("dry-run code=%d out=%q err=%q", code, out, errOut)
	}
	var preview struct {
		DryRun     bool     `json:"dry_run"`
		SnapshotID string   `json:"snapshot_id"`
		Target     string   `json:"target"`
		Dates      []string `json:"dates"`
		Count      int      `json:"count"`
		Directive  string   `json:"directive"`
	}
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		t.Fatalf("unmarshal dry-run: %v out=%s", err, out)
	}
	if !preview.DryRun || preview.Target != "prices.bean" || preview.Count != 3 {
		t.Fatalf("preview=%+v", preview)
	}
	if strings.Join(preview.Dates, ",") != "2026-01-05,2026-01-12,2026-01-16" {
		t.Fatalf("dates=%v", preview.Dates)
	}
	for _, date := range preview.Dates {
		want := date + " price USD 7.25 CNY"
		if !strings.Contains(preview.Directive, want) {
			t.Fatalf("directive missing %q: %q", want, preview.Directive)
		}
	}
	if unchanged, err := os.ReadFile(pricePath); err != nil || len(unchanged) != 0 {
		t.Fatalf("dry-run modified prices.bean: %q err=%v", unchanged, err)
	}

	code, _, errOut = runBackfill(t,
		append(append([]string{"--apply"}, rangeArgs...),
			"--snapshot-id", preview.SnapshotID, entry)...)
	if code != 2 || !strings.Contains(errOut, "--expected-directive") {
		t.Fatalf("apply without directive code=%d err=%q", code, errOut)
	}

	code, _, errOut = runBackfill(t,
		append(append([]string{"--apply"}, rangeArgs...),
			"--snapshot-id", preview.SnapshotID,
			"--expected-directive", "2026-01-05 price USD 9.99 CNY", entry)...)
	if code != 1 || !strings.Contains(errOut, "expected-directive") {
		t.Fatalf("apply wrong directive code=%d err=%q", code, errOut)
	}
	if unchanged, err := os.ReadFile(pricePath); err != nil || len(unchanged) != 0 {
		t.Fatalf("rejected apply modified prices.bean: %q err=%v", unchanged, err)
	}

	callsBeforeApply := calls.Load()
	code, out, errOut = runBackfill(t,
		append(append([]string{"--apply"}, rangeArgs...),
			"--snapshot-id", preview.SnapshotID,
			"--expected-directive", strings.TrimSpace(preview.Directive), entry)...)
	if code != 0 || errOut != "" {
		t.Fatalf("apply code=%d out=%q err=%q", code, out, errOut)
	}
	if calls.Load() <= callsBeforeApply {
		t.Fatalf("apply did not revalidate upstream: before=%d after=%d", callsBeforeApply, calls.Load())
	}
	var applied struct {
		Published bool   `json:"published"`
		Backup    string `json:"backup"`
		Target    string `json:"target"`
		Count     int    `json:"count"`
		Updates   []struct {
			Cache struct {
				Status string `json:"status"`
			} `json:"cache"`
		} `json:"updates"`
	}
	if err := json.Unmarshal([]byte(out), &applied); err != nil {
		t.Fatalf("unmarshal apply: %v out=%s", err, out)
	}
	if !applied.Published || applied.Target != "prices.bean" || applied.Count != 3 || applied.Backup == "" {
		t.Fatalf("applied=%+v", applied)
	}
	for _, update := range applied.Updates {
		if update.Cache.Status != "bypass" {
			t.Fatalf("apply update cache status=%q, want bypass", update.Cache.Status)
		}
	}
	written, err := os.ReadFile(pricePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, date := range preview.Dates {
		want := date + " price USD 7.25 CNY"
		if strings.Count(string(written), want) != 1 {
			t.Fatalf("written missing %q: %q", want, written)
		}
	}

	code, out, errOut = runBackfill(t, append(append([]string{"--json"}, rangeArgs...), entry)...)
	if code != 0 || errOut != "" {
		t.Fatalf("rerun code=%d out=%q err=%q", code, out, errOut)
	}
	var second struct {
		Count   int `json:"count"`
		Skipped []struct {
			Commodity string `json:"commodity"`
			Reason    string `json:"reason"`
		} `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(out), &second); err != nil {
		t.Fatalf("unmarshal rerun: %v out=%s", err, out)
	}
	if second.Count != 0 {
		t.Fatalf("rerun count=%d, want 0", second.Count)
	}
	unchangedCount := 0
	for _, skipped := range second.Skipped {
		if skipped.Commodity == "USD" && skipped.Reason == "unchanged" {
			unchangedCount++
		}
	}
	if unchangedCount != 3 {
		t.Fatalf("rerun unchanged skipped=%d, want 3: %+v", unchangedCount, second.Skipped)
	}
}

func TestRunPriceBackfillDedupsFallbackDates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "D.USD.EUR") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/csv")
		fmt.Fprint(w, "KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-01-02,7.2500\n")
	}))
	defer server.Close()
	entry, _ := backfillTestLedger(t, "")
	cfg := `{
  "version": 2,
  "default_quote": "EUR",
  "target": "prices.bean",
  "concurrency": 2,
  "routes": [
    {"pattern": "USD", "source": "ecb"}
  ]
}`
	writeRouteConfig(t, filepath.Dir(entry), cfg)
	code, out, errOut := runBackfill(t,
		"--json", "--from", "2026-01-05", "--to", "2026-01-09", "--step", "daily",
		"--endpoint", server.URL, "--cache-dir", t.TempDir(), entry)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	var payload struct {
		Count   int `json:"count"`
		Updates []struct {
			Quote struct {
				Date string `json:"date"`
			} `json:"quote"`
		} `json:"updates"`
		Skipped []struct {
			Reason string `json:"reason"`
		} `json:"skipped"`
		Directive string `json:"directive"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("unmarshal: %v out=%s", err, out)
	}
	if payload.Count != 1 || len(payload.Updates) != 1 || payload.Updates[0].Quote.Date != "2026-01-02" {
		t.Fatalf("payload=%+v", payload)
	}
	if !strings.Contains(payload.Directive, "2026-01-02 price USD ") || !strings.Contains(payload.Directive, " EUR") {
		t.Fatalf("directive=%q", payload.Directive)
	}
	duplicates := 0
	for _, skipped := range payload.Skipped {
		if skipped.Reason == "duplicate" {
			duplicates++
		}
	}
	if duplicates != 4 {
		t.Fatalf("duplicates=%d skipped=%+v", duplicates, payload.Skipped)
	}
}

func TestRunPriceBackfillCommodityFilter(t *testing.T) {
	server := backfillYahooServer(t, nil)
	dir := t.TempDir()
	pricePath := filepath.Join(dir, "prices.bean")
	if err := os.WriteFile(pricePath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "main.bean")
	body := strings.Join([]string{
		`option "operating_currency" "CNY"`,
		`include "prices.bean"`,
		"2026-01-01 open Assets:Cash USD",
		"2026-01-01 open Assets:Stock AAPL",
		"2026-01-01 open Equity:Opening",
		"2026-01-02 * \"Init\"",
		"  Assets:Cash 10 USD",
		"  Assets:Stock 5 AAPL",
		"  Equity:Opening",
		"",
	}, "\n")
	if err := os.WriteFile(entry, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := `{
  "version": 2,
  "default_quote": "CNY",
  "target": "prices.bean",
  "routes": [
    {"pattern": "USD", "source": "yahoo", "symbol": "USD=X"},
    {"pattern": "AAPL", "source": "yahoo", "symbol": "AAPL"}
  ]
}`
	writeRouteConfig(t, dir, cfg)
	code, out, errOut := runBackfill(t,
		"--json", "--from", "2026-01-05", "--to", "2026-01-16", "--step", "weekly",
		"--commodity", "USD", "--endpoint", server.URL, "--cache-dir", "", entry)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	var payload struct {
		Count   int `json:"count"`
		Updates []struct {
			Commodity string `json:"commodity"`
		} `json:"updates"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("unmarshal: %v out=%s", err, out)
	}
	if payload.Count != 3 {
		t.Fatalf("count=%d payload=%+v", payload.Count, payload)
	}
	for _, update := range payload.Updates {
		if update.Commodity != "USD" {
			t.Fatalf("unexpected commodity %q", update.Commodity)
		}
	}
}
