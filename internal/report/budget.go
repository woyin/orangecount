// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package report

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"orangecount/internal/ledger"
)

// Budget status thresholds.
const (
	BudgetStatusOK       = "ok"
	BudgetStatusWarning  = "warning"
	BudgetStatusExceeded = "exceeded"
)

// BudgetConfig is the on-disk orangecount.budget.json shape.
type BudgetConfig struct {
	Budgets   []BudgetRule        `json:"budgets"`
	Recurring []RecurringTemplate `json:"recurring"`
}

// BudgetRule is one budget limit for an expense account.
type BudgetRule struct {
	Account  string  `json:"account"`
	Period   string  `json:"period"`
	Limit    float64 `json:"limit"`
	Currency string  `json:"currency"`
}

// RecurringTemplate describes a recurring transaction that can be posted once
// per month.
type RecurringTemplate struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Day         int      `json:"day"`
	Payee       string   `json:"payee"`
	Narration   string   `json:"narration"`
	FromAccount string   `json:"from_account"`
	ToAccount   string   `json:"to_account"`
	Amount      float64  `json:"amount"`
	Currency    string   `json:"currency"`
	Tags        []string `json:"tags,omitempty"`
}

// BudgetItem is the evaluated state of one budget rule.
type BudgetItem struct {
	Account   string  `json:"account"`
	Period    string  `json:"period"`
	Limit     float64 `json:"limit"`
	Actual    float64 `json:"actual"`
	Remaining float64 `json:"remaining"`
	UsagePct  float64 `json:"usage_pct"`
	Currency  string  `json:"currency"`
	Status    string  `json:"status"`
}

// RecurringItem is one evaluated recurring template for the selected month.
type RecurringItem struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Day              int      `json:"day"`
	Payee            string   `json:"payee"`
	Narration        string   `json:"narration"`
	FromAccount      string   `json:"from_account"`
	ToAccount        string   `json:"to_account"`
	Amount           float64  `json:"amount"`
	Currency         string   `json:"currency"`
	Tags             []string `json:"tags,omitempty"`
	AlreadyPosted    bool     `json:"already_posted"`
	SuggestedDate    string   `json:"suggested_date"`
	PreviewDirective string   `json:"preview_directive"`
}

// BudgetReport is the complete monthly/yearly budget view plus recurring
// template status.
type BudgetReport struct {
	Month                string          `json:"month"`
	Items                []BudgetItem    `json:"items"`
	Recurring            []RecurringItem `json:"recurring"`
	TotalMonthlyBudget   float64         `json:"total_monthly_budget"`
	TotalUsed            float64         `json:"total_used"`
	TotalRemaining       float64         `json:"total_remaining"`
	TotalMonthlyUsagePct float64         `json:"total_monthly_usage_pct"`
}

// BuildBudgetReport merges configured and ledger-declared budget rules,
// aggregates actual expense postings for the requested month, and evaluates
// recurring templates against that month's transactions.
func BuildBudgetReport(evaluation ledger.Evaluation, cfg BudgetConfig, month string) BudgetReport {
	resolvedMonth := budgetResolveMonth(evaluation, month)
	rules := budgetMergeRules(evaluation, cfg.Budgets)
	items := make([]BudgetItem, 0, len(rules))
	for _, rule := range rules {
		actual := budgetActual(evaluation, rule, resolvedMonth)
		limit := rule.Limit
		remaining := limit - actual
		var usage float64
		if limit > 0 {
			usage = actual / limit * 100
		}
		status := budgetStatus(usage, limit, actual)
		items = append(items, BudgetItem{
			Account:   rule.Account,
			Period:    rule.Period,
			Limit:     budgetRound2(limit),
			Actual:    budgetRound2(actual),
			Remaining: budgetRound2(remaining),
			UsagePct:  budgetRound2(usage),
			Currency:  rule.Currency,
			Status:    status,
		})
	}

	report := BudgetReport{
		Month:     resolvedMonth,
		Items:     items,
		Recurring: budgetRecurringItems(evaluation, cfg.Recurring, resolvedMonth),
	}
	totalBudget := 0.0
	totalUsed := 0.0
	totalRemaining := 0.0
	for _, item := range items {
		if item.Period != "monthly" {
			continue
		}
		totalBudget += item.Limit
		totalUsed += item.Actual
		totalRemaining += item.Remaining
	}
	report.TotalMonthlyBudget = budgetRound2(totalBudget)
	report.TotalUsed = budgetRound2(totalUsed)
	report.TotalRemaining = budgetRound2(totalRemaining)
	if totalBudget > 0 {
		report.TotalMonthlyUsagePct = budgetRound2(totalUsed / totalBudget * 100)
	}
	return report
}

