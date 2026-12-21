// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricebatch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orangecount/internal/ledger"
	"orangecount/internal/pricesource"
	"orangecount/internal/snapshot"
)

func TestEvaluateStatusClassifiesHoldings(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	content := strings.Join([]string{
		`option "operating_currency" "CNY"`,
		`option "operating_currency" "USD"`,
		"2026-01-01 open Assets:Cash CNY",
		"2026-01-01 open Assets:FX USD",
		"2026-01-01 open Assets:Funds FUND_019305",
		"2026-01-01 open Assets:Stock AAPL",
		"2026-01-01 open Assets:Gold AU9999",
		"2026-01-01 open Equity:Opening",
		"2026-01-02 * \"Init\"",
		"  Assets:Cash 1000 CNY",
		"  Assets:FX 100 USD",
		"  Assets:Funds 500 FUND_019305",
		"  Assets:Stock 10 AAPL",
		"  Assets:Gold 20 AU9999",
		"  Equity:Opening",
		"2026-12-17 price USD 7.18 CNY",
		"2026-12-10 price FUND_019305 1.5770 CNY",
		"2026-12-18 price AAPL 245.50 USD",
		"",
	}, "\n")
	if err := os.WriteFile(entry, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	built := snapshot.BuildWithOptions(entry, snapshot.BuildOptions{
		Evaluation: ledger.EvalOptions{SemanticsProfile: ledger.V3},
	})
	if built.Snapshot == nil {
		t.Fatalf("build failed: %+v", built.Diagnostics)
	}

	cfg, err := pricesource.ParseRouteConfig([]byte(`{
		"version": 2,
		"default_quote": "CNY",
		"max_age_days": 3,
		"routes": [
			{"pattern": "FUND_*", "source": "eastmoney"},
			{"pattern": "USD", "source": "ecb"},
			{"pattern": "AAPL", "source": "yahoo", "quote": "USD"}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}

	report, err := EvaluateStatus(built.Snapshot.Evaluation(), cfg, "2026-12-18", "", -1)
	if err != nil {
		t.Fatal(err)
	}
	if report.DefaultQuote != "CNY" || report.MaxAgeDays != 3 {
		t.Fatalf("report header=%+v", report)
	}
	byCommodity := make(map[string]CommodityStatus, len(report.Items))
	for _, item := range report.Items {
		byCommodity[item.Commodity] = item
	}
	if _, hasCNY := byCommodity["CNY"]; hasCNY {
		t.Fatalf("default quote currency CNY should be omitted")
	}
	if got := byCommodity["USD"]; got.Status != StatusOK || got.Source != "ecb" || got.AgeDays == nil || *got.AgeDays != 1 {
		t.Fatalf("USD=%+v", got)
	}
	if got := byCommodity["FUND_019305"]; got.Status != StatusStale || got.Source != "eastmoney" || got.AgeDays == nil || *got.AgeDays != 8 {
		t.Fatalf("FUND_019305=%+v", got)
	}
	if got := byCommodity["AAPL"]; got.Status != StatusOK || got.QuoteCurrency != "USD" || got.Source != "yahoo" || got.AgeDays == nil || *got.AgeDays != 0 {
		t.Fatalf("AAPL=%+v", got)
	}
	if got := byCommodity["AU9999"]; got.Status != StatusUnrouted || got.Source != "" {
		t.Fatalf("AU9999=%+v", got)
	}
}
