// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orangecount/internal/snapshot"
)

func setupReconcileServer(t *testing.T, ledgerText string, files map[string]string) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	entry := filepath.Join(dir, "main.bean")
	if err := os.WriteFile(entry, []byte(ledgerText), 0o600); err != nil {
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
	return server, entry
}

func postReconcileUpload(t *testing.T, server *Server, filename, content string, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for key, value := range fields {
		if err := writer.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/reconcile/upload", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()
	server.handleReconcile(recorder, request)
	return recorder
}

func postReconcileCommit(t *testing.T, server *Server, payload any) *httptest.ResponseRecorder {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/reconcile/commit", bytes.NewReader(encoded))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	server.handleReconcile(recorder, request)
	return recorder
}

func decodeReconcileUpload(t *testing.T, recorder *httptest.ResponseRecorder) reconcileUploadResponse {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("upload status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response reconcileUploadResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode upload response: %v body=%s", err, recorder.Body.String())
	}
	return response
}

var reconcileAlipayCSV = strings.Join([]string{
	"支付宝交易记录明细查询",
	"交易时间,交易对方,商品名称,收/支,金额,交易状态,收/付款方式",
	"2026-01-05 12:00:00,星巴克,咖啡,支出,25.00,交易成功,余额宝",
	"2026-01-10 12:30:00,麦当劳,午餐,支出,45.60,交易成功,余额宝",
	"2026-01-12 09:00:00,盒马,生鲜,支出,88.00,交易成功,余额宝",
	"2026-01-14 10:00:00,盒马,生鲜退款,收入,88.00,交易成功,余额宝",
	"",
}, "\n")

var reconcileLedger = strings.Join([]string{
	"2000-01-01 open Assets:Alipay CNY",
	"2000-01-01 open Expenses:Uncategorized CNY",
	"2000-01-01 open Income:Uncategorized CNY",
	"2000-01-01 open Equity:Opening CNY",
	`2026-01-02 * "seed"`,
	"  Assets:Alipay 1000 CNY",
	"  Equity:Opening -1000 CNY",
	`2026-01-05 * "星巴克" "咖啡"`,
	"  Expenses:Uncategorized 25.00 CNY",
	"  Assets:Alipay -25.00 CNY",
	"",
}, "\n")

func TestHandleReconcileMetaListsImportersAndAccounts(t *testing.T) {
	ledgerText := strings.Join([]string{
		"2000-01-01 open Assets:Alipay CNY",
		"2000-01-01 open Assets:Bank CNY",
		"2000-01-01 open Liabilities:CreditCard CNY",
		"2000-01-01 open Expenses:Uncategorized CNY",
		"2000-01-01 open Income:Uncategorized CNY",
		"2000-01-01 open Equity:Opening CNY",
		`2026-01-02 * "seed"`,
		"  Assets:Bank 100 CNY",
		"  Equity:Opening -100 CNY",
		"",
	}, "\n")
	server, _ := setupReconcileServer(t, ledgerText, nil)

	recorder := httptest.NewRecorder()
	server.handleReconcile(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/reconcile/meta", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("meta status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response reconcileMetaResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode meta: %v body=%s", err, recorder.Body.String())
	}
	if response.SnapshotID != server.store.Current().ID {
		t.Fatalf("snapshot_id=%q want %q", response.SnapshotID, server.store.Current().ID)
	}
	importers := map[string]string{}
	for _, item := range response.Importers {
		importers[item.Name] = item.Description
	}
	for _, name := range []string{"alipay", "wechat", "csv", "cmb-credit", "cgb-credit"} {
		if strings.TrimSpace(importers[name]) == "" {
			t.Fatalf("importer %q missing or empty description: %+v", name, response.Importers)
		}
	}
	accounts := map[string]bool{}
	for _, account := range response.Accounts {
		accounts[account] = true
	}
	for _, account := range []string{"Assets:Alipay", "Assets:Bank", "Liabilities:CreditCard", "Expenses:Uncategorized", "Income:Uncategorized"} {
		if !accounts[account] {
			t.Fatalf("account %q missing from %+v", account, response.Accounts)
		}
	}
	if accounts["Equity:Opening"] {
		t.Fatalf("non-reconcile account leaked into %+v", response.Accounts)
	}

	wrongMethod := httptest.NewRecorder()
	server.handleReconcile(wrongMethod, httptest.NewRequest(http.MethodPost, "/api/v1/reconcile/meta", nil))
	if wrongMethod.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST meta status=%d want 405", wrongMethod.Code)
	}
}

