// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package report

import (
	"math"
	"sort"
	"strings"
	"time"

	"orangecount/internal/ledger"
	"orangecount/internal/source"
)

// PortfolioCashflow is a single dated cash flow used by the XIRR solver.
// Positive amounts are inflows (sale proceeds or terminal value), negative
// amounts are outflows (purchases or contributions).
type PortfolioCashflow struct {
	Date   string
	Amount float64
}

// PortfolioAnalyticsOptions configures BuildPortfolioAnalyticsWithOptions.
type PortfolioAnalyticsOptions struct {
	Date        string
	Currency    string
	Account     string
	ExcludeCash bool
	Fallback    string
	Targets     map[string]float64
}

// PortfolioLotDetail describes one open tax lot for a commodity.
type PortfolioLotDetail struct {
	Account         string   `json:"account"`
	AcquisitionDate string   `json:"acquisition_date"`
	HoldingDays     int      `json:"holding_days"`
	Quantity        string   `json:"quantity"`
	UnitCost        string   `json:"unit_cost"`
	CostCurrency    string   `json:"cost_currency"`
	CostBasis       string   `json:"cost_basis"`
	MarketValue     string   `json:"market_value"`
	UnrealizedGain  string   `json:"unrealized_gain"`
	ReturnPct       *float64 `json:"return_pct,omitempty"`
	Label           string   `json:"label"`
}

// PortfolioActivityEvent is one recent buy, sell or dividend event.
type PortfolioActivityEvent struct {
	Date      string `json:"date"`
	Type      string `json:"type"`
	Account   string `json:"account"`
	Quantity  string `json:"quantity"`
	Amount    string `json:"amount"`
	Currency  string `json:"currency"`
	Narration string `json:"narration"`
}

// PortfolioAssetClassSummary aggregates positions by asset class.
type PortfolioAssetClassSummary struct {
	AssetClass      string   `json:"asset_class"`
	Count           int      `json:"count"`
	CostBasis       string   `json:"cost_basis"`
	MarketValue     string   `json:"market_value"`
	UnrealizedGain  string   `json:"unrealized_gain"`
	RealizedGain    string   `json:"realized_gain"`
	DividendsIncome string   `json:"dividends_income"`
	TotalGain       string   `json:"total_gain"`
	AllocationPct   float64  `json:"allocation_pct"`
	TargetPct       *float64 `json:"target_pct,omitempty"`
	DriftPct        *float64 `json:"drift_pct,omitempty"`
	RebalanceDelta  *float64 `json:"rebalance_delta,omitempty"`
}

// PortfolioContributor is a top gainer or detractor.
type PortfolioContributor struct {
	Commodity      string   `json:"commodity"`
	AssetClass     string   `json:"asset_class"`
	TotalGain      string   `json:"total_gain"`
	TotalReturnPct *float64 `json:"total_return_pct,omitempty"`
	gain           ledger.Decimal
}

// PortfolioPositionAnalytics holds per-commodity realized performance.
type PortfolioPositionAnalytics struct {
	Commodity       string                   `json:"commodity"`
	RealizedGain    string                   `json:"realized_gain"`
	XIRR            *float64                 `json:"xirr,omitempty"`
	AssetClass      string                   `json:"asset_class"`
	DividendsIncome string                   `json:"dividends_income"`
	UnrealizedGain  string                   `json:"unrealized_gain"`
	TotalGain       string                   `json:"total_gain"`
	TotalReturnPct  *float64                 `json:"total_return_pct,omitempty"`
	Lots            []PortfolioLotDetail     `json:"lots"`
	RecentEvents    []PortfolioActivityEvent `json:"recent_events"`
}

// PortfolioHistoryPoint is one point on the cost-basis vs market-value curve.
type PortfolioHistoryPoint struct {
	Date           string  `json:"date"`
	CostBasis      string  `json:"cost_basis"`
	MarketValue    string  `json:"market_value"`
	UnrealizedGain string  `json:"unrealized_gain"`
	TWRRNav        float64 `json:"twrr_nav"`
}

// PortfolioAnalytics is the aggregate portfolio performance view.
type PortfolioAnalytics struct {
	Currency              string                       `json:"currency"`
	AsOf                  string                       `json:"as_of"`
	TotalRealizedGain     string                       `json:"total_realized_gain"`
	TotalXIRR             *float64                     `json:"total_xirr,omitempty"`
	Positions             []PortfolioPositionAnalytics `json:"positions"`
	History               []PortfolioHistoryPoint      `json:"history"`
	ExcludeCash           bool                         `json:"exclude_cash"`
	Fallback              string                       `json:"fallback"`
	TotalCost             string                       `json:"total_cost"`
	TotalMarketValue      string                       `json:"total_market_value"`
	TotalUnrealizedGain   string                       `json:"total_unrealized_gain"`
	TotalDividendsIncome  string                       `json:"total_dividends_income"`
	TotalGain             string                       `json:"total_gain"`
	TotalReturnPct        *float64                     `json:"total_return_pct,omitempty"`
	TWRR                  *float64                     `json:"twrr,omitempty"`
	MaxDrawdownPct        *float64                     `json:"max_drawdown_pct,omitempty"`
	MaxDrawdownPeakDate   string                       `json:"max_drawdown_peak_date"`
	MaxDrawdownTroughDate string                       `json:"max_drawdown_trough_date"`
	AssetClasses          []PortfolioAssetClassSummary `json:"asset_classes"`
	TopGainers            []PortfolioContributor       `json:"top_gainers"`
	TopDetractors         []PortfolioContributor       `json:"top_detractors"`
}

