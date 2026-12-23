// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package report

import (
	"encoding/json"
	"strings"
	"testing"

	"orangecount/internal/ledger"
)

const portfolioFixture = `option "operating_currency" "USD"
option "operating_currency" "EUR"
2000-01-01 open Assets:Cash USD
2000-01-01 open Assets:Broker AAPL
2000-01-01 open Assets:Brokerage MSFT
2000-01-01 open Equity:Opening USD
2000-01-01 commodity AAPL
2000-01-01 commodity MSFT
2000-01-01 * "seed"
  Assets:Cash 10000 USD
  Equity:Opening -10000 USD
2000-01-02 * "buy aapl"
  Assets:Broker 10 AAPL {100 USD}
  Assets:Cash -1000 USD
2000-01-03 * "buy msft"
  Assets:Brokerage 5 MSFT {200 USD}
  Assets:Cash -1000 USD
2000-01-04 price AAPL 150 USD
2000-01-05 price MSFT 180 USD
2000-01-06 price AAPL 170 USD
2000-01-08 * "buy more aapl"
  Assets:Broker 2 AAPL {120 USD}
  Assets:Cash -240 USD
`

func portfolioTestDecimal(t *testing.T, raw string) ledger.Decimal {
	t.Helper()
	value, err := ledger.ParseDecimal(raw)
	if err != nil {
		t.Fatalf("parse decimal %q: %v", raw, err)
	}
	return value
}

func portfolioTestAssertDecimal(t *testing.T, label string, cell any, raw string) {
	t.Helper()
	got, ok := cell.(ledger.Decimal)
	if !ok {
		t.Fatalf("%s=%T(%v) want ledger.Decimal %s", label, cell, cell, raw)
	}
	want := portfolioTestDecimal(t, raw)
	if !got.Equal(want) {
		t.Fatalf("%s=%s want %s", label, got.String(), want.String())
	}
}

func portfolioTestTable(t *testing.T, report Report, id string) Table {
	t.Helper()
	for _, table := range report.Tables {
		if table.ID == id {
			return table
		}
	}
	t.Fatalf("table %q missing from %+v", id, report)
	return Table{}
}

func portfolioTestRow(t *testing.T, table Table, commodity string) map[string]any {
	t.Helper()
	commodityIndex := -1
	for index, field := range table.Fields {
		if field.Name == "commodity" {
			commodityIndex = index
			break
		}
	}
	if commodityIndex < 0 {
		t.Fatalf("table %q has no commodity field", table.ID)
	}
	for _, row := range table.Rows {
		if row[commodityIndex] == commodity {
			result := make(map[string]any, len(table.Fields))
			for index, field := range table.Fields {
				result[field.Name] = row[index]
			}
			return result
		}
	}
	t.Fatalf("table %q has no commodity %q", table.ID, commodity)
	return nil
}

func portfolioTestSummary(t *testing.T, table Table) map[string]any {
	t.Helper()
	if len(table.Rows) != 1 {
		t.Fatalf("summary rows=%d want 1", len(table.Rows))
	}
	result := make(map[string]any, len(table.Fields))
	for index, field := range table.Fields {
		result[field.Name] = table.Rows[0][index]
	}
	return result
}

