// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package reconcile

import (
	"math/big"
	"testing"

	"orangecount/internal/authoring"
	"orangecount/internal/ledger"
)

func testAmount(raw string) *big.Rat {
	value, ok := new(big.Rat).SetString(raw)
	if !ok {
		panic("bad test amount: " + raw)
	}
	return value
}

// ledgerTxn builds an evaluated ledger transaction with two postings.
func ledgerTxn(date, payee, narration, account, amount, currency string) ledger.EntryRecord {
	dateParts := struct{ y, m, d int }{}
	if len(date) == 10 {
		dateParts.y = int(date[0]-'0')*1000 + int(date[1]-'0')*100 + int(date[2]-'0')*10 + int(date[3]-'0')
		dateParts.m = int(date[5]-'0')*10 + int(date[6]-'0')
		dateParts.d = int(date[8]-'0')*10 + int(date[9]-'0')
	}
	ledgerDate := ledger.Date{Year: dateParts.y, Month: dateParts.m, Day: dateParts.d, Raw: date}
	units := &ledger.Amount{
		Number:   ledger.Number{Raw: amount, Rat: testAmount(amount)},
		Currency: currency,
	}
	counter := &ledger.Amount{
		Number:   ledger.Number{Raw: "0", Rat: big.NewRat(0, 1)},
		Currency: currency,
	}
	transaction := ledger.Transaction{
		Date:      ledgerDate,
		Payee:     payee,
		Narration: narration,
		Postings: []ledger.Posting{
			{Account: account, Units: units},
			{Account: "Equity:Opening-Balances", Units: counter},
		},
	}
	return ledger.EntryRecord{Date: ledgerDate, Directive: transaction}
}

func statementEntry(date, amount, currency, payee, narration, comment string) authoring.Entry {
	return authoring.Entry{
		Type:      "transaction",
		Date:      date,
		Amount:    amount,
		Currency:  currency,
		Payee:     payee,
		Narration: narration,
		Comment:   comment,
	}
}

func TestReconcileExactMatch(t *testing.T) {
	evaluation := ledger.Evaluation{
		Entries: []ledger.EntryRecord{
			ledgerTxn("2026-01-05", "星巴克", "咖啡", "Expenses:Food:Coffee", "-35.00", "CNY"),
		},
	}
	sources := []Source{{
		Path:      "wechat.csv",
		AdapterID: "wechat",
		Entries: []authoring.Entry{
			statementEntry("2026-01-05", "-35.00", "CNY", "星巴克", "咖啡", "# method:微信零钱"),
		},
	}}

	report := Reconcile(evaluation, sources, Options{})

	if report.Summary.TotalRawItems != 1 || report.Summary.UniqueStatementItems != 1 {
		t.Fatalf("unexpected summary: %+v", report.Summary)
	}
	if report.Summary.CrossChannelDeduped != 0 {
		t.Fatalf("expected no dedupe, got %d", report.Summary.CrossChannelDeduped)
	}
	if report.Summary.MatchedCount != 1 || report.Summary.MissingCount != 0 || report.Summary.ExtraCount != 0 {
		t.Fatalf("unexpected counts: %+v", report.Summary)
	}
	if len(report.Matched) != 1 {
		t.Fatalf("expected 1 match, got %d", len(report.Matched))
	}
	match := report.Matched[0]
	if match.DateDeltaDays != 0 {
		t.Fatalf("expected delta 0, got %d", match.DateDeltaDays)
	}
	if match.Statement.Amount != "35" || match.Statement.Direction != DirectionExpense {
		t.Fatalf("unexpected statement: %+v", match.Statement)
	}
	if match.Statement.PaymentMethod != "微信零钱" {
		t.Fatalf("unexpected payment method: %q", match.Statement.PaymentMethod)
	}
	if match.LedgerPayee != "星巴克" || match.LedgerAccounts[0] != "Expenses:Food:Coffee" {
		t.Fatalf("unexpected ledger match: %+v", match)
	}
	if report.Summary.DateRangeFrom != "2026-01-05" || report.Summary.DateRangeTo != "2026-01-05" {
		t.Fatalf("unexpected range: %+v", report.Summary)
	}
}