// ClassifyPortfolioCommodity returns the asset class for a commodity. It first
// consults the commodity directive's asset_class metadata and otherwise falls
// back to deterministic naming rules.
func ClassifyPortfolioCommodity(evaluation ledger.Evaluation, commodity, operatingCurrency string) string {
	commodity = strings.TrimSpace(commodity)
	operatingCurrency = strings.TrimSpace(operatingCurrency)
	for _, entry := range evaluation.Entries {
		var declared *ledger.Commodity
		switch value := entry.Directive.(type) {
		case *ledger.Commodity:
			declared = value
		case ledger.Commodity:
			declared = &value
		}
		if declared == nil || declared.Currency != commodity {
			continue
		}
		for _, meta := range declared.Meta {
			if !strings.EqualFold(strings.TrimSpace(meta.Key), "asset_class") {
				continue
			}
			if text := ledgerValueText(meta.Value); text != "" {
				return text
			}
		}
	}
	upper := strings.ToUpper(commodity)
	switch {
	case operatingCurrency != "" && commodity == operatingCurrency:
		return "Cash"
	case strings.HasPrefix(upper, "STOCKA_"):
		return "A-Shares"
	case strings.HasPrefix(upper, "STOCKHK_"):
		return "HK-Shares"
	case strings.HasPrefix(upper, "STOCKUS_"):
		return "US-Shares"
	case strings.HasPrefix(upper, "FUND_"):
		return "Funds"
	case upper == "AU9999" || strings.Contains(upper, "GOLD"):
		return "Gold"
	case upper == "USD" || upper == "EUR" || upper == "HKD" || upper == "JPY" ||
		upper == "AUD" || upper == "GBP" || upper == "SGD" || upper == "CHF" || upper == "CAD":
		return "FX"
	case strings.HasPrefix(upper, "COIN_") || strings.HasPrefix(upper, "NOTE_"):
		return "Collectibles"
	default:
		return "Other"
	}
}

func ledgerValueText(value ledger.Value) string {
	switch value.Kind {
	case ledger.ValueString, ledger.ValueCurrency, ledger.ValueAccount:
		return strings.TrimSpace(value.String)
	default:
		return strings.TrimSpace(value.Raw)
	}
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
	return BuildPortfolioAnalyticsWithOptions(evaluation, PortfolioAnalyticsOptions{
		Date:     date,
		Currency: currency,
		Account:  account,
	})
}

