// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package query_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orangecount/internal/ledger"
	"orangecount/internal/query"
	"orangecount/internal/snapshot"
)

func scalarFixtureEvaluation(t *testing.T) ledger.Evaluation {
	t.Helper()
	source := `
option "title" "Scalar Test Ledger"
option "operating_currency" "USD"

2024-01-01 commodity USD
  name: "US Dollar"
  asset-class: "cash"

2024-01-01 open Assets:Bank:Checking USD, EUR
  owner: "alice"
2024-01-01 open Assets:Brokerage AAPL, USD
2024-01-01 open Expenses:Food:Coffee USD, EUR
2024-01-01 open Income:Salary USD
2024-01-01 open Assets:Old USD
2024-06-30 close Assets:Old

2024-01-05 price EUR 1.10 USD
2024-02-01 price EUR 1.20 USD
2024-02-01 price AAPL 150.00 USD

2024-01-15 * "Blue Bottle" "Morning latte" #trip #food ^inv-1
  receipt: "rcpt-42"
  Assets:Bank:Checking  -10.50 USD
    note: "card"
  Expenses:Food:Coffee   10.50 USD

2024-02-10 * "Euro Cafe" "Espresso" #travel
  Assets:Bank:Checking  -20.00 EUR
  Expenses:Food:Coffee   20.00 EUR

2024-02-15 * "Broker" "Buy Apple"
  Assets:Brokerage        2 AAPL {100.00 USD, 2024-02-15, "lot-a"}
  Assets:Bank:Checking  -200.00 USD
`
	dir := t.TempDir()
	path := filepath.Join(dir, "scalar.bean")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	res := snapshot.BuildWithOptions(path, snapshot.BuildOptions{
		Evaluation: ledger.EvalOptions{SemanticsProfile: ledger.V3},
	})
	if res.Err != nil || res.Snapshot == nil {
		t.Fatalf("build failed: %v, %v", res.Err, res.Diagnostics)
	}
	return res.Snapshot.Evaluation()
}

func TestScalarDateFunctions(t *testing.T) {
	eval := scalarFixtureEvaluation(t)
	cases := []struct {
		name     string
		expr     string
		wantType string
		wantVal  string
	}{
		{"yearmonth", "yearmonth(date)", "date", "2024-01-01"},
		{"quarter", "quarter(date)", "string", "2024-Q1"},
		{"weekday", "weekday(date)", "string", "Mon"},
		{"date_add", "date_add(date, 5)", "date", "2024-01-20"},
		{"date_diff", "date_diff(date, 2024-01-01)", "integer", "14"},
		{"date_part_year", "date_part('year', date)", "integer", "2024"},
		{"date_part_month", "date_part('month', date)", "integer", "1"},
		{"date_trunc_month", "date_trunc('month', date)", "date", "2024-01-01"},
		{"date_bin", "date_bin(interval('1 month'), date, 2024-01-01)", "date", "2024-01-01"},
		{"parse_date_iso", "parse_date('2024-03-15')", "date", "2024-03-15"},
		{"parse_date_fmt", "parse_date('15/03/2024', '%d/%m/%Y')", "date", "2024-03-15"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := query.EvaluateTyped("SELECT "+tc.expr+" WHERE date = 2024-01-15 LIMIT 1", eval)
			if err != nil {
				t.Fatalf("query failed: %v", err)
			}
			if len(res.Rows) != 1 || res.Columns[0].Type != tc.wantType {
				t.Fatalf("cols=%+v rows=%+v", res.Columns, res.Rows)
			}
			if got := res.Rows[0][0].Value; got != tc.wantVal {
				t.Fatalf("got %#v, want %q", got, tc.wantVal)
			}
		})
	}

	t.Run("today returns valid iso date", func(t *testing.T) {
		res, err := query.EvaluateTyped("SELECT today() LIMIT 1", eval)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := res.Rows[0][0].Value.(string)
		if !ok || len(got) != 10 || got[4] != '-' || got[7] != '-' {
			t.Fatalf("today()=%#v", res.Rows[0][0])
		}
	})

	t.Run("parse_date invalid returns null", func(t *testing.T) {
		res, err := query.EvaluateTyped("SELECT parse_date('not-a-date') LIMIT 1", eval)
		if err != nil {
			t.Fatal(err)
		}
		if res.Rows[0][0].Type != "null" || res.Rows[0][0].Value != nil {
			t.Fatalf("got %+v, want null", res.Rows[0][0])
		}
	})
}

