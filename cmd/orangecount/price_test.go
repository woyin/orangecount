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
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"orangecount/internal/snapshot"
)

func priceTestLedger(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	const content = "2000-01-01 open Assets:Cash USD\n2000-01-01 open Equity:Opening USD\n"
	if err := os.WriteFile(entry, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return entry, content
}

func runPriceCommand(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRunPriceFetchSupportsManualFixedAndCSV(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "prices.csv")
	if err := os.WriteFile(csvPath, []byte("date,base,quote,rate\n2026-01-01,USD,EUR,0.90\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		args     []string
		wantRate string
		wantDate string
	}{
		{
			name:     "fixed",
			args:     []string{"price", "fetch", "--source", "fixed", "--base", "EUR", "--quote", "USD", "--date", "2026-08-06", "--rate", "1.10"},
			wantRate: "1.10", wantDate: "2026-08-06",
		},
		{
			name:     "manual",
			args:     []string{"price", "fetch", "--source", "manual", "--base", "USD", "--quote", "EUR", "--date", "2026-01-20", "--quote-row", "2026-01-01,USD,EUR,0.90"},
			wantRate: "0.90", wantDate: "2026-01-01",
		},
		{
			name:     "csv",
			args:     []string{"price", "fetch", "--source", "csv", "--base", "USD", "--quote", "EUR", "--date", "2026-02-15", "--csv", csvPath},
			wantRate: "0.90", wantDate: "2026-01-01",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut := runPriceCommand(t, tc.args...)
			if code != 0 || errOut != "" {
				t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
			}
			var payload struct {
				Quote struct {
					Rate string `json:"rate"`
					Date string `json:"date"`
				} `json:"quote"`
			}
			if err := json.Unmarshal([]byte(out), &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Quote.Rate != tc.wantRate || payload.Quote.Date != tc.wantDate {
				t.Fatalf("payload=%s", out)
			}
		})
	}
	code, out, errOut := runPriceCommand(t, "price", "fetch", "--source", "http", "--base", "EUR", "--quote", "USD", "--date", "2026-08-06")
	if code != 1 || out != "" || !strings.Contains(errOut, "unsupported source") {
		t.Fatalf("network source code=%d out=%q err=%q", code, out, errOut)
	}
	code, _, errOut = runPriceCommand(t, "price", "fetch", "--base", "EUR", "--quote", "USD", "--date", "2026-08-06")
	if code != 1 || !strings.Contains(errOut, "source is required") {
		t.Fatalf("missing source code=%d err=%q", code, errOut)
	}
}

func TestRunPriceFetchSupportsECBEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		if strings.Contains(r.URL.Path, "USD") {
			_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,7.2000\n"))
			return
		}
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.JPY.EUR.SP00.A,D,JPY,EUR,2026-12-18,162.0000\n"))
	}))
	defer server.Close()
	code, out, errOut := runPriceCommand(t, "price", "fetch", "--source", "ecb", "--endpoint", server.URL, "--base", "USD", "--quote", "JPY", "--date", "2026-12-18", "--cache-dir", t.TempDir())
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	var payload struct {
		Quote struct {
			Rate string `json:"rate"`
		} `json:"quote"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Quote.Rate != "22.5" {
		t.Fatalf("payload=%s", out)
	}
}

// TestRunPriceFetchReusesPersistentCache proves the CLI writes a persistent
// cache and a second invocation is served entirely from it: the first ECB run
// performs one upstream request per leg (USD and JPY), the second performs none.
func TestRunPriceFetchReusesPersistentCache(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/csv")
		if strings.Contains(r.URL.Path, "USD") {
			_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,7.2000\n"))
			return
		}
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.JPY.EUR.SP00.A,D,JPY,EUR,2026-12-18,162.0000\n"))
	}))
	defer server.Close()
	cacheDir := t.TempDir()
	args := []string{"price", "fetch", "--source", "ecb", "--endpoint", server.URL, "--base", "USD", "--quote", "JPY", "--date", "2026-12-18", "--cache-dir", cacheDir}
	for run := 0; run < 2; run++ {
		code, out, errOut := runPriceCommand(t, args...)
		if code != 0 || errOut != "" {
			t.Fatalf("run %d code=%d out=%q err=%q", run, code, out, errOut)
		}
		if !strings.Contains(out, "\"rate\":\"22.5\"") {
			t.Fatalf("run %d payload=%s", run, out)
		}
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("upstream requests=%d, want 2 (first run only)", got)
	}
	cacheData, err := os.ReadFile(filepath.Join(cacheDir, "quotes.json"))
	if err != nil {
		t.Fatalf("read cache file: %v", err)
	}
	if !json.Valid(cacheData) {
		t.Fatalf("cache file is not valid JSON: %s", cacheData)
	}
}

func TestRunPriceFetchSupportsEastmoneyEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("fundCode") != "019305" || r.URL.Query().Get("endDate") != "2026-12-18" {
			t.Fatalf("query=%v", r.URL.Query())
		}
		if got := r.Header.Get("Referer"); got != "https://fundf10.eastmoney.com/" {
			t.Fatalf("Referer=%q", got)
		}
		_, _ = w.Write([]byte("{\"Data\":{\"LSJZList\":[{\"FSRQ\":\"2026-12-17\",\"DWJZ\":\"1.5770\"}],\"FundType\":\"007\",\"SYType\":null},\"ErrCode\":0}"))
	}))
	defer server.Close()
	code, out, errOut := runPriceCommand(t, "price", "fetch", "--source", "eastmoney", "--endpoint", server.URL+"/f10/lsjz", "--base", "FUND_019305", "--quote", "CNY", "--date", "2026-12-18", "--cache-dir", t.TempDir())
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	var payload struct {
		Quote struct {
			Base  string `json:"base"`
			Quote string `json:"quote"`
			Date  string `json:"date"`
			Rate  string `json:"rate"`
		} `json:"quote"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Quote.Base != "FUND_019305" || payload.Quote.Quote != "CNY" || payload.Quote.Date != "2026-12-17" || payload.Quote.Rate != "1.5770" {
		t.Fatalf("payload=%s", out)
	}
}