func TestPortfolioBasicExactValuesAndDefaultCurrency(t *testing.T) {
	evaluation := evaluateReportText(t, "portfolio-basic.bean", portfolioFixture)
	built, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{
		"date":    "2000-01-05",
		"account": "Assets:Broker",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if built.ID != "portfolio" || built.Title != "Portfolio" {
		t.Fatalf("report identity=%q/%q", built.ID, built.Title)
	}
	if err := built.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(built.Tables) != 3 {
		t.Fatalf("tables=%d want 3", len(built.Tables))
	}
	positions := portfolioTestTable(t, built, "positions")
	wantFields := []string{"commodity", "quantity", "cost_basis", "cost_currency", "market_price", "price_date", "market_value", "unrealized_gain", "return_pct", "allocation_pct", "price_status"}
	if len(positions.Fields) != len(wantFields) {
		t.Fatalf("positions fields=%+v", positions.Fields)
	}
	for index, name := range wantFields {
		if positions.Fields[index].Name != name {
			t.Fatalf("positions field %d=%q want %q", index, positions.Fields[index].Name, name)
		}
	}
	if len(positions.Rows) != 1 {
		t.Fatalf("positions rows=%d want 1", len(positions.Rows))
	}
	row := portfolioTestRow(t, positions, "AAPL")
	portfolioTestAssertDecimal(t, "quantity", row["quantity"], "10")
	portfolioTestAssertDecimal(t, "cost_basis", row["cost_basis"], "1000")
	if row["cost_currency"] != "USD" {
		t.Fatalf("cost_currency=%v", row["cost_currency"])
	}
	portfolioTestAssertDecimal(t, "market_price", row["market_price"], "150")
	if row["price_date"] != "2000-01-04" {
		t.Fatalf("price_date=%v", row["price_date"])
	}
	portfolioTestAssertDecimal(t, "market_value", row["market_value"], "1500")
	portfolioTestAssertDecimal(t, "unrealized_gain", row["unrealized_gain"], "500")
	portfolioTestAssertDecimal(t, "return_pct", row["return_pct"], "50")
	portfolioTestAssertDecimal(t, "allocation_pct", row["allocation_pct"], "100")
	if row["price_status"] != "OK" {
		t.Fatalf("price_status=%v", row["price_status"])
	}

	summary := portfolioTestTable(t, built, "summary")
	wantSummaryFields := []string{"currency", "total_cost", "total_market_value", "unrealized_gain", "return_pct", "positions_count", "missing_prices"}
	if len(summary.Fields) != len(wantSummaryFields) {
		t.Fatalf("summary fields=%+v", summary.Fields)
	}
	for index, name := range wantSummaryFields {
		if summary.Fields[index].Name != name {
			t.Fatalf("summary field %d=%q want %q", index, summary.Fields[index].Name, name)
		}
	}
	values := portfolioTestSummary(t, summary)
	if values["currency"] != "USD" {
		t.Fatalf("summary currency=%v", values["currency"])
	}
	portfolioTestAssertDecimal(t, "summary total_cost", values["total_cost"], "1000")
	portfolioTestAssertDecimal(t, "summary total_market_value", values["total_market_value"], "1500")
	portfolioTestAssertDecimal(t, "summary unrealized_gain", values["unrealized_gain"], "500")
	portfolioTestAssertDecimal(t, "summary return_pct", values["return_pct"], "50")
	if values["positions_count"] != 1 || values["missing_prices"] != 0 {
		t.Fatalf("summary counts=%+v", values)
	}
}

func TestPortfolioDateAndAccountFilters(t *testing.T) {
	evaluation := evaluateReportText(t, "portfolio-filters.bean", portfolioFixture)
	built, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"date": "2000-01-05"}})
	if err != nil {
		t.Fatal(err)
	}
	positions := portfolioTestTable(t, built, "positions")
	if len(positions.Rows) != 3 {
		t.Fatalf("positions rows=%d want 3: %+v", len(positions.Rows), positions.Rows)
	}
	aapl := portfolioTestRow(t, positions, "AAPL")
	portfolioTestAssertDecimal(t, "as-of AAPL quantity", aapl["quantity"], "10")
	if aapl["price_date"] != "2000-01-04" {
		t.Fatalf("as-of AAPL price_date=%v", aapl["price_date"])
	}
	msft := portfolioTestRow(t, positions, "MSFT")
	portfolioTestAssertDecimal(t, "MSFT market_price", msft["market_price"], "180")
	cash := portfolioTestRow(t, positions, "USD")
	portfolioTestAssertDecimal(t, "cash quantity", cash["quantity"], "8000")
	portfolioTestAssertDecimal(t, "cash cost_basis", cash["cost_basis"], "8000")
	portfolioTestAssertDecimal(t, "cash market_price", cash["market_price"], "1")
	portfolioTestAssertDecimal(t, "cash market_value", cash["market_value"], "8000")
	portfolioTestAssertDecimal(t, "cash unrealized_gain", cash["unrealized_gain"], "0")
	if cash["price_status"] != "OK" {
		t.Fatalf("cash status=%v", cash["price_status"])
	}
	values := portfolioTestSummary(t, portfolioTestTable(t, built, "summary"))
	portfolioTestAssertDecimal(t, "summary total_cost", values["total_cost"], "10000")
	portfolioTestAssertDecimal(t, "summary total_market_value", values["total_market_value"], "10400")
	portfolioTestAssertDecimal(t, "summary unrealized_gain", values["unrealized_gain"], "400")
	portfolioTestAssertDecimal(t, "summary return_pct", values["return_pct"], "4")
	if values["positions_count"] != 3 || values["missing_prices"] != 0 {
		t.Fatalf("summary=%+v", values)
	}
	portfolioTestAssertDecimal(t, "AAPL allocation", aapl["allocation_pct"], "14.42")

	// The account filter is a colon-delimited prefix, so Assets:Broker must not
	// pull in Assets:Brokerage.
	filtered, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"account": "Assets:Broker"}})
	if err != nil {
		t.Fatal(err)
	}
	filteredPositions := portfolioTestTable(t, filtered, "positions")
	if len(filteredPositions.Rows) != 1 {
		t.Fatalf("account prefix rows=%d want 1", len(filteredPositions.Rows))
	}
	if _, ok := portfolioTestRow(t, filteredPositions, "AAPL")["commodity"]; !ok {
		t.Fatal("account prefix missing AAPL")
	}
	filteredSummary := portfolioTestSummary(t, portfolioTestTable(t, filtered, "summary"))
	if filteredSummary["positions_count"] != 1 {
		t.Fatalf("filtered positions_count=%v", filteredSummary["positions_count"])
	}

	// Later transactions and prices are excluded by the as-of date.
	latest, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"date": "2000-01-08"}})
	if err != nil {
		t.Fatal(err)
	}
	latestAAPL := portfolioTestRow(t, portfolioTestTable(t, latest, "positions"), "AAPL")
	portfolioTestAssertDecimal(t, "latest AAPL quantity", latestAAPL["quantity"], "12")
	portfolioTestAssertDecimal(t, "latest AAPL cost_basis", latestAAPL["cost_basis"], "1240")
	if latestAAPL["price_date"] != "2000-01-06" {
		t.Fatalf("latest AAPL price_date=%v", latestAAPL["price_date"])
	}
}

