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

const portfolioAnalyticsOptionsLedger = `option "operating_currency" "USD"
2000-01-01 open Assets:Broker
2000-01-01 open Assets:Cash USD
2000-01-01 open Income:Dividends USD
2000-01-01 open Equity:Opening USD
2000-01-01 commodity STOCKA_600000
  asset_class: "A-Shares"
2000-01-01 commodity STOCKUS_AAPL
2000-01-01 commodity USD
2000-01-01 * "seed"
  Assets:Cash 100000 USD
  Equity:Opening -100000 USD
2000-01-02 * "buy A first"
  Assets:Broker 100 STOCKA_600000 {10 USD}
  Assets:Cash -1000 USD
2000-01-03 * "buy A second"
  Assets:Broker 50 STOCKA_600000 {11 USD}
  Assets:Cash -550 USD
2000-01-03 * "buy US"
  Assets:Broker 10 STOCKUS_AAPL {20 USD}
  Assets:Cash -200 USD
2000-01-04 price STOCKA_600000 12 USD
2000-01-05 price STOCKA_600000 9 USD
2000-01-05 price STOCKUS_AAPL 22 USD
2000-01-06 * "dividend"
  commodity: "STOCKUS_AAPL"
  Assets:Cash 50 USD
  Income:Dividends -50 USD
`

func TestClassifyPortfolioCommodityNamingAndMetadata(t *testing.T) {
	evaluation := evaluateReportText(t, "analytics-classify.bean", portfolioAnalyticsOptionsLedger)
	cases := map[string]string{
		"STOCKA_600000": "A-Shares",
		"STOCKUS_AAPL":  "US-Shares",
		"STOCKHK_00700": "HK-Shares",
		"FUND_000001":   "Funds",
		"AU9999":        "Gold",
		"USD":           "Cash",
		"EUR":           "FX",
		"COIN_BTC":      "Collectibles",
		"UNKNOWN":       "Other",
	}
	for commodity, want := range cases {
		if got := ClassifyPortfolioCommodity(*evaluation, commodity, "USD"); got != want {
			t.Fatalf("ClassifyPortfolioCommodity(%q)=%q want %q", commodity, got, want)
		}
	}
}

func TestBuildPortfolioAnalyticsWithOptionsExcludeCash(t *testing.T) {
	evaluation := evaluateReportText(t, "analytics-exclude-cash.bean", portfolioAnalyticsHistoryLedger)
	withCash := BuildPortfolioAnalyticsWithOptions(*evaluation, PortfolioAnalyticsOptions{
		Date: "2000-01-04", Currency: "USD",
	})
	withoutCash := BuildPortfolioAnalyticsWithOptions(*evaluation, PortfolioAnalyticsOptions{
		Date: "2000-01-04", Currency: "USD", ExcludeCash: true,
	})
	if len(withCash.Positions) < 2 {
		t.Fatalf("expected cash and AAPL positions, got %+v", withCash.Positions)
	}
	for _, position := range withoutCash.Positions {
		if position.Commodity == "USD" {
			t.Fatalf("ExcludeCash kept USD position: %+v", withoutCash.Positions)
		}
	}
	if !withoutCash.ExcludeCash || withoutCash.TotalMarketValue != "1200" {
		t.Fatalf("ExcludeCash=%v TotalMarketValue=%q want true/1200", withoutCash.ExcludeCash, withoutCash.TotalMarketValue)
	}
	if withCash.TotalMarketValue == withoutCash.TotalMarketValue {
		t.Fatalf("cash exclusion did not change total market value: %q", withCash.TotalMarketValue)
	}
}

func TestBuildPortfolioAnalyticsWithOptionsCostFallback(t *testing.T) {
	evaluation := evaluateReportText(t, "analytics-cost-fallback.bean", portfolioAnalyticsHistoryLedger)
	// Remove the quotes by using a cutoff before them, so no market price exists.
	none := BuildPortfolioAnalyticsWithOptions(*evaluation, PortfolioAnalyticsOptions{
		Date: "2000-01-02", Currency: "USD", Account: "Assets:Broker", Fallback: "none",
	})
	cost := BuildPortfolioAnalyticsWithOptions(*evaluation, PortfolioAnalyticsOptions{
		Date: "2000-01-02", Currency: "USD", Account: "Assets:Broker", Fallback: "cost",
	})
	if none.TotalMarketValue != "0" || none.TotalUnrealizedGain != "0" {
		t.Fatalf("none fallback market=%q unrealized=%q want 0/0", none.TotalMarketValue, none.TotalUnrealizedGain)
	}
	if cost.Fallback != "cost" || cost.TotalMarketValue != "1000" || cost.TotalUnrealizedGain != "0" {
		t.Fatalf("cost fallback=%q market=%q unrealized=%q want cost/1000/0", cost.Fallback, cost.TotalMarketValue, cost.TotalUnrealizedGain)
	}
	if len(cost.Positions) != 1 || len(cost.Positions[0].Lots) != 1 || cost.Positions[0].Lots[0].MarketValue != "1000" {
		t.Fatalf("cost fallback lots=%+v want one lot valued 1000", cost.Positions)
	}
}

