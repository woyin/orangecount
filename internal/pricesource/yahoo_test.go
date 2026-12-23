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
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func yahooTimestamp(t *testing.T, date string) int64 {
	t.Helper()
	parsed, err := time.Parse("2006-01-02", date)
	if err != nil {
		t.Fatal(err)
	}
	return parsed.Add(13*time.Hour + 30*time.Minute).Unix()
}

func yahooChartJSON(timestamp int64, closeLiteral string) string {
	return fmt.Sprintf(`{"chart":{"result":[{"meta":{"currency":"USD"},"timestamp":[%d],"indicators":{"quote":[{"close":[%s]}]}}],"error":null}}`, timestamp, closeLiteral)
}

func TestYahooLookupUsesSingleDailyCloseForRequestedDate(t *testing.T) {
	const date = "2026-08-06"
	target := yahooTimestamp(t, date)
	previous := yahooTimestamp(t, "2026-08-05")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/AAPL" {
			t.Fatalf("path=%q", r.URL.Path)
		}
		parsed, err := time.Parse("2006-01-02", date)
		if err != nil {
			t.Fatal(err)
		}
		query := r.URL.Query()
		if query.Get("interval") != "1d" ||
			query.Get("period1") != strconv.FormatInt(parsed.Unix(), 10) ||
			query.Get("period2") != strconv.FormatInt(parsed.Add(24*time.Hour).Unix(), 10) {
			t.Fatalf("query=%s", r.URL.RawQuery)
		}
		_, _ = fmt.Fprintf(w, `{"chart":{"result":[{"meta":{"currency":"USD"},"timestamp":[%d,%d],"indicators":{"quote":[{"close":[100.5,123.45]}]}}],"error":null}}`, previous, target)
	}))
	defer server.Close()

	source, err := NewYahoo("yahoo-test", "AAPL", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "AAPL", Quote: "USD", Date: date})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Base != "AAPL" || quote.Quote != "USD" || quote.Date != date || quote.Rate != "123.45" {
		t.Fatalf("quote=%+v", quote)
	}

	fetched, err := Fetch(context.Background(), Spec{
		Kind: "yahoo", Symbol: "AAPL", Base: "AAPL", Quote: "USD", Date: date, Endpoint: server.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	if fetched.Rate != "123.45" {
		t.Fatalf("spec quote=%+v", fetched)
	}
}

func TestYahooLookupRejectsNonStrictCloseDecimals(t *testing.T) {
	const date = "2026-08-06"
	for _, closeLiteral := range []string{"1e2", "-1", "0", "1.2.3"} {
		t.Run(closeLiteral, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(yahooChartJSON(yahooTimestamp(t, date), closeLiteral)))
			}))
			defer server.Close()
			source, err := NewYahoo("yahoo-test", "AAPL", server.URL, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			_, err = source.Lookup(context.Background(), Request{Base: "AAPL", Quote: "USD", Date: date})
			if err == nil || !errors.Is(err, ErrInvalidQuote) {
				t.Fatalf("close %q err=%v, want ErrInvalidQuote", closeLiteral, err)
			}
		})
	}
}

func TestYahooLookupReturnsNoQuoteForMissingDateOrNullClose(t *testing.T) {
	const date = "2026-08-06"
	cases := []struct {
		name string
		body string
	}{
		{
			name: "missing-date",
			body: yahooChartJSON(yahooTimestamp(t, "2026-08-05"), "123.45"),
		},
		{
			name: "null-close",
			body: yahooChartJSON(yahooTimestamp(t, date), "null"),
		},
		{
			name: "empty-result",
			body: `{"chart":{"result":[],"error":null}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			source, err := NewYahoo("yahoo-test", "AAPL", server.URL, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			_, err = source.Lookup(context.Background(), Request{Base: "AAPL", Quote: "USD", Date: date})
			if !errors.Is(err, ErrNoQuote) {
				t.Fatalf("err=%v, want ErrNoQuote", err)
			}
		})
	}
}

func TestYahooLookupHandlesHTTPStatusAndChartError(t *testing.T) {
	var requests atomic.Int32
	statusServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer statusServer.Close()
	source, err := NewYahoo("yahoo-test", "AAPL", statusServer.URL, statusServer.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = source.Lookup(context.Background(), Request{Base: "AAPL", Quote: "USD", Date: "2026-08-06"})
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("status err=%v", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests=%d, want 1", got)
	}

	errorServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"chart":{"result":null,"error":{"code":"Not Found","description":"No data found"}}}`))
	}))
	defer errorServer.Close()
	source, err = NewYahoo("yahoo-test", "AAPL", errorServer.URL, errorServer.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = source.Lookup(context.Background(), Request{Base: "AAPL", Quote: "USD", Date: "2026-08-06"})
	if !errors.Is(err, ErrNoQuote) || !strings.Contains(err.Error(), "No data found") {
		t.Fatalf("chart error=%v", err)
	}
}

func TestYahooLookupEnforcesResponseSizeLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(yahooChartJSON(yahooTimestamp(t, "2026-08-06"), "123.45")))
	}))
	defer server.Close()
	source, err := NewYahooWithOptions("yahoo-test", YahooOptions{
		Symbol: "AAPL", Endpoint: server.URL, Client: server.Client(), MaxResponseBytes: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = source.Lookup(context.Background(), Request{Base: "AAPL", Quote: "USD", Date: "2026-08-06"})
	if err == nil || !strings.Contains(err.Error(), "exceeds 64 bytes") {
		t.Fatalf("size limit err=%v", err)
	}
}

func TestYahooLookupEnforcesTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer server.Close()
	source, err := NewYahooWithOptions("yahoo-test", YahooOptions{
		Symbol: "AAPL", Endpoint: server.URL, Client: server.Client(), Timeout: 5 * time.Millisecond, RetryDelay: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = source.Lookup(context.Background(), Request{Base: "AAPL", Quote: "USD", Date: "2026-08-06"})
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}
}

func TestYahooRejectsInvalidRequestsSymbolsAndOptions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/MSFT" {
			t.Fatalf("path=%q", r.URL.Path)
		}
		_, _ = w.Write([]byte(yahooChartJSON(yahooTimestamp(t, "2026-08-06"), "400.25")))
	}))
	defer server.Close()

	if _, err := NewYahoo("yahoo-test", "", server.URL, server.Client()); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("missing symbol err=%v", err)
	}
	for _, symbol := range []string{"AAPL/../MSFT", "AAPL?x=1", "AAPL MSFT", "AAPL;drop"} {
		if _, err := NewYahoo("yahoo-test", symbol, server.URL, server.Client()); !errors.Is(err, ErrInvalidSource) {
			t.Errorf("symbol %q err=%v, want ErrInvalidSource", symbol, err)
		}
	}

	source, err := NewYahooWithOptions("yahoo-test", YahooOptions{Symbol: "MSFT", Endpoint: server.URL, Client: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "MSFT", Quote: "USD", Date: "2026-08-06"})
	if err != nil || quote.Rate != "400.25" {
		t.Fatalf("configured symbol quote=%+v err=%v", quote, err)
	}
	if _, err := source.Lookup(context.Background(), Request{Base: "MSFT", Quote: "USD", Date: "2026-02-30"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("invalid date err=%v", err)
	}

	if _, err := NewYahoo("yahoo-test", "AAPL", "ftp://example.com", nil); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("invalid endpoint err=%v", err)
	}
	if _, err := NewYahooWithOptions("yahoo-test", YahooOptions{Symbol: "AAPL", Timeout: -time.Second}); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("negative timeout err=%v", err)
	}
	if _, err := NewYahooWithOptions("yahoo-test", YahooOptions{Symbol: "AAPL", MaxResponseBytes: -1}); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("negative max bytes err=%v", err)
	}
	spec := Spec{Kind: "yahoo", Base: "AAPL", Quote: "USD", Date: "2026-08-06", Endpoint: server.URL}
	if _, err := Fetch(context.Background(), spec); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("spec missing symbol err=%v", err)
	}
}

func TestYahooRequestEscapesSymbolInURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/^GSPC" {
			t.Fatalf("path=%q raw=%q", r.URL.Path, r.URL.RawPath)
		}
		_, _ = w.Write([]byte(yahooChartJSON(yahooTimestamp(t, "2026-08-06"), "6400.5")))
	}))
	defer server.Close()
	source, err := NewYahoo("yahoo-test", "^GSPC", server.URL+"/", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "SPX", Quote: "USD", Date: "2026-08-06"})
	if err != nil || quote.Rate != "6400.5" {
		t.Fatalf("quote=%+v err=%v", quote, err)
	}
}

