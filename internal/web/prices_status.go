// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"orangecount/internal/pricebatch"
	"orangecount/internal/pricesource"
	"orangecount/internal/snapshot"
)

type priceStatusResponse struct {
	SnapshotID   string                       `json:"snapshot_id"`
	Date         string                       `json:"date"`
	DefaultQuote string                       `json:"default_quote"`
	MaxAgeDays   int                          `json:"max_age_days"`
	HasConfig    bool                         `json:"has_config"`
	Items        []pricebatch.CommodityStatus `json:"items"`
}

// handlePriceStatus serves GET /api/v1/prices/status. It is strictly local and
// read-only: it never writes files, never fetches prices, and never accepts a
// custom source endpoint.
func (s *Server) handlePriceStatus(w http.ResponseWriter, r *http.Request, current *snapshot.Snapshot) {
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
		case "date", "quote", "max_age_days":
		default:
			writeAPIError(w, http.StatusBadRequest, "unsupported query parameter: "+key)
			return
		}
	}

	asOf := strings.TrimSpace(query.Get("date"))
	if asOf == "" {
		asOf = time.Now().Format("2006-01-02")
	}
	if _, err := time.Parse("2006-01-02", asOf); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid date: expected YYYY-MM-DD")
		return
	}

	quote := strings.TrimSpace(query.Get("quote"))

	maxAgeDays := -1
	if query.Has("max_age_days") {
		raw := strings.TrimSpace(query.Get("max_age_days"))
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			writeAPIError(w, http.StatusBadRequest, "invalid max_age_days: expected a non-negative integer")
			return
		}
		maxAgeDays = parsed
	}

	evaluation := current.Evaluation()
	var config *pricesource.RouteConfig
	hasConfig := false
	if entryPath := strings.TrimSpace(evaluation.EntryPath); entryPath != "" {
		candidate := filepath.Join(filepath.Dir(entryPath), pricesource.RouteConfigFilename)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			loaded, loadErr := pricesource.LoadRouteConfigFile(candidate)
			if loadErr != nil {
				writeAPIError(w, http.StatusBadRequest, "invalid price route config: "+loadErr.Error())
				return
			}
			config = loaded
			hasConfig = true
		}
	}

	report, err := pricebatch.EvaluateStatus(evaluation, config, asOf, quote, maxAgeDays)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, priceStatusResponse{
		SnapshotID:   current.ID,
		Date:         report.Date,
		DefaultQuote: report.DefaultQuote,
		MaxAgeDays:   report.MaxAgeDays,
		HasConfig:    hasConfig,
		Items:        report.Items,
	})
}