func TestBuildPortfolioAnalyticsWithOptionsDividendsIncome(t *testing.T) {
	evaluation := evaluateReportText(t, "analytics-dividends.bean", portfolioAnalyticsOptionsLedger)
	analytics := BuildPortfolioAnalyticsWithOptions(*evaluation, PortfolioAnalyticsOptions{
		Date: "2000-01-06", Currency: "USD", Account: "Assets:Broker",
	})
	if analytics.TotalDividendsIncome != "50" {
		t.Fatalf("TotalDividendsIncome=%q want 50", analytics.TotalDividendsIncome)
	}
	found := false
	for _, position := range analytics.Positions {
		if position.Commodity != "STOCKUS_AAPL" {
			continue
		}
		found = true
		if position.DividendsIncome != "50" {
			t.Fatalf("STOCKUS_AAPL DividendsIncome=%q want 50", position.DividendsIncome)
		}
		if position.AssetClass != "US-Shares" {
			t.Fatalf("STOCKUS_AAPL AssetClass=%q want US-Shares", position.AssetClass)
		}
		hasDividendEvent := false
		for _, event := range position.RecentEvents {
			if event.Type == "dividend" && event.Amount == "50" {
				hasDividendEvent = true
			}
		}
		if !hasDividendEvent {
			t.Fatalf("missing dividend event in %+v", position.RecentEvents)
		}
	}
	if !found {
		t.Fatalf("missing STOCKUS_AAPL position: %+v", analytics.Positions)
	}
}

func TestBuildPortfolioAnalyticsWithOptionsTWRRAndDrawdown(t *testing.T) {
	evaluation := evaluateReportText(t, "analytics-twrr.bean", portfolioAnalyticsOptionsLedger)
	analytics := BuildPortfolioAnalyticsWithOptions(*evaluation, PortfolioAnalyticsOptions{
		Date: "2000-01-06", Currency: "USD", Account: "Assets:Broker",
	})
	if analytics.TWRR == nil || math.Abs(*analytics.TWRR-(-0.1277777777777778)) > 1e-6 {
		t.Fatalf("TWRR=%v want -0.1277778", analytics.TWRR)
	}
	if analytics.MaxDrawdownPct == nil || math.Abs(*analytics.MaxDrawdownPct-(-12.777777777777779)) > 1e-6 {
		t.Fatalf("MaxDrawdownPct=%v want -12.7778", analytics.MaxDrawdownPct)
	}
	if analytics.MaxDrawdownTroughDate != "2000-01-05" {
		t.Fatalf("MaxDrawdownTroughDate=%q want 2000-01-05", analytics.MaxDrawdownTroughDate)
	}
	if len(analytics.History) == 0 || analytics.History[0].TWRRNav != 1.0 {
		t.Fatalf("history first TWRRNav=%+v want 1.0", analytics.History)
	}
	for index := 1; index < len(analytics.History); index++ {
		if analytics.History[index].TWRRNav == 0 {
			t.Fatalf("history TWRRNav not populated: %+v", analytics.History[index])
		}
	}
}

