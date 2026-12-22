// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package importer

import (
	"encoding/csv"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"orangecount/internal/authoring"
	"orangecount/internal/ledger"
)

// Shared defaults for the mainland-China CSV importers.
const (
	cnDefaultCurrency   = "CNY"
	cnDefaultExpense    = "Expenses:Uncategorized"
	cnDefaultIncome     = "Income:Uncategorized"
	cnDefaultOffset     = "Equity:Imported"
	cnHeaderScanLimit   = 60
	cnUTF8RequiredError = "导入文件不是有效的 UTF-8 编码，请先转换为 UTF-8 后再导入"
)

var cnCurrencyPattern = regexp.MustCompile(`\A[A-Z][A-Z0-9'._-]{0,23}\z`)

// cnCurrencyAliases maps the Chinese currency spellings exported by bank
// statements onto ISO codes. Unknown tokens fall back to the default.
var cnCurrencyAliases = map[string]string{
	"人民币": "CNY",
	"元":   "CNY",
	"rmb": "CNY",
	"cny": "CNY",
	"美元":  "USD",
	"usd": "USD",
	"港币":  "HKD",
	"港元":  "HKD",
	"hkd": "HKD",
	"欧元":  "EUR",
	"eur": "EUR",
	"日元":  "JPY",
	"jpy": "JPY",
	"英镑":  "GBP",
	"gbp": "GBP",
}

// cnDecode decodes CSV content into UTF-8, accepting both UTF-8 (with an
// optional byte order mark) and GBK exports, and drops a leading BOM.
func cnDecode(content string) (string, error) {
	decoded := decodeGBK([]byte(content))
	if strings.ContainsRune(decoded, utf8.RuneError) {
		return "", fmt.Errorf("%s", cnUTF8RequiredError)
	}
	return strings.TrimPrefix(decoded, "\ufeff"), nil
}

// cnRecords parses CSV content leniently: uneven field counts and stray quotes
// in exported statements must not abort the whole batch. Every cell is trimmed.
func cnRecords(content string) ([][]string, error) {
	reader := csv.NewReader(strings.NewReader(content))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true
	records, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("无效的 CSV: %w", err)
	}
	for _, record := range records {
		for index, value := range record {
			record[index] = strings.TrimSpace(value)
		}
	}
	return records, nil
}

// cnTable is a located statement table: its header row plus the data rows that
// follow it, after any preamble lines the exporter prepended.
type cnTable struct {
	headerRow int
	header    []string
	rows      [][]string
}

// cnFindTable scans the first cnHeaderScanLimit rows for the first record that
// match accepts and returns that header together with the remaining rows.
func cnFindTable(records [][]string, match func([]string) bool) (cnTable, bool) {
	limit := len(records)
	if limit > cnHeaderScanLimit {
		limit = cnHeaderScanLimit
	}
	for index := 0; index < limit; index++ {
		if match(records[index]) {
			return cnTable{headerRow: index, header: records[index], rows: records[index+1:]}, true
		}
	}
	return cnTable{}, false
}

// cnColumn returns the index of the first header cell equal (case-insensitive)
// to one of names, or -1.
func cnColumn(header []string, names ...string) int {
	for _, name := range names {
		for index, cell := range header {
			if strings.EqualFold(cell, name) {
				return index
			}
		}
	}
	return -1
}

// cnColumnContaining returns the index of the first header cell containing one
// of names, or -1. Statements often decorate headers with units such as
// "金额(元)" or "金额（元）", so substring matching is the robust lookup.
func cnColumnContaining(header []string, names ...string) int {
	for _, name := range names {
		for index, cell := range header {
			if strings.Contains(cell, name) {
				return index
			}
		}
	}
	return -1
}

// cnCell reads one trimmed cell, tolerating short rows.
func cnCell(row []string, index int) string {
	if index < 0 || index >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[index])
}