func budgetRound2(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	return math.Round(value*100) / 100
}

func budgetStatus(usagePct, limit, actual float64) string {
	if limit > 0 {
		switch {
		case usagePct < 80:
			return BudgetStatusOK
		case usagePct <= 100:
			return BudgetStatusWarning
		default:
			return BudgetStatusExceeded
		}
	}
	if actual > 0 {
		return BudgetStatusExceeded
	}
	return BudgetStatusOK
}

func budgetResolveMonth(evaluation ledger.Evaluation, month string) string {
	month = strings.TrimSpace(month)
	if parsed, err := time.Parse("2006-01", month); err == nil && parsed.Format("2006-01") == month {
		return month
	}
	latest := ""
	for _, entry := range evaluation.Entries {
		tx := budgetTransaction(entry.Directive)
		if tx == nil || !tx.Date.Valid() {
			continue
		}
		key := budgetDateString(tx.Date)
		if key > latest {
			latest = key
		}
	}
	if len(latest) >= 7 {
		return latest[:7]
	}
	return time.Now().Format("2006-01")
}

func budgetMergeRules(evaluation ledger.Evaluation, configured []BudgetRule) []BudgetRule {
	byKey := map[string]BudgetRule{}
	add := func(rule BudgetRule) {
		normalized, ok := budgetNormalizeRule(evaluation, rule)
		if !ok {
			return
		}
		byKey[normalized.Account+"\x00"+normalized.Period] = normalized
	}
	for _, entry := range evaluation.Entries {
		switch directive := entry.Directive.(type) {
		case ledger.Custom:
			if rule, ok := budgetRuleFromCustom(directive); ok {
				add(rule)
			}
		case *ledger.Custom:
			if directive != nil {
				if rule, ok := budgetRuleFromCustom(*directive); ok {
					add(rule)
				}
			}
		}
	}
	// Explicit orangecount.budget.json rules take precedence over ledger
	// custom directives for the same account and period.
	for _, rule := range configured {
		add(rule)
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		left, right := byKey[keys[i]], byKey[keys[j]]
		if left.Account != right.Account {
			return left.Account < right.Account
		}
		return left.Period < right.Period
	})
	rules := make([]BudgetRule, 0, len(keys))
	for _, key := range keys {
		rules = append(rules, byKey[key])
	}
	return rules
}

func budgetNormalizeRule(evaluation ledger.Evaluation, rule BudgetRule) (BudgetRule, bool) {
	rule.Account = strings.TrimSpace(rule.Account)
	if rule.Account == "" {
		return BudgetRule{}, false
	}
	rule.Period = strings.ToLower(strings.TrimSpace(rule.Period))
	if rule.Period == "" {
		rule.Period = "monthly"
	}
	if rule.Period != "monthly" && rule.Period != "yearly" {
		return BudgetRule{}, false
	}
	if math.IsNaN(rule.Limit) || math.IsInf(rule.Limit, 0) {
		return BudgetRule{}, false
	}
	rule.Currency = strings.TrimSpace(rule.Currency)
	if rule.Currency == "" {
		rule.Currency = budgetOperatingCurrency(evaluation)
	}
	return rule, true
}

func budgetOperatingCurrency(evaluation ledger.Evaluation) string {
	raw := strings.TrimSpace(evaluation.Options["operating_currency"])
	if raw == "" {
		return ""
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	if len(parts) == 0 {
		return ""
	}
	return strings.TrimSpace(parts[0])
}

func budgetRuleFromCustom(custom ledger.Custom) (BudgetRule, bool) {
	if !strings.EqualFold(strings.TrimSpace(custom.Type), "budget") {
		return BudgetRule{}, false
	}
	values := custom.Values
	if len(values) < 3 {
		return BudgetRule{}, false
	}
	account := ledgerValueText(values[0])
	period := ledgerValueText(values[1])
	if account == "" || period == "" {
		return BudgetRule{}, false
	}
	var limit float64
	var currency string
	switch values[2].Kind {
	case ledger.ValueAmount:
		parsed, ok := budgetValueNumber(values[2].Amount.Number)
		if !ok {
			return BudgetRule{}, false
		}
		limit = parsed
		currency = values[2].Amount.Currency
	default:
		parsed, ok := budgetValueNumber(values[2].Number)
		if !ok {
			return BudgetRule{}, false
		}
		limit = parsed
		if len(values) >= 4 {
			currency = ledgerValueText(values[3])
		}
	}
	return BudgetRule{Account: account, Period: period, Limit: limit, Currency: currency}, true
}

func budgetValueNumber(number ledger.Number) (float64, bool) {
	decimal := ledger.DecimalFromNumber(number)
	if decimal.IsZero() && number.Raw == "" {
		return 0, false
	}
	value, _ := decimal.Rat().Float64()
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, false
	}
	return value, true
}

