// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package report

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"orangecount/internal/ledger"
	"orangecount/internal/query"
)

// coreReportSpec describes one built-in report provider: its stable ID, human
// title, and the thin adapter from a Request to the existing report result.
type coreReportSpec struct {
	id    string
	title string
	build func(ledger.Evaluation, Request) (query.Result, error)
}

// coreReportSpecs is ordered by report ID so registry IDs are stable.
var coreReportSpecs = []coreReportSpec{
	{id: "accounts", title: "Accounts", build: buildAccountsReport},
	{id: "balance-sheet", title: "Balance Sheet", build: buildBalanceSheetReport},
	{id: "commodities", title: "Commodities", build: buildCommoditiesReport},
	{id: "documents", title: "Documents", build: buildDocumentsReport},
	{id: "events", title: "Events", build: buildEventsReport},
	{id: "holdings", title: "Holdings", build: buildHoldingsReport},
	{id: "income-statement", title: "Income Statement", build: buildIncomeStatementReport},
	{id: "journal", title: "Journal", build: buildJournalReport},
	{id: "prices", title: "Prices", build: buildPricesReport},
	{id: "statistics", title: "Statistics", build: buildStatisticsReport},
	{id: "trial-balance", title: "Trial Balance", build: buildTrialBalanceReport},
}

// CoreReportIDs returns the stable IDs of the built-in core report providers
// in sorted order.
func CoreReportIDs() []string {
	ids := make([]string, 0, len(coreReportSpecs)+1)
	for _, spec := range coreReportSpecs {
		ids = append(ids, spec.id)
		if spec.id == "journal" {
			ids = append(ids, "portfolio")
		}
	}
	return ids
}

// NewCoreRegistry registers every built-in core report provider against an
// immutable evaluation. Each provider adapts an existing query.Result report
// into the native Report IR without changing the underlying report values.
func NewCoreRegistry(evaluation ledger.Evaluation) (*Registry, error) {
	providers := make([]Provider, 0, len(coreReportSpecs)+1)
	for _, spec := range coreReportSpecs {
		providers = append(providers, coreQueryProvider{
			id:         spec.id,
			title:      spec.title,
			evaluation: evaluation,
			build:      spec.build,
		})
		if spec.id == "journal" {
			providers = append(providers, portfolioReportProvider{evaluation: evaluation})
		}
	}
	return NewRegistry(providers...)
}

type portfolioReportProvider struct {
	evaluation ledger.Evaluation
}

func (p portfolioReportProvider) ID() string { return "portfolio" }

func (p portfolioReportProvider) Build(request Request) (Report, error) {
	return Portfolio(p.evaluation, request)
}

// coreQueryProvider is a thin Provider around one existing report builder. The
// evaluation is bound when the registry is created, so identical requests over
// the same snapshot produce identical IR.
type coreQueryProvider struct {
	id         string
	title      string
	evaluation ledger.Evaluation
	build      func(ledger.Evaluation, Request) (query.Result, error)
}

// ID returns the stable report provider identifier.
func (p coreQueryProvider) ID() string { return p.id }

// Build runs the wrapped report builder and adapts its exact query.Result into
// the native Report IR.
func (p coreQueryProvider) Build(request Request) (Report, error) {
	result, err := p.build(p.evaluation, request)
	if err != nil {
		return Report{}, err
	}
	table := TableFromQueryResult(result)
	table.ID = "main"
	table.Title = p.title
	return Report{ID: p.id, Title: p.title, Tables: []Table{table}}, nil
}

func buildAccountsReport(evaluation ledger.Evaluation, request Request) (query.Result, error) {
	return filteredCoreResult(evaluation, request, Accounts)
}

func buildBalanceSheetReport(evaluation ledger.Evaluation, request Request) (query.Result, error) {
	return filteredCoreResult(evaluation, request, BalanceSheet)
}

func buildCommoditiesReport(evaluation ledger.Evaluation, request Request) (query.Result, error) {
	return filteredCoreResult(evaluation, request, Commodities)
}

func buildDocumentsReport(evaluation ledger.Evaluation, request Request) (query.Result, error) {
	return filteredCoreResult(evaluation, request, Documents)
}

