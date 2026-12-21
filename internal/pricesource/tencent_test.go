// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func tencentBody(symbol, rows string) string {
	return fmt.Sprintf(`{"code":0,"msg":"","data":{%q:{"day":%s}}}`, symbol, rows)
}

func TestTencentLookupUsesDerivedSymbolAndLatestTradeDate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/appstock/app/fqkline/get" {
			t.Fatalf("path=%q", r.URL.Path)
		}
		wantParam := "sh600519,day,2026-07-22,2026-08-06,20,"
		if got := r.URL.Query().Get("param"); got != wantParam {
			t.Fatalf("param=%q, want %q", got, wantParam)
		}
		_, _ = w.Write([]byte(tencentBody("sh600519", `[
			["2026-08-07","1700.00","9999.99","1710.00","1690.00","100"],
			["2026-08-05","1680.00","1690.50","1695.00","1675.00","200"],
			["2026-07-25","1650.00","1660.00","1665.00","1640.00","300"]
		]`)))
	}))
	defer server.Close()

	source, err := NewTencent("tencent-test", server.URL+"/appstock/app/fqkline/get", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if source.Name() != "tencent-test" {
		t.Fatalf("name=%q", source.Name())
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "STOCKA_600519", Quote: "CNY", Date: "2026-08-06"})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Base != "STOCKA_600519" || quote.Quote != "CNY" || quote.Date != "2026-08-05" || quote.Rate != "1690.50" {
		t.Fatalf("quote=%+v", quote)
	}
}

func TestTencentSymbolDerivation(t *testing.T) {
	cases := []struct {
		base string
		want string
	}{
		{base: "sh600519", want: "sh600519"},
		{base: "SZ000001", want: "sz000001"},
		{base: "bj830799", want: "bj830799"},
		{base: "hk00700", want: "hk00700"},
		{base: "STOCKA_500001", want: "sh500001"},
		{base: "STOCKA_600519", want: "sh600519"},
		{base: "STOCKA_000001", want: "sz000001"},
		{base: "STOCKA_100001", want: "sz100001"},
		{base: "STOCKA_200001", want: "sz200001"},
		{base: "STOCKA_300001", want: "sz300001"},
		{base: "STOCKA_400001", want: "bj400001"},
		{base: "STOCKA_830799", want: "bj830799"},
		{base: "STOCKA_900901", want: "bj900901"},
		{base: "STOCKHK_00700", want: "hk00700"},
		{base: "HK_00700", want: "hk00700"},
	}
	for _, tc := range cases {
		got, err := tencentSymbolForBase(tc.base)
		if err != nil || got != tc.want {
			t.Errorf("tencentSymbolForBase(%q)=(%q,%v), want %q", tc.base, got, err, tc.want)
		}
	}
	invalid := []string{"AAPL", "STOCKA_700001", "STOCKA_60051", "STOCKHK_700", "HK_700", "sh60051", "hk700", "sh60051x", "STOCKA_60051A", ""}
	for _, base := range invalid {
		if got, err := tencentSymbolForBase(base); err == nil {
			t.Errorf("tencentSymbolForBase(%q)=%q, want error", base, got)
		}
	}
}

func TestTencentConfiguredSymbolOverridesBase(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wantParam := "hk00700,day,2026-07-22,2026-08-06,20,"
		if got := r.URL.Query().Get("param"); got != wantParam {
			t.Fatalf("param=%q, want %q", got, wantParam)
		}
		_, _ = w.Write([]byte(tencentBody("hk00700", `[["2026-08-06","400.0","410.25","412.0","399.0","1000"]]`)))
	}))
	defer server.Close()
	source, err := NewTencentWithOptions("tencent-test", TencentOptions{
		Symbol: "HK00700", Endpoint: server.URL, Client: server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "STOCKHK_00700", Quote: "HKD", Date: "2026-08-06"})
	if err != nil || quote.Date != "2026-08-06" || quote.Rate != "410.25" {
		t.Fatalf("quote=%+v err=%v", quote, err)
	}
	for _, symbol := range []string{"AAPL", "sh60051", "hk700", "sh600519/../x"} {
		if _, err := NewTencentWithOptions("tencent-test", TencentOptions{Symbol: symbol}); !errors.Is(err, ErrInvalidSource) {
			t.Errorf("symbol %q err=%v, want ErrInvalidSource", symbol, err)
		}
	}
}

