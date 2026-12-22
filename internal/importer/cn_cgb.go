// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package importer

import (
	"fmt"

	"orangecount/internal/authoring"
)

// CGBCredit imports 广发银行 (CGB) credit card statement CSV exports. The export
// names 交易日期 or 记账日期, 交易描述 or 交易摘要, 记账金额 or 交易金额, plus an
// optional 币种 column. Positive amounts are purchases, negative amounts are
// repayments.
type CGBCredit struct{}

// NewCGBCredit returns the CGB credit card statement importer.
func NewCGBCredit() Importer { return CGBCredit{} }

// Descriptor returns the CGB credit card adapter metadata.
func (CGBCredit) Descriptor() Descriptor {
	return Descriptor{
		ID:              "cgb-credit",
		Label:           "CGB Credit Card CSV (广发信用卡)",
		Extensions:      []string{".csv"},
		Columns:         []string{"交易日期", "交易描述", "记账金额", "币种"},
		DateLayout:      "YYYY-MM-DD（广发信用卡账单导出格式）",
		OutputExtension: ".bean",
	}
}

// Detect recognizes a CGB credit card statement CSV.
func (c CGBCredit) Detect(input DetectInput) bool {
	if allowed, hasExtension := extensionAllowed(c.Descriptor(), input.Path); hasExtension && !allowed {
		return false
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
