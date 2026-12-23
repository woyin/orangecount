// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orangecount/internal/report"
	"orangecount/internal/snapshot"
)

const budgetHTTPBaseLedger = `option "operating_currency" "CNY"
2000-01-01 open Assets:Cash CNY
2000-01-01 open Expenses:Food CNY
2000-01-01 open Expenses:Rent CNY
2000-01-01 open Expenses:Gym CNY
2000-01-01 open Expenses:Sub CNY
2000-01-01 open Equity:Opening CNY
2026-01-05 * "Market" "Groceries"
  Expenses:Food 600 CNY
  Assets:Cash -600 CNY
`

func setupBudgetHTTPServer(t *testing.T, mainLedger string, includePath, includeContent string) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	if err := os.WriteFile(entry, []byte(mainLedger), 0o600); err != nil {
		t.Fatal(err)
	}
	if includePath != "" {
		full := filepath.Join(dir, filepath.FromSlash(includePath))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(includeContent), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	built := snapshot.Build(entry)
	if built.Snapshot == nil {
		t.Fatalf("build diagnostics=%+v", built.Diagnostics)
	}
	server, err := NewServer(Config{Store: snapshot.NewStore(built.Snapshot), Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	return server, entry
}

func doBudgetRequest(t *testing.T, server *Server, method, target string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	var body *bytes.Reader
	if payload == nil {
		body = bytes.NewReader(nil)
	} else {
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(encoded)
	}
	request := httptest.NewRequest(method, target, body)
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	server.handleBudget(recorder, request)
	return recorder
}

func decodeBudgetResponse(t *testing.T, recorder *httptest.ResponseRecorder) budgetResponse {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response budgetResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode: %v body=%s", err, recorder.Body.String())
	}
	return response
}

func TestHandleBudgetGetAndConfigSave(t *testing.T) {
	ledger := strings.Replace(budgetHTTPBaseLedger, "2000-01-01 open Expenses:Food CNY", "2000-01-01 open Expenses:Food CNY\n2026-01-01 custom \"budget\" Expenses:Food \"monthly\" 500 CNY", 1)
	server, entry := setupBudgetHTTPServer(t, ledger, "", "")
	ledgerDir := filepath.Dir(entry)

	response := decodeBudgetResponse(t, doBudgetRequest(t, server, http.MethodGet, "/api/v1/budget?month=2026-01", nil))
	if response.SnapshotID != server.store.Current().ID || response.HasConfig {
		t.Fatalf("response snapshot=%q has_config=%v", response.SnapshotID, response.HasConfig)
	}
	if len(response.Report.Items) != 1 || response.Report.Items[0].Account != "Expenses:Food" ||
		response.Report.Items[0].Limit != 500 || response.Report.Items[0].Actual != 600 ||
		response.Report.Items[0].Status != report.BudgetStatusExceeded {
		t.Fatalf("report items=%+v", response.Report.Items)
	}

	cfg := report.BudgetConfig{
		Budgets: []report.BudgetRule{
			{Account: "Expenses:Food", Period: "monthly", Limit: 1000, Currency: "CNY"},
			{Account: "Expenses:Rent", Period: "monthly", Limit: 1500, Currency: "CNY"},
		},
		Recurring: []report.RecurringTemplate{
			{ID: "gym", Name: "Gym", Day: 15, Payee: "Gym", Narration: "Membership", FromAccount: "Assets:Cash", ToAccount: "Expenses:Gym", Amount: 120, Currency: "CNY", Tags: []string{"health"}},
		},
	}
	recorder := doBudgetRequest(t, server, http.MethodPost, "/api/v1/budget/config", cfg)
	if recorder.Code != http.StatusOK {
		t.Fatalf("save config status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	configPath := filepath.Join(ledgerDir, budgetConfigFileName)
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var saved report.BudgetConfig
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Budgets) != 2 || len(saved.Recurring) != 1 || saved.Recurring[0].ID != "gym" {
		t.Fatalf("saved config=%+v", saved)
	}
	matches, err := filepath.Glob(filepath.Join(ledgerDir, ".orangecount-budget-*"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("temporary files left behind: %v err=%v", matches, err)
	}

	response = decodeBudgetResponse(t, doBudgetRequest(t, server, http.MethodGet, "/api/v1/budget?month=2026-01", nil))
	if !response.HasConfig {
		t.Fatal("expected has_config after save")
	}
	if len(response.Report.Items) != 2 || response.Report.Items[0].Limit != 1000 || response.Report.TotalMonthlyBudget != 2500 {
		t.Fatalf("merged report=%+v", response.Report)
	}
	if len(response.Report.Recurring) != 1 || !strings.Contains(response.Report.Recurring[0].PreviewDirective, "2026-01-15 *") {
		t.Fatalf("recurring=%+v", response.Report.Recurring)
	}

	before := string(data)
	invalid := report.BudgetConfig{Budgets: []report.BudgetRule{{Account: "Expenses:Food", Period: "weekly", Limit: 10, Currency: "CNY"}}}
	recorder = doBudgetRequest(t, server, http.MethodPost, "/api/v1/budget/config", invalid)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid config status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	after, err := os.ReadFile(configPath)
	if err != nil || string(after) != before {
		t.Fatalf("invalid config changed file: %q err=%v", after, err)
	}
	invalid = report.BudgetConfig{Recurring: []report.RecurringTemplate{{ID: "x", Day: 0, FromAccount: "Assets:Cash", ToAccount: "Expenses:Gym", Amount: 1, Currency: "CNY"}}}
	if code := doBudgetRequest(t, server, http.MethodPost, "/api/v1/budget/config", invalid).Code; code != http.StatusBadRequest {
		t.Fatalf("invalid recurring status=%d", code)
	}
}

func TestHandleBudgetRejectsInvalidRequestsAndNilSnapshot(t *testing.T) {
	server, _ := setupBudgetHTTPServer(t, budgetHTTPBaseLedger, "", "")
	if code := doBudgetRequest(t, server, http.MethodPost, "/api/v1/budget", nil).Code; code != http.StatusMethodNotAllowed {
		t.Fatalf("POST budget status=%d", code)
	}
	if code := doBudgetRequest(t, server, http.MethodGet, "/api/v1/budget/config", nil).Code; code != http.StatusMethodNotAllowed {
		t.Fatalf("GET config status=%d", code)
	}
	if code := doBudgetRequest(t, server, http.MethodGet, "/api/v1/budget/recurring/commit", nil).Code; code != http.StatusMethodNotAllowed {
		t.Fatalf("GET commit status=%d", code)
	}
	if code := doBudgetRequest(t, server, http.MethodGet, "/api/v1/budget?bad=1", nil).Code; code != http.StatusBadRequest {
		t.Fatalf("bad query status=%d", code)
	}
	if code := doBudgetRequest(t, server, http.MethodGet, "/api/v1/budget?month=2026-13", nil).Code; code != http.StatusBadRequest {
		t.Fatalf("bad month status=%d", code)
	}
	if code := doBudgetRequest(t, server, http.MethodGet, "/api/v1/budget/unknown", nil).Code; code != http.StatusNotFound {
		t.Fatalf("unknown path status=%d", code)
	}

	emptyServer, err := NewServer(Config{Store: snapshot.NewStore(nil), Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	if code := doBudgetRequest(t, emptyServer, http.MethodGet, "/api/v1/budget", nil).Code; code != http.StatusServiceUnavailable {
		t.Fatalf("nil snapshot status=%d", code)
	}
	if code := doBudgetRequest(t, emptyServer, http.MethodPost, "/api/v1/budget/config", report.BudgetConfig{}).Code; code != http.StatusServiceUnavailable {
		t.Fatalf("nil snapshot config status=%d", code)
	}
}

func TestHandleBudgetRecurringCommitDefaultsToMainFile(t *testing.T) {
	server, entry := setupBudgetHTTPServer(t, budgetHTTPBaseLedger, "", "")
	cfg := report.BudgetConfig{Recurring: []report.RecurringTemplate{
		{ID: "gym", Name: "Gym", Day: 15, Payee: "Gym", Narration: "Membership", FromAccount: "Assets:Cash", ToAccount: "Expenses:Gym", Amount: 120, Currency: "CNY", Tags: []string{"health"}},
	}}
	configPath := filepath.Join(filepath.Dir(entry), budgetConfigFileName)
	writeBudgetConfigFile(t, configPath, cfg)

	initial := server.store.Current()
	before, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}

	stale := doBudgetRequest(t, server, http.MethodPost, "/api/v1/budget/recurring/commit", map[string]any{
		"snapshot_id": "stale", "template_ids": []string{"gym"}, "month": "2026-01",
	})
	if stale.Code != http.StatusConflict {
		t.Fatalf("stale status=%d body=%s", stale.Code, stale.Body.String())
	}
	unknown := doBudgetRequest(t, server, http.MethodPost, "/api/v1/budget/recurring/commit", map[string]any{
		"snapshot_id": initial.ID, "template_ids": []string{"nope"}, "month": "2026-01",
	})
	if unknown.Code != http.StatusBadRequest {
		t.Fatalf("unknown template status=%d body=%s", unknown.Code, unknown.Body.String())
	}

	recorder := doBudgetRequest(t, server, http.MethodPost, "/api/v1/budget/recurring/commit", map[string]any{
		"snapshot_id": initial.ID, "template_ids": []string{"gym"}, "month": "2026-01",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("commit status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var committed struct {
		SnapshotID string `json:"snapshot_id"`
		Written    int    `json:"written"`
		Count      int    `json:"count"`
		Target     string `json:"target"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &committed); err != nil {
		t.Fatal(err)
	}
	if committed.Written != 1 || committed.Count != 1 || committed.Target != "main.bean" {
		t.Fatalf("commit=%+v", committed)
	}
	if committed.SnapshotID == "" || committed.SnapshotID == initial.ID {
		t.Fatalf("snapshot id did not change: %q", committed.SnapshotID)
	}
	if server.store.Current().ID != committed.SnapshotID {
		t.Fatalf("store snapshot=%q want %q", server.store.Current().ID, committed.SnapshotID)
	}
	after, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(after), strings.TrimRight(string(before), "\r\n")) {
		t.Fatalf("original ledger content was not preserved")
	}
	if !strings.Contains(string(after), "2026-01-15 * \"Gym\" \"Membership\" #health") ||
		!strings.Contains(string(after), "Expenses:Gym  120 CNY") {
		t.Fatalf("appended ledger=%s", after)
	}

	response := decodeBudgetResponse(t, doBudgetRequest(t, server, http.MethodGet, "/api/v1/budget?month=2026-01", nil))
	if len(response.Report.Recurring) != 1 || !response.Report.Recurring[0].AlreadyPosted {
		t.Fatalf("recurring after commit=%+v", response.Report.Recurring)
	}

	second := doBudgetRequest(t, server, http.MethodPost, "/api/v1/budget/recurring/commit", map[string]any{
		"snapshot_id": committed.SnapshotID, "template_ids": []string{"gym"}, "month": "2026-01",
	})
	if second.Code != http.StatusOK {
		t.Fatalf("second commit status=%d body=%s", second.Code, second.Body.String())
	}
	var secondBody struct {
		SnapshotID string `json:"snapshot_id"`
		Written    int    `json:"written"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &secondBody); err != nil {
		t.Fatal(err)
	}
	if secondBody.Written != 0 || secondBody.SnapshotID != committed.SnapshotID {
		t.Fatalf("second commit=%+v", secondBody)
	}
	afterSecond, err := os.ReadFile(entry)
	if err != nil || string(afterSecond) != string(after) {
		t.Fatalf("second commit changed file")
	}
}

func TestHandleBudgetRecurringCommitUsesMonthlyFileAndRollsBackInvalidLedger(t *testing.T) {
	mainLedger := `option "operating_currency" "CNY"
include "transactions/2026/2026-01.bean"
2000-01-01 open Assets:Cash CNY
2000-01-01 open Expenses:Sub CNY
2000-01-01 open Expenses:Gym CNY
`
	server, entry := setupBudgetHTTPServer(t, mainLedger, "transactions/2026/2026-01.bean", "; monthly file\n")
	ledgerDir := filepath.Dir(entry)
	monthlyPath := filepath.Join(ledgerDir, "transactions", "2026", "2026-01.bean")
	mainBefore, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}
	cfg := report.BudgetConfig{Recurring: []report.RecurringTemplate{
		{ID: "sub", Name: "Sub", Day: 20, Payee: "Service", Narration: "Subscription", FromAccount: "Assets:Cash", ToAccount: "Expenses:Sub", Amount: 50, Currency: "CNY"},
	}}
	writeBudgetConfigFile(t, filepath.Join(ledgerDir, budgetConfigFileName), cfg)
	initial := server.store.Current()
	recorder := doBudgetRequest(t, server, http.MethodPost, "/api/v1/budget/recurring/commit", map[string]any{
		"snapshot_id": initial.ID, "template_ids": []string{"sub"}, "month": "2026-01",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("commit status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var committed struct {
		SnapshotID string `json:"snapshot_id"`
		Written    int    `json:"written"`
		Target     string `json:"target"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &committed); err != nil {
		t.Fatal(err)
	}
	if committed.Written != 1 || committed.Target != "transactions/2026/2026-01.bean" || committed.SnapshotID == initial.ID {
		t.Fatalf("commit=%+v", committed)
	}
	mainAfter, err := os.ReadFile(entry)
	if err != nil || string(mainAfter) != string(mainBefore) {
		t.Fatalf("main ledger was modified: %q err=%v", mainAfter, err)
	}
	monthly, err := os.ReadFile(monthlyPath)
	if err != nil || !strings.Contains(string(monthly), "2026-01-20 * \"Service\" \"Subscription\"") {
		t.Fatalf("monthly ledger=%q err=%v", monthly, err)
	}

	// A template targeting an unopened account must be rolled back atomically.
	badCfg := report.BudgetConfig{Recurring: []report.RecurringTemplate{
		{ID: "bad", Name: "Bad", Day: 10, Payee: "Bad", Narration: "Bad", FromAccount: "Assets:Cash", ToAccount: "Expenses:Missing", Amount: 9, Currency: "CNY"},
		{ID: "escape", Name: "Escape", Day: 10, Payee: "Escape", Narration: "Escape", FromAccount: "Assets:Cash", ToAccount: "Expenses:Sub", Amount: 9, Currency: "CNY"},
	}}
	writeBudgetConfigFile(t, filepath.Join(ledgerDir, budgetConfigFileName), badCfg)
	current := server.store.Current()
	beforeBad, err := os.ReadFile(monthlyPath)
	if err != nil {
		t.Fatal(err)
	}
	bad := doBudgetRequest(t, server, http.MethodPost, "/api/v1/budget/recurring/commit", map[string]any{
		"snapshot_id": current.ID, "template_ids": []string{"bad"}, "month": "2026-02",
	})
	if bad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad commit status=%d body=%s", bad.Code, bad.Body.String())
	}
	afterBad, err := os.ReadFile(monthlyPath)
	if err != nil || string(afterBad) != string(beforeBad) {
		t.Fatalf("failed commit did not restore ledger: %q err=%v", afterBad, err)
	}
	if server.store.Current().ID != current.ID {
		t.Fatalf("failed commit changed snapshot")
	}
	if matches, _ := filepath.Glob(filepath.Join(ledgerDir, ".orangecount-budget-*")); len(matches) != 0 {
		t.Fatalf("temp files left: %v", matches)
	}

	escape := doBudgetRequest(t, server, http.MethodPost, "/api/v1/budget/recurring/commit", map[string]any{
		"snapshot_id": current.ID, "template_ids": []string{"escape"}, "month": "2026-03", "target": "../outside.bean",
	})
	if escape.Code != http.StatusBadRequest {
		t.Fatalf("escape target status=%d body=%s", escape.Code, escape.Body.String())
	}
}

func TestHandleBudgetRejectsCrossOriginMutations(t *testing.T) {
	server, _ := setupBudgetHTTPServer(t, budgetHTTPBaseLedger, "", "")
	request := httptest.NewRequest(http.MethodPost, "/api/v1/budget/config", strings.NewReader("{}"))
	request.Header.Set("Origin", "https://evil.example")
	recorder := httptest.NewRecorder()
	server.handleBudget(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("origin status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	request = httptest.NewRequest(http.MethodPost, "/api/v1/budget/recurring/commit", strings.NewReader("{}"))
	request.Header.Set("Origin", "https://evil.example")
	recorder = httptest.NewRecorder()
	server.handleBudget(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("origin status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func writeBudgetConfigFile(t *testing.T, path string, cfg report.BudgetConfig) {
	t.Helper()
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