func TestScalarStringAndAccountFunctions(t *testing.T) {
	eval := scalarFixtureEvaluation(t)
	cases := []struct {
		name    string
		expr    string
		wantVal any
	}{
		{"upper", "upper(narration)", "MORNING LATTE"},
		{"lower", "lower(narration)", "morning latte"},
		{"upper_empty", "upper('')", ""},
		{"substr", "substr(narration, 0, 7)", "Morning"},
		{"splitcomp", "splitcomp(account, ':', 1)", "Bank"},
		{"maxwidth", "maxwidth('Morning latte coffee', 12)", "Morning..."},
		{"grep", "grep('Bank:[A-Za-z]+', account)", "Bank:Checking"},
		{"grepn", "grepn('([A-Za-z]+):([A-Za-z]+)', account, 2)", "Bank"},
		{"subst_backref", `subst('([A-Za-z]+):([A-Za-z]+)', '\\2/\\1', 'Assets:Cash')`, "Cash/Assets"},
		{"repr_decimal", "repr(number)", "Decimal('-10.50')"},
		{"repr_string", "repr(currency)", "USD"},
		{"root_default", "root(account)", "Assets"},
		{"root_depth2", "root(account, 2)", "Assets:Bank"},
		{"parent", "parent(account)", "Assets:Bank"},
		{"leaf", "leaf(account)", "Checking"},
		{"account_sortkey", "account_sortkey(account)", "0-Assets:Bank:Checking"},
		{"has_account_true", "has_account('Expenses:Food')", true},
		{"has_account_false", "has_account('Income:Salary')", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := query.EvaluateTyped("SELECT "+tc.expr+" WHERE account = 'Assets:Bank:Checking' AND date = 2024-01-15 LIMIT 1", eval)
			if err != nil {
				t.Fatalf("query %s failed: %v", tc.expr, err)
			}
			if len(res.Rows) != 1 || res.Rows[0][0].Value != tc.wantVal {
				t.Fatalf("expr=%s got %#v, want %#v", tc.expr, res.Rows[0][0].Value, tc.wantVal)
			}
		})
	}
}

func TestScalarCollectionAndMetadataFunctions(t *testing.T) {
	eval := scalarFixtureEvaluation(t)

	t.Run("collection helpers", func(t *testing.T) {
		res, err := query.EvaluateTyped(
			"SELECT length(tags), joinstr(tags), findfirst('tr.*', tags), empty(tags), empty(balance), getitem(meta, 'note'), getitem(meta, 'missing', 'fallback') WHERE account = 'Assets:Bank:Checking' AND date = 2024-01-15 LIMIT 1",
			eval,
		)
		if err != nil {
			t.Fatal(err)
		}
		row := res.Rows[0]
		if row[0].Value != "2" {
			t.Errorf("length(tags)=%#v, want 2", row[0].Value)
		}
		if row[1].Value != "food,trip" && row[1].Value != "trip,food" {
			t.Errorf("joinstr(tags)=%#v", row[1].Value)
		}
		if row[2].Value != "trip" {
			t.Errorf("findfirst=%#v, want trip", row[2].Value)
		}
		if row[3].Value != false || row[4].Value != false {
			t.Errorf("empty flags=%#v, %#v", row[3].Value, row[4].Value)
		}
		if row[5].Value != "card" || row[6].Value != "fallback" {
			t.Errorf("getitem=%#v, %#v", row[5].Value, row[6].Value)
		}
	})

	t.Run("lifecycle and directive metadata", func(t *testing.T) {
		res, err := query.EvaluateTyped(
			"SELECT open_date('Assets:Bank:Checking'), close_date('Assets:Old'), close_date('Assets:Bank:Checking'), open_meta('Assets:Bank:Checking', 'owner'), commodity_meta('USD', 'name'), currency_meta('USD', 'asset-class') LIMIT 1",
			eval,
		)
		if err != nil {
			t.Fatal(err)
		}
		row := res.Rows[0]
		if row[0].Value != "2024-01-01" || row[1].Value != "2024-06-30" || row[2].Value != nil {
			t.Errorf("lifecycle dates=%#v, %#v, %#v", row[0].Value, row[1].Value, row[2].Value)
		}
		if row[3].Value != "alice" || row[4].Value != "US Dollar" || row[5].Value != "cash" {
			t.Errorf("directive meta=%#v, %#v, %#v", row[3].Value, row[4].Value, row[5].Value)
		}
	})

	t.Run("open_meta and commodity_meta dict forms", func(t *testing.T) {
		res, err := query.EvaluateTyped(
			"SELECT open_meta('Assets:Bank:Checking'), commodity_meta('USD'), open_meta('Assets:Missing'), commodity_meta('ZZZ') LIMIT 1",
			eval,
		)
		if err != nil {
			t.Fatal(err)
		}
		row := res.Rows[0]
		if row[0].Type != "dictionary" || row[1].Type != "dictionary" {
			t.Errorf("expected dictionaries, got %s, %s", row[0].Type, row[1].Type)
		}
		if row[2].Value != nil || row[3].Value != nil {
			t.Errorf("expected nil for missing open/commodity, got %#v, %#v", row[2].Value, row[3].Value)
		}
	})
}

