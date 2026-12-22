// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package report

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"orangecount/internal/diagnostic"
	"orangecount/internal/ledger"
	"orangecount/internal/pricebatch"
	"orangecount/internal/pricesource"
)

const (
	doctorStatusHealthy  = "healthy"
	doctorStatusWarnings = "warnings"
	doctorStatusIssues   = "issues"

	doctorInactiveDays = 365
)

// DoctorSummary counts each finding category in a DoctorReport.
type DoctorSummary struct {
	MissingPrices        int `json:"missing_prices"`
	StalePrices          int `json:"stale_prices"`
	InactiveZeroAccounts int `json:"inactive_zero_accounts"`
	DuplicateCandidates  int `json:"duplicate_candidates"`
	ErrorCount           int `json:"error_count"`
	WarningCount         int `json:"warning_count"`
}

// DoctorPriceIssue describes one held commodity whose latest price is stale.
type DoctorPriceIssue struct {
	Commodity     string `json:"commodity"`
	QuoteCurrency string `json:"quote_currency,omitempty"`
	Source        string `json:"source,omitempty"`
	LastPrice     string `json:"last_price,omitempty"`
	LastDate      string `json:"last_date,omitempty"`
	AgeDays       *int   `json:"age_days,omitempty"`
	MaxAgeDays    int    `json:"max_age_days"`
}

// DoctorAccountIssue describes an open, zero-balance account with no postings
// for more than a year.
type DoctorAccountIssue struct {
	Account            string `json:"account"`
	Opened             string `json:"opened,omitempty"`
	LastEntryDate      string `json:"last_entry_date,omitempty"`
	DaysSinceLastEntry int    `json:"days_since_last_entry"`
}

// DoctorDuplicateIssue describes transactions that share a date, amount and
// payee/narration and therefore look like possible duplicates.
type DoctorDuplicateIssue struct {
	Date      string   `json:"date"`
	Payee     string   `json:"payee,omitempty"`
	Narration string   `json:"narration,omitempty"`
	Amount    string   `json:"amount,omitempty"`
	Currency  string   `json:"currency,omitempty"`
	Amounts   []string `json:"amounts,omitempty"`
	Count     int      `json:"count"`
	Accounts  []string `json:"accounts,omitempty"`
}

// DoctorReport is a deterministic, JSON-friendly health check of an evaluated
// ledger and its optional local price route configuration.
type DoctorReport struct {
	Status               string                 `json:"status"`
	CheckedAt            string                 `json:"checked_at"`
	Summary              DoctorSummary          `json:"summary"`
	MissingPrices        []string               `json:"missing_prices"`
	StalePrices          []DoctorPriceIssue     `json:"stale_prices"`
	InactiveZeroAccounts []DoctorAccountIssue   `json:"inactive_zero_accounts"`
	DuplicateCandidates  []DoctorDuplicateIssue `json:"duplicate_candidates"`
	ErrorCount           int                    `json:"error_count"`
	WarningCount         int                    `json:"warning_count"`
	Suggestions          []string               `json:"suggestions"`
}