func TestTencentLookupRejectsNonStrictCloseDecimals(t *testing.T) {
	const date = "2026-08-06"
	for _, closeLiteral := range []string{`"1e2"`, `"-1"`, `"0"`, `"1.2.3"`, `null`, `""`, `1e2`, `0`} {
		t.Run(closeLiteral, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tencentBody("sh600519", `[["2026-08-06","1",`+closeLiteral+`,"1","1","1"]]`)))
			}))
			defer server.Close()
			source, err := NewTencent("tencent-test", server.URL, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			_, err = source.Lookup(context.Background(), Request{Base: "STOCKA_600519", Quote: "CNY", Date: date})
			if !errors.Is(err, ErrInvalidQuote) || !errors.Is(err, ErrUpstreamResponse) {
				t.Fatalf("close %s err=%v, want ErrInvalidQuote and ErrUpstreamResponse", closeLiteral, err)
			}
		})
	}
}

func TestTencentLookupReturnsNoQuoteForMissingData(t *testing.T) {
	const date = "2026-08-06"
	cases := []struct {
		name string
		body string
	}{
		{name: "empty-object", body: `{}`},
		{name: "null-data", body: `{"data":null}`},
		{name: "empty-data", body: `{"data":{}}`},
		{name: "missing-symbol", body: `{"data":{"sz000001":{"day":[["2026-08-06","1","1","1","1","1"]]}}}`},
		{name: "null-symbol", body: `{"data":{"sh600519":null}}`},
		{name: "missing-day", body: `{"data":{"sh600519":{}}}`},
		{name: "empty-day", body: `{"data":{"sh600519":{"day":[]}}}`},
		{name: "future-only", body: tencentBody("sh600519", `[["2026-08-07","1","2","1","1","1"]]`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			source, err := NewTencent("tencent-test", server.URL, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			_, err = source.Lookup(context.Background(), Request{Base: "STOCKA_600519", Quote: "CNY", Date: date})
			if !errors.Is(err, ErrNoQuote) {
				t.Fatalf("err=%v, want ErrNoQuote", err)
			}
		})
	}
}

func TestTencentLookupRejectsMalformedResponses(t *testing.T) {
	const date = "2026-08-06"
	cases := []struct {
		name string
		body string
	}{
		{name: "invalid-json", body: `{not json`},
		{name: "data-array", body: `{"data":[]}`},
		{name: "series-string", body: `{"data":{"sh600519":"bad"}}`},
		{name: "day-object", body: `{"data":{"sh600519":{"day":{}}}}`},
		{name: "short-row", body: tencentBody("sh600519", `[["2026-08-06","1","2","1","1"]]`)},
		{name: "row-not-array", body: tencentBody("sh600519", `[{"date":"2026-08-06"}]`)},
		{name: "invalid-date", body: tencentBody("sh600519", `[["2026-02-30","1","2","1","1","1"]]`)},
		{name: "invalid-date-type", body: tencentBody("sh600519", `[[20260806,"1","2","1","1","1"]]`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			source, err := NewTencent("tencent-test", server.URL, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			_, err = source.Lookup(context.Background(), Request{Base: "STOCKA_600519", Quote: "CNY", Date: date})
			if !errors.Is(err, ErrUpstreamResponse) {
				t.Fatalf("err=%v, want ErrUpstreamResponse", err)
			}
		})
	}
}

func TestTencentLookupAcceptsNumericCloseField(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(tencentBody("sh600519", `[["2026-08-06","1",12.50,"1","1","1"]]`)))
	}))
	defer server.Close()
	source, err := NewTencent("tencent-test", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "STOCKA_600519", Quote: "CNY", Date: "2026-08-06"})
	if err != nil || quote.Rate != "12.50" {
		t.Fatalf("quote=%+v err=%v", quote, err)
	}
}