func TestPortfolioMissingPriceAndDeterminism(t *testing.T) {
	evaluation := evaluateReportText(t, "portfolio-missing.bean", portfolioFixture)
	request := Request{Report: "portfolio", Params: map[string]string{"date": "2000-01-03"}}
	built, err := Portfolio(*evaluation, request)
	if err != nil {
		t.Fatal(err)
	}
	positions := portfolioTestTable(t, built, "positions")
	aapl := portfolioTestRow(t, positions, "AAPL")
	if aapl["price_status"] != "MISSING" {
		t.Fatalf("AAPL price_status=%v", aapl["price_status"])
	}
	for _, field := range []string{"market_price", "price_date", "market_value", "unrealized_gain", "return_pct", "allocation_pct"} {
		if aapl[field] != nil {
			t.Fatalf("missing price field %s=%v want nil", field, aapl[field])
		}
	}
	msft := portfolioTestRow(t, positions, "MSFT")
	if msft["price_status"] != "MISSING" {
		t.Fatalf("MSFT price_status=%v", msft["price_status"])
	}
	cash := portfolioTestRow(t, positions, "USD")
	if cash["price_status"] != "OK" {
		t.Fatalf("cash price_status=%v", cash["price_status"])
	}
	values := portfolioTestSummary(t, portfolioTestTable(t, built, "summary"))
	if values["missing_prices"] != 2 || values["positions_count"] != 3 {
		t.Fatalf("summary counts=%+v", values)
	}
	portfolioTestAssertDecimal(t, "summary total_cost", values["total_cost"], "10000")
	portfolioTestAssertDecimal(t, "summary total_market_value", values["total_market_value"], "8000")
	portfolioTestAssertDecimal(t, "summary unrealized_gain", values["unrealized_gain"], "0")
	portfolioTestAssertDecimal(t, "summary return_pct", values["return_pct"], "0")

	second, err := Portfolio(*evaluation, request)
	if err != nil {
		t.Fatal(err)
	}
	firstJSON, err := json.Marshal(built)
	if err != nil {
		t.Fatal(err)
	}
	secondJSON, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if string(firstJSON) != string(secondJSON) {
		t.Fatalf("portfolio builds differ: %s != %s", firstJSON, secondJSON)
	}
}

