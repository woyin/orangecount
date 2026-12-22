// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package importer

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"orangecount/internal/authoring"
)

var (
	cnCMBStatementDateRe = regexp.MustCompile(`(\d{4})年(\d{1,2})月(\d{1,2})日`)
	cnCMBEnglishMonthRe  = regexp.MustCompile(`CMB Credit Card Statement\s*\((\d{4})\.(\d{1,2})\)`)
	cnCMBTwoDateRe       = regexp.MustCompile(`^(\d{2}/\d{2})\s+(\d{2}/\d{2})\s+(.+?)\s+(-?[\d,]+\.\d{2})\s+(\d{4})(?:\s+\S+)?$`)
	cnCMBOneDateRe       = regexp.MustCompile(`^(\d{2}/\d{2})\s+(.+?)\s+(-?[\d,]+\.\d{2})\s+(\d{4})(?:\s+\S+)?$`)
)

// CMBCredit imports 招商银行 (CMB) credit card statement CSV exports. A positive
// 人民币金额 is a purchase that increases the expense and reduces the liability;
// a negative amount is a repayment that pays the liability down.
type CMBCredit struct{}

// NewCMBCredit returns the CMB credit card statement importer.
func NewCMBCredit() Importer { return CMBCredit{} }

// Descriptor returns the CMB credit card adapter metadata.
func (CMBCredit) Descriptor() Descriptor {
	return Descriptor{
		ID:              "cmb-credit",
		Label:           "CMB Credit Card CSV (招行信用卡)",
		Extensions:      []string{".pdf", ".csv"},
		Columns:         []string{"交易日", "记账日", "交易摘要", "人民币金额"},
		DateLayout:      "YYYY-MM-DD（招行信用卡账单导出格式）",
		OutputExtension: ".bean",
	}
}

// Detect recognizes a CMB credit card statement CSV.
func (c CMBCredit) Detect(input DetectInput) bool {
	if allowed, hasExtension := extensionAllowed(c.Descriptor(), input.Path); hasExtension && !allowed {
		return false
	}
	if strings.HasPrefix(input.Content, "%PDF-") {
		text, err := extractPDFText([]byte(input.Content))
		if err != nil {
			return false
		}
		return cnCMBStatementText(text)
	}
	content, err := cnDecode(input.Content)
	if err != nil {
		return false
	}
	records, err := cnRecords(content)
	if err != nil {
		return false
	}
	_, ok := cnCMBTable(records)
	return ok
}

// Import converts the CMB credit card statement into authoring transactions.
func (CMBCredit) Import(input Input) (Result, error) {
	if strings.HasPrefix(input.Content, "%PDF-") {
		return cmbImportPDF(input)
	}
	content, err := cnDecode(input.Content)
	if err != nil {
		return Result{}, err
	}
	records, err := cnRecords(content)
	if err != nil {
		return Result{}, err
	}
	table, ok := cnCMBTable(records)
	if !ok {
		return Result{}, fmt.Errorf("cmb-credit: 未找到招行信用卡账单表头（需含交易日或记账日、交易摘要、人民币金额）")
	}

	dateColumn := cnColumnContaining(table.header, "交易日", "记账日")
	descColumn := cnColumnContaining(table.header, "交易摘要")
	amountColumn := cnColumnContaining(table.header, "人民币金额")
	merchantColumn := cnColumnContaining(table.header, "交易地", "商户", "交易场所")

	main := cnOption(input.Mapping, "Liabilities:CreditCard:CMB", "account", "main_account")
	expense := cnOption(input.Mapping, cnDefaultExpense, "expense_account")
	offset := cnOption(input.Mapping, cnDefaultOffset, "offset_account", "repayment_account")
	currency := cnCurrency(cnOption(input.Mapping, "", "currency"), cnDefaultCurrency)

	entries := make([]authoring.Entry, 0, len(table.rows))
	for offsetIndex, row := range table.rows {
		line := table.headerRow + offsetIndex + 2
		if cnRowEmpty(row) {
			continue
		}
		date, err := cnDate(cnCell(row, dateColumn))
		if err != nil {
			return Result{}, fmt.Errorf("cmb-credit 第 %d 行: %w", line, err)
		}
		amount, err := cnAmount(cnCell(row, amountColumn))
		if err != nil {
			return Result{}, fmt.Errorf("cmb-credit 第 %d 行: %w", line, err)
		}
		if amount.IsZero() {
			continue
		}
		payee := cnCell(row, merchantColumn)
		narration := cnCell(row, descColumn)
		if amount.Sign() > 0 {
			entries = append(entries, cnTransaction(date, payee, narration,
				cnPosting(expense, amount, currency),
				cnPosting(main, amount.Neg(), currency)))
			continue
		}
		repayment := amount.Neg()
		entries = append(entries, cnTransaction(date, payee, narration,
			cnPosting(main, repayment, currency),
			cnPosting(offset, repayment.Neg(), currency)))
	}
	return Result{Entries: entries}, nil
}

// cnCMBStatementText reports whether extracted PDF text is a CMB credit card
// statement.
func cnCMBStatementText(text string) bool {
	if strings.Contains(text, "招商银行信用卡") || strings.Contains(text, "CMB Credit Card Statement") {
		return true
	}
	return strings.Contains(text, "本期账务明细") &&
		strings.Contains(text, "人民币金额") &&
		strings.Contains(text, "卡号末四位")
}

