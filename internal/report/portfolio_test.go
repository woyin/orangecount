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
	if len(built.Tables) != 2 {
		t.Fatalf("tables=%d want 2", len(built.Tables))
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
	portfolioTestAssertDecimal(t, "AAPL allocation", aapl["allocation_pct"], "375/26")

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
