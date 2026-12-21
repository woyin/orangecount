// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package report

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"orangecount/internal/ledger"
	"orangecount/internal/query"
)

func TestTableFromQueryResultPreservesExactValuesAndOrder(t *testing.T) {
	terminating, err := ledger.ParseDecimal("12.50")
	if err != nil {
		t.Fatal(err)
	}
	nonTerminating := exactOneThird()
	result := query.Result{
		Columns: []string{"account", "balance", "count", "active", "date"},
		Rows: []query.Row{
			{"account": "Assets:Cash", "balance": terminating, "count": 2, "active": true, "date": ledger.Date{Raw: "2026-01-02"}},
			{"account": "Equity:Opening", "balance": nonTerminating, "count": nil, "active": false},
		},
	}
	table := TableFromQueryResult(result)
	wantKinds := []FieldKind{KindString, KindDecimal, KindInteger, KindBool, KindDate}
	if len(table.Fields) != len(wantKinds) {
		t.Fatalf("fields=%+v", table.Fields)
	}
	for index, want := range wantKinds {
		if table.Fields[index].Name != result.Columns[index] || table.Fields[index].Kind != want {
			t.Fatalf("field %d=%+v want kind=%s", index, table.Fields[index], want)
		}
	}
	if !table.Fields[2].Nullable || !table.Fields[4].Nullable {
		t.Fatalf("nullable fields=%+v", table.Fields)
	}
	if table.Fields[0].Nullable || table.Fields[1].Nullable {
		t.Fatalf("present fields marked nullable=%+v", table.Fields)
	}
	balance, ok := table.Rows[1][1].(ledger.Decimal)
	if !ok || balance.String() != "1/3" || !balance.Equal(nonTerminating) {
		t.Fatalf("non-terminating balance=%#v", table.Rows[1][1])
	}
	if original, ok := result.Rows[1]["balance"].(ledger.Decimal); !ok || !original.Equal(nonTerminating) {
		t.Fatalf("query result mutated=%#v", result.Rows[1]["balance"])
	}
	second := TableFromQueryResult(result)
	if !reflect.DeepEqual(table, second) {
		t.Fatalf("adapter is not deterministic: %#v != %#v", table, second)
	}
	encoded, err := json.Marshal(table)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"1/3"`) {
		t.Fatalf("exact fraction missing from JSON: %s", encoded)
	}
	encodedAgain, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != string(encodedAgain) {
		t.Fatalf("JSON is not deterministic: %s != %s", encoded, encodedAgain)
	}
}

func TestTableFromQueryResultMarksMixedColumnsAny(t *testing.T) {
	result := query.Result{
		Columns: []string{"mixed", "absent"},
		Rows: []query.Row{
			{"mixed": "text"},
			{"mixed": 3},
		},
	}
	table := TableFromQueryResult(result)
	if table.Fields[0].Kind != KindAny || table.Fields[1].Kind != KindAny {
		t.Fatalf("fields=%+v", table.Fields)
	}
	if table.Fields[0].Nullable {
		t.Fatalf("mixed present column marked nullable: %+v", table.Fields)
	}
	if !table.Fields[1].Nullable {
		t.Fatalf("missing cells should mark column nullable: %+v", table.Fields)
	}
}

func TestQueryResultFromTableRoundTripsExactValues(t *testing.T) {
	result := query.Result{
		Columns: []string{"account", "balance"},
		Rows: []query.Row{
			{"account": "Assets:Cash", "balance": exactOneThird()},
			{"account": "Expenses:Food", "balance": ledger.Zero()},
		},
	}
	table := TableFromQueryResult(result)
	roundTrip, err := QueryResultFromTable(table)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(roundTrip, result) {
		t.Fatalf("round trip=%#v want=%#v", roundTrip, result)
	}
	if balance, ok := roundTrip.Rows[0]["balance"].(ledger.Decimal); !ok || balance.String() != "1/3" {
		t.Fatalf("round trip balance=%#v", roundTrip.Rows[0]["balance"])
	}
	again, err := QueryResultFromTable(table)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(roundTrip, again) {
		t.Fatalf("reverse adapter is not deterministic: %#v != %#v", roundTrip, again)
	}
}

func TestQueryResultFromReportRequiresOneTableAndPreservesValues(t *testing.T) {
	result := query.Result{
		Columns: []string{"account", "balance"},
		Rows: []query.Row{
			{"account": "Assets:Cash", "balance": exactOneThird()},
		},
	}
	report := Report{ID: "accounts", Tables: []Table{TableFromQueryResult(result)}}
	converted, err := QueryResultFromReport(report)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(converted, result) {
		t.Fatalf("converted=%#v want=%#v", converted, result)
	}
	for _, value := range []Report{{ID: "empty"}, {ID: "two", Tables: []Table{TableFromQueryResult(result), TableFromQueryResult(result)}}} {
		if _, err := QueryResultFromReport(value); err == nil || !strings.Contains(err.Error(), "want 1") {
			t.Fatalf("Report(%s) error=%v", value.ID, err)
		}
	}
}

func TestQueryResultFromTableRejectsMalformedTables(t *testing.T) {
	cases := []struct {
		name  string
		table Table
	}{
		{name: "empty field name", table: Table{Fields: []Field{{Name: ""}}}},
		{name: "duplicate field name", table: Table{Fields: []Field{{Name: "a"}, {Name: "a"}}}},
		{name: "row width", table: Table{Fields: []Field{{Name: "a"}}, Rows: [][]any{{1, 2}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := QueryResultFromTable(tc.table); err == nil {
				t.Fatalf("malformed table converted: %+v", tc.table)
			}
		})
	}
}
