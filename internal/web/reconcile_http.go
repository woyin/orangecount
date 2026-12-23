// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"orangecount/internal/authoring"
	"orangecount/internal/importer"
	"orangecount/internal/ledger"
	"orangecount/internal/reconcile"
	"orangecount/internal/snapshot"
	"orangecount/internal/source"
)

const reconcileMaxUploadBytes = 16 << 20

type reconcileMetaImporter struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type reconcileMetaResponse struct {
	SnapshotID string                  `json:"snapshot_id"`
	Importers  []reconcileMetaImporter `json:"importers"`
	Accounts   []string                `json:"accounts"`
}

type reconcileUploadResult struct {
	Summary           reconcile.Summary          `json:"summary"`
	MatchedCount      int                        `json:"matched_count"`
	MissingCount      int                        `json:"missing_count"`
	ExtraCount        int                        `json:"extra_count"`
	OffsetRefundCount int                        `json:"offset_refund_count"`
	AmountDiffCount   int                        `json:"amount_diff_count"`
	OffsetRefunds     []reconcile.OffsetPair     `json:"offset_refunds"`
	AmountDiffHints   []reconcile.AmountDiffItem `json:"amount_diff_hints"`
	Missing           []reconcile.StatementItem  `json:"missing"`
	Extra             []reconcile.LedgerItem     `json:"extra"`
	Matched           []reconcile.MatchedItem    `json:"matched"`
	Deferred          []reconcile.StatementItem  `json:"deferred"`
}

type reconcileUploadResponse struct {
	SnapshotID string                `json:"snapshot_id"`
	Importer   string                `json:"importer"`
	Filename   string                `json:"filename"`
	Result     reconcileUploadResult `json:"result"`
}

type reconcileCommitEntry struct {
	Date           string   `json:"date"`
	Payee          string   `json:"payee"`
	Narration      string   `json:"narration"`
	Account        string   `json:"account"`
	CounterAccount string   `json:"counter_account"`
	Amount         string   `json:"amount"`
	Currency       string   `json:"currency"`
	Tags           []string `json:"tags"`
}

type reconcileCommitRequest struct {
	SnapshotID string                 `json:"snapshot_id"`
	Target     string                 `json:"target"`
	Entries    []reconcileCommitEntry `json:"entries"`
}

