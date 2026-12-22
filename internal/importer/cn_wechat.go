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

// WeChat imports 微信支付 (WeChat Pay) statement CSV exports. The export starts
// with several preamble lines and a header naming 交易时间 / 交易类型 / 交易对方 /
// 收/支 / 金额(元); amount cells may carry a leading ¥. Neutral (不计收支) and
// failed rows are dropped. The importer never writes ledger files.
type WeChat struct{}

// NewWeChat returns the WeChat Pay statement importer.
func NewWeChat() Importer { return WeChat{} }

// Descriptor returns the WeChat adapter metadata.
func (WeChat) Descriptor() Descriptor {
	return Descriptor{
		ID:              "wechat",
		Label:           "WeChat Pay CSV (微信支付账单)",
		Extensions:      []string{".xlsx", ".csv"},
		Columns:         []string{"交易时间", "交易类型", "交易对方", "商品", "收/支", "金额(元)", "当前状态"},
		DateLayout:      "YYYY-MM-DD HH:MM:SS（微信支付账单导出格式）",
		OutputExtension: ".bean",
	}
}

// Detect recognizes a WeChat Pay statement in XLSX or CSV form.
func (w WeChat) Detect(input DetectInput) bool {
	if allowed, hasExtension := extensionAllowed(w.Descriptor(), input.Path); hasExtension && !allowed {
		return false
	}
	records, err := cnWeChatRecords(input.Content)
	if err != nil {
		return false
	}
	_, ok := cnWeChatTable(records)
	return ok
}

// Import converts the WeChat Pay statement into authoring transactions.
func (WeChat) Import(input Input) (Result, error) {
	records, err := cnWeChatRecords(input.Content)
	if err != nil {
		return Result{}, err
	}
	table, ok := cnWeChatTable(records)
	if !ok {
		return Result{}, fmt.Errorf("wechat: 未找到微信支付账单表头（需含交易时间、交易类型、交易对方、收/支、金额(元)）")
	}

	dateColumn := cnColumnContaining(table.header, "交易时间")
	payeeColumn := cnColumnContaining(table.header, "交易对方")
	goodsColumn := cnColumnContaining(table.header, "商品")
	directionColumn := cnColumnContaining(table.header, "收/支")
	amountColumn := cnColumnContaining(table.header, "金额(元)", "金额（元）", "金额")
	statusColumn := cnColumnContaining(table.header, "当前状态", "交易状态")
	methodColumn := cnColumnContaining(table.header, "支付方式")

	main := cnOption(input.Mapping, "Assets:WeChatPay", "account", "main_account")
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
		if cnWeChatSkip(direction, cnCell(row, statusColumn)) {
			continue
		}
		date, err := cnDate(cnCell(row, dateColumn))
		if err != nil {
			return Result{}, fmt.Errorf("wechat 第 %d 行: %w", line, err)
		}
		amount, err := cnAmount(cnCell(row, amountColumn))
		if err != nil {
			return Result{}, fmt.Errorf("wechat 第 %d 行: %w", line, err)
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

// cnWeChatRecords decodes a WeChat statement from either a ZIP-based XLSX
// workbook (detected by its PK\x03\x04 magic) or a UTF-8/GBK CSV export.
func cnWeChatRecords(content string) ([][]string, error) {
	if strings.HasPrefix(content, "PK\x03\x04") {
		rows, err := readXLSXRows([]byte(content))
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			for index, cell := range row {
				row[index] = strings.TrimSpace(cell)
			}
		}
		return rows, nil
	}
	decoded, err := cnDecode(content)
	if err != nil {
		return nil, err
	}
	return cnRecords(decoded)
}

// cnWeChatTable locates the WeChat Pay header row: it always names 交易类型 and
// 金额(元), which keeps it disjoint from the Alipay export.
func cnWeChatTable(records [][]string) (cnTable, bool) {
	return cnFindTable(records, func(header []string) bool {
		if cnColumnContaining(header, "交易时间") < 0 {
			return false
		}
		if cnColumn(header, "交易类型") < 0 {
			return false
		}
		if cnColumn(header, "交易对方") < 0 {
			return false
		}
		if cnColumnContaining(header, "收/支") < 0 {
			return false
		}
		return cnColumnContaining(header, "金额(元)", "金额（元）") >= 0
	})
}

// cnWeChatSkip reports whether a WeChat row is a neutral transaction (不计收支)
// or carries a failed/cancelled status.
func cnWeChatSkip(direction, status string) bool {
	if cnContainsAny(direction, "不计收支", "中性", "/") {
		return true
	}
	return cnContainsAny(status, "失败", "已取消", "已关闭", "交易关闭")
}