func TestPortfolioCurrencyConversionAndInverseQuote(t *testing.T) {
	text := `option "operating_currency" "USD"
2000-01-01 open Assets:Cash USD
2000-01-01 open Assets:Broker AAPL
2000-01-01 open Equity:Opening USD
2000-01-01 commodity AAPL
2000-01-01 * "seed"
  Assets:Cash 10000 USD
  Equity:Opening -10000 USD
2000-01-02 * "buy aapl"
  Assets:Broker 10 AAPL {100 USD}
  Assets:Cash -1000 USD
2000-01-04 price AAPL 120 EUR
2000-01-04 price EUR 1.25 USD
`
	evaluation := evaluateReportText(t, "portfolio-currency.bean", text)
	built, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"currency": "EUR", "account": "Assets:Broker"}})
	if err != nil {
		t.Fatal(err)
	}
	positions := portfolioTestTable(t, built, "positions")
	aapl := portfolioTestRow(t, positions, "AAPL")
	if aapl["cost_currency"] != "USD" {
		t.Fatalf("cost_currency=%v", aapl["cost_currency"])
	}
	portfolioTestAssertDecimal(t, "cost_basis", aapl["cost_basis"], "1000")
	portfolioTestAssertDecimal(t, "market_price", aapl["market_price"], "120")
	portfolioTestAssertDecimal(t, "market_value", aapl["market_value"], "1200")
	portfolioTestAssertDecimal(t, "unrealized_gain", aapl["unrealized_gain"], "400")
	portfolioTestAssertDecimal(t, "return_pct", aapl["return_pct"], "50")
	values := portfolioTestSummary(t, portfolioTestTable(t, built, "summary"))
	if values["currency"] != "EUR" {
		t.Fatalf("summary currency=%v", values["currency"])
	}
	// USD cost 1000 converted through the inverse EUR/USD quote (1/1.25) is 800 EUR.
	portfolioTestAssertDecimal(t, "summary total_cost", values["total_cost"], "800")
	portfolioTestAssertDecimal(t, "summary total_market_value", values["total_market_value"], "1200")
	portfolioTestAssertDecimal(t, "summary unrealized_gain", values["unrealized_gain"], "400")
	portfolioTestAssertDecimal(t, "summary return_pct", values["return_pct"], "50")
}

func TestPortfolioValidationAndEmptyEvaluation(t *testing.T) {
	evaluation := evaluateReportText(t, "portfolio-validation.bean", portfolioFixture)
	if _, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"date": "2000-13-01"}}); err == nil || !strings.Contains(err.Error(), "invalid date") {
		t.Fatalf("invalid date error=%v", err)
	}
	if _, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"bogus": "x"}}); err == nil || !strings.Contains(err.Error(), "unsupported parameter") {
		t.Fatalf("unsupported parameter error=%v", err)
	}
	empty, err := Portfolio(ledger.Evaluation{}, Request{Report: "portfolio"})
	if err != nil {
		t.Fatal(err)
	}
	if err := empty.Validate(); err != nil {
		t.Fatal(err)
	}
	if rows := portfolioTestTable(t, empty, "positions").Rows; len(rows) != 0 {
		t.Fatalf("empty positions=%+v", rows)
	}
	values := portfolioTestSummary(t, portfolioTestTable(t, empty, "summary"))
	portfolioTestAssertDecimal(t, "empty total_cost", values["total_cost"], "0")
	portfolioTestAssertDecimal(t, "empty total_market_value", values["total_market_value"], "0")
	if values["unrealized_gain"] != nil ||
		values["return_pct"] != nil ||
		values["positions_count"] != 0 ||
		values["missing_prices"] != 0 {
		t.Fatalf("empty summary=%+v", values)
	}
}

func portfolioTestClassRow(t *testing.T, table Table, class string) map[string]any {
	t.Helper()
	classIndex := -1
	for index, field := range table.Fields {
		if field.Name == "asset_class" {
			classIndex = index
			break
		}
	}
	if classIndex < 0 {
		t.Fatalf("table %q has no asset_class field", table.ID)
	}
	for _, row := range table.Rows {
		if row[classIndex] == class {
			result := make(map[string]any, len(table.Fields))
			for index, field := range table.Fields {
				result[field.Name] = row[index]
			}
			return result
		}
	}
	t.Fatalf("table %q has no asset_class %q", table.ID, class)
	return nil
}

