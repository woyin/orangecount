// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package pricebatch

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"orangecount/internal/ledger"
	"orangecount/internal/snapshot"
)

func evaluationFromText(t *testing.T, text string) ledger.Evaluation {
	t.Helper()
	path := filepath.Join(t.TempDir(), "main.bean")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	result := snapshot.BuildWithOptions(path, snapshot.BuildOptions{
		Evaluation: ledger.EvalOptions{SemanticsProfile: ledger.V3},
	})
	if result.Snapshot == nil || !result.Snapshot.Valid() {
		t.Fatalf("snapshot build failed: %v", result.Diagnostics)
	}
	return result.Snapshot.Evaluation()
}

func TestCommoditiesUsesRealSnapshotAsOfDate(t *testing.T) {
	evaluation := evaluationFromText(t, `option "operating_currency" "USD"

2000-01-01 open Assets:Cash USD,EUR
2000-01-01 open Assets:Broker SH,AAPL,BOND,ZERO
2000-01-01 open Assets:Zero ZERO,USD
2000-01-01 open Liabilities:Card USD
2000-01-01 open Equity:Opening USD,EUR,CHF
2000-01-01 open Income:Gains USD

2000-01-02 * "balances"
  Assets:Cash 100 USD
  Assets:Cash 50 EUR
  Assets:Broker 10 SH {5 USD}
  Assets:Broker 2 AAPL {7 CHF}
  Liabilities:Card -20 USD
  Equity:Opening -100 USD
  Equity:Opening -50 EUR
  Equity:Opening -50 USD
  Equity:Opening -14 CHF
  Equity:Opening 20 USD

2000-01-02 * "zero in"
  Assets:Zero 3 ZERO {1 USD}
  Equity:Opening -3 USD

2000-01-02 * "zero out"
  Assets:Zero -3 ZERO {1 USD}
  Equity:Opening 3 USD

2000-01-03 * "future sell"
  Assets:Broker -10 SH {5 USD} @ 6 USD
  Assets:Cash 60 USD
  Income:Gains -10 USD

2000-01-04 * "future buy"
  Assets:Broker 5 BOND {10 USD}
  Assets:Cash -50 USD
`)

	cases := []struct {
		date string
		want []string
	}{
		{date: "2000-01-01", want: []string{}},
		{date: "2000-01-02", want: []string{"AAPL", "EUR", "SH", "USD"}},
		{date: "2000-01-03", want: []string{"AAPL", "EUR", "USD"}},
		{date: "", want: []string{"AAPL", "BOND", "EUR", "USD"}},
	}
	for _, tc := range cases {
		if got := Commodities(evaluation, tc.date); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Commodities(%q) = %v, want %v", tc.date, got, tc.want)
		}
	}
}

func TestCommoditiesSupportsCustomAccountRoots(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []string
	}{
		{
			name: "renamed roots",
			text: `option "name_assets" "Aktiva"
option "name_liabilities" "Passiva"
option "name_equity" "Kapital"

2000-01-01 open Aktiva:Cash USD,EUR
2000-01-01 open Passiva:Loan USD
2000-01-01 open Kapital:Opening USD,EUR,GOLD
2000-01-01 open Kapital:Vault GOLD

2000-01-02 * "balances"
  Aktiva:Cash 10 USD
  Aktiva:Cash 5 EUR
  Passiva:Loan -3 USD
  Kapital:Opening -10 USD
  Kapital:Opening -5 EUR
  Kapital:Opening 3 USD
  Kapital:Vault 1 GOLD
  Kapital:Opening -1 GOLD
`,
			want: []string{"EUR", "USD"},
		},
		{
			name: "localized roots",
			text: `option "account_root_scheme" "cn"

2000-01-01 open 资产:现金 CNY,USD
2000-01-01 open 负债:卡 USD
2000-01-01 open 权益:期初 CNY,USD

2000-01-02 * "余额"
  资产:现金 100 CNY
  资产:现金 7 USD
  负债:卡 -2 USD
  权益:期初 -100 CNY
  权益:期初 -7 USD
  权益:期初 2 USD
`,
			want: []string{"CNY", "USD"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			evaluation := evaluationFromText(t, tc.text)
			if got := Commodities(evaluation, "2000-01-02"); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Commodities = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLatestReturnsLatestDirectQuoteAsOfDate(t *testing.T) {
	evaluation := evaluationFromText(t, `2000-01-01 open Assets:Cash USD

2000-01-01 price AAPL 100 USD
2000-01-05 price AAPL 110 USD
2000-01-05 price AAPL 111 USD
2000-01-10 price AAPL 120 USD
2000-01-05 price USD 0.9 EUR
`)

	cases := []struct {
		base, quote, date string
		wantAmount        string
		wantDate          string
		wantOK            bool
	}{
		{base: "AAPL", quote: "USD", date: "2000-01-04", wantAmount: "100", wantDate: "2000-01-01", wantOK: true},
		{base: "AAPL", quote: "USD", date: "2000-01-05", wantAmount: "111", wantDate: "2000-01-05", wantOK: true},
		{base: "AAPL", quote: "USD", date: "2000-01-06", wantAmount: "111", wantDate: "2000-01-05", wantOK: true},
		{base: "AAPL", quote: "USD", date: "1999-12-31", wantOK: false},
		{base: "AAPL", quote: "EUR", date: "2000-01-10", wantOK: false},
		{base: "USD", quote: "AAPL", date: "2000-01-10", wantOK: false},
		{base: "AAPL", quote: "USD", date: "", wantAmount: "120", wantDate: "2000-01-10", wantOK: true},
	}
	for _, tc := range cases {
		got, ok := Latest(evaluation, tc.base, tc.quote, tc.date)
		if ok != tc.wantOK {
			t.Errorf("Latest(%s,%s,%q) ok = %v, want %v", tc.base, tc.quote, tc.date, ok, tc.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if got.Amount.String() != tc.wantAmount || got.Date.Raw != tc.wantDate {
			t.Errorf("Latest(%s,%s,%q) = %s @ %s, want %s @ %s", tc.base, tc.quote, tc.date, got.Amount.String(), got.Date.Raw, tc.wantAmount, tc.wantDate)
		}
	}
}
