// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"orangecount/internal/report"
	"orangecount/internal/snapshot"
)

type portfolioReportResponse struct {
	SnapshotID string                    `json:"snapshot_id"`
	Report     report.Report             `json:"report"`
	Analytics  report.PortfolioAnalytics `json:"analytics"`
}

// portfolioConfigFileName is the optional read-only per-ledger configuration
// file that supplies default portfolio allocation targets.
const portfolioConfigFileName = "orangecount.portfolio.json"

// portfolioConfigFile mirrors the on-disk orangecount.portfolio.json schema.
type portfolioConfigFile struct {
	Targets map[string]float64 `json:"targets"`
}

// handlePortfolioReport serves GET /api/v1/reports/portfolio. It accepts only
// the optional date, currency, account, exclude_cash, fallback, and targets
// parameters and rejects every other query key.
func (s *Server) handlePortfolioReport(w http.ResponseWriter, r *http.Request, current *snapshot.Snapshot) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if current == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
		return
	}

	query := r.URL.Query()
	for key := range query {
		switch key {
		case "date", "currency", "account", "exclude_cash", "fallback", "targets":
		default:
			writeAPIError(w, http.StatusBadRequest, "unsupported query parameter: "+key)
			return
		}
	}

	params := map[string]string{}
	for _, key := range []string{"date", "currency", "account"} {
		if value := strings.TrimSpace(query.Get(key)); value != "" {
			params[key] = value
		}
	}
	// The optional portfolio options are forwarded verbatim to the report
	// builder so the positions/summary tables honour them too.
	for _, key := range []string{"exclude_cash", "fallback", "targets"} {
		if value := strings.TrimSpace(query.Get(key)); value != "" {
			params[key] = value
		}
	}

	excludeCash := false
	if raw := strings.TrimSpace(query.Get("exclude_cash")); raw != "" {
		switch raw {
		case "true":
			excludeCash = true
		case "false":
			excludeCash = false
		default:
			writeAPIError(w, http.StatusBadRequest, "invalid exclude_cash: expected true or false")
			return
		}
	}

	fallback := strings.TrimSpace(query.Get("fallback"))
	if fallback != "" && fallback != "none" && fallback != "cost" {
		writeAPIError(w, http.StatusBadRequest, "invalid fallback: expected none or cost")
		return
	}

	targets, err := resolvePortfolioTargets(current.EntryPath, query.Get("targets"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	built, err := report.Portfolio(current.Evaluation(), report.Request{Report: "portfolio", Params: params})
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	analytics := report.BuildPortfolioAnalyticsWithOptions(current.Evaluation(), report.PortfolioAnalyticsOptions{
		Date:        params["date"],
		Currency:    params["currency"],
		Account:     params["account"],
		ExcludeCash: excludeCash,
		Fallback:    fallback,
		Targets:     targets,
	})
	writeJSON(w, portfolioReportResponse{SnapshotID: current.ID, Report: built, Analytics: analytics})
}

// resolvePortfolioTargets returns the allocation targets for a portfolio
// request: the orangecount.portfolio.json defaults when present, overridden by
// an explicit targets query parameter.
func resolvePortfolioTargets(entryPath, rawTargets string) (map[string]float64, error) {
	if strings.TrimSpace(rawTargets) != "" {
		return parsePortfolioTargets(rawTargets)
	}
	return loadPortfolioConfigTargets(entryPath)
}

// loadPortfolioConfigTargets reads the optional orangecount.portfolio.json file
// located next to the ledger entry file. A missing file yields no targets; a
// malformed file yields an error so the caller can answer 400.
func loadPortfolioConfigTargets(entryPath string) (map[string]float64, error) {
	entryPath = strings.TrimSpace(entryPath)
	if entryPath == "" {
		return nil, nil
	}
	path := filepath.Join(filepath.Dir(entryPath), portfolioConfigFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", portfolioConfigFileName, err)
	}
	var cfg portfolioConfigFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", portfolioConfigFileName, err)
	}
	if len(cfg.Targets) == 0 {
		return nil, nil
	}
	targets := make(map[string]float64, len(cfg.Targets))
	for name, value := range cfg.Targets {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			return nil, fmt.Errorf("invalid %s: empty target name", portfolioConfigFileName)
		}
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, fmt.Errorf("invalid %s: target %q is not finite", portfolioConfigFileName, trimmed)
		}
		targets[trimmed] = value
	}
	return targets, nil
}

// parsePortfolioTargets parses a comma-separated NAME=VALUE allocation list
// such as "A-Shares=40,Funds=30".
func parsePortfolioTargets(raw string) (map[string]float64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	targets := map[string]float64{}
	for _, part := range strings.Split(raw, ",") {
		entry := strings.TrimSpace(part)
		if entry == "" {
			return nil, fmt.Errorf("invalid targets: empty entry")
		}
		name, value, ok := strings.Cut(entry, "=")
		if !ok {
			return nil, fmt.Errorf("invalid targets entry %q: expected NAME=VALUE", entry)
		}
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, fmt.Errorf("invalid targets entry %q: empty target name", entry)
		}
		if _, duplicate := targets[name]; duplicate {
			return nil, fmt.Errorf("invalid targets: duplicate target %q", name)
		}
		parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
			return nil, fmt.Errorf("invalid targets entry %q: value must be a number", entry)
		}
		targets[name] = parsed
	}
	return targets, nil
}
