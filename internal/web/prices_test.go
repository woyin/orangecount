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

	"orangecount/internal/pricesource"
	"orangecount/internal/snapshot"
)

func setupPriceServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	const content = "2000-01-01 open Assets:Cash USD\n2000-01-01 open Equity:Opening USD\n"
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
	return server, entry, content
}

func postPriceJSON(t *testing.T, server *Server, path string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(encoded))
	request.Header.Set("Content-Type", "application/json")
	server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func fixedPricePayload() map[string]any {
	return map[string]any{
		"source": "fixed", "base": "EUR", "quote": "USD", "date": "2026-08-06", "rate": "1.10", "target": "main.bean",
	}
}

func previewPrice(t *testing.T, server *Server) pricePreviewResponse {
	t.Helper()
	recorder := postPriceJSON(t, server, "/api/v1/prices/preview", fixedPricePayload())
	if recorder.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response pricePreviewResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func TestPriceFetchSupportsOfflineSourcesAndRejectsNetwork(t *testing.T) {
	server, _, _ := setupPriceServer(t)
	cases := []struct {
		name     string
		payload  map[string]any
		wantRate string
	}{
		{
			name:     "fixed",
			payload:  map[string]any{"source": "fixed", "base": "EUR", "quote": "USD", "date": "2026-08-06", "rate": "1.10"},
			wantRate: "1.10",
		},
		{
			name: "manual",
			payload: map[string]any{
				"source": "manual", "base": "USD", "quote": "EUR", "date": "2026-01-20",
				"quotes": []map[string]string{{"base": "USD", "quote": "EUR", "date": "2026-01-01", "rate": "0.90"}},
			},
			wantRate: "0.90",
		},
		{
			name: "csv",
			payload: map[string]any{
				"source": "csv", "base": "USD", "quote": "EUR", "date": "2026-03-01",
				"csv": "date,base,quote,rate\n2026-02-01,USD,EUR,0.91\n",
			},
			wantRate: "0.91",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := postPriceJSON(t, server, "/api/v1/prices/fetch", tc.payload)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			var response struct {
				Quote pricesource.Quote `json:"quote"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response.Quote.Rate != tc.wantRate {
				t.Fatalf("quote=%+v", response.Quote)
			}
		})
	}
	network := postPriceJSON(t, server, "/api/v1/prices/fetch", map[string]any{
		"source": "http", "base": "EUR", "quote": "USD", "date": "2026-08-06",
	})
	if network.Code != http.StatusBadRequest || !strings.Contains(network.Body.String(), "unsupported source") {
		t.Fatalf("network fetch status=%d body=%s", network.Code, network.Body.String())
	}
}

func TestPricePreviewCommitRoundTrip(t *testing.T) {
	server, entry, original := setupPriceServer(t)
	preview := previewPrice(t, server)
	if !preview.Valid || preview.PreviewID == "" || preview.Token != preview.PreviewID || preview.SnapshotID == "" {
		t.Fatalf("preview=%+v", preview)
	}
	if preview.Target != "main.bean" || preview.Directive != "2026-08-06 price EUR 1.10 USD" || preview.Entry.QuoteCurrency != "USD" {
		t.Fatalf("preview=%+v", preview)
	}
	afterPreview, err := os.ReadFile(entry)
	if err != nil || string(afterPreview) != original {
		t.Fatalf("preview changed ledger: %q err=%v", afterPreview, err)
	}
	if _, err := os.Stat(entry + ".orangecount.bak"); !os.IsNotExist(err) {
		t.Fatalf("preview created a backup: %v", err)
	}

	commit := postPriceJSON(t, server, "/api/v1/prices/commit", map[string]any{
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
		Directive  string `json:"directive"`
	}
	if err := json.Unmarshal(commit.Body.Bytes(), &committed); err != nil {
		t.Fatal(err)
	}
	if !committed.Published || committed.SnapshotID == "" || committed.SnapshotID == preview.SnapshotID || committed.Backup == "" || committed.Target != "main.bean" {
		t.Fatalf("commit=%+v", committed)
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
}

func TestPricePreviewExpiresBeforeCommit(t *testing.T) {
	server, entry, original := setupPriceServer(t)
	now := int64(100)
	server.pricePreviews.store.nowUnix = func() int64 { return now }
	preview := previewPrice(t, server)
	now += int64(pricePreviewTTL.Seconds()) + 1
	commit := postPriceJSON(t, server, "/api/v1/prices/commit", map[string]any{
		"preview_id": preview.PreviewID, "expected_snapshot_id": preview.SnapshotID,
	})
	if commit.Code != http.StatusNotFound {
		t.Fatalf("expired commit status=%d body=%s", commit.Code, commit.Body.String())
	}
	after, err := os.ReadFile(entry)
	if err != nil || string(after) != original {
		t.Fatalf("expired commit changed ledger: %q err=%v", after, err)
	}
}

func TestPriceCommitRejectsReplay(t *testing.T) {
	server, entry, _ := setupPriceServer(t)
	preview := previewPrice(t, server)
	payload := map[string]any{"preview_id": preview.PreviewID, "expected_snapshot_id": preview.SnapshotID}
	first := postPriceJSON(t, server, "/api/v1/prices/commit", payload)
	if first.Code != http.StatusOK {
		t.Fatalf("first commit status=%d body=%s", first.Code, first.Body.String())
	}
	replay := postPriceJSON(t, server, "/api/v1/prices/commit", payload)
	if replay.Code != http.StatusNotFound {
		t.Fatalf("replay status=%d body=%s", replay.Code, replay.Body.String())
	}
	written, err := os.ReadFile(entry)
	if err != nil || strings.Count(string(written), "2026-08-06 price EUR 1.10 USD") != 1 {
		t.Fatalf("written=%q err=%v", written, err)
	}
}

func TestPriceCommitRejectsChangedSourceAndSnapshot(t *testing.T) {
	t.Run("disk drift", func(t *testing.T) {
		server, entry, original := setupPriceServer(t)
		preview := previewPrice(t, server)
		external := original + "; external change\n"
		if err := os.WriteFile(entry, []byte(external), 0o600); err != nil {
			t.Fatal(err)
		}
		commit := postPriceJSON(t, server, "/api/v1/prices/commit", map[string]any{
			"preview_id": preview.PreviewID, "expected_snapshot_id": preview.SnapshotID,
		})
		if commit.Code != http.StatusConflict {
			t.Fatalf("drift commit status=%d body=%s", commit.Code, commit.Body.String())
		}
		got, err := os.ReadFile(entry)
		if err != nil || string(got) != external {
			t.Fatalf("external change was overwritten: %q err=%v", got, err)
		}
		if _, err := os.Stat(entry + ".orangecount.bak"); !os.IsNotExist(err) {
			t.Fatalf("drift created backup: %v", err)
		}
	})
	t.Run("stale snapshot", func(t *testing.T) {
		server, entry, original := setupPriceServer(t)
		preview := previewPrice(t, server)
		if err := os.WriteFile(entry, []byte(original+"; changed\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if reloaded := server.store.Reload(entry, snapshot.BuildOptions{}); reloaded.Snapshot == nil {
			t.Fatalf("reload diagnostics=%+v", reloaded.Diagnostics)
		}
		commit := postPriceJSON(t, server, "/api/v1/prices/commit", map[string]any{
			"preview_id": preview.PreviewID, "expected_snapshot_id": preview.SnapshotID,
		})
		if commit.Code != http.StatusConflict {
			t.Fatalf("stale commit status=%d body=%s", commit.Code, commit.Body.String())
		}
		got, _ := os.ReadFile(entry)
		if strings.Contains(string(got), "price EUR") {
			t.Fatalf("stale commit wrote price: %q", got)
		}
	})
	t.Run("mismatched expected snapshot", func(t *testing.T) {
		server, entry, original := setupPriceServer(t)
		preview := previewPrice(t, server)
		commit := postPriceJSON(t, server, "/api/v1/prices/commit", map[string]any{
			"preview_id": preview.PreviewID, "expected_snapshot_id": "stale",
		})
		if commit.Code != http.StatusConflict {
			t.Fatalf("expected mismatch status=%d body=%s", commit.Code, commit.Body.String())
		}
		got, _ := os.ReadFile(entry)
		if string(got) != original {
			t.Fatalf("mismatch changed ledger: %q", got)
		}
	})
}

func TestPricesAPIReportsSourcesAndRejectsUnsafeTarget(t *testing.T) {
	server, entry, original := setupPriceServer(t)
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/prices", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"sources":["manual","fixed","csv","ecb","eastmoney","sge","yahoo"]`) {
		t.Fatalf("list status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	payload := fixedPricePayload()
	payload["target"] = "../main.bean"
	unsafe := postPriceJSON(t, server, "/api/v1/prices/preview", payload)
	if unsafe.Code != http.StatusBadRequest {
		t.Fatalf("unsafe target status=%d body=%s", unsafe.Code, unsafe.Body.String())
	}
	badRate := fixedPricePayload()
	badRate["rate"] = "1e3"
	if resp := postPriceJSON(t, server, "/api/v1/prices/preview", badRate); resp.Code != http.StatusBadRequest {
		t.Fatalf("bad rate status=%d body=%s", resp.Code, resp.Body.String())
	}
	missing := postPriceJSON(t, server, "/api/v1/prices/commit", map[string]any{"preview_id": "missing"})
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing preview status=%d body=%s", missing.Code, missing.Body.String())
	}
	got, _ := os.ReadFile(entry)
	if string(got) != original {
		t.Fatalf("rejected requests changed ledger: %q", got)
	}
}
