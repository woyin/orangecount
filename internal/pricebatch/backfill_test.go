// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package pricebatch

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"orangecount/internal/pricesource"
)

type stubRangeSource struct {
	quotes []pricesource.Quote
	err    error
	calls  int
	last   pricesource.RangeRequest
}

func (s *stubRangeSource) Name() string { return "stub" }

func (s *stubRangeSource) Lookup(ctx context.Context, req pricesource.Request) (pricesource.Quote, error) {
	return pricesource.Quote{}, errors.New("single-date lookup not supported")
}

func (s *stubRangeSource) LookupRange(ctx context.Context, req pricesource.RangeRequest) ([]pricesource.Quote, error) {
	s.calls++
	s.last = req
	if s.err != nil {
		return nil, s.err
	}
	return s.quotes, nil
}

func backfillEvaluation(t *testing.T) string {
	t.Helper()
	return `option "operating_currency" "CNY"

2026-01-01 open Assets:Broker AAPL,MSFT,CNY
2026-01-01 open Equity:Opening AAPL,MSFT,CNY

2026-01-02 * "buy"
  Assets:Broker 10 AAPL
  Assets:Broker 1 MSFT
  Equity:Opening -10 AAPL
  Equity:Opening -1 MSFT

2026-01-09 price AAPL 1.00 CNY
`
}

func dailySeries(base, quote string, dates []string, rate string) []pricesource.Quote {
	quotes := make([]pricesource.Quote, 0, len(dates))
	for _, date := range dates {
		quotes = append(quotes, pricesource.Quote{Base: base, Quote: quote, Date: date, Rate: rate})
	}
	return quotes
}

func TestBuildBackfillPlanSamplesFiltersSorts(t *testing.T) {
	ev := evaluationFromText(t, backfillEvaluation(t))
	config := &pricesource.RouteConfig{
		DefaultQuote: "CNY",
		Routes:       []pricesource.Route{{Pattern: "AAPL", Source: "tencent"}},
	}
	stub := &stubRangeSource{quotes: dailySeries("AAPL", "CNY", []string{
		"2026-01-02", "2026-01-05", "2026-01-09", "2026-01-12", "2026-01-16",
		"2026-01-19", "2026-01-23", "2026-01-26", "2026-01-30",
	}, "7.25")}

	plan, err := BuildBackfillPlan(context.Background(), ev, config, BackfillOptions{
		FromDate:    "2026-01-01",
		ToDate:      "2026-01-31",
		Freq:        "weekly",
		Commodities: []string{"AAPL"},
		Endpoint:    "http://127.0.0.1:9/tencent",
		resolveRange: func(spec pricesource.Spec) (pricesource.RangeSource, bool, error) {
			if spec.Kind != "tencent" || spec.Base != "AAPL" || spec.Quote != "CNY" {
				t.Errorf("unexpected spec: %+v", spec)
			}
			if spec.Endpoint != "http://127.0.0.1:9/tencent" {
				t.Errorf("endpoint override not applied: %q", spec.Endpoint)
			}
			return stub, true, nil
		},
	})
	if err != nil {
		t.Fatalf("BuildBackfillPlan: %v", err)
	}
	if stub.calls != 1 {
		t.Fatalf("LookupRange calls = %d, want 1", stub.calls)
	}
	if stub.last.StartDate != "2026-01-01" || stub.last.EndDate != "2026-01-31" {
		t.Fatalf("range request = %+v", stub.last)
	}
	wantDates := []string{"2026-01-02", "2026-01-16", "2026-01-23", "2026-01-30"}
	gotDates := make([]string, 0, len(plan.Quotes))
	for _, quote := range plan.Quotes {
		gotDates = append(gotDates, quote.Date)
	}
	if !reflect.DeepEqual(gotDates, wantDates) {
		t.Fatalf("quote dates = %v, want %v", gotDates, wantDates)
	}
	if len(plan.Skipped) != 1 || plan.Skipped[0].Reason != "existing" || plan.Skipped[0].Date != "2026-01-09" {
		t.Fatalf("skipped = %+v", plan.Skipped)
	}
	if len(plan.Failed) != 0 {
		t.Fatalf("failed = %+v", plan.Failed)
	}
	wantDirective := strings.Join([]string{
		"2026-01-02 price AAPL 7.25 CNY",
		"2026-01-16 price AAPL 7.25 CNY",
		"2026-01-23 price AAPL 7.25 CNY",
		"2026-01-30 price AAPL 7.25 CNY",
	}, "\n\n")
	if plan.Directive != wantDirective {
		t.Fatalf("directive = %q, want %q", plan.Directive, wantDirective)
	}
}