func TestBuildPortfolioAnalyticsWithOptionsLots(t *testing.T) {
	evaluation := evaluateReportText(t, "analytics-lots.bean", portfolioAnalyticsOptionsLedger)
	analytics := BuildPortfolioAnalyticsWithOptions(*evaluation, PortfolioAnalyticsOptions{
		Date: "2000-01-06", Currency: "USD", Account: "Assets:Broker",
	})
	var position *PortfolioPositionAnalytics
	for index := range analytics.Positions {
		if analytics.Positions[index].Commodity == "STOCKA_600000" {
			position = &analytics.Positions[index]
		}
	}
	if position == nil {
		t.Fatalf("missing STOCKA_600000 position: %+v", analytics.Positions)
	}
	if len(position.Lots) != 2 {
		t.Fatalf("lots=%+v want 2 lots", position.Lots)
	}
	first, second := position.Lots[0], position.Lots[1]
	if first.AcquisitionDate != "2000-01-02" || second.AcquisitionDate != "2000-01-03" {
		t.Fatalf("lot dates=%q/%q want 2000-01-02/2000-01-03", first.AcquisitionDate, second.AcquisitionDate)
	}
	if first.Quantity != "100" || first.UnitCost != "10" || first.CostBasis != "1000" || first.HoldingDays != 4 {
		t.Fatalf("first lot=%+v want 100@10 cost 1000 days 4", first)
	}
	if second.Quantity != "50" || second.UnitCost != "11" || second.CostBasis != "550" || second.HoldingDays != 3 {
		t.Fatalf("second lot=%+v want 50@11 cost 550 days 3", second)
	}
	if first.MarketValue != "900" || first.UnrealizedGain != "-100" {
		t.Fatalf("first lot market=%q unrealized=%q want 900/-100", first.MarketValue, first.UnrealizedGain)
	}
	if first.ReturnPct == nil || math.Abs(*first.ReturnPct-(-10)) > 1e-6 {
		t.Fatalf("first lot ReturnPct=%v want -10", first.ReturnPct)
	}
}

func TestBuildPortfolioAnalyticsWithOptionsAssetClassesAndRebalance(t *testing.T) {
	evaluation := evaluateReportText(t, "analytics-asset-classes.bean", portfolioAnalyticsOptionsLedger)
	analytics := BuildPortfolioAnalyticsWithOptions(*evaluation, PortfolioAnalyticsOptions{
		Date: "2000-01-06", Currency: "USD", Account: "Assets:Broker",
		Targets: map[string]float64{"A-Shares": 60, "US-Shares": 40},
	})
	classes := map[string]PortfolioAssetClassSummary{}
	for _, summary := range analytics.AssetClasses {
		classes[summary.AssetClass] = summary
	}
	aShares, ok := classes["A-Shares"]
	if !ok {
		t.Fatalf("missing A-Shares class: %+v", analytics.AssetClasses)
	}
	usShares, ok := classes["US-Shares"]
	if !ok {
		t.Fatalf("missing US-Shares class: %+v", analytics.AssetClasses)
	}
	if aShares.Count != 1 || aShares.CostBasis != "1550" || aShares.MarketValue != "1350" || aShares.UnrealizedGain != "-200" {
		t.Fatalf("A-Shares summary=%+v", aShares)
	}
	if usShares.CostBasis != "200" || usShares.MarketValue != "220" || usShares.DividendsIncome != "50" || usShares.TotalGain != "70" {
		t.Fatalf("US-Shares summary=%+v", usShares)
	}
	if aShares.TargetPct == nil || *aShares.TargetPct != 60 {
		t.Fatalf("A-Shares TargetPct=%v want 60", aShares.TargetPct)
	}
	wantAllocA := 1350.0 / 1570.0 * 100
	if math.Abs(aShares.AllocationPct-wantAllocA) > 1e-6 {
		t.Fatalf("A-Shares AllocationPct=%.9f want %.9f", aShares.AllocationPct, wantAllocA)
	}
	if aShares.DriftPct == nil || math.Abs(*aShares.DriftPct-(wantAllocA-60)) > 1e-6 {
		t.Fatalf("A-Shares DriftPct=%v want %.9f", aShares.DriftPct, wantAllocA-60)
	}
	if aShares.RebalanceDelta == nil || math.Abs(*aShares.RebalanceDelta-(-408)) > 1e-6 {
		t.Fatalf("A-Shares RebalanceDelta=%v want -408", aShares.RebalanceDelta)
	}
	if usShares.RebalanceDelta == nil || math.Abs(*usShares.RebalanceDelta-408) > 1e-6 {
		t.Fatalf("US-Shares RebalanceDelta=%v want 408", usShares.RebalanceDelta)
	}
	if len(analytics.TopGainers) == 0 || analytics.TopGainers[0].Commodity != "STOCKUS_AAPL" {
		t.Fatalf("TopGainers=%+v want STOCKUS_AAPL first", analytics.TopGainers)
	}
	if len(analytics.TopDetractors) == 0 || analytics.TopDetractors[0].Commodity != "STOCKA_600000" {
		t.Fatalf("TopDetractors=%+v want STOCKA_600000 first", analytics.TopDetractors)
	}
}