func TestScalarNumericAndPositionFunctions(t *testing.T) {
	eval := scalarFixtureEvaluation(t)

	t.Run("round safediv neg possign", func(t *testing.T) {
		res, err := query.EvaluateTyped(
			"SELECT round(number), round(number, 1), safediv(number, 2), safediv(number, 0), neg(number), neg(1), neg(weight), neg(position), neg(balance), possign(number, account), possign(weight, account), possign(position, account), possign(balance, account) WHERE account = 'Assets:Bank:Checking' AND date = 2024-01-15 LIMIT 1",
			eval,
		)
		if err != nil {
			t.Fatal(err)
		}
		row := res.Rows[0]
		if got := row[0].Value.(query.PresentedDecimal).Exact; got != "-10" && got != "-11" {
			t.Errorf("round(number)=%s", got)
		}
		if got := row[1].Value.(query.PresentedDecimal).Exact; got != "-10.5" {
			t.Errorf("round(number, 1)=%s", got)
		}
		if got := row[2].Value.(query.PresentedDecimal).Exact; got != "-5.25" {
			t.Errorf("safediv(-10.5, 2)=%s", got)
		}
		if got := row[3].Value.(query.PresentedDecimal).Exact; got != "0" {
			t.Errorf("safediv(-10.5, 0)=%s", got)
		}
		if got := row[4].Value.(query.PresentedDecimal).Exact; got != "10.5" {
			t.Errorf("neg(-10.5)=%s", got)
		}
		if row[5].Value != "-1" {
			t.Errorf("neg(1)=%#v", row[5].Value)
		}
		if row[6].Type != "amount" || row[7].Type != "position" || row[8].Type != "inventory" {
			t.Errorf("neg compound types=%s,%s,%s", row[6].Type, row[7].Type, row[8].Type)
		}
		if got := row[9].Value.(query.PresentedDecimal).Exact; got != "-10.5" {
			t.Errorf("possign(-10.5, Assets)=%s", got)
		}
		if row[10].Type != "amount" || row[11].Type != "position" || row[12].Type != "inventory" {
			t.Errorf("possign compound types=%s,%s,%s", row[10].Type, row[11].Type, row[12].Type)
		}
	})

	t.Run("getprice convert value only filter_currency commodity", func(t *testing.T) {
		res, err := query.EvaluateTyped(
			"SELECT getprice('EUR', 'USD'), getprice('EUR', 'USD', 2024-01-10), getprice('ZZZ', 'USD'), convert(weight, 'USD'), convert(position, 'USD', 2024-01-10), convert(balance, 'USD'), value(position), value(position, 2024-02-01), value(balance), only('EUR', balance), filter_currency(balance, 'USD'), filter_currency(position, 'EUR'), filter_currency(position, 'USD'), commodity(weight) WHERE account = 'Assets:Bank:Checking' AND date = 2024-02-10 LIMIT 1",
			eval,
		)
		if err != nil {
			t.Fatal(err)
		}
		row := res.Rows[0]
		if got := row[0].Value.(query.PresentedDecimal).Exact; got != "1.2" {
			t.Errorf("getprice latest EUR/USD=%s, want 1.2", got)
		}
		if got := row[1].Value.(query.PresentedDecimal).Exact; got != "1.1" {
			t.Errorf("getprice 2024-01-10 EUR/USD=%s, want 1.1", got)
		}
		if row[2].Value != nil {
			t.Errorf("getprice missing=%#v, want nil", row[2].Value)
		}
		if row[3].Type != "amount" || row[4].Type != "amount" || row[5].Type != "inventory" {
			t.Errorf("convert types=%s,%s,%s", row[3].Type, row[4].Type, row[5].Type)
		}
		if row[6].Type != "amount" || row[7].Type != "amount" || row[8].Type != "inventory" {
			t.Errorf("value types=%s,%s,%s", row[6].Type, row[7].Type, row[8].Type)
		}
		if row[9].Type != "amount" {
			t.Errorf("only type=%s", row[9].Type)
		}
		if row[10].Type != "inventory" || row[11].Type != "position" || row[12].Type != "position" {
			t.Errorf("filter_currency types=%s,%s,%s", row[10].Type, row[11].Type, row[12].Type)
		}
		if row[13].Value != "EUR" {
			t.Errorf("commodity(weight)=%#v, want EUR", row[13].Value)
		}
	})
}

