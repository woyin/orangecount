// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package report

import (
	"math"
	"sort"
	"strings"
	"time"

	"orangecount/internal/ledger"
)

// PortfolioCashflow is a single dated cash flow used by the XIRR solver.
// Positive amounts are inflows (sale proceeds or terminal value), negative
// amounts are outflows (purchases or contributions).
type PortfolioCashflow struct {
	Date   string
	Amount float64
}

// PortfolioPositionAnalytics holds per-commodity realized performance.
type PortfolioPositionAnalytics struct {
	Commodity    string   `json:"commodity"`
	RealizedGain string   `json:"realized_gain"`
	XIRR         *float64 `json:"xirr,omitempty"`
}

// PortfolioHistoryPoint is one point on the cost-basis vs market-value curve.
type PortfolioHistoryPoint struct {
	Date           string `json:"date"`
	CostBasis      string `json:"cost_basis"`
	MarketValue    string `json:"market_value"`
	UnrealizedGain string `json:"unrealized_gain"`
}

// PortfolioAnalytics is the aggregate portfolio performance view.
type PortfolioAnalytics struct {
	Currency          string                       `json:"currency"`
	AsOf              string                       `json:"as_of"`
	TotalRealizedGain string                       `json:"total_realized_gain"`
	TotalXIRR         *float64                     `json:"total_xirr,omitempty"`
	Positions         []PortfolioPositionAnalytics `json:"positions"`
	History           []PortfolioHistoryPoint      `json:"history"`
}

// PortfolioXIRR computes the annualized internal rate of return for the given
// cash flows using an Actual/365.0 day count. It requires at least one positive
// and one negative cash flow; otherwise it returns (0, false). A Newton-Raphson
// iteration is attempted first and a bisection fallback guarantees convergence
// when Newton stalls or diverges.
func PortfolioXIRR(cashflows []PortfolioCashflow) (float64, bool) {
	hasPositive, hasNegative := false, false
	for _, flow := range cashflows {
		switch {
		case flow.Amount > 0:
			hasPositive = true
		case flow.Amount < 0:
			hasNegative = true
		}
	}
	if !hasPositive || !hasNegative {
		return 0, false
	}

	parsed := make([]time.Time, len(cashflows))
	var first time.Time
	for index, flow := range cashflows {
		at, err := time.Parse("2006-01-02", flow.Date)
		if err != nil {
			return 0, false
		}
		parsed[index] = at
		if index == 0 || at.Before(first) {
			first = at
		}
	}

	times := make([]float64, len(cashflows))
	amounts := make([]float64, len(cashflows))
	for index := range cashflows {
		days := parsed[index].Sub(first).Hours() / 24
		times[index] = days / 365.0
		amounts[index] = cashflows[index].Amount
	}

	npv := func(rate float64) float64 {
		if rate <= -1 {
			return math.Inf(1)
		}
		logBase := math.Log1p(rate)
		sum := 0.0
		for index := range amounts {
			sum += amounts[index] * math.Exp(-times[index]*logBase)
		}
		return sum
	}
	derivative := func(rate float64) float64 {
		if rate <= -1 {
			return 0
		}
		logBase := math.Log1p(rate)
		sum := 0.0
		for index := range amounts {
			sum += -times[index] * amounts[index] * math.Exp(-(times[index]+1)*logBase)
		}
		return sum
	}

	// Newton-Raphson.
	rate := 0.1
	for iteration := 0; iteration < 100; iteration++ {
		value := npv(rate)
		if math.Abs(value) < 1e-10 {
			return rate, true
		}
		slope := derivative(rate)
		if slope == 0 || math.IsNaN(slope) || math.IsInf(slope, 0) {
			break
		}
		next := rate - value/slope
		if next <= -1 {
			next = -0.999999999
		}
		if math.IsNaN(next) || math.IsInf(next, 0) {
			break
		}
		if math.Abs(next-rate) < 1e-12 {
			if math.Abs(npv(next)) < 1e-7 {
				return next, true
			}
			break
		}
		rate = next
	}

	// Bisection fallback.
	if low, high, ok := xirrBracket(npv); ok {
		if low == high {
			return low, true
		}
		return xirrBisect(npv, low, high)
	}
	return 0, false
}

func xirrBracket(npv func(float64) float64) (float64, float64, bool) {
	grid := []float64{
		-0.999999, -0.999, -0.99, -0.95, -0.9, -0.8, -0.7, -0.6, -0.5,
		-0.4, -0.3, -0.2, -0.1, 0, 0.05, 0.1, 0.2, 0.3, 0.5, 0.75,
		1, 1.5, 2, 3, 5, 10, 20, 50, 100, 1000, 1e6,
	}
	previousRate := grid[0]
	previousValue := npv(previousRate)
	if previousValue == 0 {
		return previousRate, previousRate, true
	}
	for _, candidate := range grid[1:] {
		value := npv(candidate)
		if value == 0 {
			return candidate, candidate, true
		}
		if math.IsNaN(value) || math.IsInf(value, 0) || math.IsNaN(previousValue) || math.IsInf(previousValue, 0) {
			previousRate, previousValue = candidate, value
			continue
		}
		if (previousValue < 0) != (value < 0) {
			return previousRate, candidate, true
		}
		previousRate, previousValue = candidate, value
	}
	return 0, 0, false
}