func TestRunPricePreviewAndApplyRoundTrip(t *testing.T) {
	entry, original := priceTestLedger(t)
	sourceArgs := []string{"--source", "fixed", "--base", "EUR", "--quote", "USD", "--date", "2026-08-06", "--rate", "1.10"}

	previewArgs := append([]string{"price", "preview"}, append(sourceArgs, entry)...)
	code, out, errOut := runPriceCommand(t, previewArgs...)
	if code != 0 || errOut != "" {
		t.Fatalf("preview code=%d out=%q err=%q", code, out, errOut)
	}
	var preview struct {
		Valid      bool   `json:"valid"`
		SnapshotID string `json:"snapshot_id"`
		Target     string `json:"target"`
		Directive  string `json:"directive"`
	}
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		t.Fatal(err)
	}
	if !preview.Valid || preview.SnapshotID == "" || preview.Target != "main.bean" || preview.Directive != "2026-08-06 price EUR 1.10 USD" {
		t.Fatalf("preview=%+v", preview)
	}
	if got, err := os.ReadFile(entry); err != nil || string(got) != original {
		t.Fatalf("preview wrote ledger: %q err=%v", got, err)
	}
	if _, err := os.Stat(entry + ".orangecount.bak"); !os.IsNotExist(err) {
		t.Fatalf("preview created backup: %v", err)
	}

	applyArgs := func(extra ...string) []string {
		args := []string{"price", "apply"}
		args = append(args, sourceArgs...)
		args = append(args, extra...)
		args = append(args, entry)
		return args
	}
	code, _, errOut = runPriceCommand(t, applyArgs()...)
	if code != 2 || !strings.Contains(errOut, "--snapshot-id is required") {
		t.Fatalf("missing snapshot code=%d err=%q", code, errOut)
	}
	code, _, errOut = runPriceCommand(t, applyArgs("--snapshot-id", "stale")...)
	if code != 1 || !strings.Contains(errOut, "snapshot changed") {
		t.Fatalf("stale snapshot code=%d err=%q", code, errOut)
	}
	if got, _ := os.ReadFile(entry); string(got) != original {
		t.Fatalf("stale apply wrote ledger: %q", got)
	}

	code, out, errOut = runPriceCommand(t, applyArgs("--snapshot-id", preview.SnapshotID)...)
	if code != 0 || errOut != "" {
		t.Fatalf("apply code=%d out=%q err=%q", code, out, errOut)
	}
	var applied struct {
		Published  bool   `json:"published"`
		SnapshotID string `json:"snapshot_id"`
		Backup     string `json:"backup"`
		Directive  string `json:"directive"`
	}
	if err := json.Unmarshal([]byte(out), &applied); err != nil {
		t.Fatal(err)
	}
	if !applied.Published || applied.SnapshotID == "" || applied.SnapshotID == preview.SnapshotID || applied.Backup == "" {
		t.Fatalf("applied=%+v", applied)
	}
	written, err := os.ReadFile(entry)
	if err != nil || !strings.Contains(string(written), "2026-08-06 price EUR 1.10 USD") {
		t.Fatalf("written=%q err=%v", written, err)
	}
	backup, err := os.ReadFile(entry + ".orangecount.bak")
	if err != nil || string(backup) != original {
		t.Fatalf("backup=%q err=%v", backup, err)
	}
	rebuilt := snapshot.Build(entry)
	if rebuilt.Snapshot == nil {
		t.Fatalf("rebuilt diagnostics=%+v", rebuilt.Diagnostics)
	}
	if prices := rebuilt.Snapshot.Evaluation().Prices["EUR"]; len(prices) != 1 {
		t.Fatalf("prices=%+v", prices)
	}

	code, _, errOut = runPriceCommand(t, applyArgs("--snapshot-id", preview.SnapshotID)...)
	if code != 1 || !strings.Contains(errOut, "snapshot changed") {
		t.Fatalf("duplicate apply code=%d err=%q", code, errOut)
	}
	if got, _ := os.ReadFile(entry); strings.Count(string(got), "price EUR") != 1 {
		t.Fatalf("duplicate apply wrote ledger: %q", got)
	}
}