// BuildDoctorReport inspects an evaluation without touching the network or any
// source ledger. priceConfigPath is optional; stale price checks run only when
// the file exists, is readable and parses as a route config. All result slices
// are non-nil and sorted deterministically. An empty evaluation is safe.
func BuildDoctorReport(evaluation ledger.Evaluation, priceConfigPath string, now time.Time) DoctorReport {
	asOf := now.Format("2006-01-02")
	report := DoctorReport{
		CheckedAt:            now.Format(time.RFC3339),
		MissingPrices:        []string{},
		StalePrices:          []DoctorPriceIssue{},
		InactiveZeroAccounts: []DoctorAccountIssue{},
		DuplicateCandidates:  []DoctorDuplicateIssue{},
		Suggestions:          []string{},
	}

	report.MissingPrices = doctorMissingPrices(evaluation, asOf)
	report.StalePrices = doctorStalePrices(evaluation, priceConfigPath, asOf)
	report.InactiveZeroAccounts = doctorInactiveZeroAccounts(evaluation, now)
	report.DuplicateCandidates = doctorDuplicateCandidates(evaluation)

	// Suspected duplicate transactions are reported as issues; missing, stale
	// and inactive findings are warnings. Evaluation diagnostics keep their own
	// severity so a ledger-level error still surfaces as an issue.
	report.ErrorCount = len(report.DuplicateCandidates)
	report.WarningCount = len(report.MissingPrices) + len(report.StalePrices) + len(report.InactiveZeroAccounts)
	for _, diag := range evaluation.Diagnostics {
		switch diag.Severity {
		case diagnostic.Error:
			report.ErrorCount++
		case diagnostic.Warning:
			report.WarningCount++
		}
	}

	report.Summary = DoctorSummary{
		MissingPrices:        len(report.MissingPrices),
		StalePrices:          len(report.StalePrices),
		InactiveZeroAccounts: len(report.InactiveZeroAccounts),
		DuplicateCandidates:  len(report.DuplicateCandidates),
		ErrorCount:           report.ErrorCount,
		WarningCount:         report.WarningCount,
	}
	report.Suggestions = doctorSuggestions(report)

	switch {
	case report.ErrorCount > 0:
		report.Status = doctorStatusIssues
	case report.WarningCount > 0:
		report.Status = doctorStatusWarnings
	default:
		report.Status = doctorStatusHealthy
	}
	return report
}

func doctorMissingPrices(evaluation ledger.Evaluation, asOf string) []string {
	missing := []string{}
	base := firstOperatingCurrency(evaluation)
	for _, commodity := range pricebatch.Commodities(evaluation, asOf) {
		if commodity == "" {
			continue
		}
		if base != "" {
			if commodity == base {
				continue
			}
			if _, _, ok := PriceAt(evaluation, commodity, base, asOf); !ok {
				missing = append(missing, commodity)
			}
			continue
		}
		// Without an operating currency every holding is "non-base"; it is
		// only healthy when at least one local price record exists.
		if !doctorHasAnyPrice(evaluation, commodity, asOf) {
			missing = append(missing, commodity)
		}
	}
	sort.Strings(missing)
	return missing
}

func doctorHasAnyPrice(evaluation ledger.Evaluation, commodity, asOf string) bool {
	for _, quote := range evaluation.Prices[commodity] {
		if asOf == "" || quote.Date.Raw <= asOf {
			return true
		}
	}
	return false
}

func doctorStalePrices(evaluation ledger.Evaluation, priceConfigPath, asOf string) []DoctorPriceIssue {
	issues := []DoctorPriceIssue{}
	path := strings.TrimSpace(priceConfigPath)
	if path == "" {
		return issues
	}
	config, err := pricesource.LoadRouteConfigFile(path)
	if err != nil || config == nil {
		return issues
	}
	status, err := pricebatch.EvaluateStatus(evaluation, config, asOf, "", -1)
	if err != nil {
		return issues
	}
	for _, item := range status.Items {
		if item.Status != pricebatch.StatusStale {
			continue
		}
		issue := DoctorPriceIssue{
			Commodity:     item.Commodity,
			QuoteCurrency: item.QuoteCurrency,
			Source:        item.Source,
			LastPrice:     item.LastPrice,
			LastDate:      item.LastDate,
			MaxAgeDays:    status.MaxAgeDays,
		}
		if item.AgeDays != nil {
			age := *item.AgeDays
			issue.AgeDays = &age
		}
		issues = append(issues, issue)
	}
	sort.Slice(issues, func(i, j int) bool {
		if issues[i].Commodity != issues[j].Commodity {
			return issues[i].Commodity < issues[j].Commodity
		}
		return issues[i].QuoteCurrency < issues[j].QuoteCurrency
	})
	return issues
}

