// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package report

import (
	"sort"
	"strings"
	"time"

	"orangecount/internal/ledger"
)

// DashboardKPIs is the headline metric block of the dashboard summary.
type DashboardKPIs struct {
	NetWorth              float64 `json:"net_worth"`
	TotalAssets           float64 `json:"total_assets"`
	TotalLiabilities      float64 `json:"total_liabilities"`
	MonthIncome           float64 `json:"month_income"`
	MonthExpense          float64 `json:"month_expense"`
	MonthSavings          float64 `json:"month_savings"`
	SavingsRatePct        float64 `json:"savings_rate_pct"`
	PrevMonthExpense      float64 `json:"prev_month_expense"`
	ExpenseMoMPct         float64 `json:"expense_mom_pct"`
	InvestmentMarketValue float64 `json:"investment_market_value"`
	InvestmentTotalGain   float64 `json:"investment_total_gain"`
	InvestmentReturnPct   float64 `json:"investment_return_pct"`
}

// DashboardAccountBalance is one open credit-card style liability account.
type DashboardAccountBalance struct {
	Account  string  `json:"account"`
	Name     string  `json:"name"`
	Balance  float64 `json:"balance"`
	Currency string  `json:"currency"`
}

// DashboardMonthPoint is one calendar month in the net-worth history series.
type DashboardMonthPoint struct {
	Month       string  `json:"month"`
	Assets      float64 `json:"assets"`
	Liabilities float64 `json:"liabilities"`
	NetWorth    float64 `json:"net_worth"`
	Income      float64 `json:"income"`
	Expense     float64 `json:"expense"`
	Savings     float64 `json:"savings"`
}

// SankeyNode is one node of the income/expense cash-flow Sankey diagram.
type SankeyNode struct {
	Name     string `json:"name"`
	Category string `json:"category"`
}

// SankeyLink is one positive-valued flow between two Sankey nodes.
type SankeyLink struct {
	Source string  `json:"source"`
	Target string  `json:"target"`
	Value  float64 `json:"value"`
}

// DashboardSankey is the cash-flow Sankey payload.
type DashboardSankey struct {
	Nodes []SankeyNode `json:"nodes"`
	Links []SankeyLink `json:"links"`
}

// DashboardCategoryItem is one ranked expense category with its share of the
// month's spending.
type DashboardCategoryItem struct {
	Category   string  `json:"category"`
	Name       string  `json:"name"`
	Amount     float64 `json:"amount"`
	Percentage float64 `json:"percentage"`
	Pct        float64 `json:"pct"`
}

// DashboardSummary is the aggregate dashboard report payload.
type DashboardSummary struct {
	Month           string                    `json:"month"`
	Currency        string                    `json:"currency"`
	Period          string                    `json:"period"`
	KPIs            DashboardKPIs             `json:"kpis"`
	CreditCards     []DashboardAccountBalance `json:"credit_cards"`
	NetWorthHistory []DashboardMonthPoint     `json:"net_worth_history"`
	Sankey          DashboardSankey           `json:"sankey"`
	TopExpenses     []DashboardCategoryItem   `json:"top_expenses"`
}

// DashboardOptions configures BuildDashboardSummaryWithOptions.
type DashboardOptions struct {
	Month    string
	Currency string
	// Period selects the Sankey window: "month", "year" (year-to-date through
	// the selected month), or "" for the automatic month-with-year-fallback.
	Period string
}

// BuildDashboardSummary builds the dashboard summary for the given YYYY-MM
// month and display currency. An empty month uses the latest transaction
// month and an empty currency uses the ledger's operating currency.
func BuildDashboardSummary(evaluation ledger.Evaluation, month, currency string) DashboardSummary {
	return BuildDashboardSummaryWithOptions(evaluation, DashboardOptions{Month: month, Currency: currency})
}