// ecbOnlineServer returns an httptest ECB endpoint whose USD leg reports
// usdRate. The JPY leg is fixed at 162.0000, so a base=USD, quote=JPY request
// resolves to 162/usdRate.
func ecbOnlineServer(t *testing.T, usdRate func() string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		if strings.Contains(r.URL.Path, "USD") {
			_, _ = fmt.Fprintf(w, "KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,%s\n", usdRate())
			return
		}
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.JPY.EUR.SP00.A,D,JPY,EUR,2026-12-18,162.0000\n"))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestRunPriceApplyRequiresExpectedDirectiveForOnlineSource(t *testing.T) {
	entry, _ := priceTestLedger(t)
	server := ecbOnlineServer(t, func() string { return "7.2000" })
	sourceArgs := []string{"--source", "ecb", "--endpoint", server.URL, "--base", "USD", "--quote", "JPY", "--date", "2026-12-18", "--cache-dir", t.TempDir()}

	previewArgs := append([]string{"price", "preview"}, append(sourceArgs, entry)...)
	code, out, errOut := runPriceCommand(t, previewArgs...)
	if code != 0 || errOut != "" {
		t.Fatalf("preview code=%d out=%q err=%q", code, out, errOut)
	}
	var preview struct {
		SnapshotID string `json:"snapshot_id"`
		Directive  string `json:"directive"`
	}
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Directive != "2026-12-18 price USD 22.5 JPY" {
		t.Fatalf("preview directive=%q", preview.Directive)
	}

	applyArgs := func(extra ...string) []string {
		args := []string{"price", "apply"}
		args = append(args, sourceArgs...)
		args = append(args, extra...)
		args = append(args, entry)
		return args
	}

	code, _, errOut = runPriceCommand(t, applyArgs("--snapshot-id", preview.SnapshotID)...)
	if code != 2 || !strings.Contains(errOut, "--expected-directive is required for online source") {
		t.Fatalf("missing binding code=%d err=%q", code, errOut)
	}
	if got, _ := os.ReadFile(entry); strings.Contains(string(got), "price USD") {
		t.Fatalf("unbound online apply wrote ledger: %q", got)
	}

	code, out, errOut = runPriceCommand(t, applyArgs("--snapshot-id", preview.SnapshotID, "--expected-directive", preview.Directive)...)
	if code != 0 || errOut != "" {
		t.Fatalf("bound apply code=%d out=%q err=%q", code, out, errOut)
	}
	if got, _ := os.ReadFile(entry); !strings.Contains(string(got), "2026-12-18 price USD 22.5 JPY") {
		t.Fatalf("bound apply ledger=%q", got)
	}
}