func TestScalarFunctionErrors(t *testing.T) {
	eval := scalarFixtureEvaluation(t)
	badQueries := []struct {
		name string
		bql  string
	}{
		{"today_arity", "SELECT today(1)"},
		{"yearmonth_type", "SELECT yearmonth(account)"},
		{"date_add_type", "SELECT date_add(account, 1)"},
		{"parse_date_arity", "SELECT parse_date()"},
		{"grep_arity", "SELECT grep('a')"},
		{"grepn_arity", "SELECT grepn('a', account)"},
		{"grepn_bad_group", "SELECT grepn('(a)', 'a', 5) LIMIT 1"},
		{"repr_arity", "SELECT repr()"},
		{"root_type", "SELECT root(1)"},
		{"has_account_type", "SELECT has_account(1)"},
		{"length_type", "SELECT length(1)"},
		{"joinstr_type", "SELECT joinstr(account)"},
		{"findfirst_type", "SELECT findfirst('a', account)"},
		{"empty_type", "SELECT empty(account)"},
		{"getitem_type", "SELECT getitem(account, 'k')"},
		{"open_meta_type", "SELECT open_meta(1)"},
		{"commodity_meta_type", "SELECT commodity_meta(1)"},
		{"round_type", "SELECT round(account)"},
		{"safediv_type", "SELECT safediv(account, 2)"},
		{"neg_type", "SELECT neg(account)"},
		{"possign_type", "SELECT possign(account, account)"},
		{"getprice_type", "SELECT getprice(1, 'USD')"},
		{"convert_arity", "SELECT convert(weight)"},
		{"value_arity", "SELECT value()"},
		{"only_missing_currency", "SELECT only('JPY', balance) LIMIT 1"},
		{"filter_currency_type", "SELECT filter_currency(account, 'USD')"},
		{"commodity_type", "SELECT commodity(account)"},
	}
	for _, tc := range badQueries {
		t.Run(tc.name, func(t *testing.T) {
			_, err := query.EvaluateTyped(tc.bql, eval)
			if err == nil {
				t.Fatalf("expected error for %q, got nil", tc.bql)
			}
			if strings.TrimSpace(err.Error()) == "" {
				t.Fatalf("empty error message for %q", tc.bql)
			}
		})
	}
}
