// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package report

import (
	"math"
	"strings"
	"testing"
)

const dashboardTestLedger = `option "operating_currency" "CNY"
2026-01-01 open Assets:Cash CNY
2026-01-01 open Assets:Broker STOCKA_000001
2026-01-01 open Liabilities:CreditCard:CMB CNY
2026-01-01 open Liabilities:Other:白条 CNY
2026-01-01 open Income:Salary CNY
2026-01-01 open Income:Bonus CNY
2026-01-01 open Expenses:Food CNY
2026-01-01 open Expenses:Food:Dining CNY
2026-01-01 open Expenses:Food:Groceries CNY
2026-01-01 open Expenses:Travel CNY
2026-01-01 open Equity:Opening CNY
2026-01-01 commodity STOCKA_000001
2026-01-01 * "seed"
  Assets:Cash 20000 CNY
  Equity:Opening -20000 CNY
2026-01-10 * "salary jan"
  Assets:Cash 10000 CNY
  Income:Salary -10000 CNY
2026-01-15 * "dining jan"
  Expenses:Food:Dining 1200 CNY
  Assets:Cash -1200 CNY
2026-01-20 * "groceries on card"
  Expenses:Food:Groceries 800 CNY
  Liabilities:CreditCard:CMB -800 CNY
2026-01-25 * "bonus jan"
  Assets:Cash 500 CNY
  Income:Bonus -500 CNY
2026-02-05 * "salary feb"
  Assets:Cash 12000 CNY
  Income:Salary -12000 CNY
2026-02-10 * "travel feb"
  Expenses:Travel 2000 CNY
  Assets:Cash -2000 CNY
2026-02-15 * "hotel on baitiao"
  Expenses:Travel 600 CNY
  Liabilities:Other:白条 -600 CNY
2026-02-18 * "food feb"
  Expenses:Food 800 CNY
  Assets:Cash -800 CNY
2026-02-20 * "buy stock"
  Assets:Broker 100 STOCKA_000001 {10 CNY}
  Assets:Cash -1000 CNY
2026-02-28 price STOCKA_000001 12 CNY
`

func TestBuildDashboardSummaryMonthlyKPIs(t *testing.T) {
	evaluation := evaluateReportText(t, "dashboard.bean", dashboardTestLedger)
	summary := BuildDashboardSummary(*evaluation, "2026-02", "")

	if summary.Month != "2026-02" || summary.Currency != "CNY" || summary.Period != "month" {
		t.Fatalf("header=%q/%q/%q", summary.Month, summary.Currency, summary.Period)
	}
	kpis := summary.KPIs
	assertFloat(t, "NetWorth", kpis.NetWorth, 37300)
	assertFloat(t, "TotalAssets", kpis.TotalAssets, 38700)
	assertFloat(t, "TotalLiabilities", kpis.TotalLiabilities, 1400)
	assertFloat(t, "MonthIncome", kpis.MonthIncome, 12000)
	assertFloat(t, "MonthExpense", kpis.MonthExpense, 3400)
	assertFloat(t, "MonthSavings", kpis.MonthSavings, 8600)
	assertFloat(t, "SavingsRatePct", kpis.SavingsRatePct, 8600.0/12000.0*100)
	assertFloat(t, "PrevMonthExpense", kpis.PrevMonthExpense, 2000)
	assertFloat(t, "ExpenseMoMPct", kpis.ExpenseMoMPct, (3400.0-2000.0)/2000.0*100)
	assertFloat(t, "InvestmentMarketValue", kpis.InvestmentMarketValue, 1200)
	assertFloat(t, "InvestmentTotalGain", kpis.InvestmentTotalGain, 200)
	assertFloat(t, "InvestmentReturnPct", kpis.InvestmentReturnPct, 20)
}