// BuildPortfolioAnalyticsWithOptions is the configurable form of
// BuildPortfolioAnalytics. With default options it produces exactly the same
// values as BuildPortfolioAnalytics.
func BuildPortfolioAnalyticsWithOptions(evaluation ledger.Evaluation, opts PortfolioAnalyticsOptions) PortfolioAnalytics {
	types := evaluation.AccountTypes()
	requestedAsOf := strings.TrimSpace(opts.Date)
	asOf := requestedAsOf
	if asOf == "" {
		asOf = portfolioEffectiveAsOf(evaluation)
	}
	account := strings.TrimSpace(opts.Account)
	currency := strings.TrimSpace(opts.Currency)
	if currency == "" {
		currency = firstOperatingCurrency(evaluation)
	}
	fallback := strings.ToLower(strings.TrimSpace(opts.Fallback))
	switch fallback {
	case "cost":
		fallback = "cost"
	case "", "none":
		fallback = "none"
	default:
		fallback = "none"
	}

	classCache := map[string]string{}
	classify := func(commodity string) string {
		if cached, ok := classCache[commodity]; ok {
			return cached
		}
		value := ClassifyPortfolioCommodity(evaluation, commodity, currency)
		classCache[commodity] = value
		return value
	}
	excluded := func(commodity string) bool {
		return opts.ExcludeCash && classify(commodity) == "Cash"
	}

	result := PortfolioAnalytics{
		Currency:          currency,
		AsOf:              requestedAsOf,
		TotalRealizedGain: ledger.Zero().String(),
		Positions:         []PortfolioPositionAnalytics{},
		History:           []PortfolioHistoryPoint{},
		ExcludeCash:       opts.ExcludeCash,
		Fallback:          fallback,
		AssetClasses:      []PortfolioAssetClassSummary{},
		TopGainers:        []PortfolioContributor{},
		TopDetractors:     []PortfolioContributor{},
	}

	replay := ledger.ReplayBookedInventory(evaluation, asOf)
	cashflows := map[string][]PortfolioCashflow{}
	realized := map[string]ledger.Decimal{}
	events := map[string][]PortfolioActivityEvent{}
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
		if excluded(commodity) {
			continue
		}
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
			events[commodity] = append(events[commodity], PortfolioActivityEvent{
				Date:      tx.Date.Raw,
				Type:      "buy",
				Account:   change.Account,
				Quantity:  change.Position.Units.String(),
				Amount:    converted.String(),
				Currency:  currency,
				Narration: tx.Narration,
			})
		case -1:
			if change.Consumed.IsZero() {
				continue
			}
			proceedsAtCost, basis, costCurrency, ok := portfolioSellProceeds(evaluation, tx, change, tx.Date.Raw)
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
				events[commodity] = append(events[commodity], PortfolioActivityEvent{
					Date:      tx.Date.Raw,
					Type:      "sell",
					Account:   change.Account,
					Quantity:  change.Position.Units.String(),
					Amount:    proceedsConverted.String(),
					Currency:  currency,
					Narration: tx.Narration,
				})
			}
		}
	}

	snapshot := portfolioSnapshotAtOptions(evaluation, asOf, currency, account, opts.ExcludeCash, fallback, classify)
	lotDates := portfolioLotDates(evaluation)

	allowed := map[string]bool{}
	for _, entry := range evaluation.Entries {
		var declared *ledger.Commodity
		switch value := entry.Directive.(type) {
		case *ledger.Commodity:
			declared = value
		case ledger.Commodity:
			declared = &value
		}
		if declared != nil && declared.Currency != "" {
			allowed[declared.Currency] = true
		}
	}
	for commodity := range snapshot {
		allowed[commodity] = true
	}
	for commodity := range realized {
		allowed[commodity] = true
	}
	for commodity := range cashflows {
		allowed[commodity] = true
	}
	dividends, dividendEvents := portfolioDividends(evaluation, asOf, currency, excluded, func(commodity string) bool {
		return allowed[commodity]
	})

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
		if excluded(commodity) {
			continue
		}
		names = append(names, commodity)
	}
	sort.Strings(names)

	aggregates := make([]portfolioAggregate, 0, len(names))

	totalCashflows := []PortfolioCashflow{}
	totalCost := ledger.Zero()
	totalMarket := ledger.Zero()
	totalUnrealized := ledger.Zero()
	totalDividends := ledger.Zero()
	totalGain := ledger.Zero()

	for _, commodity := range names {
		flows := append([]PortfolioCashflow(nil), cashflows[commodity]...)
		position := snapshot[commodity]
		if position != nil && !position.quantity.IsZero() && position.hasMarket {
			flows = append(flows, PortfolioCashflow{Date: asOf, Amount: portfolioFloat(position.marketValue)})
		}
		totalCashflows = append(totalCashflows, flows...)

		costBasis := ledger.Zero()
		marketValue := ledger.Zero()
		hasCost, hasMarket := false, false
		if position != nil {
			costBasis, hasCost = position.costBasis, position.hasCost
			marketValue, hasMarket = position.marketValue, position.hasMarket
		}
		unrealized := ledger.Zero()
		if hasCost && hasMarket {
			unrealized = marketValue.Sub(costBasis)
		}
		dividend := dividends[commodity]
		positionRealized := realized[commodity]
		positionTotalGain := unrealized.Add(positionRealized).Add(dividend)

		var totalReturnPct *float64
		if hasCost && !costBasis.IsZero() {
			value := portfolioFloat(positionTotalGain) / portfolioFloat(costBasis) * 100
			totalReturnPct = &value
		}

		positionEvents := append([]PortfolioActivityEvent(nil), events[commodity]...)
		positionEvents = append(positionEvents, dividendEvents[commodity]...)
		sort.SliceStable(positionEvents, func(i, j int) bool {
			return positionEvents[i].Date > positionEvents[j].Date
		})
		if len(positionEvents) > 20 {
			positionEvents = positionEvents[:20]
		}
		if positionEvents == nil {
			positionEvents = []PortfolioActivityEvent{}
		}

		lots := portfolioLots(evaluation, replay, asOf, currency, account, commodity, fallback, classify, lotDates)
		if lots == nil {
			lots = []PortfolioLotDetail{}
		}

		item := PortfolioPositionAnalytics{
			Commodity:       commodity,
			RealizedGain:    positionRealized.String(),
			AssetClass:      classify(commodity),
			DividendsIncome: dividend.String(),
			UnrealizedGain:  unrealized.String(),
			TotalGain:       positionTotalGain.String(),
			TotalReturnPct:  totalReturnPct,
			Lots:            lots,
			RecentEvents:    positionEvents,
		}
		if rate, ok := PortfolioXIRR(flows); ok {
			value := rate
			item.XIRR = &value
		}
		result.Positions = append(result.Positions, item)

		aggregates = append(aggregates, portfolioAggregate{
			commodity:      commodity,
			assetClass:     item.AssetClass,
			costBasis:      costBasis,
			marketValue:    marketValue,
			unrealizedGain: unrealized,
			realizedGain:   positionRealized,
			dividends:      dividend,
			totalGain:      positionTotalGain,
			totalReturnPct: totalReturnPct,
		})
		totalCost = totalCost.Add(costBasis)
		totalMarket = totalMarket.Add(marketValue)
		totalUnrealized = totalUnrealized.Add(unrealized)
		totalDividends = totalDividends.Add(dividend)
		totalGain = totalGain.Add(positionTotalGain)
	}

	result.TotalRealizedGain = totalRealized.String()
	if rate, ok := PortfolioXIRR(totalCashflows); ok {
		value := rate
		result.TotalXIRR = &value
	}

	result.TotalCost = totalCost.String()
	result.TotalMarketValue = totalMarket.String()
	result.TotalUnrealizedGain = totalUnrealized.String()
	result.TotalDividendsIncome = totalDividends.String()
	result.TotalGain = totalGain.String()
	if !totalCost.IsZero() {
		value := portfolioFloat(totalGain) / portfolioFloat(totalCost) * 100
		result.TotalReturnPct = &value
	}

	result.History = portfolioHistoryWithOptions(evaluation, asOf, currency, account, opts.ExcludeCash, fallback, classify)

	twrr, maxDrawdown, peakDate, troughDate := portfolioTWRRAndDrawdown(result.History)
	result.TWRR = twrr
	result.MaxDrawdownPct = maxDrawdown
	result.MaxDrawdownPeakDate = peakDate
	result.MaxDrawdownTroughDate = troughDate

	result.AssetClasses = portfolioAssetClassSummaries(aggregates, opts.Targets, totalMarket)
	result.TopGainers, result.TopDetractors = portfolioContributors(aggregates)
	return result
}

