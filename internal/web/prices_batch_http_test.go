// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"orangecount/internal/snapshot"
)

const priceBatchLedger = "2000-01-01 open Assets:Cash EUR\n" +
	"2000-01-01 open Equity:Opening EUR\n" +
	"2026-01-01 * \"seed\"\n" +
	"  Assets:Cash  100 EUR\n" +
	"  Equity:Opening  -100 EUR\n"

const priceBatchConfig = `{"version":2,"default_quote":"USD","routes":[{"pattern":"EUR","source":"yahoo","quote":"USD"}]}`

func setupPriceBatchServer(t *testing.T, ledgerContent, configContent string) (*Server, string, string) {
	t.Helper()
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	if err := os.WriteFile(entry, []byte(ledgerContent), 0o600); err != nil {
		t.Fatal(err)
	}
	if configContent != "" {
		if err := os.WriteFile(filepath.Join(dir, "orangecount.prices.json"), []byte(configContent), 0o600); err != nil {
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
	return server, entry, ledgerContent
}

func postPriceBatchPreview(t *testing.T, server *Server, payload any) *httptest.ResponseRecorder {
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
	request := httptest.NewRequest(http.MethodPost, "/api/v1/prices/batch/preview", body)
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	server.handlePriceBatchPreview(recorder, request, server.store.Current())
	return recorder
}

func postPriceBatchCommit(t *testing.T, server *Server, payload any) *httptest.ResponseRecorder {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/prices/batch/commit", bytes.NewReader(encoded))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	server.handlePriceBatchCommit(recorder, request, server.store.Current())
	return recorder
}

func TestPriceBatchPreviewCommitRoundTrip(t *testing.T) {
	server, entry, original := setupPriceBatchServer(t, priceBatchLedger, priceBatchConfig)
	calls := 0
	stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
		calls++
		if request.URL.Host != "query1.finance.yahoo.com" || request.URL.Path != "/v8/finance/chart/EUR" {
			return nil, fmt.Errorf("unexpected upstream URL %s", request.URL.String())
		}
		return priceHTTPResponse(http.StatusOK, "application/json", yahooChartBody(t, "2026-08-06", "1.10")), nil
	})

	recorder := postPriceBatchPreview(t, server, map[string]any{"date": "2026-08-06"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var preview priceBatchPreviewResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if !preview.Valid || preview.PreviewID == "" || preview.Token != preview.PreviewID {
		t.Fatalf("preview=%+v", preview)
	}
	if preview.SnapshotID != server.store.Current().ID || preview.Target != "main.bean" || preview.Date != "2026-08-06" {
		t.Fatalf("preview=%+v", preview)
	}
	if preview.Count != 1 || preview.Directive != "2026-08-06 price EUR 1.10 USD" {
		t.Fatalf("preview=%+v", preview)
	}
	if len(preview.Updates) != 1 || preview.Updates[0].Commodity != "EUR" || preview.Updates[0].Source != "yahoo" || preview.Updates[0].Quote.Rate != "1.10" {
		t.Fatalf("updates=%+v", preview.Updates)
	}
	if len(preview.Skipped) != 0 || len(preview.Failed) != 0 {
		t.Fatalf("skipped=%+v failed=%+v", preview.Skipped, preview.Failed)
	}
	if calls != 1 {
		t.Fatalf("upstream calls=%d, want 1", calls)
	}
	afterPreview, err := os.ReadFile(entry)
	if err != nil || string(afterPreview) != original {
		t.Fatalf("preview changed ledger: %q err=%v", afterPreview, err)
	}
	if _, err := os.Stat(entry + ".orangecount.bak"); !os.IsNotExist(err) {
		t.Fatalf("preview created a backup: %v", err)
	}

	second := postPriceBatchPreview(t, server, map[string]any{"date": "2026-08-06"})
	if second.Code != http.StatusOK {
		t.Fatalf("second preview status=%d body=%s", second.Code, second.Body.String())
	}
	var secondPreview priceBatchPreviewResponse
	if err := json.Unmarshal(second.Body.Bytes(), &secondPreview); err != nil {
		t.Fatal(err)
	}
	if secondPreview.PreviewID == preview.PreviewID || secondPreview.PreviewID == "" {
		t.Fatalf("tokens were not random: %q vs %q", preview.PreviewID, secondPreview.PreviewID)
	}

	// Commit must not read the route config or hit the network: remove the
	// config file and keep counting upstream calls.
	if err := os.Remove(filepath.Join(filepath.Dir(entry), "orangecount.prices.json")); err != nil {
		t.Fatal(err)
	}
	callsBeforeCommit := calls
	commit := postPriceBatchCommit(t, server, map[string]any{
		"preview_id": preview.PreviewID, "expected_snapshot_id": preview.SnapshotID,
	})
	if commit.Code != http.StatusOK {
		t.Fatalf("commit status=%d body=%s", commit.Code, commit.Body.String())
	}
	var committed struct {
		Published  bool   `json:"published"`
		SnapshotID string `json:"snapshot_id"`
		Backup     string `json:"backup"`
		Target     string `json:"target"`
		Count      int    `json:"count"`
		Directive  string `json:"directive"`
	}
	if err := json.Unmarshal(commit.Body.Bytes(), &committed); err != nil {
		t.Fatal(err)
	}
	if !committed.Published || committed.SnapshotID == "" || committed.SnapshotID == preview.SnapshotID {
		t.Fatalf("commit=%+v", committed)
	}
	if committed.Backup == "" || committed.Target != "main.bean" || committed.Count != 1 || committed.Directive != preview.Directive {
		t.Fatalf("commit=%+v", committed)
	}
	if calls != callsBeforeCommit {
		t.Fatalf("commit hit upstream: calls %d -> %d", callsBeforeCommit, calls)
	}
	written, err := os.ReadFile(entry)
	if err != nil || !strings.Contains(string(written), "2026-08-06 price EUR 1.10 USD") {
		t.Fatalf("written=%q err=%v", written, err)
	}
	backup, err := os.ReadFile(entry + ".orangecount.bak")
	if err != nil || string(backup) != original {
		t.Fatalf("backup=%q err=%v", backup, err)
	}
	if server.store.Current().ID != committed.SnapshotID {
		t.Fatalf("current snapshot=%q committed=%q", server.store.Current().ID, committed.SnapshotID)
	}
	rebuilt := snapshot.Build(entry)
	if rebuilt.Snapshot == nil {
		t.Fatalf("rebuilt diagnostics=%+v", rebuilt.Diagnostics)
	}
	if prices := rebuilt.Snapshot.Evaluation().Prices["EUR"]; len(prices) != 1 || prices[0].Amount.String() != "1.1" {
		t.Fatalf("prices=%+v", prices)
	}

	replay := postPriceBatchCommit(t, server, map[string]any{
		"preview_id": preview.PreviewID, "expected_snapshot_id": preview.SnapshotID,
	})
	if replay.Code != http.StatusNotFound {
		t.Fatalf("replay status=%d body=%s", replay.Code, replay.Body.String())
	}
}

func TestPriceBatchPreviewAcceptsEmptyBody(t *testing.T) {
	server, _, _ := setupPriceBatchServer(t, priceBatchLedger, priceBatchConfig)
	today := time.Now().Format("2006-01-02")
	stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
		return priceHTTPResponse(http.StatusOK, "application/json", yahooChartBody(t, today, "1.10")), nil
	})
	recorder := postPriceBatchPreview(t, server, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var preview priceBatchPreviewResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Date != today || preview.Count != 1 {
		t.Fatalf("preview=%+v", preview)
	}
}

func TestPriceBatchPreviewRejectsMissingOrInvalidConfigWithoutNetwork(t *testing.T) {
	cases := []struct {
		name       string
		config     string
		wantSubstr string
	}{
		{name: "missing config", config: "", wantSubstr: "route config is required"},
		{name: "invalid config", config: "{", wantSubstr: "invalid price route config"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, entry, original := setupPriceBatchServer(t, priceBatchLedger, tc.config)
			calls := 0
			stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
				calls++
				return nil, fmt.Errorf("unexpected upstream request %s", request.URL.String())
			})
			recorder := postPriceBatchPreview(t, server, map[string]any{"date": "2026-08-06"})
			if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), tc.wantSubstr) {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if calls != 0 {
				t.Fatalf("rejected config triggered %d upstream requests", calls)
			}
			if server.priceBatchPreviewStore().len() != 0 {
				t.Fatalf("rejected config staged previews")
			}
			got, err := os.ReadFile(entry)
			if err != nil || string(got) != original {
				t.Fatalf("rejected config changed ledger: %q err=%v", got, err)
			}
		})
	}
}

