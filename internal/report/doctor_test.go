// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"orangecount/internal/ledger"
	"orangecount/internal/pricesource"
)

func doctorTestNow() time.Time {
	return time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
}

func TestBuildDoctorReportHealthyLedger(t *testing.T) {
	evaluation := evaluateReportText(t, "doctor-healthy.bean", `option "operating_currency" "USD"
2026-01-01 open Assets:Cash USD
2026-01-01 open Equity:Opening USD
2026-01-02 * "seed"
  Assets:Cash 1000 USD
  Equity:Opening -1000 USD
`)
	report := BuildDoctorReport(*evaluation, "", doctorTestNow())
	if report.Status != doctorStatusHealthy {
		t.Fatalf("status=%q want healthy: %+v", report.Status, report)
	}
	if report.ErrorCount != 0 || report.WarningCount != 0 {
		t.Fatalf("counts error=%d warning=%d want 0/0", report.ErrorCount, report.WarningCount)
	}
	if len(report.MissingPrices) != 0 || len(report.StalePrices) != 0 || len(report.InactiveZeroAccounts) != 0 || len(report.DuplicateCandidates) != 0 {
		t.Fatalf("unexpected findings: %+v", report)
	}
	if report.Summary != (DoctorSummary{}) {
		t.Fatalf("summary=%+v want zero", report.Summary)
	}
	if len(report.Suggestions) == 0 {
		t.Fatalf("healthy report should include a suggestion")
	}
	if _, err := json.Marshal(report); err != nil {
		t.Fatalf("json marshal: %v", err)
	}
}

func TestBuildDoctorReportMissingPrices(t *testing.T) {
	evaluation := evaluateReportText(t, "doctor-missing.bean", `option "operating_currency" "USD"
2026-01-01 open Assets:Broker AAPL
2026-01-01 open Assets:Cash USD
2026-01-02 * "buy"
  Assets:Broker 10 AAPL {100 USD}
  Assets:Cash -1000 USD
`)
	report := BuildDoctorReport(*evaluation, "", doctorTestNow())
	if report.Status != doctorStatusWarnings {
		t.Fatalf("status=%q want warnings: %+v", report.Status, report)
	}
	if len(report.MissingPrices) != 1 || report.MissingPrices[0] != "AAPL" {
		t.Fatalf("missing=%+v want [AAPL]", report.MissingPrices)
	}
	if report.Summary.MissingPrices != 1 || report.WarningCount != 1 || report.ErrorCount != 0 {
		t.Fatalf("summary=%+v error=%d warning=%d", report.Summary, report.ErrorCount, report.WarningCount)
	}
}

func TestBuildDoctorReportInactiveZeroAccounts(t *testing.T) {
	evaluation := evaluateReportText(t, "doctor-inactive.bean", `option "operating_currency" "USD"
2020-01-01 open Assets:Old USD
2020-01-01 open Assets:Cash USD
2020-01-01 open Equity:Opening USD
2020-01-02 * "seed"
  Assets:Cash 100 USD
  Equity:Opening -100 USD
2025-12-01 open Assets:Recent USD
`)
	report := BuildDoctorReport(*evaluation, "", doctorTestNow())
	if report.Status != doctorStatusWarnings {
		t.Fatalf("status=%q want warnings: %+v", report.Status, report)
	}
	if len(report.InactiveZeroAccounts) != 1 {
		t.Fatalf("inactive=%+v want exactly Assets:Old", report.InactiveZeroAccounts)
	}
	issue := report.InactiveZeroAccounts[0]
	if issue.Account != "Assets:Old" {
		t.Fatalf("account=%q want Assets:Old", issue.Account)
	}
	if issue.Opened != "2020-01-01" || issue.LastEntryDate != "2020-01-01" {
		t.Fatalf("dates opened=%q last=%q", issue.Opened, issue.LastEntryDate)
	}
	if issue.DaysSinceLastEntry <= doctorInactiveDays {
		t.Fatalf("days=%d want > %d", issue.DaysSinceLastEntry, doctorInactiveDays)
	}
	if report.Summary.InactiveZeroAccounts != 1 || report.WarningCount != 1 || report.ErrorCount != 0 {
		t.Fatalf("summary=%+v error=%d warning=%d", report.Summary, report.ErrorCount, report.WarningCount)
	}
}

