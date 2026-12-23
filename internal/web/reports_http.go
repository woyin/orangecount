// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"orangecount/internal/ledger"
	"orangecount/internal/query"
	"orangecount/internal/report"
	"orangecount/internal/snapshot"
	"orangecount/internal/source"
)

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	current := s.store.Current()
	if current == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
		return
	}
	name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/reports/"), "/")
	if name == "portfolio" {
		s.handlePortfolioReport(w, r, current)
		return
	}
	if name == "dashboard" {
		s.handleDashboardReport(w, r, current)
		return
	}
	result, evaluation, chartRoute, known, err := s.buildReport(r, current, name)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !known {
		http.NotFound(w, r)
		return
	}
	if format := strings.TrimSpace(r.URL.Query().Get("format")); strings.EqualFold(format, "csv") {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		if err := result.WriteCSV(w); err != nil {
			return
		}
		return
	} else if format != "" && !strings.EqualFold(format, "json") {
		writeAPIError(w, http.StatusBadRequest, "format must be json or csv")
		return
	}
	presented := report.Present(result)
	if chartRoute == "" {
		writeJSON(w, presented)
		return
	}
	period := strings.TrimSpace(r.URL.Query().Get("period"))
	valuation := strings.TrimSpace(r.URL.Query().Get("valuation"))
	if valuation == "" {
		valuation = "at-cost"
	}
	chart := report.ReportChart(evaluation, chartRoute, period, strings.TrimSpace(r.URL.Query().Get("currency")), valuation, strings.TrimSpace(r.URL.Query().Get("account")))
	// The statement trees additionally carry the per-measure, per-currency
	// chart set: one series per currency, no conversion. A single-currency
	// display needs a quote for every foreign posting, so a ledger without
	// price directives would blank those series with a "no conversion
	// quote" warning while the table below shows both currencies fine.
	charts := []report.PresentedChartSpec{}
	for _, spec := range report.ReportCharts(evaluation, chartRoute, period, valuation) {
		charts = append(charts, report.PresentChart(spec))
	}
	writeJSON(w, struct {
		query.Result
		Chart  report.PresentedChartSpec   `json:"chart"`
		Charts []report.PresentedChartSpec `json:"charts,omitempty"`
	}{Result: presented, Chart: report.PresentChart(chart), Charts: charts})
}

// buildReport is the shared semantic/report projection used by both the
// existing OrangeCount report endpoint and the private Fava-shaped adapter.
// Keeping one builder prevents the two surfaces from drifting in filtering,
// redaction, or report ownership. Known-but-failing parses are reported as
// (result, route, true, err); unknown names as (…, false, nil).
func (s *Server) buildReport(r *http.Request, current *snapshot.Snapshot, name string) (query.Result, ledger.Evaluation, string, bool, error) {
	route, ok := lookupReportRoute(name)
	if !ok {
		return query.Result{}, ledger.Evaluation{}, "", false, nil
	}
	evaluation := current.Evaluation()
	if route.provider != "" && !(route.legacyWhen != nil && route.legacyWhen(r)) {
		result, err := buildProviderReport(r, evaluation, route.provider)
		if err != nil {
			return query.Result{}, ledger.Evaluation{}, "", true, err
		}
		result = redactQueryPaths(result, current.Graph())
		return result, evaluation, route.chart, true, nil
	}
	result, chartRoute, err := route.build(r, evaluation, current)
	if err != nil {
		return query.Result{}, ledger.Evaluation{}, "", true, err
	}
	result = redactQueryPaths(result, current.Graph())
	filters, err := globalReportFilters(r)
	if err != nil {
		return query.Result{}, ledger.Evaluation{}, "", true, err
	}
	// The pivot applies the global filters itself while accumulating (its rows
	// are intervals, not postings), so the generic row filter must not re-run.
	if !strings.EqualFold(name, "pivot") {
		result = report.Filter(result, filters)
	}
	if strings.EqualFold(name, "journal") {
		result = report.FilterJournal(result, journalFiltersFromQuery(r))
	}
	return result, evaluation, chartRoute, true, nil
}

// buildProviderReport builds one migrated report through the shared
// internal/report core Provider registry and adapts the report IR back to the
// legacy query.Result wire shape. Filtering happens inside the provider, so
// the web layer only redacts display paths afterward.
func buildProviderReport(r *http.Request, evaluation ledger.Evaluation, provider string) (query.Result, error) {
	params, err := providerReportParams(r, provider)
	if err != nil {
		return query.Result{}, err
	}
	registry, err := report.NewCoreRegistry(evaluation)
	if err != nil {
		return query.Result{}, err
	}
	built, err := registry.Build(report.Request{Report: provider, Params: params})
	if err != nil {
		return query.Result{}, err
	}
	return report.QueryResultFromReport(built)
}