func TestRunPriceApplyRejectsOnlineQuoteDrift(t *testing.T) {
	entry, original := priceTestLedger(t)
	var usdRate atomic.Value
	usdRate.Store("7.2000")
	server := ecbOnlineServer(t, func() string { return usdRate.Load().(string) })
	sourceArgs := []string{"--source", "ecb", "--endpoint", server.URL, "--base", "USD", "--quote", "JPY", "--date", "2026-12-18", "--cache-dir", t.TempDir()}

	previewArgs := append([]string{"price", "preview"}, append(sourceArgs, entry)...)
	code, out, errOut := runPriceCommand(t, previewArgs...)
	if code != 0 || errOut != "" {
		t.Fatalf("preview code=%d out=%q err=%q", code, out, errOut)
	}
	var preview struct {
		SnapshotID string `json:"snapshot_id"`
		Directive  string `json:"directive"`
	}
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		t.Fatal(err)
	}

	usdRate.Store("8.0000")
	code, _, errOut = runPriceCommand(t,
		"price", "apply", "--source", "ecb", "--endpoint", server.URL, "--base", "USD", "--quote", "JPY",
		"--date", "2026-12-18", "--snapshot-id", preview.SnapshotID,
		"--expected-directive", preview.Directive, entry,
	)
	if code != 1 || !strings.Contains(errOut, "quote changed since preview") {
		t.Fatalf("drift code=%d err=%q", code, errOut)
	}
	if got, err := os.ReadFile(entry); err != nil || string(got) != original {
		t.Fatalf("drift wrote ledger: %q err=%v", got, err)
	}
	if _, err := os.Stat(entry + ".orangecount.bak"); !os.IsNotExist(err) {
		t.Fatalf("drift created backup: %v", err)
	}
}

func TestRunPriceApplyOfflineDirectiveIsOptionalButValidated(t *testing.T) {
	entry, _ := priceTestLedger(t)
	previewArgs := []string{
		"price", "preview", "--source", "fixed", "--base", "EUR", "--quote", "USD",
		"--date", "2026-08-06", "--rate", "1.10", entry,
	}
	code, out, errOut := runPriceCommand(t, previewArgs...)
	if code != 0 || errOut != "" {
		t.Fatalf("preview code=%d out=%q err=%q", code, out, errOut)
	}
	var preview struct {
		SnapshotID string `json:"snapshot_id"`
	}
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = runPriceCommand(t,
		"price", "apply", "--source", "fixed", "--base", "EUR", "--quote", "USD",
		"--date", "2026-08-06", "--rate", "1.10", "--snapshot-id", preview.SnapshotID,
		"--expected-directive", "2026-08-06 price EUR 9.99 USD", entry,
	)
	if code != 1 || !strings.Contains(errOut, "quote changed since preview") {
		t.Fatalf("wrong offline directive code=%d err=%q", code, errOut)
	}
	if got, _ := os.ReadFile(entry); strings.Contains(string(got), "price EUR") {
		t.Fatalf("wrong offline directive wrote ledger: %q", got)
	}
}

