// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");

package query_test

import (
	"strings"
	"testing"

	"orangecount/internal/query"
)

func TestExpandBQLShorthandBalances(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "default",
			in:   "BALANCES",
			want: "SELECT account, sum(position) AS position FROM postings GROUP BY account ORDER BY account",
		},
		{
			name: "case whitespace semicolon",
			in:   "  balances ; ",
			want: "SELECT account, sum(position) AS position FROM postings GROUP BY account ORDER BY account",
		},
		{
			name: "at cost",
			in:   "BALANCES AT COST",
			want: "SELECT account, sum(cost(position)) AS position FROM postings GROUP BY account ORDER BY account",
		},
		{
			name: "at units",
			in:   "balances at units;",
			want: "SELECT account, sum(units(position)) AS position FROM postings GROUP BY account ORDER BY account",
		},
		{
			name: "at value",
			in:   "Balances AT VALUE",
			want: "SELECT account, sum(value(position)) AS position FROM postings GROUP BY account ORDER BY account",
		},
		{
			name: "where",
			in:   "BALANCES WHERE account ~ 'Expenses'",
			want: "SELECT account, sum(position) AS position FROM postings WHERE account ~ 'Expenses' GROUP BY account ORDER BY account",
		},
		{
			name: "at cost where",
			in:   "BALANCES AT COST WHERE number > 0;",
			want: "SELECT account, sum(cost(position)) AS position FROM postings WHERE number > 0 GROUP BY account ORDER BY account",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, expanded, err := query.ExpandBQLShorthand(tc.in)
			if err != nil || !expanded {
				t.Fatalf("expanded=%v err=%v", expanded, err)
			}
			if got != tc.want {
				t.Fatalf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestExpandBQLShorthandJournal(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "default",
			in:   "JOURNAL",
			want: "SELECT date, flag, payee, narration, position, balance FROM postings ORDER BY date",
		},
		{
			name: "single quote pattern",
			in:   "JOURNAL 'Expenses:'",
			want: "SELECT date, flag, payee, narration, position, balance FROM postings WHERE account ~ 'Expenses:' ORDER BY date",
		},
		{
			name: "double quote pattern at units",
			in:   "journal \"Assets:Cash\" AT UNITS;",
			want: "SELECT date, flag, payee, narration, units(position), balance FROM postings WHERE account ~ 'Assets:Cash' ORDER BY date",
		},
		{
			name: "at cost and where",
			in:   "JOURNAL AT COST WHERE number > 0",
			want: "SELECT date, flag, payee, narration, cost(position), balance FROM postings WHERE number > 0 ORDER BY date",
		},
		{
			name: "pattern and where",
			in:   "JOURNAL 'Expenses' AT VALUE WHERE number > 0",
			want: "SELECT date, flag, payee, narration, value(position), balance FROM postings WHERE account ~ 'Expenses' AND number > 0 ORDER BY date",
		},
		{
			name: "pattern and or condition is parenthesized",
			in:   "JOURNAL 'Expenses' WHERE number > 0 OR number < -1",
			want: "SELECT date, flag, payee, narration, position, balance FROM postings WHERE account ~ 'Expenses' AND (number > 0 OR number < -1) ORDER BY date",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, expanded, err := query.ExpandBQLShorthand(tc.in)
			if err != nil || !expanded {
				t.Fatalf("expanded=%v err=%v", expanded, err)
			}
			if got != tc.want {
				t.Fatalf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestExpandBQLShorthandLeavesOtherQueriesUnchanged(t *testing.T) {
	for _, text := range []string{
		"SELECT account, sum(number) AS total GROUP BY account",
		"  SELECT account FROM postings;",
		"BALANCESX",
		"JOURNALISM",
		"",
	} {
		got, expanded, err := query.ExpandBQLShorthand(text)
		if err != nil || expanded || got != text {
			t.Fatalf("text=%q got=%q expanded=%v err=%v", text, got, expanded, err)
		}
	}
}

func TestExpandBQLShorthandRejectsMalformedInput(t *testing.T) {
	for _, text := range []string{
		"BALANCES AT",
		"BALANCES AT BOGUS",
		"BALANCES AT COST AT UNITS",
		"BALANCES WHERE",
		"BALANCES extra",
		"JOURNAL 'unterminated",
		"JOURNAL AT",
		"JOURNAL AT PRICE",
		"JOURNAL WHERE",
		"JOURNAL trailing",
	} {
		if _, expanded, err := query.ExpandBQLShorthand(text); err == nil || expanded {
			t.Fatalf("text=%q expanded=%v err=%v", text, expanded, err)
		}
	}
}

func TestExpandBQLShorthandEvaluatesAgainstLedger(t *testing.T) {
	evaluation := typedEvaluation(t)

	expanded, ok, err := query.ExpandBQLShorthand("BALANCES")
	if err != nil || !ok {
		t.Fatalf("expanded=%v err=%v", ok, err)
	}
	result, err := query.EvaluateTyped(expanded, evaluation)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Columns) != 2 || result.Columns[0].Name != "account" || result.Columns[1].Name != "position" {
		t.Fatalf("columns=%+v", result.Columns)
	}
	if len(result.Rows) != 2 || result.Rows[0][0].Value != "Assets:Cash" || result.Rows[1][0].Value != "Expenses:Food" {
		t.Fatalf("rows=%+v", result.Rows)
	}
	for _, row := range result.Rows {
		if row[1].Type == "null" || row[1].Value == nil {
			t.Fatalf("missing position value: %+v", row)
		}
	}

	for _, shorthand := range []string{
		"BALANCES AT COST",
		"BALANCES AT UNITS",
		"BALANCES AT VALUE WHERE account ~ 'Expenses'",
	} {
		expanded, ok, err := query.ExpandBQLShorthand(shorthand)
		if err != nil || !ok {
			t.Fatalf("%q expanded=%v err=%v", shorthand, ok, err)
		}
		if _, err := query.EvaluateTyped(expanded, evaluation); err != nil {
			t.Fatalf("%q failed: %v", shorthand, err)
		}
	}

	expanded, ok, err = query.ExpandBQLShorthand("JOURNAL 'Expenses' AT UNITS WHERE number > 0")
	if err != nil || !ok {
		t.Fatalf("expanded=%v err=%v", ok, err)
	}
	journal, err := query.EvaluateTyped(expanded, evaluation)
	if err != nil {
		t.Fatal(err)
	}
	wantColumns := []string{"date", "flag", "payee", "narration", "units(position)", "balance"}
	if len(journal.Columns) != len(wantColumns) {
		t.Fatalf("columns=%+v", journal.Columns)
	}
	for i, name := range wantColumns {
		if journal.Columns[i].Name != name {
			t.Fatalf("column %d = %q, want %q", i, journal.Columns[i].Name, name)
		}
	}
	if len(journal.Rows) != 1 {
		t.Fatalf("rows=%+v", journal.Rows)
	}
	row := journal.Rows[0]
	if row[0].Value != "2000-01-02" || row[1].Value != "*" || row[2].Type != "null" || row[3].Value != "public test" {
		t.Fatalf("row=%+v", row)
	}
	if !strings.Contains(expanded, "account ~ 'Expenses' AND number > 0") {
		t.Fatalf("unexpected expansion: %s", expanded)
	}
}