// providerReportParams maps the web query-string controls onto normalized
// Provider Request parameters. Global filters are validated with the same edge
// parser as legacy routes, relative time words resolve to explicit prefixes
// because a provider build must stay deterministic, and trial balance asks
// for the tree compatibility view that preserves the existing Fava hierarchy
// columns.
func providerReportParams(r *http.Request, provider string) (map[string]string, error) {
	filters, err := globalReportFilters(r)
	if err != nil {
		return nil, err
	}
	params := map[string]string{}
	if filters.Account != "" {
		params["account"] = filters.Account
	}
	if filters.Text != "" {
		params["filter"] = filters.Text
	}
	if filters.Period != "" {
		params["period"] = filters.Period
	}
	rawTime := strings.TrimSpace(r.URL.Query().Get("time"))
	switch rawTime {
	case "", "all":
	case "year", "month":
		if filters.TimePrefix != "" {
			params["time"] = filters.TimePrefix
		}
	default:
		params["time"] = rawTime
	}
	switch provider {
	case "journal":
		for _, key := range []string{"from", "to", "flag", "kind", "payee", "narration", "tag", "link"} {
			if value := strings.TrimSpace(r.URL.Query().Get(key)); value != "" {
				params[key] = value
			}
		}
	case "trial-balance":
		params["view"] = "tree"
	}
	return params, nil
}

// reportRoute binds one report name to its builder and optional chart route.
// When provider is set, the route is served by the internal/report core
// Provider registry; build is then only the legacy fallback for request
// variants (such as account interval views) listed by legacyWhen.
type reportRoute struct {
	aliases    []string
	chart      string
	provider   string
	legacyWhen func(*http.Request) bool
	build      func(*http.Request, ledger.Evaluation, *snapshot.Snapshot) (query.Result, string, error)
}

// reportRoutes is the single name table behind lookupReportRoute, so the
// served set and the alias spellings cannot drift.
var reportRoutes = []reportRoute{
	{aliases: []string{"accounts", "account"}, chart: "accounts", provider: "accounts", legacyWhen: func(r *http.Request) bool {
		view := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("r")))
		return view == "changes" || view == "balances"
	}, build: func(r *http.Request, evaluation ledger.Evaluation, _ *snapshot.Snapshot) (query.Result, string, error) {
		return accountReport(r, evaluation)
	}},
	{aliases: []string{"journal"}, provider: "journal"},
	// The trial-balance provider keeps report.TrialBalance flat by default for
	// query-compatible consumers; web requests select its tree compatibility
	// view so Fava-style hierarchy columns stay unchanged.
	{aliases: []string{"trial-balance", "trial_balance", "trialbalance"}, chart: "trial-balance", provider: "trial-balance"},
	{aliases: []string{"balance-sheet", "balance_sheet", "balancesheet"}, chart: "balance-sheet", provider: "balance-sheet"},
	{aliases: []string{"income-statement", "income_statement", "incomestatement"}, chart: "income-statement", provider: "income-statement"},
	{aliases: []string{"holdings"}, build: func(r *http.Request, evaluation ledger.Evaluation, _ *snapshot.Snapshot) (query.Result, string, error) {
		return holdingsReport(r, evaluation)
	}},
	{aliases: []string{"pivot"}, build: reportPivot},
	{aliases: []string{"prices", "price"}, build: func(_ *http.Request, evaluation ledger.Evaluation, _ *snapshot.Snapshot) (query.Result, string, error) {
		return report.Prices(evaluation), "", nil
	}},
	{aliases: []string{"commodities", "commodity"}, build: func(_ *http.Request, evaluation ledger.Evaluation, _ *snapshot.Snapshot) (query.Result, string, error) {
		return report.Commodities(evaluation), "", nil
	}},
	{aliases: []string{"events", "event"}, build: func(_ *http.Request, evaluation ledger.Evaluation, _ *snapshot.Snapshot) (query.Result, string, error) {
		return report.Events(evaluation), "", nil
	}},
	{aliases: []string{"documents", "document"}, build: func(_ *http.Request, evaluation ledger.Evaluation, _ *snapshot.Snapshot) (query.Result, string, error) {
		return report.Documents(evaluation), "", nil
	}},
	{aliases: []string{"statistics", "statistic", "stats"}, build: func(_ *http.Request, evaluation ledger.Evaluation, _ *snapshot.Snapshot) (query.Result, string, error) {
		return report.Statistics(evaluation), "", nil
	}},
	{aliases: []string{"errors", "error"}, build: func(_ *http.Request, evaluation ledger.Evaluation, current *snapshot.Snapshot) (query.Result, string, error) {
		return report.ErrorsWithGraph(evaluation, current.Graph()), "", nil
	}},
}

