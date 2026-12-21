// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package report

import (
	stderrors "errors"
	"fmt"
	"strings"
)

// FieldKind is the advisory value domain of a Field. It identifies the exact
// Go value callers should expect in a Table cell without converting that cell
// to display text.
type FieldKind string

const (
	KindString  FieldKind = "string"
	KindDecimal FieldKind = "decimal"
	KindInteger FieldKind = "integer"
	KindBool    FieldKind = "bool"
	KindDate    FieldKind = "date"
	KindList    FieldKind = "list"
	KindAny     FieldKind = "any"
)

// Field describes one column of a Table. Name is the stable machine key;
// Label is an optional human heading and defaults to Name when empty.
type Field struct {
	Name     string    `json:"name"`
	Label    string    `json:"label,omitempty"`
	Kind     FieldKind `json:"kind"`
	Nullable bool      `json:"nullable,omitempty"`
}

// Table is one ordered report table. Fields define column order, and each row
// carries exactly one exact cell per field in the same order; nil cells are
// null. Cells keep canonical values (for example ledger.Decimal) rather than
// pre-rendered text.
type Table struct {
	ID     string  `json:"id,omitempty"`
	Title  string  `json:"title,omitempty"`
	Fields []Field `json:"fields"`
	Rows   [][]any `json:"rows"`
}

// Validate checks that field names are non-empty and unique and that every row
// has exactly len(Fields) cells.
func (t Table) Validate() error {
	seen := make(map[string]bool, len(t.Fields))
	for index, field := range t.Fields {
		if field.Name == "" {
			return fmt.Errorf("table field %d has empty name", index)
		}
		if seen[field.Name] {
			return fmt.Errorf("table field %q is duplicated", field.Name)
		}
		seen[field.Name] = true
	}
	for index, row := range t.Rows {
		if len(row) != len(t.Fields) {
			return fmt.Errorf("table row %d has %d cells, want %d", index, len(row), len(t.Fields))
		}
	}
	return nil
}

// Report is the transport-stable IR for one native report. Its content is
// fully determined by the provider and Request; it carries no render time,
// locale, or pre-rounded display strings.
type Report struct {
	ID     string  `json:"id"`
	Title  string  `json:"title,omitempty"`
	Tables []Table `json:"tables"`
}

// Validate checks that the report has an ID and every table is well formed.
func (r Report) Validate() error {
	if strings.TrimSpace(r.ID) == "" {
		return stderrors.New("report has empty ID")
	}
	for index, table := range r.Tables {
		if err := table.Validate(); err != nil {
			return fmt.Errorf("report %q table %d: %w", r.ID, index, err)
		}
	}
	return nil
}