// BuildDashboardSummaryWithOptions is the configurable form of
// BuildDashboardSummary. It additionally accepts an explicit Sankey period.
func BuildDashboardSummaryWithOptions(evaluation ledger.Evaluation, opts DashboardOptions) DashboardSummary {
	currency := dashboardCurrency(evaluation, opts.Currency)
	month := dashboardMonth(evaluation, opts.Month)
	monthStart, monthEnd, _ := dashboardMonthBounds(month)
	prevStart := monthStart.AddDate(0, -1, 0)
	prevEnd := monthStart.AddDate(0, 0, -1)

	types := evaluation.AccountTypes()
	postings := transactionPostings(evaluation)

	monthIncomeCats, monthExpenseCats := dashboardCategoryTotals(evaluation, postings, monthStart.Format("2006-01-02"), monthEnd.Format("2006-01-02"), currency)
	monthIncome := dashboardSumDecimals(monthIncomeCats)
	monthExpense := dashboardSumDecimals(monthExpenseCats)

	prevIncomeCats, prevExpenseCats := dashboardCategoryTotals(evaluation, postings, prevStart.Format("2006-01-02"), prevEnd.Format("2006-01-02"), currency)
	prevExpense := dashboardSumDecimals(prevExpenseCats)
	_ = prevIncomeCats

	balances := dashboardAccountBalances(evaluation, monthEnd.Format("2006-01-02"), currency)
	assets, liabilityRaw := dashboardBalanceTotals(types, balances)
	totalLiabilities := liabilityRaw.Neg()

	analytics := BuildPortfolioAnalyticsWithOptions(evaluation, PortfolioAnalyticsOptions{
		Date:        monthEnd.Format("2006-01-02"),
		Currency:    currency,
		ExcludeCash: true,
		Fallback:    "cost",
	})
	investmentMarketValue := dashboardParseFloat(analytics.TotalMarketValue)
	investmentTotalGain := dashboardParseFloat(analytics.TotalGain)
	investmentReturnPct := 0.0
	if analytics.TotalReturnPct != nil {
		investmentReturnPct = *analytics.TotalReturnPct
	}

	savings := monthIncome.Sub(monthExpense)
	savingsRate := 0.0
	if !monthIncome.IsZero() {
		savingsRate = portfolioFloat(savings) / portfolioFloat(monthIncome) * 100
	}
	expenseMoM := 0.0
	if !prevExpense.IsZero() {
		expenseMoM = portfolioFloat(monthExpense.Sub(prevExpense)) / portfolioFloat(prevExpense) * 100
	}

	requestedPeriod := strings.ToLower(strings.TrimSpace(opts.Period))
	if requestedPeriod != "month" && requestedPeriod != "year" {
		requestedPeriod = ""
	}
	effectivePeriod := "month"
	sankeyIncome, sankeyExpense := monthIncomeCats, monthExpenseCats
	if requestedPeriod == "year" {
		effectivePeriod = "year"
		yearStart := time.Date(monthStart.Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
		sankeyIncome, sankeyExpense = dashboardCategoryTotals(evaluation, postings, yearStart.Format("2006-01-02"), monthEnd.Format("2006-01-02"), currency)
	} else if requestedPeriod == "" && dashboardPositiveSum(monthIncomeCats).Sign() <= 0 {
		effectivePeriod = "year"
		yearStart := time.Date(monthStart.Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
		sankeyIncome, sankeyExpense = dashboardCategoryTotals(evaluation, postings, yearStart.Format("2006-01-02"), monthEnd.Format("2006-01-02"), currency)
	}

	summary := DashboardSummary{
		Month:    month,
		Currency: currency,
		Period:   effectivePeriod,
		KPIs: DashboardKPIs{
			NetWorth:              portfolioFloat(assets.Add(liabilityRaw)),
			TotalAssets:           portfolioFloat(assets),
			TotalLiabilities:      portfolioFloat(totalLiabilities),
			MonthIncome:           portfolioFloat(monthIncome),
			MonthExpense:          portfolioFloat(monthExpense),
			MonthSavings:          portfolioFloat(savings),
			SavingsRatePct:        savingsRate,
			PrevMonthExpense:      portfolioFloat(prevExpense),
			ExpenseMoMPct:         expenseMoM,
			InvestmentMarketValue: investmentMarketValue,
			InvestmentTotalGain:   investmentTotalGain,
			InvestmentReturnPct:   investmentReturnPct,
		},
		CreditCards:     dashboardCreditCards(types, balances, currency),
		NetWorthHistory: dashboardNetWorthHistory(evaluation, postings, monthStart, monthEnd, currency, types),
		Sankey:          dashboardSankey(sankeyIncome, sankeyExpense),
		TopExpenses:     dashboardTopExpenses(monthExpenseCats),
	}
	return summary
}

func dashboardCurrency(evaluation ledger.Evaluation, requested string) string {
	if value := strings.TrimSpace(requested); value != "" {
		return value
	}
	if value := firstOperatingCurrency(evaluation); value != "" {
		return value
	}
	counts := map[string]int{}
	for _, posting := range transactionPostings(evaluation) {
		if posting.currency != "" {
			counts[posting.currency]++
		}
	}
	best, bestCount := "", 0
	for currency, count := range counts {
		if count > bestCount || (count == bestCount && currency < best) {
			best, bestCount = currency, count
		}
	}
	return best
}

func dashboardMonth(evaluation ledger.Evaluation, requested string) string {
	value := strings.TrimSpace(requested)
	if _, err := time.Parse("2006-01", value); err == nil && len(value) == 7 {
		return value
	}
	latest := ""
	for _, entry := range evaluation.Entries {
		tx := evaluatedTransaction(entry)
		if tx == nil || len(tx.Date.Raw) < 7 {
			continue
		}
		if month := tx.Date.Raw[:7]; month > latest {
			latest = month
		}
	}
	if latest != "" {
		return latest
	}
	for _, entry := range evaluation.Entries {
		if len(entry.Date.Raw) >= 7 {
			if month := entry.Date.Raw[:7]; month > latest {
				latest = month
			}
		}
	}
	if latest != "" {
		return latest
	}
	return time.Now().UTC().Format("2006-01")
}

func dashboardMonthBounds(month string) (time.Time, time.Time, string) {
	start, err := time.Parse("2006-01", month)
	if err != nil {
		start = time.Date(time.Now().UTC().Year(), time.Now().UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
		month = start.Format("2006-01")
	}
	start = time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, 0).AddDate(0, 0, -1)
	return start, end, month
}

func dashboardPositionValue(evaluation ledger.Evaluation, position ledger.Position, currency, cutoff string) (ledger.Decimal, bool) {
	if position.Units.IsZero() || position.Currency == "" {
		return ledger.Zero(), false
	}
	if position.Cost != nil {
		if position.Currency == currency || currency == "" {
			return position.Units, true
		}
		if rate, _, ok := PriceAt(evaluation, position.Currency, currency, cutoff); ok {
			return position.Units.Mul(rate), true
		}
		costValue := position.Units.Mul(position.Cost.Number)
		return dashboardConvert(evaluation, costValue, position.Cost.Currency, currency, cutoff)
	}
	return dashboardConvert(evaluation, position.Units, position.Currency, currency, cutoff)
}

func dashboardConvert(evaluation ledger.Evaluation, amount ledger.Decimal, from, to, asOf string) (ledger.Decimal, bool) {
	if to == "" || from == to {
		return amount, true
	}
	if rate, _, ok := PriceAt(evaluation, from, to, asOf); ok {
		return amount.Mul(rate), true
	}
	return ledger.Zero(), false
}

func dashboardAccountBalances(evaluation ledger.Evaluation, cutoff, currency string) map[string]ledger.Decimal {
	replay := ledger.ReplayBookedInventory(evaluation, cutoff)
	result := map[string]ledger.Decimal{}
	accounts := make([]string, 0, len(replay.Accounts))
	for account := range replay.Accounts {
		accounts = append(accounts, account)
	}
	sort.Strings(accounts)
	for _, account := range accounts {
		total := ledger.Zero()
		hasValue := false
		for _, position := range replay.Accounts[account] {
			value, ok := dashboardPositionValue(evaluation, position, currency, cutoff)
			if !ok {
				continue
			}
			total = total.Add(value)
			hasValue = true
		}
		if hasValue && !total.IsZero() {
			result[account] = total
		}
	}
	return result
}

func dashboardBalanceTotals(types ledger.AccountTypes, balances map[string]ledger.Decimal) (assets, liabilities ledger.Decimal) {
	assets, liabilities = ledger.Zero(), ledger.Zero()
	accounts := make([]string, 0, len(balances))
	for account := range balances {
		accounts = append(accounts, account)
	}
	sort.Strings(accounts)
	for _, account := range accounts {
		switch types.TypeOf(account) {
		case "Assets":
			assets = assets.Add(balances[account])
		case "Liabilities":
			liabilities = liabilities.Add(balances[account])
		}
	}
	return assets, liabilities
}

func dashboardCategoryTotals(evaluation ledger.Evaluation, postings []chartPosting, start, end, currency string) (income, expense map[string]ledger.Decimal) {
	types := evaluation.AccountTypes()
	income, expense = map[string]ledger.Decimal{}, map[string]ledger.Decimal{}
	for _, posting := range postings {
		if posting.date < start || posting.date > end {
			continue
		}
		kind := types.TypeOf(posting.account)
		if kind != "Income" && kind != "Expenses" {
			continue
		}
		amount, ok := dashboardConvert(evaluation, posting.amount, posting.currency, currency, end)
		if !ok {
			continue
		}
		category := dashboardCategoryName(posting.account)
		if kind == "Income" {
			income[category] = income[category].Add(amount.Neg())
		} else {
			expense[category] = expense[category].Add(amount)
		}
	}
	return income, expense
}

func dashboardCategoryName(account string) string {
	parts := strings.Split(account, ":")
	if len(parts) >= 2 && strings.TrimSpace(parts[1]) != "" {
		return strings.TrimSpace(parts[1])
	}
	if len(parts) > 0 && strings.TrimSpace(parts[len(parts)-1]) != "" {
		return strings.TrimSpace(parts[len(parts)-1])
	}
	return account
}

func dashboardSumDecimals(values map[string]ledger.Decimal) ledger.Decimal {
	total := ledger.Zero()
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		total = total.Add(values[key])
	}
	return total
}

func dashboardPositiveSum(values map[string]ledger.Decimal) ledger.Decimal {
	total := ledger.Zero()
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if values[key].Sign() > 0 {
			total = total.Add(values[key])
		}
	}
	return total
}

