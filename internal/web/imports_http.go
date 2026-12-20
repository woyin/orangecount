// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"orangecount/internal/authoring"
	"orangecount/internal/diagnostic"
	"orangecount/internal/importer"
	"orangecount/internal/ledger"
	"orangecount/internal/query"
	"orangecount/internal/report"
	"orangecount/internal/snapshot"
	"orangecount/internal/source"
)

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	current := s.store.Current()
	if current == nil || current.Graph() == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
		return
	}
	suffix := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/import"), "/")
	if r.Method == http.MethodGet && (suffix == "" || suffix == "targets") {
		writeJSON(w, struct {
			Paths      []string `json:"paths"`
			Entry      string   `json:"entry"`
			SnapshotID string   `json:"snapshot_id"`
		}{Paths: current.Graph().DisplayPaths(), Entry: current.Graph().DisplayPath(current.Graph().Entry), SnapshotID: current.ID})
		return
	}
	if r.Method == http.MethodGet && suffix == "adapters" {
		writeJSON(w, struct {
			Adapters []map[string]any `json:"adapters"`
		}{Adapters: importAdapterPayloads()})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.NotFound(w, r)
		return
	}
	switch suffix {
	case "preview":
		s.handleImportPreview(w, r, current)
	case "commit":
		s.handleImportCommit(w, r, current)
	default:
		http.NotFound(w, r)
	}
}

type importPreviewRequest struct {
	Path    string            `json:"path"`
	Content string            `json:"content"`
	Adapter string            `json:"adapter"`
	Mapping map[string]string `json:"mapping"`
	// DateLayout is the optional strftime-style layout of the CSV adapter's
	// date column (for example "%Y-%m-%d" or "%G-W%V-%u"). Blank keeps the
	// historical ISO YYYY-MM-DD contract, and a non-blank layout is only
	// meaningful for the csv adapter.
	DateLayout string `json:"date_layout"`
}