// handleReconcile dispatches the reconcile API by suffix so callers can mount
// it at /api/v1/reconcile and /api/v1/reconcile/.
func (s *Server) handleReconcile(w http.ResponseWriter, r *http.Request) {
	suffix := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/reconcile"), "/")
	switch suffix {
	case "meta":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.handleReconcileMeta(w, r)
	case "upload":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.handleReconcileUpload(w, r)
	case "commit":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.handleReconcileCommit(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleReconcileMeta(w http.ResponseWriter, r *http.Request) {
	current := s.currentSnapshot()
	if current == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
		return
	}
	registry := importer.NewCoreRegistry()
	descriptors := registry.Descriptors()
	importers := make([]reconcileMetaImporter, 0, len(descriptors))
	for _, descriptor := range descriptors {
		importers = append(importers, reconcileMetaImporter{
			Name:        descriptor.ID,
			Description: descriptor.Label,
		})
	}
	accounts := make([]string, 0)
	evaluation := current.Evaluation()
	for account := range evaluation.Accounts {
		trimmed := strings.TrimSpace(account)
		if hasReconcileAccountPrefix(trimmed) {
			accounts = append(accounts, trimmed)
		}
	}
	sort.Strings(accounts)
	writeJSON(w, reconcileMetaResponse{
		SnapshotID: current.ID,
		Importers:  importers,
		Accounts:   accounts,
	})
}

func hasReconcileAccountPrefix(account string) bool {
	for _, prefix := range []string{"Assets:", "Liabilities:", "Expenses:", "Income:"} {
		if strings.HasPrefix(account, prefix) {
			return true
		}
	}
	return false
}

func (s *Server) handleReconcileUpload(w http.ResponseWriter, r *http.Request) {
	if !requireSameOrigin(w, r) {
		return
	}
	current := s.currentSnapshot()
	if current == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, reconcileMaxUploadBytes)
	if err := r.ParseMultipartForm(reconcileMaxUploadBytes); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, "upload exceeds 16MB limit")
			return
		}
		writeAPIError(w, http.StatusBadRequest, "invalid multipart form: "+err.Error())
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "file field is required")
		return
	}
	defer file.Close()

	filename := reconcileUploadFilename(header.Filename)
	if filename == "" {
		writeAPIError(w, http.StatusBadRequest, "file name is required")
		return
	}
	tempDir, err := os.MkdirTemp("", "orangecount-reconcile-*")
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "create temp directory: "+err.Error())
		return
	}
	defer os.RemoveAll(tempDir)
	tempPath := filepath.Join(tempDir, filename)
	target, err := os.OpenFile(tempPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "create temp file: "+err.Error())
		return
	}
	if _, copyErr := io.Copy(target, file); copyErr != nil {
		_ = target.Close()
		var maxErr *http.MaxBytesError
		if errors.As(copyErr, &maxErr) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, "upload exceeds 16MB limit")
			return
		}
		writeAPIError(w, http.StatusBadRequest, "read uploaded file: "+copyErr.Error())
		return
	}
	if closeErr := target.Close(); closeErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "write temp file: "+closeErr.Error())
		return
	}
	raw, err := os.ReadFile(tempPath)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "read temp file: "+err.Error())
		return
	}
	content := string(raw)

	registry := importer.NewCoreRegistry()
	adapterID := importer.NormalizeID(r.FormValue("importer"))
	adapter, err := resolveReconcileImporter(registry, adapterID, filename, content)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	adapterID = adapter.Descriptor().ID
	converted, err := registry.Convert(adapterID, importer.Input{Path: filename, Content: content})
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	entries, err := reconcileEntriesFromImport(converted, filename)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	toleranceDays := 0
	if rawDays := strings.TrimSpace(r.FormValue("tolerance_days")); rawDays != "" {
		parsed, parseErr := strconv.Atoi(rawDays)
		if parseErr != nil || parsed < 0 {
			writeAPIError(w, http.StatusBadRequest, "invalid tolerance_days: expected a non-negative integer")
			return
		}
		toleranceDays = parsed
	}
	from := strings.TrimSpace(r.FormValue("from"))
	if from != "" {
		if _, parseErr := time.Parse("2006-01-02", from); parseErr != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid from: expected YYYY-MM-DD")
			return
		}
	}
	to := strings.TrimSpace(r.FormValue("to"))
	if to != "" {
		if _, parseErr := time.Parse("2006-01-02", to); parseErr != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid to: expected YYYY-MM-DD")
			return
		}
	}
	amountTolerance := strings.TrimSpace(r.FormValue("amount_diff_tolerance"))
	if amountTolerance != "" {
		parsed, parseErr := ledger.ParseDecimal(amountTolerance)
		if parseErr != nil || parsed.Sign() < 0 {
			writeAPIError(w, http.StatusBadRequest, "invalid amount_diff_tolerance: expected a non-negative number")
			return
		}
	}
	ignoreOpening, err := parseReconcileBool(r.FormValue("ignore_opening"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid ignore_opening: expected true or false")
		return
	}

	report := reconcile.Reconcile(current.Evaluation(), []reconcile.Source{{
		Path:      filename,
		AdapterID: adapterID,
		Entries:   entries,
	}}, reconcile.Options{
		DateWindowDays: toleranceDays,
		AccountFilter:  strings.TrimSpace(r.FormValue("account")),
		From:           from,
		To:             to,
	})
	if amountTolerance != "" {
		applyReconcileAmountTolerance(&report, amountTolerance)
	}
	if ignoreOpening {
		filterReconcileOpeningExtra(&report)
	}

	writeJSON(w, reconcileUploadResponse{
		SnapshotID: current.ID,
		Importer:   adapterID,
		Filename:   filename,
		Result: reconcileUploadResult{
			Summary:           report.Summary,
			MatchedCount:      report.Summary.MatchedCount,
			MissingCount:      report.Summary.MissingCount,
			ExtraCount:        report.Summary.ExtraCount,
			OffsetRefundCount: report.Summary.OffsetRefundCount,
			AmountDiffCount:   report.Summary.AmountDiffCount,
			OffsetRefunds:     report.OffsetRefunds,
			AmountDiffHints:   report.AmountDiffs,
			Missing:           report.Missing,
			Extra:             report.Extra,
			Matched:           report.Matched,
			Deferred:          report.Deferred,
		},
	})
}

