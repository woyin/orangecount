// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package report

import (
	"math"
	"testing"
	"time"
)

const portfolioAnalyticsOneYearLedger = `option "operating_currency" "USD"
2000-01-01 open Assets:Broker AAPL
2000-01-01 open Assets:Cash USD
2000-01-01 open Equity:Opening USD
2000-01-01 commodity AAPL
2000-01-01 * "seed"
  Assets:Cash 10000 USD
  Equity:Opening -10000 USD
2001-01-01 * "buy"
  Assets:Broker 10 AAPL {100 USD}
  Assets:Cash -1000 USD
2002-01-01 price AAPL 110 USD
`

const portfolioAnalyticsSaleLedger = `option "operating_currency" "USD"
2000-01-01 open Assets:Broker AAPL
2000-01-01 open Assets:Cash USD
2000-01-01 open Income:Gains USD
2000-01-01 open Equity:Opening USD
2000-01-01 commodity AAPL
2000-01-01 * "seed"
  Assets:Cash 10000 USD
  Equity:Opening -10000 USD
2000-01-02 * "buy"
  Assets:Broker 10 AAPL {100 USD}
  Assets:Cash -1000 USD
2000-06-01 * "sell half"
  Assets:Broker -5 AAPL {100 USD} @ 150 USD
  Assets:Cash 750 USD
  Income:Gains -250 USD
2000-06-02 price AAPL 160 USD
`

const portfolioAnalyticsHistoryLedger = `option "operating_currency" "USD"
2000-01-01 open Assets:Broker AAPL
2000-01-01 open Assets:Cash USD
2000-01-01 open Equity:Opening USD
2000-01-01 commodity AAPL
2000-01-01 * "seed"
  Assets:Cash 10000 USD
  Equity:Opening -10000 USD
2000-01-02 * "buy"
  Assets:Broker 10 AAPL {100 USD}
  Assets:Cash -1000 USD
2000-01-03 price AAPL 110 USD
2000-01-04 price AAPL 120 USD
`

func TestPortfolioXIRROneYearTenPercent(t *testing.T) {
	rate, ok := PortfolioXIRR([]PortfolioCashflow{
		{Date: "2001-01-01", Amount: -1000},
		{Date: "2002-01-01", Amount: 1100},
	})
	if !ok {
		t.Fatal("expected a rate for a one-year 10% return")
	}
	if math.Abs(rate-0.10) > 1e-9 {
		t.Fatalf("rate=%.12f want 0.10", rate)
	}
}

func TestPortfolioXIRRMultipleContributions(t *testing.T) {
	flows := []PortfolioCashflow{
		{Date: "2001-01-01", Amount: -1000},
		{Date: "2001-07-01", Amount: -1000},
		{Date: "2002-01-01", Amount: 2200},
	}
	rate, ok := PortfolioXIRR(flows)
	if !ok {
		t.Fatal("expected a rate for the dollar-cost-averaging schedule")
	}
	if rate <= 0.13 || rate >= 0.14 {
		t.Fatalf("rate=%.6f want in (0.13,0.14)", rate)
	}
	if math.Abs(portfolioXIRRNPV(flows, rate)) > 1e-6 {
		t.Fatalf("NPV at rate=%.6f is %.9f want ~0", rate, portfolioXIRRNPV(flows, rate))
	}
}

func TestPortfolioXIRRRequiresBothSigns(t *testing.T) {
	cases := []struct {
		name  string
		flows []PortfolioCashflow
	}{
		{"empty", nil},
		{"only positive", []PortfolioCashflow{{Date: "2001-01-01", Amount: 100}}},
		{"only negative", []PortfolioCashflow{{Date: "2001-01-01", Amount: -100}}},
		{"all positive", []PortfolioCashflow{{Date: "2001-01-01", Amount: 100}, {Date: "2002-01-01", Amount: 200}}},
		{"zero amount", []PortfolioCashflow{{Date: "2001-01-01", Amount: 0}, {Date: "2002-01-01", Amount: 0}}},
	}
	for _, tc := range cases {
		rate, ok := PortfolioXIRR(tc.flows)
		if ok || rate != 0 {
			t.Fatalf("%s: got (%.6f, %v) want (0, false)", tc.name, rate, ok)
		}
	}
}

func TestBuildPortfolioAnalyticsOneYearReturn(t *testing.T) {
	evaluation := evaluateReportText(t, "analytics-one-year.bean", portfolioAnalyticsOneYearLedger)
	analytics := BuildPortfolioAnalytics(*evaluation, "2002-01-01", "USD", "Assets:Broker")
	if analytics.TotalXIRR == nil {
		t.Fatal("TotalXIRR is nil")
	}
	if math.Abs(*analytics.TotalXIRR-0.10) > 1e-6 {
		t.Fatalf("TotalXIRR=%.9f want 0.10", *analytics.TotalXIRR)
	}
	if len(analytics.Positions) != 1 || analytics.Positions[0].Commodity != "AAPL" {
		t.Fatalf("positions=%+v want single AAPL", analytics.Positions)
	}
	if analytics.Positions[0].XIRR == nil || math.Abs(*analytics.Positions[0].XIRR-0.10) > 1e-6 {
		t.Fatalf("AAPL XIRR=%v want 0.10", analytics.Positions[0].XIRR)
	}
	if analytics.Positions[0].RealizedGain != "0" {
		t.Fatalf("AAPL realized gain=%q want 0", analytics.Positions[0].RealizedGain)
	}
	if analytics.Currency != "USD" || analytics.AsOf != "2002-01-01" {
		t.Fatalf("header=%q/%q", analytics.Currency, analytics.AsOf)
	}
}

