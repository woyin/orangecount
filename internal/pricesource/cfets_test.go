// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// cfetsStub serves the CFETS CcprHisNew history envelope from an in-memory
// table of pair -> date -> value. pageSize caps the server-side page size so a
// test can force multiple pages without fabricating a hundred observations.
type cfetsStub struct {
	series   map[string]map[string]string
	pageSize int

	mu        sync.Mutex
	queries   []cfetsQuery
	requested atomic.Int32
}

type cfetsQuery struct {
	Currency  string
	StartDate string
	EndDate   string
	PageNum   int
	PageSize  int
}

func (s *cfetsStub) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requested.Add(1)
		query := r.URL.Query()
		pageNum, _ := strconv.Atoi(query.Get("pageNum"))
		if pageNum < 1 {
			pageNum = 1
		}
		pageSize, _ := strconv.Atoi(query.Get("pageSize"))
		if pageSize < 1 {
			pageSize = 100
		}
		if s.pageSize > 0 && s.pageSize < pageSize {
			pageSize = s.pageSize
		}
		column := query.Get("currency")
		start := query.Get("startDate")
		end := query.Get("endDate")
		s.mu.Lock()
		s.queries = append(s.queries, cfetsQuery{Currency: column, StartDate: start, EndDate: end, PageNum: pageNum, PageSize: pageSize})
		s.mu.Unlock()
		dates := make([]string, 0, len(s.series[column]))
		for date := range s.series[column] {
			if date >= start && date <= end {
				dates = append(dates, date)
			}
		}
		sort.Sort(sort.Reverse(sort.StringSlice(dates)))
		pageTotal := (len(dates) + pageSize - 1) / pageSize
		if pageTotal < 1 {
			pageTotal = 1
		}
		records := make([]map[string]any, 0)
		from := (pageNum - 1) * pageSize
		if from < len(dates) {
			to := from + pageSize
			if to > len(dates) {
				to = len(dates)
			}
			for _, date := range dates[from:to] {
				records = append(records, map[string]any{"date": date, "values": []string{s.series[column][date]}})
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data":    map[string]any{"searchlist": []string{column}, "pageTotal": pageTotal},
			"records": records,
		})
	})
}

func (s *cfetsStub) snapshotQueries() []cfetsQuery {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]cfetsQuery, len(s.queries))
	copy(out, s.queries)
	return out
}

func newCFETSStub(t *testing.T, pageSize int, series map[string]map[string]string) (*cfetsStub, string) {
	t.Helper()
	stub := &cfetsStub{series: series, pageSize: pageSize}
	server := httptest.NewServer(stub.handler())
	t.Cleanup(server.Close)
	return stub, server.URL
}