func budgetTransaction(directive ledger.Directive) *ledger.Transaction {
	switch value := directive.(type) {
	case *ledger.Transaction:
		return value
	case ledger.Transaction:
		copy := value
		return &copy
	default:
		return nil
	}
}

func budgetDateString(date ledger.Date) string {
	if !date.Valid() {
		return strings.TrimSpace(date.Raw)
	}
	return fmt.Sprintf("%04d-%02d-%02d", date.Year, date.Month, date.Day)
}

func budgetDateMatches(date ledger.Date, month, period string) bool {
	if !date.Valid() || len(month) < 7 {
		return false
	}
	value := budgetDateString(date)
	if period == "yearly" {
		return strings.HasPrefix(value, month[:4]+"-")
	}
	return strings.HasPrefix(value, month+"-")
}

func budgetAccountMatches(account, budgetAccount string) bool {
	return account == budgetAccount || strings.HasPrefix(account, budgetAccount+":")
}

func budgetActual(evaluation ledger.Evaluation, rule BudgetRule, month string) float64 {
	total := ledger.Zero()
	fallbackDate := budgetPeriodEnd(month, rule.Period)
	for _, entry := range evaluation.Entries {
		tx := budgetTransaction(entry.Directive)
		if tx == nil || !budgetDateMatches(tx.Date, month, rule.Period) {
			continue
		}
		date := budgetDateString(tx.Date)
		for _, posting := range tx.Postings {
			if posting.Units == nil || !budgetAccountMatches(strings.TrimSpace(posting.Account), rule.Account) {
				continue
			}
			amount := ledger.DecimalFromNumber(posting.Units.Number)
			converted, ok := budgetConvertAmount(evaluation, amount, posting.Units.Currency, rule.Currency, date, fallbackDate)
			if !ok {
				continue
			}
			total = total.Add(converted)
		}
	}
	value, _ := total.Rat().Float64()
	return value
}

func budgetConvertAmount(evaluation ledger.Evaluation, amount ledger.Decimal, from, to, date, fallbackDate string) (ledger.Decimal, bool) {
	from = strings.TrimSpace(from)
	to = strings.TrimSpace(to)
	if from == "" || from == to {
		return amount, true
	}
	if rate, _, ok := PriceAt(evaluation, from, to, date); ok {
		return amount.Mul(rate), true
	}
	if fallbackDate != "" && fallbackDate != date {
		if rate, _, ok := PriceAt(evaluation, from, to, fallbackDate); ok {
			return amount.Mul(rate), true
		}
	}
	return ledger.Zero(), false
}