const portfolioAnalyticsAverageDividendLedger = `option "operating_currency" "USD"
2000-01-01 open Assets:Cash USD
2000-01-01 open Assets:Broker STK "AVERAGE"
2000-01-01 open Income:Gains USD
2000-01-01 open Income:Dividends USD
2000-01-01 open Equity:Opening USD
2000-01-01 commodity STK
  asset_class: "US-Shares"
2000-01-01 * "seed"
  Assets:Cash 10000 USD
  Equity:Opening -10000 USD
2000-01-02 * "buy"
  Assets:Broker 10 STK {100 USD}
  Assets:Cash -1000 USD
2000-06-01 * "sell half"
  Assets:Broker -5 STK {} @ 150 USD
  Assets:Cash 750 USD
  Income:Gains -250 USD
2000-06-02 price STK 160 USD
2000-06-03 * "STK dividend"
  Assets:Cash 50 USD
  Income:Dividends -50 USD
`

const portfolioAnalyticsSaleWithoutPriceLedger = `option "operating_currency" "USD"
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
  Assets:Broker -5 AAPL {100 USD}
  Assets:Cash 750 USD
  Income:Gains -250 USD
2000-06-02 price AAPL 160 USD
`

const portfolioAnalyticsSaleAtCostNoPriceLedger = `option "operating_currency" "USD"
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
2000-06-01 * "sell at cost"
  Assets:Broker -5 AAPL {100 USD}
  Assets:Cash 500 USD
`

func TestBuildPortfolioAnalyticsAverageSaleGainIsNotDividend(t *testing.T) {
	evaluation := evaluateReportText(t, "analytics-average-dividend.bean", portfolioAnalyticsAverageDividendLedger)
	analytics := BuildPortfolioAnalyticsWithOptions(*evaluation, PortfolioAnalyticsOptions{
		Date: "2000-06-03", Currency: "USD", Account: "Assets:Broker",
	})
	if analytics.TotalDividendsIncome != "50" {
		t.Fatalf("TotalDividendsIncome=%q want 50 (realized gain must not count as dividend)", analytics.TotalDividendsIncome)
	}
	var position *PortfolioPositionAnalytics
	for index := range analytics.Positions {
		if analytics.Positions[index].Commodity == "STK" {
			position = &analytics.Positions[index]
		}
	}
	if position == nil {
		t.Fatalf("missing STK position: %+v", analytics.Positions)
	}
	if position.RealizedGain != "250" {
		t.Fatalf("STK RealizedGain=%q want 250", position.RealizedGain)
	}
	if position.DividendsIncome != "50" {
		t.Fatalf("STK DividendsIncome=%q want 50", position.DividendsIncome)
	}
	dividends, sells := 0, 0
	for _, event := range position.RecentEvents {
		switch event.Type {
		case "dividend":
			dividends++
			if event.Amount != "50" {
				t.Fatalf("dividend event amount=%q want 50", event.Amount)
			}
		case "sell":
			sells++
			if event.Amount != "750" {
				t.Fatalf("sell event amount=%q want 750", event.Amount)
			}
		}
	}
	if dividends != 1 {
		t.Fatalf("dividend events=%d want 1: %+v", dividends, position.RecentEvents)
	}
	if sells != 1 {
		t.Fatalf("sell events=%d want 1: %+v", sells, position.RecentEvents)
	}
}