func TestBuildDashboardSummaryDefaultsAndMonthSwitch(t *testing.T) {
	evaluation := evaluateReportText(t, "dashboard-default.bean", dashboardTestLedger)
	summary := BuildDashboardSummary(*evaluation, "", "")
	if summary.Month != "2026-02" || summary.Currency != "CNY" {
		t.Fatalf("default header=%q/%q want 2026-02/CNY", summary.Month, summary.Currency)
	}
	if summary.KPIs.MonthIncome != 12000 {
		t.Fatalf("default income=%v want 12000", summary.KPIs.MonthIncome)
	}

	january := BuildDashboardSummary(*evaluation, "2026-01", "CNY")
	if january.Month != "2026-01" {
		t.Fatalf("january month=%q", january.Month)
	}
	assertFloat(t, "jan income", january.KPIs.MonthIncome, 10500)
	assertFloat(t, "jan expense", january.KPIs.MonthExpense, 2000)
	assertFloat(t, "jan savings", january.KPIs.MonthSavings, 8500)
	assertFloat(t, "jan assets", january.KPIs.TotalAssets, 29300)
	assertFloat(t, "jan liabilities", january.KPIs.TotalLiabilities, 800)
	assertFloat(t, "jan net worth", january.KPIs.NetWorth, 28500)
}

func TestBuildDashboardSummaryCreditCards(t *testing.T) {
	evaluation := evaluateReportText(t, "dashboard-cards.bean", dashboardTestLedger)
	summary := BuildDashboardSummary(*evaluation, "2026-02", "CNY")
	if len(summary.CreditCards) != 2 {
		t.Fatalf("credit cards=%+v want 2", summary.CreditCards)
	}
	if summary.CreditCards[0].Account != "Liabilities:CreditCard:CMB" || summary.CreditCards[0].Balance != 800 {
		t.Fatalf("first card=%+v want CMB 800", summary.CreditCards[0])
	}
	if summary.CreditCards[1].Account != "Liabilities:Other:白条" || summary.CreditCards[1].Balance != 600 {
		t.Fatalf("second card=%+v want 白条 600", summary.CreditCards[1])
	}
	if summary.CreditCards[0].Currency != "CNY" || summary.CreditCards[0].Name != "CMB" {
		t.Fatalf("card metadata=%+v", summary.CreditCards[0])
	}
}

func TestBuildDashboardSummaryHistory(t *testing.T) {
	evaluation := evaluateReportText(t, "dashboard-history.bean", dashboardTestLedger)
	summary := BuildDashboardSummary(*evaluation, "2026-02", "CNY")
	if len(summary.NetWorthHistory) != 2 {
		t.Fatalf("history=%+v want 2 points", summary.NetWorthHistory)
	}
	jan := summary.NetWorthHistory[0]
	if jan.Month != "2026-01" {
		t.Fatalf("first history month=%q", jan.Month)
	}
	assertFloat(t, "jan point assets", jan.Assets, 29300)
	assertFloat(t, "jan point liabilities", jan.Liabilities, 800)
	assertFloat(t, "jan point net worth", jan.NetWorth, 28500)
	assertFloat(t, "jan point income", jan.Income, 10500)
	assertFloat(t, "jan point expense", jan.Expense, 2000)
	assertFloat(t, "jan point savings", jan.Savings, 8500)

	feb := summary.NetWorthHistory[1]
	if feb.Month != "2026-02" {
		t.Fatalf("second history month=%q", feb.Month)
	}
	assertFloat(t, "feb point assets", feb.Assets, 38700)
	assertFloat(t, "feb point liabilities", feb.Liabilities, 1400)
	assertFloat(t, "feb point net worth", feb.NetWorth, 37300)
	assertFloat(t, "feb point income", feb.Income, 12000)
	assertFloat(t, "feb point expense", feb.Expense, 3400)
	assertFloat(t, "feb point savings", feb.Savings, 8600)
}

func TestBuildDashboardSummaryTopExpenses(t *testing.T) {
	evaluation := evaluateReportText(t, "dashboard-top.bean", dashboardTestLedger)
	summary := BuildDashboardSummary(*evaluation, "2026-02", "CNY")
	if len(summary.TopExpenses) != 2 {
		t.Fatalf("top expenses=%+v want 2", summary.TopExpenses)
	}
	if summary.TopExpenses[0].Category != "Travel" || summary.TopExpenses[1].Category != "Food" {
		t.Fatalf("top order=%+v want Travel then Food", summary.TopExpenses)
	}
	assertFloat(t, "travel amount", summary.TopExpenses[0].Amount, 2600)
	assertFloat(t, "travel pct", summary.TopExpenses[0].Percentage, 2600.0/3400.0*100)
	assertFloat(t, "travel pct alias", summary.TopExpenses[0].Pct, 2600.0/3400.0*100)
	assertFloat(t, "food amount", summary.TopExpenses[1].Amount, 800)
	assertFloat(t, "food pct", summary.TopExpenses[1].Percentage, 800.0/3400.0*100)
}

