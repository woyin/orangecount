// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package importer

import (
	"encoding/csv"
	"errors"
	"fmt"
	"strings"
	"time"

	"orangecount/internal/datefmt"
	"orangecount/internal/ledger"
)

// CSV imports generic CSV rows as balanced Beancount transactions against an
// offset account.
type CSV struct{}

// NewCSV returns the generic CSV importer.
func NewCSV() Importer { return CSV{} }

// Descriptor returns the CSV adapter metadata and mapping columns.
func (CSV) Descriptor() Descriptor {
	return Descriptor{
		ID:              "csv",
		Label:           "Generic CSV",
		Extensions:      []string{".csv"},
		Columns:         []string{"date", "payee", "account", "amount", "currency", "narration"},
		DateLayout:      "strftime layout of the date column; blank means %Y-%m-%d",
		OutputExtension: ".bean",
	}
}

// Detect recognizes CSV extensions, or a CSV header naming the required
// columns when the file name has no extension.
func (c CSV) Detect(input DetectInput) bool {
	if allowed, hasExtension := extensionAllowed(c.Descriptor(), input.Path); hasExtension {
		return allowed
	}
	trimmed := strings.TrimSpace(input.Content)
	if trimmed == "" {
		return false
	}
	firstLine := trimmed
	if index := strings.IndexAny(firstLine, "\r\n"); index >= 0 {
		firstLine = firstLine[:index]
	}
	record, err := csv.NewReader(strings.NewReader(firstLine)).Read()
	if err != nil {
		return false
	}
	_, err = csvHeaderIndex(record)
	return err == nil
}

// Import converts the CSV content into standard Beancount source text.
func (CSV) Import(input Input) (Result, error) {
	source, err := ConvertCSV(input.Content, input.Mapping, input.DateLayout)
	if err != nil {
		return Result{}, err
	}
	return Result{Source: source}, nil
}

// ConvertCSV converts a generic CSV import into Beancount transactions balanced
// against an offset account. The header row names the columns (date, account,
// amount required; currency, payee, narration optional). dateLayout is the
// optional strftime-style layout of the date column; a blank layout keeps the
// ISO YYYY-MM-DD contract. One bad row discards the whole conversion, so a
// failed import never yields a half-written batch.
func ConvertCSV(content string, mapping map[string]string, dateLayout string) (string, error) {
	if err := validateCSVDateLayout(dateLayout); err != nil {
		return "", err
	}
	reader := csv.NewReader(strings.NewReader(content))
	records, err := reader.ReadAll()
	if err != nil {
		return "", fmt.Errorf("invalid CSV: %w", err)
	}
	if len(records) < 2 {
		return "", fmt.Errorf("CSV must contain a header and at least one row")
	}
	header, err := csvHeaderIndex(records[0])
	if err != nil {
		return "", err
	}
	offset := csvMappingValue(mapping, "offset_account", "Equity:Imported")
	currencyDefault := csvMappingValue(mapping, "currency", "USD")
	var builder strings.Builder
	for line, record := range records[1:] {
		rendered, renderErr := csvRecordToBean(record, header, offset, currencyDefault, dateLayout)
		if renderErr != nil {
			return "", fmt.Errorf("CSV row %d: %w", line+2, renderErr)
		}
		builder.WriteString(rendered)
	}
	return builder.String(), nil
}

// csvHeaderIndex maps lowercased/trimmed header names to record indexes and
// enforces the required columns.
func csvHeaderIndex(headerRow []string) (map[string]int, error) {
	header := make(map[string]int, len(headerRow))
	for index, value := range headerRow {
		header[strings.ToLower(strings.TrimSpace(value))] = index
	}
	for _, required := range []string{"date", "account", "amount"} {
		if _, ok := header[required]; !ok {
			return nil, fmt.Errorf("CSV requires %s column", required)
		}
	}
	return header, nil
}

// csvMappingValue reads one mapping override, falling back to the default
// when the mapping is nil or the value is blank.
func csvMappingValue(mapping map[string]string, key, fallback string) string {
	if mapping == nil {
		return fallback
	}
	if value := strings.TrimSpace(mapping[key]); value != "" {
		return value
	}
	return fallback
}

