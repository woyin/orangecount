// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package report

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"orangecount/internal/ledger"
)

// CellText renders one IR cell without rounding or locale dependence. Decimal
// values use ledger.Decimal.String (terminating decimal or exact fraction); the
// remaining rules match existing query result text export.
func CellText(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case ledger.Decimal:
		return typed.String()
	case ledger.Date:
		return typed.Raw
	case ledger.DirectiveKind:
		return string(typed)
	case []string:
		return strings.Join(typed, ",")
	case bool:
		return strconv.FormatBool(typed)
	default:
		return fmt.Sprint(typed)
	}
}

// WriteCSV writes the table as CSV with Field.Name headers and exact CellText
// values, mirroring query.Result.WriteCSV output for adapted tables.
func (t Table) WriteCSV(w io.Writer) error {
	if err := t.Validate(); err != nil {
		return err
	}
	writer := csv.NewWriter(w)
	header := make([]string, len(t.Fields))
	for index, field := range t.Fields {
		header[index] = field.Name
	}
	if err := writer.Write(header); err != nil {
		return err
	}
	for _, row := range t.Rows {
		cells := make([]string, len(row))
		for index, cell := range row {
			cells[index] = CellText(cell)
		}
		if err := writer.Write(cells); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

// WriteText writes the table as deterministic aligned plain text. Headers use
// Field.Label when set and Field.Name otherwise; cell text is never rounded.
func (t Table) WriteText(w io.Writer) error {
	if err := t.Validate(); err != nil {
		return err
	}
	if len(t.Fields) == 0 {
		return nil
	}
	headers := make([]string, len(t.Fields))
	widths := make([]int, len(t.Fields))
	for index, field := range t.Fields {
		heading := field.Name
		if field.Label != "" {
			heading = field.Label
		}
		headers[index] = heading
		widths[index] = utf8.RuneCountInString(heading)
	}
	rows := make([][]string, len(t.Rows))
	for rowIndex, row := range t.Rows {
		texts := make([]string, len(row))
		for columnIndex, cell := range row {
			texts[columnIndex] = CellText(cell)
			if width := utf8.RuneCountInString(texts[columnIndex]); width > widths[columnIndex] {
				widths[columnIndex] = width
			}
		}
		rows[rowIndex] = texts
	}
	writeRow := func(cells []string) error {
		var builder strings.Builder
		for index, cell := range cells {
			if index > 0 {
				builder.WriteString("  ")
			}
			builder.WriteString(cell)
			if pad := widths[index] - utf8.RuneCountInString(cell); pad > 0 {
				builder.WriteString(strings.Repeat(" ", pad))
			}
		}
		line := strings.TrimRight(builder.String(), " ")
		_, err := io.WriteString(w, line+"\n")
		return err
	}
	if err := writeRow(headers); err != nil {
		return err
	}
	for _, row := range rows {
		if err := writeRow(row); err != nil {
			return err
		}
	}
	return nil
}
