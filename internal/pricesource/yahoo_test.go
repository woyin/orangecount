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
		Symbol: "AAPL", Endpoint: server.URL, Client: server.Client(), Timeout: 20 * time.Millisecond,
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