// csvRecordToBean renders one CSV record as a balanced transaction with its
// offset posting. Embedded newlines in payee/narration are flattened so one
// record can never produce broken directives.
func csvRecordToBean(record []string, header map[string]int, offset, currencyDefault, dateLayout string) (string, error) {
	value := func(key string) string {
		index, ok := header[key]
		if !ok || index >= len(record) {
			return ""
		}
		return strings.TrimSpace(record[index])
	}
	date, amount := value("date"), value("amount")
	renderedDate, err := csvRowDate(date, dateLayout)
	if err != nil {
		return "", err
	}
	parsedAmount, err := ledger.ParseDecimal(amount)
	if err != nil {
		return "", fmt.Errorf("invalid amount")
	}
	currency := value("currency")
	if currency == "" {
		currency = currencyDefault
	}
	payee := csvSingleLine(value("payee"))
	narration := csvSingleLine(value("narration"))
	var builder strings.Builder
	builder.WriteString(fmt.Sprintf("%s * \"%s\"", renderedDate, escapeBeanString(payee)))
	if narration != "" {
		builder.WriteString(fmt.Sprintf(" \"%s\"", escapeBeanString(narration)))
	}
	builder.WriteByte('\n')
	builder.WriteString(fmt.Sprintf("  %s %s %s\n", value("account"), parsedAmount.String(), currency))
	builder.WriteString(fmt.Sprintf("  %s %s %s\n", offset, parsedAmount.Neg().String(), currency))
	return builder.String(), nil
}

// validateCSVDateLayout rejects a layout datefmt cannot use before any row is
// read. The empty probe stops at tokenization, so an unsupported directive or
// a trailing '%' fails here; a layout whose directives are individually valid
// but mutually incompatible is refused by datefmt on the first row with the
// same stable code instead.
func validateCSVDateLayout(layout string) error {
	if layout == "" {
		return nil
	}
	_, err := datefmt.Parse(layout, "")
	var dateErr datefmt.Error
	if errors.As(err, &dateErr) && dateErr.Code == datefmt.CodeSyntax {
		return fmt.Errorf("invalid date layout %q: %s", layout, dateErr.Message)
	}
	return nil
}

// csvRowDate parses one CSV date cell into the canonical YYYY-MM-DD form the
// ledger accepts. A blank layout keeps the historical ISO contract; a declared
// layout is parsed strictly by datefmt, so a week date resolves to the calendar
// date every declared field agrees on.
func csvRowDate(value, layout string) (string, error) {
	if layout == "" {
		if _, err := parseISODate(value); err != nil {
			return "", fmt.Errorf("invalid date")
		}
		return value, nil
	}
	date, err := datefmt.Parse(layout, value)
	if err != nil {
		return "", csvDateError(value, layout, err)
	}
	return fmt.Sprintf("%04d-%02d-%02d", date.Year, date.Month, date.Day), nil
}

// parseISODate mirrors the ledger date contract used by the historical CSV
// blank-layout path: an empty cell stays empty and is refused later by the
// ledger parser, while a non-empty cell must be a valid calendar date.
func parseISODate(raw string) (*ledger.Date, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parsed, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return nil, fmt.Errorf("expected YYYY-MM-DD")
	}
	year, month, day := parsed.Date()
	if year <= 0 {
		return nil, fmt.Errorf("expected a positive year")
	}
	return &ledger.Date{Year: year, Month: int(month), Day: day, Raw: raw}, nil
}

// csvDateError turns a datefmt failure into a per-row diagnostic that names the
// offending cell, the declared layout and datefmt's stable failure code.
func csvDateError(value, layout string, err error) error {
	var dateErr datefmt.Error
	if !errors.As(err, &dateErr) {
		return fmt.Errorf("invalid date %q for layout %q: %w", value, layout, err)
	}
	return fmt.Errorf("invalid date %q for layout %q: %s (%s)", dateErr.Value, dateErr.Format, dateErr.Message, dateErr.Code)
}

// csvSingleLine collapses line breaks so CSV fields stay single-line strings.
func csvSingleLine(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(value, "\n", " "), "\r", " ")
}

func escapeBeanString(value string) string {
	return strings.ReplaceAll(value, "\"", "\\\"")
}