func newTestCFETS(t *testing.T, endpoint string) *CFETS {
	t.Helper()
	source, err := NewCFETSWithOptions("cfets", CFETSOptions{
		Endpoint:      endpoint,
		MaxAttempts:   3,
		RetryDelay:    time.Millisecond,
		MaxRetryDelay: 2 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	return source
}

func formatRatForTest(rate *big.Rat) string {
	return strings.TrimRight(strings.TrimRight(rate.FloatString(12), "0"), ".")
}

func parseRatForTest(t *testing.T, raw string) *big.Rat {
	t.Helper()
	value, ok := new(big.Rat).SetString(raw)
	if !ok {
		t.Fatalf("rate %q is not a rational", raw)
	}
	return value
}

func TestCFETSLookupDirectPairs(t *testing.T) {
	series := map[string]map[string]string{
		"USD/CNY":    {"2026-12-24": "6.7081", "2026-12-23": "6.7090"},
		"HKD/CNY":    {"2026-12-24": "0.8612", "2026-12-23": "0.8615"},
		"AUD/CNY":    {"2026-12-24": "4.5678", "2026-12-23": "4.5600"},
		"100JPY/CNY": {"2026-12-24": "4.2345", "2026-12-23": "4.2300"},
	}
	_, endpoint := newCFETSStub(t, 0, series)
	source := newTestCFETS(t, endpoint)

	cases := []struct {
		name  string
		base  string
		quote string
		date  string
		want  string
	}{
		{name: "usd-cny", base: "USD", quote: "CNY", date: "2026-12-24", want: "6.7081"},
		{name: "hkd-cny", base: "HKD", quote: "CNY", date: "2026-12-23", want: "0.8615"},
		{name: "aud-cny", base: "AUD", quote: "CNY", date: "2026-12-24", want: "4.5678"},
		{name: "jpy-100-divisor", base: "JPY", quote: "CNY", date: "2026-12-24", want: "0.042345"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			quote, err := source.Lookup(context.Background(), Request{Base: tc.base, Quote: tc.quote, Date: tc.date})
			if err != nil {
				t.Fatal(err)
			}
			if quote.Base != tc.base || quote.Quote != tc.quote || quote.Date != tc.date {
				t.Fatalf("quote=%+v", quote)
			}
			if quote.Rate != tc.want {
				t.Fatalf("rate=%s want=%s", quote.Rate, tc.want)
			}
		})
	}
}

// TestCFETSJPYUsesExactRationalDivision pins that the 100JPY/CNY column is
// divided by exactly 100 with rational arithmetic, never binary floating point.
func TestCFETSJPYUsesExactRationalDivision(t *testing.T) {
	_, endpoint := newCFETSStub(t, 0, map[string]map[string]string{
		"100JPY/CNY": {"2026-12-24": "7.1234"},
	})
	source := newTestCFETS(t, endpoint)
	quote, err := source.Lookup(context.Background(), Request{Base: "JPY", Quote: "CNY", Date: "2026-12-24"})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "0.071234" {
		t.Fatalf("rate=%s want=0.071234", quote.Rate)
	}
	got := parseRatForTest(t, quote.Rate)
	want := new(big.Rat).SetFrac64(71234, 1000000)
	if got.Cmp(want) != 0 {
		t.Fatalf("rate %s is not exactly 71234/1000000 (got %s)", quote.Rate, got.RatString())
	}
}

// TestCFETSCrossRateThroughCNY proves USD/HKD is derived through CNY with
// exact rational arithmetic rather than by querying CFETS for a pair it does
// not publish.
func TestCFETSCrossRateThroughCNY(t *testing.T) {
	stub, endpoint := newCFETSStub(t, 0, map[string]map[string]string{
		"USD/CNY": {"2026-12-24": "6.7081", "2026-12-23": "6.7090"},
		"HKD/CNY": {"2026-12-24": "0.8612", "2026-12-23": "0.8615"},
	})
	source := newTestCFETS(t, endpoint)
	quote, err := source.Lookup(context.Background(), Request{Base: "USD", Quote: "HKD", Date: "2026-12-24"})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Date != "2026-12-24" {
		t.Fatalf("date=%s want=2026-12-24", quote.Date)
	}
	want := formatRatForTest(new(big.Rat).Quo(parseRatForTest(t, "6.7081"), parseRatForTest(t, "0.8612")))
	if quote.Rate != want {
		t.Fatalf("rate=%s want=%s", quote.Rate, want)
	}
	// The value must exceed 7 and stay below 8 for this fixture; a swap of the
	// legs or a missing CNY conversion would land far outside that range.
	rate := parseRatForTest(t, quote.Rate)
	if rate.Cmp(big.NewRat(7, 1)) <= 0 || rate.Cmp(big.NewRat(8, 1)) >= 0 {
		t.Fatalf("USD/HKD rate %s is implausible", quote.Rate)
	}
	for _, query := range stub.snapshotQueries() {
		if query.Currency == "USD/HKD" {
			t.Fatalf("cross pair was requested directly from CFETS: %+v", query)
		}
	}
}

// TestCFETSWeekendLookback pins that a weekend request returns the previous
// publication day and reports the real observation date, not the request date.
func TestCFETSWeekendLookback(t *testing.T) {
	stub, endpoint := newCFETSStub(t, 0, map[string]map[string]string{
		"USD/CNY": {
			"2026-12-25": "6.7099",
			"2026-12-24": "6.7081",
			"2026-12-18": "6.7100",
		},
	})
	source := newTestCFETS(t, endpoint)
	// 2026-12-27 is a Sunday; the latest publication day on or before it is Friday.
	quote, err := source.Lookup(context.Background(), Request{Base: "USD", Quote: "CNY", Date: "2026-12-27"})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Date != "2026-12-25" || quote.Rate != "6.7099" {
		t.Fatalf("quote=%+v, want date 2026-12-25 rate 6.7099", quote)
	}
	queries := stub.snapshotQueries()
	if len(queries) != 1 {
		t.Fatalf("queries=%d want=1", len(queries))
	}
	if queries[0].StartDate != "2026-12-17" || queries[0].EndDate != "2026-12-27" {
		t.Fatalf("window=%s..%s, want 2026-12-17..2026-12-27", queries[0].StartDate, queries[0].EndDate)
	}
	if queries[0].Currency != "USD/CNY" || queries[0].PageSize != 100 {
		t.Fatalf("query=%+v", queries[0])
	}
}

// TestCFETSLookupRangePaginates pins that a range lookup follows pageTotal and
// returns every observation in ascending date order.
func TestCFETSLookupRangePaginates(t *testing.T) {
	series := map[string]map[string]string{
		"USD/CNY": {
			"2026-12-25": "6.7099",
			"2026-12-24": "6.7081",
			"2026-12-23": "6.7090",
			"2026-12-22": "6.7095",
			"2026-12-21": "6.7102",
			"2026-12-18": "6.7100", // outside the requested window
		},
	}
	stub, endpoint := newCFETSStub(t, 2, series)
	source := newTestCFETS(t, endpoint)
	quotes, err := source.LookupRange(context.Background(), RangeRequest{
		Base:      "USD",
		Quote:     "CNY",
		StartDate: "2026-12-21",
		EndDate:   "2026-12-25",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(quotes) != 5 {
		t.Fatalf("quotes=%d want=5: %+v", len(quotes), quotes)
	}
	wantDates := []string{"2026-12-21", "2026-12-22", "2026-12-23", "2026-12-24", "2026-12-25"}
	// Trailing zeros are trimmed, matching the package's bounded decimal output.
	wantRates := []string{"6.7102", "6.7095", "6.709", "6.7081", "6.7099"}
	for index, quote := range quotes {
		if quote.Date != wantDates[index] || quote.Rate != wantRates[index] {
			t.Fatalf("quote[%d]=%+v, want date %s rate %s", index, quote, wantDates[index], wantRates[index])
		}
		if quote.Base != "USD" || quote.Quote != "CNY" {
			t.Fatalf("quote[%d] pair=%s/%s", index, quote.Base, quote.Quote)
		}
	}
	queries := stub.snapshotQueries()
	if len(queries) != 3 {
		t.Fatalf("page requests=%d want=3 (5 observations at 2 per page)", len(queries))
	}
	for index, query := range queries {
		if query.PageNum != index+1 {
			t.Fatalf("request %d asked for pageNum=%d", index, query.PageNum)
		}
	}
}

// TestCFETSRetriesTransientFailure pins the bounded retry policy.
func TestCFETSRetriesTransientFailure(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"searchlist":["USD/CNY"],"pageTotal":1},"records":[{"date":"2026-12-24","values":["6.7081"]}]}`))
	}))
	defer server.Close()
	source := newTestCFETS(t, server.URL)
	quote, err := source.Lookup(context.Background(), Request{Base: "USD", Quote: "CNY", Date: "2026-12-24"})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "6.7081" || attempts.Load() != 2 {
		t.Fatalf("quote=%+v attempts=%d, want rate 6.7081 after 2 attempts", quote, attempts.Load())
	}
}

// TestCFETSRejectsUnknownCurrencyAndOversizedResponse covers the guard rails
// around request validation and the response-size limit.
func TestCFETSRejectsUnknownCurrencyAndOversizedResponse(t *testing.T) {
	_, endpoint := newCFETSStub(t, 0, map[string]map[string]string{"USD/CNY": {"2026-12-24": "6.7081"}})
	source := newTestCFETS(t, endpoint)
	if _, err := source.Lookup(context.Background(), Request{Base: "XYZ", Quote: "CNY", Date: "2026-12-24"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("unknown currency err=%v, want ErrInvalidRequest", err)
	}
	if _, err := source.Lookup(context.Background(), Request{Base: "USD", Quote: "CNY", Date: "2026-12-24"}); err != nil {
		t.Fatal(err)
	}
	tiny, err := NewCFETSWithOptions("cfets", CFETSOptions{Endpoint: endpoint, MaxResponseBytes: 16, MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tiny.Lookup(context.Background(), Request{Base: "USD", Quote: "CNY", Date: "2026-12-24"}); err == nil {
		t.Fatal("oversized response was accepted")
	}
	if _, err := source.LookupRange(context.Background(), RangeRequest{Base: "USD", Quote: "CNY", StartDate: "2026-12-25", EndDate: "2026-12-24"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("reversed range err=%v, want ErrInvalidRequest", err)
	}
}

// TestCFETSEndpointErrorsDoNotEchoCredentials pins that an invalid endpoint
// override cannot leak embedded credentials through the constructor error.
func TestCFETSEndpointErrorsDoNotEchoCredentials(t *testing.T) {
	const secret = "mirror-access-token-do-not-leak"
	raw := "ftp://user:" + secret + "@example.invalid/mirror?token=" + secret
	_, err := NewCFETS("cfets", raw, nil)
	if err == nil {
		t.Fatal("invalid endpoint was accepted")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "user:") {
		t.Fatalf("endpoint error leaked credentials: %v", err)
	}
}

// TestCFETSRegistersInSpecAndRoutes pins the registry wiring for the new source
// and the optional fallback_source route field.
func TestCFETSRegistersInSpecAndRoutes(t *testing.T) {
	if !IsOnlineKind("cfets") {
		t.Fatal("cfets is not registered as an online source kind")
	}
	_, endpoint := newCFETSStub(t, 0, map[string]map[string]string{"USD/CNY": {"2026-12-24": "6.7081"}})
	spec := Spec{Kind: "cfets", Endpoint: endpoint, Base: "USD", Quote: "CNY", Date: "2026-12-24"}
	source, request, err := spec.Source()
	if err != nil {
		t.Fatal(err)
	}
	if source.Name() != "cfets" || request.Base != "USD" || request.Date != "2026-12-24" {
		t.Fatalf("source=%q request=%+v", source.Name(), request)
	}
	quote, err := Fetch(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "6.7081" {
		t.Fatalf("quote=%+v", quote)
	}
	config, err := ParseRouteConfig([]byte(`{
		"version": 2,
		"default_quote": "CNY",
		"routes": [{"pattern": "USD", "source": "ecb", "fallback_source": "cfets"}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if config.Routes[0].FallbackSource != "cfets" {
		t.Fatalf("route=%+v", config.Routes[0])
	}
	resolved, err := config.Resolve("USD", "", "2026-12-24")
	if err != nil {
		t.Fatal(err)
	}
	if resolved.FallbackSource != "cfets" {
		t.Fatalf("resolved spec=%+v", resolved)
	}
	for _, raw := range []string{
		`{"version":2,"default_quote":"USD","routes":[{"pattern":"*","source":"ecb","fallback_source":"sqlite"}]}`,
		`{"version":1,"routes":[{"pattern":"*","source":"ecb","fallback_source":"cfets"}]}`,
		`{"version":2,"default_quote":"USD","routes":[{"pattern":"*","source":"ecb","fallback_source":null}]}`,
	} {
		if _, err := ParseRouteConfig([]byte(raw)); !errors.Is(err, ErrInvalidRoute) {
			t.Fatalf("accepted %s: err=%v", raw, err)
		}
	}
}

// TestFallbackSourceFallsBackToCFETSOnPrimaryFailure pins that a spec whose
// primary ecb lookup fails still resolves through the configured cfets
// fallback, for both Lookup and LookupRange.
func TestFallbackSourceFallsBackToCFETSOnPrimaryFailure(t *testing.T) {
	series := map[string]map[string]string{
		"USD/CNY": {"2026-12-24": "6.7081", "2026-12-23": "6.7090"},
	}
	cfets := &cfetsStub{series: series}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("currency") != "" {
			cfets.handler().ServeHTTP(w, r)
			return
		}
		// The ECB leg always fails, so only the fallback can satisfy the lookup.
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	spec := Spec{
		Kind:           "ecb",
		Endpoint:       server.URL,
		FallbackSource: "cfets",
		Base:           "USD",
		Quote:          "CNY",
		Date:           "2026-12-24",
	}
	source, _, err := spec.Source()
	if err != nil {
		t.Fatal(err)
	}
	if source.Name() != "ecb" {
		t.Fatalf("source name=%q, want primary identity ecb", source.Name())
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "USD", Quote: "CNY", Date: "2026-12-24"})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "6.7081" || quote.Date != "2026-12-24" {
		t.Fatalf("quote=%+v, want fallback quote 6.7081 on 2026-12-24", quote)
	}

	rangeSource, ok := source.(interface {
		LookupRange(context.Context, RangeRequest) ([]Quote, error)
	})
	if !ok {
		t.Fatal("fallback wrapper does not expose LookupRange")
	}
	quotes, err := rangeSource.LookupRange(context.Background(), RangeRequest{
		Base:      "USD",
		Quote:     "CNY",
		StartDate: "2026-12-21",
		EndDate:   "2026-12-24",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(quotes) != 2 || quotes[0].Date != "2026-12-23" || quotes[1].Date != "2026-12-24" {
		t.Fatalf("range fallback quotes=%+v", quotes)
	}
}

// TestFallbackSourceReportsErrorWhenBothFail pins that a failing primary with
// a failing fallback surfaces an error instead of a fabricated quote.
func TestFallbackSourceReportsErrorWhenBothFail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	spec := Spec{
		Kind:           "ecb",
		Endpoint:       server.URL,
		FallbackSource: "cfets",
		Base:           "USD",
		Quote:          "CNY",
		Date:           "2026-12-24",
	}
	source, _, err := spec.Source()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.Lookup(context.Background(), Request{Base: "USD", Quote: "CNY", Date: "2026-12-24"}); err == nil {
		t.Fatal("lookup succeeded although both primary and fallback failed")
	}
	if _, _, err := (Spec{Kind: "ecb", FallbackSource: "sqlite", Base: "USD", Quote: "CNY", Date: "2026-12-24"}).Source(); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("unknown fallback kind err=%v, want ErrInvalidSource", err)
	}
}