func buildEventsReport(evaluation ledger.Evaluation, request Request) (query.Result, error) {
	return filteredCoreResult(evaluation, request, Events)
}

func buildIncomeStatementReport(evaluation ledger.Evaluation, request Request) (query.Result, error) {
	return filteredCoreResult(evaluation, request, IncomeStatement)
}

func buildPricesReport(evaluation ledger.Evaluation, request Request) (query.Result, error) {
	return filteredCoreResult(evaluation, request, Prices)
}

func buildStatisticsReport(evaluation ledger.Evaluation, request Request) (query.Result, error) {
	return filteredCoreResult(evaluation, request, Statistics)
}

func buildTrialBalanceReport(evaluation ledger.Evaluation, request Request) (query.Result, error) {
	view := strings.ToLower(strings.TrimSpace(request.Param("view")))
	switch view {
	case "", "flat":
		return filteredCoreResult(evaluation, stripCoreParam(request, "view"), TrialBalance)
	case "tree":
		// The web report contract keeps explicit ancestors for Fava-style
		// hierarchy rendering; the flat baseline remains the default so CLI
		// and existing consumers keep one row per account/currency.
		return filteredCoreResult(evaluation, stripCoreParam(request, "view"), TrialBalanceTree)
	default:
		return query.Result{}, fmt.Errorf("unsupported view %q", request.Param("view"))
	}
}

// stripCoreParam returns request without one provider-control parameter so the
// shared parameter validator only sees report filter keys.
func stripCoreParam(request Request, key string) Request {
	if _, present := request.Params[key]; !present {
		return request
	}
	params := make(map[string]string, len(request.Params)-1)
	for name, value := range request.Params {
		if name != key {
			params[name] = value
		}
	}
	return Request{Report: request.Report, Params: params}
}

// filteredCoreResult applies the shared global filters to one existing report
// result while preserving its exact values and deterministic row order.
func filteredCoreResult(evaluation ledger.Evaluation, request Request, build func(ledger.Evaluation) query.Result) (query.Result, error) {
	if err := validateCoreParams(request, nil); err != nil {
		return query.Result{}, err
	}
	filters, err := coreFilters(request)
	if err != nil {
		return query.Result{}, err
	}
	return Filter(build(evaluation), filters), nil
}

func buildJournalReport(e ledger.Evaluation, request Request) (query.Result, error) {
	if err := validateCoreParams(request, []string{"from", "to", "flag", "kind", "payee", "narration", "tag", "link"}); err != nil {
		return query.Result{}, err
	}
	filters, err := coreFilters(request)
	if err != nil {
		return query.Result{}, err
	}
	from, err := parseCoreDate(request.Param("from"))
	if err != nil {
		return query.Result{}, fmt.Errorf("invalid from date: %w", err)
	}
	to, err := parseCoreDate(request.Param("to"))
	if err != nil {
		return query.Result{}, fmt.Errorf("invalid to date: %w", err)
	}
	if from != nil && to != nil && from.Raw > to.Raw {
		return query.Result{}, fmt.Errorf("from date must not be after to date")
	}
	result := JournalBetween(e, from, to)
	result = Filter(result, filters)
	return FilterJournal(result, JournalFilters{
		Flag:      strings.TrimSpace(request.Param("flag")),
		Kind:      strings.TrimSpace(request.Param("kind")),
		Payee:     strings.TrimSpace(request.Param("payee")),
		Narration: strings.TrimSpace(request.Param("narration")),
		Tag:       strings.TrimSpace(request.Param("tag")),
		Link:      strings.TrimSpace(request.Param("link")),
	}), nil
}