func TestPortfolioExcludeCash(t *testing.T) {
	evaluation := evaluateReportText(t, "portfolio-exclude-cash.bean", portfolioFixture)
	// Default (exclude_cash absent) keeps the report-currency cash position.
	base, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"date": "2000-01-05"}})
	if err != nil {
		t.Fatal(err)
	}
	if rows := portfolioTestTable(t, base, "positions").Rows; len(rows) != 3 {
		t.Fatalf("default positions rows=%d want 3", len(rows))
	}

	built, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"date": "2000-01-05", "exclude_cash": "true"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := built.Validate(); err != nil {
		t.Fatal(err)
	}
	positions := portfolioTestTable(t, built, "positions")
	if len(positions.Rows) != 2 {
		t.Fatalf("exclude_cash positions rows=%d want 2: %+v", len(positions.Rows), positions.Rows)
	}
	for _, row := range positions.Rows {
		if row[0] == "USD" {
			t.Fatal("exclude_cash kept the report-currency cash position")
		}
	}
	aapl := portfolioTestRow(t, positions, "AAPL")
	portfolioTestAssertDecimal(t, "exclude_cash AAPL market_value", aapl["market_value"], "1500")
	portfolioTestAssertDecimal(t, "exclude_cash AAPL allocation", aapl["allocation_pct"], "62.5")
	msft := portfolioTestRow(t, positions, "MSFT")
	portfolioTestAssertDecimal(t, "exclude_cash MSFT allocation", msft["allocation_pct"], "37.5")

	values := portfolioTestSummary(t, portfolioTestTable(t, built, "summary"))
	portfolioTestAssertDecimal(t, "exclude_cash total_cost", values["total_cost"], "2000")
	portfolioTestAssertDecimal(t, "exclude_cash total_market_value", values["total_market_value"], "2400")
	portfolioTestAssertDecimal(t, "exclude_cash unrealized_gain", values["unrealized_gain"], "400")
	portfolioTestAssertDecimal(t, "exclude_cash return_pct", values["return_pct"], "20")
	if values["positions_count"] != 2 || values["missing_prices"] != 0 {
		t.Fatalf("exclude_cash summary=%+v", values)
	}

	// Explicit false is identical to the default.
	explicit, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"date": "2000-01-05", "exclude_cash": "false"}})
	if err != nil {
		t.Fatal(err)
	}
	baseJSON, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	explicitJSON, err := json.Marshal(explicit)
	if err != nil {
		t.Fatal(err)
	}
	if string(baseJSON) != string(explicitJSON) {
		t.Fatalf("exclude_cash=false changed default output: %s != %s", explicitJSON, baseJSON)
	}

	if _, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"exclude_cash": "yes"}}); err == nil || !strings.Contains(err.Error(), "exclude_cash") {
		t.Fatalf("invalid exclude_cash error=%v", err)
	}
}

