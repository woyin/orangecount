// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"orangecount/internal/authoring"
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
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"sources":["manual","fixed","csv","ecb","eastmoney","sge","tencent","yahoo"]`) {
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

type priceRoundTripFunc func(*http.Request) (*http.Response, error)

func (f priceRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

// stubPriceUpstream replaces http.DefaultTransport so providers constructed by
// pricesource.Fetch (which use their default endpoints and a nil Transport) can
// be exercised without network access. The original transport is restored when
// the test finishes.
func stubPriceUpstream(t *testing.T, handler func(*http.Request) (*http.Response, error)) {
	t.Helper()
	previous := http.DefaultTransport
	http.DefaultTransport = priceRoundTripFunc(handler)
	t.Cleanup(func() { http.DefaultTransport = previous })
}

func priceHTTPResponse(status int, contentType, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:     http.Header{"Content-Type": []string{contentType}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func yahooChartBody(t *testing.T, date, closeLiteral string) string {
	t.Helper()
	parsed, err := time.Parse("2006-01-02", date)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf(`{"chart":{"result":[{"timestamp":[%d],"indicators":{"quote":[{"close":[%s]}]}}],"error":null}}`, parsed.Unix(), closeLiteral)
}

func onlineYahooPayload() map[string]any {
	return map[string]any{
		"source": "yahoo", "symbol": "AAPL", "base": "AAPL", "quote": "USD", "date": "2026-08-06",
	}
}

func TestPriceFetchUsesDefaultOnlineSourceEndpoints(t *testing.T) {
	yahooBody := yahooChartBody(t, "2026-08-06", "123.45")
	cases := []struct {
		name     string
		payload  map[string]any
		wantHost string
		wantPath string
		wantRate string
		wantDate string
		response func(*http.Request) *http.Response
	}{
		{
			name:     "yahoo",
			payload:  onlineYahooPayload(),
			wantHost: "query1.finance.yahoo.com",
			wantPath: "/v8/finance/chart/AAPL",
			wantRate: "123.45",
			wantDate: "2026-08-06",
			response: func(*http.Request) *http.Response {
				return priceHTTPResponse(http.StatusOK, "application/json", yahooBody)
			},
		},
		{
			name:     "sge",
			payload:  map[string]any{"source": "sge", "base": "AU9999", "quote": "CNY", "date": "2026-12-18"},
			wantHost: "www.sge.com.cn",
			wantPath: "/sjzx/quotation_daily_new",
			wantRate: "792.82",
			wantDate: "2026-12-18",
			response: func(*http.Request) *http.Response {
				return priceHTTPResponse(http.StatusOK, "text/html; charset=utf-8",
					`<table><tr><th>日期</th><th>合约</th><th>收盘价</th></tr><tr><td>2026-12-18</td><td>Au99.99</td><td>792.82</td></tr></table>`)
			},
		},
		{
			name:     "eastmoney",
			payload:  map[string]any{"source": "eastmoney", "base": "FUND_110022", "quote": "CNY", "date": "2026-12-18"},
			wantHost: "api.fund.eastmoney.com",
			wantPath: "/f10/lsjz",
			wantRate: "3.0730",
			wantDate: "2026-12-18",
			response: func(*http.Request) *http.Response {
				return priceHTTPResponse(http.StatusOK, "application/json",
					`{"Data":{"LSJZList":[{"FSRQ":"2026-12-18","DWJZ":"3.0730"}],"FundType":"001","SYType":null},"ErrCode":0,"ErrMsg":null}`)
			},
		},
		{
			name:     "ecb",
			payload:  map[string]any{"source": "ecb", "base": "EUR", "quote": "USD", "date": "2026-12-18"},
			wantHost: "data-api.ecb.europa.eu",
			wantPath: "/service/data/EXR/D.USD.EUR.SP00.A",
			wantRate: "7.2",
			wantDate: "2026-12-18",
			response: func(*http.Request) *http.Response {
				return priceHTTPResponse(http.StatusOK, "text/csv",
					"KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,7.2000\n")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, _, _ := setupPriceServer(t)
			calls := 0
			stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
				calls++
				if request.URL.Host != tc.wantHost || request.URL.Path != tc.wantPath {
					return nil, fmt.Errorf("unexpected upstream URL %s", request.URL.String())
				}
				return tc.response(request), nil
			})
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
			if response.Quote.Rate != tc.wantRate || response.Quote.Date != tc.wantDate {
				t.Fatalf("quote=%+v", response.Quote)
			}
			if calls != 1 {
				t.Fatalf("upstream calls=%d, want 1", calls)
			}
		})
	}
}

// TestPriceWebUsesPersistentCache proves the fetch endpoint consults the
// configured on-disk cache: two identical requests trigger one upstream call.
func TestPriceWebUsesPersistentCache(t *testing.T) {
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
	cacheDir := t.TempDir()
	server, err := NewServer(Config{Store: snapshot.NewStore(built.Snapshot), Addr: "127.0.0.1:0", PriceCacheDir: cacheDir})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
		calls++
		return priceHTTPResponse(http.StatusOK, "application/json", yahooChartBody(t, "2026-08-06", "123.45")), nil
	})
	for run := 0; run < 2; run++ {
		recorder := postPriceJSON(t, server, "/api/v1/prices/fetch", onlineYahooPayload())
		if recorder.Code != http.StatusOK {
			t.Fatalf("run %d status=%d body=%s", run, recorder.Code, recorder.Body.String())
		}
	}
	if calls != 1 {
		t.Fatalf("upstream calls=%d, want 1", calls)
	}
	cacheData, err := os.ReadFile(filepath.Join(cacheDir, "quotes.json"))
	if err != nil {
		t.Fatalf("read cache file: %v", err)
	}
	if !json.Valid(cacheData) {
		t.Fatalf("cache file is not valid JSON: %s", cacheData)
	}
}

func TestPriceWebRejectsCustomSourceEndpoints(t *testing.T) {
	server, entry, original := setupPriceServer(t)
	calls := 0
	stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
		calls++
		return nil, fmt.Errorf("unexpected upstream request %s", request.URL.String())
	})
	const endpointSecret = "mirror-access-token-do-not-leak"
	cases := []struct {
		name    string
		path    string
		secret  string
		payload map[string]any
	}{
		{
			name: "fetch yahoo default endpoint override",
			path: "/api/v1/prices/fetch",
			payload: map[string]any{
				"source": "yahoo", "symbol": "AAPL", "base": "AAPL", "quote": "USD", "date": "2026-08-06",
				"endpoint": "https://query1.finance.yahoo.com/v8/finance/chart",
			},
		},
		{
			name:   "preview sge custom endpoint",
			path:   "/api/v1/prices/preview",
			secret: endpointSecret,
			payload: map[string]any{
				"source": "sge", "base": "AU9999", "quote": "CNY", "date": "2026-12-18",
				"endpoint": "https://evil.example/sge?token=" + endpointSecret,
			},
		},
		{
			name: "preview fixed whitespace padded endpoint",
			path: "/api/v1/prices/preview",
			payload: map[string]any{
				"source": "fixed", "base": "EUR", "quote": "USD", "date": "2026-08-06", "rate": "1.10",
				"endpoint": "  https://evil.example  ",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := postPriceJSON(t, server, tc.path, tc.payload)
			if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "custom price source endpoints are disabled in Web API") {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if tc.secret != "" && strings.Contains(recorder.Body.String(), tc.secret) {
				t.Fatalf("rejected endpoint leaked its secret: %s", recorder.Body.String())
			}
		})
	}
	if calls != 0 {
		t.Fatalf("rejected endpoint triggered %d upstream requests", calls)
	}
	got, err := os.ReadFile(entry)
	if err != nil || string(got) != original {
		t.Fatalf("rejected endpoints changed ledger: %q err=%v", got, err)
	}
	if server.pricePreviews.len() != 0 {
		t.Fatalf("rejected previews staged %d tokens", server.pricePreviews.len())
	}
	if _, err := os.Stat(entry + ".orangecount.bak"); !os.IsNotExist(err) {
		t.Fatalf("rejected endpoints created backup: %v", err)
	}
}

func TestPricePreviewRejectsInvalidTargetBeforeFetchingUpstream(t *testing.T) {
	server, entry, original := setupPriceServer(t)
	calls := 0
	stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
		calls++
		return priceHTTPResponse(http.StatusOK, "application/json", yahooChartBody(t, "2026-08-06", "123.45")), nil
	})
	payload := onlineYahooPayload()
	payload["target"] = "../escape.bean"
	recorder := postPriceJSON(t, server, "/api/v1/prices/preview", payload)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if calls != 0 {
		t.Fatalf("invalid target reached upstream %d times", calls)
	}
	if got, err := os.ReadFile(entry); err != nil || string(got) != original {
		t.Fatalf("rejected target changed ledger: %q err=%v", got, err)
	}
	if server.pricePreviews.len() != 0 {
		t.Fatalf("rejected target staged %d previews", server.pricePreviews.len())
	}
}

func TestPriceWebMapsUpstreamTransportFailureToBadGateway(t *testing.T) {
	restoreRetry := pricesource.SetYahooRetryDelayForTest(time.Millisecond)
	defer restoreRetry()
	server, entry, original := setupPriceServer(t)
	stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp: connection refused")
	})
	for _, path := range []string{"/api/v1/prices/fetch", "/api/v1/prices/preview"} {
		payload := onlineYahooPayload()
		if path == "/api/v1/prices/preview" {
			payload["target"] = "main.bean"
		}
		recorder := postPriceJSON(t, server, path, payload)
		if recorder.Code != http.StatusBadGateway {
			t.Fatalf("%s status=%d body=%s", path, recorder.Code, recorder.Body.String())
		}
	}
	got, err := os.ReadFile(entry)
	if err != nil || string(got) != original {
		t.Fatalf("transport failure changed ledger: %q err=%v", got, err)
	}
}

func TestPricePreviewCommitBindsQuotedRate(t *testing.T) {
	server, entry, _ := setupPriceServer(t)
	const date = "2026-08-06"
	rate := "123.45"
	calls := 0
	stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
		calls++
		if request.URL.Host != "query1.finance.yahoo.com" {
			return nil, fmt.Errorf("unexpected upstream host %s", request.URL.Host)
		}
		return priceHTTPResponse(http.StatusOK, "application/json", yahooChartBody(t, date, rate)), nil
	})
	previewRecorder := postPriceJSON(t, server, "/api/v1/prices/preview", map[string]any{
		"source": "yahoo", "symbol": "AAPL", "base": "AAPL", "quote": "USD", "date": date, "target": "main.bean",
	})
	if previewRecorder.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", previewRecorder.Code, previewRecorder.Body.String())
	}
	var preview pricePreviewResponse
	if err := json.Unmarshal(previewRecorder.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Quote.Rate != rate || preview.Entry.Amount != rate || preview.Entry.QuoteCurrency != "USD" ||
		preview.Directive != "2026-08-06 price AAPL 123.45 USD" {
		t.Fatalf("preview=%+v", preview)
	}
	if calls != 1 {
		t.Fatalf("preview upstream calls=%d, want 1", calls)
	}

	rate = "987.65"
	commitRecorder := postPriceJSON(t, server, "/api/v1/prices/commit", map[string]any{
		"preview_id":           preview.PreviewID,
		"token":                preview.PreviewID,
		"expected_snapshot_id": preview.SnapshotID,
		"source":               "fixed",
		"rate":                 "9.99",
		"quote":                map[string]any{"base": "AAPL", "quote": "USD", "date": date, "rate": "9.99"},
	})
	if commitRecorder.Code != http.StatusOK {
		t.Fatalf("commit status=%d body=%s", commitRecorder.Code, commitRecorder.Body.String())
	}
	var committed struct {
		Published  bool              `json:"published"`
		SnapshotID string            `json:"snapshot_id"`
		Backup     string            `json:"backup"`
		Target     string            `json:"target"`
		Directive  string            `json:"directive"`
		Quote      pricesource.Quote `json:"quote"`
		Entry      authoring.Entry   `json:"entry"`
	}
	if err := json.Unmarshal(commitRecorder.Body.Bytes(), &committed); err != nil {
		t.Fatal(err)
	}
	if !committed.Published || committed.SnapshotID == "" || committed.Backup == "" || committed.Target != "main.bean" {
		t.Fatalf("commit=%+v", committed)
	}
	if committed.Directive != preview.Directive || committed.Quote != preview.Quote {
		t.Fatalf("commit directive/quote drifted: committed=%+v preview=%+v", committed, preview)
	}
	if committed.Entry.Type != preview.Entry.Type || committed.Entry.Date != preview.Entry.Date ||
		committed.Entry.Amount != preview.Entry.Amount || committed.Entry.Currency != preview.Entry.Currency ||
		committed.Entry.QuoteCurrency != preview.Entry.QuoteCurrency {
		t.Fatalf("commit entry drifted: committed=%+v preview=%+v", committed.Entry, preview.Entry)
	}
	if calls != 1 {
		t.Fatalf("commit refetched upstream: calls=%d, want 1", calls)
	}
	written, err := os.ReadFile(entry)
	if err != nil || strings.Count(string(written), preview.Directive) != 1 {
		t.Fatalf("written=%q err=%v", written, err)
	}
	if strings.Contains(string(written), rate) || strings.Contains(string(written), "9.99") {
		t.Fatalf("commit used refetched or request-supplied quote: %q", written)
	}
	rebuilt := snapshot.Build(entry)
	if rebuilt.Snapshot == nil {
		t.Fatalf("rebuilt diagnostics=%+v", rebuilt.Diagnostics)
	}
	if prices := rebuilt.Snapshot.Evaluation().Prices["AAPL"]; len(prices) != 1 || prices[0].Amount.String() != "123.45" {
		t.Fatalf("prices=%+v", prices)
	}
}

func TestPriceWebMapsUpstreamHTTPStatuses(t *testing.T) {
	restoreRetry := pricesource.SetYahooRetryDelayForTest(time.Millisecond)
	defer restoreRetry()
	cases := []struct {
		name     string
		upstream int
		want     int
	}{
		{name: "429", upstream: http.StatusTooManyRequests, want: http.StatusTooManyRequests},
		{name: "500", upstream: http.StatusInternalServerError, want: http.StatusBadGateway},
		{name: "502", upstream: http.StatusBadGateway, want: http.StatusBadGateway},
		{name: "503", upstream: http.StatusServiceUnavailable, want: http.StatusBadGateway},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, entry, original := setupPriceServer(t)
			stubPriceUpstream(t, func(*http.Request) (*http.Response, error) {
				return priceHTTPResponse(tc.upstream, "text/plain", "upstream failed"), nil
			})
			for _, path := range []string{"/api/v1/prices/fetch", "/api/v1/prices/preview"} {
				payload := onlineYahooPayload()
				if path == "/api/v1/prices/preview" {
					payload["target"] = "main.bean"
				}
				recorder := postPriceJSON(t, server, path, payload)
				if recorder.Code != tc.want {
					t.Fatalf("%s status=%d body=%s", path, recorder.Code, recorder.Body.String())
				}
				if !strings.Contains(recorder.Body.String(), fmt.Sprintf("HTTP %d", tc.upstream)) {
					t.Fatalf("%s body=%s", path, recorder.Body.String())
				}
			}
			got, err := os.ReadFile(entry)
			if err != nil || string(got) != original {
				t.Fatalf("upstream failures changed ledger: %q err=%v", got, err)
			}
		})
	}
}

func TestPricePreviewTokensAreUniqueUnderConcurrency(t *testing.T) {
	server, _, _ := setupPriceServer(t)
	const workers = 8
	encoded, err := json.Marshal(fixedPricePayload())
	if err != nil {
		t.Fatal(err)
	}
	type previewResult struct {
		code  int
		token string
		err   string
	}
	results := make(chan previewResult, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/api/v1/prices/preview", bytes.NewReader(encoded))
			request.Header.Set("Content-Type", "application/json")
			server.Handler().ServeHTTP(recorder, request)
			if recorder.Code != http.StatusOK {
				results <- previewResult{code: recorder.Code, err: recorder.Body.String()}
				return
			}
			var response pricePreviewResponse
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				results <- previewResult{code: recorder.Code, err: err.Error()}
				return
			}
			results <- previewResult{code: recorder.Code, token: response.PreviewID}
		}()
	}
	wg.Wait()
	close(results)
	seen := make(map[string]bool, workers)
	for result := range results {
		if result.code != http.StatusOK || result.err != "" {
			t.Fatalf("preview failed: code=%d body=%s", result.code, result.err)
		}
		if result.token == "" || seen[result.token] {
			t.Fatalf("token=%q was empty or duplicated", result.token)
		}
		seen[result.token] = true
	}
	if len(seen) != workers {
		t.Fatalf("unique tokens=%d, want %d", len(seen), workers)
	}
	if server.pricePreviews.len() != workers {
		t.Fatalf("staged previews=%d, want %d", server.pricePreviews.len(), workers)
	}
}

func TestPriceCommitTokenIsSingleUseUnderConcurrency(t *testing.T) {
	server, entry, original := setupPriceServer(t)
	preview := previewPrice(t, server)
	encoded, err := json.Marshal(map[string]any{
		"preview_id": preview.PreviewID, "expected_snapshot_id": preview.SnapshotID,
	})
	if err != nil {
		t.Fatal(err)
	}
	const workers = 8
	type commitResult struct {
		code int
		body string
	}
	results := make(chan commitResult, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/api/v1/prices/commit", bytes.NewReader(encoded))
			request.Header.Set("Content-Type", "application/json")
			server.Handler().ServeHTTP(recorder, request)
			results <- commitResult{code: recorder.Code, body: recorder.Body.String()}
		}()
	}
	wg.Wait()
	close(results)
	okCount, missingCount := 0, 0
	for result := range results {
		switch result.code {
		case http.StatusOK:
			okCount++
		case http.StatusNotFound:
			missingCount++
		default:
			t.Fatalf("unexpected status=%d body=%s", result.code, result.body)
		}
	}
	if okCount != 1 || missingCount != workers-1 {
		t.Fatalf("ok=%d missing=%d, want 1 and %d", okCount, missingCount, workers-1)
	}
	written, err := os.ReadFile(entry)
	if err != nil || strings.Count(string(written), preview.Directive) != 1 {
		t.Fatalf("written=%q err=%v", written, err)
	}
	backup, err := os.ReadFile(entry + ".orangecount.bak")
	if err != nil || string(backup) != original {
		t.Fatalf("backup=%q err=%v", backup, err)
	}
}

func TestPricePreviewExpiresAtTTLBoundary(t *testing.T) {
	server, entry, original := setupPriceServer(t)
	now := int64(100)
	server.pricePreviews.store.nowUnix = func() int64 { return now }
	preview := previewPrice(t, server)
	now += int64(pricePreviewTTL.Seconds())
	commit := postPriceJSON(t, server, "/api/v1/prices/commit", map[string]any{
		"preview_id": preview.PreviewID, "expected_snapshot_id": preview.SnapshotID,
	})
	if commit.Code != http.StatusNotFound {
		t.Fatalf("boundary commit status=%d body=%s", commit.Code, commit.Body.String())
	}
	if server.pricePreviews.len() != 0 {
		t.Fatalf("expired token remains staged: %d", server.pricePreviews.len())
	}
	got, err := os.ReadFile(entry)
	if err != nil || string(got) != original {
		t.Fatalf("expired boundary commit changed ledger: %q err=%v", got, err)
	}
	if _, err := os.Stat(entry + ".orangecount.bak"); !os.IsNotExist(err) {
		t.Fatalf("expired boundary commit created backup: %v", err)
	}
}

func TestPriceWriteEndpointsRejectCrossOrigin(t *testing.T) {
	server, entry, original := setupPriceServer(t)
	calls := 0
	stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
		calls++
		return nil, fmt.Errorf("unexpected upstream request %s", request.URL.String())
	})
	for _, path := range []string{"/api/v1/prices/fetch", "/api/v1/prices/preview", "/api/v1/prices/commit"} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"source":"fixed","base":"EUR","quote":"USD","date":"2026-08-06","rate":"1.10"}`))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "http://evil.example")
		request.Host = "127.0.0.1:9"
		server.Handler().ServeHTTP(recorder, request)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("%s cross-origin status=%d body=%s", path, recorder.Code, recorder.Body.String())
		}
	}
	if calls != 0 {
		t.Fatalf("cross-origin requests triggered %d upstream requests", calls)
	}
	got, err := os.ReadFile(entry)
	if err != nil || string(got) != original {
		t.Fatalf("cross-origin requests changed ledger: %q err=%v", got, err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/prices/fetch", strings.NewReader(`{"source":"fixed","base":"EUR","quote":"USD","date":"2026-08-06","rate":"1.10"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://127.0.0.1:9")
	request.Host = "127.0.0.1:9"
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("same-origin fetch status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestPriceWebMapsMalformedUpstreamResponsesToBadGateway(t *testing.T) {
	cases := []struct {
		name        string
		contentType string
		body        string
		payload     map[string]any
	}{
		{
			name:        "yahoo invalid json",
			contentType: "application/json",
			body:        "{not-json",
			payload:     onlineYahooPayload(),
		},
		{
			name:        "yahoo invalid close",
			contentType: "application/json",
			body:        yahooChartBody(t, "2026-08-06", "1e3"),
			payload:     onlineYahooPayload(),
		},
		{
			name:        "ecb invalid rate",
			contentType: "text/csv",
			body:        "KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,1e3\n",
			payload:     map[string]any{"source": "ecb", "base": "EUR", "quote": "USD", "date": "2026-12-18"},
		},
		{
			name:        "eastmoney invalid nav",
			contentType: "application/json",
			body:        `{"Data":{"LSJZList":[{"FSRQ":"2026-12-18","DWJZ":"1e3"}],"FundType":"001","SYType":null},"ErrCode":0}`,
			payload:     map[string]any{"source": "eastmoney", "base": "FUND_110022", "quote": "CNY", "date": "2026-12-18"},
		},
		{
			name:        "sge invalid price",
			contentType: "text/html; charset=utf-8",
			body:        `<table><tr><th>日期</th><th>合约</th><th>收盘价</th></tr><tr><td>2026-12-18</td><td>Au99.99</td><td>1e3</td></tr></table>`,
			payload:     map[string]any{"source": "sge", "base": "AU9999", "quote": "CNY", "date": "2026-12-18"},
		},
		{
			name:        "sge unrecognized page",
			contentType: "text/html; charset=utf-8",
			body:        "<html><body>maintenance</body></html>",
			payload:     map[string]any{"source": "sge", "base": "AU9999", "quote": "CNY", "date": "2026-12-18"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, entry, original := setupPriceServer(t)
			stubPriceUpstream(t, func(*http.Request) (*http.Response, error) {
				return priceHTTPResponse(http.StatusOK, tc.contentType, tc.body), nil
			})
			for _, path := range []string{"/api/v1/prices/fetch", "/api/v1/prices/preview"} {
				payload := make(map[string]any, len(tc.payload)+1)
				for key, value := range tc.payload {
					payload[key] = value
				}
				if path == "/api/v1/prices/preview" {
					payload["target"] = "main.bean"
				}
				recorder := postPriceJSON(t, server, path, payload)
				if recorder.Code != http.StatusBadGateway {
					t.Fatalf("%s status=%d body=%s", path, recorder.Code, recorder.Body.String())
				}
				if !strings.Contains(recorder.Body.String(), pricesource.ErrUpstreamResponse.Error()) {
					t.Fatalf("%s body=%s", path, recorder.Body.String())
				}
			}
			if server.pricePreviews.len() != 0 {
				t.Fatalf("malformed upstream staged %d previews", server.pricePreviews.len())
			}
			got, err := os.ReadFile(entry)
			if err != nil || string(got) != original {
				t.Fatalf("malformed upstream changed ledger: %q err=%v", got, err)
			}
		})
	}
}

func TestPriceWebDoesNotTreatUpstreamTextAsRateLimit(t *testing.T) {
	server, entry, original := setupPriceServer(t)
	stubPriceUpstream(t, func(*http.Request) (*http.Response, error) {
		return priceHTTPResponse(http.StatusOK, "application/json", `{"Data":null,"ErrCode":-999,"ErrMsg":"retry HTTP 429"}`), nil
	})
	payload := map[string]any{"source": "eastmoney", "base": "FUND_110022", "quote": "CNY", "date": "2026-12-18"}
	recorder := postPriceJSON(t, server, "/api/v1/prices/fetch", payload)
	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	got, err := os.ReadFile(entry)
	if err != nil || string(got) != original {
		t.Fatalf("misclassified upstream failure changed ledger: %q err=%v", got, err)
	}
}

type webPriceCacheDiagnostics struct {
	Status      string `json:"status"`
	Hit         bool   `json:"hit"`
	Source      string `json:"source"`
	Kind        string `json:"kind"`
	Reason      string `json:"reason"`
	Stored      bool   `json:"stored"`
	StoreFailed bool   `json:"store_failed"`
}

func setupPriceServerWithCache(t *testing.T, cacheDir string) *Server {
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
	server, err := NewServer(Config{Store: snapshot.NewStore(built.Snapshot), Addr: "127.0.0.1:0", PriceCacheDir: cacheDir})
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func TestPriceWebReportsCacheDiagnostics(t *testing.T) {
	server := setupPriceServerWithCache(t, t.TempDir())
	calls := 0
	stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
		calls++
		return priceHTTPResponse(http.StatusOK, "application/json", yahooChartBody(t, "2026-08-06", "123.45")), nil
	})
	type fetchPayload struct {
		Quote pricesource.Quote        `json:"quote"`
		Cache webPriceCacheDiagnostics `json:"cache"`
	}
	for run := 0; run < 2; run++ {
		recorder := postPriceJSON(t, server, "/api/v1/prices/fetch", onlineYahooPayload())
		if recorder.Code != http.StatusOK {
			t.Fatalf("run %d status=%d body=%s", run, recorder.Code, recorder.Body.String())
		}
		var payload fetchPayload
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Quote.Rate != "123.45" {
			t.Fatalf("run %d payload=%s", run, recorder.Body.String())
		}
		if run == 0 {
			if payload.Cache.Status != "miss" || payload.Cache.Hit || !payload.Cache.Stored || payload.Cache.Source != "yahoo" || payload.Cache.Kind != "yahoo" || payload.Cache.Reason != "not_cached" {
				t.Fatalf("run %d cache=%+v", run, payload.Cache)
			}
			continue
		}
		if payload.Cache.Status != "hit" || !payload.Cache.Hit || payload.Cache.Stored || payload.Cache.Source != "yahoo" || payload.Cache.Kind != "yahoo" || payload.Cache.Reason != "" {
			t.Fatalf("run %d cache=%+v", run, payload.Cache)
		}
	}
	if calls != 1 {
		t.Fatalf("upstream calls=%d, want 1", calls)
	}

	previewPayload := onlineYahooPayload()
	previewPayload["target"] = "main.bean"
	previewRecorder := postPriceJSON(t, server, "/api/v1/prices/preview", previewPayload)
	if previewRecorder.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", previewRecorder.Code, previewRecorder.Body.String())
	}
	var preview struct {
		Valid     bool                     `json:"valid"`
		Directive string                   `json:"directive"`
		Cache     webPriceCacheDiagnostics `json:"cache"`
	}
	if err := json.Unmarshal(previewRecorder.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if !preview.Valid || preview.Directive != "2026-08-06 price AAPL 123.45 USD" {
		t.Fatalf("preview=%s", previewRecorder.Body.String())
	}
	if preview.Cache.Status != "hit" || !preview.Cache.Hit || preview.Cache.Source != "yahoo" || preview.Cache.Kind != "yahoo" {
		t.Fatalf("preview cache=%+v", preview.Cache)
	}
	if calls != 1 {
		t.Fatalf("preview upstream calls=%d, want 1", calls)
	}

	otherSymbol := map[string]any{
		"source": "yahoo", "symbol": "GOOG", "base": "GOOG", "quote": "USD", "date": "2026-08-06",
	}
	otherRecorder := postPriceJSON(t, server, "/api/v1/prices/fetch", otherSymbol)
	if otherRecorder.Code != http.StatusOK {
		t.Fatalf("other symbol status=%d body=%s", otherRecorder.Code, otherRecorder.Body.String())
	}
	var otherPayload fetchPayload
	if err := json.Unmarshal(otherRecorder.Body.Bytes(), &otherPayload); err != nil {
		t.Fatal(err)
	}
	if otherPayload.Cache.Status != "miss" || otherPayload.Cache.Hit || !otherPayload.Cache.Stored {
		t.Fatalf("other symbol cache=%+v", otherPayload.Cache)
	}
	if calls != 2 {
		t.Fatalf("other symbol upstream calls=%d, want 2", calls)
	}

	fixedRecorder := postPriceJSON(t, server, "/api/v1/prices/fetch", map[string]any{
		"source": "fixed", "base": "EUR", "quote": "USD", "date": "2026-08-06", "rate": "1.10",
	})
	if fixedRecorder.Code != http.StatusOK {
		t.Fatalf("fixed status=%d body=%s", fixedRecorder.Code, fixedRecorder.Body.String())
	}
	var fixedPayload fetchPayload
	if err := json.Unmarshal(fixedRecorder.Body.Bytes(), &fixedPayload); err != nil {
		t.Fatal(err)
	}
	if fixedPayload.Cache.Status != "bypass" || fixedPayload.Cache.Hit || fixedPayload.Cache.Stored || fixedPayload.Cache.Reason != "offline_source" || fixedPayload.Cache.Source != "fixed" || fixedPayload.Cache.Kind != "fixed" {
		t.Fatalf("fixed cache=%+v", fixedPayload.Cache)
	}
}

func TestPriceWebReportsStoreFailureWithoutFailingFetch(t *testing.T) {
	cacheDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(cacheDir, "quotes.json.lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	server := setupPriceServerWithCache(t, cacheDir)
	server.priceCache.SetLockRetryForTest(2, time.Millisecond)
	calls := 0
	stubPriceUpstream(t, func(request *http.Request) (*http.Response, error) {
		calls++
		return priceHTTPResponse(http.StatusOK, "application/json", yahooChartBody(t, "2026-08-06", "123.45")), nil
	})
	recorder := postPriceJSON(t, server, "/api/v1/prices/fetch", onlineYahooPayload())
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Quote pricesource.Quote        `json:"quote"`
		Cache webPriceCacheDiagnostics `json:"cache"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Quote.Rate != "123.45" {
		t.Fatalf("quote=%+v", payload.Quote)
	}
	if payload.Cache.Status != "miss" || payload.Cache.Hit || payload.Cache.Stored || !payload.Cache.StoreFailed {
		t.Fatalf("cache=%+v", payload.Cache)
	}
	if calls != 1 {
		t.Fatalf("upstream calls=%d, want 1", calls)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "quotes.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed store wrote cache file: %v", err)
	}
}