func (s *Server) handleReconcileCommit(w http.ResponseWriter, r *http.Request) {
	if !requireSameOrigin(w, r) {
		return
	}
	current := s.currentSnapshot()
	if current == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
		return
	}
	var request reconcileCommitRequest
	if err := decodeStrictJSONBody(w, r, &request, 1<<20, false); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	expected := strings.TrimSpace(request.SnapshotID)
	if expected != "" && expected != current.ID {
		writeAPIError(w, http.StatusConflict, "snapshot changed; reload and retry")
		return
	}
	if len(request.Entries) == 0 {
		writeAPIError(w, http.StatusBadRequest, "entries is required")
		return
	}

	entries := make([]authoring.Entry, 0, len(request.Entries))
	dates := make([]string, 0, len(request.Entries))
	for index, item := range request.Entries {
		entry, date, err := buildReconcileEntry(item)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, fmt.Sprintf("entry %d: %v", index+1, err))
			return
		}
		entries = append(entries, entry)
		dates = append(dates, date)
	}
	block, err := authoring.SerializeEntries(entries)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	graph := current.Graph()
	if graph == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no source graph")
		return
	}
	target := strings.TrimSpace(request.Target)
	if target == "" {
		target = defaultReconcileTarget(graph, dates[0])
	}
	_, display, ok := graphFile(graph, target)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "target file is not in the ledger include graph")
		return
	}
	change, err := authoring.Append(display, block)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if expected == "" {
		expected = current.ID
	}
	result, err := s.authoring.Publish(expected, change)
	if err != nil {
		writeJSONStatus(w, authoringStatus(err), struct {
			Published   bool                 `json:"published"`
			Backup      string               `json:"backup,omitempty"`
			Diagnostics []diagnosticResponse `json:"diagnostics"`
		}{Backup: result.Backup, Diagnostics: diagnosticsPayload(result.Build.Diagnostics, current.Graph())})
		return
	}
	if result.Build.Snapshot == nil {
		writeAPIError(w, http.StatusInternalServerError, "published snapshot unavailable")
		return
	}
	writeJSON(w, struct {
		Published  bool   `json:"published"`
		SnapshotID string `json:"snapshot_id"`
		Target     string `json:"target"`
		Count      int    `json:"count"`
		Written    int    `json:"written"`
		Backup     string `json:"backup"`
	}{
		Published:  true,
		SnapshotID: result.Build.Snapshot.ID,
		Target:     display,
		Count:      len(entries),
		Written:    len(entries),
		Backup:     result.Backup,
	})
}

func (s *Server) currentSnapshot() *snapshot.Snapshot {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.Current()
}

func reconcileUploadFilename(raw string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	name := filepath.Base(normalized)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || name == string(filepath.Separator) {
		return ""
	}
	return name
}

func resolveReconcileImporter(registry *importer.Registry, adapterID, filename, content string) (importer.Importer, error) {
	if adapterID != "" {
		implementation, err := registry.Resolve(adapterID)
		if err != nil {
			return nil, fmt.Errorf("unknown importer %q", adapterID)
		}
		return implementation, nil
	}
	detected, err := registry.Detect(importer.DetectInput{Path: filename, Content: content})
	if err != nil {
		return nil, fmt.Errorf("unable to detect importer: %v", err)
	}
	return detected, nil
}