func TestTencentDoesNotRetryClientErrors(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	source, err := NewTencentWithOptions("tencent-test", TencentOptions{
		Endpoint: server.URL, Client: server.Client(), MaxAttempts: 3, RetryDelay: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = source.Lookup(context.Background(), Request{Base: "STOCKA_600519", Quote: "CNY", Date: "2026-08-06"})
	var httpErr *UpstreamHTTPError
	if !errors.As(err, &httpErr) || httpErr.Code != http.StatusNotFound {
		t.Fatalf("err=%v, want UpstreamHTTPError 404", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests=%d, want 1", got)
	}
}

func TestTencentRetries429And5xxThenSucceeds(t *testing.T) {
	const date = "2026-08-06"
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch requests.Add(1) {
		case 1:
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			_, _ = w.Write([]byte(tencentBody("sh600519", `[["2026-08-06","1","123.45","1","1","1"]]`)))
		}
	}))
	defer server.Close()
	source, err := NewTencentWithOptions("tencent-test", TencentOptions{
		Endpoint: server.URL, Client: server.Client(),
		MaxAttempts: 3, RetryDelay: 5 * time.Millisecond, MaxRetryDelay: 25 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	quote, err := source.Lookup(context.Background(), Request{Base: "STOCKA_600519", Quote: "CNY", Date: date})
	if err != nil || quote.Rate != "123.45" {
		t.Fatalf("quote=%+v err=%v", quote, err)
	}
	if elapsed := time.Since(start); elapsed < 25*time.Millisecond {
		t.Fatalf("Retry-After wait was not honored: elapsed=%s", elapsed)
	}
	if got := requests.Load(); got != 3 {
		t.Fatalf("requests=%d, want 3", got)
	}
}

func TestTencentRetryExhaustionIsBounded(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	source, err := NewTencentWithOptions("tencent-test", TencentOptions{
		Endpoint: server.URL, Client: server.Client(),
		MaxAttempts: 3, RetryDelay: 5 * time.Millisecond, MaxRetryDelay: 15 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = source.Lookup(context.Background(), Request{Base: "STOCKA_600519", Quote: "CNY", Date: "2026-08-06"})
	if err == nil || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("err=%v", err)
	}
	if got := requests.Load(); got != 3 {
		t.Fatalf("requests=%d, want 3", got)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("bounded retries took %s", elapsed)
	}
}

func TestTencentRetryAfterWaitIsCancelledByContext(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	source, err := NewTencentWithOptions("tencent-test", TencentOptions{
		Endpoint: server.URL, Client: server.Client(),
		MaxAttempts: 3, RetryDelay: time.Millisecond, MaxRetryDelay: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = source.Lookup(ctx, Request{Base: "STOCKA_600519", Quote: "CNY", Date: "2026-08-06"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v, want DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("cancellation took %s", elapsed)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests=%d, want 1", got)
	}

	cancelled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	_, err = source.Lookup(cancelled, Request{Base: "STOCKA_600519", Quote: "CNY", Date: "2026-08-06"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled err=%v, want Canceled", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests=%d after pre-cancelled lookup, want 1", got)
	}
}

func TestTencentRetryAfterParser(t *testing.T) {
	now := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	const max = 2 * time.Second
	cases := []struct {
		name       string
		value      string
		wantDelay  time.Duration
		wantParsed bool
	}{
		{name: "seconds", value: "1", wantDelay: time.Second, wantParsed: true},
		{name: "zero", value: "0", wantDelay: 0, wantParsed: true},
		{name: "clamped-seconds", value: "120", wantDelay: max, wantParsed: true},
		{name: "http-date", value: now.Add(30 * time.Second).Format(http.TimeFormat), wantDelay: max, wantParsed: true},
		{name: "http-date-within-cap", value: now.Add(time.Second).Format(http.TimeFormat), wantDelay: time.Second, wantParsed: true},
		{name: "past-date", value: now.Add(-time.Minute).Format(http.TimeFormat), wantDelay: 0, wantParsed: true},
		{name: "negative", value: "-1", wantParsed: false},
		{name: "invalid", value: "soon", wantParsed: false},
		{name: "empty", value: "  ", wantParsed: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			delay, parsed := tencentRetryAfter(tc.value, now, max)
			if parsed != tc.wantParsed || (parsed && delay != tc.wantDelay) {
				t.Fatalf("tencentRetryAfter(%q)=(%s,%v), want (%s,%v)", tc.value, delay, parsed, tc.wantDelay, tc.wantParsed)
			}
		})
	}
}

func TestTencentLookupEnforcesResponseSizeLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(tencentBody("sh600519", `[["2026-08-06","1","123.45","1","1","1"]]`)))
	}))
	defer server.Close()
	source, err := NewTencentWithOptions("tencent-test", TencentOptions{
		Endpoint: server.URL, Client: server.Client(), MaxResponseBytes: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = source.Lookup(context.Background(), Request{Base: "STOCKA_600519", Quote: "CNY", Date: "2026-08-06"})
	if err == nil || !strings.Contains(err.Error(), "exceeds 64 bytes") {
		t.Fatalf("size limit err=%v", err)
	}
}

func TestTencentLookupEnforcesTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer server.Close()
	source, err := NewTencentWithOptions("tencent-test", TencentOptions{
		Endpoint: server.URL, Client: server.Client(), Timeout: 20 * time.Millisecond,
		MaxAttempts: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = source.Lookup(context.Background(), Request{Base: "STOCKA_600519", Quote: "CNY", Date: "2026-08-06"})
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}
}

func TestTencentValidatesRequestsAndOptions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(tencentBody("sh600519", `[["2026-08-06","1","123.45","1","1","1"]]`)))
	}))
	defer server.Close()

	source, err := NewTencent("tencent-test", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.Lookup(context.Background(), Request{Base: "AAPL", Quote: "USD", Date: "2026-08-06"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("unmapped base err=%v, want ErrInvalidRequest", err)
	}
	if _, err := source.Lookup(context.Background(), Request{Base: "STOCKA_600519", Quote: "CNY", Date: "2026-02-30"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("invalid date err=%v, want ErrInvalidRequest", err)
	}
	if _, err := source.Lookup(context.Background(), Request{Base: "bad base", Quote: "CNY", Date: "2026-08-06"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("invalid base err=%v, want ErrInvalidRequest", err)
	}

	defaulted, err := NewTencent("tencent-test", "", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if defaulted.endpoint != defaultTencentEndpoint {
		t.Fatalf("default endpoint=%q, want %q", defaulted.endpoint, defaultTencentEndpoint)
	}

	if _, err := NewTencent("tencent-test", "ftp://example.com", nil); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("invalid endpoint err=%v, want ErrInvalidSource", err)
	}
	if _, err := NewTencent("", server.URL, server.Client()); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("empty name err=%v, want ErrInvalidSource", err)
	}
	badOptions := []struct {
		name    string
		options TencentOptions
	}{
		{name: "negative-timeout", options: TencentOptions{Timeout: -time.Second}},
		{name: "negative-max-bytes", options: TencentOptions{MaxResponseBytes: -1}},
		{name: "negative-max-attempts", options: TencentOptions{MaxAttempts: -1}},
		{name: "negative-retry-delay", options: TencentOptions{RetryDelay: -time.Second}},
		{name: "negative-max-retry-delay", options: TencentOptions{MaxRetryDelay: -time.Second}},
	}
	for _, tc := range badOptions {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewTencentWithOptions("tencent-test", tc.options); !errors.Is(err, ErrInvalidSource) {
				t.Fatalf("err=%v, want ErrInvalidSource", err)
			}
		})
	}
}