func TestReconcileDateWindowTwoDays(t *testing.T) {
	evaluation := ledger.Evaluation{
		Entries: []ledger.EntryRecord{
			ledgerTxn("2026-01-05", "地铁", "通勤", "Expenses:Transport", "-6.00", "CNY"),
			ledgerTxn("2026-01-09", "书店", "图书", "Expenses:Books", "-88.00", "CNY"),
		},
	}
	sources := []Source{{
		Path:      "wechat.csv",
		AdapterID: "wechat",
		Entries: []authoring.Entry{
			// ledger date 2026-01-05, statement 2026-01-07 -> delta +2
			statementEntry("2026-01-07", "-6.00", "CNY", "地铁", "通勤", ""),
			// ledger date 2026-01-09, statement 2026-01-13 -> delta +4, outside window
			statementEntry("2026-01-13", "-88.00", "CNY", "书店", "图书", ""),
		},
	}}

	report := Reconcile(evaluation, sources, Options{})

	if report.Summary.MatchedCount != 1 || report.Summary.MissingCount != 1 {
		t.Fatalf("unexpected counts: %+v", report.Summary)
	}
	if report.Matched[0].DateDeltaDays != 2 {
		t.Fatalf("expected delta 2, got %d", report.Matched[0].DateDeltaDays)
	}
	if len(report.Missing) != 1 || report.Missing[0].Payee != "书店" {
		t.Fatalf("unexpected missing: %+v", report.Missing)
	}

	// Widening the window accepts the second item as well.
	wide := Reconcile(evaluation, sources, Options{DateWindowDays: 5})
	if wide.Summary.MatchedCount != 2 || wide.Summary.MissingCount != 0 {
		t.Fatalf("expected 2 matches with wide window: %+v", wide.Summary)
	}
}

func TestReconcileWechatCgbCreditDedup(t *testing.T) {
	evaluation := ledger.Evaluation{
		Entries: []ledger.EntryRecord{
			ledgerTxn("2026-02-10", "美团", "外卖", "Expenses:Food:Delivery", "-58.50", "CNY"),
		},
	}
	sources := []Source{
		{
			Path:      "wechat.csv",
			AdapterID: "wechat",
			Entries: []authoring.Entry{
				statementEntry("2026-02-10", "-58.50", "CNY", "美团", "外卖订单", "# method:广发信用卡"),
			},
		},
		{
			Path:      "cgb-credit.csv",
			AdapterID: "cgb-credit",
			Entries: []authoring.Entry{
				statementEntry("2026-02-11", "-58.50", "CNY", "财付通-美团", "信用卡消费", ""),
			},
		},
	}

	report := Reconcile(evaluation, sources, Options{})

	if report.Summary.TotalRawItems != 2 {
		t.Fatalf("expected 2 raw items, got %d", report.Summary.TotalRawItems)
	}
	if report.Summary.CrossChannelDeduped != 1 || report.Summary.UniqueStatementItems != 1 {
		t.Fatalf("expected one deduped item: %+v", report.Summary)
	}
	if len(report.DedupedPairs) != 1 {
		t.Fatalf("expected 1 deduped pair, got %d", len(report.DedupedPairs))
	}
	pair := report.DedupedPairs[0]
	if pair.Kept.AdapterID != "wechat" {
		t.Fatalf("expected wallet item kept, got %q", pair.Kept.AdapterID)
	}
	if pair.Dropped.AdapterID != "cgb-credit" {
		t.Fatalf("expected credit item dropped, got %q", pair.Dropped.AdapterID)
	}
	if len(pair.Kept.MergedFrom) != 2 || pair.Kept.MergedFrom[0] != "cgb-credit" || pair.Kept.MergedFrom[1] != "wechat" {
		t.Fatalf("unexpected merged channels: %+v", pair.Kept.MergedFrom)
	}
	if pair.Kept.Payee != "美团" || pair.Kept.Narration != "外卖订单" {
		t.Fatalf("expected wallet payee/narration kept: %+v", pair.Kept)
	}
	if report.Summary.MatchedCount != 1 || report.Summary.MissingCount != 0 {
		t.Fatalf("expected the merged item to match: %+v", report.Summary)
	}
	if report.Matched[0].Statement.AdapterID != "wechat" {
		t.Fatalf("expected merged item to match ledger: %+v", report.Matched[0].Statement)
	}
}

