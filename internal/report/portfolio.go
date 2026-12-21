// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package report

import (
	"fmt"
	"sort"
	"strings"

	"orangecount/internal/ledger"
)

const (
	portfolioPriceOK      = "OK"
	portfolioPriceMissing = "MISSING"
)

type portfolioGroupKey struct {
	commodity    string
	costCurrency string
}

type portfolioPosition struct {
	commodity     string
	quantity      ledger.Decimal
	costNative    ledger.Decimal
	costCurrency  string
	hasCost       bool
	costTarget    ledger.Decimal
	hasCostTarget bool
	price         ledger.Decimal
	priceDate     string
	hasPrice      bool
	marketValue   ledger.Decimal
	hasMarket     bool
	gain          ledger.Decimal
	hasGain       bool
	returnPct     ledger.Decimal
	hasReturn     bool
	allocation    ledger.Decimal
	hasAlloc      bool
}

// Portfolio builds a native portfolio report with per-commodity positions and
// a currency summary. Supported request parameters are date (YYYY-MM-DD),
// currency (defaults to the first operating_currency option), and account
// (exact account or account prefix). All monetary arithmetic uses exact
// ledger.Decimal rational values.
func Portfolio(evaluation ledger.Evaluation, request Request) (Report, error) {
	if err := validatePortfolioParams(request); err != nil {
		return Report{}, err
	}
	date := ""
	if parsed, err := parseCoreDate(request.Param("date")); err != nil {
		return Report{}, fmt.Errorf("invalid date: %w", err)
	} else if parsed != nil {
		date = parsed.Raw
	}
	account := strings.TrimSpace(request.Param("account"))
	currency := strings.TrimSpace(request.Param("currency"))
	if currency == "" {
		currency = firstOperatingCurrency(evaluation)
	}

	types := evaluation.AccountTypes()
	replayed := ledger.ReplayBookedInventory(evaluation, date)
	groups := map[portfolioGroupKey]*portfolioPosition{}
	for accountName, positions := range replayed.Accounts {
		if !portfolioAccountMatches(types, accountName, account) {
			continue
		}
		for _, position := range positions {
			if position.Units.IsZero() || position.Currency == "" {
				continue
			}
			key := portfolioGroupKey{commodity: position.Currency}
			hasCost := position.Cost != nil
			costCurrency := ""
			costNative := ledger.Zero()
			if hasCost {
				costCurrency = position.Cost.Currency
				costNative = position.Units.Mul(position.Cost.Number)
			} else if currency != "" && position.Currency == currency {
				// Cash in the report currency is its own cost basis.
				hasCost = true
				costCurrency = position.Currency
				costNative = position.Units
			}
			key.costCurrency = costCurrency
			group := groups[key]
			if group == nil {
				group = &portfolioPosition{
					commodity:    position.Currency,
					quantity:     ledger.Zero(),
					costNative:   ledger.Zero(),
					costCurrency: costCurrency,
					hasCost:      hasCost,
				}
				groups[key] = group
			}
			group.quantity = group.quantity.Add(position.Units)
			if hasCost {
				group.hasCost = true
				group.costNative = group.costNative.Add(costNative)
			}
		}
	}

	keys := make([]portfolioGroupKey, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].commodity != keys[j].commodity {
			return keys[i].commodity < keys[j].commodity
		}
		return keys[i].costCurrency < keys[j].costCurrency
	})

	positions := make([]*portfolioPosition, 0, len(keys))
	totalCost := ledger.Zero()
	totalMarket := ledger.Zero()
	totalGain := ledger.Zero()
	hasTotalGain := false
	missingPrices := 0
	for _, key := range keys {
		position := groups[key]
		if position.quantity.IsZero() {
			continue
		}
		quoteCurrency := currency
		if quoteCurrency == "" && position.hasCost {
			quoteCurrency = position.costCurrency
		}
		if position.hasCost {
			switch {
			case quoteCurrency == "" || position.costCurrency == quoteCurrency:
				position.costTarget = position.costNative
				position.hasCostTarget = true
			default:
				if rate, _, ok := PriceAt(evaluation, position.costCurrency, quoteCurrency, date); ok {
					position.costTarget = position.costNative.Mul(rate)
					position.hasCostTarget = true
				}
			}
			if position.hasCostTarget {
				totalCost = totalCost.Add(position.costTarget)
			}
		}
		if quoteCurrency != "" {
			if position.commodity == quoteCurrency {
				one, _ := ledger.ParseDecimal("1")
				position.price = one
				position.priceDate = date
				position.hasPrice = true
			} else if rate, used, ok := PriceAt(evaluation, position.commodity, quoteCurrency, date); ok {
				position.price = rate
				position.priceDate = used.Date
				position.hasPrice = true
			}
		}
		if position.hasPrice {
			position.marketValue = position.quantity.Mul(position.price)
			position.hasMarket = true
			totalMarket = totalMarket.Add(position.marketValue)
			if position.hasCostTarget {
				position.gain = position.marketValue.Sub(position.costTarget)
				position.hasGain = true
				totalGain = totalGain.Add(position.gain)
				hasTotalGain = true
				if !position.costTarget.IsZero() {
					position.returnPct = portfolioPercent(position.gain, position.costTarget)
					position.hasReturn = true
				}
			}
		} else {
			missingPrices++
		}
		positions = append(positions, position)
	}
	for _, position := range positions {
		if position.hasMarket && !totalMarket.IsZero() {
			position.allocation = portfolioPercent(position.marketValue, totalMarket)
			position.hasAlloc = true
		}
	}

	positionRows := make([][]any, 0, len(positions))
	for _, position := range positions {
		status := portfolioPriceMissing
		if position.hasPrice {
			status = portfolioPriceOK
		}
		costCurrency := any(nil)
		if position.hasCost {
			costCurrency = position.costCurrency
		}
		priceDate := any(nil)
		if position.hasPrice {
			priceDate = position.priceDate
		}
		positionRows = append(positionRows, []any{
			position.commodity,
			position.quantity,
			portfolioDecimalCell(position.hasCost, position.costNative),
			costCurrency,
			portfolioDecimalCell(position.hasPrice, position.price),
			priceDate,
			portfolioDecimalCell(position.hasMarket, position.marketValue),
			portfolioDecimalCell(position.hasGain, position.gain),
			portfolioDecimalCell(position.hasReturn, position.returnPct),
			portfolioDecimalCell(position.hasAlloc, position.allocation),
			status,
		})
	}

	summaryGain := any(nil)
	summaryReturn := any(nil)
	if hasTotalGain {
		summaryGain = totalGain
		if !totalCost.IsZero() {
			summaryReturn = portfolioPercent(totalGain, totalCost)
		}
	}
	summaryRow := []any{
		currency,
		totalCost,
		totalMarket,
		summaryGain,
		summaryReturn,
		len(positions),
		missingPrices,
	}

	report := Report{
		ID:    "portfolio",
		Title: "Portfolio",
		Tables: []Table{
			{
				ID:    "positions",
				Title: "Positions",
				Fields: []Field{
					{Name: "commodity", Kind: KindString},
					{Name: "quantity", Kind: KindDecimal},
					{Name: "cost_basis", Kind: KindDecimal, Nullable: true},
					{Name: "cost_currency", Kind: KindString, Nullable: true},
					{Name: "market_price", Kind: KindDecimal, Nullable: true},
					{Name: "price_date", Kind: KindString, Nullable: true},
					{Name: "market_value", Kind: KindDecimal, Nullable: true},
					{Name: "unrealized_gain", Kind: KindDecimal, Nullable: true},
					{Name: "return_pct", Kind: KindDecimal, Nullable: true},
					{Name: "allocation_pct", Kind: KindDecimal, Nullable: true},
					{Name: "price_status", Kind: KindString},
				},
				Rows: positionRows,
			},
			{
				ID:    "summary",
				Title: "Summary",
				Fields: []Field{
					{Name: "currency", Kind: KindString},
					{Name: "total_cost", Kind: KindDecimal},
					{Name: "total_market_value", Kind: KindDecimal},
					{Name: "unrealized_gain", Kind: KindDecimal, Nullable: true},
					{Name: "return_pct", Kind: KindDecimal, Nullable: true},
					{Name: "positions_count", Kind: KindInteger},
					{Name: "missing_prices", Kind: KindInteger},
				},
				Rows: [][]any{summaryRow},
			},
		},
	}
	if err := report.Validate(); err != nil {
		return Report{}, err
	}
	return report, nil
}

func validatePortfolioParams(request Request) error {
	for key := range request.Params {
		switch key {
		case "date", "currency", "account":
		default:
			return fmt.Errorf("unsupported parameter %q", key)
		}
	}
	return nil
}

func firstOperatingCurrency(evaluation ledger.Evaluation) string {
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

func portfolioAccountMatches(types ledger.AccountTypes, name, account string) bool {
	if account != "" {
		return name == account || strings.HasPrefix(name, account+":")
	}
	kind := types.TypeOf(name)
	return kind == "Assets" || kind == "Liabilities"
}

func portfolioPercent(part, whole ledger.Decimal) ledger.Decimal {
	hundred, _ := ledger.ParseDecimal("100")
	exact := part.Quo(whole).Mul(hundred)
	rounded, err := ledger.ParseDecimal(exact.Rat().FloatString(2))
	if err != nil {
		return exact
	}
	return rounded
}

func portfolioDecimalCell(present bool, value ledger.Decimal) any {
	if !present {
		return nil
	}
	return value
}