func TestPriceBatchPreviewRejectsInvalidRequestsWithoutNetwork(t *testing.T) {
	cases := []struct {
		name    string
		payload map[string]any
	}{
		{name: "endpoint", payload: map[string]any{"date": "2026-08-06", "endpoint": "https://evil.example"}},
		{name: "unknown field", payload: map[string]any{"date": "2026-08-06", "foo": 1}},
		{name: "invalid date", payload: map[string]any{"date": "2026/08/06"}},
		{name: "concurrency too high", payload: map[string]any{"date": "2026-08-06", "concurrency": 99}},
		{name: "concurrency negative", payload: map[string]any{"date": "2026-08-06", "concurrency": -1}},
		{name: "invalid target", payload: map[string]any{"date": "2026-08-06", "target": "../escape.bean"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, entry, original := setupPriceBatchServer(t, priceBatchLedger, priceBatchConfig)
			calls := 0
			stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
				calls++
				return nil, fmt.Errorf("unexpected upstream request %s", request.URL.String())
			})
			recorder := postPriceBatchPreview(t, server, tc.payload)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if calls != 0 {
				t.Fatalf("rejected request reached upstream %d times", calls)
			}
			if server.priceBatchPreviewStore().len() != 0 {
				t.Fatalf("rejected request staged previews")
			}
			got, err := os.ReadFile(entry)
			if err != nil || string(got) != original {
				t.Fatalf("rejected request changed ledger: %q err=%v", got, err)
			}
		})
	}
}

