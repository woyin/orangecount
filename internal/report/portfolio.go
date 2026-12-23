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
	portfolioPriceOK           = "OK"
	portfolioPriceMissing      = "MISSING"
	portfolioPriceCostFallback = "COST_FALLBACK"
)

// Portfolio fallback modes for positions that carry a cost basis but no price.
const (
	portfolioFallbackNone = "none"
	portfolioFallbackCost = "cost"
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
	costFallback  bool
}

// portfolioAssetClassAggregate folds the final position rows into one asset class.
type portfolioAssetClassAggregate struct {
	name      string
	count     int
	cost      ledger.Decimal
	hasCost   bool
	market    ledger.Decimal
	hasMarket bool
	gain      ledger.Decimal
	hasGain   bool
}

// Portfolio builds a native portfolio report with per-commodity positions and
// a currency summary. Supported request parameters are date (YYYY-MM-DD),
// currency (defaults to the first operating_currency option), account
// (exact account or account prefix), exclude_cash ("true"/"false", default
// "false"), fallback ("none"/"cost", default "none") and targets
// ("Class=Weight,..."). All monetary arithmetic uses exact ledger.Decimal
// rational values.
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
	excludeCash, err := portfolioBoolParam(request, "exclude_cash")
	if err != nil {
		return Report{}, err
	}
	fallback, err := portfolioFallbackParam(request)
	if err != nil {
		return Report{}, err
	}
	targets, err := portfolioParseTargets(request.Param("targets"))
	if err != nil {
		return Report{}, err
	}
	commodityClasses := portfolioCommodityClasses(evaluation)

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
			if excludeCash && currency != "" && position.Currency == currency {
				// Report-currency cash would dilute allocation and return.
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
		} else if fallback == portfolioFallbackCost && position.hasCostTarget {
			// Cost fallback values a priced-out position at its cost basis so the
			// allocation and summary stay meaningful without inventing a price.
			position.marketValue = position.costTarget
			position.hasMarket = true
			position.costFallback = true
			totalMarket = totalMarket.Add(position.marketValue)
			position.gain = ledger.Zero()
			position.hasGain = true
			totalGain = totalGain.Add(position.gain)
			hasTotalGain = true
			position.returnPct = ledger.Zero()
			position.hasReturn = true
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
		switch {
		case position.hasPrice:
			status = portfolioPriceOK
		case position.costFallback:
			status = portfolioPriceCostFallback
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

	assetClassRows := portfolioAssetClassRows(positions, totalMarket, currency, commodityClasses, targets)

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
			{
				ID:    "asset_classes",
				Title: "Asset Classes",
				Fields: []Field{
					{Name: "asset_class", Kind: KindString},
					{Name: "positions_count", Kind: KindInteger},
					{Name: "cost_basis", Kind: KindDecimal, Nullable: true},
					{Name: "market_value", Kind: KindDecimal, Nullable: true},
					{Name: "unrealized_gain", Kind: KindDecimal, Nullable: true},
					{Name: "return_pct", Kind: KindDecimal, Nullable: true},
					{Name: "allocation_pct", Kind: KindDecimal, Nullable: true},
					{Name: "target_pct", Kind: KindDecimal, Nullable: true},
					{Name: "drift_pct", Kind: KindDecimal, Nullable: true},
					{Name: "rebalance_delta", Kind: KindDecimal, Nullable: true},
				},
				Rows: assetClassRows,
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
		case "date", "currency", "account", "exclude_cash", "fallback", "targets":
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

func portfolioRound2(value ledger.Decimal) ledger.Decimal {
	rounded, err := ledger.ParseDecimal(value.Rat().FloatString(2))
	if err != nil {
		return value
	}
	return rounded
}

func portfolioBoolParam(request Request, name string) (bool, error) {
	raw := strings.TrimSpace(request.Param(name))
	switch raw {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	default:
		return false, fmt.Errorf("invalid %s %q: want true or false", name, raw)
	}
}

func portfolioFallbackParam(request Request) (string, error) {
	raw := strings.TrimSpace(request.Param("fallback"))
	switch raw {
	case "", portfolioFallbackNone:
		return portfolioFallbackNone, nil
	case portfolioFallbackCost:
		return portfolioFallbackCost, nil
	default:
		return "", fmt.Errorf("invalid fallback %q: want none or cost", raw)
	}
}

// portfolioParseTargets parses "Class=Weight,..." into exact target weights.
func portfolioParseTargets(raw string) (map[string]ledger.Decimal, error) {
	targets := map[string]ledger.Decimal{}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return targets, nil
	}
	for _, part := range strings.Split(trimmed, ",") {
		entry := strings.TrimSpace(part)
		if entry == "" {
			return nil, fmt.Errorf("invalid targets %q: empty entry", raw)
		}
		name, weight, found := strings.Cut(entry, "=")
		name = strings.TrimSpace(name)
		if !found || name == "" {
			return nil, fmt.Errorf("invalid targets entry %q: want Class=Weight", entry)
		}
		if _, duplicate := targets[name]; duplicate {
			return nil, fmt.Errorf("invalid targets %q: duplicate class %q", raw, name)
		}
		parsed, err := ledger.ParseDecimal(strings.TrimSpace(weight))
		if err != nil {
			return nil, fmt.Errorf("invalid targets weight for %q: %w", name, err)
		}
		if parsed.Sign() < 0 {
			return nil, fmt.Errorf("invalid targets weight for %q: must be >= 0", name)
		}
		targets[name] = parsed
	}
	return targets, nil
}

// portfolioCommodityClasses reads commodity asset_class metadata, preferring the
// last declaration in source order.
func portfolioCommodityClasses(evaluation ledger.Evaluation) map[string]string {
	classes := map[string]string{}
	for _, entry := range evaluation.Entries {
		var commodity ledger.Commodity
		switch value := entry.Directive.(type) {
		case ledger.Commodity:
			commodity = value
		case *ledger.Commodity:
			if value == nil {
				continue
			}
			commodity = *value
		default:
			continue
		}
		for _, meta := range commodity.Meta {
			if meta.Key != "asset_class" {
				continue
			}
			if meta.Value.Kind != ledger.ValueString && meta.Value.Kind != ledger.ValueCurrency {
				continue
			}
			if class := strings.TrimSpace(meta.Value.String); class != "" {
				classes[commodity.Currency] = class
			}
		}
	}
	return classes
}

var portfolioFXCurrencies = map[string]bool{
	"USD": true, "EUR": true, "GBP": true, "JPY": true, "CHF": true, "CAD": true,
	"AUD": true, "NZD": true, "HKD": true, "SGD": true, "CNY": true, "CNH": true,
	"KRW": true, "TWD": true, "INR": true, "SEK": true, "NOK": true, "DKK": true,
	"RUB": true, "BRL": true, "MXN": true, "ZAR": true, "THB": true, "MYR": true,
	"IDR": true, "PHP": true, "VND": true, "TRY": true, "PLN": true, "CZK": true,
	"HUF": true, "ILS": true, "AED": true, "SAR": true,
}

// portfolioAssetClassName maps a commodity to a coarse asset class. Explicit
// commodity metadata wins; otherwise a small naming convention is applied.
func portfolioAssetClassName(commodity, currency string, classes map[string]string) string {
	if class := strings.TrimSpace(classes[commodity]); class != "" {
		return class
	}
	if currency != "" && commodity == currency {
		return "Cash"
	}
	switch {
	case strings.HasPrefix(commodity, "STOCKA_"):
		return "A-Shares"
	case strings.HasPrefix(commodity, "STOCKHK_"):
		return "HK-Shares"
	case strings.HasPrefix(commodity, "STOCKUS_"):
		return "US-Shares"
	case strings.HasPrefix(commodity, "FUND_"):
		return "Funds"
	case commodity == "AU9999":
		return "Gold"
	case strings.HasPrefix(commodity, "COIN_"), strings.HasPrefix(commodity, "NOTE_"):
		return "Collectibles"
	case portfolioFXCurrencies[commodity]:
		return "FX"
	}
	return "Other"
}

// portfolioAssetClassRows aggregates the final position rows per asset class and
// compares them with optional target weights.
func portfolioAssetClassRows(positions []*portfolioPosition, totalMarket ledger.Decimal, currency string, classes map[string]string, targets map[string]ledger.Decimal) [][]any {
	aggregates := map[string]*portfolioAssetClassAggregate{}
	names := make([]string, 0, len(positions))
	for _, position := range positions {
		name := portfolioAssetClassName(position.commodity, currency, classes)
		aggregate := aggregates[name]
		if aggregate == nil {
			aggregate = &portfolioAssetClassAggregate{name: name, cost: ledger.Zero(), market: ledger.Zero(), gain: ledger.Zero()}
			aggregates[name] = aggregate
			names = append(names, name)
		}
		aggregate.count++
		if position.hasCostTarget {
			aggregate.cost = aggregate.cost.Add(position.costTarget)
			aggregate.hasCost = true
		}
		if position.hasMarket {
			aggregate.market = aggregate.market.Add(position.marketValue)
			aggregate.hasMarket = true
		}
		if position.hasGain {
			aggregate.gain = aggregate.gain.Add(position.gain)
			aggregate.hasGain = true
		}
	}
	sort.Strings(names)
	rows := make([][]any, 0, len(names))
	for _, name := range names {
		aggregate := aggregates[name]
		returnPct := ledger.Zero()
		hasReturn := false
		if aggregate.hasCost && aggregate.hasGain && !aggregate.cost.IsZero() {
			returnPct = portfolioPercent(aggregate.gain, aggregate.cost)
			hasReturn = true
		}
		allocation := ledger.Zero()
		hasAllocation := false
		if aggregate.hasMarket && !totalMarket.IsZero() {
			allocation = portfolioPercent(aggregate.market, totalMarket)
			hasAllocation = true
		}
		target, hasTarget := targets[name]
		drift := ledger.Zero()
		hasDrift := false
		if hasAllocation && hasTarget {
			drift = portfolioRound2(allocation.Sub(target))
			hasDrift = true
		}
		rebalance := ledger.Zero()
		hasRebalance := false
		if hasTarget && aggregate.hasMarket && !totalMarket.IsZero() {
			hundred, _ := ledger.ParseDecimal("100")
			targetValue := totalMarket.Mul(target).Quo(hundred)
			rebalance = portfolioRound2(targetValue.Sub(aggregate.market))
			hasRebalance = true
		}
		rows = append(rows, []any{
			name,
			aggregate.count,
			portfolioDecimalCell(aggregate.hasCost, aggregate.cost),
			portfolioDecimalCell(aggregate.hasMarket, aggregate.market),
			portfolioDecimalCell(aggregate.hasGain, aggregate.gain),
			portfolioDecimalCell(hasReturn, returnPct),
			portfolioDecimalCell(hasAllocation, allocation),
			portfolioDecimalCell(hasTarget, target),
			portfolioDecimalCell(hasDrift, drift),
			portfolioDecimalCell(hasRebalance, rebalance),
		})
	}
	return rows
}
