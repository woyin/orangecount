// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestECBOrder(t *testing.T) {
	e, err := NewECB("ecb", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		e.cachePut("key", ecbCacheEntry{})
		e.cacheGet("key")
	}
	if len(e.order) != 0 {
		t.Fatalf("expired keys retained: %d", len(e.order))
	}
}

func TestECBLookupUsesEURCrossRateFromCSV(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/D.") || r.URL.Query().Get("format") != "csvdata" {
			t.Fatalf("unexpected request %s", r.URL.String())
		}
		w.Header().Set("Content-Type", "text/csv")
		if strings.Contains(r.URL.Path, "USD") {
			_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,7.2000\n"))
			return
		}
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.JPY.EUR.SP00.A,D,JPY,EUR,2026-12-18,162.0000\n"))
	}))
	defer server.Close()

	source, err := NewECB("ecb-test", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "USD", Quote: "JPY", Date: "2026-12-18"})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "22.5" || quote.Date != "2026-12-18" {
		t.Fatalf("quote=%+v, want rate 22.5 on 2026-12-18", quote)
	}
}

func TestECBRetriesTransientFailureAndCachesSuccess(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,7.2000\n"))
	}))
	defer server.Close()
	source, err := NewECBWithOptions("ecb-test", ECBOptions{Endpoint: server.URL, Client: server.Client(), MaxAttempts: 3, RetryDelay: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	request := Request{Base: "EUR", Quote: "USD", Date: "2026-12-18"}
	quote, err := source.Lookup(context.Background(), request)
	if err != nil || quote.Rate != "7.2" {
		t.Fatalf("quote=%+v err=%v", quote, err)
	}
	quote, err = source.Lookup(context.Background(), request)
	if err != nil || quote.Rate != "7.2" {
		t.Fatalf("cached quote=%+v err=%v", quote, err)
	}
	if got := requests.Load(); got != 3 {
		t.Fatalf("requests=%d, want 3 including cached second lookup", got)
	}
}

func TestECBDoesNotRetryClientErrors(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	source, err := NewECBWithOptions("ecb-test", ECBOptions{Endpoint: server.URL, Client: server.Client(), MaxAttempts: 3, RetryDelay: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	_, err = source.Lookup(context.Background(), Request{Base: "EUR", Quote: "USD", Date: "2026-12-18"})
	if err == nil || !strings.Contains(err.Error(), "HTTP 400") {
		t.Fatalf("err=%v", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests=%d, want 1", got)
	}
}

func TestECBLookupHandlesEURAndHTTPFailure(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	source, err := NewECB("ecb-test", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "EUR", Quote: "EUR", Date: "2026-12-18"})
	if err != nil || quote.Rate != "1" {
		t.Fatalf("EUR quote=%+v err=%v", quote, err)
	}
	_, err = source.Lookup(context.Background(), Request{Base: "EUR", Quote: "USD", Date: "2026-12-18"})
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("failure err=%v", err)
	}
}

func TestECBLookupUsesMostRecentObservationBeforeWeekend(t *testing.T) {
	var mu sync.Mutex
	var gotStart, gotEnd string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotStart = r.URL.Query().Get("startPeriod")
		gotEnd = r.URL.Query().Get("endPeriod")
		mu.Unlock()
		w.Header().Set("Content-Type", "text/csv")
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\n" +
			"D.USD.EUR.SP00.A,D,USD,EUR,2026-12-17,7.1000\n" +
			"D.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,7.2000\n"))
	}))
	defer server.Close()
	source, err := NewECB("ecb-test", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "EUR", Quote: "USD", Date: "2026-12-20"})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Date != "2026-12-18" || quote.Rate != "7.2" {
		t.Fatalf("quote=%+v, want rate 7.2 on the real observation date 2026-12-18", quote)
	}
	mu.Lock()
	start, end := gotStart, gotEnd
	mu.Unlock()
	if start != "2026-12-10" || end != "2026-12-20" {
		t.Fatalf("window=[%s,%s], want bounded [2026-12-10,2026-12-20]", start, end)
	}
}

func TestECBLookupAlignsCrossRateToCommonObservationDate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		if strings.Contains(r.URL.Path, "USD") {
			_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\n" +
				"D.USD.EUR.SP00.A,D,USD,EUR,2026-12-17,7.0000\n" +
				"D.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,7.2000\n"))
			return
		}
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\n" +
			"D.JPY.EUR.SP00.A,D,JPY,EUR,2026-12-17,140.0000\n"))
	}))
	defer server.Close()
	source, err := NewECB("ecb-test", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "USD", Quote: "JPY", Date: "2026-12-20"})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Date != "2026-12-17" || quote.Rate != "20" {
		t.Fatalf("quote=%+v, want common observation date 2026-12-17 and rate 20", quote)
	}
}

func TestECBLookupWithoutObservationFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\n"))
	}))
	defer server.Close()
	source, err := NewECB("ecb-test", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = source.Lookup(context.Background(), Request{Base: "EUR", Quote: "USD", Date: "2026-12-20"})
	if !errors.Is(err, ErrNoQuote) {
		t.Fatalf("err=%v, want ErrNoQuote", err)
	}
}

