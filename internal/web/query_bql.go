// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"orangecount/internal/ledger"
	"orangecount/internal/query"
)

// evaluateWebQuery evaluates a Fava query workbench query. BALANCES/JOURNAL
// shorthands and any query the classic pipeline cannot handle fall back to the
// typed BeanQuery engine, whose result is reshaped into the plain table shape
// the Fava frontend consumes.
func evaluateWebQuery(text string, evaluation ledger.Evaluation) (query.Result, error) {
	_, shorthand, _ := query.ExpandBQLShorthand(text)
	var legacyErr error
	if !shorthand {
		result, err := query.Evaluate(text, evaluation)
		if err == nil {
			return result, nil
		}
		legacyErr = err
	}
	typed, typedErr := query.EvaluateTyped(text, evaluation)
	if typedErr == nil {
		return webResultFromTyped(typed), nil
	}
	if shorthand {
		return query.Result{}, fmt.Errorf("query failed: %w", typedErr)
	}
	return query.Result{}, fmt.Errorf("query failed: %v (typed evaluation: %v)", legacyErr, typedErr)
}

// webResultFromTyped converts a typed result into the column/row table shape.
func webResultFromTyped(typed query.TypedResult) query.Result {
	columns := make([]string, len(typed.Columns))
	for i, column := range typed.Columns {
		columns[i] = column.Name
	}
	rows := make([]query.Row, 0, len(typed.Rows))
	for _, cells := range typed.Rows {
		row := make(query.Row, len(columns))
		for i, column := range columns {
			if i < len(cells) {
				row[column] = webCellValue(cells[i])
			} else {
				row[column] = ""
			}
		}
		rows = append(rows, row)
	}
	return query.Result{Columns: columns, Rows: rows}
}

// webCellValue flattens one typed cell for the Fava table, matching the text
// style of the query package's CSV/text exports.
func webCellValue(cell query.Cell) any {
	switch cell.Type {
	case "null":
		return ""
	case "string", "date", "integer":
		if value, ok := cell.Value.(string); ok {
			return value
		}
	case "bool":
		if value, ok := cell.Value.(bool); ok {
			return value
		}
	case "decimal":
		if value, ok := cell.Value.(query.PresentedDecimal); ok {
			return value.Display
		}
	case "amount":
		if value, ok := cell.Value.(query.PresentedAmount); ok {
			return webFormatAmount(value)
		}
	case "position":
		if value, ok := cell.Value.(query.PresentedPosition); ok {
			return webFormatPosition(value)
		}
	case "inventory":
		if value, ok := cell.Value.([]query.PresentedPosition); ok {
			parts := make([]string, 0, len(value))
			for _, position := range value {
				parts = append(parts, webFormatPosition(position))
			}
			return strings.Join(parts, ", ")
		}
	}
	switch value := cell.Value.(type) {
	case nil:
		return ""
	case string:
		return value
	case bool:
		return strconv.FormatBool(value)
	}
	if data, err := json.Marshal(cell.Value); err == nil {
		return string(data)
	}
	return fmt.Sprint(cell.Value)
}

func webFormatAmount(amount query.PresentedAmount) string {
	return strings.TrimSpace(amount.Number.Display + " " + amount.Currency)
}

func webFormatPosition(position query.PresentedPosition) string {
	base := webFormatAmount(position.Units)
	if position.Cost == nil {
		return base
	}
	return fmt.Sprintf("%s {%s}", base, webFormatAmount(query.PresentedAmount{Number: position.Cost.Number, Currency: position.Cost.Currency}))
}