// lookupReportRoute resolves a request's report name (any alias, any case) to
// its route.
func lookupReportRoute(name string) (reportRoute, bool) {
	requested := strings.ToLower(name)
	for _, route := range reportRoutes {
		for _, alias := range route.aliases {
			if alias == requested {
				return route, true
			}
		}
	}
	return reportRoute{}, false
}

// reportPivot builds the Excel-style cross-tab from the request's row,
// column, value, and filter parameters.
func reportPivot(r *http.Request, evaluation ledger.Evaluation, _ *snapshot.Snapshot) (query.Result, string, error) {
	filters, err := globalReportFilters(r)
	if err != nil {
		return query.Result{}, "", err
	}
	spec := report.PivotSpec{
		Rows:    r.URL.Query().Get("rows"),
		Columns: r.URL.Query().Get("columns"),
		Values:  r.URL.Query().Get("values"),
		Account: r.URL.Query().Get("account"),
		Filters: filters,
	}
	return report.PivotTable(evaluation, spec), "", nil
}

// accountReport computes the accounts result. Fava's account page switches
// between the journal, per-interval changes, and per-interval balances with
// the `r` query parameter; the aggregate interval rows carry no entry columns,
// so they skip the generic row filters (time filters are applied inside).
func accountReport(r *http.Request, evaluation ledger.Evaluation) (query.Result, string, error) {
	view := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("r")))
	if view == "changes" || view == "balances" {
		filters, err := globalReportFilters(r)
		if err != nil {
			return query.Result{}, "", err
		}
		result := report.AccountIntervals(evaluation, strings.TrimSpace(r.URL.Query().Get("account")), view, strings.TrimSpace(r.URL.Query().Get("interval")), filters)
		return result, "accounts", nil
	}
	return report.Accounts(evaluation), "accounts", nil
}

// holdingsReport applies the optional as-of date, valuation, and aggregation
// selectors to the holdings result.
func holdingsReport(r *http.Request, evaluation ledger.Evaluation) (query.Result, string, error) {
	asOf, err := reportAsOfDate(r)
	if err != nil {
		return query.Result{}, "", err
	}
	valuation := strings.TrimSpace(r.URL.Query().Get("valuation"))
	if valuation == "" {
		valuation = "at-cost"
	}
	result := report.HoldingsAtCurrency(evaluation, asOf, valuation, strings.TrimSpace(r.URL.Query().Get("currency")))
	result = report.HoldingsAggregate(result, strings.TrimSpace(r.URL.Query().Get("aggregation")))
	return result, "", nil
}

// globalReportFilters parses the filter controls every report surface shares
// (semantic reports, the journal projection, and downloads). Parse errors are
// returned so the API edge can answer 400 instead of silently matching
// nothing; each dimension is delegated to a focused parser below.
func globalReportFilters(r *http.Request) (report.Filters, error) {
	text := strings.TrimSpace(r.URL.Query().Get("filter"))
	if text != "" {
		// Fava rejects an unparseable filter at the API edge; validating here
		// lets the shell show the parse error instead of silently dropping
		// entries with a different filter semantics.
		if _, err := report.ParseFQL(text); err != nil {
			return report.Filters{}, err
		}
	}
	period, err := periodFilter(r)
	if err != nil {
		return report.Filters{}, err
	}
	if valuation := strings.TrimSpace(r.URL.Query().Get("valuation")); valuation != "" && valuation != "at-cost" && valuation != "market-value" {
		return report.Filters{}, fmt.Errorf("invalid valuation filter")
	}
	prefix, begin, end, err := reportTimeFilter(strings.TrimSpace(r.URL.Query().Get("time")), time.Now())
	if err != nil {
		return report.Filters{}, err
	}
	return report.Filters{
		Account:    strings.TrimSpace(r.URL.Query().Get("account")),
		Text:       text,
		Period:     period,
		TimePrefix: prefix,
		TimeBegin:  begin,
		TimeEnd:    end,
	}, nil
}

