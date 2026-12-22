// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package importer

import (
	"reflect"
	"strings"
	"testing"

	"orangecount/internal/authoring"
	"orangecount/internal/ledger"
)

const (
	cnAlipayHeader = "交易号,商家订单号,交易创建时间,付款时间,交易对方,商品名称,金额（元）,收/支,交易状态,资金状态"
	cnWeChatHeader = "交易时间,交易类型,交易对方,商品,收/支,金额(元),支付方式,当前状态,交易单号,商户单号,备注"
	cnCMBHeader    = "交易日,记账日,交易摘要,人民币金额,卡号后四位"
	cnCGBHeader    = "交易日期,交易描述,记账金额,币种"
	cnGenericCSV   = "date,payee,account,amount,currency,narration\n2000-01-03,Cafe,Assets:Cash,5,USD,Lunch\n"
)

func cnTestDecimal(t *testing.T, raw string) ledger.Decimal {
	t.Helper()
	value, err := ledger.ParseDecimal(raw)
	if err != nil {
		t.Fatalf("ParseDecimal(%q): %v", raw, err)
	}
	return value
}

func TestCNImporterDescriptors(t *testing.T) {
	cases := []struct {
		importer Importer
		id       string
		label    string
	}{
		{NewAlipay(), "alipay", "Alipay CSV (支付宝账单)"},
		{NewWeChat(), "wechat", "WeChat Pay CSV (微信支付账单)"},
		{NewCMBCredit(), "cmb-credit", "CMB Credit Card CSV (招行信用卡)"},
		{NewCGBCredit(), "cgb-credit", "CGB Credit Card CSV (广发信用卡)"},
	}
	for _, tc := range cases {
		descriptor := tc.importer.Descriptor()
		if descriptor.ID != tc.id {
			t.Errorf("id=%q want %q", descriptor.ID, tc.id)
		}
		if descriptor.Label != tc.label {
			t.Errorf("%s label=%q want %q", tc.id, descriptor.Label, tc.label)
		}
		if !reflect.DeepEqual(descriptor.Extensions, []string{".csv"}) {
			t.Errorf("%s extensions=%v want [.csv]", tc.id, descriptor.Extensions)
		}
		if err := descriptor.Validate(); err != nil {
			t.Errorf("%s descriptor invalid: %v", tc.id, err)
		}
		if descriptor.OutputExtension != ".bean" {
			t.Errorf("%s output extension=%q want .bean", tc.id, descriptor.OutputExtension)
		}
	}
}

func TestCNImporterDetectPositiveAndNegative(t *testing.T) {
	alipay := "支付宝交易记录明细查询\n" + cnAlipayHeader + "\n"
	wechat := "微信支付账单明细\n" + cnWeChatHeader + "\n"
	cmb := cnCMBHeader + "\n"
	cgb := cnCGBHeader + "\n"

	positives := []struct {
		name     string
		importer Importer
		content  string
	}{
		{"alipay", NewAlipay(), alipay},
		{"alipay-bom", NewAlipay(), "\ufeff" + alipay},
		{"wechat", NewWeChat(), wechat},
		{"wechat-bom", NewWeChat(), "\ufeff" + wechat},
		{"cmb", NewCMBCredit(), cmb},
		{"cgb", NewCGBCredit(), cgb},
	}
	for _, tc := range positives {
		if !tc.importer.Detect(DetectInput{Path: "statement.csv", Content: tc.content}) {
			t.Errorf("%s: Detect rejected its own statement", tc.name)
		}
		// A file name without an extension still relies on the header signature.
		if !tc.importer.Detect(DetectInput{Path: "", Content: tc.content}) {
			t.Errorf("%s: Detect rejected extension-less content", tc.name)
		}
	}

	negatives := []struct {
		name     string
		importer Importer
		input    DetectInput
	}{
		{"alipay-wechat-header", NewAlipay(), DetectInput{Path: "a.csv", Content: wechat}},
		{"alipay-cmb-header", NewAlipay(), DetectInput{Path: "a.csv", Content: cmb}},
		{"alipay-generic-csv", NewAlipay(), DetectInput{Path: "a.csv", Content: cnGenericCSV}},
		{"alipay-empty", NewAlipay(), DetectInput{Path: "a.csv", Content: ""}},
		{"alipay-wrong-extension", NewAlipay(), DetectInput{Path: "a.txt", Content: alipay}},
		{"wechat-alipay-header", NewWeChat(), DetectInput{Path: "a.csv", Content: alipay}},
		{"wechat-generic-csv", NewWeChat(), DetectInput{Path: "a.csv", Content: cnGenericCSV}},
		{"wechat-wrong-extension", NewWeChat(), DetectInput{Path: "a.txt", Content: wechat}},
		{"cmb-cgb-header", NewCMBCredit(), DetectInput{Path: "a.csv", Content: cgb}},
		{"cmb-generic-csv", NewCMBCredit(), DetectInput{Path: "a.csv", Content: cnGenericCSV}},
		{"cgb-cmb-header", NewCGBCredit(), DetectInput{Path: "a.csv", Content: cmb}},
		{"cgb-generic-csv", NewCGBCredit(), DetectInput{Path: "a.csv", Content: cnGenericCSV}},
		{"cgb-wrong-extension", NewCGBCredit(), DetectInput{Path: "a.txt", Content: cgb}},
	}
	for _, tc := range negatives {
		if tc.importer.Detect(tc.input) {
			t.Errorf("%s: Detect accepted unrelated input", tc.name)
		}
	}
}

