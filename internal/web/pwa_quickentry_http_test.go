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
	"sync"
	"testing"

	"orangecount/internal/snapshot"
)

const pwaQuickEntryMainLedger = `option "operating_currency" "CNY"
include "transactions/2026/2026-08.bean"
2000-01-01 open Assets:WeChat CNY
2000-01-01 open Assets:Cash CNY
2000-01-01 open Liabilities:Card CNY
2000-01-01 open Expenses:Food CNY
2000-01-01 open Income:Salary CNY
2000-01-01 open Equity:Opening CNY
2000-01-01 custom "orangecount.quick-account.v1" "微信" Assets:WeChat
2000-01-01 custom "orangecount.quick-account.v1" "餐饮" Expenses:Food
2000-01-01 custom "orangecount.quick-account.v1" "工资" Income:Salary
`

const pwaQuickEntryMonthlyLedger = `2026-08-01 * "ShopA" "first"
  Expenses:Food 10 CNY
  Assets:WeChat -10 CNY
2026-08-02 * "ShopB" "second"
  Expenses:Food 12 CNY
  Assets:Cash -12 CNY
2026-08-03 * "ShopA" "third"
  Expenses:Food 8 CNY
  Assets:WeChat -8 CNY
`

func setupPWAQuickEntryServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	monthly := filepath.Join(dir, "transactions", "2026", "2026-08.bean")
	if err := os.MkdirAll(filepath.Dir(monthly), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte(pwaQuickEntryMainLedger), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(monthly, []byte(pwaQuickEntryMonthlyLedger), 0o600); err != nil {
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
	return server, entry, monthly
}

func doQuickEntryRequest(server *Server, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	server.handleQuickEntry(recorder, request)
	return recorder
}

func TestPWAWebManifest(t *testing.T) {
	server, _, _ := setupPWAQuickEntryServer(t)
	request := httptest.NewRequest(http.MethodGet, "/manifest.webmanifest", nil)
	recorder := httptest.NewRecorder()
	server.handleWebManifest(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/manifest+json" {
		t.Fatalf("content-type=%q", got)
	}
	var manifest struct {
		Name            string `json:"name"`
		ShortName       string `json:"short_name"`
		StartURL        string `json:"start_url"`
		Display         string `json:"display"`
		ThemeColor      string `json:"theme_color"`
		BackgroundColor string `json:"background_color"`
		Icons           []struct {
			Src   string `json:"src"`
			Sizes string `json:"sizes"`
			Type  string `json:"type"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Name != "OrangeCount" || manifest.ShortName != "OrangeCount" || manifest.StartURL != "/quick-entry" ||
		manifest.Display != "standalone" || manifest.ThemeColor != "#3b82f6" || manifest.BackgroundColor != "#0f172a" {
		t.Fatalf("manifest=%+v", manifest)
	}
	if len(manifest.Icons) != 1 || !strings.HasPrefix(manifest.Icons[0].Src, "data:image/svg+xml,") ||
		manifest.Icons[0].Type != "image/svg+xml" {
		t.Fatalf("icons=%+v", manifest.Icons)
	}
	if !strings.Contains(recorder.Body.String(), "svg") {
		t.Fatalf("manifest missing inline svg icon: %s", recorder.Body.String())
	}

	post := httptest.NewRecorder()
	server.handleWebManifest(post, httptest.NewRequest(http.MethodPost, "/manifest.webmanifest", nil))
	if post.Code != http.StatusMethodNotAllowed || post.Header().Get("Allow") != "GET" {
		t.Fatalf("post status=%d allow=%q", post.Code, post.Header().Get("Allow"))
	}
}

func TestPWAServiceWorker(t *testing.T) {
	server, _, _ := setupPWAQuickEntryServer(t)
	request := httptest.NewRequest(http.MethodGet, "/sw.js", nil)
	recorder := httptest.NewRecorder()
	server.handleServiceWorker(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/javascript" {
		t.Fatalf("content-type=%q", got)
	}
	body := recorder.Body.String()
	for _, want := range []string{"fetch", "caches", "startsWith(\"/api/\")", "startsWith(\"/__orangecount/\")", "SHELL_ASSETS"} {
		if !strings.Contains(body, want) {
			t.Fatalf("sw missing %q", want)
		}
	}
	if !strings.Contains(body, "network") && !strings.Contains(body, "fetch(request)") {
		t.Fatalf("sw is not network-first: %s", body)
	}
	post := httptest.NewRecorder()
	server.handleServiceWorker(post, httptest.NewRequest(http.MethodPost, "/sw.js", nil))
	if post.Code != http.StatusMethodNotAllowed || post.Header().Get("Allow") != "GET" {
		t.Fatalf("post status=%d allow=%q", post.Code, post.Header().Get("Allow"))
	}
}

func TestQuickEntryMeta(t *testing.T) {
	server, _, _ := setupPWAQuickEntryServer(t)
	recorder := doQuickEntryRequest(server, http.MethodGet, "/api/v1/quick-entry/meta", "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	var meta quickEntryMetaResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.SnapshotID != server.store.Current().ID || meta.SnapshotID == "" {
		t.Fatalf("snapshot_id=%q current=%q", meta.SnapshotID, server.store.Current().ID)
	}
	if meta.Currency != "CNY" || meta.DefaultTarget != "main.bean" {
		t.Fatalf("meta=%+v", meta)
	}
	foundAlias := false
	for _, account := range meta.QuickAccounts {
		if account.Alias == "微信" && account.Account == "Assets:WeChat" {
			foundAlias = true
		}
	}
	if !foundAlias || len(meta.QuickAccounts) != 3 {
		t.Fatalf("quick_accounts=%+v", meta.QuickAccounts)
	}
	for _, want := range []string{"Assets:WeChat", "Assets:Cash", "Liabilities:Card"} {
		if !containsString(meta.PaymentAccounts, want) {
			t.Fatalf("payment_accounts=%v missing %q", meta.PaymentAccounts, want)
		}
	}
	if !containsString(meta.ExpenseAccounts, "Expenses:Food") || !containsString(meta.IncomeAccounts, "Income:Salary") {
		t.Fatalf("expense=%v income=%v", meta.ExpenseAccounts, meta.IncomeAccounts)
	}
	wantPayees := []string{"ShopA", "ShopB"}
	if len(meta.RecentPayees) != len(wantPayees) {
		t.Fatalf("recent_payees=%v", meta.RecentPayees)
	}
	for i, want := range wantPayees {
		if meta.RecentPayees[i] != want {
			t.Fatalf("recent_payees=%v want=%v", meta.RecentPayees, wantPayees)
		}
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestQuickEntryPreview(t *testing.T) {
	server, entry, monthly := setupPWAQuickEntryServer(t)
	mainBefore, _ := os.ReadFile(entry)
	monthlyBefore, _ := os.ReadFile(monthly)
	oldSnapshot := server.store.Current().ID
	validCases := []struct {
		name       string
		body       string
		wantTarget string
		wantText   string
	}{
		{
			name:       "expense numeric amount",
			body:       `{"date":"2026-08-12","kind":"expense","amount":28.5,"currency":"CNY","from_account":"Assets:WeChat","to_account":"Expenses:Food","payee":"Cafe","narration":"lunch","tags":["food"]}`,
			wantTarget: "transactions/2026/2026-08.bean",
			wantText:   "2026-08-12 * \"Cafe\" \"lunch\" #food\n  Assets:WeChat -28.5 CNY\n  Expenses:Food 28.5 CNY",
		},
		{
			name:       "income defaults currency",
			body:       `{"date":"2026-08-12","kind":"income","amount":"1000","from_account":"Income:Salary","to_account":"Assets:Cash","narration":"salary"}`,
			wantTarget: "transactions/2026/2026-08.bean",
			wantText:   "2026-08-12 * \"salary\"\n  Income:Salary -1000 CNY\n  Assets:Cash 1000 CNY",
		},
		{
			name:       "transfer aliases fallback to entry file",
			body:       `{"date":"2026-09-01","kind":"transfer","amount":"50","currency":"CNY","from_account":"微信","to_account":"Assets:Cash","payee":"Move","narration":"top up","tags":"trip, daily"}`,
			wantTarget: "main.bean",
			wantText:   "2026-09-01 * \"Move\" \"top up\" #trip #daily\n  Assets:WeChat -50 CNY\n  Assets:Cash 50 CNY",
		},
	}
	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := doQuickEntryRequest(server, http.MethodPost, "/api/v1/quick-entry/preview", tc.body, nil)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status=%d body=%q", recorder.Code, recorder.Body.String())
			}
			var preview quickEntryPreviewResponse
			if err := json.Unmarshal(recorder.Body.Bytes(), &preview); err != nil {
				t.Fatal(err)
			}
			if !preview.Valid || preview.Target != tc.wantTarget || preview.Path != tc.wantTarget {
				t.Fatalf("preview=%+v", preview)
			}
			if preview.Text != tc.wantText || preview.Preview != tc.wantText {
				t.Fatalf("text=%q want=%q", preview.Text, tc.wantText)
			}
			if preview.SnapshotID != oldSnapshot {
				t.Fatalf("snapshot_id=%q want=%q", preview.SnapshotID, oldSnapshot)
			}
		})
	}

	invalidCases := []struct {
		name string
		body string
	}{
		{"missing date", `{"kind":"expense","amount":"10","from_account":"Assets:WeChat","to_account":"Expenses:Food"}`},
		{"invalid date", `{"date":"2026-02-30","kind":"expense","amount":"10","from_account":"Assets:WeChat","to_account":"Expenses:Food"}`},
		{"bad kind", `{"date":"2026-08-12","kind":"refund","amount":"10","from_account":"Assets:WeChat","to_account":"Expenses:Food"}`},
		{"missing amount", `{"date":"2026-08-12","kind":"expense","from_account":"Assets:WeChat","to_account":"Expenses:Food"}`},
		{"non numeric amount", `{"date":"2026-08-12","kind":"expense","amount":"abc","from_account":"Assets:WeChat","to_account":"Expenses:Food"}`},
		{"negative amount", `{"date":"2026-08-12","kind":"expense","amount":"-5","from_account":"Assets:WeChat","to_account":"Expenses:Food"}`},
		{"zero amount", `{"date":"2026-08-12","kind":"expense","amount":"0","from_account":"Assets:WeChat","to_account":"Expenses:Food"}`},
		{"invalid currency", `{"date":"2026-08-12","kind":"expense","amount":"5","currency":"cny","from_account":"Assets:WeChat","to_account":"Expenses:Food"}`},
		{"missing from account", `{"date":"2026-08-12","kind":"expense","amount":"5","to_account":"Expenses:Food"}`},
		{"invalid account", `{"date":"2026-08-12","kind":"expense","amount":"5","from_account":"Assets:WeChat","to_account":"Expenses"}`},
		{"same account", `{"date":"2026-08-12","kind":"transfer","amount":"5","from_account":"Assets:Cash","to_account":"Assets:Cash"}`},
		{"invalid tag", `{"date":"2026-08-12","kind":"expense","amount":"5","from_account":"Assets:WeChat","to_account":"Expenses:Food","tags":["bad tag!"]}`},
		{"malformed json", `{"date":`},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := doQuickEntryRequest(server, http.MethodPost, "/api/v1/quick-entry/preview", tc.body, nil)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%q", recorder.Code, recorder.Body.String())
			}
		})
	}

	if recorder := doQuickEntryRequest(server, http.MethodGet, "/api/v1/quick-entry/preview", "", nil); recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != "POST" {
		t.Fatalf("get preview status=%d allow=%q", recorder.Code, recorder.Header().Get("Allow"))
	}
	if recorder := doQuickEntryRequest(server, http.MethodPost, "/api/v1/quick-entry/meta", "", nil); recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != "GET" {
		t.Fatalf("post meta status=%d allow=%q", recorder.Code, recorder.Header().Get("Allow"))
	}
	if recorder := doQuickEntryRequest(server, http.MethodGet, "/api/v1/quick-entry/nope", "", nil); recorder.Code != http.StatusNotFound {
		t.Fatalf("unknown status=%d", recorder.Code)
	}

	mainAfter, _ := os.ReadFile(entry)
	monthlyAfter, _ := os.ReadFile(monthly)
	if string(mainAfter) != string(mainBefore) || string(monthlyAfter) != string(monthlyBefore) {
		t.Fatal("preview modified ledger files")
	}
	if server.store.Current().ID != oldSnapshot {
		t.Fatal("preview changed snapshot")
	}
}

func TestQuickEntryCommitMonthlyAndFallback(t *testing.T) {
	server, entry, monthly := setupPWAQuickEntryServer(t)
	oldSnapshot := server.store.Current().ID
	mainBefore, _ := os.ReadFile(entry)

	monthlyBody := `{"date":"2026-08-12","kind":"expense","amount":"28","currency":"CNY","from_account":"Assets:WeChat","to_account":"Expenses:Food","payee":"Cafe","narration":"lunch","snapshot_id":"` + oldSnapshot + `"}`
	recorder := doQuickEntryRequest(server, http.MethodPost, "/api/v1/quick-entry/commit", monthlyBody, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("commit status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	var committed quickEntryCommitResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &committed); err != nil {
		t.Fatal(err)
	}
	if !committed.Published || committed.SnapshotID == "" || committed.SnapshotID == oldSnapshot {
		t.Fatalf("commit=%+v", committed)
	}
	if committed.Target != "transactions/2026/2026-08.bean" || committed.Path != committed.Target || committed.Text == "" {
		t.Fatalf("commit=%+v", committed)
	}
	if server.store.Current().ID != committed.SnapshotID || !server.store.Current().Valid() {
		t.Fatalf("store snapshot=%q valid=%v", server.store.Current().ID, server.store.Current().Valid())
	}
	monthlyAfter, _ := os.ReadFile(monthly)
	if !strings.Contains(string(monthlyAfter), committed.Text) {
		t.Fatalf("monthly file missing entry: %q", monthlyAfter)
	}
	mainAfter, _ := os.ReadFile(entry)
	if string(mainAfter) != string(mainBefore) {
		t.Fatal("commit to monthly file modified main entry file")
	}
	metaRecorder := doQuickEntryRequest(server, http.MethodGet, "/api/v1/quick-entry/meta", "", nil)
	var meta quickEntryMetaResponse
	if err := json.Unmarshal(metaRecorder.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.SnapshotID != committed.SnapshotID {
		t.Fatalf("meta snapshot=%q commit=%q", meta.SnapshotID, committed.SnapshotID)
	}

	// A date with no monthly file in the include graph falls back to the entry file.
	fallbackBody := `{"date":"2026-09-02","kind":"transfer","amount":"50","currency":"CNY","from_account":"Assets:Cash","to_account":"Assets:WeChat","payee":"Move","narration":"top up","snapshot_id":"` + committed.SnapshotID + `"}`
	fallbackRecorder := doQuickEntryRequest(server, http.MethodPost, "/api/v1/quick-entry/commit", fallbackBody, nil)
	if fallbackRecorder.Code != http.StatusOK {
		t.Fatalf("fallback status=%d body=%q", fallbackRecorder.Code, fallbackRecorder.Body.String())
	}
	var fallback quickEntryCommitResponse
	if err := json.Unmarshal(fallbackRecorder.Body.Bytes(), &fallback); err != nil {
		t.Fatal(err)
	}
	if !fallback.Published || fallback.Target != "main.bean" || fallback.SnapshotID == committed.SnapshotID {
		t.Fatalf("fallback=%+v", fallback)
	}
	mainAfterFallback, _ := os.ReadFile(entry)
	if !strings.Contains(string(mainAfterFallback), fallback.Text) {
		t.Fatalf("main file missing fallback entry: %q", mainAfterFallback)
	}
	monthlyAfterFallback, _ := os.ReadFile(monthly)
	if string(monthlyAfterFallback) != string(monthlyAfter) {
		t.Fatal("fallback commit modified monthly file")
	}

	// An explicit target overrides the monthly-file preference.
	explicitBody := `{"date":"2026-08-15","kind":"expense","amount":"9","currency":"CNY","from_account":"Assets:Cash","to_account":"Expenses:Food","narration":"explicit","snapshot_id":"` + fallback.SnapshotID + `","target":"main.bean"}`
	explicitRecorder := doQuickEntryRequest(server, http.MethodPost, "/api/v1/quick-entry/commit", explicitBody, nil)
	if explicitRecorder.Code != http.StatusOK {
		t.Fatalf("explicit status=%d body=%q", explicitRecorder.Code, explicitRecorder.Body.String())
	}
	var explicit quickEntryCommitResponse
	if err := json.Unmarshal(explicitRecorder.Body.Bytes(), &explicit); err != nil {
		t.Fatal(err)
	}
	if explicit.Target != "main.bean" {
		t.Fatalf("explicit=%+v", explicit)
	}
}

func TestQuickEntryCommitGuards(t *testing.T) {
	server, entry, monthly := setupPWAQuickEntryServer(t)
	mainBefore, _ := os.ReadFile(entry)
	monthlyBefore, _ := os.ReadFile(monthly)
	current := server.store.Current().ID

	bodyWithoutSnapshot := `{"date":"2026-08-12","kind":"expense","amount":"28","currency":"CNY","from_account":"Assets:WeChat","to_account":"Expenses:Food"}`
	if recorder := doQuickEntryRequest(server, http.MethodPost, "/api/v1/quick-entry/commit", bodyWithoutSnapshot, nil); recorder.Code != http.StatusBadRequest {
		t.Fatalf("missing snapshot status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	staleBody := `{"date":"2026-08-12","kind":"expense","amount":"28","currency":"CNY","from_account":"Assets:WeChat","to_account":"Expenses:Food","snapshot_id":"stale"}`
	if recorder := doQuickEntryRequest(server, http.MethodPost, "/api/v1/quick-entry/commit", staleBody, nil); recorder.Code != http.StatusConflict {
		t.Fatalf("stale snapshot status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	invalidBody := `{"date":"2026-08-12","kind":"expense","amount":"abc","from_account":"Assets:WeChat","to_account":"Expenses:Food","snapshot_id":"` + current + `"}`
	if recorder := doQuickEntryRequest(server, http.MethodPost, "/api/v1/quick-entry/commit", invalidBody, nil); recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid body status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	badTarget := `{"date":"2026-08-12","kind":"expense","amount":"8","from_account":"Assets:WeChat","to_account":"Expenses:Food","snapshot_id":"` + current + `","target":"../escape.bean"}`
	if recorder := doQuickEntryRequest(server, http.MethodPost, "/api/v1/quick-entry/commit", badTarget, nil); recorder.Code != http.StatusBadRequest {
		t.Fatalf("bad target status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	crossOriginBody := `{"date":"2026-08-12","kind":"expense","amount":"8","from_account":"Assets:WeChat","to_account":"Expenses:Food","snapshot_id":"` + current + `"}`
	cross := doQuickEntryRequest(server, http.MethodPost, "/api/v1/quick-entry/commit", crossOriginBody, map[string]string{"Origin": "http://evil.example"})
	if cross.Code != http.StatusForbidden {
		t.Fatalf("cross-origin status=%d body=%q", cross.Code, cross.Body.String())
	}

	mainAfter, _ := os.ReadFile(entry)
	monthlyAfter, _ := os.ReadFile(monthly)
	if string(mainAfter) != string(mainBefore) || string(monthlyAfter) != string(monthlyBefore) {
		t.Fatal("rejected commits modified ledger files")
	}
	if server.store.Current().ID != current {
		t.Fatal("rejected commits changed snapshot")
	}
}

func TestQuickEntryConcurrentMetaPreviewAndCommit(t *testing.T) {
	server, _, monthly := setupPWAQuickEntryServer(t)
	var wg sync.WaitGroup
	failures := make(chan string, 32)
	for i := 0; i < 6; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			recorder := doQuickEntryRequest(server, http.MethodGet, "/api/v1/quick-entry/meta", "", nil)
			if recorder.Code != http.StatusOK {
				failures <- "meta status " + recorder.Body.String()
			}
		}()
		go func() {
			defer wg.Done()
			body := `{"date":"2026-08-12","kind":"expense","amount":"12","currency":"CNY","from_account":"Assets:WeChat","to_account":"Expenses:Food","narration":"race"}`
			recorder := doQuickEntryRequest(server, http.MethodPost, "/api/v1/quick-entry/preview", body, nil)
			if recorder.Code != http.StatusOK {
				failures <- "preview status " + recorder.Body.String()
			}
		}()
	}
	wg.Wait()
	close(failures)
	for failure := range failures {
		t.Fatal(failure)
	}

	oldSnapshot := server.store.Current().ID
	statuses := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			body := `{"date":"2026-08-20","kind":"expense","amount":"7","currency":"CNY","from_account":"Assets:WeChat","to_account":"Expenses:Food","narration":"parallel","snapshot_id":"` + oldSnapshot + `"}`
			recorder := doQuickEntryRequest(server, http.MethodPost, "/api/v1/quick-entry/commit", body, nil)
			statuses <- recorder.Code
		}(i)
	}
	wg.Wait()
	close(statuses)
	counts := map[int]int{}
	for status := range statuses {
		counts[status]++
	}
	if counts[http.StatusOK] != 1 || counts[http.StatusConflict] != 1 {
		t.Fatalf("concurrent commit statuses=%v", counts)
	}
	contents, err := os.ReadFile(monthly)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(contents), "2026-08-20 *"); got != 1 {
		t.Fatalf("monthly file has %d parallel entries: %q", got, contents)
	}
	if server.store.Current() == nil || !server.store.Current().Valid() {
		t.Fatal("concurrent commit left invalid snapshot")
	}
}