func portfolioSnapshotAt(evaluation ledger.Evaluation, cutoff, currency, account string) map[string]*portfolioSnapshotPosition {
	return portfolioSnapshotAtOptions(evaluation, cutoff, currency, account, false, "none", func(commodity string) string {
		return ClassifyPortfolioCommodity(evaluation, commodity, currency)
	})
}

func portfolioSnapshotAtOptions(evaluation ledger.Evaluation, cutoff, currency, account string, excludeCash bool, fallback string, classify func(string) string) map[string]*portfolioSnapshotPosition {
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
			if excludeCash && classify(position.Currency) == "Cash" {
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
		if !entry.hasMarket && fallback == "cost" && entry.hasCost {
			entry.marketValue = entry.costBasis
			entry.hasMarket = true
		}
	}
	return result
}

func portfolioHistory(evaluation ledger.Evaluation, asOf, currency, account string) []PortfolioHistoryPoint {
	return portfolioHistoryWithOptions(evaluation, asOf, currency, account, false, "none", func(commodity string) string {
		return ClassifyPortfolioCommodity(evaluation, commodity, currency)
	})
}

func portfolioHistoryWithOptions(evaluation ledger.Evaluation, asOf, currency, account string, excludeCash bool, fallback string, classify func(string) string) []PortfolioHistoryPoint {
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

	flows := portfolioNetFlows(evaluation, asOf, currency, account, excludeCash, classify)
	history := make([]PortfolioHistoryPoint, 0, len(dates))
	nav := 1.0
	previousMarket := 0.0
	previousDate := ""
	for index, date := range dates {
		snapshot := portfolioSnapshotAtOptions(evaluation, date, currency, account, excludeCash, fallback, classify)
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
		currentMarket := portfolioFloat(market)
		if index == 0 {
			nav = 1.0
		} else {
			netFlow := 0.0
			for flowDate, amount := range flows {
				if flowDate > previousDate && flowDate <= date {
					netFlow += portfolioFloat(amount)
				}
			}
			if previousMarket > 0 {
				subperiod := (currentMarket-netFlow)/previousMarket - 1
				nav *= 1 + subperiod
			}
		}
		history = append(history, PortfolioHistoryPoint{
			Date:           date,
			CostBasis:      cost.String(),
			MarketValue:    market.String(),
			UnrealizedGain: unrealized.String(),
			TWRRNav:        nav,
		})
		previousMarket = currentMarket
		previousDate = date
	}
	return history
}