func TestRunPriceApplyRejectsChangedLedgerFile(t *testing.T) {
	entry, original := priceTestLedger(t)
	previewArgs := []string{
		"price", "preview", "--source", "fixed", "--base", "EUR", "--quote", "USD",
		"--date", "2026-08-06", "--rate", "1.10", entry,
	}
	code, out, errOut := runPriceCommand(t, previewArgs...)
	if code != 0 || errOut != "" {
		t.Fatalf("preview code=%d out=%q err=%q", code, out, errOut)
	}
	var preview struct {
		SnapshotID string `json:"snapshot_id"`
	}
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		t.Fatal(err)
	}
	external := original + "; external change\n"
	if err := os.WriteFile(entry, []byte(external), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = runPriceCommand(t,
		"price", "apply", "--source", "fixed", "--base", "EUR", "--quote", "USD",
		"--date", "2026-08-06", "--rate", "1.10", "--snapshot-id", preview.SnapshotID, entry,
	)
	if code != 1 || !strings.Contains(errOut, "snapshot changed") {
		t.Fatalf("changed ledger code=%d err=%q", code, errOut)
	}
	got, err := os.ReadFile(entry)
	if err != nil || string(got) != external {
		t.Fatalf("changed ledger was overwritten: %q err=%v", got, err)
	}
	if _, err := os.Stat(entry + ".orangecount.bak"); !os.IsNotExist(err) {
		t.Fatalf("changed ledger created backup: %v", err)
	}
}

// yahooRouteServer serves one Yahoo chart close for 2026-08-06 and counts
// requests so a route miss can prove it never reached the network.
func yahooRouteServer(t *testing.T, requests *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests != nil {
			requests.Add(1)
		}
		timestamp := time.Date(2026, 8, 6, 0, 0, 0, 0, time.UTC).Unix()
		_, _ = fmt.Fprintf(w, `{"chart":{"result":[{"meta":{"currency":"USD"},"timestamp":[%d],"indicators":{"quote":[{"close":[123.45]}]}}],"error":null}}`, timestamp)
	}))
	t.Cleanup(server.Close)
	return server
}

