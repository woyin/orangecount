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
	"time"

	"orangecount/internal/report"
)

func doctorRun(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runDoctor(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func doctorToday() string { return time.Now().Format("2006-01-02") }

func doctorHealthyLedger(t *testing.T) string {
	t.Helper()
	return writeLedger(t, strings.Join([]string{
		`option "operating_currency" "CNY"`,
		doctorToday() + " open Assets:Cash CNY",
		"",
	}, "\n"))
}

func doctorWarningLedger(t *testing.T) string {
	t.Helper()
	return writeLedger(t, strings.Join([]string{
		`option "operating_currency" "CNY"`,
		"2020-01-01 open Assets:Cash CNY",
		"2020-01-01 open Assets:Dormant CNY",
		"2020-01-01 open Assets:Stock AAPL",
		"2020-01-01 open Equity:Opening",
		`2020-01-02 * "seed"`,
		"  Assets:Cash 1000 CNY",
		"  Assets:Stock 10 AAPL",
		"  Equity:Opening",
		"",
	}, "\n"))
}

func doctorDuplicateLedger(t *testing.T) string {
	t.Helper()
	return writeLedger(t, strings.Join([]string{
		`option "operating_currency" "CNY"`,
		"2020-01-01 open Assets:Cash CNY",
		"2020-01-01 open Expenses:Food CNY",
		"2020-01-01 open Equity:Opening",
		`2026-01-02 * "Coffee" "latte"`,
		"  Expenses:Food 10 CNY",
		"  Assets:Cash -10 CNY",
		`2026-01-02 * "Coffee" "latte"`,
		"  Expenses:Food 10 CNY",
		"  Assets:Cash -10 CNY",
		"",
	}, "\n"))
}

func doctorStaleLedger(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "prices.bean"), []byte("2020-01-02 price AAPL 10 CNY\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "main.bean")
	body := strings.Join([]string{
		`option "operating_currency" "CNY"`,
		`include "prices.bean"`,
		"2020-01-01 open Assets:Cash CNY",
		"2020-01-01 open Assets:Stock AAPL",
		"2020-01-01 open Equity:Opening",
		`2020-01-02 * "seed"`,
		"  Assets:Cash 1000 CNY",
		"  Assets:Stock 10 AAPL",
		"  Equity:Opening",
		"",
	}, "\n")
	if err := os.WriteFile(entry, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return entry
}

func TestRunDoctorHealthyText(t *testing.T) {
	entry := doctorHealthyLedger(t)
	code, out, errOut := doctorRun(t, entry)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	for _, want := range []string{
		"Status: healthy",
		"Errors/Warnings: 0 errors, 0 warnings",
		"Missing Prices (0)",
		"Stale Prices (0)",
		"Inactive Zero Accounts (0)",
		"Duplicate Candidates (0)",
		"Suggestions (1)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in output:\n%s", want, out)
		}
	}
}

func TestRunDoctorWarningsOnlyReturnsZero(t *testing.T) {
	entry := doctorWarningLedger(t)
	code, out, errOut := doctorRun(t, entry)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if !strings.Contains(out, "Status: warnings") {
		t.Fatalf("expected warnings status:\n%s", out)
	}
	if !strings.Contains(out, "Missing Prices (1)") || !strings.Contains(out, "  - AAPL") {
		t.Fatalf("expected AAPL missing price:\n%s", out)
	}
	if !strings.Contains(out, "Inactive Zero Accounts (1)") || !strings.Contains(out, "Assets:Dormant") {
		t.Fatalf("expected inactive dormant account:\n%s", out)
	}
	if !strings.Contains(out, "Duplicate Candidates (0)") {
		t.Fatalf("unexpected duplicate candidates:\n%s", out)
	}
}

func TestRunDoctorDuplicateCandidatesReturnIssue(t *testing.T) {
	entry := doctorDuplicateLedger(t)
	code, out, errOut := doctorRun(t, entry)
	if code != 1 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if !strings.Contains(out, "Status: issues") {
		t.Fatalf("expected issues status:\n%s", out)
	}
	if !strings.Contains(out, "Duplicate Candidates (1)") || !strings.Contains(out, "2026-01-02") {
		t.Fatalf("expected duplicate candidate:\n%s", out)
	}
	if !strings.Contains(out, "Coffee") || !strings.Contains(out, "latte") || !strings.Contains(out, "x2") {
		t.Fatalf("expected duplicate details:\n%s", out)
	}
}

func TestRunDoctorJSONFormat(t *testing.T) {
	entry := doctorWarningLedger(t)
	code, out, errOut := doctorRun(t, "--format", "json", entry)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if !strings.Contains(out, "\n  \"status\"") {
		t.Fatalf("expected indented JSON:\n%s", out)
	}
	var rep report.DoctorReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("unmarshal: %v out=%s", err, out)
	}
	if rep.Status != "warnings" || rep.Summary.MissingPrices != 1 || rep.Summary.InactiveZeroAccounts != 1 {
		t.Fatalf("report=%+v", rep)
	}
	if len(rep.MissingPrices) != 1 || rep.MissingPrices[0] != "AAPL" {
		t.Fatalf("missing prices=%v", rep.MissingPrices)
	}
	if rep.ErrorCount != 0 || rep.WarningCount != 2 {
		t.Fatalf("counts errors=%d warnings=%d", rep.ErrorCount, rep.WarningCount)
	}
	if len(rep.Suggestions) == 0 {
		t.Fatalf("expected suggestions")
	}
}

