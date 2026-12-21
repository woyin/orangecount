// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFetchBatchPreservesOrderAndIsolatesErrors(t *testing.T) {
	specs := []Spec{
		{Kind: "fixed", Base: "EUR", Quote: "USD", Date: "2026-01-02", Rate: "1.10"},
		{Kind: "missing", Base: "USD", Quote: "JPY", Date: "2026-01-02"},
		{Kind: "fixed", Base: "GBP", Quote: "USD", Date: "2026-01-03", Rate: "1.25"},
	}
	results, err := FetchBatch(context.Background(), specs, nil, 2)
	if err != nil {
		t.Fatalf("FetchBatch err=%v", err)
	}
	if len(results) != len(specs) {
		t.Fatalf("results=%d want=%d", len(results), len(specs))
	}
	if results[0].Err != nil || results[0].Quote.Rate != "1.10" || results[0].Quote.Base != "EUR" ||
		results[0].Cache.Status != CacheStatusBypass || results[0].Cache.Reason != "offline_source" ||
		results[0].Cache.Kind != "fixed" || results[0].Cache.Source != "fixed" {
		t.Fatalf("result[0]=%+v", results[0])
	}
	if !errors.Is(results[1].Err, ErrInvalidSource) {
		t.Fatalf("result[1].Err=%v want ErrInvalidSource", results[1].Err)
	}
	if results[1].Quote != (Quote{}) {
		t.Fatalf("result[1].Quote=%+v want zero", results[1].Quote)
	}
	if results[2].Err != nil || results[2].Quote.Rate != "1.25" || results[2].Quote.Base != "GBP" {
		t.Fatalf("result[2]=%+v", results[2])
	}
}

func TestFetchBatchReportsCacheDiagnostics(t *testing.T) {
	var requests atomic.Int32
	server := diagnosticsECBServer(t, "7.2000", &requests)
	cache, err := NewQuoteCache(t.TempDir(), QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{Kind: "ecb", Endpoint: server.URL, Base: "USD", Quote: "JPY", Date: "2026-12-18"}
	results, err := FetchBatch(context.Background(), []Spec{spec, spec}, cache, 1)
	if err != nil {
		t.Fatalf("FetchBatch err=%v", err)
	}
	if len(results) != 2 {
		t.Fatalf("results=%d want=2", len(results))
	}
	if results[0].Err != nil || results[0].Quote.Rate != "22.5" ||
		results[0].Cache.Status != CacheStatusMiss || !results[0].Cache.Stored {
		t.Fatalf("first result=%+v", results[0])
	}
	if results[1].Err != nil || results[1].Quote.Rate != "22.5" ||
		results[1].Cache.Status != CacheStatusHit || !results[1].Cache.Hit {
		t.Fatalf("second result=%+v", results[1])
	}
}

func batchBlockingECBServer(t *testing.T, release <-chan struct{}, entered chan<- struct{}) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := inFlight.Add(1)
		for {
			max := maxInFlight.Load()
			if current <= max || maxInFlight.CompareAndSwap(max, current) {
				break
			}
		}
		if entered != nil {
			entered <- struct{}{}
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		inFlight.Add(-1)
		w.Header().Set("Content-Type", "text/csv")
		if strings.Contains(r.URL.Path, "USD") {
			_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,7.2000\n"))
			return
		}
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.JPY.EUR.SP00.A,D,JPY,EUR,2026-12-18,162.0000\n"))
	}))
	t.Cleanup(server.Close)
	return server, &maxInFlight
}

func waitForBatchEntries(t *testing.T, entered <-chan struct{}, count int) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for i := 0; i < count; i++ {
		select {
		case <-entered:
		case <-deadline:
			t.Fatalf("timed out waiting for %d concurrent entries", count)
		}
	}
}

func waitForBatchResult(t *testing.T, done <-chan error, results *[]BatchResult) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for FetchBatch")
		return nil
	}
}