func buildHoldingsReport(e ledger.Evaluation, request Request) (query.Result, error) {
	if err := validateCoreParams(request, []string{"as_of", "valuation", "currency", "aggregation"}); err != nil {
		return query.Result{}, err
	}
	filters, err := coreFilters(request)
	if err != nil {
		return query.Result{}, err
	}
	valuation := strings.TrimSpace(request.Param("valuation"))
	if valuation == "" {
		valuation = "at-cost"
	}
	if valuation != "at-cost" && valuation != "market-value" {
		return query.Result{}, fmt.Errorf("invalid valuation filter")
	}
	asOf := ""
	if date, err := parseCoreDate(request.Param("as_of")); err != nil {
		return query.Result{}, fmt.Errorf("invalid as-of date: %w", err)
	} else if date != nil {
		asOf = date.Raw
	}
	result := HoldingsAtCurrency(e, asOf, valuation, strings.TrimSpace(request.Param("currency")))
	result = HoldingsAggregate(result, strings.TrimSpace(request.Param("aggregation")))
	return Filter(result, filters), nil
}

// validateCoreParams rejects unknown parameter keys so a typo cannot silently
// change nothing. The shared global filter keys are accepted by every report.
func validateCoreParams(request Request, extra []string) error {
	allowed := map[string]bool{"account": true, "filter": true, "period": true, "time": true}
	for _, key := range extra {
		allowed[key] = true
	}
	for key := range request.Params {
		if !allowed[key] {
			return fmt.Errorf("unsupported parameter %q", key)
		}
	}
	return nil
}

// coreFilters parses the shared global filter parameters with the same
// validation rules as the report API edge. Relative time words are rejected
// because a provider build must stay deterministic for one Request.
func coreFilters(request Request) (Filters, error) {
	text := strings.TrimSpace(request.Param("filter"))
	if text != "" {
		if _, err := ParseFQL(text); err != nil {
			return Filters{}, fmt.Errorf("invalid filter: %w", err)
		}
	}
	period, err := corePeriod(request.Param("period"))
	if err != nil {
		return Filters{}, err
	}
	prefix, begin, end, err := coreTime(request.Param("time"))
	if err != nil {
		return Filters{}, err
	}
	return Filters{
		Account:    strings.TrimSpace(request.Param("account")),
		Text:       text,
		Period:     period,
		TimePrefix: prefix,
		TimeBegin:  begin,
		TimeEnd:    end,
	}, nil
}

func corePeriod(raw string) (string, error) {
	period := strings.ToLower(strings.TrimSpace(raw))
	if period == "" || period == "all" {
		return "", nil
	}
	switch period {
	case "month", "quarter", "year":
		return period, nil
	default:
		return "", fmt.Errorf("invalid period filter")
	}
}

func coreTime(raw string) (prefix, begin, end string, err error) {
	switch strings.TrimSpace(raw) {
	case "", "all":
		return "", "", "", nil
	}
	value := strings.TrimSpace(raw)
	if isCoreNumericYear(value) {
		return value, "", "", nil
	}
	if begin, end, ok := coreQuarterRange(value); ok {
		return "", begin, end, nil
	}
	if _, parseErr := time.Parse("2006-01", value); parseErr == nil {
		return value, "", "", nil
	}
	return "", "", "", fmt.Errorf("invalid time filter")
}

func isCoreNumericYear(value string) bool {
	if len(value) != 4 {
		return false
	}
	_, err := strconv.Atoi(value)
	return err == nil
}

func coreQuarterRange(value string) (begin, end string, ok bool) {
	if len(value) != 7 || value[4] != '-' || (value[5] != 'Q' && value[5] != 'q') {
		return "", "", false
	}
	year, yearErr := strconv.Atoi(value[:4])
	quarter, quarterErr := strconv.Atoi(value[6:])
	if yearErr != nil || quarterErr != nil || quarter < 1 || quarter > 4 {
		return "", "", false
	}
	beginMonth := (quarter-1)*3 + 1
	endYear, endMonth := year, beginMonth+3
	if endMonth > 12 {
		endYear++
		endMonth = 1
	}
	return fmt.Sprintf("%04d-%02d-01", year, beginMonth), fmt.Sprintf("%04d-%02d-01", endYear, endMonth), true
}

func parseCoreDate(raw string) (*ledger.Date, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parsed, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return nil, fmt.Errorf("expected YYYY-MM-DD")
	}
	year, month, day := parsed.Date()
	if year <= 0 {
		return nil, fmt.Errorf("expected a positive year")
	}
	return &ledger.Date{Year: year, Month: int(month), Day: day, Raw: raw}, nil
}
