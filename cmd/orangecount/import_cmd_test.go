// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orangecount/internal/importer"
)

const (
	importTestAlipay = "支付宝交易记录明细查询\n" +
		"交易号,商家订单号,交易创建时间,付款时间,交易对方,商品名称,金额（元）,收/支,交易状态,资金状态\n" +
		"20240301001,ORD1,2024-03-01 12:00:00,2024-03-01 12:00:05,美团,午餐,12.50,支出,交易成功,已支出\n"
	importTestWeChat = "微信支付账单明细\n----------------------\n" +
		"交易时间,交易类型,交易对方,商品,收/支,金额(元),支付方式,当前状态,交易单号,商户单号,备注\n" +
		"2024-03-01 12:00:00,商户消费,美团,午餐,支出,¥12.34,零钱,支付成功,4200001,1001,\n"
	importTestCMB = "招商银行信用卡账单\n" +
		"交易日,记账日,交易摘要,人民币金额,卡号后四位\n" +
		"2024-03-01,2024-03-02,超市消费,88.80,1234\n"
	importTestCGB = "交易日期,交易描述,记账金额,币种\n" +
		"2024-03-01,Amazon,12.99,美元\n"
	importTestGenericCSV = "date,payee,account,amount,currency,narration\n2000-01-03,Cafe,Assets:Cash,5,USD,Lunch\n"
)