func TestPortfolioFallbackCost(t *testing.T) {
	evaluation := evaluateReportText(t, "portfolio-fallback.bean", portfolioFixture)
	// On 2000-01-03 neither AAPL nor MSFT has a price yet.
	defaults, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"date": "2000-01-03"}})
	if err != nil {
		t.Fatal(err)
	}
	if status := portfolioTestRow(t, portfolioTestTable(t, defaults, "positions"), "AAPL")["price_status"]; status != "MISSING" {
		t.Fatalf("default AAPL price_status=%v want MISSING", status)
	}

	built, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"date": "2000-01-03", "fallback": "cost"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := built.Validate(); err != nil {
		t.Fatal(err)
	}
	positions := portfolioTestTable(t, built, "positions")
	aapl := portfolioTestRow(t, positions, "AAPL")
	if aapl["price_status"] != "COST_FALLBACK" {
		t.Fatalf("AAPL price_status=%v want COST_FALLBACK", aapl["price_status"])
	}
	if aapl["market_price"] != nil || aapl["price_date"] != nil {
		t.Fatalf("fallback must not invent a price: %+v", aapl)
	}
	portfolioTestAssertDecimal(t, "fallback AAPL cost_basis", aapl["cost_basis"], "1000")
	portfolioTestAssertDecimal(t, "fallback AAPL market_value", aapl["market_value"], "1000")
	portfolioTestAssertDecimal(t, "fallback AAPL unrealized_gain", aapl["unrealized_gain"], "0")
	portfolioTestAssertDecimal(t, "fallback AAPL return_pct", aapl["return_pct"], "0")
	portfolioTestAssertDecimal(t, "fallback AAPL allocation", aapl["allocation_pct"], "10")
	msft := portfolioTestRow(t, positions, "MSFT")
	if msft["price_status"] != "COST_FALLBACK" {
		t.Fatalf("MSFT price_status=%v want COST_FALLBACK", msft["price_status"])
	}
	portfolioTestAssertDecimal(t, "fallback MSFT market_value", msft["market_value"], "1000")
	portfolioTestAssertDecimal(t, "fallback MSFT allocation", msft["allocation_pct"], "10")
	cash := portfolioTestRow(t, positions, "USD")
	portfolioTestAssertDecimal(t, "fallback cash allocation", cash["allocation_pct"], "80")

	values := portfolioTestSummary(t, portfolioTestTable(t, built, "summary"))
	portfolioTestAssertDecimal(t, "fallback total_cost", values["total_cost"], "10000")
	portfolioTestAssertDecimal(t, "fallback total_market_value", values["total_market_value"], "10000")
	portfolioTestAssertDecimal(t, "fallback unrealized_gain", values["unrealized_gain"], "0")
	portfolioTestAssertDecimal(t, "fallback return_pct", values["return_pct"], "0")
	if values["positions_count"] != 3 || values["missing_prices"] != 0 {
		t.Fatalf("fallback summary=%+v", values)
	}

	// fallback=none is the default and keeps the missing-price accounting.
	explicit, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"date": "2000-01-03", "fallback": "none"}})
	if err != nil {
		t.Fatal(err)
	}
	defaultJSON, err := json.Marshal(defaults)
	if err != nil {
		t.Fatal(err)
	}
	explicitJSON, err := json.Marshal(explicit)
	if err != nil {
		t.Fatal(err)
	}
	if string(defaultJSON) != string(explicitJSON) {
		t.Fatalf("fallback=none changed default output: %s != %s", explicitJSON, defaultJSON)
	}

	if _, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"fallback": "market"}}); err == nil || !strings.Contains(err.Error(), "fallback") {
		t.Fatalf("invalid fallback error=%v", err)
	}
}

const portfolioAssetClassFixture = `option "operating_currency" "CNY"
2000-01-01 open Assets:Cash CNY
2000-01-01 open Assets:Broker STOCKA_600519
2000-01-01 open Assets:Fund FUND_000001
2000-01-01 open Assets:Gold AU9999
2000-01-01 open Assets:Usd USD
2000-01-01 open Assets:Coin COIN_BTC
2000-01-01 open Equity:Opening CNY
2000-01-01 commodity STOCKA_600519
  asset_class: "A-Shares"
2000-01-01 commodity FUND_000001
2000-01-01 commodity AU9999
2000-01-01 commodity USD
2000-01-01 commodity COIN_BTC
2000-01-02 * "seed"
  Assets:Cash 100000 CNY
  Equity:Opening -100000 CNY
2000-01-03 * "buy stock"
  Assets:Broker 100 STOCKA_600519 {40 CNY}
  Assets:Cash -4000 CNY
2000-01-04 * "buy fund"
  Assets:Fund 2000 FUND_000001 {1 CNY}
  Assets:Cash -2000 CNY
2000-01-05 * "buy gold"
  Assets:Gold 10 AU9999 {400 CNY}
  Assets:Cash -4000 CNY
2000-01-06 * "buy usd"
  Assets:Usd 1000 USD {7 CNY}
  Assets:Cash -7000 CNY
2000-01-07 * "buy coin"
  Assets:Coin 1 COIN_BTC {50000 CNY}
  Assets:Cash -50000 CNY
2000-01-08 price STOCKA_600519 50 CNY
2000-01-08 price FUND_000001 1.2 CNY
2000-01-08 price AU9999 450 CNY
2000-01-08 price USD 7.2 CNY
2000-01-08 price COIN_BTC 60000 CNY
`