func TestReconcileAlipayCmbCreditDedup(t *testing.T) {
	evaluation := ledger.Evaluation{
		Entries: []ledger.EntryRecord{
			ledgerTxn("2026-03-01", "盒马", "生鲜", "Expenses:Food:Groceries", "-123.45", "CNY"),
		},
	}
	sources := []Source{
		{
			Path:      "alipay.csv",
			AdapterID: "alipay",
			Entries: []authoring.Entry{
				statementEntry("2026-03-01", "-123.45", "CNY", "盒马", "生鲜采购", "# method:招商银行信用卡"),
			},
		},
		{
			Path:      "cmb-credit.csv",
			AdapterID: "cmb-credit",
			Entries: []authoring.Entry{
				statementEntry("2026-03-02", "-123.45", "CNY", "支付宝-盒马", "信用卡支付", ""),
			},
		},
	}

	report := Reconcile(evaluation, sources, Options{})

	if report.Summary.CrossChannelDeduped != 1 || report.Summary.UniqueStatementItems != 1 {
		t.Fatalf("expected one deduped item: %+v", report.Summary)
	}
	if len(report.DedupedPairs) != 1 {
		t.Fatalf("expected 1 deduped pair, got %d", len(report.DedupedPairs))
	}
	pair := report.DedupedPairs[0]
	if pair.Kept.AdapterID != "alipay" || pair.Dropped.AdapterID != "cmb-credit" {
		t.Fatalf("unexpected pair direction: %+v", pair)
	}
	if report.Summary.MatchedCount != 1 {
		t.Fatalf("expected merged item to match: %+v", report.Summary)
	}
}

func TestReconcileDoesNotDedupeUnlinkedChannels(t *testing.T) {
	sources := []Source{
		{
			Path:      "wechat.csv",
			AdapterID: "wechat",
			Entries: []authoring.Entry{
				statementEntry("2026-02-10", "-58.50", "CNY", "美团", "外卖订单", "# method:零钱"),
			},
		},
		{
			Path:      "cgb-credit.csv",
			AdapterID: "cgb-credit",
			Entries: []authoring.Entry{
				statementEntry("2026-02-11", "-58.50", "CNY", "某商户", "线下消费", ""),
			},
		},
	}

	report := Reconcile(ledger.Evaluation{}, sources, Options{})
	if report.Summary.CrossChannelDeduped != 0 || report.Summary.UniqueStatementItems != 2 {
		t.Fatalf("expected no dedupe: %+v", report.Summary)
	}
	if len(report.DedupedPairs) != 0 {
		t.Fatalf("expected no deduped pairs: %+v", report.DedupedPairs)
	}
}