func reconcileEntriesFromImport(result importer.Result, filename string) ([]authoring.Entry, error) {
	if len(result.Entries) > 0 {
		return result.Entries, nil
	}
	if strings.TrimSpace(result.Source) == "" {
		return nil, nil
	}
	file, bag := ledger.ParseText(filename, []byte(result.Source))
	if bag.HasErrors() {
		message := "imported source is invalid"
		if values := bag.All(); len(values) > 0 && values[0].Message != "" {
			message = values[0].Message
		}
		return nil, fmt.Errorf("%s", message)
	}
	entries := make([]authoring.Entry, 0)
	for _, directive := range file.Directives {
		var transaction ledger.Transaction
		switch value := directive.(type) {
		case ledger.Transaction:
			transaction = value
		case *ledger.Transaction:
			if value == nil {
				continue
			}
			transaction = *value
		default:
			continue
		}
		date := strings.TrimSpace(transaction.Date.Raw)
		if date == "" && transaction.Date.Year > 0 {
			date = fmt.Sprintf("%04d-%02d-%02d", transaction.Date.Year, transaction.Date.Month, transaction.Date.Day)
		}
		entry := authoring.Entry{
			Type:      "transaction",
			Date:      date,
			Payee:     transaction.Payee,
			Narration: transaction.Narration,
		}
		for _, posting := range transaction.Postings {
			if posting.Units == nil {
				continue
			}
			amount := strings.TrimSpace(posting.Units.Number.Raw)
			if amount == "" {
				amount = posting.Units.Number.DecimalText
			}
			entry.Postings = append(entry.Postings, authoring.Posting{
				Account:  posting.Account,
				Amount:   amount,
				Currency: posting.Units.Currency,
			})
		}
		if len(entry.Postings) == 0 {
			continue
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func parseReconcileBool(raw string) (bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false, nil
	}
	return strconv.ParseBool(trimmed)
}

func applyReconcileAmountTolerance(report *reconcile.Report, raw string) {
	parsed, err := ledger.ParseDecimal(raw)
	if err != nil {
		return
	}
	tolerance := parsed.Rat()
	kept := make([]reconcile.AmountDiffItem, 0, len(report.AmountDiffs))
	for _, item := range report.AmountDiffs {
		text := strings.TrimPrefix(strings.TrimSpace(item.Diff), "+")
		value, ok := new(big.Rat).SetString(text)
		if !ok {
			kept = append(kept, item)
			continue
		}
		abs := new(big.Rat).Abs(value)
		if abs.Cmp(tolerance) <= 0 {
			kept = append(kept, item)
		}
	}
	report.AmountDiffs = kept
	report.Summary.AmountDiffCount = len(kept)
}

func filterReconcileOpeningExtra(report *reconcile.Report) {
	kept := make([]reconcile.LedgerItem, 0, len(report.Extra))
	for _, item := range report.Extra {
		if reconcileLooksLikeOpening(item) {
			continue
		}
		kept = append(kept, item)
	}
	report.Extra = kept
	report.Summary.ExtraCount = len(kept)
}

func reconcileLooksLikeOpening(item reconcile.LedgerItem) bool {
	for _, account := range item.Accounts {
		lower := strings.ToLower(account)
		if strings.Contains(lower, "opening") || strings.Contains(account, "期初") {
			return true
		}
	}
	text := strings.ToLower(strings.TrimSpace(item.Payee + " " + item.Narration))
	return strings.Contains(text, "opening") || strings.Contains(text, "期初") || strings.Contains(text, "初始余额")
}

func buildReconcileEntry(item reconcileCommitEntry) (authoring.Entry, string, error) {
	date := strings.TrimSpace(item.Date)
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return authoring.Entry{}, "", fmt.Errorf("invalid date %q: expected YYYY-MM-DD", item.Date)
	}
	account := strings.TrimSpace(item.Account)
	if account == "" {
		return authoring.Entry{}, "", fmt.Errorf("account is required")
	}
	counter := strings.TrimSpace(item.CounterAccount)
	if counter == "" {
		return authoring.Entry{}, "", fmt.Errorf("counter_account is required")
	}
	currency := strings.ToUpper(strings.TrimSpace(item.Currency))
	if currency == "" {
		return authoring.Entry{}, "", fmt.Errorf("currency is required")
	}
	amountText := strings.ReplaceAll(strings.TrimSpace(item.Amount), ",", "")
	amount, err := ledger.ParseDecimal(amountText)
	if err != nil {
		return authoring.Entry{}, "", fmt.Errorf("invalid amount %q", item.Amount)
	}
	if amount.Sign() == 0 {
		return authoring.Entry{}, "", fmt.Errorf("amount must not be zero")
	}
	tags := make([]string, 0, len(item.Tags))
	for _, tag := range item.Tags {
		trimmed := strings.TrimSpace(tag)
		if trimmed != "" {
			tags = append(tags, trimmed)
		}
	}
	entry := authoring.Entry{
		Type:      "transaction",
		Date:      date,
		Payee:     strings.TrimSpace(item.Payee),
		Narration: strings.TrimSpace(item.Narration),
		Tags:      tags,
		Postings: []authoring.Posting{
			{Account: account, Amount: amount.String(), Currency: currency},
			{Account: counter, Amount: amount.Neg().String(), Currency: currency},
		},
	}
	return entry, date, nil
}

func defaultReconcileTarget(graph *source.Graph, firstDate string) string {
	if graph == nil {
		return ""
	}
	if parsed, err := time.Parse("2006-01-02", firstDate); err == nil {
		year := parsed.Format("2006")
		candidate := fmt.Sprintf("transactions/%s/%s-%s.bean", year, year, parsed.Format("01"))
		if _, ok := graph.FileIDForDisplayPath(candidate); ok {
			return candidate
		}
	}
	return graph.DisplayPath(graph.Entry)
}