// cnCMBStatementMonth locates the statement year and month from the 账单日
// line, its following line, or the English statement header.
func cnCMBStatementMonth(text string) (int, int, bool) {
	lines := strings.Split(text, "\n")
	for i, raw := range lines {
		line := cnCMBLine(raw)
		if !strings.Contains(line, "账单日") {
			continue
		}
		if m := cnCMBStatementDateRe.FindStringSubmatch(line); m != nil {
			return cnCMBMonthPair(m[1], m[2])
		}
		if i+1 < len(lines) {
			next := cnCMBLine(lines[i+1])
			if m := cnCMBStatementDateRe.FindStringSubmatch(next); m != nil {
				return cnCMBMonthPair(m[1], m[2])
			}
		}
	}
	if m := cnCMBEnglishMonthRe.FindStringSubmatch(text); m != nil {
		return cnCMBMonthPair(m[1], m[2])
	}
	return 0, 0, false
}

func cnCMBMonthPair(yearText, monthText string) (int, int, bool) {
	year, err := strconv.Atoi(yearText)
	if err != nil {
		return 0, 0, false
	}
	month, err := strconv.Atoi(monthText)
	if err != nil || month < 1 || month > 12 {
		return 0, 0, false
	}
	return year, month, true
}

// cnCMBLine normalizes one extracted PDF line: NBSP becomes a space and the
// surrounding whitespace is trimmed.
func cnCMBLine(raw string) string {
	return strings.TrimSpace(strings.ReplaceAll(raw, "\u00a0", " "))
}

// cnCMBDate converts an MM/DD statement date into YYYY-MM-DD, rolling the year
// back when the transaction month is later than the statement month.
func cnCMBDate(token string, statementYear, statementMonth int) (string, error) {
	parts := strings.Split(token, "/")
	if len(parts) != 2 {
		return "", fmt.Errorf("无法解析交易日期 %q", token)
	}
	month, err := strconv.Atoi(parts[0])
	if err != nil || month < 1 || month > 12 {
		return "", fmt.Errorf("无法解析交易日期 %q", token)
	}
	day, err := strconv.Atoi(parts[1])
	if err != nil || day < 1 || day > 31 {
		return "", fmt.Errorf("无法解析交易日期 %q", token)
	}
	year := statementYear
	if month > statementMonth {
		year--
	}
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC).Format("2006-01-02"), nil
}

// cmbImportPDF converts a CMB credit card PDF statement into transactions.
func cmbImportPDF(input Input) (Result, error) {
	text, err := extractPDFText([]byte(input.Content))
	if err != nil {
		return Result{}, fmt.Errorf("cmb-credit: 解析 PDF 失败: %w", err)
	}
	year, month, ok := cnCMBStatementMonth(text)
	if !ok {
		return Result{}, fmt.Errorf("cmb-credit: 未能定位账单年月")
	}

	main := cnOption(input.Mapping, "Liabilities:CreditCard:CMB", "account", "main_account")
	expense := cnOption(input.Mapping, cnDefaultExpense, "expense_account")
	currency := cnCurrency(cnOption(input.Mapping, "", "currency"), cnDefaultCurrency)

	section := ""
	entries := make([]authoring.Entry, 0)
	for _, rawLine := range strings.Split(text, "\n") {
		line := cnCMBLine(rawLine)
		if line == "" {
			continue
		}
		dateToken, summary, amountRaw := "", "", ""
		if m := cnCMBTwoDateRe.FindStringSubmatch(line); m != nil {
			dateToken, summary, amountRaw = m[1], m[3], m[4]
		} else if m := cnCMBOneDateRe.FindStringSubmatch(line); m != nil {
			dateToken, summary, amountRaw = m[1], m[2], m[3]
		} else {
			switch {
			case strings.Contains(line, "还款"):
				section = "repayment"
			case strings.Contains(line, "退款"):
				section = "refund"
			case strings.Contains(line, "消费"):
				section = "purchase"
			}
			continue
		}
		date, err := cnCMBDate(dateToken, year, month)
		if err != nil {
			return Result{}, fmt.Errorf("cmb-credit: %w", err)
		}
		amount, err := cnAmount(amountRaw)
		if err != nil {
			return Result{}, fmt.Errorf("cmb-credit: %w", err)
		}
		if amount.IsZero() {
			continue
		}
		if amount.Sign() > 0 {
			entries = append(entries, cnTransaction(date, "", summary,
				cnPosting(expense, amount, currency),
				cnPosting(main, amount.Neg(), currency)))
			continue
		}
		magnitude := amount.Neg()
		if section == "repayment" || strings.Contains(summary, "还款") {
			entries = append(entries, cnTransaction(date, "", summary,
				cnPosting(main, magnitude, currency),
				cnPosting("Assets:Uncategorized", magnitude.Neg(), currency)))
			continue
		}
		entries = append(entries, cnTransaction(date, "", summary,
			cnPosting(main, magnitude, currency),
			cnPosting(expense, magnitude.Neg(), currency)))
	}
	return Result{Entries: entries}, nil
}

// cnCMBTable locates the CMB credit card header row. The 人民币金额 column keeps
// it disjoint from the CGB export, which carries 记账金额/交易金额 instead.
func cnCMBTable(records [][]string) (cnTable, bool) {
	return cnFindTable(records, func(header []string) bool {
		if cnColumnContaining(header, "交易日", "记账日") < 0 {
			return false
		}
		if cnColumnContaining(header, "交易摘要") < 0 {
			return false
		}
		return cnColumnContaining(header, "人民币金额") >= 0
	})
}