// periodFilter validates the interval selector. "all" and the empty string
// mean unfiltered and normalize to an empty Period.
func periodFilter(r *http.Request) (string, error) {
	period := strings.TrimSpace(r.URL.Query().Get("period"))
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

// reportTimeFilter resolves Fava's `time` vocabulary into either a date
// prefix or a half-open YYYY-MM-01 begin/end range — the two shapes
// report.Filters can express. Relative words ("year", "month") anchor at
// now; explicit YYYY, YYYY-MM, and YYYY-Qn forms are validated strictly so a
// typo becomes a 400 rather than a filter that silently matches nothing.
func reportTimeFilter(raw string, now time.Time) (prefix, begin, end string, err error) {
	switch raw {
	case "", "all":
		return "", "", "", nil
	case "year":
		return now.Format("2006"), "", "", nil
	case "month":
		return now.Format("2006-01"), "", "", nil
	}
	if isNumericYear(raw) {
		return raw, "", "", nil
	}
	if begin, end, ok := quarterTimeRange(raw); ok {
		return "", begin, end, nil
	}
	if _, parseErr := time.Parse("2006-01", raw); parseErr == nil {
		return raw, "", "", nil
	}
	return "", "", "", fmt.Errorf("invalid time filter")
}

// isNumericYear reports whether raw is exactly four ASCII digits.
func isNumericYear(raw string) bool {
	if len(raw) != 4 {
		return false
	}
	_, err := strconv.Atoi(raw)
	return err == nil
}

// quarterTimeRange parses Fava's "2025-Q2" syntax into the half-open month
// range a prefix cannot express. ok is false for anything else, including a
// syntactically valid quarter out of range.
func quarterTimeRange(raw string) (begin, end string, ok bool) {
	if len(raw) != 7 || raw[4] != '-' || (raw[5] != 'Q' && raw[5] != 'q') {
		return "", "", false
	}
	year, yearErr := strconv.Atoi(raw[:4])
	quarter, quarterErr := strconv.Atoi(raw[6:])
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

func journalDateRange(r *http.Request) (*ledger.Date, *ledger.Date, error) {
	from, err := parseISODate(r.URL.Query().Get("from"))
	if err != nil {
		return nil, nil, fmt.Errorf("invalid from date: %w", err)
	}
	to, err := parseISODate(r.URL.Query().Get("to"))
	if err != nil {
		return nil, nil, fmt.Errorf("invalid to date: %w", err)
	}
	if from != nil && to != nil && from.Raw > to.Raw {
		return nil, nil, fmt.Errorf("from date must not be after to date")
	}
	return from, to, nil
}

func parseISODate(raw string) (*ledger.Date, error) {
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

func reportAsOfDate(r *http.Request) (string, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("as_of"))
	if raw == "" {
		return "", nil
	}
	if _, err := parseISODate(raw); err != nil {
		return "", fmt.Errorf("invalid as-of date: %w", err)
	}
	return raw, nil
}

// handleQuery (GET) runs a read-only query against the current snapshot and
// returns rows in JSON or CSV per the format parameter.
func (s *Server) handleQuery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	text := strings.TrimSpace(r.URL.Query().Get("q"))
	if text == "" {
		writeAPIError(w, http.StatusBadRequest, "query parameter q is required")
		return
	}
	current := s.store.Current()
	if current == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
		return
	}
	result, err := query.Evaluate(text, current.Evaluation())
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	result = redactQueryPaths(result, current.Graph())
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	switch format {
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		if err := result.WriteCSV(w); err != nil {
			return
		}
		return
	case "xlsx", "ods":
		writeQuerySpreadsheet(w, format, result, text)
		return
	case "", "json":
		writeJSON(w, result)
		return
	default:
		writeAPIError(w, http.StatusBadRequest, "format must be json, csv, xlsx, or ods")
		return
	}
}

func redactQueryPaths(result query.Result, graph *source.Graph) query.Result {
	for _, row := range result.Rows {
		for _, column := range []string{"file", "path"} {
			value, ok := row[column].(string)
			if !ok || value == "" {
				continue
			}
			if graph != nil {
				if id, found := graph.ByPath[value]; found {
					row[column] = graph.DisplayPath(id)
					continue
				}
			}
			row[column] = source.SafeDisplayPath(value)
		}
	}
	return result
}