func TestBuildDashboardSummarySankeyMonthAndYear(t *testing.T) {
	evaluation := evaluateReportText(t, "dashboard-sankey.bean", dashboardTestLedger)
	monthly := BuildDashboardSummaryWithOptions(*evaluation, DashboardOptions{Month: "2026-02", Period: "month"})
	if monthly.Period != "month" {
		t.Fatalf("period=%q want month", monthly.Period)
	}
	sankey := monthly.Sankey
	if len(sankey.Nodes) != 5 || len(sankey.Links) != 4 {
		t.Fatalf("monthly sankey nodes=%d links=%d: %+v", len(sankey.Nodes), len(sankey.Links), sankey)
	}
	assertSankeyBalanced(t, sankey, 12000)
	if got := sankeyLinkValue(sankey, "Total Income", "Travel"); got != 2600 {
		t.Fatalf("travel link=%v want 2600", got)
	}
	if got := sankeyLinkValue(sankey, "Total Income", "Food"); got != 800 {
		t.Fatalf("food link=%v want 800", got)
	}
	if got := sankeyLinkValue(sankey, "Total Income", "Net Savings"); got != 8600 {
		t.Fatalf("savings link=%v want 8600", got)
	}
	for _, link := range sankey.Links {
		if link.Value <= 0 {
			t.Fatalf("non-positive sankey link=%+v", link)
		}
	}

	yearly := BuildDashboardSummaryWithOptions(*evaluation, DashboardOptions{Month: "2026-02", Period: "year"})
	if yearly.Period != "year" {
		t.Fatalf("period=%q want year", yearly.Period)
	}
	assertSankeyBalanced(t, yearly.Sankey, 22500)
	if got := sankeyLinkValue(yearly.Sankey, "Salary", "Total Income"); got != 22000 {
		t.Fatalf("salary link=%v want 22000", got)
	}
	if got := sankeyLinkValue(yearly.Sankey, "Bonus", "Total Income"); got != 500 {
		t.Fatalf("bonus link=%v want 500", got)
	}
	if got := sankeyLinkValue(yearly.Sankey, "Total Income", "Food"); got != 2800 {
		t.Fatalf("year food link=%v want 2800", got)
	}
	if got := sankeyLinkValue(yearly.Sankey, "Total Income", "Travel"); got != 2600 {
		t.Fatalf("year travel link=%v want 2600", got)
	}
	if got := sankeyLinkValue(yearly.Sankey, "Total Income", "Net Savings"); got != 17100 {
		t.Fatalf("year savings link=%v want 17100", got)
	}
}

func TestBuildDashboardSummarySankeyAutoFallsBackToYear(t *testing.T) {
	evaluation := evaluateReportText(t, "dashboard-auto.bean", dashboardTestLedger)
	summary := BuildDashboardSummary(*evaluation, "2026-03", "CNY")
	if summary.Period != "year" {
		t.Fatalf("auto period=%q want year fallback", summary.Period)
	}
	if summary.KPIs.MonthIncome != 0 || summary.KPIs.MonthExpense != 0 {
		t.Fatalf("empty month KPIs=%+v want zero flows", summary.KPIs)
	}
	assertSankeyBalanced(t, summary.Sankey, 22500)

	explicitMonth := BuildDashboardSummaryWithOptions(*evaluation, DashboardOptions{Month: "2026-03", Period: "month"})
	if explicitMonth.Period != "month" {
		t.Fatalf("explicit month period=%q", explicitMonth.Period)
	}
	if len(explicitMonth.Sankey.Links) != 0 {
		t.Fatalf("explicit empty month sankey=%+v want no links", explicitMonth.Sankey)
	}
}

