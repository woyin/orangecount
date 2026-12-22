// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package query

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
)

// WriteCSV exports a captured typed result in column order. CSV itself has no
// type system: null and empty strings share an empty field. The companion
// typed analysis document is required for lossless type/context round trips.
func (result TypedResult) WriteCSV(output io.Writer) error {
	writer := csv.NewWriter(output)
	header := make([]string, len(result.Columns))
	for i, column := range result.Columns {
		header[i] = column.Name
	}
	if err := writer.Write(header); err != nil {
		return err
	}
	for _, row := range result.Rows {
		if len(row) != len(header) {
			return fmt.Errorf("query CSV row width does not match columns")
		}
		fields := make([]string, len(row))
		for i, cell := range row {
			var err error
			fields[i], err = csvCell(cell)
			if err != nil {
				return err
			}
		}
		if err := writer.Write(fields); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

func csvCell(cell Cell) (string, error) {
	switch cell.Type {
	case "null":
		return "", nil
	case "string", "date", "integer":
		if value, ok := cell.Value.(string); ok {
			return value, nil
		}
	case "bool":
		if value, ok := cell.Value.(bool); ok {
			return strconv.FormatBool(value), nil
		}
	case "decimal":
		if value, ok := cell.Value.(PresentedDecimal); ok {
			return value.Exact, nil
		}
	case "amount", "position", "inventory", "dictionary", "list", "set<string>", "open", "close", "transaction":
		data, err := json.Marshal(cell.Value)
		return string(data), err
	}
	return "", fmt.Errorf("invalid CSV cell type/value %q", cell.Type)
}

// WriteText renders a TypedResult as an aligned human-readable table,
// formatting amounts, positions, and inventories concisely instead of raw JSON.
func (result TypedResult) WriteText(output io.Writer) error {
	tw := tabwriter.NewWriter(output, 0, 0, 2, ' ', 0)
	headers := make([]string, len(result.Columns))
	for i, column := range result.Columns {
		headers[i] = column.Name
	}
	if _, err := fmt.Fprintln(tw, strings.Join(headers, "	")); err != nil {
		return err
	}
	for _, row := range result.Rows {
		if len(row) != len(headers) {
			return fmt.Errorf("query text row width does not match columns")
		}
		fields := make([]string, len(row))
		for i, cell := range row {
			text, err := textCell(cell)
			if err != nil {
				return err
			}
			fields[i] = text
		}
		if _, err := fmt.Fprintln(tw, strings.Join(fields, "	")); err != nil {
			return err
		}
	}
	return tw.Flush()
}

func textCell(cell Cell) (string, error) {
	switch cell.Type {
	case "null":
		return "", nil
	case "string", "date", "integer":
		if value, ok := cell.Value.(string); ok {
			return value, nil
		}
	case "bool":
		if value, ok := cell.Value.(bool); ok {
			return strconv.FormatBool(value), nil
		}
	case "decimal":
		if value, ok := cell.Value.(PresentedDecimal); ok {
			return value.Display, nil
		}
	case "amount":
		if value, ok := cell.Value.(PresentedAmount); ok {
			return formatAmountText(value), nil
		}
	case "position":
		if value, ok := cell.Value.(PresentedPosition); ok {
			return formatPositionText(value), nil
		}
	case "inventory":
		if value, ok := cell.Value.([]PresentedPosition); ok {
			parts := make([]string, 0, len(value))
			for _, pos := range value {
				parts = append(parts, formatPositionText(pos))
			}
			return strings.Join(parts, ", "), nil
		}
	}
	return csvCell(cell)
}

func formatAmountText(a PresentedAmount) string {
	return strings.TrimSpace(a.Number.Display + " " + a.Currency)
}

func formatPositionText(p PresentedPosition) string {
	base := formatAmountText(p.Units)
	if p.Cost == nil {
		return base
	}
	return fmt.Sprintf("%s {%s}", base, formatAmountText(PresentedAmount{Number: p.Cost.Number, Currency: p.Cost.Currency}))
}