func runImportCommand(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := runImport(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func writeImportFixture(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunImportListTextAndJSON(t *testing.T) {
	code, out, errOut := runImportCommand(t, "list")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{"alipay", "wechat", "cmb-credit", "cgb-credit", "csv", "beancount", "Alipay CSV (支付宝账单)", ".csv"} {
		if !strings.Contains(out, want) {
			t.Errorf("text list missing %q:\n%s", want, out)
		}
	}

	code, out, errOut = runImportCommand(t, "list", "--format", "json")
	if code != 0 {
		t.Fatalf("json exit=%d stderr=%q", code, errOut)
	}
	var descriptors []importer.Descriptor
	if err := json.Unmarshal([]byte(out), &descriptors); err != nil {
		t.Fatalf("json list is not a descriptor array: %v\n%s", err, out)
	}
	registered := importer.NewCoreRegistry().Descriptors()
	if len(descriptors) != len(registered) {
		t.Fatalf("json listed %d descriptors, registry has %d", len(descriptors), len(registered))
	}
	for index, descriptor := range descriptors {
		if descriptor.ID != registered[index].ID || descriptor.Label != registered[index].Label {
			t.Errorf("descriptor %d = %s/%s, want %s/%s", index, descriptor.ID, descriptor.Label, registered[index].ID, registered[index].Label)
		}
		if len(descriptor.Extensions) == 0 {
			t.Errorf("descriptor %s has no extensions", descriptor.ID)
		}
	}
}

func TestRunImportListRejectsBadArguments(t *testing.T) {
	if code, _, stderr := runImportCommand(t, "list", "--format", "xml"); code != 2 || !strings.Contains(stderr, "unsupported format") {
		t.Fatalf("bad format: exit=%d stderr=%q", code, stderr)
	}
	if code, _, _ := runImportCommand(t, "list", "extra"); code != 2 {
		t.Fatalf("extra positional: exit=%d want 2", code)
	}
	if code, _, _ := runImportCommand(t, "list", "--nope"); code != 2 {
		t.Fatalf("unknown flag: exit=%d want 2", code)
	}
}

func TestRunImportPreviewAutoDetectsCNAdapters(t *testing.T) {
	cases := []struct {
		name     string
		file     string
		content  string
		wantText []string
	}{
		{"alipay", "alipay.csv", importTestAlipay, []string{"Assets:Alipay", "美团", "2024-03-01"}},
		{"wechat", "wechat.csv", importTestWeChat, []string{"Assets:WeChatPay", "美团", "12.34"}},
		{"cmb-credit", "cmb.csv", importTestCMB, []string{"Liabilities:CreditCard:CMB", "88.8"}},
		{"cgb-credit", "cgb.csv", importTestCGB, []string{"Liabilities:CreditCard:CGB", "USD", "12.99"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeImportFixture(t, tc.file, tc.content)
			code, out, errOut := runImportCommand(t, "preview", path)
			if code != 0 {
				t.Fatalf("exit=%d stderr=%q", code, errOut)
			}
			if out == "" {
				t.Fatal("preview wrote nothing to stdout")
			}
			for _, want := range tc.wantText {
				if !strings.Contains(out, want) {
					t.Errorf("preview output missing %q:\n%s", want, out)
				}
			}
			if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 1 {
				t.Errorf("preview must not write files: entries=%v err=%v", entries, err)
			}
		})
	}
}

func TestRunImportPreviewAutoDetectsGenericCSVAndBeancount(t *testing.T) {
	csvPath := writeImportFixture(t, "generic.csv", importTestGenericCSV)
	code, out, errOut := runImportCommand(t, "preview", csvPath)
	if code != 0 || !strings.Contains(out, "Cafe") {
		t.Fatalf("generic csv exit=%d out=%q stderr=%q", code, out, errOut)
	}

	bean := "2000-01-01 open Assets:Cash USD\n2000-01-01 open Equity:Opening USD\n"
	beanPath := writeImportFixture(t, "opening.bean", bean)
	code, out, errOut = runImportCommand(t, "preview", beanPath)
	if code != 0 || out != bean {
		t.Fatalf("beancount passthrough exit=%d out=%q stderr=%q", code, out, errOut)
	}
}

func TestRunImportPreviewExplicitAdapter(t *testing.T) {
	// A generic .csv name would be detected as csv; --adapter wechat forces the
	// explicit adapter and must still succeed.
	path := writeImportFixture(t, "statement.csv", importTestWeChat)
	code, out, errOut := runImportCommand(t, "preview", "--adapter", "wechat", path)
	if code != 0 || !strings.Contains(out, "Assets:WeChatPay") {
		t.Fatalf("explicit wechat exit=%d out=%q stderr=%q", code, out, errOut)
	}

	generic := writeImportFixture(t, "generic.csv", importTestGenericCSV)
	code, out, errOut = runImportCommand(t, "preview", "--adapter", "csv", generic)
	if code != 0 || !strings.Contains(out, "Cafe") {
		t.Fatalf("explicit csv exit=%d out=%q stderr=%q", code, out, errOut)
	}

	// An adapter that does not recognize the content reports the reason.
	code, _, stderr := runImportCommand(t, "preview", "--adapter", "alipay", generic)
	if code != 1 || !strings.Contains(stderr, "alipay") {
		t.Fatalf("mismatched adapter exit=%d stderr=%q", code, stderr)
	}
}

func TestRunImportPreviewAccountOverride(t *testing.T) {
	path := writeImportFixture(t, "alipay.csv", importTestAlipay)
	code, out, errOut := runImportCommand(t, "preview", "--account", "Assets:Bank:Alipay", path)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "Assets:Bank:Alipay") {
		t.Fatalf("account override not applied:\n%s", out)
	}
	if strings.Contains(out, "Assets:Alipay ") {
		t.Fatalf("default account still present:\n%s", out)
	}
}

func TestRunImportPreviewRejectsUnknownAdapter(t *testing.T) {
	path := writeImportFixture(t, "alipay.csv", importTestAlipay)
	code, _, stderr := runImportCommand(t, "preview", "--adapter", "nope", path)
	if code != 2 {
		t.Fatalf("exit=%d want 2, stderr=%q", code, stderr)
	}
	if !strings.Contains(stderr, "unknown importer") || !strings.Contains(stderr, "registered adapters") {
		t.Fatalf("stderr must name the reason: %q", stderr)
	}
}

func TestRunImportPreviewRejectsUndetectedInput(t *testing.T) {
	path := writeImportFixture(t, "notes.txt", "just some notes\n")
	code, out, stderr := runImportCommand(t, "preview", path)
	if code != 2 {
		t.Fatalf("exit=%d want 2, stderr=%q", code, stderr)
	}
	if out != "" {
		t.Fatalf("undetected preview wrote stdout: %q", out)
	}
	if !strings.Contains(stderr, "no matching importer") {
		t.Fatalf("stderr must name the reason: %q", stderr)
	}
}

func TestRunImportArgumentErrors(t *testing.T) {
	if code, _, stderr := runImportCommand(t); code != 2 || !strings.Contains(stderr, "subcommand") {
		t.Fatalf("no subcommand: exit=%d stderr=%q", code, stderr)
	}
	if code, _, stderr := runImportCommand(t, "convert"); code != 2 || !strings.Contains(stderr, "unknown subcommand") {
		t.Fatalf("unknown subcommand: exit=%d stderr=%q", code, stderr)
	}
	if code, _, stderr := runImportCommand(t, "preview"); code != 2 || !strings.Contains(stderr, "expected exactly one input file") {
		t.Fatalf("missing file: exit=%d stderr=%q", code, stderr)
	}
	path := writeImportFixture(t, "alipay.csv", importTestAlipay)
	if code, _, stderr := runImportCommand(t, "preview", path, path); code != 2 || !strings.Contains(stderr, "expected exactly one input file") {
		t.Fatalf("two files: exit=%d stderr=%q", code, stderr)
	}
	if code, _, _ := runImportCommand(t, "preview", "--unknown-flag", path); code != 2 {
		t.Fatalf("unknown flag: exit=%d want 2", code)
	}
	missing := filepath.Join(t.TempDir(), "absent.csv")
	if code, _, stderr := runImportCommand(t, "preview", missing); code != 1 || !strings.Contains(stderr, "cannot read input") {
		t.Fatalf("missing file: exit=%d stderr=%q", code, stderr)
	}
}
