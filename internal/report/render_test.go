// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package report

import (
	"bytes"
	"testing"

	"orangecount/internal/ledger"
	"orangecount/internal/query"
)

func TestCellTextKeepsExactDecimals(t *testing.T) {
	terminating, err := ledger.ParseDecimal("12.50")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		value any
		want  string
	}{
		{name: "nil", value: nil, want: ""},
		{name: "terminating", value: terminating, want: "12.5"},
		{name: "non-terminating", value: exactOneThird(), want: "1/3"},
		{name: "bool", value: true, want: "true"},
		{name: "date", value: ledger.Date{Raw: "2026-01-02"}, want: "2026-01-02"},
		{name: "string list", value: []string{"a", "b"}, want: "a,b"},
		{name: "directive kind", value: ledger.KindOpen, want: "open"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CellText(tc.value); got != tc.want {
				t.Fatalf("CellText(%#v)=%q want=%q", tc.value, got, tc.want)
			}
		})
	}
}

func TestTableWriteCSVMatchesQueryResultAndKeepsExactDecimals(t *testing.T) {
	result := query.Result{
		Columns: []string{"acct", "bal"},
		Rows: []query.Row{
			{"acct": "Cash", "bal": exactOneThird()},
			{"acct": "Equity", "bal": ledger.Zero()},
		},
	}
	table := TableFromQueryResult(result)
	table.Fields[0].Label = "Account"
	var fromTable bytes.Buffer
	if err := table.WriteCSV(&fromTable); err != nil {
		t.Fatal(err)
	}
	var fromQuery bytes.Buffer
	if err := result.WriteCSV(&fromQuery); err != nil {
		t.Fatal(err)
	}
	if fromTable.String() != fromQuery.String() {
		t.Fatalf("table CSV=%q query CSV=%q", fromTable.String(), fromQuery.String())
	}
	want := "acct,bal\nCash,1/3\nEquity,0\n"
	if fromTable.String() != want {
		t.Fatalf("CSV=%q want=%q", fromTable.String(), want)
	}
	var again bytes.Buffer
	if err := table.WriteCSV(&again); err != nil {
		t.Fatal(err)
	}
	if fromTable.String() != again.String() {
		t.Fatalf("CSV is not deterministic: %q != %q", fromTable.String(), again.String())
	}
}

func TestTableWriteTextIsDeterministicAndExact(t *testing.T) {
	table := Table{
		Fields: []Field{
			{Name: "acct", Label: "Account", Kind: KindString},
			{Name: "bal", Kind: KindDecimal},
		},
		Rows: [][]any{
			{"Cash", exactOneThird()},
			{"Equity", ledger.Zero()},
		},
	}
	var first bytes.Buffer
	if err := table.WriteText(&first); err != nil {
		t.Fatal(err)
	}
	want := "Account  bal\nCash     1/3\nEquity   0\n"
	if first.String() != want {
		t.Fatalf("text=%q want=%q", first.String(), want)
	}
	var second bytes.Buffer
	if err := table.WriteText(&second); err != nil {
		t.Fatal(err)
	}
	if first.String() != second.String() {
		t.Fatalf("text is not deterministic: %q != %q", first.String(), second.String())
	}
}

func TestTableWritersRejectMalformedRows(t *testing.T) {
	table := Table{Fields: []Field{{Name: "a"}}, Rows: [][]any{{1, 2}}}
	var csvBuffer, textBuffer bytes.Buffer
	if err := table.WriteCSV(&csvBuffer); err == nil {
		t.Fatal("CSV accepted malformed row")
	}
	if err := table.WriteText(&textBuffer); err == nil {
		t.Fatal("text accepted malformed row")
	}
}
