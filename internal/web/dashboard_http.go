// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"net/http"
	"strings"
	"time"

	"orangecount/internal/report"
	"orangecount/internal/snapshot"
)

type dashboardReportResponse struct {
	SnapshotID string                  `json:"snapshot_id"`
	Dashboard  report.DashboardSummary `json:"dashboard"`
}

// handleDashboardReport serves GET /api/v1/reports/dashboard. It accepts only
// the optional month (YYYY-MM), currency, and period (month|year) parameters
// and rejects every other query key.
func (s *Server) handleDashboardReport(w http.ResponseWriter, r *http.Request, current *snapshot.Snapshot) {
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
		case "month", "currency", "period":
		default:
			writeAPIError(w, http.StatusBadRequest, "unsupported query parameter: "+key)
			return
		}
	}

	month := strings.TrimSpace(query.Get("month"))
	if month != "" {
		if len(month) != 7 {
			writeAPIError(w, http.StatusBadRequest, "invalid month: expected YYYY-MM")
			return
		}
		if _, err := time.Parse("2006-01", month); err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid month: expected YYYY-MM")
			return
		}
	}

	currency := strings.TrimSpace(query.Get("currency"))
	period := strings.ToLower(strings.TrimSpace(query.Get("period")))
	if period != "" && period != "month" && period != "year" {
		writeAPIError(w, http.StatusBadRequest, "invalid period: expected month or year")
		return
	}

	summary := report.BuildDashboardSummaryWithOptions(current.Evaluation(), report.DashboardOptions{
		Month:    month,
		Currency: currency,
		Period:   period,
	})
	writeJSON(w, dashboardReportResponse{SnapshotID: current.ID, Dashboard: summary})
}