func TestTencentErrorsDoNotLeakEndpoint(t *testing.T) {
	const secret = "mirror-access-token-do-not-leak"
	raw := "ftp://user:" + secret + "@example.invalid/mirror?token=" + secret
	if _, err := NewTencent("tencent-test", raw, nil); err == nil {
		t.Fatal("invalid endpoint was accepted")
	} else if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "user:") {
		t.Fatalf("endpoint error leaked credentials: %v", err)
	}

	endpoint := "http://mirror.invalid/base?token=" + secret
	client := &http.Client{Transport: failingRoundTripper{err: errors.New("boom")}}
	source, err := NewTencentWithOptions("tencent-test", TencentOptions{
		Endpoint: endpoint, Client: client, MaxAttempts: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = source.Lookup(context.Background(), Request{Base: "STOCKA_600519", Quote: "CNY", Date: "2026-08-06"})
	if err == nil {
		t.Fatal("transport failure was not reported")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "mirror.invalid") {
		t.Fatalf("transport error leaked endpoint: %v", err)
	}

	responseServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not json"))
	}))
	defer responseServer.Close()
	responseSource, err := NewTencent("tencent-test", responseServer.URL+"/mirror-"+secret, responseServer.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = responseSource.Lookup(context.Background(), Request{Base: "STOCKA_600519", Quote: "CNY", Date: "2026-08-06"})
	if err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), responseServer.URL) {
		t.Fatalf("response error leaked endpoint: %v", err)
	}
}