func TestAlipayImportSkipsPreambleAndBOM(t *testing.T) {
	content := "\ufeff支付宝交易记录明细查询\n账号:test@example.com\n" + cnAlipayHeader + "\n" +
		"20240301001,ORD1,2024-03-01 12:00:00,2024-03-01 12:00:05,美团,午餐,12.50,支出,交易成功,已支出\n" +
		"20240301002,ORD2,2024-03-01 18:00:00,2024-03-01 18:00:05,张三,转账,100.00,收入,交易成功,已收入\n" +
		"20240301003,ORD3,2024-03-02 09:00:00,2024-03-02 09:00:05,余额宝,转入,50.00,不计收支,交易成功,不计收支\n" +
		"20240301004,ORD4,2024-03-03 09:00:00,2024-03-03 09:00:05,某店,未付款订单,30.00,支出,交易关闭,已支出\n" +
		"20240301005,ORD5,2024-03-04 09:00:00,2024-03-04 09:00:05,某店,失败订单,20.00,支出,交易失败,已支出\n"
	result, err := Alipay{}.Import(Input{Path: "alipay.csv", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	if result.Source != "" {
		t.Fatalf("importer must emit entries, got source %q", result.Source)
	}
	want := []authoring.Entry{
		cnTransaction("2024-03-01", "美团", "午餐",
			cnPosting("Expenses:Uncategorized", cnTestDecimal(t, "12.50"), "CNY"),
			cnPosting("Assets:Alipay", cnTestDecimal(t, "-12.50"), "CNY")),
		cnTransaction("2024-03-01", "张三", "转账",
			cnPosting("Assets:Alipay", cnTestDecimal(t, "100"), "CNY"),
			cnPosting("Income:Uncategorized", cnTestDecimal(t, "-100"), "CNY")),
	}
	if !reflect.DeepEqual(result.Entries, want) {
		t.Fatalf("entries=%+v\nwant=%+v", result.Entries, want)
	}
	if err := result.Validate(); err != nil {
		t.Fatalf("result invalid: %v", err)
	}
	source, err := result.CanonicalSource()
	if err != nil {
		t.Fatalf("canonical source: %v", err)
	}
	if !strings.Contains(source, "Assets:Alipay -12.5 CNY") {
		t.Fatalf("canonical source missing alipay posting: %s", source)
	}
}

func TestAlipayImportHonorsAccountOverride(t *testing.T) {
	content := cnAlipayHeader + "\n" +
		"20240301001,ORD1,2024-03-01 12:00:00,2024-03-01 12:00:05,美团,午餐,12.50,支出,交易成功,已支出\n"
	result, err := Alipay{}.Import(Input{Path: "alipay.csv", Content: content, Mapping: map[string]string{"account": "Assets:Bank:Alipay"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Entries) != 1 {
		t.Fatalf("entries=%d want 1", len(result.Entries))
	}
	if got := result.Entries[0].Postings[1].Account; got != "Assets:Bank:Alipay" {
		t.Fatalf("main account=%q want Assets:Bank:Alipay", got)
	}
}

func TestAlipayImportRejectsInvalidUTF8(t *testing.T) {
	content := string([]byte{0xff, 0xfe, 0x00, 0x41}) + cnAlipayHeader
	if (Alipay{}).Detect(DetectInput{Path: "alipay.csv", Content: content}) {
		t.Fatal("Detect accepted non UTF-8 content")
	}
	_, err := Alipay{}.Import(Input{Path: "alipay.csv", Content: content})
	if err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("err=%v want UTF-8 hint", err)
	}
}

func TestWeChatImportStripsCurrencyAndSkipsNeutralRows(t *testing.T) {
	content := "微信支付账单明细\n----------------------\n" + cnWeChatHeader + "\n" +
		"2024-03-01 12:00:00,商户消费,美团,午餐,支出,¥12.34,零钱,支付成功,4200001,1001,\n" +
		"2024-03-02 08:00:00,微信红包,李四,红包,收入,￥5.00,零钱,已存入零钱,4200002,1002,\n" +
		"2024-03-03 09:00:00,零钱提现,工商银行,提现,/,￥200.00,零钱,提现已到账,4200003,1003,\n" +
		"2024-03-04 10:00:00,商户消费,某店,已取消订单,支出,¥9.90,零钱,已取消,4200004,1004,\n" +
		"2024-03-05 11:00:00,商户消费,某店,失败订单,支出,¥3.30,零钱,支付失败,4200005,1005,\n"
	result, err := WeChat{}.Import(Input{Path: "wechat.csv", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	want := []authoring.Entry{
		cnTransaction("2024-03-01", "美团", "午餐",
			cnPosting("Expenses:Uncategorized", cnTestDecimal(t, "12.34"), "CNY"),
			cnPosting("Assets:WeChatPay", cnTestDecimal(t, "-12.34"), "CNY")),
		cnTransaction("2024-03-02", "李四", "红包",
			cnPosting("Assets:WeChatPay", cnTestDecimal(t, "5"), "CNY"),
			cnPosting("Income:Uncategorized", cnTestDecimal(t, "-5"), "CNY")),
	}
	if !reflect.DeepEqual(result.Entries, want) {
		t.Fatalf("entries=%+v\nwant=%+v", result.Entries, want)
	}
	if _, err := result.CanonicalSource(); err != nil {
		t.Fatalf("canonical source: %v", err)
	}
}

func TestWeChatImportRejectsNonStatement(t *testing.T) {
	_, err := WeChat{}.Import(Input{Path: "wechat.csv", Content: cnGenericCSV})
	if err == nil {
		t.Fatal("Import accepted a generic CSV")
	}
}

func TestCMBCreditImportDirection(t *testing.T) {
	content := "招商银行信用卡账单\n" + cnCMBHeader + "\n" +
		"2024-03-01,2024-03-02,超市消费,88.80,1234\n" +
		"2024-03-05,2024-03-05,还款,-1000.00,1234\n" +
		"2024/3/2,2024/3/3,咖啡,0.00,1234\n"
	result, err := CMBCredit{}.Import(Input{Path: "cmb.csv", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	want := []authoring.Entry{
		cnTransaction("2024-03-01", "", "超市消费",
			cnPosting("Expenses:Uncategorized", cnTestDecimal(t, "88.80"), "CNY"),
			cnPosting("Liabilities:CreditCard:CMB", cnTestDecimal(t, "-88.80"), "CNY")),
		cnTransaction("2024-03-05", "", "还款",
			cnPosting("Liabilities:CreditCard:CMB", cnTestDecimal(t, "1000"), "CNY"),
			cnPosting("Equity:Imported", cnTestDecimal(t, "-1000"), "CNY")),
	}
	if !reflect.DeepEqual(result.Entries, want) {
		t.Fatalf("entries=%+v\nwant=%+v", result.Entries, want)
	}
	if _, err := result.CanonicalSource(); err != nil {
		t.Fatalf("canonical source: %v", err)
	}
}

func TestCGBCreditImportCurrencyAndDirection(t *testing.T) {
	content := cnCGBHeader + "\n" +
		"2024-03-01,Amazon,12.99,美元\n" +
		"2024-03-02,还款,-50,\n" +
		"20240303,广发商城,200.00,人民币\n"
	result, err := CGBCredit{}.Import(Input{Path: "cgb.csv", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	want := []authoring.Entry{
		cnTransaction("2024-03-01", "", "Amazon",
			cnPosting("Expenses:Uncategorized", cnTestDecimal(t, "12.99"), "USD"),
			cnPosting("Liabilities:CreditCard:CGB", cnTestDecimal(t, "-12.99"), "USD")),
		cnTransaction("2024-03-02", "", "还款",
			cnPosting("Liabilities:CreditCard:CGB", cnTestDecimal(t, "50"), "CNY"),
			cnPosting("Equity:Imported", cnTestDecimal(t, "-50"), "CNY")),
		cnTransaction("2024-03-03", "", "广发商城",
			cnPosting("Expenses:Uncategorized", cnTestDecimal(t, "200"), "CNY"),
			cnPosting("Liabilities:CreditCard:CGB", cnTestDecimal(t, "-200"), "CNY")),
	}
	if !reflect.DeepEqual(result.Entries, want) {
		t.Fatalf("entries=%+v\nwant=%+v", result.Entries, want)
	}
	if _, err := result.CanonicalSource(); err != nil {
		t.Fatalf("canonical source: %v", err)
	}
}

func TestCNImportersReportMalformedRows(t *testing.T) {
	badDate := cnCGBHeader + "\nnot-a-date,午餐,10.00,CNY\n"
	if _, err := (CGBCredit{}).Import(Input{Path: "cgb.csv", Content: badDate}); err == nil || !strings.Contains(err.Error(), "cgb-credit 第 2 行") {
		t.Fatalf("bad date err=%v", err)
	}
	badAmount := cnCMBHeader + "\n2024-03-01,2024-03-01,消费,abc,1234\n"
	if _, err := (CMBCredit{}).Import(Input{Path: "cmb.csv", Content: badAmount}); err == nil || !strings.Contains(err.Error(), "cmb-credit 第 2 行") {
		t.Fatalf("bad amount err=%v", err)
	}
}