func portfolioNetFlows(evaluation ledger.Evaluation, asOf, currency, account string, excludeCash bool, classify func(string) string) map[string]ledger.Decimal {
	types := evaluation.AccountTypes()
	replay := ledger.ReplayBookedInventory(evaluation, asOf)
	result := map[string]ledger.Decimal{}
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
		if excludeCash && classify(change.Position.Currency) == "Cash" {
			continue
		}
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
			result[tx.Date.Raw] = result[tx.Date.Raw].Add(converted)
		case -1:
			if change.Consumed.IsZero() {
				continue
			}
			if posting.Price != nil {
				proceeds := ledger.DecimalFromNumber(posting.Price.Amount.Number)
				if !posting.Price.Total {
					proceeds = proceeds.Mul(change.Consumed)
				}
				converted, ok := convertPortfolioAmount(evaluation, proceeds, posting.Price.Amount.Currency, currency, tx.Date.Raw)
				if !ok {
					continue
				}
				result[tx.Date.Raw] = result[tx.Date.Raw].Sub(converted)
				continue
			}
			proceedsAtCost, _, costCurrency, ok := portfolioSellProceeds(evaluation, tx, change, tx.Date.Raw)
			if !ok {
				continue
			}
			converted, ok := convertPortfolioAmount(evaluation, proceedsAtCost, costCurrency, currency, tx.Date.Raw)
			if !ok {
				continue
			}
			result[tx.Date.Raw] = result[tx.Date.Raw].Sub(converted)
		}
	}
	return result
}

// portfolioEffectiveAsOf picks the deterministic end date used when the
// caller did not supply one: the latest entry or price date, falling back to
// today when the evaluation carries no dated data.
func portfolioEffectiveAsOf(evaluation ledger.Evaluation) string {
	latest := ""
	for _, entry := range evaluation.Entries {
		if date := entry.Date.Raw; date != "" && date > latest {
			latest = date
		}
	}
	for _, quotes := range evaluation.Prices {
		for _, quote := range quotes {
			if date := quote.Date.Raw; date != "" && date > latest {
				latest = date
			}
		}
	}
	if latest == "" {
		latest = time.Now().Format("2006-01-02")
	}
	return latest
}

// portfolioDisposalEntries reports the entry indexes whose transaction reduces
// or disposes a position. Their Income:* legs are realized capital gains and
// must never be reported as dividends.
func portfolioDisposalEntries(evaluation ledger.Evaluation, asOf string) map[int]bool {
	result := map[int]bool{}
	replay := ledger.ReplayBookedInventory(evaluation, asOf)
	for _, change := range replay.Changes {
		if !change.Consumed.IsZero() {
			result[change.EntryIndex] = true
			continue
		}
		tx := evaluatedTransaction(evaluation.Entries[change.EntryIndex])
		if tx == nil || change.PostingIndex >= len(tx.Postings) {
			continue
		}
		posting := tx.Postings[change.PostingIndex]
		if posting.Cost != nil && change.Position.Units.Sign() < 0 {
			result[change.EntryIndex] = true
		}
	}
	return result
}

// portfolioSellProceeds returns the gross proceeds of a sell posting expressed
// in its cost currency, together with the consumed cost basis. An explicit
// "@ price" quote wins; when the posting carries no price annotation the
// proceeds are reconstructed from the transaction's counterpart legs (realized
// gain leg first, then cash inflow plus fees) so realized gain, XIRR and TWRR
// stay exact for sells written without "@ price".
func portfolioSellProceeds(evaluation ledger.Evaluation, tx *ledger.Transaction, change ledger.BookedInventoryChange, date string) (ledger.Decimal, ledger.Decimal, string, bool) {
	if tx == nil || change.PostingIndex < 0 || change.PostingIndex >= len(tx.Postings) {
		return ledger.Zero(), ledger.Zero(), "", false
	}
	posting := tx.Postings[change.PostingIndex]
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
		return ledger.Zero(), ledger.Zero(), "", false
	}
	if posting.Price != nil {
		proceeds := ledger.DecimalFromNumber(posting.Price.Amount.Number)
		if !posting.Price.Total {
			proceeds = proceeds.Mul(change.Consumed)
		}
		converted, ok := convertPortfolioAmount(evaluation, proceeds, posting.Price.Amount.Currency, costCurrency, date)
		if !ok {
			return ledger.Zero(), ledger.Zero(), costCurrency, false
		}
		return converted, basis, costCurrency, true
	}
	if change.Consumed.IsZero() {
		return ledger.Zero(), ledger.Zero(), costCurrency, false
	}
	totalUnits := ledger.Zero()
	if posting.Units != nil {
		totalUnits = ledger.DecimalFromNumber(posting.Units.Number).Neg()
	}
	if totalUnits.Sign() <= 0 {
		totalUnits = change.Consumed
	}
	gainLeg := ledger.Zero()
	hasGain := false
	cashIn := ledger.Zero()
	hasCash := false
	fees := ledger.Zero()
	for index, other := range tx.Postings {
		if index == change.PostingIndex || other.Units == nil || other.Units.Currency == "" {
			continue
		}
		if strings.HasPrefix(other.Account, "Income:") {
			converted, ok := convertPortfolioAmount(evaluation, ledger.DecimalFromNumber(other.Units.Number), other.Units.Currency, costCurrency, date)
			if !ok {
				continue
			}
			gainLeg = gainLeg.Add(converted)
			hasGain = true
			continue
		}
		if other.Cost != nil || other.Price != nil {
			continue
		}
		converted, ok := convertPortfolioAmount(evaluation, ledger.DecimalFromNumber(other.Units.Number), other.Units.Currency, costCurrency, date)
		if !ok || converted.Sign() <= 0 {
			continue
		}
		switch {
		case strings.HasPrefix(other.Account, "Assets:") || strings.HasPrefix(other.Account, "Liabilities:"):
			cashIn = cashIn.Add(converted)
			hasCash = true
		case strings.HasPrefix(other.Account, "Expenses:"):
			fees = fees.Add(converted)
		}
	}
	var unit ledger.Decimal
	switch {
	case hasGain:
		// Income credits carry the realized gain, so proceeds = basis + gain.
		unit = basis.Quo(change.Consumed).Sub(gainLeg.Quo(totalUnits))
	case hasCash:
		unit = cashIn.Add(fees).Quo(totalUnits)
	default:
		return ledger.Zero(), ledger.Zero(), costCurrency, false
	}
	return unit.Mul(change.Consumed), basis, costCurrency, true
}

