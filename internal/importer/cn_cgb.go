// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package importer

import (
	"fmt"
	"regexp"
	"strings"

	"orangecount/internal/authoring"
)

// CGBCredit imports 广发银行 (CGB) credit card statements. Two sources are
// supported: the CSV export (交易日期 or 记账日期, 交易描述 or 交易摘要, 记账金额 or
// 交易金额, plus an optional 币种 column) and the PDF statement (交易日期 入账日期
// 摘要 交易金额 交易货币 入账金额 入账货币 rows). Positive amounts are purchases,
// negative amounts are refunds or repayments.
type CGBCredit struct{}

// NewCGBCredit returns the CGB credit card statement importer.
func NewCGBCredit() Importer { return CGBCredit{} }

// Descriptor returns the CGB credit card adapter metadata.
func (CGBCredit) Descriptor() Descriptor {
	return Descriptor{
		ID:              "cgb-credit",
		Label:           "CGB Credit Card CSV (广发信用卡)",
		Extensions:      []string{".pdf", ".csv"},
		Columns:         []string{"交易日期", "交易描述", "记账金额", "币种"},
		DateLayout:      "YYYY-MM-DD（广发信用卡账单导出格式）",
		OutputExtension: ".bean",
	}
}

// cgbPDFCurrencyAlt lists the currency spellings that may appear as the
// 交易货币 / 入账货币 cells of a CGB PDF statement.
const cgbPDFCurrencyAlt = `人民币|美元|港币|港元|欧元|日元|英镑|[A-Z]{3}`

var (
	// cgbPDFDateStartRe matches the "YYYY/MM/DD YYYY/MM/DD" pair that opens a
	// statement row (交易日期 followed by 入账日期).
	cgbPDFDateStartRe = regexp.MustCompile(`^\d{4}/\d{2}/\d{2}\s+\d{4}/\d{2}/\d{2}`)
	// cgbPDFPageNumRe matches a bare page marker such as "1/5".
	cgbPDFPageNumRe = regexp.MustCompile(`^\d+/\d+$`)
	// cgbPDFRecordRe matches one whole row: dates, optional 摘要, then the
	// trailing "<交易金额> <交易货币> <入账金额> <入账货币>" cells.
	cgbPDFRecordRe = regexp.MustCompile(`(?s)^(\d{4}/\d{2}/\d{2})\s+\d{4}/\d{2}/\d{2}\s+(?:(.*?)\s+)?([+-]?[\d,]+(?:\.\d+)?)\s+(` + cgbPDFCurrencyAlt + `)\s+([+-]?[\d,]+(?:\.\d+)?)\s+(` + cgbPDFCurrencyAlt + `)\s*$`)
)

// cgbPDFContent reports whether the content is a PDF document rather than a
// CSV export.
func cgbPDFContent(content string) bool {
	return strings.HasPrefix(strings.TrimLeft(content, " \t\r\n"), "%PDF-")
}

// Detect recognizes a CGB credit card statement, either a CSV export or a PDF.
func (c CGBCredit) Detect(input DetectInput) bool {
	if allowed, hasExtension := extensionAllowed(c.Descriptor(), input.Path); hasExtension && !allowed {
		return false
	}
	if cgbPDFContent(input.Content) {
		text, err := extractPDFText([]byte(input.Content))
		if err != nil {
			return false
		}
		if strings.Contains(text, "cgbchina.com.cn") {
			return true
		}
		return strings.Contains(text, "交易日期") && strings.Contains(text, "入账日期") &&
			strings.Contains(text, "入账货币")
	}
	content, err := cnDecode(input.Content)
	if err != nil {
		return false
	}
	records, err := cnRecords(content)
	if err != nil {
		return false
	}
	_, ok := cnCGBTable(records)
	return ok
}

// Import converts the CGB credit card statement into authoring transactions.
func (CGBCredit) Import(input Input) (Result, error) {
	if cgbPDFContent(input.Content) {
		return cgbPDFImport(input)
	}
	content, err := cnDecode(input.Content)
	if err != nil {
		return Result{}, err
	}
	records, err := cnRecords(content)
	if err != nil {
		return Result{}, err
	}
	table, ok := cnCGBTable(records)
	if !ok {
		return Result{}, fmt.Errorf("cgb-credit: 未找到广发信用卡账单表头（需含交易日期或记账日期、交易描述或交易摘要、记账金额或交易金额）")
	}

	dateColumn := cnColumnContaining(table.header, "交易日期", "记账日期", "交易日", "记账日")
	descColumn := cnColumnContaining(table.header, "交易描述", "交易摘要")
	amountColumn := cnColumnContaining(table.header, "记账金额", "交易金额")
	currencyColumn := cnColumnContaining(table.header, "币种", "货币")

	main := cnOption(input.Mapping, "Liabilities:CreditCard:CGB", "account", "main_account")
	expense := cnOption(input.Mapping, cnDefaultExpense, "expense_account")
	offset := cnOption(input.Mapping, cnDefaultOffset, "offset_account", "repayment_account")
	defaultCurrency := cnCurrency(cnOption(input.Mapping, "", "currency"), cnDefaultCurrency)

	entries := make([]authoring.Entry, 0, len(table.rows))
	for offsetIndex, row := range table.rows {
		line := table.headerRow + offsetIndex + 2
		if cnRowEmpty(row) {
			continue
		}
		date, err := cnDate(cnCell(row, dateColumn))
		if err != nil {
			return Result{}, fmt.Errorf("cgb-credit 第 %d 行: %w", line, err)
		}
		amount, err := cnAmount(cnCell(row, amountColumn))
		if err != nil {
			return Result{}, fmt.Errorf("cgb-credit 第 %d 行: %w", line, err)
		}
		if amount.IsZero() {
			continue
		}
		currency := cnCurrency(cnCell(row, currencyColumn), defaultCurrency)
		narration := cnCell(row, descColumn)
		if amount.Sign() > 0 {
			entries = append(entries, cnTransaction(date, "", narration,
				cnPosting(expense, amount, currency),
				cnPosting(main, amount.Neg(), currency)))
			continue
		}
		repayment := amount.Neg()
		entries = append(entries, cnTransaction(date, "", narration,
			cnPosting(main, repayment, currency),
			cnPosting(offset, repayment.Neg(), currency)))
	}
	return Result{Entries: entries}, nil
}