// cnRowEmpty reports whether every cell of a row is blank.
func cnRowEmpty(row []string) bool {
	for _, cell := range row {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}

// cnContainsAny reports whether value contains one of the needles.
func cnContainsAny(value string, needles ...string) bool {
	for _, needle := range needles {
		if needle != "" && strings.Contains(value, needle) {
			return true
		}
	}
	return false
}

// cnAmount parses a statement amount, stripping currency symbols, thousands
// separators and the "元" suffix before delegating to the ledger decimal parser.
func cnAmount(raw string) (ledger.Decimal, error) {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.TrimSpace(strings.TrimLeft(cleaned, "¥￥$"))
	cleaned = strings.TrimSpace(strings.TrimSuffix(cleaned, "元"))
	cleaned = strings.ReplaceAll(cleaned, ",", "")
	cleaned = strings.ReplaceAll(cleaned, " ", "")
	if cleaned == "" {
		return ledger.Zero(), fmt.Errorf("金额为空")
	}
	value, err := ledger.ParseDecimal(cleaned)
	if err != nil {
		return ledger.Zero(), fmt.Errorf("无效的金额 %q", raw)
	}
	return value, nil
}

// cnDateLayouts are the statement date spellings accepted by the CN importers.
var cnDateLayouts = []string{
	"2006-01-02 15:04:05",
	"2006-01-02T15:04:05",
	"2006-01-02",
	"2006/01/02 15:04:05",
	"2006/01/02",
	"2006-1-2",
	"2006/1/2",
	"20060102",
	"2006年1月2日",
}

// cnDate normalizes one statement date cell into the canonical YYYY-MM-DD form
// the ledger and authoring serializers require.
func cnDate(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("缺少交易日期")
	}
	for _, layout := range cnDateLayouts {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return parsed.Format("2006-01-02"), nil
		}
	}
	if serial, ok := cnExcelSerialDate(trimmed); ok {
		return serial, nil
	}
	return "", fmt.Errorf("无法解析交易日期 %q", raw)
}

// cnExcelSerialDate converts an Excel serial date (days since 1899-12-30) into
// the canonical YYYY-MM-DD form. Fractional day parts are ignored.
func cnExcelSerialDate(raw string) (string, bool) {
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return "", false
	}
	if value < 1 || value >= 100000 {
		return "", false
	}
	days := int(math.Floor(value))
	base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	return base.AddDate(0, 0, days).Format("2006-01-02"), true
}

// cnCurrency normalizes a statement currency cell, falling back to fallback.
func cnCurrency(raw, fallback string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}
	if mapped, ok := cnCurrencyAliases[strings.ToLower(trimmed)]; ok {
		return mapped
	}
	upper := strings.ToUpper(trimmed)
	if cnCurrencyPattern.MatchString(upper) {
		return upper
	}
	return fallback
}

// cnText flattens whitespace so a statement cell can never split a directive.
func cnText(raw string) string {
	replaced := strings.NewReplacer(`\r`, " ", `\n`, " ", `\t`, " ").Replace(strings.TrimSpace(raw))
	return strings.Join(strings.Fields(replaced), " ")
}

// cnOption reads the first non-blank mapping override for keys, or fallback.
func cnOption(mapping map[string]string, fallback string, keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(mapping[key]); value != "" {
			return value
		}
	}
	return fallback
}

// cnPosting builds one posting with an exact decimal amount.
func cnPosting(account string, amount ledger.Decimal, currency string) authoring.Posting {
	return authoring.Posting{Account: account, Amount: amount.String(), Currency: currency}
}

// cnTransaction builds a balanced transaction entry; the serializer validates
// the account names, amounts and currency codes afterwards.
func cnTransaction(date, payee, narration string, postings ...authoring.Posting) authoring.Entry {
	return authoring.Entry{
		Type:      "transaction",
		Date:      date,
		Payee:     cnText(payee),
		Narration: cnText(narration),
		Postings:  postings,
	}
}

// cnAbs returns the magnitude of amount.
func cnAbs(amount ledger.Decimal) ledger.Decimal {
	if amount.Sign() < 0 {
		return amount.Neg()
	}
	return amount
}