func doctorInactiveZeroAccounts(evaluation ledger.Evaluation, now time.Time) []DoctorAccountIssue {
	issues := []DoctorAccountIssue{}
	nowDate, err := time.Parse("2006-01-02", now.Format("2006-01-02"))
	if err != nil {
		return issues
	}
	lastActivity := doctorLastPostingDates(evaluation)
	names := make([]string, 0, len(evaluation.Accounts))
	for name := range evaluation.Accounts {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		state := evaluation.Accounts[name]
		if state.Closed != nil {
			continue
		}
		if state.Opened.Raw == "" || !state.Opened.Valid() {
			continue
		}
		if !doctorBalancesZero(state) {
			continue
		}
		lastRaw := lastActivity[name]
		if lastRaw == "" {
			lastRaw = state.Opened.Raw
		}
		lastDate, err := time.Parse("2006-01-02", lastRaw)
		if err != nil {
			continue
		}
		days := int(nowDate.Sub(lastDate).Hours() / 24)
		if days <= doctorInactiveDays {
			continue
		}
		issues = append(issues, DoctorAccountIssue{
			Account:            name,
			Opened:             state.Opened.Raw,
			LastEntryDate:      lastRaw,
			DaysSinceLastEntry: days,
		})
	}
	sort.Slice(issues, func(i, j int) bool { return issues[i].Account < issues[j].Account })
	return issues
}

func doctorBalancesZero(state ledger.AccountState) bool {
	for _, amount := range state.Balances {
		if !amount.IsZero() {
			return false
		}
	}
	for _, position := range state.Positions {
		if !position.Units.IsZero() {
			return false
		}
	}
	return true
}

func doctorLastPostingDates(evaluation ledger.Evaluation) map[string]string {
	result := map[string]string{}
	for _, record := range evaluation.Entries {
		tx := doctorTransactionOf(record.Directive)
		if tx == nil {
			continue
		}
		date := record.Date.Raw
		if date == "" {
			date = tx.Date.Raw
		}
		if date == "" {
			continue
		}
		for _, posting := range tx.Postings {
			if posting.Account == "" {
				continue
			}
			if date > result[posting.Account] {
				result[posting.Account] = date
			}
		}
	}
	return result
}