func TestReconcileMissingAndExtra(t *testing.T) {
	evaluation := ledger.Evaluation{
		Entries: []ledger.EntryRecord{
			// matches the statement item
			ledgerTxn("2026-04-02", "咖啡店", "拿铁", "Assets:Bank:Checking", "-28.00", "CNY"),
			// inside the date range but never hit by a statement item
			ledgerTxn("2026-04-03", "健身房", "月卡", "Assets:Bank:Checking", "-300.00", "CNY"),
			// outside the statement date range
			ledgerTxn("2026-05-20", "房租", "五月", "Assets:Bank:Checking", "-3000.00", "CNY"),
			// inside the range but on another account
			ledgerTxn("2026-04-04", "其他", "现金消费", "Assets:Cash", "-12.00", "CNY"),
		},
	}
	sources := []Source{{
		Path:      "wechat.csv",
		AdapterID: "wechat",
		Entries: []authoring.Entry{
			statementEntry("2026-04-02", "-28.00", "CNY", "咖啡店", "拿铁", ""),
			statementEntry("2026-04-05", "-99.00", "CNY", "未知商户", "漏记消费", ""),
		},
	}}

	report := Reconcile(evaluation, sources, Options{AccountFilter: "Assets:Bank"})

	if report.Summary.MatchedCount != 1 || report.Summary.MissingCount != 1 || report.Summary.ExtraCount != 1 {
		t.Fatalf("unexpected counts: %+v", report.Summary)
	}
	if len(report.Missing) != 1 || report.Missing[0].Payee != "未知商户" {
		t.Fatalf("unexpected missing: %+v", report.Missing)
	}
	if len(report.Extra) != 1 || report.Extra[0].Payee != "健身房" {
		t.Fatalf("unexpected extra: %+v", report.Extra)
	}
	if report.Summary.DateRangeFrom != "2026-04-02" || report.Summary.DateRangeTo != "2026-04-05" {
		t.Fatalf("unexpected range: %+v", report.Summary)
	}

	// Without an account filter no extra ledger items are collected.
	plain := Reconcile(evaluation, sources, Options{})
	if plain.Summary.ExtraCount != 0 {
		t.Fatalf("expected no extra without filter: %+v", plain.Summary)
	}
}

func TestReconcileRefundDirectionAndExactAmount(t *testing.T) {
	evaluation := ledger.Evaluation{
		Entries: []ledger.EntryRecord{
			ledgerTxn("2026-05-01", "京东", "退款", "Assets:Bank:Checking", "66.60", "CNY"),
		},
	}
	sources := []Source{{
		Path:      "wechat.csv",
		AdapterID: "wechat",
		Entries: []authoring.Entry{
			statementEntry("2026-05-01", "66.60", "CNY", "京东", "退款到零钱", ""),
		},
	}}

	report := Reconcile(evaluation, sources, Options{})
	if report.Summary.MatchedCount != 1 {
		t.Fatalf("expected refund match: %+v", report.Summary)
	}
	if report.Matched[0].Statement.Direction != DirectionRefund {
		t.Fatalf("expected refund direction, got %q", report.Matched[0].Statement.Direction)
	}
	if report.Matched[0].Statement.Amount != "66.6" {
		t.Fatalf("unexpected normalized amount: %q", report.Matched[0].Statement.Amount)
	}
}

func TestReconcileGreedyNearestDate(t *testing.T) {
	evaluation := ledger.Evaluation{
		Entries: []ledger.EntryRecord{
			ledgerTxn("2026-06-01", "A", "", "Assets:Bank:Checking", "-20.00", "CNY"),
			ledgerTxn("2026-06-03", "B", "", "Assets:Bank:Checking", "-20.00", "CNY"),
		},
	}
	sources := []Source{{
		Path:      "wechat.csv",
		AdapterID: "wechat",
		Entries: []authoring.Entry{
			statementEntry("2026-06-03", "-20.00", "CNY", "B", "", ""),
			statementEntry("2026-06-02", "-20.00", "CNY", "A", "", ""),
		},
	}}

	report := Reconcile(evaluation, sources, Options{})
	if report.Summary.MatchedCount != 2 || report.Summary.MissingCount != 0 {
		t.Fatalf("unexpected counts: %+v", report.Summary)
	}
	if report.Matched[0].Statement.Date != "2026-06-02" || report.Matched[0].LedgerDate != "2026-06-01" {
		t.Fatalf("expected nearest-first greedy match: %+v", report.Matched[0])
	}
	if report.Matched[0].DateDeltaDays != 1 {
		t.Fatalf("expected delta 1, got %d", report.Matched[0].DateDeltaDays)
	}
	if report.Matched[1].Statement.Date != "2026-06-03" || report.Matched[1].LedgerDate != "2026-06-03" {
		t.Fatalf("expected exact match for second item: %+v", report.Matched[1])
	}
}