func dashboardCreditCards(types ledger.AccountTypes, balances map[string]ledger.Decimal, currency string) []DashboardAccountBalance {
	items := make([]DashboardAccountBalance, 0)
	accounts := make([]string, 0, len(balances))
	for account := range balances {
		accounts = append(accounts, account)
	}
	sort.Strings(accounts)
	for _, account := range accounts {
		if types.TypeOf(account) != "Liabilities" {
			continue
		}
		lower := strings.ToLower(account)
		if !strings.Contains(lower, "credit") &&
			!strings.Contains(account, "白条") &&
			!strings.Contains(account, "花呗") {
			continue
		}
		balance := balances[account]
		debt := balance.Neg()
		if debt.Sign() <= 0 {
			continue
		}
		name := account
		if index := strings.LastIndex(account, ":"); index >= 0 && index+1 < len(account) {
			name = account[index+1:]
		}
		items = append(items, DashboardAccountBalance{
			Account:  account,
			Name:     name,
			Balance:  portfolioFloat(debt),
			Currency: currency,
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Balance != items[j].Balance {
			return items[i].Balance > items[j].Balance
		}
		return items[i].Account < items[j].Account
	})
	return items
}

func dashboardNetWorthHistory(evaluation ledger.Evaluation, postings []chartPosting, monthStart, monthEnd time.Time, currency string, types ledger.AccountTypes) []DashboardMonthPoint {
	earliest := ""
	selectedEnd := monthEnd.Format("2006-01-02")
	for _, posting := range postings {
		if posting.date == "" || posting.date > selectedEnd {
			continue
		}
		if earliest == "" || posting.date < earliest {
			earliest = posting.date
		}
	}
	if earliest == "" || len(earliest) < 7 {
		return []DashboardMonthPoint{}
	}
	startMonth, err := time.Parse("2006-01", earliest[:7])
	if err != nil {
		return []DashboardMonthPoint{}
	}
	startMonth = time.Date(startMonth.Year(), startMonth.Month(), 1, 0, 0, 0, 0, time.UTC)
	floor := time.Date(monthStart.Year(), monthStart.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -23, 0)
	if startMonth.Before(floor) {
		startMonth = floor
	}
	points := make([]DashboardMonthPoint, 0, 24)
	cursor := startMonth
	for !cursor.After(monthStart) {
		next := cursor.AddDate(0, 1, 0)
		cutoff := next.AddDate(0, 0, -1).Format("2006-01-02")
		balances := dashboardAccountBalances(evaluation, cutoff, currency)
		assets, liabilityRaw := dashboardBalanceTotals(types, balances)
		incomeCats, expenseCats := dashboardCategoryTotals(evaluation, postings, cursor.Format("2006-01-02"), cutoff, currency)
		income := dashboardSumDecimals(incomeCats)
		expense := dashboardSumDecimals(expenseCats)
		points = append(points, DashboardMonthPoint{
			Month:       cursor.Format("2006-01"),
			Assets:      portfolioFloat(assets),
			Liabilities: portfolioFloat(liabilityRaw.Neg()),
			NetWorth:    portfolioFloat(assets.Add(liabilityRaw)),
			Income:      portfolioFloat(income),
			Expense:     portfolioFloat(expense),
			Savings:     portfolioFloat(income.Sub(expense)),
		})
		cursor = next
	}
	if len(points) > 24 {
		points = points[len(points)-24:]
	}
	return points
}

func dashboardSankey(incomeCats, expenseCats map[string]ledger.Decimal) DashboardSankey {
	result := DashboardSankey{Nodes: []SankeyNode{}, Links: []SankeyLink{}}
	type categoryAmount struct {
		name   string
		amount ledger.Decimal
	}
	incomeList := make([]categoryAmount, 0, len(incomeCats))
	for name, amount := range incomeCats {
		if amount.Sign() > 0 {
			incomeList = append(incomeList, categoryAmount{name: name, amount: amount})
		}
	}
	expenseList := make([]categoryAmount, 0, len(expenseCats))
	for name, amount := range expenseCats {
		if amount.Sign() > 0 {
			expenseList = append(expenseList, categoryAmount{name: name, amount: amount})
		}
	}
	sort.SliceStable(incomeList, func(i, j int) bool {
		cmp := incomeList[i].amount.Cmp(incomeList[j].amount)
		if cmp != 0 {
			return cmp > 0
		}
		return incomeList[i].name < incomeList[j].name
	})
	sort.SliceStable(expenseList, func(i, j int) bool {
		cmp := expenseList[i].amount.Cmp(expenseList[j].amount)
		if cmp != 0 {
			return cmp > 0
		}
		return expenseList[i].name < expenseList[j].name
	})
	totalIncome := ledger.Zero()
	for _, item := range incomeList {
		totalIncome = totalIncome.Add(item.amount)
	}
	if totalIncome.Sign() <= 0 {
		return result
	}
	totalExpense := ledger.Zero()
	for _, item := range expenseList {
		totalExpense = totalExpense.Add(item.amount)
	}
	for _, item := range incomeList {
		result.Nodes = append(result.Nodes, SankeyNode{Name: item.name, Category: "income"})
	}
	result.Nodes = append(result.Nodes, SankeyNode{Name: "Total Income", Category: "total"})
	for _, item := range incomeList {
		result.Links = append(result.Links, SankeyLink{Source: item.name, Target: "Total Income", Value: portfolioFloat(item.amount)})
	}
	for _, item := range expenseList {
		result.Nodes = append(result.Nodes, SankeyNode{Name: item.name, Category: "expense"})
		result.Links = append(result.Links, SankeyLink{Source: "Total Income", Target: item.name, Value: portfolioFloat(item.amount)})
	}
	savings := totalIncome.Sub(totalExpense)
	if savings.Sign() > 0 {
		result.Nodes = append(result.Nodes, SankeyNode{Name: "Net Savings", Category: "savings"})
		result.Links = append(result.Links, SankeyLink{Source: "Total Income", Target: "Net Savings", Value: portfolioFloat(savings)})
	}
	return result
}

func dashboardTopExpenses(expenseCats map[string]ledger.Decimal) []DashboardCategoryItem {
	type categoryAmount struct {
		name   string
		amount ledger.Decimal
	}
	list := make([]categoryAmount, 0, len(expenseCats))
	total := ledger.Zero()
	for name, amount := range expenseCats {
		if amount.Sign() <= 0 {
			continue
		}
		list = append(list, categoryAmount{name: name, amount: amount})
		total = total.Add(amount)
	}
	sort.SliceStable(list, func(i, j int) bool {
		cmp := list[i].amount.Cmp(list[j].amount)
		if cmp != 0 {
			return cmp > 0
		}
		return list[i].name < list[j].name
	})
	if len(list) > 8 {
		list = list[:8]
	}
	items := make([]DashboardCategoryItem, 0, len(list))
	for _, item := range list {
		percentage := 0.0
		if !total.IsZero() {
			percentage = portfolioFloat(item.amount) / portfolioFloat(total) * 100
		}
		items = append(items, DashboardCategoryItem{
			Category:   item.name,
			Name:       item.name,
			Amount:     portfolioFloat(item.amount),
			Percentage: percentage,
			Pct:        percentage,
		})
	}
	return items
}

func dashboardParseFloat(text string) float64 {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0
	}
	value, err := ledger.ParseDecimal(text)
	if err != nil {
		return 0
	}
	return portfolioFloat(value)
}