func TestBuildBackfillPlanUsesEvaluationCommoditiesAndMonthly(t *testing.T) {
	ev := evaluationFromText(t, backfillEvaluation(t))
	config := &pricesource.RouteConfig{
		DefaultQuote: "CNY",
		Routes:       []pricesource.Route{{Pattern: "*", Source: "tencent"}},
	}
	stub := &stubRangeSource{quotes: dailySeries("AAPL", "CNY", []string{"2026-01-05", "2026-01-30"}, "3.5")}
	plan, err := BuildBackfillPlan(context.Background(), ev, config, BackfillOptions{
		FromDate: "2026-01-01",
		ToDate:   "2026-02-28",
		Freq:     "monthly",
		resolveRange: func(spec pricesource.Spec) (pricesource.RangeSource, bool, error) {
			if spec.Base == "MSFT" {
				return &stubRangeSource{err: errors.New("upstream down")}, true, nil
			}
			return stub, true, nil
		},
	})
	if err != nil {
		t.Fatalf("BuildBackfillPlan: %v", err)
	}
	if !reflect.DeepEqual(plan.Commodities, []string{"AAPL", "MSFT"}) {
		t.Fatalf("commodities = %v", plan.Commodities)
	}
	if len(plan.Quotes) != 1 || plan.Quotes[0].Date != "2026-01-30" {
		t.Fatalf("quotes = %+v", plan.Quotes)
	}
	if len(plan.Failed) != 1 || plan.Failed[0].Base != "MSFT" || !strings.Contains(plan.Failed[0].Error, "upstream down") {
		t.Fatalf("failed = %+v", plan.Failed)
	}
}

func TestBuildBackfillPlanFallsBackToNextMatchingRoute(t *testing.T) {
	ev := evaluationFromText(t, backfillEvaluation(t))
	config := &pricesource.RouteConfig{
		DefaultQuote: "CNY",
		Routes: []pricesource.Route{
			{Pattern: "AAPL", Source: "yahoo"},
			{Pattern: "AAPL", Source: "tencent"},
		},
	}
	stub := &stubRangeSource{quotes: dailySeries("AAPL", "CNY", []string{"2026-01-30"}, "9.5")}
	plan, err := BuildBackfillPlan(context.Background(), ev, config, BackfillOptions{
		FromDate:    "2026-01-01",
		ToDate:      "2026-01-31",
		Freq:        "daily",
		Commodities: []string{"AAPL"},
		resolveRange: func(spec pricesource.Spec) (pricesource.RangeSource, bool, error) {
			if spec.Kind == "yahoo" {
				return &stubRangeSource{err: errors.New("yahoo range unsupported")}, true, nil
			}
			return stub, true, nil
		},
	})
	if err != nil {
		t.Fatalf("BuildBackfillPlan: %v", err)
	}
	if len(plan.Failed) != 0 {
		t.Fatalf("failed = %+v", plan.Failed)
	}
	if len(plan.Quotes) != 1 || plan.Quotes[0].Rate != "9.5" {
		t.Fatalf("quotes = %+v", plan.Quotes)
	}
}

func TestBuildBackfillPlanReportsNonRangeSourceAndUnrouted(t *testing.T) {
	ev := evaluationFromText(t, backfillEvaluation(t))
	config := &pricesource.RouteConfig{
		DefaultQuote: "CNY",
		Routes:       []pricesource.Route{{Pattern: "AAPL", Source: "manual"}},
	}
	plan, err := BuildBackfillPlan(context.Background(), ev, config, BackfillOptions{
		FromDate:    "2026-01-01",
		ToDate:      "2026-01-31",
		Freq:        "weekly",
		Commodities: []string{"AAPL", "MSFT"},
		resolveRange: func(spec pricesource.Spec) (pricesource.RangeSource, bool, error) {
			return nil, false, nil
		},
	})
	if err != nil {
		t.Fatalf("BuildBackfillPlan: %v", err)
	}
	if len(plan.Quotes) != 0 || plan.Directive != "" {
		t.Fatalf("unexpected quotes: %+v", plan.Quotes)
	}
	if len(plan.Failed) != 1 || !strings.Contains(plan.Failed[0].Error, "does not support range lookups") {
		t.Fatalf("failed = %+v", plan.Failed)
	}
	if len(plan.Skipped) != 1 || plan.Skipped[0].Base != "MSFT" || plan.Skipped[0].Reason != "unrouted" {
		t.Fatalf("skipped = %+v", plan.Skipped)
	}
}