func doctorDuplicateCandidates(evaluation ledger.Evaluation) []DoctorDuplicateIssue {
	type duplicateGroup struct {
		date      string
		payee     string
		narration string
		amounts   map[string]ledger.Decimal
		accounts  map[string]bool
		count     int
	}
	groups := map[string]*duplicateGroup{}
	for _, record := range evaluation.Entries {
		tx := doctorTransactionOf(record.Directive)
		if tx == nil {
			continue
		}
		date := record.Date.Raw
		if date == "" {
			date = tx.Date.Raw
		}
		if date == "" {
			continue
		}
		payee := strings.TrimSpace(tx.Payee)
		narration := strings.TrimSpace(tx.Narration)
		amounts := map[string]ledger.Decimal{}
		accounts := map[string]bool{}
		for _, posting := range tx.Postings {
			if posting.Account != "" {
				accounts[posting.Account] = true
			}
			if posting.Units == nil || posting.Units.Currency == "" || posting.Units.Number.Raw == "" {
				continue
			}
			amount := ledger.DecimalFromNumber(posting.Units.Number)
			if amount.Sign() <= 0 {
				continue
			}
			amounts[posting.Units.Currency] = amounts[posting.Units.Currency].Add(amount)
		}
		if len(amounts) == 0 {
			continue
		}
		amountKeys := make([]string, 0, len(amounts))
		for currency, amount := range amounts {
			amountKeys = append(amountKeys, currency+"="+amount.String())
		}
		sort.Strings(amountKeys)
		key := strings.Join([]string{date, payee, narration, strings.Join(amountKeys, ";")}, "\x00")
		group := groups[key]
		if group == nil {
			group = &duplicateGroup{
				date:      date,
				payee:     payee,
				narration: narration,
				amounts:   map[string]ledger.Decimal{},
				accounts:  map[string]bool{},
			}
			for currency, amount := range amounts {
				group.amounts[currency] = amount
			}
			groups[key] = group
		}
		for account := range accounts {
			group.accounts[account] = true
		}
		group.count++
	}

	issues := make([]DoctorDuplicateIssue, 0, len(groups))
	for _, group := range groups {
		if group.count < 2 {
			continue
		}
		currencies := make([]string, 0, len(group.amounts))
		amountsList := make([]string, 0, len(group.amounts))
		for currency, amount := range group.amounts {
			currencies = append(currencies, currency)
			amountsList = append(amountsList, amount.String()+" "+currency)
		}
		sort.Strings(currencies)
		sort.Strings(amountsList)
		issue := DoctorDuplicateIssue{
			Date:      group.date,
			Payee:     group.payee,
			Narration: group.narration,
			Amounts:   amountsList,
			Count:     group.count,
		}
		if len(currencies) == 1 {
			currency := currencies[0]
			issue.Amount = group.amounts[currency].String()
			issue.Currency = currency
		} else {
			issue.Amount = strings.Join(amountsList, ", ")
		}
		accounts := make([]string, 0, len(group.accounts))
		for account := range group.accounts {
			accounts = append(accounts, account)
		}
		sort.Strings(accounts)
		issue.Accounts = accounts
		issues = append(issues, issue)
	}
	sort.Slice(issues, func(i, j int) bool {
		if issues[i].Date != issues[j].Date {
			return issues[i].Date < issues[j].Date
		}
		if issues[i].Payee != issues[j].Payee {
			return issues[i].Payee < issues[j].Payee
		}
		if issues[i].Narration != issues[j].Narration {
			return issues[i].Narration < issues[j].Narration
		}
		if issues[i].Amount != issues[j].Amount {
			return issues[i].Amount < issues[j].Amount
		}
		return issues[i].Currency < issues[j].Currency
	})
	return issues
}

func doctorTransactionOf(directive ledger.Directive) *ledger.Transaction {
	switch tx := directive.(type) {
	case *ledger.Transaction:
		return tx
	case ledger.Transaction:
		return &tx
	}
	return nil
}

func doctorSuggestions(report DoctorReport) []string {
	suggestions := []string{}
	if len(report.MissingPrices) > 0 {
		suggestions = append(suggestions, "为持仓补充缺失价格记录: "+strings.Join(report.MissingPrices, ", "))
	}
	if len(report.StalePrices) > 0 {
		names := make([]string, 0, len(report.StalePrices))
		for _, issue := range report.StalePrices {
			names = append(names, issue.Commodity)
		}
		suggestions = append(suggestions, "更新过期价格记录: "+strings.Join(names, ", "))
	}
	if len(report.InactiveZeroAccounts) > 0 {
		names := make([]string, 0, len(report.InactiveZeroAccounts))
		for _, issue := range report.InactiveZeroAccounts {
			names = append(names, issue.Account)
		}
		suggestions = append(suggestions, "复核或关闭长期无分录的零余额账户: "+strings.Join(names, ", "))
	}
	if len(report.DuplicateCandidates) > 0 {
		labels := make([]string, 0, len(report.DuplicateCandidates))
		for _, issue := range report.DuplicateCandidates {
			label := issue.Date
			if issue.Payee != "" {
				label += " " + issue.Payee
			} else if issue.Narration != "" {
				label += " " + issue.Narration
			}
			labels = append(labels, label)
		}
		suggestions = append(suggestions, fmt.Sprintf("核对疑似重复交易(%d 组): %s", len(report.DuplicateCandidates), strings.Join(labels, ", ")))
	}
	if len(suggestions) == 0 {
		suggestions = append(suggestions, "未发现需要处理的问题，账本健康。")
	}
	return suggestions
}
