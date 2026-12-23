// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package report

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orangecount/internal/snapshot"
)

const budgetTestLedger = `option "operating_currency" "CNY"
2026-01-01 open Assets:Cash CNY
2026-01-01 open Assets:Cash:USD USD
2026-01-01 open Expenses:Food CNY
2026-01-01 open Expenses:Food:Dining CNY
2026-01-01 open Expenses:Rent CNY
2026-01-01 open Expenses:Travel CNY
2026-01-01 open Expenses:Travel:Intl USD
2026-01-01 open Expenses:Transport CNY
2026-01-01 open Equity:Opening CNY
2026-01-01 custom "budget" Expenses:Rent "monthly" 2000 CNY
2026-01-10 price USD 7 CNY
2026-01-05 * "Market" "Groceries"
  Expenses:Food 600 CNY
  Assets:Cash -600 CNY
2026-01-08 * "Restaurant"
  Expenses:Food:Dining 400 CNY
  Assets:Cash -400 CNY
2026-01-10 * "Landlord" "Rent"
  Expenses:Rent 2000 CNY
  Assets:Cash -2000 CNY
2026-01-12 * "Airline" "Flight"
  Expenses:Travel:Intl 100 USD
  Assets:Cash:USD -100 USD
2026-02-03 * "Market" "Groceries"
  Expenses:Food 100 CNY
  Assets:Cash -100 CNY
`

func TestBuildBudgetReportMergesRulesAndAggregates(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	if err := os.WriteFile(entry, []byte(budgetTestLedger), 0o600); err != nil {
		t.Fatal(err)
	}
	built := snapshot.Build(entry)
	if built.Snapshot == nil {
		t.Fatalf("build diagnostics=%+v", built.Diagnostics)
	}
	cfg := BudgetConfig{
		Budgets: []BudgetRule{
			{Account: "Expenses:Food", Period: "monthly", Limit: 800, Currency: "CNY"},
			{Account: "Expenses:Travel", Period: "monthly", Limit: 1000, Currency: "CNY"},
			{Account: "Expenses:Transport", Period: "monthly", Limit: 500, Currency: "CNY"},
			{Account: "Expenses:Food", Period: "yearly", Limit: 12000, Currency: "CNY"},
		},
	}
	report := BuildBudgetReport(built.Snapshot.Evaluation(), cfg, "2026-01")
	if report.Month != "2026-01" {
		t.Fatalf("month=%q", report.Month)
	}
	byKey := map[string]BudgetItem{}
	for _, item := range report.Items {
		byKey[item.Account+"/"+item.Period] = item
	}
	food := byKey["Expenses:Food/monthly"]
	if food.Actual != 1000 || food.Limit != 800 || food.Remaining != -200 || food.UsagePct != 125 || food.Status != BudgetStatusExceeded {
		t.Fatalf("food monthly=%+v", food)
	}
	rent := byKey["Expenses:Rent/monthly"]
	if rent.Actual != 2000 || rent.Limit != 2000 || rent.Remaining != 0 || rent.UsagePct != 100 || rent.Status != BudgetStatusWarning {
		t.Fatalf("rent monthly=%+v", rent)
	}
	travel := byKey["Expenses:Travel/monthly"]
	if travel.Actual != 700 || travel.Remaining != 300 || travel.UsagePct != 70 || travel.Status != BudgetStatusOK {
		t.Fatalf("travel monthly=%+v", travel)
	}
	transport := byKey["Expenses:Transport/monthly"]
	if transport.Actual != 0 || transport.Remaining != 500 || transport.Status != BudgetStatusOK {
		t.Fatalf("transport monthly=%+v", transport)
	}
	foodYear := byKey["Expenses:Food/yearly"]
	if foodYear.Actual != 1100 || foodYear.Remaining != 10900 || foodYear.Status != BudgetStatusOK {
		t.Fatalf("food yearly=%+v", foodYear)
	}
	// Monthly totals include the ledger custom budget rule for Expenses:Rent.
	if report.TotalMonthlyBudget != 4300 || report.TotalUsed != 3700 || report.TotalRemaining != 600 {
		t.Fatalf("totals=%+v", report)
	}
}

