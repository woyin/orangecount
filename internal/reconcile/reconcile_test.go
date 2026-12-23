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
	if pair.Kept.AdapterID != "cgb-credit" {
		t.Fatalf("expected credit item kept, got %q", pair.Kept.AdapterID)
	}
	if pair.Dropped.AdapterID != "wechat" {
		t.Fatalf("expected wallet item dropped, got %q", pair.Dropped.AdapterID)
	}
	if len(pair.Kept.MergedFrom) != 2 || pair.Kept.MergedFrom[0] != "cgb-credit" || pair.Kept.MergedFrom[1] != "wechat" {
		t.Fatalf("unexpected merged channels: %+v", pair.Kept.MergedFrom)
	}
	if pair.Kept.Payee != "美团" || pair.Kept.Narration != "外卖订单" {
		t.Fatalf("expected wallet payee/narration written into credit item: %+v", pair.Kept)
	}
	if report.Summary.MatchedCount != 1 || report.Summary.MissingCount != 0 {
		t.Fatalf("expected the merged item to match: %+v", report.Summary)
	}
	if report.Matched[0].Statement.AdapterID != "cgb-credit" {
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
	if pair.Kept.AdapterID != "cmb-credit" || pair.Dropped.AdapterID != "alipay" {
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

func ledgerMultiTxn(date, payee, narration string, postings []ledger.Posting) ledger.EntryRecord {
	dateParts := struct{ y, m, d int }{}
	if len(date) == 10 {
		dateParts.y = int(date[0]-'0')*1000 + int(date[1]-'0')*100 + int(date[2]-'0')*10 + int(date[3]-'0')
		dateParts.m = int(date[5]-'0')*10 + int(date[6]-'0')
		dateParts.d = int(date[8]-'0')*10 + int(date[9]-'0')
	}
	ledgerDate := ledger.Date{Year: dateParts.y, Month: dateParts.m, Day: dateParts.d, Raw: date}
	return ledger.EntryRecord{
		Date: ledgerDate,
		Directive: ledger.Transaction{
			Date:      ledgerDate,
			Payee:     payee,
			Narration: narration,
			Postings:  postings,
		},
	}
}

func posting(account, amount, currency string) ledger.Posting {
	return ledger.Posting{
		Account: account,
		Units: &ledger.Amount{
			Number:   ledger.Number{Raw: amount, Rat: testAmount(amount)},
			Currency: currency,
		},
	}
}

func TestExtractPaymentMethodWithSpaces(t *testing.T) {
	cases := map[string]string{
		"# method: 广发银行信用卡(9999)":          "广发银行信用卡(9999)",
		"# method: 招商 银行信用卡; next=1":       "招商 银行信用卡",
		"# method: 广发银行信用卡(9999)\r\nother": "广发银行信用卡(9999)",
		"# other: x": "",
	}
	for comment, want := range cases {
		if got := extractPaymentMethod(comment); got != want {
			t.Fatalf("extractPaymentMethod(%q) = %q, want %q", comment, got, want)
		}
	}
}

func TestReconcileFiveCreditCardPostingSlots(t *testing.T) {
	postings := []ledger.Posting{
		posting("Liabilities:CreditCard:招行", "-10.00", "CNY"),
		posting("Liabilities:CreditCard:招行", "-20.00", "CNY"),
		posting("Liabilities:CreditCard:招行", "-30.00", "CNY"),
		posting("Liabilities:CreditCard:招行", "-40.00", "CNY"),
		posting("Liabilities:CreditCard:招行", "-50.00", "CNY"),
		posting("Expenses:Shopping", "150.00", "CNY"),
	}
	evaluation := ledger.Evaluation{
		Entries: []ledger.EntryRecord{
			ledgerMultiTxn("2026-07-10", "招行", "合并账单", postings),
		},
	}
	sources := []Source{{
		Path:      "cmb-credit.csv",
		AdapterID: "cmb-credit",
		Entries: []authoring.Entry{
			statementEntry("2026-07-10", "-10.00", "CNY", "商户A", "", ""),
			statementEntry("2026-07-10", "-20.00", "CNY", "商户B", "", ""),
			statementEntry("2026-07-10", "-30.00", "CNY", "商户C", "", ""),
			statementEntry("2026-07-10", "-40.00", "CNY", "商户D", "", ""),
			statementEntry("2026-07-10", "-50.00", "CNY", "商户E", "", ""),
		},
	}}

	report := Reconcile(evaluation, sources, Options{})
	if report.Summary.MatchedCount != 5 || report.Summary.MissingCount != 0 {
		t.Fatalf("expected 5 posting-level matches: %+v", report.Summary)
	}
	seen := map[string]bool{}
	for _, m := range report.Matched {
		seen[m.Statement.Amount] = true
	}
	for _, amount := range []string{"10", "20", "30", "40", "50"} {
		if !seen[amount] {
			t.Fatalf("missing posting match for amount %s: %+v", amount, report.Matched)
		}
	}
}

func TestReconcileFullRefundOffset(t *testing.T) {
	sources := []Source{{
		Path:      "wechat.csv",
		AdapterID: "wechat",
		Entries: []authoring.Entry{
			statementEntry("2026-06-01", "-50.00", "CNY", "美团(消费)", "外卖", ""),
			statementEntry("2026-06-05", "50.00", "CNY", "美团(退款)", "退款", ""),
		},
	}}
	report := Reconcile(ledger.Evaluation{}, sources, Options{})
	if report.Summary.OffsetRefundCount != 1 || len(report.OffsetRefunds) != 1 {
		t.Fatalf("expected 1 offset refund: %+v", report.Summary)
	}
	if report.Summary.MissingCount != 0 || len(report.Missing) != 0 {
		t.Fatalf("expected no missing after offset: %+v", report.Missing)
	}
	pair := report.OffsetRefunds[0]
	if pair.Expense.Direction != DirectionExpense || pair.Refund.Direction != DirectionRefund {
		t.Fatalf("unexpected offset pair: %+v", pair)
	}
}

func TestReconcilePartialRefundNetting(t *testing.T) {
	evaluation := ledger.Evaluation{
		Entries: []ledger.EntryRecord{
			ledgerTxn("2026-06-12", "京东", "购物", "Assets:Bank:Checking", "-144.18", "CNY"),
		},
	}
	sources := []Source{{
		Path:      "wechat.csv",
		AdapterID: "wechat",
		Entries: []authoring.Entry{
			statementEntry("2026-06-10", "-160.37", "CNY", "京东(消费)", "购物", ""),
			statementEntry("2026-06-11", "6.72", "CNY", "京东(退款)", "退款", ""),
			statementEntry("2026-06-12", "9.47", "CNY", "京东(退款)", "退款", ""),
		},
	}}
	report := Reconcile(evaluation, sources, Options{AccountFilter: "Assets:Bank"})
	if report.Summary.MatchedCount != 1 || report.Summary.MissingCount != 0 || report.Summary.ExtraCount != 0 {
		t.Fatalf("unexpected counts: %+v", report.Summary)
	}
	match := report.Matched[0]
	if match.Statement.Amount != "160.37" || match.DateDeltaDays != -2 {
		t.Fatalf("unexpected partial refund match: %+v", match)
	}
}

func TestReconcileCardPassthroughPeriodCoveredSuppressed(t *testing.T) {
	evaluation := ledger.Evaluation{
		Entries: []ledger.EntryRecord{
			ledgerTxn("2026-02-11", "超市", "日用", "Assets:Bank:Checking", "-10.00", "CNY"),
		},
	}
	sources := []Source{
		{
			Path:      "wechat.csv",
			AdapterID: "wechat",
			Entries: []authoring.Entry{
				statementEntry("2026-02-10", "-58.50", "CNY", "美团", "外卖", "# method: 广发银行信用卡(9999)"),
			},
		},
		{
			Path:      "cgb-credit.csv",
			AdapterID: "cgb-credit",
			Entries: []authoring.Entry{
				statementEntry("2026-02-11", "-10.00", "CNY", "超市", "日用", ""),
			},
		},
	}
	report := Reconcile(evaluation, sources, Options{})
	if report.Summary.DeferredCount != 0 {
		t.Fatalf("expected no deferred: %+v", report.Summary)
	}
	if report.Summary.MissingCount != 0 {
		t.Fatalf("expected wallet item suppressed, not missing: %+v", report.Missing)
	}
	if len(report.DedupedPairs) != 1 || report.DedupedPairs[0].Reason != cardPeriodReason {
		t.Fatalf("expected card_period_covered dedupe: %+v", report.DedupedPairs)
	}
}

func TestReconcileCardPassthroughOutsidePeriodDeferred(t *testing.T) {
	evaluation := ledger.Evaluation{
		Entries: []ledger.EntryRecord{
			ledgerTxn("2026-02-11", "超市", "日用", "Assets:Bank:Checking", "-10.00", "CNY"),
		},
	}
	sources := []Source{
		{
			Path:      "wechat.csv",
			AdapterID: "wechat",
			Entries: []authoring.Entry{
				statementEntry("2026-01-10", "-58.50", "CNY", "美团", "外卖", "# method: 广发银行信用卡(9999)"),
			},
		},
		{
			Path:      "cgb-credit.csv",
			AdapterID: "cgb-credit",
			Entries: []authoring.Entry{
				statementEntry("2026-02-11", "-10.00", "CNY", "超市", "日用", ""),
			},
		},
	}
	report := Reconcile(evaluation, sources, Options{})
	if report.Summary.DeferredCount != 1 || len(report.Deferred) != 1 {
		t.Fatalf("expected 1 deferred: %+v", report.Summary)
	}
	if report.Deferred[0].AdapterID != "wechat" {
		t.Fatalf("unexpected deferred item: %+v", report.Deferred[0])
	}
	if report.Summary.MissingCount != 0 {
		t.Fatalf("expected no missing: %+v", report.Missing)
	}

	excluded := Reconcile(ledger.Evaluation{}, sources[:1], Options{ExcludeCardPassthrough: true})
	if excluded.Summary.DeferredCount != 1 || excluded.Summary.MissingCount != 0 {
		t.Fatalf("expected excluded passthrough deferred: %+v", excluded.Summary)
	}
	if len(excluded.Deferred) != 1 || excluded.Deferred[0].AdapterID != "wechat" {
		t.Fatalf("unexpected excluded deferred: %+v", excluded.Deferred)
	}
}

func TestReconcileFromToClippingAndBalancingExtraSkipped(t *testing.T) {
	evaluation := ledger.Evaluation{
		Entries: []ledger.EntryRecord{
			ledgerTxn("2026-08-01", "月初", "", "Assets:Bank:Checking", "-10.00", "CNY"),
			ledgerTxn("2026-08-05", "咖啡", "", "Assets:Bank:Checking", "-20.00", "CNY"),
			ledgerTxn("2026-08-07", "额外", "周期内", "Assets:Bank:Checking", "-99.00", "CNY"),
			ledgerTxn("2026-08-20", "月末", "", "Assets:Bank:Checking", "-30.00", "CNY"),
			ledgerMultiTxn("2026-08-08", "月末调平", "配平", []ledger.Posting{
				posting("Assets:Bank:Checking", "-50.00", "CNY"),
				posting("Equity:CapitalBalancing", "50.00", "CNY"),
			}),
		},
	}
	sources := []Source{{
		Path:      "wechat.csv",
		AdapterID: "wechat",
		Entries: []authoring.Entry{
			statementEntry("2026-08-01", "-10.00", "CNY", "月初", "", ""),
			statementEntry("2026-08-05", "-20.00", "CNY", "咖啡", "", ""),
			statementEntry("2026-08-20", "-30.00", "CNY", "月末", "", ""),
		},
	}}
	report := Reconcile(evaluation, sources, Options{
		From:          "2026-08-05",
		To:            "2026-08-10",
		AccountFilter: "Assets:Bank",
	})
	if report.Summary.TotalRawItems != 1 || report.Summary.MatchedCount != 1 || report.Summary.MissingCount != 0 {
		t.Fatalf("unexpected clipped counts: %+v", report.Summary)
	}
	if report.Summary.ExtraCount != 1 || report.Extra[0].Payee != "额外" {
		t.Fatalf("expected only in-range non-balancing extra: %+v", report.Extra)
	}
}

func TestReconcileGatewayPrefixRefundOffset(t *testing.T) {
	sources := []Source{{
		Path:      "wechat.csv",
		AdapterID: "wechat",
		Entries: []authoring.Entry{
			statementEntry("2026-09-01", "-120.00", "CNY", "抖音支付-甲子商户", "消费", ""),
			statementEntry("2026-09-04", "120.00", "CNY", "抖音支付-乙子商户", "退款", ""),
		},
	}}
	report := Reconcile(ledger.Evaluation{}, sources, Options{})
	if report.Summary.OffsetRefundCount != 1 || len(report.OffsetRefunds) != 1 {
		t.Fatalf("expected 1 gateway prefix offset refund: %+v", report.Summary)
	}
	if report.Summary.MissingCount != 0 || len(report.Missing) != 0 {
		t.Fatalf("expected no missing after gateway offset: %+v", report.Missing)
	}
	pair := report.OffsetRefunds[0]
	if pair.Expense.Payee != "抖音支付-甲子商户" || pair.Refund.Payee != "抖音支付-乙子商户" {
		t.Fatalf("unexpected gateway offset pair: %+v", pair)
	}
}

func TestReconcileAmountDiffSmallTolerance(t *testing.T) {
	evaluation := ledger.Evaluation{
		Entries: []ledger.EntryRecord{
			ledgerTxn("2026-10-02", "便利店", "购物", "Assets:Bank:Checking", "-6.99", "CNY"),
		},
	}
	sources := []Source{{
		Path:      "wechat.csv",
		AdapterID: "wechat",
		Entries: []authoring.Entry{
			statementEntry("2026-10-02", "-6.90", "CNY", "便利店", "购物", ""),
		},
	}}
	report := Reconcile(evaluation, sources, Options{AccountFilter: "Assets:Bank"})
	if report.Summary.AmountDiffCount != 1 || len(report.AmountDiffs) != 1 {
		t.Fatalf("expected 1 amount diff: %+v", report.Summary)
	}
	if report.Summary.MissingCount != 0 || report.Summary.ExtraCount != 0 {
		t.Fatalf("expected both sides removed from missing/extra: %+v", report.Summary)
	}
	diff := report.AmountDiffs[0]
	if diff.Diff != "-0.09" {
		t.Fatalf("expected diff -0.09, got %q", diff.Diff)
	}
	if diff.LedgerAmount != "6.99" || diff.Currency != "CNY" || diff.DateDeltaDays != 0 {
		t.Fatalf("unexpected amount diff item: %+v", diff)
	}
}

func TestReconcileAmountDiffOutsideTolerance(t *testing.T) {
	evaluation := ledger.Evaluation{
		Entries: []ledger.EntryRecord{
			ledgerTxn("2026-10-02", "便利店", "购物", "Assets:Bank:Checking", "-8.00", "CNY"),
		},
	}
	sources := []Source{{
		Path:      "wechat.csv",
		AdapterID: "wechat",
		Entries: []authoring.Entry{
			statementEntry("2026-10-02", "-6.90", "CNY", "便利店", "购物", ""),
		},
	}}
	report := Reconcile(evaluation, sources, Options{AccountFilter: "Assets:Bank"})
	if report.Summary.AmountDiffCount != 0 || len(report.AmountDiffs) != 0 {
		t.Fatalf("expected no amount diff beyond 1.00 tolerance: %+v", report.AmountDiffs)
	}
	if report.AmountDiffs == nil {
		t.Fatalf("expected non-nil amount diffs slice")
	}
	if report.Summary.MissingCount != 1 || report.Summary.ExtraCount != 1 {
		t.Fatalf("expected unmatched item to stay in missing/extra: %+v", report.Summary)
	}
}