func TestBuildBackfillPlanValidatesOptions(t *testing.T) {
	ev := evaluationFromText(t, backfillEvaluation(t))
	config := &pricesource.RouteConfig{
		DefaultQuote: "CNY",
		Routes:       []pricesource.Route{{Pattern: "*", Source: "tencent"}},
	}
	cases := []struct {
		name string
		opts BackfillOptions
		want string
	}{
		{name: "missing from", opts: BackfillOptions{ToDate: "2026-01-31"}, want: "from date is required"},
		{name: "bad from", opts: BackfillOptions{FromDate: "2026-1-1"}, want: "invalid backfill from date"},
		{name: "bad to", opts: BackfillOptions{FromDate: "2026-01-01", ToDate: "nope"}, want: "invalid backfill to date"},
		{name: "reversed", opts: BackfillOptions{FromDate: "2026-02-01", ToDate: "2026-01-01"}, want: "is after to date"},
		{name: "bad freq", opts: BackfillOptions{FromDate: "2026-01-01", ToDate: "2026-01-31", Freq: "hourly"}, want: "unsupported sample frequency"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := BuildBackfillPlan(context.Background(), ev, config, tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
	if _, err := BuildBackfillPlan(context.Background(), ev, nil, BackfillOptions{FromDate: "2026-01-01"}); err == nil {
		t.Fatal("expected nil config error")
	}
}

func TestBuildBackfillPlanDefaultToDateIsToday(t *testing.T) {
	ev := evaluationFromText(t, backfillEvaluation(t))
	config := &pricesource.RouteConfig{
		DefaultQuote: "CNY",
		Routes:       []pricesource.Route{{Pattern: "AAPL", Source: "tencent"}},
	}
	plan, err := BuildBackfillPlan(context.Background(), ev, config, BackfillOptions{
		FromDate:    "2026-01-01",
		Commodities: []string{"AAPL"},
		resolveRange: func(spec pricesource.Spec) (pricesource.RangeSource, bool, error) {
			return &stubRangeSource{}, true, nil
		},
	})
	if err != nil {
		t.Fatalf("BuildBackfillPlan: %v", err)
	}
	if plan.ToDate == "" || plan.Freq != "weekly" {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestSortAndDedupPriceFile(t *testing.T) {
	content := strings.Join([]string{
		"; OrangeCount price file",
		"; keep this header",
		"",
		"2026-01-05 price AAPL 2.00 CNY",
		"2026-01-02 price MSFT 3.00 CNY",
		"2026-01-05 price AAPL 2.50 CNY",
		"2026-01-02 price AAPL 1.00 CNY",
		"2026-01-05 price AAPL 2.50 CNY",
		"2026-01-01 * \"note\"",
		"  Assets:Cash 1 USD",
		"",
	}, "\n")
	want := strings.Join([]string{
		"; OrangeCount price file",
		"; keep this header",
		"",
		"2026-01-02 price AAPL 1.00 CNY",
		"2026-01-02 price MSFT 3.00 CNY",
		"2026-01-05 price AAPL 2.50 CNY",
		"",
		"2026-01-01 * \"note\"",
		"  Assets:Cash 1 USD",
		"",
	}, "\n")
	if got := SortAndDedupPriceFile(content); got != want {
		t.Fatalf("SortAndDedupPriceFile =\n%s\nwant:\n%s", got, want)
	}
	if got := SortAndDedupPriceFile(""); got != "" {
		t.Fatalf("empty content = %q", got)
	}
	onlyHeader := "; just a comment\n"
	if got := SortAndDedupPriceFile(onlyHeader); got != "; just a comment\n" {
		t.Fatalf("header only = %q", got)
	}
}