func TestPortfolioAssetClassesTable(t *testing.T) {
	evaluation := evaluateReportText(t, "portfolio-asset-classes.bean", portfolioAssetClassFixture)
	built, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"date": "2000-01-08"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := built.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(built.Tables) != 3 {
		t.Fatalf("tables=%d want 3", len(built.Tables))
	}
	if built.Tables[0].ID != "positions" || built.Tables[1].ID != "summary" {
		t.Fatalf("existing table order changed: %q/%q", built.Tables[0].ID, built.Tables[1].ID)
	}
	table := built.Tables[2]
	if table.ID != "asset_classes" || table.Title != "Asset Classes" {
		t.Fatalf("third table=%q/%q", table.ID, table.Title)
	}
	wantFields := []string{"asset_class", "positions_count", "cost_basis", "market_value", "unrealized_gain", "return_pct", "allocation_pct", "target_pct", "drift_pct", "rebalance_delta"}
	if len(table.Fields) != len(wantFields) {
		t.Fatalf("asset_classes fields=%+v", table.Fields)
	}
	for index, name := range wantFields {
		if table.Fields[index].Name != name {
			t.Fatalf("asset_classes field %d=%q want %q", index, table.Fields[index].Name, name)
		}
	}
	if len(table.Rows) != 6 {
		t.Fatalf("asset_classes rows=%d want 6: %+v", len(table.Rows), table.Rows)
	}

	summary := portfolioTestSummary(t, portfolioTestTable(t, built, "summary"))
	portfolioTestAssertDecimal(t, "summary total_cost", summary["total_cost"], "100000")
	portfolioTestAssertDecimal(t, "summary total_market_value", summary["total_market_value"], "112100")
	portfolioTestAssertDecimal(t, "summary unrealized_gain", summary["unrealized_gain"], "12100")
	portfolioTestAssertDecimal(t, "summary return_pct", summary["return_pct"], "12.1")

	// Commodity metadata wins for STOCKA_600519; the rest follow the naming rules.
	shares := portfolioTestClassRow(t, table, "A-Shares")
	if shares["positions_count"] != 1 {
		t.Fatalf("A-Shares positions_count=%v", shares["positions_count"])
	}
	portfolioTestAssertDecimal(t, "A-Shares cost_basis", shares["cost_basis"], "4000")
	portfolioTestAssertDecimal(t, "A-Shares market_value", shares["market_value"], "5000")
	portfolioTestAssertDecimal(t, "A-Shares unrealized_gain", shares["unrealized_gain"], "1000")
	portfolioTestAssertDecimal(t, "A-Shares return_pct", shares["return_pct"], "25")
	portfolioTestAssertDecimal(t, "A-Shares allocation_pct", shares["allocation_pct"], "4.46")
	if shares["target_pct"] != nil || shares["drift_pct"] != nil || shares["rebalance_delta"] != nil {
		t.Fatalf("untargeted class must stay null: %+v", shares)
	}

	funds := portfolioTestClassRow(t, table, "Funds")
	portfolioTestAssertDecimal(t, "Funds market_value", funds["market_value"], "2400")
	portfolioTestAssertDecimal(t, "Funds return_pct", funds["return_pct"], "20")
	portfolioTestAssertDecimal(t, "Funds allocation_pct", funds["allocation_pct"], "2.14")

	gold := portfolioTestClassRow(t, table, "Gold")
	portfolioTestAssertDecimal(t, "Gold market_value", gold["market_value"], "4500")
	portfolioTestAssertDecimal(t, "Gold return_pct", gold["return_pct"], "12.5")
	portfolioTestAssertDecimal(t, "Gold allocation_pct", gold["allocation_pct"], "4.01")

	fx := portfolioTestClassRow(t, table, "FX")
	portfolioTestAssertDecimal(t, "FX cost_basis", fx["cost_basis"], "7000")
	portfolioTestAssertDecimal(t, "FX market_value", fx["market_value"], "7200")
	portfolioTestAssertDecimal(t, "FX unrealized_gain", fx["unrealized_gain"], "200")
	portfolioTestAssertDecimal(t, "FX return_pct", fx["return_pct"], "2.86")
	portfolioTestAssertDecimal(t, "FX allocation_pct", fx["allocation_pct"], "6.42")

	collectibles := portfolioTestClassRow(t, table, "Collectibles")
	portfolioTestAssertDecimal(t, "Collectibles market_value", collectibles["market_value"], "60000")
	portfolioTestAssertDecimal(t, "Collectibles allocation_pct", collectibles["allocation_pct"], "53.52")

	cash := portfolioTestClassRow(t, table, "Cash")
	portfolioTestAssertDecimal(t, "Cash market_value", cash["market_value"], "33000")
	portfolioTestAssertDecimal(t, "Cash return_pct", cash["return_pct"], "0")
	portfolioTestAssertDecimal(t, "Cash allocation_pct", cash["allocation_pct"], "29.44")
}