func TestPriceBatchPreviewSkipsUnchangedQuote(t *testing.T) {
	ledgerContent := priceBatchLedger + "2026-08-06 price EUR 1.10 USD\n"
	server, entry, original := setupPriceBatchServer(t, ledgerContent, priceBatchConfig)
	stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
		return priceHTTPResponse(http.StatusOK, "application/json", yahooChartBody(t, "2026-08-06", "1.10")), nil
	})
	recorder := postPriceBatchPreview(t, server, map[string]any{"date": "2026-08-06"})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var preview priceBatchPreviewResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if !preview.Valid || preview.Count != 0 || preview.Directive != "" || len(preview.Updates) != 0 {
		t.Fatalf("preview=%+v", preview)
	}
	if len(preview.Skipped) != 1 || preview.Skipped[0].Reason != "unchanged" || preview.Skipped[0].Commodity != "EUR" {
		t.Fatalf("skipped=%+v", preview.Skipped)
	}
	commit := postPriceBatchCommit(t, server, map[string]any{"preview_id": preview.PreviewID, "snapshot_id": preview.SnapshotID})
	if commit.Code != http.StatusBadRequest || !strings.Contains(commit.Body.String(), "no price updates") {
		t.Fatalf("commit status=%d body=%s", commit.Code, commit.Body.String())
	}
	got, err := os.ReadFile(entry)
	if err != nil || string(got) != original {
		t.Fatalf("commit changed ledger: %q err=%v", got, err)
	}
	if _, err := os.Stat(entry + ".orangecount.bak"); !os.IsNotExist(err) {
		t.Fatalf("commit created a backup: %v", err)
	}
}

