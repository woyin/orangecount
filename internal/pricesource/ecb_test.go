// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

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
	if quote.Rate != "22.5" {
		t.Fatalf("quote=%+v, want 22.5", quote)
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