func TestPortfolioTargetsDriftAndRebalance(t *testing.T) {
	evaluation := evaluateReportText(t, "portfolio-targets.bean", portfolioAssetClassFixture)
	params := map[string]string{
		"date":    "2000-01-08",
		"targets": "A-Shares=40,Funds=30,Gold=15,FX=15",
	}
	built, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: params})
	if err != nil {
		t.Fatal(err)
	}
	if err := built.Validate(); err != nil {
		t.Fatal(err)
	}
	table := portfolioTestTable(t, built, "asset_classes")
	shares := portfolioTestClassRow(t, table, "A-Shares")
	portfolioTestAssertDecimal(t, "A-Shares target_pct", shares["target_pct"], "40")
	portfolioTestAssertDecimal(t, "A-Shares drift_pct", shares["drift_pct"], "-35.54")
	// 40% of the 112100 total market value is 44840, minus the 5000 held.
	portfolioTestAssertDecimal(t, "A-Shares rebalance_delta", shares["rebalance_delta"], "39840")

	funds := portfolioTestClassRow(t, table, "Funds")
	portfolioTestAssertDecimal(t, "Funds target_pct", funds["target_pct"], "30")
	portfolioTestAssertDecimal(t, "Funds drift_pct", funds["drift_pct"], "-27.86")
	portfolioTestAssertDecimal(t, "Funds rebalance_delta", funds["rebalance_delta"], "31230")

	gold := portfolioTestClassRow(t, table, "Gold")
	portfolioTestAssertDecimal(t, "Gold drift_pct", gold["drift_pct"], "-10.99")
	portfolioTestAssertDecimal(t, "Gold rebalance_delta", gold["rebalance_delta"], "12315")

	fx := portfolioTestClassRow(t, table, "FX")
	portfolioTestAssertDecimal(t, "FX drift_pct", fx["drift_pct"], "-8.58")
	portfolioTestAssertDecimal(t, "FX rebalance_delta", fx["rebalance_delta"], "9615")

	// Classes without a target keep null target/drift/rebalance cells.
	cash := portfolioTestClassRow(t, table, "Cash")
	if cash["target_pct"] != nil || cash["drift_pct"] != nil || cash["rebalance_delta"] != nil {
		t.Fatalf("Cash target cells=%+v", cash)
	}

	// targets alone must not disturb positions or summary.
	plain, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"date": "2000-01-08"}})
	if err != nil {
		t.Fatal(err)
	}
	plainPositions, err := json.Marshal(portfolioTestTable(t, plain, "positions"))
	if err != nil {
		t.Fatal(err)
	}
	targetedPositions, err := json.Marshal(portfolioTestTable(t, built, "positions"))
	if err != nil {
		t.Fatal(err)
	}
	if string(plainPositions) != string(targetedPositions) {
		t.Fatalf("targets changed positions: %s != %s", targetedPositions, plainPositions)
	}

	for _, raw := range []string{"A-Shares", "A-Shares=abc", "A-Shares=-5", "A-Shares=10,", "A-Shares=10,A-Shares=5"} {
		if _, err := Portfolio(*evaluation, Request{Report: "portfolio", Params: map[string]string{"date": "2000-01-08", "targets": raw}}); err == nil || !strings.Contains(err.Error(), "targets") {
			t.Fatalf("targets %q error=%v", raw, err)
		}
	}
}
