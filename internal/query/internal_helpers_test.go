// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package query

import (
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"orangecount/internal/ledger"
)

func mustTestDecimal(t *testing.T, s string) ledger.Decimal {
	t.Helper()
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		t.Fatalf("bad decimal %q", s)
	}
	return ledger.NewDecimal(r)
}

func TestCoercionHelpers(t *testing.T) {
	t.Run("metadataDecimal MarshalJSON", func(t *testing.T) {
		val := metadataDecimal{Value: mustTestDecimal(t, "12.50"), Text: "12.50"}
		data, err := json.Marshal(val)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != `"12.5"` {
			t.Fatalf("got %s, want %q", data, "12.5")
		}
	})

	t.Run("compoundPositionText and amountText", func(t *testing.T) {
		date := "2024-01-15"
		label := "lot-1"
		pos := positionValue{
			Units: amountValue{Number: mustTestDecimal(t, "10"), Currency: "AAPL", Text: "10"},
			Cost: &costValue{
				Number:   mustTestDecimal(t, "150.25"),
				Currency: "USD",
				Text:     "150.25",
				Date:     &date,
				Label:    &label,
			},
		}
		if got := compoundPositionText(pos); got != `10 AAPL {150.25 USD, 2024-01-15, "lot-1"}` {
			t.Fatalf("compoundPositionText=%q", got)
		}
		bare := amountValue{Number: mustTestDecimal(t, "5.5"), Currency: "EUR"}
		if got := amountText(bare); got != "5.5 EUR" {
			t.Fatalf("amountText=%q", got)
		}
	})

	t.Run("normalizeNumericDigits", func(t *testing.T) {
		cases := []struct {
			in   string
			want string
		}{
			{"1_234.50", "1234.50"},
			{"١٢٣.٤٥", "123.45"},
			{"４５６.７", "456.7"},
			{"-0.25", "-0.25"},
		}
		for _, tc := range cases {
			if got := normalizeDecimalInput(tc.in); got != tc.want {
				t.Errorf("normalizeDecimalInput(%q)=%q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("unwrapMetadataNumber", func(t *testing.T) {
		d := mustTestDecimal(t, "42")
		if got := unwrapMetadataNumber(metadataDecimal{Value: d, Text: "42"}); got != d {
			t.Fatalf("metadataDecimal unwrap=%v", got)
		}
		if got := unwrapMetadataNumber(metadataInteger{Value: d}); got != d {
			t.Fatalf("metadataInteger unwrap=%v", got)
		}
		amt := amountValue{Number: d, Currency: "USD"}
		if got := unwrapMetadataNumber(metadataAmount{Value: amt}); got != amt {
			t.Fatalf("metadataAmount unwrap=%v", got)
		}
		if got := unwrapMetadataNumber("plain"); got != "plain" {
			t.Fatalf("plain unwrap=%v", got)
		}
	})

	t.Run("typedTruth", func(t *testing.T) {
		cases := []struct {
			name    string
			val     any
			want    bool
			wantErr bool
		}{
			{"nonzero amount", amountValue{Number: mustTestDecimal(t, "1"), Currency: "USD"}, true, false},
			{"zero amount", amountValue{Number: ledger.Zero(), Currency: "USD"}, false, false},
			{"nonempty set", stringSet{"a"}, true, false},
			{"empty set", stringSet{}, false, false},
			{"nonempty dict", dictionaryValue{"k": "v"}, true, false},
			{"empty dict", dictionaryValue{}, false, false},
			{"nonempty list", listValue{1}, true, false},
			{"empty list", listValue{}, false, false},
			{"inventory error", inventoryValue{}, false, true},
			{"bool true", true, true, false},
			{"empty string", "", false, false},
		}
		for _, tc := range cases {
			got, err := typedTruth(tc.val)
			if tc.wantErr {
				if err == nil {
					t.Errorf("%s: expected error", tc.name)
				}
				continue
			}
			if err != nil || got != tc.want {
				t.Errorf("%s: got (%v, %v), want (%v, nil)", tc.name, got, err, tc.want)
			}
		}
	})
}

func TestCollectionsHelpers(t *testing.T) {
	t.Run("stringSet MarshalJSON deduplicates and sorts", func(t *testing.T) {
		set := stringSet{"b", "a", "b", "c", "a"}
		data, err := json.Marshal(set)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != `["a","b","c"]` {
			t.Fatalf("got %s", data)
		}
	})

	t.Run("collectionCell errors and valid shapes", func(t *testing.T) {
		if _, err := collectionCell("dictionary", nil, 0, nil); err == nil {
			t.Fatal("expected error for nil dictionary")
		}
		if _, err := collectionCell("open", recordValue{kind: "close", fields: dictionaryValue{}}, 0, nil); err == nil {
			t.Fatal("expected error for mismatched record kind")
		}
		if _, err := collectionCell("set<string>", 123, 0, nil); err == nil {
			t.Fatal("expected error for invalid set<string>")
		}
		if _, err := collectionCell("list", "not-a-list", 0, nil); err == nil {
			t.Fatal("expected error for invalid list")
		}
		if _, err := collectionCell("unknown", nil, 0, nil); err == nil {
			t.Fatal("expected error for unknown collection kind")
		}
		cell, err := collectionCell("list", listValue{"x", true}, 0, nil)
		if err != nil || cell.Type != "list" {
			t.Fatalf("list cell=(%+v, %v)", cell, err)
		}
		setCell, err := collectionCell("set<string>", stringSet{"z", "a", "z"}, 0, nil)
		if err != nil || setCell.Type != "set<string>" {
			t.Fatalf("set cell=(%+v, %v)", setCell, err)
		}
		listAsSet, err := collectionCell("set<string>", listValue{"k"}, 0, nil)
		if err != nil || listAsSet.Type != "list" {
			t.Fatalf("listAsSet=(%+v, %v)", listAsSet, err)
		}
	})

	t.Run("metadataCollection all kinds", func(t *testing.T) {
		num := ledger.Number{Raw: "12.50", Rat: big.NewRat(25, 2)}
		d := ledger.Date{Raw: "2024-03-01", Year: 2024, Month: 3, Day: 1}
		cases := []struct {
			name    string
			val     ledger.Value
			wantErr bool
		}{
			{"null", ledger.Value{Kind: ledger.ValueNull}, false},
			{"string", ledger.Value{Kind: ledger.ValueString, String: "hi"}, false},
			{"account", ledger.Value{Kind: ledger.ValueAccount, String: "Assets:Cash"}, false},
			{"currency", ledger.Value{Kind: ledger.ValueCurrency, String: "USD"}, false},
			{"tag", ledger.Value{Kind: ledger.ValueTag, String: "trip"}, false},
			{"link", ledger.Value{Kind: ledger.ValueLink, String: "inv-1"}, false},
			{"bool", ledger.Value{Kind: ledger.ValueBool, Bool: true}, false},
			{"date", ledger.Value{Kind: ledger.ValueDate, Date: d}, false},
			{"number", ledger.Value{Kind: ledger.ValueNumber, Number: num}, false},
			{"amount", ledger.Value{Kind: ledger.ValueAmount, Amount: ledger.Amount{Number: num, Currency: "USD"}}, false},
			{"list", ledger.Value{Kind: ledger.ValueList, List: []ledger.Value{{Kind: ledger.ValueString, String: "a"}}}, false},
			{"map", ledger.Value{Kind: ledger.ValueMap, Map: []ledger.Metadata{{Key: "k", Value: ledger.Value{Kind: ledger.ValueBool, Bool: false}}}}, false},
			{"unknown", ledger.Value{Kind: ledger.ValueKind("weird")}, true},
		}
		for _, tc := range cases {
			got, err := metadataCollection(tc.val)
			if tc.wantErr {
				if err == nil {
					t.Errorf("%s: expected error", tc.name)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s: unexpected error %v", tc.name, err)
			}
			if tc.val.Kind == ledger.ValueNull && got != nil {
				t.Errorf("null kind got %v", got)
			}
		}
	})

	t.Run("ValidRecord", func(t *testing.T) {
		validClose := PresentedDictionary{
			"meta":    Cell{Type: "dictionary", Value: PresentedDictionary{}},
			"date":    Cell{Type: "date", Value: "2024-12-31"},
			"account": Cell{Type: "string", Value: "Assets:Old"},
		}
		if !ValidRecord("close", validClose) {
			t.Fatal("expected valid close record")
		}
		if ValidRecord("unknown", validClose) {
			t.Fatal("expected unknown kind to be invalid")
		}
		missingField := PresentedDictionary{
			"meta": Cell{Type: "dictionary", Value: PresentedDictionary{}},
			"date": Cell{Type: "date", Value: "2024-12-31"},
		}
		if ValidRecord("close", missingField) {
			t.Fatal("expected missing field to be invalid")
		}
		nullNonNullable := PresentedDictionary{
			"meta":    Cell{Type: "dictionary", Value: PresentedDictionary{}},
			"date":    Cell{Type: "null", Value: nil},
			"account": Cell{Type: "string", Value: "Assets:Old"},
		}
		if ValidRecord("close", nullNonNullable) {
			t.Fatal("expected null in non-nullable date to be invalid")
		}
		validOpenWithNulls := PresentedDictionary{
			"meta":       Cell{Type: "dictionary", Value: PresentedDictionary{}},
			"date":       Cell{Type: "date", Value: "2024-01-01"},
			"account":    Cell{Type: "string", Value: "Assets:Cash"},
			"currencies": Cell{Type: "null", Value: nil},
			"booking":    Cell{Type: "null", Value: nil},
		}
		if !ValidRecord("open", validOpenWithNulls) {
			t.Fatal("expected open with nullable currencies/booking to be valid")
		}
	})
}

func TestDirectiveReprHelpers(t *testing.T) {
	t.Run("pyReprString quoting and escapes", func(t *testing.T) {
		cases := []struct {
			in   string
			want string
		}{
			{`plain`, `'plain'`},
			{`it's`, `'it\'s'`},
			{`both ' and "`, `'both \' and "'`},
			{"a\\b\nc\td\re", `'a\\b\nc\td\re'`},
		}
		for _, tc := range cases {
			if got := pyReprString(tc.in); got != tc.want {
				t.Errorf("pyReprString(%q)=%q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("pyMetadataValue all kinds", func(t *testing.T) {
		num := ledger.Number{Raw: "3.50", Rat: big.NewRat(7, 2)}
		d := ledger.Date{Raw: "2024-02-05", Year: 2024, Month: 2, Day: 5}
		cases := []struct {
			val  ledger.Value
			want string
		}{
			{ledger.Value{Kind: ledger.ValueString, String: "abc"}, `'abc'`},
			{ledger.Value{Kind: ledger.ValueNumber, Number: num}, `Decimal('3.50')`},
			{ledger.Value{Kind: ledger.ValueBool, Bool: true}, `True`},
			{ledger.Value{Kind: ledger.ValueBool, Bool: false}, `False`},
			{ledger.Value{Kind: ledger.ValueDate, Date: d}, `datetime.date(2024, 2, 5)`},
			{ledger.Value{Kind: ledger.ValueAmount, Amount: ledger.Amount{Number: num, Currency: "USD"}}, `3.50 USD`},
			{ledger.Value{Kind: ledger.ValueNull}, `None`},
			{ledger.Value{Kind: ledger.ValueList, List: []ledger.Value{{Kind: ledger.ValueBool, Bool: true}, {Kind: ledger.ValueNull}}}, `[True, None]`},
			{ledger.Value{Kind: ledger.ValueMap, Map: []ledger.Metadata{{Key: "k", Value: ledger.Value{Kind: ledger.ValueString, String: "v"}}}}, `{'k': 'v'}`},
			{ledger.Value{Kind: ledger.ValueKind("raw"), Raw: "fallback"}, `'fallback'`},
		}
		for _, tc := range cases {
			if got := pyMetadataValue(tc.val, ""); got != tc.want {
				t.Errorf("pyMetadataValue(%s)=%q, want %q", tc.val.Kind, got, tc.want)
			}
		}
	})

	t.Run("pyCost components", func(t *testing.T) {
		d := ledger.Date{Raw: "2024-01-15", Year: 2024, Month: 1, Day: 15}
		cost := &ledger.CostSpec{
			Total: true,
			Components: []ledger.Value{
				{Kind: ledger.ValueNumber, Number: ledger.Number{Raw: "100.00"}},
				{Kind: ledger.ValueCurrency, String: "USD"},
				{Kind: ledger.ValueDate, Date: d},
				{Kind: ledger.ValueString, String: "lot-a"},
			},
		}
		got := pyCost(cost)
		want := `Cost(number=Decimal('100.00'), currency='USD', date=datetime.date(2024, 1, 15), label='lot-a')`
		if got != want {
			t.Fatalf("pyCost=%q, want %q", got, want)
		}
	})

	t.Run("pyCustomValue and pyCustomDtype", func(t *testing.T) {
		d := ledger.Date{Raw: "2024-06-01", Year: 2024, Month: 6, Day: 1}
		num := ledger.Number{Raw: "9.99", Rat: big.NewRat(999, 100)}
		cases := []struct {
			val       ledger.Value
			wantDtype string
		}{
			{ledger.Value{Kind: ledger.ValueString, String: "x"}, `'str'`},
			{ledger.Value{Kind: ledger.ValueNumber, Number: num}, `'decimal.Decimal'`},
			{ledger.Value{Kind: ledger.ValueBool, Bool: true}, `'bool'`},
			{ledger.Value{Kind: ledger.ValueDate, Date: d}, `'datetime.date'`},
			{ledger.Value{Kind: ledger.ValueAmount, Amount: ledger.Amount{Number: num, Currency: "USD"}}, `'beancount.core.amount.Amount'`},
			{ledger.Value{Kind: ledger.ValueNull}, `'str'`},
		}
		for _, tc := range cases {
			got := pyCustomValue(tc.val)
			if !strings.Contains(got, "dtype=<class "+tc.wantDtype+">") {
				t.Errorf("pyCustomValue(%s)=%q, want dtype %s", tc.val.Kind, got, tc.wantDtype)
			}
		}
	})
}