// cgbPDFSkipLine reports whether a PDF text line is statement furniture (page
// header, footer or page number) that must not join a transaction row.
func cgbPDFSkipLine(line string) bool {
	if cgbPDFPageNumRe.MatchString(line) {
		return true
	}
	if cgbPDFDateStartRe.MatchString(line) {
		return false
	}
	return cnContainsAny(line, "交易日期", "入账日期", "交易摘要", "交易描述", "交易金额",
		"记账金额", "入账金额", "交易货币", "入账货币", "校验码")
}

// cgbPDFImport parses the text of a CGB credit card PDF statement. A row opens
// with "YYYY/MM/DD YYYY/MM/DD" and may continue over several lines until its
// trailing "<交易金额> <交易货币> <入账金额> <入账货币>" cells are complete.
func cgbPDFImport(input Input) (Result, error) {
	text, err := extractPDFText([]byte(input.Content))
	if err != nil {
		return Result{}, fmt.Errorf("cgb-credit: 无法提取 PDF 账单文本: %w", err)
	}

	main := cnOption(input.Mapping, "Liabilities:CreditCard:CGB", "account", "main_account")
	expense := cnOption(input.Mapping, cnDefaultExpense, "expense_account")
	offset := cnOption(input.Mapping, "Assets:Uncategorized", "offset_account", "repayment_account")
	defaultCurrency := cnCurrency(cnOption(input.Mapping, "", "currency"), cnDefaultCurrency)

	entries := make([]authoring.Entry, 0)
	var pending []string
	open := false
	var parseErr error

	tryFlush := func() {
		if !open || parseErr != nil {
			return
		}
		match := cgbPDFRecordRe.FindStringSubmatch(strings.Join(pending, " "))
		if match == nil {
			return
		}
		entry, entryErr := cgbPDFEntry(match, main, expense, offset, defaultCurrency)
		open = false
		pending = pending[:0]
		if entryErr != nil {
			parseErr = entryErr
			return
		}
		if entry != nil {
			entries = append(entries, *entry)
		}
	}

	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.ReplaceAll(raw, "\u00a0", " "))
		if line == "" || cgbPDFSkipLine(line) {
			continue
		}
		if cgbPDFDateStartRe.MatchString(line) {
			open = false
			pending = pending[:0]
			open = true
			pending = append(pending, line)
			tryFlush()
			continue
		}
		if open {
			pending = append(pending, line)
			tryFlush()
		}
	}
	if parseErr != nil {
		return Result{}, parseErr
	}
	return Result{Entries: entries}, nil
}

// cgbPDFEntry builds one transaction from a matched PDF row. Purchases debit
// the expense account; negative 入账金额 rows are refunds (credit the expense
// account) or repayments when the 摘要 carries "(还款)" (credit an asset).
func cgbPDFEntry(match []string, main, expense, offset, defaultCurrency string) (*authoring.Entry, error) {
	date, err := cnDate(match[1])
	if err != nil {
		return nil, fmt.Errorf("cgb-credit PDF: %w", err)
	}
	narration := cnText(match[2])
	amount, err := cnAmount(match[5])
	if err != nil {
		return nil, fmt.Errorf("cgb-credit PDF: %w", err)
	}
	if amount.IsZero() {
		return nil, nil
	}
	currency := cnCurrency(match[6], defaultCurrency)

	var entry authoring.Entry
	if amount.Sign() > 0 {
		entry = cnTransaction(date, "", narration,
			cnPosting(expense, amount, currency),
			cnPosting(main, amount.Neg(), currency))
		return &entry, nil
	}
	reversed := amount.Neg()
	counter := expense
	if cnContainsAny(narration, "(还款)", "（还款）") {
		counter = offset
	}
	entry = cnTransaction(date, "", narration,
		cnPosting(main, reversed, currency),
		cnPosting(counter, reversed.Neg(), currency))
	return &entry, nil
}

// cnCGBTable locates the CGB credit card header row.
func cnCGBTable(records [][]string) (cnTable, bool) {
	return cnFindTable(records, func(header []string) bool {
		if cnColumnContaining(header, "交易日期", "记账日期", "交易日", "记账日") < 0 {
			return false
		}
		if cnColumnContaining(header, "交易描述", "交易摘要") < 0 {
			return false
		}
		return cnColumnContaining(header, "记账金额", "交易金额") >= 0
	})
}
