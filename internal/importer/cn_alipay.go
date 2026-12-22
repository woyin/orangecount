// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package importer

import (
	"fmt"
	"strings"

	"orangecount/internal/authoring"
)

// Alipay converts 支付宝 (Alipay) statement CSV exports into authoring
// transactions. The export carries a variable preamble and a header row naming
// 交易时间 / 交易对方 / 收/支 / 金额; rows marked 不计收支 or closed/failed are
// dropped. The importer never writes ledger files.
type Alipay struct{}

// NewAlipay returns the Alipay statement importer.
func NewAlipay() Importer { return Alipay{} }

// Descriptor returns the Alipay adapter metadata.
func (Alipay) Descriptor() Descriptor {
	return Descriptor{
		ID:              "alipay",
		Label:           "Alipay CSV (支付宝账单)",
		Extensions:      []string{".csv"},
		Columns:         []string{"交易时间", "交易对方", "商品名称", "收/支", "金额", "交易状态"},
		DateLayout:      "YYYY-MM-DD HH:MM:SS（支付宝账单导出格式）",
		OutputExtension: ".bean",
	}
}

// Detect recognizes an Alipay statement CSV: the file must be CSV-shaped and
// carry the Alipay header columns after any preamble lines.
func (a Alipay) Detect(input DetectInput) bool {
	if allowed, hasExtension := extensionAllowed(a.Descriptor(), input.Path); hasExtension && !allowed {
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
	_, ok := cnAlipayTable(records)
	return ok
}

// Import converts the Alipay statement into authoring transactions.
func (Alipay) Import(input Input) (Result, error) {
	content, err := cnDecode(input.Content)
	if err != nil {
		return Result{}, err
	}
	records, err := cnRecords(content)
	if err != nil {
		return Result{}, err
	}
	table, ok := cnAlipayTable(records)
	if !ok {
		return Result{}, fmt.Errorf("alipay: 未找到支付宝账单表头（需含交易时间、交易对方、收/支、金额）")
	}

	dateColumn := cnAlipayDateColumn(table.header)
	payeeColumn := cnColumnContaining(table.header, "交易对方")
	goodsColumn := cnColumnContaining(table.header, "商品名称", "商品说明", "商品")
	directionColumn := cnColumnContaining(table.header, "收/支")
	amountColumn := cnColumnContaining(table.header, "金额")
	statusColumn := cnColumnContaining(table.header, "交易状态")
	fundStatusColumn := cnColumnContaining(table.header, "资金状态")
	methodColumn := cnColumnContaining(table.header, "收/付款方式", "付款方式")

	main := cnOption(input.Mapping, "Assets:Alipay", "account", "main_account")
	expense := cnOption(input.Mapping, cnDefaultExpense, "expense_account", "counter_account")
	income := cnOption(input.Mapping, cnDefaultIncome, "income_account")
	currency := cnCurrency(cnOption(input.Mapping, "", "currency"), cnDefaultCurrency)

	entries := make([]authoring.Entry, 0, len(table.rows))
	for offset, row := range table.rows {
		line := table.headerRow + offset + 2
		if cnRowEmpty(row) {
			continue
		}
		direction := cnCell(row, directionColumn)
		if cnAlipaySkip(direction, cnCell(row, statusColumn), cnCell(row, fundStatusColumn)) {
			continue
		}
		date, err := cnDate(cnCell(row, dateColumn))
		if err != nil {
			return Result{}, fmt.Errorf("alipay 第 %d 行: %w", line, err)
		}
		amount, err := cnAmount(cnCell(row, amountColumn))
		if err != nil {
			return Result{}, fmt.Errorf("alipay 第 %d 行: %w", line, err)
		}
		magnitude := cnAbs(amount)
		if magnitude.IsZero() {
			continue
		}
		payee := cnCell(row, payeeColumn)
		narration := cnCell(row, goodsColumn)
		var entry authoring.Entry
		switch direction {
		case "支出":
			entry = cnTransaction(date, payee, narration,
				cnPosting(expense, magnitude, currency),
				cnPosting(main, magnitude.Neg(), currency))
		case "收入":
			entry = cnTransaction(date, payee, narration,
				cnPosting(main, magnitude, currency),
				cnPosting(income, magnitude.Neg(), currency))
		default:
			// 方向未标注的行无法确定记账方向，跳过而不是猜测。
			continue
		}
		if method := cnCell(row, methodColumn); method != "" && method != "/" {
			entry.Comment = "method: " + method
		}
		entries = append(entries, entry)
	}
	return Result{Entries: entries}, nil
}

// cnAlipayDateColumn locates the transaction date column of an Alipay export.
func cnAlipayDateColumn(header []string) int {
	return cnColumnContaining(header, "交易时间", "交易创建时间", "付款时间")
}

// cnAlipayTable locates the Alipay header row. A 交易类型 column is the WeChat
// export signature, so it is excluded to keep the two adapters disjoint.
func cnAlipayTable(records [][]string) (cnTable, bool) {
	return cnFindTable(records, func(header []string) bool {
		header = cnAlipayTrimHeader(header)
		if cnAlipayDateColumn(header) < 0 {
			return false
		}
		if cnColumn(header, "交易类型") >= 0 {
			return false
		}
		if cnColumn(header, "交易对方") < 0 {
			return false
		}
		if cnColumnContaining(header, "收/支") < 0 {
			return false
		}
		return cnColumnContaining(header, "金额") >= 0
	})
}

// cnAlipayHeader trims the trailing empty cells some Alipay exports leave on
// their header row (for example a trailing comma).
func cnAlipayTrimHeader(header []string) []string {
	end := len(header)
	for end > 0 && strings.TrimSpace(header[end-1]) == "" {
		end--
	}
	return header[:end]
}

// cnAlipaySkip reports whether a statement row is neutral (不计收支) or a
// closed/failed transaction that must not become a ledger entry.
func cnAlipaySkip(direction, status, fundStatus string) bool {
	if cnContainsAny(direction, "不计收支", "中性", "/") {
		return true
	}
	if cnContainsAny(fundStatus, "不计收支") {
		return true
	}
	return cnContainsAny(status, "交易关闭", "交易失败", "已关闭", "已取消", "等待付款", "未付款")
}