func TestHandleReconcileUploadDetectsMissingAndOffsetRefund(t *testing.T) {
	server, _ := setupReconcileServer(t, reconcileLedger, nil)
	recorder := postReconcileUpload(t, server, "alipay.csv", reconcileAlipayCSV, map[string]string{"importer": "alipay"})
	response := decodeReconcileUpload(t, recorder)

	if response.SnapshotID != server.store.Current().ID {
		t.Fatalf("snapshot_id=%q want %q", response.SnapshotID, server.store.Current().ID)
	}
	if response.Importer != "alipay" || response.Filename != "alipay.csv" {
		t.Fatalf("importer=%q filename=%q", response.Importer, response.Filename)
	}
	if response.Result.MatchedCount != 1 {
		t.Fatalf("matched_count=%d want 1: %+v", response.Result.MatchedCount, response.Result)
	}
	if response.Result.OffsetRefundCount != 1 || len(response.Result.OffsetRefunds) != 1 {
		t.Fatalf("offset refunds=%+v", response.Result.OffsetRefunds)
	}
	if response.Result.OffsetRefunds[0].Expense.Payee != "盒马" || response.Result.OffsetRefunds[0].Refund.Payee != "盒马" {
		t.Fatalf("unexpected offset pair=%+v", response.Result.OffsetRefunds[0])
	}
	if len(response.Result.AmountDiffHints) != 0 {
		t.Fatalf("amount_diff_hints=%+v", response.Result.AmountDiffHints)
	}
	if len(response.Result.Missing) != 1 {
		t.Fatalf("missing=%+v", response.Result.Missing)
	}
	missing := response.Result.Missing[0]
	if missing.Payee != "麦当劳" || missing.Amount != "45.6" || missing.Currency != "CNY" {
		t.Fatalf("unexpected missing item=%+v", missing)
	}
	if len(response.Result.Extra) != 0 {
		t.Fatalf("extra=%+v", response.Result.Extra)
	}
}

