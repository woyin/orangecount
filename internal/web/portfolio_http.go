// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"net/http"
	"strings"

	"orangecount/internal/report"
	"orangecount/internal/snapshot"
)

type portfolioReportResponse struct {
	SnapshotID string                    `json:"snapshot_id"`
	Report     report.Report             `json:"report"`
	Analytics  report.PortfolioAnalytics `json:"analytics"`
}

// handlePortfolioReport serves GET /api/v1/reports/portfolio. It accepts only
// the optional date, currency, and account parameters and rejects every other
// query key.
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
		case "date", "currency", "account":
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

	built, err := report.Portfolio(current.Evaluation(), report.Request{Report: "portfolio", Params: params})
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	analytics := report.BuildPortfolioAnalytics(current.Evaluation(), params["date"], params["currency"], params["account"])
	writeJSON(w, portfolioReportResponse{SnapshotID: current.ID, Report: built, Analytics: analytics})
}