func (s *Server) handleImportPreview(w http.ResponseWriter, r *http.Request, current *snapshot.Snapshot) {
	if !requireSameOrigin(w, r) {
		return
	}
	var request importPreviewRequest
	if err := decodeJSONBody(w, r, &request, 4<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	adapter := importer.NormalizeID(request.Adapter)
	name, normalized, err := normalizedImportContent(request, adapter)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	file, bag := ledger.ParseText(name, []byte(normalized))
	diagnostics := bag.All()
	if err := rejectImportDirectives(file); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if bag.HasErrors() {
		writeJSON(w, struct {
			Valid       bool                 `json:"valid"`
			Diagnostics []diagnosticResponse `json:"diagnostics"`
		}{Valid: false, Diagnostics: diagnosticsPayload(diagnostics, nil)})
		return
	}
	// Evaluate the imported file against the merged include graph rather than
	// in isolation (see evaluateImportMerged); this mirrors what the commit
	// path revalidates, so a preview that says "valid" will commit.
	evaluation := evaluateImportMerged(current, file)
	for _, value := range evaluation.Diagnostics {
		diagnostics = append(diagnostics, value)
	}
	previewID := importPreviewID(name, normalized)
	s.previews.Store(previewID, importPreview{Path: name, Content: normalized})
	rows := importedRowsOnly(evaluation, name)
	writeJSON(w, struct {
		PreviewID   string               `json:"preview_id"`
		Path        string               `json:"path"`
		Valid       bool                 `json:"valid"`
		Diagnostics []diagnosticResponse `json:"diagnostics"`
		Rows        query.Result         `json:"rows"`
		Diff        importDiff           `json:"diff"`
	}{PreviewID: previewID, Path: name, Valid: importEvaluationValid(evaluation), Diagnostics: diagnosticsPayload(diagnostics, nil), Rows: report.Present(rows), Diff: importDiff{AddedLines: strings.Count(normalized, "\n") + 1, Bytes: len([]byte(normalized))}})
}

// normalizedImportContent validates the request's file name against its
// adapter and returns the Beancount text the preview should evaluate. CSV
// input is converted and the file name re-pointed at a .bean extension.
func normalizedImportContent(request importPreviewRequest, adapter string) (name, content string, err error) {
	if strings.TrimSpace(request.Path) == "" {
		return "", "", fmt.Errorf("path is required")
	}
	registry := importAdapterRegistry()
	adapter = importer.NormalizeID(adapter)
	if adapter == "" {
		detected, detectErr := registry.Detect(importer.DetectInput{Path: request.Path, Content: request.Content})
		if detectErr != nil {
			return "", "", detectErr
		}
		adapter = detected.Descriptor().ID
	}
	implementation, ok := registry.Lookup(adapter)
	if !ok {
		return "", "", fmt.Errorf("unknown import adapter %q", adapter)
	}
	descriptor := implementation.Descriptor()
	name, err = importer.ValidateFileName(request.Path, descriptor)
	if err != nil {
		return "", "", err
	}
	layout := strings.TrimSpace(request.DateLayout)
	if descriptor.DateLayout == "" && layout != "" {
		// Silently ignoring the layout would let a caller believe the dates
		// were parsed with it, so refuse the combination instead.
		return "", "", fmt.Errorf("date_layout applies only to the csv adapter")
	}
	result, err := registry.Convert(adapter, importer.Input{
		Path:       request.Path,
		Content:    request.Content,
		Mapping:    request.Mapping,
		DateLayout: layout,
	})
	if err != nil {
		return "", "", err
	}
	content, err = result.CanonicalSource()
	if err != nil {
		return "", "", err
	}
	if descriptor.OutputExtension != "" {
		name = strings.TrimSuffix(name, filepath.Ext(name)) + descriptor.OutputExtension
	}
	return name, content, nil
}

// rejectImportDirectives refuses imports that would grow the include graph
// or activate plugins; an import may only add entries.
func rejectImportDirectives(file *ledger.File) error {
	for _, directive := range file.Directives {
		switch directive.(type) {
		case ledger.Include, *ledger.Include, ledger.Plugin, *ledger.Plugin:
			return fmt.Errorf("imports cannot add include or plugin directives")
		}
	}
	return nil
}

// evaluateImportMerged evaluates the imported file against the published
// include graph rather than in isolation. The full graph knows which accounts
// are open and which currencies are permitted, so a posting to an account
// opened only in the main ledger (the common case for an import) is not
// misreported as an E-EVAL-POSTING lifecycle error. The imported file is not
// yet a member of the published graph, so it is assigned a fresh FileID that
// cannot collide with the existing members.
func evaluateImportMerged(current *snapshot.Snapshot, file *ledger.File) *ledger.Evaluation {
	order := append([]source.FileID(nil), current.Graph().Order...)
	parsed := current.Parsed()
	var maxID source.FileID
	for id := range parsed {
		if id > maxID {
			maxID = id
		}
	}
	for _, id := range order {
		if id > maxID {
			maxID = id
		}
	}
	importID := maxID + 1
	parsed[importID] = file
	order = append(order, importID)
	return ledger.EvaluateFiles(parsed, order, current.EvalOptions())
}

// importedRowsOnly projects the merged evaluation's postings and keeps only
// the imported file's rows: the merged graph necessarily includes the
// existing ledger's postings, but the preview table should show only what
// this import would add.
func importedRowsOnly(evaluation *ledger.Evaluation, name string) query.Result {
	// file is selected only to filter by source and is removed from the
	// response again: without it the filter below read a missing key, dropped
	// every row, and the preview table was always empty.
	rows, err := query.Evaluate("SELECT date, account, units, currency, flag, payee, narration, file FROM postings ORDER BY date, account", *evaluation)
	if err != nil {
		return query.Result{}
	}
	imported := rows.Rows[:0]
	for _, row := range rows.Rows {
		if row["file"] != name {
			continue
		}
		delete(row, "file")
		imported = append(imported, row)
	}
	rows.Rows = imported
	columns := rows.Columns[:0]
	for _, column := range rows.Columns {
		if column != "file" {
			columns = append(columns, column)
		}
	}
	rows.Columns = columns
	return rows
}

// importEvaluationValid reports whether the whole merged graph, including the
// proposed import, is free of error diagnostics. The imported file itself is
// always valid by the time this runs (parse errors returned earlier).
func importEvaluationValid(evaluation *ledger.Evaluation) bool {
	for _, value := range evaluation.Diagnostics {
		if value.Severity == diagnostic.Error {
			return false
		}
	}
	return true
}

type importDiff struct {
	AddedLines int `json:"added_lines"`
	Bytes      int `json:"bytes"`
}

type importCommitRequest struct {
	PreviewID        string `json:"preview_id"`
	Target           string `json:"target"`
	ExpectedSnapshot string `json:"expected_snapshot_id"`
}

// handleImportCommit (POST) applies a staged import: re-validates the
// previewed entry against the expected snapshot, applies the file edits, and
// rebuilds; a mismatch aborts with a conflict instead of writing.
func (s *Server) handleImportCommit(w http.ResponseWriter, r *http.Request, current *snapshot.Snapshot) {
	if !requireSameOrigin(w, r) {
		return
	}
	var request importCommitRequest
	if err := decodeJSONBody(w, r, &request, 64<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	preview, ok := s.previews.Take(request.PreviewID)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "import preview not found or expired")
		return
	}
	if request.ExpectedSnapshot != "" && request.ExpectedSnapshot != current.ID {
		writeAPIError(w, http.StatusConflict, "snapshot changed; refresh import targets")
		return
	}
	target := strings.TrimSpace(request.Target)
	if target == "" {
		target = current.Graph().DisplayPath(current.Graph().Entry)
	}
	_, display, ok := graphFile(current.Graph(), target)
	if !ok {
		http.NotFound(w, r)
		return
	}
	change, err := authoring.Append(display, preview.Content)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := s.authoring.Publish(current.ID, change)
	if err != nil {
		status := authoringStatus(err)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		writeJSON(w, struct {
			Published   bool                 `json:"published"`
			Backup      string               `json:"backup,omitempty"`
			Diagnostics []diagnosticResponse `json:"diagnostics"`
		}{Backup: result.Backup, Diagnostics: diagnosticsPayload(result.Build.Diagnostics, current.Graph())})
		return
	}
	s.previews.Discard(request.PreviewID)
	writeJSON(w, struct {
		Published  bool   `json:"published"`
		SnapshotID string `json:"snapshot_id"`
		Backup     string `json:"backup"`
	}{Published: true, SnapshotID: result.Build.Snapshot.ID, Backup: result.Backup})
}

