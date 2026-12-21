// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package report

import (
	"fmt"

	"orangecount/internal/ledger"
	"orangecount/internal/query"
)

// TableFromQueryResult adapts the existing query.Result shape into the native
// Report IR. Column order becomes field order, values are copied without
// coercion (ledger.Decimal stays exact), and field kinds and nullability are
// inferred deterministically from the materialized rows.
func TableFromQueryResult(result query.Result) Table {
	table := Table{
		Fields: make([]Field, len(result.Columns)),
		Rows:   make([][]any, len(result.Rows)),
	}
	for columnIndex, name := range result.Columns {
		kind := KindAny
		known := false
		mixed := false
		nullable := false
		for _, row := range result.Rows {
			value, present := row[name]
			if !present || value == nil {
				nullable = true
				continue
			}
			inferred := inferFieldKind(value)
			if !known {
				kind, known = inferred, true
				continue
			}
			if kind != inferred {
				mixed = true
			}
		}
		if mixed {
			kind = KindAny
		}
		table.Fields[columnIndex] = Field{Name: name, Kind: kind, Nullable: nullable}
	}
	for rowIndex, row := range result.Rows {
		cells := make([]any, len(result.Columns))
		for columnIndex, name := range result.Columns {
			cells[columnIndex] = row[name]
		}
		table.Rows[rowIndex] = cells
	}
	return table
}

func inferFieldKind(value any) FieldKind {
	switch value.(type) {
	case ledger.Decimal:
		return KindDecimal
	case string, ledger.DirectiveKind:
		return KindString
	case int, int64:
		return KindInteger
	case bool:
		return KindBool
	case ledger.Date:
		return KindDate
	case []string, []ledger.Decimal:
		return KindList
	default:
		return KindAny
	}
}

// QueryResultFromReport adapts one single-table provider report back to the
// legacy query.Result shape consumed by the web report API and Fava adapter.
// Every core provider returns exactly one table; any other shape is rejected so
// a provider contract change cannot silently drop tables at the compatibility
// boundary.
func QueryResultFromReport(value Report) (query.Result, error) {
	if len(value.Tables) != 1 {
		return query.Result{}, fmt.Errorf("report %q has %d tables, want 1", value.ID, len(value.Tables))
	}
	return QueryResultFromTable(value.Tables[0])
}

// QueryResultFromTable adapts a Table back to the existing query.Result shape
// so new providers can feed unchanged export and presentation paths. The table
// must have unique non-empty field names and uniformly sized rows.
func QueryResultFromTable(table Table) (query.Result, error) {
	if err := table.Validate(); err != nil {
		return query.Result{}, err
	}
	result := query.Result{
		Columns: make([]string, len(table.Fields)),
		Rows:    make([]query.Row, len(table.Rows)),
	}
	for index, field := range table.Fields {
		result.Columns[index] = field.Name
	}
	for rowIndex, cells := range table.Rows {
		row := make(query.Row, len(table.Fields))
		for columnIndex, field := range table.Fields {
			row[field.Name] = cells[columnIndex]
		}
		result.Rows[rowIndex] = row
	}
	return result, nil
}