func TestBuildDoctorReportDuplicateCandidates(t *testing.T) {
	evaluation := evaluateReportText(t, "doctor-duplicate.bean", `option "operating_currency" "USD"
2026-01-01 open Assets:Cash USD
2026-01-01 open Expenses:Food USD
2026-01-02 * "Coffee" "Latte"
  Expenses:Food 5 USD
  Assets:Cash -5 USD
2026-01-02 * "Coffee" "Latte"
  Expenses:Food 5 USD
  Assets:Cash -5 USD
`)
	report := BuildDoctorReport(*evaluation, "", doctorTestNow())
	if report.Status != doctorStatusIssues {
		t.Fatalf("status=%q want issues: %+v", report.Status, report)
	}
	if len(report.DuplicateCandidates) != 1 {
		t.Fatalf("duplicates=%+v want one group", report.DuplicateCandidates)
	}
	issue := report.DuplicateCandidates[0]
	if issue.Date != "2026-01-02" || issue.Payee != "Coffee" || issue.Narration != "Latte" {
		t.Fatalf("issue identity=%+v", issue)
	}
	if issue.Amount != "5" || issue.Currency != "USD" || issue.Count != 2 {
		t.Fatalf("issue amount/currency/count=%+v", issue)
	}
	if len(issue.Accounts) != 2 || issue.Accounts[0] != "Assets:Cash" || issue.Accounts[1] != "Expenses:Food" {
		t.Fatalf("accounts=%+v", issue.Accounts)
	}
	if report.Summary.DuplicateCandidates != 1 || report.ErrorCount != 1 || report.WarningCount != 0 {
		t.Fatalf("summary=%+v error=%d warning=%d", report.Summary, report.ErrorCount, report.WarningCount)
	}
}

func TestBuildDoctorReportStalePricesWithRouteConfig(t *testing.T) {
	evaluation := evaluateReportText(t, "doctor-stale.bean", `option "operating_currency" "CNY"
2026-01-01 open Assets:Cash CNY
2026-01-01 open Assets:Stock AAPL
2026-01-01 open Equity:Opening
2026-01-02 * "init"
  Assets:Cash 1000 CNY
  Assets:Stock 10 AAPL
  Equity:Opening -1000 CNY
  Equity:Opening -10 AAPL
2026-01-01 price AAPL 100 CNY
`)
	dir := t.TempDir()
	configPath := filepath.Join(dir, pricesource.RouteConfigFilename)
	config := `{
  "version": 2,
  "default_quote": "CNY",
  "max_age_days": 3,
  "routes": [
    {"pattern": "AAPL", "source": "yahoo", "quote": "CNY"}
  ]
}`
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	report := BuildDoctorReport(*evaluation, configPath, doctorTestNow())
	if report.Status != doctorStatusWarnings {
		t.Fatalf("status=%q want warnings: %+v", report.Status, report)
	}
	if len(report.MissingPrices) != 0 {
		t.Fatalf("missing=%+v want none because a local quote exists", report.MissingPrices)
	}
	if len(report.StalePrices) != 1 {
		t.Fatalf("stale=%+v want exactly AAPL", report.StalePrices)
	}
	issue := report.StalePrices[0]
	if issue.Commodity != "AAPL" || issue.QuoteCurrency != "CNY" || issue.Source != "yahoo" {
		t.Fatalf("issue=%+v", issue)
	}
	if issue.LastPrice != "100" || issue.LastDate != "2026-01-01" || issue.MaxAgeDays != 3 {
		t.Fatalf("issue price/maxage=%+v", issue)
	}
	if issue.AgeDays == nil || *issue.AgeDays != 9 {
		t.Fatalf("age_days=%v want 9", issue.AgeDays)
	}
	if report.Summary.StalePrices != 1 || report.WarningCount != 1 || report.ErrorCount != 0 {
		t.Fatalf("summary=%+v error=%d warning=%d", report.Summary, report.ErrorCount, report.WarningCount)
	}
}

func TestBuildDoctorReportEmptyEvaluationIsSafe(t *testing.T) {
	report := BuildDoctorReport(ledger.Evaluation{}, filepath.Join(t.TempDir(), "missing.json"), doctorTestNow())
	if report.Status != doctorStatusHealthy {
		t.Fatalf("status=%q want healthy", report.Status)
	}
	if report.MissingPrices == nil || report.StalePrices == nil || report.InactiveZeroAccounts == nil || report.DuplicateCandidates == nil || report.Suggestions == nil {
		t.Fatalf("empty report slices must be non-nil: %+v", report)
	}
	if len(report.MissingPrices) != 0 || len(report.StalePrices) != 0 || len(report.InactiveZeroAccounts) != 0 || len(report.DuplicateCandidates) != 0 {
		t.Fatalf("unexpected findings: %+v", report)
	}
}
