// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

// Package pricebatch selects the commodities and direct quotes a price fetch
// batch needs from an evaluated ledger snapshot.
package pricebatch

import (
	"sort"

	"orangecount/internal/ledger"
)

// Commodities returns the commodities held with a non-zero balance in an
// Assets or Liabilities account as of date (YYYY-MM-DD), using the already
// evaluated account state. Holdings are aggregated per account, deduplicated
// across accounts, and sorted. An empty date uses the full evaluation.
//
// Account classification goes through Evaluation.AccountTypes so custom
// name_* roots and localized root schemes are honored. Only posting units
// (account balances) count; a lot's cost currency is not a holding by itself.
func Commodities(ev ledger.Evaluation, date string) []string {
	balances := asOfBalances(ev, date)
	types := ev.AccountTypes()
	held := make(map[string]bool)
	for account, byCurrency := range balances {
		kind := types.TypeOf(account)
		if kind != "Assets" && kind != "Liabilities" {
			continue
		}
		for currency, amount := range byCurrency {
			if currency != "" && !amount.IsZero() {
				held[currency] = true
			}
		}
	}
	commodities := make([]string, 0, len(held))
	for currency := range held {
		commodities = append(commodities, currency)
	}
	sort.Strings(commodities)
	return commodities
}

// asOfBalances starts from the evaluated final balances and removes postings
// dated after date so future transactions do not affect an as-of view.
func asOfBalances(ev ledger.Evaluation, date string) map[string]map[string]ledger.Decimal {
	balances := make(map[string]map[string]ledger.Decimal, len(ev.Accounts))
	for account, state := range ev.Accounts {
		byCurrency := make(map[string]ledger.Decimal, len(state.Balances))
		for currency, amount := range state.Balances {
			byCurrency[currency] = amount
		}
		balances[account] = byCurrency
	}
	if date == "" {
		return balances
	}
	for _, record := range ev.Entries {
		if record.Date.Raw <= date {
			continue
		}
		transaction := transactionOf(record.Directive)
		if transaction == nil {
			continue
		}
		for _, posting := range transaction.Postings {
			if posting.Units == nil || posting.Units.Currency == "" || posting.Units.Number.Raw == "" {
				continue
			}
			byCurrency := balances[posting.Account]
			if byCurrency == nil {
				byCurrency = make(map[string]ledger.Decimal)
				balances[posting.Account] = byCurrency
			}
			amount := ledger.DecimalFromNumber(posting.Units.Number)
			byCurrency[posting.Units.Currency] = byCurrency[posting.Units.Currency].Sub(amount)
		}
	}
	return balances
}

func transactionOf(directive ledger.Directive) *ledger.Transaction {
	switch tx := directive.(type) {
	case *ledger.Transaction:
		return tx
	case ledger.Transaction:
		return &tx
	}
	return nil
}

// Latest returns the latest direct price quote for base in quote at or before
// date. Equal-date quotes use the last source-order entry; an empty date uses
// the latest available quote. Inverse quotes are not considered.
func Latest(ev ledger.Evaluation, base, quote, date string) (ledger.PriceQuote, bool) {
	var latest ledger.PriceQuote
	found := false
	for _, candidate := range ev.Prices[base] {
		if candidate.Currency != quote {
			continue
		}
		if date != "" && candidate.Date.Raw > date {
			continue
		}
		if !found || candidate.Date.Raw >= latest.Date.Raw {
			latest, found = candidate, true
		}
	}
	return latest, found
}