func TestHandleReconcileCommitAppendsAndReconcileMissingZero(t *testing.T) {
	childPath := "transactions/2026/2026-01.bean"
	mainText := strings.Join([]string{
		"2000-01-01 open Assets:Alipay CNY",
		"2000-01-01 open Expenses:Uncategorized CNY",
		"2000-01-01 open Income:Uncategorized CNY",
		"2000-01-01 open Equity:Opening CNY",
		`include "` + childPath + `"`,
		"",
	}, "\n")
	childText := strings.Join([]string{
		`2026-01-02 * "seed"`,
		"  Assets:Alipay 1000 CNY",
		"  Equity:Opening -1000 CNY",
		`2026-01-05 * "星巴克" "咖啡"`,
		"  Expenses:Uncategorized 25.00 CNY",
		"  Assets:Alipay -25.00 CNY",
		"",
	}, "\n")
	server, entryPath := setupReconcileServer(t, mainText, map[string]string{childPath: childText})
	childPathAbs := filepath.Join(filepath.Dir(entryPath), filepath.FromSlash(childPath))

	before := decodeReconcileUpload(t, postReconcileUpload(t, server, "alipay.csv", reconcileAlipayCSV, nil))
	if before.Importer != "alipay" || len(before.Result.Missing) != 1 {
		t.Fatalf("before commit upload=%+v", before)
	}
	oldSnapshot := before.SnapshotID

	commitRecorder := postReconcileCommit(t, server, map[string]any{
		"snapshot_id": oldSnapshot,
		"entries": []map[string]any{{
			"date":            "2026-01-10",
			"payee":           "麦当劳",
			"narration":       "午餐",
			"account":         "Expenses:Uncategorized",
			"counter_account": "Assets:Alipay",
			"amount":          "45.60",
			"currency":        "CNY",
			"tags":            []string{"reconcile"},
		}},
	})
	if commitRecorder.Code != http.StatusOK {
		t.Fatalf("commit status=%d body=%s", commitRecorder.Code, commitRecorder.Body.String())
	}
	var commit struct {
		Published  bool   `json:"published"`
		SnapshotID string `json:"snapshot_id"`
		Target     string `json:"target"`
		Count      int    `json:"count"`
		Written    int    `json:"written"`
	}
	if err := json.Unmarshal(commitRecorder.Body.Bytes(), &commit); err != nil {
		t.Fatalf("decode commit: %v body=%s", err, commitRecorder.Body.String())
	}
	if !commit.Published || commit.Count != 1 || commit.Written != 1 {
		t.Fatalf("commit=%+v", commit)
	}
	if commit.Target != childPath {
		t.Fatalf("auto target=%q want %q", commit.Target, childPath)
	}
	if commit.SnapshotID == "" || commit.SnapshotID == oldSnapshot || commit.SnapshotID != server.store.Current().ID {
		t.Fatalf("new snapshot=%q old=%q current=%q", commit.SnapshotID, oldSnapshot, server.store.Current().ID)
	}

	mainAfter, err := os.ReadFile(entryPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(mainAfter) != mainText {
		t.Fatalf("main entry changed: %q", mainAfter)
	}
	childAfter, err := os.ReadFile(childPathAbs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(childAfter), strings.TrimRight(childText, "\n")+"\n\n") {
		t.Fatalf("child content not appended atomically: %q", childAfter)
	}
	if !strings.Contains(string(childAfter), `2026-01-10 * "麦当劳" "午餐" #reconcile`) {
		t.Fatalf("child missing committed transaction: %q", childAfter)
	}
	if !strings.Contains(string(childAfter), "Expenses:Uncategorized 45.6 CNY") || !strings.Contains(string(childAfter), "Assets:Alipay -45.6 CNY") {
		t.Fatalf("child postings incorrect: %q", childAfter)
	}
	backup, err := os.ReadFile(childPathAbs + ".orangecount.bak")
	if err != nil {
		t.Fatalf("backup missing: %v", err)
	}
	if string(backup) != childText {
		t.Fatalf("backup content=%q want %q", backup, childText)
	}

	after := decodeReconcileUpload(t, postReconcileUpload(t, server, "alipay.csv", reconcileAlipayCSV, nil))
	if after.SnapshotID != commit.SnapshotID {
		t.Fatalf("after snapshot=%q want %q", after.SnapshotID, commit.SnapshotID)
	}
	if after.Result.MissingCount != 0 || len(after.Result.Missing) != 0 {
		t.Fatalf("after commit missing=%+v", after.Result.Missing)
	}
	if after.Result.MatchedCount != 2 {
		t.Fatalf("after commit matched_count=%d want 2", after.Result.MatchedCount)
	}
	if after.Result.OffsetRefundCount != 1 || len(after.Result.OffsetRefunds) != 1 {
		t.Fatalf("after commit offset refunds=%+v", after.Result.OffsetRefunds)
	}
}

func TestHandleReconcileCommitFallsBackToEntryFile(t *testing.T) {
	ledgerText := strings.Join([]string{
		"2000-01-01 open Assets:Alipay CNY",
		"2000-01-01 open Expenses:Uncategorized CNY",
		"2000-01-01 open Equity:Opening CNY",
		`2026-01-02 * "seed"`,
		"  Assets:Alipay 1000 CNY",
		"  Equity:Opening -1000 CNY",
		"",
	}, "\n")
	server, entryPath := setupReconcileServer(t, ledgerText, nil)
	recorder := postReconcileCommit(t, server, map[string]any{
		"snapshot_id": server.store.Current().ID,
		"entries": []map[string]any{{
			"date":            "2026-02-03",
			"payee":           "麦当劳",
			"narration":       "午餐",
			"account":         "Expenses:Uncategorized",
			"counter_account": "Assets:Alipay",
			"amount":          "45.60",
			"currency":        "CNY",
		}},
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("commit status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var commit struct {
		Target string `json:"target"`
		Count  int    `json:"count"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &commit); err != nil {
		t.Fatal(err)
	}
	if commit.Target != "main.bean" || commit.Count != 1 {
		t.Fatalf("commit=%+v", commit)
	}
	content, err := os.ReadFile(entryPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), `2026-02-03 * "麦当劳" "午餐"`) {
		t.Fatalf("entry not appended: %q", content)
	}
}

func TestHandleReconcileUploadRejectsMissingFileAndTooLargeBody(t *testing.T) {
	server, _ := setupReconcileServer(t, reconcileLedger, nil)

	var empty bytes.Buffer
	writer := multipart.NewWriter(&empty)
	if err := writer.WriteField("importer", "alipay"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/reconcile/upload", &empty)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()
	server.handleReconcile(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("missing file status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	oversized := strings.Repeat("x", reconcileMaxUploadBytes+1024)
	tooLarge := postReconcileUpload(t, server, "huge.csv", oversized, nil)
	if tooLarge.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload status=%d want 413 body=%s", tooLarge.Code, tooLarge.Body.String())
	}
}