func TestPriceBatchPreviewReportsFailedAndUnrouted(t *testing.T) {
	t.Run("failed lookup", func(t *testing.T) {
		server, _, _ := setupPriceBatchServer(t, priceBatchLedger, priceBatchConfig)
		stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
			return priceHTTPResponse(http.StatusOK, "application/json", `{"chart":{"result":[],"error":null}}`), nil
		})
		recorder := postPriceBatchPreview(t, server, map[string]any{"date": "2026-08-06"})
		if recorder.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		var preview priceBatchPreviewResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &preview); err != nil {
			t.Fatal(err)
		}
		if !preview.Valid || preview.Count != 0 || len(preview.Failed) != 1 || preview.Failed[0].Commodity != "EUR" || preview.Failed[0].Error == "" {
			t.Fatalf("preview=%+v", preview)
		}
		if len(preview.Updates) != 0 {
			t.Fatalf("updates=%+v", preview.Updates)
		}
	})
	t.Run("unrouted commodity", func(t *testing.T) {
		config := `{"version":2,"default_quote":"USD","routes":[{"pattern":"GBP","source":"yahoo","quote":"USD"}]}`
		server, _, _ := setupPriceBatchServer(t, priceBatchLedger, config)
		calls := 0
		stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
			calls++
			return nil, fmt.Errorf("unexpected upstream request %s", request.URL.String())
		})
		recorder := postPriceBatchPreview(t, server, map[string]any{"date": "2026-08-06"})
		if recorder.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		var preview priceBatchPreviewResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &preview); err != nil {
			t.Fatal(err)
		}
		if preview.Count != 0 || len(preview.Skipped) != 1 || preview.Skipped[0].Reason != "unrouted" || preview.Skipped[0].Commodity != "EUR" {
			t.Fatalf("preview=%+v", preview)
		}
		if calls != 0 {
			t.Fatalf("unrouted commodity triggered %d upstream requests", calls)
		}
	})
}

func TestPriceBatchRejectsCrossOriginMissingTokenAndSnapshotMismatch(t *testing.T) {
	server, entry, original := setupPriceBatchServer(t, priceBatchLedger, priceBatchConfig)
	stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
		return priceHTTPResponse(http.StatusOK, "application/json", yahooChartBody(t, "2026-08-06", "1.10")), nil
	})

	previewRequest := httptest.NewRequest(http.MethodPost, "/api/v1/prices/batch/preview", strings.NewReader(`{"date":"2026-08-06"}`))
	previewRequest.Header.Set("Origin", "https://evil.example")
	previewRecorder := httptest.NewRecorder()
	server.handlePriceBatchPreview(previewRecorder, previewRequest, server.store.Current())
	if previewRecorder.Code != http.StatusForbidden {
		t.Fatalf("cross-origin preview status=%d body=%s", previewRecorder.Code, previewRecorder.Body.String())
	}

	commitRequest := httptest.NewRequest(http.MethodPost, "/api/v1/prices/batch/commit", strings.NewReader(`{"preview_id":"x"}`))
	commitRequest.Header.Set("Origin", "https://evil.example")
	commitRecorder := httptest.NewRecorder()
	server.handlePriceBatchCommit(commitRecorder, commitRequest, server.store.Current())
	if commitRecorder.Code != http.StatusForbidden {
		t.Fatalf("cross-origin commit status=%d body=%s", commitRecorder.Code, commitRecorder.Body.String())
	}

	missing := postPriceBatchCommit(t, server, map[string]any{"preview_id": "missing"})
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing token status=%d body=%s", missing.Code, missing.Body.String())
	}

	for _, field := range []string{"expected_snapshot_id", "snapshot_id"} {
		recorder := postPriceBatchPreview(t, server, map[string]any{"date": "2026-08-06"})
		if recorder.Code != http.StatusOK {
			t.Fatalf("preview status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		var preview priceBatchPreviewResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &preview); err != nil {
			t.Fatal(err)
		}
		mismatch := postPriceBatchCommit(t, server, map[string]any{"preview_id": preview.PreviewID, field: "other"})
		if mismatch.Code != http.StatusConflict {
			t.Fatalf("%s mismatch status=%d body=%s", field, mismatch.Code, mismatch.Body.String())
		}
	}

	got, err := os.ReadFile(entry)
	if err != nil || string(got) != original {
		t.Fatalf("rejected commits changed ledger: %q err=%v", got, err)
	}
	if _, err := os.Stat(entry + ".orangecount.bak"); !os.IsNotExist(err) {
		t.Fatalf("rejected commits created a backup: %v", err)
	}
}