func TestFetchBatchBoundsConcurrency(t *testing.T) {
	tests := []struct {
		name        string
		concurrency int
		specs       int
		wantMax     int32
	}{
		{name: "requested", concurrency: 3, specs: 9, wantMax: 3},
		{name: "clamped low", concurrency: 0, specs: 3, wantMax: 1},
		{name: "clamped high", concurrency: 99, specs: 20, wantMax: 16},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			release := make(chan struct{})
			entered := make(chan struct{}, 64)
			server, maxInFlight := batchBlockingECBServer(t, release, entered)
			specs := make([]Spec, test.specs)
			for i := range specs {
				specs[i] = Spec{Kind: "ecb", Endpoint: server.URL, Base: "USD", Quote: "JPY", Date: "2026-12-18"}
			}
			done := make(chan error, 1)
			var results []BatchResult
			go func() {
				var err error
				results, err = FetchBatch(context.Background(), specs, nil, test.concurrency)
				done <- err
			}()
			waitForBatchEntries(t, entered, int(test.wantMax))
			time.Sleep(30 * time.Millisecond)
			if got := maxInFlight.Load(); got > test.wantMax {
				close(release)
				<-done
				t.Fatalf("max in-flight=%d want<=%d", got, test.wantMax)
			}
			close(release)
			if err := waitForBatchResult(t, done, &results); err != nil {
				t.Fatalf("FetchBatch err=%v", err)
			}
			if len(results) != len(specs) {
				t.Fatalf("results=%d want=%d", len(results), len(specs))
			}
			for i, result := range results {
				if result.Err != nil || result.Quote.Rate != "22.5" {
					t.Fatalf("result[%d]=%+v", i, result)
				}
			}
			if got := maxInFlight.Load(); got != test.wantMax {
				t.Fatalf("max in-flight=%d want=%d", got, test.wantMax)
			}
		})
	}
}

func TestFetchBatchCancellationStopsDispatch(t *testing.T) {
	entered := make(chan struct{}, 64)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		entered <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	specs := make([]Spec, 10)
	for i := range specs {
		specs[i] = Spec{Kind: "ecb", Endpoint: server.URL, Base: "USD", Quote: "JPY", Date: "2026-12-18"}
	}
	done := make(chan error, 1)
	var results []BatchResult
	go func() {
		var err error
		results, err = FetchBatch(ctx, specs, nil, 2)
		done <- err
	}()
	waitForBatchEntries(t, entered, 2)
	cancel()
	err := waitForBatchResult(t, done, &results)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("FetchBatch err=%v want context.Canceled", err)
	}
	if len(results) != len(specs) {
		t.Fatalf("results=%d want=%d", len(results), len(specs))
	}
	for i, result := range results {
		if !errors.Is(result.Err, context.Canceled) {
			t.Fatalf("result[%d].Err=%v want context.Canceled", i, result.Err)
		}
		if result.Cache.Status != CacheStatusBypass {
			t.Fatalf("result[%d].Cache=%+v", i, result.Cache)
		}
	}
	if got := requests.Load(); got > 2 {
		t.Fatalf("upstream requests=%d want<=2", got)
	}
}

func TestFetchBatchAlreadyCancelledDispatchesNothing(t *testing.T) {
	var requests atomic.Int32
	server := diagnosticsECBServer(t, "7.2000", &requests)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	specs := []Spec{
		{Kind: "ecb", Endpoint: server.URL, Base: "USD", Quote: "JPY", Date: "2026-12-18"},
		{Kind: "fixed", Base: "EUR", Quote: "USD", Date: "2026-12-18", Rate: "1.10"},
	}
	results, err := FetchBatch(ctx, specs, nil, 2)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("FetchBatch err=%v want context.Canceled", err)
	}
	if len(results) != len(specs) {
		t.Fatalf("results=%d want=%d", len(results), len(specs))
	}
	for i, result := range results {
		if !errors.Is(result.Err, context.Canceled) {
			t.Fatalf("result[%d].Err=%v want context.Canceled", i, result.Err)
		}
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("upstream requests=%d want=0", got)
	}
}