// importAdapterRegistry returns the compiled-in importer registry that owns the
// adapter catalog. Importers are deterministic built-ins; building the registry
// per call carries no mutable package state.
func importAdapterRegistry() *importer.Registry {
	return importer.NewCoreRegistry()
}

// importAdapterPayloads serializes registry descriptors with the historical
// adapter wire shape used by both the public import API and Fava adapter.
func importAdapterPayloads() []map[string]any {
	descriptors := importAdapterRegistry().Descriptors()
	adapters := make([]map[string]any, 0, len(descriptors))
	for _, descriptor := range descriptors {
		adapter := map[string]any{
			"id":         descriptor.ID,
			"label":      descriptor.Label,
			"extensions": append([]string(nil), descriptor.Extensions...),
		}
		if len(descriptor.Columns) > 0 {
			adapter["columns"] = append([]string(nil), descriptor.Columns...)
		}
		if descriptor.DateLayout != "" {
			adapter["date_layout"] = descriptor.DateLayout
		}
		adapters = append(adapters, adapter)
	}
	return adapters
}

// safeImportName keeps the historical package-local helper while adapter
// extensions come from the importer registry descriptor.
func safeImportName(raw, adapter string) (string, error) {
	implementation, ok := importAdapterRegistry().Lookup(adapter)
	if !ok {
		return "", fmt.Errorf("unknown import adapter %q", adapter)
	}
	return importer.ValidateFileName(raw, implementation.Descriptor())
}

// csvToBeancount keeps the historical package-local test seam while the CSV
// conversion implementation lives in the Go importer plugin.
func csvToBeancount(content string, mapping map[string]string, dateLayout string) (string, error) {
	return importer.ConvertCSV(content, mapping, dateLayout)
}

func importPreviewID(path, content string) string {
	hash := sha256.New()
	hash.Write([]byte(path))
	hash.Write([]byte{0})
	hash.Write([]byte(content))
	return fmt.Sprintf("%x", hash.Sum(nil))[:16]
}

// handleOptions serves the local options API: GET returns current values,
// POST (same-origin) validates and persists them alongside the ledger.