func writeRouteConfig(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "orangecount.prices.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunPriceFetchUsesRouteConfig(t *testing.T) {
	server := yahooRouteServer(t, nil)
	configPath := writeRouteConfig(t, t.TempDir(), `{"version":1,"routes":[{"pattern":"AAPL","source":"yahoo","symbol":"AAPL"}]}`)
	code, out, errOut := runPriceCommand(t,
		"price", "fetch", "--config", configPath, "--endpoint", server.URL, "--cache-dir", t.TempDir(), "--base", "AAPL", "--quote", "USD", "--date", "2026-08-06")
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	var payload struct {
		Quote struct {
			Base  string `json:"base"`
			Quote string `json:"quote"`
			Rate  string `json:"rate"`
		} `json:"quote"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Quote.Base != "AAPL" || payload.Quote.Quote != "USD" || payload.Quote.Rate != "123.45" {
		t.Fatalf("payload=%s", out)
	}
}

func TestRunPriceRouteConfigNameOverride(t *testing.T) {
	configPath := writeRouteConfig(t, t.TempDir(), `{"version":1,"routes":[{"pattern":"AAPL","source":"yahoo","symbol":"AAPL"}]}`)
	options := priceOptions{config: configPath, base: "AAPL", quote: "USD", date: "2026-08-06", name: "custom-feed"}
	spec, err := options.resolveSpec("")
	if err != nil {
		t.Fatal(err)
	}
	if spec.Kind != "yahoo" || spec.Name != "custom-feed" || spec.Symbol != "AAPL" {
		t.Fatalf("spec=%+v", spec)
	}
}

func TestRunPriceFetchRouteConfigRejectsUnknownSource(t *testing.T) {
	configPath := writeRouteConfig(t, t.TempDir(), `{"routes":[{"pattern":"AAPL","source":"http"}]}`)
	code, out, errOut := runPriceCommand(t,
		"price", "fetch", "--config", configPath, "--base", "AAPL", "--quote", "USD", "--date", "2026-08-06")
	if code != 1 || out != "" || !strings.Contains(errOut, "unknown source") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestRunPriceFetchRouteConfigNoMatchDoesNotNetwork(t *testing.T) {
	var requests atomic.Int32
	server := yahooRouteServer(t, &requests)
	configPath := writeRouteConfig(t, t.TempDir(), `{"routes":[{"pattern":"AAPL","source":"yahoo"}]}`)
	code, out, errOut := runPriceCommand(t,
		"price", "fetch", "--config", configPath, "--endpoint", server.URL, "--cache-dir", t.TempDir(), "--base", "MSFT", "--quote", "USD", "--date", "2026-08-06")
	if code != 1 || out != "" || !strings.Contains(errOut, "no price route matches commodity") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("route miss issued %d network requests", got)
	}
}

func TestRunPriceFetchWithoutSourceOrConfigDoesNotNetwork(t *testing.T) {
	code, out, errOut := runPriceCommand(t,
		"price", "fetch", "--base", "AAPL", "--quote", "USD", "--date", "2026-08-06")
	if code != 1 || out != "" || !strings.Contains(errOut, "source is required") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	configPath := writeRouteConfig(t, t.TempDir(), `{"routes":[{"pattern":"AAPL","source":"yahoo"}]}`)
	code, _, errOut = runPriceCommand(t,
		"price", "fetch", "--config", configPath, "--source", "fixed",
		"--base", "AAPL", "--quote", "USD", "--date", "2026-08-06", "--rate", "1")
	if code != 1 || !strings.Contains(errOut, "cannot be combined") {
		t.Fatalf("conflict code=%d err=%q", code, errOut)
	}
}

func TestRunPricePreviewDiscoversLedgerRouteConfig(t *testing.T) {
	server := yahooRouteServer(t, nil)
	entry, original := priceTestLedger(t)
	writeRouteConfig(t, filepath.Dir(entry), `{"version":1,"routes":[{"pattern":"AAPL","source":"yahoo","symbol":"AAPL"}]}`)

	code, out, errOut := runPriceCommand(t,
		"price", "preview", "--endpoint", server.URL, "--cache-dir", t.TempDir(), "--base", "AAPL", "--quote", "USD", "--date", "2026-08-06", entry)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	var preview struct {
		Valid     bool   `json:"valid"`
		Directive string `json:"directive"`
	}
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		t.Fatal(err)
	}
	if !preview.Valid || preview.Directive != "2026-08-06 price AAPL 123.45 USD" {
		t.Fatalf("preview=%+v out=%s", preview, out)
	}
	if got, err := os.ReadFile(entry); err != nil || string(got) != original {
		t.Fatalf("preview wrote ledger: %q err=%v", got, err)
	}
}

func TestRunPricePreviewWithoutConfigDoesNotNetwork(t *testing.T) {
	entry, _ := priceTestLedger(t)
	code, out, errOut := runPriceCommand(t,
		"price", "preview", "--base", "AAPL", "--quote", "USD", "--date", "2026-08-06", entry)
	if code != 1 || out != "" || !strings.Contains(errOut, "source is required") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
}

type priceCacheDiagnostics struct {
	Status      string `json:"status"`
	Hit         bool   `json:"hit"`
	Source      string `json:"source"`
	Kind        string `json:"kind"`
	Reason      string `json:"reason"`
	Stored      bool   `json:"stored"`
	StoreFailed bool   `json:"store_failed"`
}

func TestRunPriceFetchEmitsCacheDiagnostics(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/csv")
		if strings.Contains(r.URL.Path, "USD") {
			_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,7.2000\n"))
			return
		}
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.JPY.EUR.SP00.A,D,JPY,EUR,2026-12-18,162.0000\n"))
	}))
	defer server.Close()
	cacheDir := t.TempDir()
	args := []string{"price", "fetch", "--source", "ecb", "--endpoint", server.URL, "--base", "USD", "--quote", "JPY", "--date", "2026-12-18", "--cache-dir", cacheDir}

	type payloadShape struct {
		Quote struct {
			Rate string `json:"rate"`
		} `json:"quote"`
		Cache priceCacheDiagnostics `json:"cache"`
	}
	for run := 0; run < 2; run++ {
		code, out, errOut := runPriceCommand(t, args...)
		if code != 0 || errOut != "" {
			t.Fatalf("run %d code=%d out=%q err=%q", run, code, out, errOut)
		}
		var payload payloadShape
		if err := json.Unmarshal([]byte(out), &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Quote.Rate != "22.5" {
			t.Fatalf("run %d payload=%s", run, out)
		}
		if run == 0 {
			if payload.Cache.Status != "miss" || payload.Cache.Hit || !payload.Cache.Stored || payload.Cache.Source != "ecb" || payload.Cache.Kind != "ecb" || payload.Cache.Reason != "not_cached" {
				t.Fatalf("run %d cache=%+v", run, payload.Cache)
			}
			continue
		}
		if payload.Cache.Status != "hit" || !payload.Cache.Hit || payload.Cache.Stored || payload.Cache.Source != "ecb" || payload.Cache.Kind != "ecb" || payload.Cache.Reason != "" {
			t.Fatalf("run %d cache=%+v", run, payload.Cache)
		}
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("upstream requests=%d, want 2", got)
	}

	code, out, errOut := runPriceCommand(t, "price", "fetch", "--source", "fixed", "--base", "EUR", "--quote", "USD", "--date", "2026-08-06", "--rate", "1.10", "--cache-dir", cacheDir)
	if code != 0 || errOut != "" {
		t.Fatalf("fixed code=%d out=%q err=%q", code, out, errOut)
	}
	var fixedPayload payloadShape
	if err := json.Unmarshal([]byte(out), &fixedPayload); err != nil {
		t.Fatal(err)
	}
	if fixedPayload.Cache.Status != "bypass" || fixedPayload.Cache.Hit || fixedPayload.Cache.Reason != "offline_source" || fixedPayload.Cache.Source != "fixed" || fixedPayload.Cache.Kind != "fixed" {
		t.Fatalf("fixed cache=%+v", fixedPayload.Cache)
	}
}

func TestRunPricePreviewEmitsCacheDiagnostics(t *testing.T) {
	entry, original := priceTestLedger(t)
	server := ecbOnlineServer(t, func() string { return "7.2000" })
	cacheDir := t.TempDir()
	args := []string{
		"price", "preview", "--source", "ecb", "--endpoint", server.URL,
		"--base", "USD", "--quote", "JPY", "--date", "2026-12-18", "--cache-dir", cacheDir, entry,
	}
	for run := 0; run < 2; run++ {
		code, out, errOut := runPriceCommand(t, args...)
		if code != 0 || errOut != "" {
			t.Fatalf("run %d code=%d out=%q err=%q", run, code, out, errOut)
		}
		var payload struct {
			Valid     bool                  `json:"valid"`
			Directive string                `json:"directive"`
			Cache     priceCacheDiagnostics `json:"cache"`
		}
		if err := json.Unmarshal([]byte(out), &payload); err != nil {
			t.Fatal(err)
		}
		if !payload.Valid || payload.Directive != "2026-12-18 price USD 22.5 JPY" {
			t.Fatalf("run %d payload=%s", run, out)
		}
		if run == 0 {
			if payload.Cache.Status != "miss" || payload.Cache.Hit || !payload.Cache.Stored || payload.Cache.Source != "ecb" {
				t.Fatalf("run %d cache=%+v", run, payload.Cache)
			}
			continue
		}
		if payload.Cache.Status != "hit" || !payload.Cache.Hit || payload.Cache.Stored || payload.Cache.Source != "ecb" {
			t.Fatalf("run %d cache=%+v", run, payload.Cache)
		}
	}
	if got, err := os.ReadFile(entry); err != nil || string(got) != original {
		t.Fatalf("preview wrote ledger: %q err=%v", got, err)
	}
}