func TestYahooRetries429WithRetryAfterThen503AndCachesSuccess(t *testing.T) {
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
			_, _ = w.Write([]byte(yahooChartJSON(yahooTimestamp(t, date), "123.45")))
		}
	}))
	defer server.Close()
	source, err := NewYahooWithOptions("yahoo-test", YahooOptions{
		Symbol: "AAPL", Endpoint: server.URL, Client: server.Client(),
		MaxAttempts: 3, RetryDelay: 5 * time.Millisecond, MaxRetryDelay: 25 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	request := Request{Base: "AAPL", Quote: "USD", Date: date}
	start := time.Now()
	quote, err := source.Lookup(context.Background(), request)
	if err != nil || quote.Rate != "123.45" {
		t.Fatalf("quote=%+v err=%v", quote, err)
	}
	if elapsed := time.Since(start); elapsed < 25*time.Millisecond {
		t.Fatalf("Retry-After wait was not honored: elapsed=%s", elapsed)
	}
	quote, err = source.Lookup(context.Background(), request)
	if err != nil || quote.Rate != "123.45" {
		t.Fatalf("cached quote=%+v err=%v", quote, err)
	}
	if got := requests.Load(); got != 3 {
		t.Fatalf("requests=%d, want 3 including cached second lookup", got)
	}
}

func TestYahooRetryExhaustionIsBounded(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	source, err := NewYahooWithOptions("yahoo-test", YahooOptions{
		Symbol: "AAPL", Endpoint: server.URL, Client: server.Client(),
		MaxAttempts: 3, RetryDelay: 5 * time.Millisecond, MaxRetryDelay: 15 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = source.Lookup(context.Background(), Request{Base: "AAPL", Quote: "USD", Date: "2026-08-06"})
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

func TestYahooRetryAfterWaitIsCancelledByContext(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	source, err := NewYahooWithOptions("yahoo-test", YahooOptions{
		Symbol: "AAPL", Endpoint: server.URL, Client: server.Client(),
		MaxAttempts: 3, RetryDelay: time.Millisecond, MaxRetryDelay: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = source.Lookup(ctx, Request{Base: "AAPL", Quote: "USD", Date: "2026-08-06"})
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
	_, err = source.Lookup(cancelled, Request{Base: "AAPL", Quote: "USD", Date: "2026-08-06"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled err=%v, want Canceled", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests=%d after pre-cancelled lookup, want 1", got)
	}
}

func TestYahooRetryAfterParser(t *testing.T) {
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
			delay, parsed := yahooRetryAfter(tc.value, now, max)
			if parsed != tc.wantParsed || (parsed && delay != tc.wantDelay) {
				t.Fatalf("yahooRetryAfter(%q)=(%s,%v), want (%s,%v)", tc.value, delay, parsed, tc.wantDelay, tc.wantParsed)
			}
		})
	}
}

func TestYahooCacheHonorsTTL(t *testing.T) {
	const date = "2026-08-06"
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(yahooChartJSON(yahooTimestamp(t, date), "123.45")))
	}))
	defer server.Close()
	source, err := NewYahooWithOptions("yahoo-test", YahooOptions{
		Symbol: "AAPL", Endpoint: server.URL, Client: server.Client(), CacheTTL: 30 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	request := Request{Base: "AAPL", Quote: "USD", Date: date}
	if _, err := source.Lookup(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Lookup(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests=%d before expiry, want 1", got)
	}
	time.Sleep(60 * time.Millisecond)
	if _, err := source.Lookup(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests=%d after expiry, want 2", got)
	}
}

func TestYahooCacheEvictsLeastRecentlyUsedAtCapacity(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		period1, err := strconv.ParseInt(r.URL.Query().Get("period1"), 10, 64)
		if err != nil {
			t.Errorf("period1=%q err=%v", r.URL.Query().Get("period1"), err)
			return
		}
		date := time.Unix(period1, 0).UTC().Format("2006-01-02")
		_, _ = w.Write([]byte(yahooChartJSON(yahooTimestamp(t, date), "12.34")))
	}))
	defer server.Close()
	source, err := NewYahooWithOptions("yahoo-test", YahooOptions{
		Symbol: "AAPL", Endpoint: server.URL, Client: server.Client(), CacheCapacity: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(date string) {
		t.Helper()
		if _, err := source.Lookup(context.Background(), Request{Base: "AAPL", Quote: "USD", Date: date}); err != nil {
			t.Fatal(err)
		}
	}
	lookup("2026-08-01")
	lookup("2026-08-02")
	lookup("2026-08-01")
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests=%d after repeated cached date, want 2", got)
	}
	lookup("2026-08-03")
	lookup("2026-08-01")
	if got := requests.Load(); got != 3 {
		t.Fatalf("requests=%d after adding third date, want 3", got)
	}
	lookup("2026-08-02")
	if got := requests.Load(); got != 4 {
		t.Fatalf("requests=%d after lookup of evicted date, want 4", got)
	}
}

func TestYahooRejectsInvalidRetryAndCacheOptions(t *testing.T) {
	cases := []struct {
		name    string
		options YahooOptions
	}{
		{name: "negative-max-attempts", options: YahooOptions{Symbol: "AAPL", MaxAttempts: -1}},
		{name: "negative-retry-delay", options: YahooOptions{Symbol: "AAPL", RetryDelay: -time.Second}},
		{name: "negative-max-retry-delay", options: YahooOptions{Symbol: "AAPL", MaxRetryDelay: -time.Second}},
		{name: "negative-cache-ttl", options: YahooOptions{Symbol: "AAPL", CacheTTL: -time.Second}},
		{name: "negative-cache-capacity", options: YahooOptions{Symbol: "AAPL", CacheCapacity: -1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewYahooWithOptions("yahoo-test", tc.options); !errors.Is(err, ErrInvalidSource) {
				t.Fatalf("err=%v, want ErrInvalidSource", err)
			}
		})
	}
}