func TestBuildPortfolioAnalyticsDefaultsAsOfWhenDateEmpty(t *testing.T) {
	evaluation := evaluateReportText(t, "analytics-default-date.bean", portfolioAnalyticsOneYearLedger)
	analytics := BuildPortfolioAnalyticsWithOptions(*evaluation, PortfolioAnalyticsOptions{
		Currency: "USD", Account: "Assets:Broker",
	})
	if analytics.AsOf != "" {
		t.Fatalf("AsOf=%q want empty for an omitted date", analytics.AsOf)
	}
	if analytics.TotalXIRR == nil {
		t.Fatal("TotalXIRR is nil when date is omitted")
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
	if len(analytics.Positions[0].Lots) != 1 || analytics.Positions[0].Lots[0].HoldingDays != 365 {
		t.Fatalf("lots=%+v want one lot held 365 days", analytics.Positions[0].Lots)
	}
}

func TestBuildPortfolioAnalyticsSaleWithoutPrice(t *testing.T) {
	priced := evaluateReportText(t, "analytics-sale.bean", portfolioAnalyticsSaleLedger)
	want := BuildPortfolioAnalyticsWithOptions(*priced, PortfolioAnalyticsOptions{
		Date: "2000-06-02", Currency: "USD", Account: "Assets:Broker",
	})
	unpriced := evaluateReportText(t, "analytics-sale-no-price.bean", portfolioAnalyticsSaleWithoutPriceLedger)
	got := BuildPortfolioAnalyticsWithOptions(*unpriced, PortfolioAnalyticsOptions{
		Date: "2000-06-02", Currency: "USD", Account: "Assets:Broker",
	})
	if got.TotalRealizedGain != want.TotalRealizedGain || got.TotalRealizedGain != "250" {
		t.Fatalf("TotalRealizedGain=%q want %q (250)", got.TotalRealizedGain, want.TotalRealizedGain)
	}
	if got.TotalXIRR == nil || want.TotalXIRR == nil || math.Abs(*got.TotalXIRR-*want.TotalXIRR) > 1e-9 {
		t.Fatalf("TotalXIRR=%v want %v", got.TotalXIRR, want.TotalXIRR)
	}
	if got.TWRR == nil || want.TWRR == nil || math.Abs(*got.TWRR-*want.TWRR) > 1e-9 {
		t.Fatalf("TWRR=%v want %v", got.TWRR, want.TWRR)
	}
	if len(got.Positions) != 1 || len(want.Positions) != 1 {
		t.Fatalf("positions=%+v want 1", got.Positions)
	}
	gotPosition, wantPosition := got.Positions[0], want.Positions[0]
	if gotPosition.RealizedGain != wantPosition.RealizedGain || gotPosition.RealizedGain != "250" {
		t.Fatalf("position RealizedGain=%q want %q (250)", gotPosition.RealizedGain, wantPosition.RealizedGain)
	}
	if gotPosition.XIRR == nil || wantPosition.XIRR == nil || math.Abs(*gotPosition.XIRR-*wantPosition.XIRR) > 1e-9 {
		t.Fatalf("position XIRR=%v want %v", gotPosition.XIRR, wantPosition.XIRR)
	}
	if math.Abs(portfolioXIRRNPV([]PortfolioCashflow{
		{Date: "2000-01-02", Amount: -1000},
		{Date: "2000-06-01", Amount: 750},
		{Date: "2000-06-02", Amount: 800},
	}, *gotPosition.XIRR)) > 1e-4 {
		t.Fatalf("position XIRR=%.9f does not zero the cash flows", *gotPosition.XIRR)
	}
	sellEvents := 0
	for _, event := range gotPosition.RecentEvents {
		if event.Type == "sell" {
			sellEvents++
			if event.Amount != "750" {
				t.Fatalf("sell event amount=%q want 750", event.Amount)
			}
		}
		if event.Type == "dividend" {
			t.Fatalf("unexpected dividend event for a sale: %+v", event)
		}
	}
	if sellEvents != 1 {
		t.Fatalf("sell events=%d want 1: %+v", sellEvents, gotPosition.RecentEvents)
	}
}

func TestBuildPortfolioAnalyticsSaleAtCostWithoutPrice(t *testing.T) {
	evaluation := evaluateReportText(t, "analytics-sale-at-cost.bean", portfolioAnalyticsSaleAtCostNoPriceLedger)
	analytics := BuildPortfolioAnalyticsWithOptions(*evaluation, PortfolioAnalyticsOptions{
		Date: "2000-06-01", Currency: "USD", Account: "Assets:Broker",
	})
	if analytics.TotalRealizedGain != "0" {
		t.Fatalf("TotalRealizedGain=%q want 0", analytics.TotalRealizedGain)
	}
	if len(analytics.Positions) != 1 {
		t.Fatalf("positions=%+v want 1", analytics.Positions)
	}
	position := analytics.Positions[0]
	if position.RealizedGain != "0" {
		t.Fatalf("RealizedGain=%q want 0", position.RealizedGain)
	}
	sellEvents := 0
	for _, event := range position.RecentEvents {
		if event.Type == "sell" {
			sellEvents++
			if event.Amount != "500" {
				t.Fatalf("sell event amount=%q want 500", event.Amount)
			}
		}
	}
	if sellEvents != 1 {
		t.Fatalf("sell events=%d want 1: %+v", sellEvents, position.RecentEvents)
	}
	if position.XIRR == nil {
		t.Fatal("expected XIRR for the sale at cost")
	}
}
