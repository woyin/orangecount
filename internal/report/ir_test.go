// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package report

import (
	"math/big"
	"testing"

	"orangecount/internal/ledger"
)

func exactOneThird() ledger.Decimal {
	return ledger.NewDecimal(new(big.Rat).SetFrac64(1, 3))
}

func TestTableValidate(t *testing.T) {
	valid := Table{
		Fields: []Field{{Name: "account", Kind: KindString}, {Name: "balance", Kind: KindDecimal}},
		Rows:   [][]any{{"Assets:Cash", ledger.Zero()}},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid table rejected: %v", err)
	}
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
			if err := tc.table.Validate(); err == nil {
				t.Fatalf("malformed table accepted: %+v", tc.table)
			}
		})
	}
}

func TestReportValidate(t *testing.T) {
	validTable := Table{Fields: []Field{{Name: "account"}}, Rows: [][]any{{"Assets:Cash"}}}
	if err := (Report{ID: "accounts", Tables: []Table{validTable}}).Validate(); err != nil {
		t.Fatalf("valid report rejected: %v", err)
	}
	if err := (Report{ID: "accounts"}).Validate(); err != nil {
		t.Fatalf("table-less report rejected: %v", err)
	}
	if err := (Report{Tables: []Table{validTable}}).Validate(); err == nil {
		t.Fatal("report without ID accepted")
	}
	if err := (Report{ID: "   "}).Validate(); err == nil {
		t.Fatal("whitespace report ID accepted")
	}
	invalidTable := Table{Fields: []Field{{Name: "account"}}, Rows: [][]any{{"Assets", "extra"}}}
	if err := (Report{ID: "accounts", Tables: []Table{invalidTable}}).Validate(); err == nil {
		t.Fatal("report with invalid table accepted")
	}
}
