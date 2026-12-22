// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orangecount/internal/reconcile"
)

func TestRunReconcileEndToEndAndReadOnly(t *testing.T) {
	dir := t.TempDir()
	ledgerPath := filepath.Join(dir, "main.bean")
	ledgerText := `option "operating_currency" "CNY"
2026-01-01 open Assets:WeChatPay CNY
2026-01-01 open Liabilities:CreditCard:CGB CNY
2026-01-01 open Expenses:Food CNY

2026-12-20 * "Coffee Shop" "Americano"
  Expenses:Food 43.90 CNY
  Liabilities:CreditCard:CGB -43.90 CNY
`
	if err := os.WriteFile(ledgerPath, []byte(ledgerText), 0o600); err != nil {
		t.Fatal(err)
	}
	wechatPath := filepath.Join(dir, "wechat.csv")
	wechatCSV := "微信支付账单明细\n交易时间,交易类型,交易对方,商品,收/支,金额(元),支付方式,当前状态,交易单号,商户单号,备注\n" +
		"2026-12-20 09:00:00,商户消费,Coffee Shop,Americano,支出,¥43.90,广发银行信用卡(1036),支付成功,1,1,\n" +
		"2026-12-21 12:00:00,商户消费,Noodle House,Lunch,支出,¥28.00,零钱,支付成功,2,2,\n"
	if err := os.WriteFile(wechatPath, []byte(wechatCSV), 0o600); err != nil {
		t.Fatal(err)
	}
	cgbPath := filepath.Join(dir, "cgb.csv")
	cgbCSV := "交易日期,交易描述,记账金额,币种\n2026-12-20,财付通-Coffee Shop,43.90,CNY\n"
	if err := os.WriteFile(cgbPath, []byte(cgbCSV), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := run([]string{"reconcile", "--format", "json", ledgerPath, wechatPath, cgbPath}, &out, &errOut)
	if code != 0 {
		t.Fatalf("reconcile exit=%d stderr=%s", code, errOut.String())
	}
	var rep reconcile.Report
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("decode json: %v\nbody=%s", err, out.String())
	}
	if rep.Summary.TotalRawItems != 3 || rep.Summary.CrossChannelDeduped != 1 || rep.Summary.UniqueStatementItems != 2 {
		t.Fatalf("unexpected summary: %+v", rep.Summary)
	}
	if rep.Summary.MatchedCount != 1 || rep.Summary.MissingCount != 1 {
		t.Fatalf("unexpected match/missing counts: %+v", rep.Summary)
	}
	after, err := os.ReadFile(ledgerPath)
	if err != nil || string(after) != ledgerText {
		t.Fatalf("reconcile must never modify ledger")
	}

	out.Reset()
	errOut.Reset()
	if code := run([]string{"reconcile", "--only-missing", ledgerPath, wechatPath, cgbPath}, &out, &errOut); code != 0 {
		t.Fatalf("text reconcile exit=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Missing in Ledger (1)") || !strings.Contains(out.String(), "Noodle House") {
		t.Fatalf("unexpected text output:\n%s", out.String())
	}
}

func TestRunReconcileValidationErrors(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"reconcile", "only-one.bean"}, &out, &errOut); code != 2 {
		t.Fatalf("missing statement exit=%d want 2", code)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"reconcile", "--format", "xml", "a.bean", "b.csv"}, &out, &errOut); code != 2 {
		t.Fatalf("invalid format exit=%d want 2", code)
	}
}