func budgetPeriodEnd(month, period string) string {
	parsed, err := time.Parse("2006-01", month)
	if err != nil {
		return ""
	}
	if period == "yearly" {
		return fmt.Sprintf("%04d-12-31", parsed.Year())
	}
	last := time.Date(parsed.Year(), parsed.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	return fmt.Sprintf("%04d-%02d-%02d", parsed.Year(), int(parsed.Month()), last)
}

func budgetSuggestedDate(month string, day int) string {
	parsed, err := time.Parse("2006-01", month)
	if err != nil {
		return month + "-01"
	}
	last := time.Date(parsed.Year(), parsed.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if day < 1 {
		day = 1
	}
	if day > last {
		day = last
	}
	return fmt.Sprintf("%04d-%02d-%02d", parsed.Year(), int(parsed.Month()), day)
}

func budgetRecurringItems(evaluation ledger.Evaluation, templates []RecurringTemplate, month string) []RecurringItem {
	transactions := make([]*ledger.Transaction, 0)
	for _, entry := range evaluation.Entries {
		tx := budgetTransaction(entry.Directive)
		if tx == nil || !budgetDateMatches(tx.Date, month, "monthly") {
			continue
		}
		transactions = append(transactions, tx)
	}
	items := make([]RecurringItem, 0, len(templates))
	for _, template := range templates {
		id := strings.TrimSpace(template.ID)
		if id == "" && strings.TrimSpace(template.Name) == "" {
			continue
		}
		suggested := budgetSuggestedDate(month, template.Day)
		items = append(items, RecurringItem{
			ID:               id,
			Name:             template.Name,
			Day:              template.Day,
			Payee:            template.Payee,
			Narration:        template.Narration,
			FromAccount:      template.FromAccount,
			ToAccount:        template.ToAccount,
			Amount:           budgetRound2(template.Amount),
			Currency:         template.Currency,
			Tags:             append([]string(nil), template.Tags...),
			AlreadyPosted:    budgetRecurringPosted(transactions, template),
			SuggestedDate:    suggested,
			PreviewDirective: budgetPreviewDirective(template, suggested),
		})
	}
	return items
}

func budgetRecurringPosted(transactions []*ledger.Transaction, template RecurringTemplate) bool {
	payee := strings.TrimSpace(template.Payee)
	narration := strings.TrimSpace(template.Narration)
	toAccount := strings.TrimSpace(template.ToAccount)
	fromAccount := strings.TrimSpace(template.FromAccount)
	currency := strings.TrimSpace(template.Currency)
	for _, tx := range transactions {
		if payee != "" || narration != "" {
			if strings.EqualFold(strings.TrimSpace(tx.Payee), payee) && strings.EqualFold(strings.TrimSpace(tx.Narration), narration) {
				return true
			}
		}
		if template.Amount == 0 {
			continue
		}
		for _, posting := range tx.Postings {
			if posting.Units == nil {
				continue
			}
			account := strings.TrimSpace(posting.Account)
			if account != toAccount && account != fromAccount {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(posting.Units.Currency), currency) {
				continue
			}
			amount, _ := ledger.DecimalFromNumber(posting.Units.Number).Rat().Float64()
			if math.Abs(math.Abs(amount)-math.Abs(template.Amount)) <= 1e-6 {
				return true
			}
		}
	}
	return false
}

func budgetPreviewDirective(template RecurringTemplate, date string) string {
	payee := budgetInlineText(template.Payee)
	narration := budgetInlineText(template.Narration)
	if payee == "" && narration == "" {
		narration = budgetInlineText(template.Name)
		if narration == "" {
			narration = budgetInlineText(template.ID)
		}
	}
	var builder strings.Builder
	builder.WriteString(date)
	builder.WriteString(" *")
	if payee != "" {
		builder.WriteString(" ")
		builder.WriteString(budgetQuoteString(payee))
	}
	if narration != "" {
		builder.WriteString(" ")
		builder.WriteString(budgetQuoteString(narration))
	}
	for _, tag := range template.Tags {
		cleaned := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(tag), "#"))
		if cleaned == "" || strings.ContainsAny(cleaned, " \t\r\n") {
			continue
		}
		builder.WriteString(" #")
		builder.WriteString(cleaned)
	}
	amount := math.Abs(template.Amount)
	amountText := strconv.FormatFloat(amount, 'f', -1, 64)
	currency := strings.TrimSpace(template.Currency)
	builder.WriteString("\n  ")
	builder.WriteString(strings.TrimSpace(template.FromAccount))
	builder.WriteString("  -")
	builder.WriteString(amountText)
	if currency != "" {
		builder.WriteString(" ")
		builder.WriteString(currency)
	}
	builder.WriteString("\n  ")
	builder.WriteString(strings.TrimSpace(template.ToAccount))
	builder.WriteString("  ")
	builder.WriteString(amountText)
	if currency != "" {
		builder.WriteString(" ")
		builder.WriteString(currency)
	}
	return builder.String()
}

func budgetInlineText(value string) string {
	replacer := strings.NewReplacer("\r", " ", "\n", " ", "\t", " ")
	return strings.TrimSpace(replacer.Replace(value))
}

func budgetQuoteString(value string) string {
	value = strings.ReplaceAll(value, "\\", "\\\\")
	value = strings.ReplaceAll(value, "\"", "\\\"")
	return "\"" + value + "\""
}