func portfolioDividends(evaluation ledger.Evaluation, asOf, currency string, excluded func(string) bool, allowed func(string) bool) (map[string]ledger.Decimal, map[string][]PortfolioActivityEvent) {
	totals := map[string]ledger.Decimal{}
	events := map[string][]PortfolioActivityEvent{}
	types := evaluation.AccountTypes()
	disposals := portfolioDisposalEntries(evaluation, asOf)
	for entryIndex, entry := range evaluation.Entries {
		tx := evaluatedTransaction(entry)
		if tx == nil {
			continue
		}
		if asOf != "" && tx.Date.Raw > asOf {
			continue
		}
		// A transaction that reduces or disposes a position books realized
		// capital gains, never dividend income.
		if disposals[entryIndex] {
			continue
		}
		incomePostings := make([]ledger.Posting, 0)
		references := map[string]bool{}
		for _, posting := range tx.Postings {
			if posting.Units == nil {
				continue
			}
			if strings.HasPrefix(posting.Account, "Income:") || types.TypeOf(posting.Account) == "Income" {
				incomePostings = append(incomePostings, posting)
			}
			// A non-operating-currency posting identifies the security involved.
			if posting.Units.Currency != "" && posting.Units.Currency != currency {
				references[posting.Units.Currency] = true
			}
			parts := strings.Split(posting.Account, ":")
			if len(parts) > 0 {
				references[parts[len(parts)-1]] = true
			}
			if len(parts) > 1 {
				references[parts[len(parts)-2]] = true
			}
			for _, meta := range posting.Meta {
				if strings.EqualFold(strings.TrimSpace(meta.Key), "commodity") {
					if text := ledgerValueText(meta.Value); text != "" {
						references[text] = true
					}
				}
			}
		}
		if len(incomePostings) == 0 {
			continue
		}
		for _, meta := range tx.Meta {
			if strings.EqualFold(strings.TrimSpace(meta.Key), "commodity") {
				if text := ledgerValueText(meta.Value); text != "" {
					references[text] = true
				}
			}
		}
		// A narration or payee naming a held commodity identifies the payer.
		for _, text := range []string{tx.Narration, tx.Payee} {
			for _, token := range strings.FieldsFunc(text, func(r rune) bool {
				return !(r == '_' || (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z'))
			}) {
				if token == "" {
					continue
				}
				references[token] = true
				references[strings.ToUpper(token)] = true
			}
		}
		net := ledger.Zero()
		account := incomePostings[0].Account
		for _, posting := range incomePostings {
			amount := ledger.DecimalFromNumber(posting.Units.Number)
			converted, ok := convertPortfolioAmount(evaluation, amount, posting.Units.Currency, currency, tx.Date.Raw)
			if !ok {
				continue
			}
			net = net.Sub(converted)
		}
		if net.IsZero() {
			continue
		}
		for commodity := range references {
			if commodity == "" || excluded(commodity) || (allowed != nil && !allowed(commodity)) {
				continue
			}
			totals[commodity] = totals[commodity].Add(net)
			events[commodity] = append(events[commodity], PortfolioActivityEvent{
				Date:      tx.Date.Raw,
				Type:      "dividend",
				Account:   account,
				Quantity:  "",
				Amount:    net.String(),
				Currency:  currency,
				Narration: tx.Narration,
			})
		}
	}
	return totals, events
}

func portfolioLotDates(evaluation ledger.Evaluation) map[source.Span]string {
	result := map[source.Span]string{}
	for _, entry := range evaluation.Entries {
		tx := evaluatedTransaction(entry)
		if tx == nil {
			continue
		}
		for _, posting := range tx.Postings {
			span := posting.Span()
			if !span.Valid() {
				continue
			}
			if _, exists := result[span]; !exists {
				result[span] = tx.Date.Raw
			}
		}
	}
	return result
}

func portfolioLots(evaluation ledger.Evaluation, replay ledger.InventoryReplay, asOf, currency, account, commodity, fallback string, classify func(string) string, lotDates map[source.Span]string) []PortfolioLotDetail {
	types := evaluation.AccountTypes()
	accounts := make([]string, 0, len(replay.Accounts))
	for accountName := range replay.Accounts {
		accounts = append(accounts, accountName)
	}
	sort.Strings(accounts)

	lots := []PortfolioLotDetail{}
	for _, accountName := range accounts {
		if !portfolioAccountMatches(types, accountName, account) {
			continue
		}
		for _, position := range replay.Accounts[accountName] {
			if position.Currency != commodity || position.Units.Sign() <= 0 {
				continue
			}
			acquisitionDate := ""
			if position.Cost != nil && position.Cost.Date != nil {
				acquisitionDate = position.Cost.Date.Raw
			} else if date, ok := lotDates[position.Span]; ok {
				acquisitionDate = date
			}
			unitCost := ""
			costCurrency := ""
			costBasis := ledger.Zero()
			hasCost := false
			if position.Cost != nil {
				unitCost = position.Cost.Number.String()
				costCurrency = position.Cost.Currency
				native := position.Units.Mul(position.Cost.Number)
				if converted, ok := convertPortfolioAmount(evaluation, native, position.Cost.Currency, currency, asOf); ok {
					costBasis = converted
					hasCost = true
				}
			} else if currency != "" && commodity == currency {
				unitCost = "1"
				costCurrency = currency
				costBasis = position.Units
				hasCost = true
			}
			marketValue := ledger.Zero()
			hasMarket := false
			if currency != "" {
				if commodity == currency {
					marketValue = position.Units
					hasMarket = true
				} else if rate, _, ok := PriceAt(evaluation, commodity, currency, asOf); ok {
					marketValue = position.Units.Mul(rate)
					hasMarket = true
				}
			}
			if !hasMarket && fallback == "cost" && hasCost {
				marketValue = costBasis
				hasMarket = true
			}
			unrealized := ledger.Zero()
			if hasCost && hasMarket {
				unrealized = marketValue.Sub(costBasis)
			}
			var returnPct *float64
			if hasCost && hasMarket && !costBasis.IsZero() {
				value := portfolioFloat(unrealized) / portfolioFloat(costBasis) * 100
				returnPct = &value
			}
			label := ""
			if position.Cost != nil && position.Cost.LabelPresent {
				label = position.Cost.Label
			}
			lots = append(lots, PortfolioLotDetail{
				Account:         accountName,
				AcquisitionDate: acquisitionDate,
				HoldingDays:     portfolioHoldingDays(acquisitionDate, asOf),
				Quantity:        position.Units.String(),
				UnitCost:        unitCost,
				CostCurrency:    costCurrency,
				CostBasis:       costBasis.String(),
				MarketValue:     marketValue.String(),
				UnrealizedGain:  unrealized.String(),
				ReturnPct:       returnPct,
				Label:           label,
			})
		}
	}
	sort.SliceStable(lots, func(i, j int) bool {
		if lots[i].AcquisitionDate != lots[j].AcquisitionDate {
			return lots[i].AcquisitionDate < lots[j].AcquisitionDate
		}
		if lots[i].Account != lots[j].Account {
			return lots[i].Account < lots[j].Account
		}
		return lots[i].Label < lots[j].Label
	})
	return lots
}

func portfolioHoldingDays(acquisitionDate, asOf string) int {
	if acquisitionDate == "" {
		return 0
	}
	if asOf == "" {
		asOf = time.Now().Format("2006-01-02")
	}
	start, err := time.Parse("2006-01-02", acquisitionDate)
	if err != nil {
		return 0
	}
	end, err := time.Parse("2006-01-02", asOf)
	if err != nil {
		return 0
	}
	days := int(end.Sub(start).Hours() / 24)
	if days < 0 {
		return 0
	}
	return days
}

func portfolioTWRRAndDrawdown(history []PortfolioHistoryPoint) (*float64, *float64, string, string) {
	if len(history) == 0 {
		return nil, nil, "", ""
	}
	last := history[len(history)-1].TWRRNav
	twrr := last - 1
	peak := history[0].TWRRNav
	peakDate := history[0].Date
	maxDrawdown := 0.0
	troughDate := ""
	drawdownPeakDate := ""
	for _, point := range history {
		if point.TWRRNav > peak {
			peak = point.TWRRNav
			peakDate = point.Date
			continue
		}
		if peak <= 0 {
			continue
		}
		drawdown := (point.TWRRNav/peak - 1) * 100
		if drawdown < maxDrawdown {
			maxDrawdown = drawdown
			drawdownPeakDate = peakDate
			troughDate = point.Date
		}
	}
	return &twrr, &maxDrawdown, drawdownPeakDate, troughDate
}

type portfolioAggregate struct {
	commodity      string
	assetClass     string
	costBasis      ledger.Decimal
	marketValue    ledger.Decimal
	unrealizedGain ledger.Decimal
	realizedGain   ledger.Decimal
	dividends      ledger.Decimal
	totalGain      ledger.Decimal
	totalReturnPct *float64
}

func portfolioAssetClassSummaries(aggregates []portfolioAggregate, targets map[string]float64, totalMarket ledger.Decimal) []PortfolioAssetClassSummary {
	type classAccumulator struct {
		class     string
		count     int
		cost      ledger.Decimal
		market    ledger.Decimal
		unreal    ledger.Decimal
		realized  ledger.Decimal
		dividends ledger.Decimal
		totalGain ledger.Decimal
	}
	byClass := map[string]*classAccumulator{}
	for _, aggregate := range aggregates {
		acc := byClass[aggregate.assetClass]
		if acc == nil {
			acc = &classAccumulator{class: aggregate.assetClass}
			byClass[aggregate.assetClass] = acc
		}
		acc.count++
		acc.cost = acc.cost.Add(aggregate.costBasis)
		acc.market = acc.market.Add(aggregate.marketValue)
		acc.unreal = acc.unreal.Add(aggregate.unrealizedGain)
		acc.realized = acc.realized.Add(aggregate.realizedGain)
		acc.dividends = acc.dividends.Add(aggregate.dividends)
		acc.totalGain = acc.totalGain.Add(aggregate.totalGain)
	}
	names := make([]string, 0, len(byClass))
	for name := range byClass {
		names = append(names, name)
	}
	sort.SliceStable(names, func(i, j int) bool {
		cmp := byClass[names[i]].market.Cmp(byClass[names[j]].market)
		if cmp != 0 {
			return cmp > 0
		}
		return names[i] < names[j]
	})
	totalMarketFloat := portfolioFloat(totalMarket)
	summaries := make([]PortfolioAssetClassSummary, 0, len(names))
	for _, name := range names {
		acc := byClass[name]
		allocation := 0.0
		if totalMarketFloat != 0 {
			allocation = portfolioFloat(acc.market) / totalMarketFloat * 100
		}
		summary := PortfolioAssetClassSummary{
			AssetClass:      name,
			Count:           acc.count,
			CostBasis:       acc.cost.String(),
			MarketValue:     acc.market.String(),
			UnrealizedGain:  acc.unreal.String(),
			RealizedGain:    acc.realized.String(),
			DividendsIncome: acc.dividends.String(),
			TotalGain:       acc.totalGain.String(),
			AllocationPct:   allocation,
		}
		if targets != nil {
			if target, ok := targets[name]; ok {
				targetValue := target
				drift := allocation - target
				rebalance := target/100*totalMarketFloat - portfolioFloat(acc.market)
				summary.TargetPct = &targetValue
				summary.DriftPct = &drift
				summary.RebalanceDelta = &rebalance
			}
		}
		summaries = append(summaries, summary)
	}
	return summaries
}

func portfolioContributors(aggregates []portfolioAggregate) ([]PortfolioContributor, []PortfolioContributor) {
	gainers := make([]PortfolioContributor, 0)
	detractors := make([]PortfolioContributor, 0)
	for _, aggregate := range aggregates {
		if aggregate.totalGain.IsZero() {
			continue
		}
		contributor := PortfolioContributor{
			Commodity:      aggregate.commodity,
			AssetClass:     aggregate.assetClass,
			TotalGain:      aggregate.totalGain.String(),
			TotalReturnPct: aggregate.totalReturnPct,
			gain:           aggregate.totalGain,
		}
		if aggregate.totalGain.Sign() > 0 {
			gainers = append(gainers, contributor)
		} else {
			detractors = append(detractors, contributor)
		}
	}
	sort.SliceStable(gainers, func(i, j int) bool {
		return gainers[i].gain.Cmp(gainers[j].gain) > 0
	})
	sort.SliceStable(detractors, func(i, j int) bool {
		return detractors[i].gain.Cmp(detractors[j].gain) < 0
	})
	if len(gainers) > 5 {
		gainers = gainers[:5]
	}
	if len(detractors) > 5 {
		detractors = detractors[:5]
	}
	return gainers, detractors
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