func TestBuildDashboardSummaryTopEightAndHistoryCap(t *testing.T) {
	lines := []string{
		`option "operating_currency" "CNY"`,
		"2023-01-01 open Assets:Cash CNY",
		"2023-01-01 open Equity:Opening CNY",
		"2023-01-01 open Expenses:Cat0 CNY",
		"2023-01-01 open Expenses:Cat1 CNY",
		"2023-01-01 open Expenses:Cat2 CNY",
		"2023-01-01 open Expenses:Cat3 CNY",
		"2023-01-01 open Expenses:Cat4 CNY",
		"2023-01-01 open Expenses:Cat5 CNY",
		"2023-01-01 open Expenses:Cat6 CNY",
		"2023-01-01 open Expenses:Cat7 CNY",
		"2023-01-01 open Expenses:Cat8 CNY",
		"2023-01-01 open Expenses:Cat9 CNY",
		"2023-01-01 * \"seed\"",
		"  Assets:Cash 100000 CNY",
		"  Equity:Opening -100000 CNY",
	}
	for index := 0; index < 10; index++ {
		amount := (index + 1) * 10
		lines = append(lines,
			"2026-02-05 * \"expense\"",
			"  Expenses:Cat"+string(rune('0'+index))+" "+itoa(amount)+" CNY",
			"  Assets:Cash -"+itoa(amount)+" CNY",
		)
	}
	evaluation := evaluateReportText(t, "dashboard-many.bean", strings.Join(lines, "\n"))
	summary := BuildDashboardSummary(*evaluation, "2026-02", "CNY")
	if len(summary.TopExpenses) != 8 {
		t.Fatalf("top expenses=%d want 8", len(summary.TopExpenses))
	}
	if summary.TopExpenses[0].Category != "Cat9" || summary.TopExpenses[7].Category != "Cat2" {
		t.Fatalf("top categories=%+v", summary.TopExpenses)
	}
	if len(summary.NetWorthHistory) != 24 {
		t.Fatalf("history points=%d want 24", len(summary.NetWorthHistory))
	}
	if summary.NetWorthHistory[0].Month != "2024-03" || summary.NetWorthHistory[23].Month != "2026-02" {
		t.Fatalf("history range=%q..%q want 2024-03..2026-02", summary.NetWorthHistory[0].Month, summary.NetWorthHistory[23].Month)
	}
}

func TestBuildDashboardSummaryEmptyLedger(t *testing.T) {
	evaluation := evaluateReportText(t, "dashboard-empty.bean", "")
	summary := BuildDashboardSummary(*evaluation, "2026-02", "CNY")
	if summary.CreditCards == nil || summary.NetWorthHistory == nil || summary.TopExpenses == nil {
		t.Fatalf("empty slices should be non-nil: %+v", summary)
	}
	if summary.Sankey.Nodes == nil || summary.Sankey.Links == nil {
		t.Fatalf("empty sankey slices should be non-nil: %+v", summary.Sankey)
	}
	if summary.KPIs.NetWorth != 0 || summary.KPIs.MonthIncome != 0 {
		t.Fatalf("empty KPIs=%+v want zero", summary.KPIs)
	}
}

func assertFloat(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6 {
		t.Fatalf("%s=%v want %v", name, got, want)
	}
}

func assertSankeyBalanced(t *testing.T, sankey DashboardSankey, wantIncome float64) {
	t.Helper()
	in := map[string]float64{}
	out := map[string]float64{}
	for _, link := range sankey.Links {
		out[link.Source] += link.Value
		in[link.Target] += link.Value
	}
	assertFloat(t, "sankey income", in["Total Income"], wantIncome)
	assertFloat(t, "sankey total income outflow", out["Total Income"], wantIncome)
	assertFloat(t, "sankey total inflow", in["Total Income"], wantIncome)
}

func sankeyLinkValue(sankey DashboardSankey, source, target string) float64 {
	for _, link := range sankey.Links {
		if link.Source == source && link.Target == target {
			return link.Value
		}
	}
	return 0
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := ""
	for value > 0 {
		digits = string(rune('0'+value%10)) + digits
		value /= 10
	}
	return digits
}