func TestBuildBudgetReportRecurringAndDefaultMonth(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	if err := os.WriteFile(entry, []byte(budgetTestLedger), 0o600); err != nil {
		t.Fatal(err)
	}
	built := snapshot.Build(entry)
	if built.Snapshot == nil {
		t.Fatalf("build diagnostics=%+v", built.Diagnostics)
	}
	cfg := BudgetConfig{Recurring: []RecurringTemplate{
		{ID: "rent", Name: "Rent", Day: 31, Payee: "Landlord", Narration: "Rent", FromAccount: "Assets:Cash", ToAccount: "Expenses:Rent", Amount: 2000, Currency: "CNY", Tags: []string{"housing"}},
		{ID: "gym", Name: "Gym", Day: 15, Payee: "Gym", Narration: "Membership", FromAccount: "Assets:Cash", ToAccount: "Expenses:Travel", Amount: 120, Currency: "CNY"},
		{ID: "food", Name: "Food", Day: 5, Payee: "Other", Narration: "Other", FromAccount: "Assets:Cash", ToAccount: "Expenses:Food", Amount: 600, Currency: "CNY"},
	}}
	report := BuildBudgetReport(built.Snapshot.Evaluation(), cfg, "2026-01")
	items := map[string]RecurringItem{}
	for _, item := range report.Recurring {
		items[item.ID] = item
	}
	rent := items["rent"]
	if !rent.AlreadyPosted || rent.SuggestedDate != "2026-01-31" {
		t.Fatalf("rent=%+v", rent)
	}
	if !strings.Contains(rent.PreviewDirective, "2026-01-31 * \"Landlord\" \"Rent\" #housing") {
		t.Fatalf("rent preview=%q", rent.PreviewDirective)
	}
	gym := items["gym"]
	if gym.AlreadyPosted || gym.SuggestedDate != "2026-01-15" {
		t.Fatalf("gym=%+v", gym)
	}
	if !strings.Contains(gym.PreviewDirective, "2026-01-15 * \"Gym\" \"Membership\"") ||
		!strings.Contains(gym.PreviewDirective, "Assets:Cash  -120 CNY") ||
		!strings.Contains(gym.PreviewDirective, "Expenses:Travel  120 CNY") {
		t.Fatalf("gym preview=%q", gym.PreviewDirective)
	}
	// Matches the existing January Food posting by amount and account even
	// though payee and narration differ.
	if !items["food"].AlreadyPosted {
		t.Fatalf("food should be marked posted by amount+account: %+v", items["food"])
	}
	defaultMonth := BuildBudgetReport(built.Snapshot.Evaluation(), cfg, "")
	if defaultMonth.Month != "2026-02" {
		t.Fatalf("default month=%q want 2026-02", defaultMonth.Month)
	}
}

func TestBuildBudgetReportClampsDayAndMalformedCustomIgnored(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	content := strings.Join([]string{
		`option "operating_currency" "CNY"`,
		"2026-01-01 open Assets:Cash CNY",
		"2026-01-01 open Expenses:Misc CNY",
		"2026-01-01 custom \"budget\" Expenses:Misc \"weekly\" 10 CNY",
		"2026-01-01 custom \"other\" Expenses:Misc \"monthly\" 10 CNY",
		"2026-02-01 * \"Note\"",
		"  Expenses:Misc 5 CNY",
		"  Assets:Cash -5 CNY",
		"",
	}, "\n")
	if err := os.WriteFile(entry, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	built := snapshot.Build(entry)
	if built.Snapshot == nil {
		t.Fatalf("build diagnostics=%+v", built.Diagnostics)
	}
	report := BuildBudgetReport(built.Snapshot.Evaluation(), BudgetConfig{
		Recurring: []RecurringTemplate{{ID: "leap", Name: "Leap", Day: 31, Payee: "P", Narration: "N", FromAccount: "Assets:Cash", ToAccount: "Expenses:Misc", Amount: 1, Currency: "CNY"}},
	}, "2026-02")
	if len(report.Items) != 0 {
		t.Fatalf("malformed custom rules should be ignored: %+v", report.Items)
	}
	if len(report.Recurring) != 1 || report.Recurring[0].SuggestedDate != "2026-02-28" || report.Recurring[0].AlreadyPosted {
		t.Fatalf("recurring=%+v", report.Recurring)
	}
}