func xirrBisect(npv func(float64) float64, low, high float64) (float64, bool) {
	lowValue := npv(low)
	for iteration := 0; iteration < 200; iteration++ {
		mid := (low + high) / 2
		midValue := npv(mid)
		if midValue == 0 || math.Abs(high-low) < 1e-12 {
			return mid, true
		}
		if (lowValue < 0) == (midValue < 0) {
			low = mid
			lowValue = midValue
		} else {
			high = mid
		}
	}
	return (low + high) / 2, true
}

type portfolioSnapshotPosition struct {
	commodity   string
	quantity    ledger.Decimal
	costBasis   ledger.Decimal
	hasCost     bool
	marketValue ledger.Decimal
	hasMarket   bool
}

// BuildPortfolioAnalytics derives realized gains, XIRR and a dated cost-basis
// vs market-value history from the evaluated ledger. All monetary arithmetic
// uses exact ledger.Decimal values; floats appear only inside the XIRR solver.
func BuildPortfolioAnalytics(evaluation ledger.Evaluation, date, currency, account string) PortfolioAnalytics {
	types := evaluation.AccountTypes()
	asOf := strings.TrimSpace(date)
	account = strings.TrimSpace(account)
	currency = strings.TrimSpace(currency)
	if currency == "" {
		currency = firstOperatingCurrency(evaluation)
	}
	result := PortfolioAnalytics{
		Currency:          currency,
		AsOf:              asOf,
		TotalRealizedGain: ledger.Zero().String(),
		Positions:         []PortfolioPositionAnalytics{},
		History:           []PortfolioHistoryPoint{},
	}

	replay := ledger.ReplayBookedInventory(evaluation, asOf)
	cashflows := map[string][]PortfolioCashflow{}
	realized := map[string]ledger.Decimal{}
	totalRealized := ledger.Zero()

	for _, change := range replay.Changes {
		tx := evaluatedTransaction(evaluation.Entries[change.EntryIndex])
		if tx == nil || change.PostingIndex >= len(tx.Postings) {
			continue
		}
		if asOf != "" && tx.Date.Raw > asOf {
			continue
		}
		if !portfolioAccountMatches(types, change.Account, account) {
			continue
		}
		posting := tx.Postings[change.PostingIndex]
		if posting.Flag == "M" || change.Position.Currency == "" {
			continue
		}
		commodity := change.Position.Currency
		switch change.Position.Units.Sign() {
		case 1:
			if change.Position.Cost == nil {
				continue
			}
			cost := change.Position.Units.Mul(change.Position.Cost.Number)
			converted, ok := convertPortfolioAmount(evaluation, cost, change.Position.Cost.Currency, currency, tx.Date.Raw)
			if !ok {
				continue
			}
			cashflows[commodity] = append(cashflows[commodity], PortfolioCashflow{Date: tx.Date.Raw, Amount: -portfolioFloat(converted)})
		case -1:
			if change.Consumed.IsZero() || posting.Price == nil {
				continue
			}
			basis := ledger.Zero()
			costCurrency := ""
			valid := len(change.ConsumedLots) > 0
			for _, lot := range change.ConsumedLots {
				if lot.Cost == nil {
					valid = false
					break
				}
				if costCurrency == "" {
					costCurrency = lot.Cost.Currency
				}
				basis = basis.Add(lot.Units.Mul(lot.Cost.Number))
			}
			if !valid {
				continue
			}
			proceeds := ledger.DecimalFromNumber(posting.Price.Amount.Number)
			if !posting.Price.Total {
				proceeds = proceeds.Mul(change.Consumed)
			}
			proceedsAtCost, ok := convertPortfolioAmount(evaluation, proceeds, posting.Price.Amount.Currency, costCurrency, tx.Date.Raw)
			if !ok {
				continue
			}
			gainConverted, ok := convertPortfolioAmount(evaluation, proceedsAtCost.Sub(basis), costCurrency, currency, tx.Date.Raw)
			if !ok {
				continue
			}
			realized[commodity] = realized[commodity].Add(gainConverted)
			totalRealized = totalRealized.Add(gainConverted)
			if proceedsConverted, ok := convertPortfolioAmount(evaluation, proceedsAtCost, costCurrency, currency, tx.Date.Raw); ok {
				cashflows[commodity] = append(cashflows[commodity], PortfolioCashflow{Date: tx.Date.Raw, Amount: portfolioFloat(proceedsConverted)})
			}
		}
	}

	snapshot := portfolioSnapshotAt(evaluation, asOf, currency, account)
	commodities := map[string]bool{}
	for commodity, position := range snapshot {
		if !position.quantity.IsZero() {
			commodities[commodity] = true
		}
	}
	for commodity := range realized {
		commodities[commodity] = true
	}
	for commodity := range cashflows {
		commodities[commodity] = true
	}
	names := make([]string, 0, len(commodities))
	for commodity := range commodities {
		names = append(names, commodity)
	}
	sort.Strings(names)

	totalCashflows := []PortfolioCashflow{}
	for _, commodity := range names {
		flows := append([]PortfolioCashflow(nil), cashflows[commodity]...)
		if position := snapshot[commodity]; position != nil && !position.quantity.IsZero() && position.hasMarket {
			flows = append(flows, PortfolioCashflow{Date: asOf, Amount: portfolioFloat(position.marketValue)})
		}
		totalCashflows = append(totalCashflows, flows...)
		item := PortfolioPositionAnalytics{
			Commodity:    commodity,
			RealizedGain: realized[commodity].String(),
		}
		if rate, ok := PortfolioXIRR(flows); ok {
			value := rate
			item.XIRR = &value
		}
		result.Positions = append(result.Positions, item)
	}

	result.TotalRealizedGain = totalRealized.String()
	if rate, ok := PortfolioXIRR(totalCashflows); ok {
		value := rate
		result.TotalXIRR = &value
	}
	result.History = portfolioHistory(evaluation, asOf, currency, account)
	return result
}