func TestECBCacheExpiresAfterTTL(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/csv")
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,7.2000\n"))
	}))
	defer server.Close()
	source, err := NewECBWithOptions("ecb-test", ECBOptions{Endpoint: server.URL, Client: server.Client(), CacheTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	source.now = func() time.Time { return clock }
	request := Request{Base: "EUR", Quote: "USD", Date: "2026-12-18"}
	if _, err := source.Lookup(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Lookup(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests=%d, want 1 while cached", got)
	}
	clock = clock.Add(2 * time.Hour)
	if _, err := source.Lookup(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests=%d, want 2 after TTL expiry", got)
	}
}

func TestECBCacheHonorsCapacity(t *testing.T) {
	server := ecbDynamicServer(t)
	defer server.Close()
	source, err := NewECBWithOptions("ecb-test", ECBOptions{Endpoint: server.URL, Client: server.Client(), CacheCapacity: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, currency := range []string{"USD", "JPY", "GBP"} {
		if _, err := source.Lookup(context.Background(), Request{Base: "EUR", Quote: currency, Date: "2026-12-18"}); err != nil {
			t.Fatal(err)
		}
	}
	source.cacheMu.Lock()
	size := len(source.cache)
	source.cacheMu.Unlock()
	if size > 2 {
		t.Fatalf("cache size=%d, want <= 2", size)
	}
}

func TestECBCacheIsConcurrencySafe(t *testing.T) {
	server := ecbDynamicServer(t)
	defer server.Close()
	source, err := NewECBWithOptions("ecb-test", ECBOptions{Endpoint: server.URL, Client: server.Client(), CacheCapacity: 8, RetryDelay: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	currencies := []string{"USD", "JPY", "GBP", "CHF"}
	dates := []string{"2026-12-18", "2026-12-17"}
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			request := Request{Base: "EUR", Quote: currencies[i%len(currencies)], Date: dates[i%len(dates)]}
			quote, err := source.Lookup(context.Background(), request)
			if err != nil {
				errs <- err
				return
			}
			if quote.Date != request.Date {
				errs <- fmt.Errorf("quote date=%s, want %s", quote.Date, request.Date)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	source.cacheMu.Lock()
	size := len(source.cache)
	source.cacheMu.Unlock()
	if size > source.cacheCap {
		t.Fatalf("cache size=%d, want <= %d", size, source.cacheCap)
	}
}

func TestECBRetriesTooManyRequestsAndHonorsRetryAfter(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "text/csv")
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,7.2000\n"))
	}))
	defer server.Close()
	source, err := NewECBWithOptions("ecb-test", ECBOptions{Endpoint: server.URL, Client: server.Client(), MaxAttempts: 3, RetryDelay: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	var waited time.Duration
	source.retryWait = func(_ context.Context, delay time.Duration) error {
		waited = delay
		return nil
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "EUR", Quote: "USD", Date: "2026-12-18"})
	if err != nil || quote.Rate != "7.2" {
		t.Fatalf("quote=%+v err=%v", quote, err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests=%d, want 2", got)
	}
	if waited < 900*time.Millisecond {
		t.Fatalf("delay=%s, want the 1s Retry-After honored over the 1ms backoff", waited)
	}
}

func TestECBLimitsMaxAttempts(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	source, err := NewECBWithOptions("ecb-test", ECBOptions{Endpoint: server.URL, Client: server.Client(), MaxAttempts: 2, RetryDelay: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	_, err = source.Lookup(context.Background(), Request{Base: "EUR", Quote: "USD", Date: "2026-12-18"})
	if err == nil || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("err=%v", err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests=%d, want 2", got)
	}
}

func TestECBRetryRespectsContextCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	source, err := NewECBWithOptions("ecb-test", ECBOptions{Endpoint: server.URL, Client: server.Client(), MaxAttempts: 5, RetryDelay: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = source.Lookup(ctx, Request{Base: "EUR", Quote: "USD", Date: "2026-12-18"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("elapsed=%s, cancellation not honored during retry", elapsed)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		value string
		want  time.Duration
	}{
		{"", 0},
		{"0", 0},
		{"-3", 0},
		{"5", 5 * time.Second},
		{"garbage", 0},
		{now.Add(2 * time.Second).UTC().Format(http.TimeFormat), 2 * time.Second},
		{now.Add(-time.Second).UTC().Format(http.TimeFormat), 0},
	}
	for _, tc := range cases {
		if got := parseRetryAfter(tc.value, now); got != tc.want {
			t.Errorf("parseRetryAfter(%q) = %s, want %s", tc.value, got, tc.want)
		}
	}
}

// ecbDynamicServer returns one CSV row whose TIME_PERIOD equals the requested
// endPeriod, so tests can exercise arbitrary dates and currencies.
func ecbDynamicServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		end := r.URL.Query().Get("endPeriod")
		if end == "" {
			end = "2026-12-18"
		}
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.X.EUR.SP00.A,D,X,EUR," + end + ",1.5000\n"))
	}))
}
