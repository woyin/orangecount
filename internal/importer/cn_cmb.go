// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package importer

import (
	"fmt"

	"orangecount/internal/authoring"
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
		Extensions:      []string{".csv"},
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