func portfolioSnapshotAt(evaluation ledger.Evaluation, cutoff, currency, account string) map[string]*portfolioSnapshotPosition {
	types := evaluation.AccountTypes()
	replay := ledger.ReplayBookedInventory(evaluation, cutoff)
	result := map[string]*portfolioSnapshotPosition{}
	for accountName, positions := range replay.Accounts {
		if !portfolioAccountMatches(types, accountName, account) {
			continue
		}
		for _, position := range positions {
			if position.Units.IsZero() || position.Currency == "" {
				continue
			}
			entry := result[position.Currency]
			if entry == nil {
				entry = &portfolioSnapshotPosition{commodity: position.Currency}
				result[position.Currency] = entry
			}
			entry.quantity = entry.quantity.Add(position.Units)
			if position.Cost != nil {
				native := position.Units.Mul(position.Cost.Number)
				if converted, ok := convertPortfolioAmount(evaluation, native, position.Cost.Currency, currency, cutoff); ok {
					entry.costBasis = entry.costBasis.Add(converted)
					entry.hasCost = true
				}
			} else if currency != "" && position.Currency == currency {
				entry.costBasis = entry.costBasis.Add(position.Units)
				entry.hasCost = true
			}
		}
	}
	for _, entry := range result {
		if entry.quantity.IsZero() || currency == "" {
			continue
		}
		if entry.commodity == currency {
			entry.marketValue = entry.quantity
			entry.hasMarket = true
		} else if rate, _, ok := PriceAt(evaluation, entry.commodity, currency, cutoff); ok {
			entry.marketValue = entry.quantity.Mul(rate)
			entry.hasMarket = true
		}
	}
	return result
}

func portfolioHistory(evaluation ledger.Evaluation, asOf, currency, account string) []PortfolioHistoryPoint {
	dateSet := map[string]bool{}
	for _, entry := range evaluation.Entries {
		if asOf != "" && entry.Date.Raw > asOf {
			continue
		}
		if entry.Date.Raw != "" {
			dateSet[entry.Date.Raw] = true
		}
	}
	for _, quotes := range evaluation.Prices {
		for _, quote := range quotes {
			if asOf != "" && quote.Date.Raw > asOf {
				continue
			}
			if quote.Date.Raw != "" {
				dateSet[quote.Date.Raw] = true
			}
		}
	}
	if asOf != "" && len(dateSet) > 0 {
		dateSet[asOf] = true
	}
	dates := make([]string, 0, len(dateSet))
	for date := range dateSet {
		dates = append(dates, date)
	}
	sort.Strings(dates)

	history := make([]PortfolioHistoryPoint, 0, len(dates))
	for _, date := range dates {
		snapshot := portfolioSnapshotAt(evaluation, date, currency, account)
		cost := ledger.Zero()
		market := ledger.Zero()
		hasCost, hasMarket := false, false
		for _, position := range snapshot {
			if position.quantity.IsZero() {
				continue
			}
			if position.hasCost {
				cost = cost.Add(position.costBasis)
				hasCost = true
			}
			if position.hasMarket {
				market = market.Add(position.marketValue)
				hasMarket = true
			}
		}
		unrealized := ledger.Zero()
		if hasCost && hasMarket {
			unrealized = market.Sub(cost)
		}
		history = append(history, PortfolioHistoryPoint{
			Date:           date,
			CostBasis:      cost.String(),
			MarketValue:    market.String(),
			UnrealizedGain: unrealized.String(),
		})
	}
	return history
}

func convertPortfolioAmount(evaluation ledger.Evaluation, amount ledger.Decimal, from, to, asOf string) (ledger.Decimal, bool) {
	if to == "" || from == to {
		return amount, true
	}
	if rate, _, ok := PriceAt(evaluation, from, to, asOf); ok {
		return amount.Mul(rate), true
	}
	return ledger.Zero(), false
}

func portfolioFloat(value ledger.Decimal) float64 {
	f, _ := value.Rat().Float64()
	return f
}