func TestBuildPortfolioAnalyticsPartialSaleRealizedGain(t *testing.T) {
	evaluation := evaluateReportText(t, "analytics-sale.bean", portfolioAnalyticsSaleLedger)
	analytics := BuildPortfolioAnalytics(*evaluation, "2000-06-02", "USD", "Assets:Broker")
	if analytics.TotalRealizedGain != "250" {
		t.Fatalf("TotalRealizedGain=%q want 250", analytics.TotalRealizedGain)
	}
	if len(analytics.Positions) != 1 {
		t.Fatalf("positions=%+v want 1", analytics.Positions)
	}
	position := analytics.Positions[0]
	if position.Commodity != "AAPL" || position.RealizedGain != "250" {
		t.Fatalf("position=%+v want AAPL realized 250", position)
	}
	if position.XIRR == nil {
		t.Fatal("expected per-commodity XIRR for the sale history")
	}
	if math.Abs(portfolioXIRRNPV([]PortfolioCashflow{
		{Date: "2000-01-02", Amount: -1000},
		{Date: "2000-06-01", Amount: 750},
		{Date: "2000-06-02", Amount: 800},
	}, *position.XIRR)) > 1e-4 {
		t.Fatalf("AAPL XIRR=%.9f does not zero the cash flows", *position.XIRR)
	}
}

func TestBuildPortfolioAnalyticsHistoryCurve(t *testing.T) {
	evaluation := evaluateReportText(t, "analytics-history.bean", portfolioAnalyticsHistoryLedger)
	analytics := BuildPortfolioAnalytics(*evaluation, "2000-01-04", "USD", "Assets:Broker")
	if len(analytics.History) < 4 {
		t.Fatalf("history=%+v want at least 4 points", analytics.History)
	}
	for index := 1; index < len(analytics.History); index++ {
		if analytics.History[index-1].Date >= analytics.History[index].Date {
			t.Fatalf("history not strictly date-sorted: %+v", analytics.History)
		}
	}
	points := map[string]PortfolioHistoryPoint{}
	for _, point := range analytics.History {
		points[point.Date] = point
	}
	third, ok := points["2000-01-03"]
	if !ok {
		t.Fatalf("missing 2000-01-03 point in %+v", analytics.History)
	}
	if third.CostBasis != "1000" || third.MarketValue != "1100" || third.UnrealizedGain != "100" {
		t.Fatalf("2000-01-03 point=%+v want cost 1000 market 1100 unrealized 100", third)
	}
	fourth, ok := points["2000-01-04"]
	if !ok {
		t.Fatalf("missing 2000-01-04 point in %+v", analytics.History)
	}
	if fourth.CostBasis != "1000" || fourth.MarketValue != "1200" || fourth.UnrealizedGain != "200" {
		t.Fatalf("2000-01-04 point=%+v want cost 1000 market 1200 unrealized 200", fourth)
	}
}

func TestBuildPortfolioAnalyticsEmptyLedger(t *testing.T) {
	evaluation := evaluateReportText(t, "analytics-empty.bean", "")
	analytics := BuildPortfolioAnalytics(*evaluation, "2020-01-01", "USD", "")
	if analytics.TotalXIRR != nil {
		t.Fatalf("TotalXIRR=%v want nil", *analytics.TotalXIRR)
	}
	if analytics.TotalRealizedGain != "0" {
		t.Fatalf("TotalRealizedGain=%q want 0", analytics.TotalRealizedGain)
	}
	if len(analytics.Positions) != 0 {
		t.Fatalf("positions=%+v want empty", analytics.Positions)
	}
	if len(analytics.History) != 0 {
		t.Fatalf("history=%+v want empty", analytics.History)
	}
	if analytics.Currency != "USD" || analytics.AsOf != "2020-01-01" {
		t.Fatalf("header=%q/%q", analytics.Currency, analytics.AsOf)
	}
}

// portfolioXIRRNPV is a small independent helper used only by tests to verify
// that a returned rate actually zeroes the discounted cash flows.
func portfolioXIRRNPV(flows []PortfolioCashflow, rate float64) float64 {
	base, err := time.Parse("2006-01-02", flows[0].Date)
	if err != nil {
		panic(err)
	}
	sum := 0.0
	for _, flow := range flows {
		at, err := time.Parse("2006-01-02", flow.Date)
		if err != nil {
			panic(err)
		}
		years := at.Sub(base).Hours() / 24 / 365.0
		sum += flow.Amount * math.Pow(1+rate, -years)
	}
	return sum
}