func TestRunDoctorDiscoversRouteConfigForStalePrices(t *testing.T) {
	entry := doctorStaleLedger(t)
	writeRouteConfig(t, filepath.Dir(entry), `{
  "version": 2,
  "default_quote": "CNY",
  "target": "prices.bean",
  "max_age_days": 3,
  "routes": [
    {"pattern": "AAPL", "source": "eastmoney"}
  ]
}`)
	code, out, errOut := doctorRun(t, "--format", "json", entry)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	var rep report.DoctorReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("unmarshal: %v out=%s", err, out)
	}
	if rep.Summary.StalePrices != 1 || len(rep.StalePrices) != 1 {
		t.Fatalf("stale prices=%+v", rep.StalePrices)
	}
	issue := rep.StalePrices[0]
	if issue.Commodity != "AAPL" || issue.QuoteCurrency != "CNY" || issue.MaxAgeDays != 3 {
		t.Fatalf("issue=%+v", issue)
	}
	if len(rep.MissingPrices) != 0 {
		t.Fatalf("missing prices=%v", rep.MissingPrices)
	}
}

func TestRunDoctorExplicitConfigFlag(t *testing.T) {
	entry := doctorStaleLedger(t)
	configPath := writeRouteConfig(t, t.TempDir(), `{
  "version": 2,
  "default_quote": "CNY",
  "max_age_days": 3,
  "routes": [
    {"pattern": "AAPL", "source": "eastmoney"}
  ]
}`)
	code, out, errOut := doctorRun(t, "--config", configPath, entry)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if !strings.Contains(out, "Stale Prices (1)") || !strings.Contains(out, "AAPL/CNY") {
		t.Fatalf("expected stale price section:\n%s", out)
	}
	if !strings.Contains(out, "source=eastmoney") {
		t.Fatalf("expected source detail:\n%s", out)
	}
}

func TestRunDoctorWithoutConfigSkipsStaleCheck(t *testing.T) {
	entry := doctorStaleLedger(t)
	code, out, errOut := doctorRun(t, entry)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if !strings.Contains(out, "Stale Prices (0)") {
		t.Fatalf("expected no stale prices without config:\n%s", out)
	}
}

func TestRunDoctorSemanticsFlag(t *testing.T) {
	entry := doctorHealthyLedger(t)
	code, out, errOut := doctorRun(t, "--semantics", "legacy", entry)
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if !strings.Contains(out, "Status: healthy") {
		t.Fatalf("expected healthy output:\n%s", out)
	}
}

func TestRunDoctorRejectsBadUsage(t *testing.T) {
	entry := doctorHealthyLedger(t)
	if code, _, errOut := doctorRun(t, "--format", "yaml", entry); code != 2 || !strings.Contains(errOut, "unsupported format") {
		t.Fatalf("format code=%d err=%q", code, errOut)
	}
	if code, _, errOut := doctorRun(t); code != 2 || !strings.Contains(errOut, "expected exactly one entry ledger path") {
		t.Fatalf("arg code=%d err=%q", code, errOut)
	}
	if code, _, _ := doctorRun(t, "--unknown-flag", entry); code != 2 {
		t.Fatalf("unknown flag code=%d", code)
	}
}

func TestRunDoctorLoadFailureReturnsOne(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.bean")
	code, _, errOut := doctorRun(t, missing)
	if code != 1 {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if errOut == "" {
		t.Fatalf("expected load error on stderr")
	}

	broken := writeLedger(t, "2000-01-01 open Assets:Cash\nthis is not valid\n")
	code, _, errOut = doctorRun(t, broken)
	if code != 1 {
		t.Fatalf("broken ledger code=%d err=%q", code, errOut)
	}
	if errOut == "" {
		t.Fatalf("expected diagnostics on stderr for broken ledger")
	}
}
