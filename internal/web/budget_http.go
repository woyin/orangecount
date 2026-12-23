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
	"strings"
	"sync"
	"time"

	"orangecount/internal/report"
	"orangecount/internal/snapshot"
)

const budgetConfigFileName = "orangecount.budget.json"

// budgetWriteMu serializes budget config saves and recurring commits without
// adding a field to Server.
var budgetWriteMu sync.Mutex

type budgetResponse struct {
	SnapshotID string              `json:"snapshot_id"`
	HasConfig  bool                `json:"has_config"`
	Report     report.BudgetReport `json:"report"`
}

// handleBudget dispatches the three budget routes:
//
//	GET  /api/v1/budget
//	POST /api/v1/budget/config
//	POST /api/v1/budget/recurring/commit
func (s *Server) handleBudget(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	switch path {
	case "/api/v1/budget":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.handleBudgetGet(w, r)
	case "/api/v1/budget/config":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.handleBudgetConfig(w, r)
	case "/api/v1/budget/recurring/commit":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.handleBudgetRecurringCommit(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleBudgetGet(w http.ResponseWriter, r *http.Request) {
	current := s.store.Current()
	if current == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
		return
	}
	query := r.URL.Query()
	for key := range query {
		if key != "month" {
			writeAPIError(w, http.StatusBadRequest, "unsupported query parameter: "+key)
			return
		}
	}
	month, err := budgetValidateMonth(query.Get("month"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	entryPath, err := budgetEntryPath(current)
	if err != nil {
		writeAPIError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	cfg, hasConfig, err := loadBudgetConfig(entryPath)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	built := report.BuildBudgetReport(current.Evaluation(), cfg, month)
	writeJSON(w, budgetResponse{SnapshotID: current.ID, HasConfig: hasConfig, Report: built})
}

func (s *Server) handleBudgetConfig(w http.ResponseWriter, r *http.Request) {
	if !requireSameOrigin(w, r) {
		return
	}
	budgetWriteMu.Lock()
	defer budgetWriteMu.Unlock()
	current := s.store.Current()
	if current == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
		return
	}
	entryPath, err := budgetEntryPath(current)
	if err != nil {
		writeAPIError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	var cfg report.BudgetConfig
	if err := decodeStrictJSONBody(w, r, &cfg, 1<<20, false); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateBudgetConfig(cfg); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if cfg.Budgets == nil {
		cfg.Budgets = []report.BudgetRule{}
	}
	if cfg.Recurring == nil {
		cfg.Recurring = []report.RecurringTemplate{}
	}
	if err := saveBudgetConfig(entryPath, cfg); err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, struct {
		Saved     bool                `json:"saved"`
		HasConfig bool                `json:"has_config"`
		File      string              `json:"file"`
		Config    report.BudgetConfig `json:"config"`
	}{Saved: true, HasConfig: true, File: budgetConfigFileName, Config: cfg})
}

type budgetCommitRequest struct {
	SnapshotID  string   `json:"snapshot_id"`
	TemplateIDs []string `json:"template_ids"`
	Month       string   `json:"month"`
	Target      string   `json:"target"`
}

func (s *Server) handleBudgetRecurringCommit(w http.ResponseWriter, r *http.Request) {
	if !requireSameOrigin(w, r) {
		return
	}
	budgetWriteMu.Lock()
	defer budgetWriteMu.Unlock()
	current := s.store.Current()
	if current == nil || current.Graph() == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
		return
	}
	var request budgetCommitRequest
	if err := decodeStrictJSONBody(w, r, &request, 1<<20, false); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	snapshotID := strings.TrimSpace(request.SnapshotID)
	if snapshotID == "" {
		writeAPIError(w, http.StatusBadRequest, "snapshot_id is required")
		return
	}
	if snapshotID != current.ID {
		writeAPIError(w, http.StatusConflict, "ledger changed since budget snapshot; reload and retry")
		return
	}
	month, err := budgetValidateMonth(request.Month)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(request.TemplateIDs) == 0 {
		writeAPIError(w, http.StatusBadRequest, "template_ids is required")
		return
	}
	entryPath, err := budgetEntryPath(current)
	if err != nil {
		writeAPIError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	cfg, hasConfig, err := loadBudgetConfig(entryPath)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !hasConfig {
		writeAPIError(w, http.StatusBadRequest, budgetConfigFileName+" is required to commit recurring templates")
		return
	}
	built := report.BuildBudgetReport(current.Evaluation(), cfg, month)
	items := make(map[string]report.RecurringItem, len(built.Recurring))
	for _, item := range built.Recurring {
		items[item.ID] = item
	}
	blocks := make([]string, 0, len(request.TemplateIDs))
	writtenIDs := make([]string, 0, len(request.TemplateIDs))
	skippedIDs := make([]string, 0)
	seen := make(map[string]bool, len(request.TemplateIDs))
	for _, rawID := range request.TemplateIDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			writeAPIError(w, http.StatusBadRequest, "template_ids must not contain empty ids")
			return
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		item, ok := items[id]
		if !ok {
			writeAPIError(w, http.StatusBadRequest, "unknown recurring template: "+id)
			return
		}
		if item.AlreadyPosted {
			skippedIDs = append(skippedIDs, id)
			continue
		}
		directive := strings.TrimSpace(item.PreviewDirective)
		if directive == "" {
			writeAPIError(w, http.StatusBadRequest, "recurring template cannot be rendered: "+id)
			return
		}
		blocks = append(blocks, directive)
		writtenIDs = append(writtenIDs, id)
	}
	if len(blocks) == 0 {
		writeJSON(w, struct {
			SnapshotID string   `json:"snapshot_id"`
			Written    int      `json:"written"`
			Count      int      `json:"count"`
			Month      string   `json:"month"`
			Skipped    []string `json:"skipped"`
		}{SnapshotID: current.ID, Written: 0, Count: 0, Month: built.Month, Skipped: skippedIDs})
		return
	}
	targetPath, targetDisplay, err := budgetResolveCommitTarget(current, built.Month, request.Target)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	block := strings.Join(blocks, "\n\n")
	before, mode, err := budgetAtomicAppend(targetPath, block)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	result := s.store.Reload(entryPath, snapshot.BuildOptions{})
	if result.Snapshot == nil {
		if restoreErr := budgetAtomicWrite(targetPath, before, mode); restoreErr != nil {
			writeAPIError(w, http.StatusInternalServerError, "restore ledger after validation failure: "+restoreErr.Error())
			return
		}
		_ = s.store.Reload(entryPath, snapshot.BuildOptions{})
		writeJSONStatus(w, http.StatusUnprocessableEntity, struct {
			Published   bool                 `json:"published"`
			Written     int                  `json:"written"`
			Error       string               `json:"error"`
			Diagnostics []diagnosticResponse `json:"diagnostics"`
		}{
			Published:   false,
			Written:     0,
			Error:       "ledger validation failed",
			Diagnostics: diagnosticsPayload(result.Diagnostics, current.Graph()),
		})
		return
	}
	writeJSON(w, struct {
		SnapshotID  string   `json:"snapshot_id"`
		Written     int      `json:"written"`
		Count       int      `json:"count"`
		Month       string   `json:"month"`
		Target      string   `json:"target"`
		TemplateIDs []string `json:"template_ids"`
		Skipped     []string `json:"skipped"`
	}{
		SnapshotID:  result.Snapshot.ID,
		Written:     len(writtenIDs),
		Count:       len(writtenIDs),
		Month:       built.Month,
		Target:      targetDisplay,
		TemplateIDs: writtenIDs,
		Skipped:     skippedIDs,
	})
}

func budgetValidateMonth(raw string) (string, error) {
	month := strings.TrimSpace(raw)
	if month == "" {
		return "", nil
	}
	parsed, err := time.Parse("2006-01", month)
	if err != nil || parsed.Format("2006-01") != month {
		return "", fmt.Errorf("invalid month: expected YYYY-MM")
	}
	return month, nil
}

func budgetEntryPath(current *snapshot.Snapshot) (string, error) {
	if current == nil {
		return "", fmt.Errorf("no valid snapshot")
	}
	entry := strings.TrimSpace(current.EntryPath)
	if entry == "" {
		entry = strings.TrimSpace(current.Evaluation().EntryPath)
	}
	if entry == "" {
		return "", fmt.Errorf("ledger entry path is unavailable")
	}
	return entry, nil
}

func loadBudgetConfig(entryPath string) (report.BudgetConfig, bool, error) {
	empty := report.BudgetConfig{Budgets: []report.BudgetRule{}, Recurring: []report.RecurringTemplate{}}
	entryPath = strings.TrimSpace(entryPath)
	if entryPath == "" {
		return empty, false, fmt.Errorf("ledger entry path is unavailable")
	}
	path := filepath.Join(filepath.Dir(entryPath), budgetConfigFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return empty, false, nil
		}
		return empty, false, fmt.Errorf("read %s: %w", budgetConfigFileName, err)
	}
	var cfg report.BudgetConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return empty, true, fmt.Errorf("invalid %s: %w", budgetConfigFileName, err)
	}
	if cfg.Budgets == nil {
		cfg.Budgets = []report.BudgetRule{}
	}
	if cfg.Recurring == nil {
		cfg.Recurring = []report.RecurringTemplate{}
	}
	return cfg, true, nil
}

func saveBudgetConfig(entryPath string, cfg report.BudgetConfig) error {
	entryPath = strings.TrimSpace(entryPath)
	if entryPath == "" {
		return fmt.Errorf("ledger entry path is unavailable")
	}
	path := filepath.Join(filepath.Dir(entryPath), budgetConfigFileName)
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return fmt.Errorf("%s is a directory", budgetConfigFileName)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	return budgetAtomicWrite(path, data, mode)
}

func validateBudgetConfig(cfg report.BudgetConfig) error {
	seenRules := make(map[string]bool, len(cfg.Budgets))
	for index, rule := range cfg.Budgets {
		prefix := fmt.Sprintf("budgets[%d]", index)
		account := strings.TrimSpace(rule.Account)
		if account == "" {
			return fmt.Errorf("%s.account is required", prefix)
		}
		if strings.ContainsAny(rule.Account, "\r\n") {
			return fmt.Errorf("%s.account must not contain newlines", prefix)
		}
		period := strings.ToLower(strings.TrimSpace(rule.Period))
		if period != "monthly" && period != "yearly" {
			return fmt.Errorf("%s.period must be monthly or yearly", prefix)
		}
		if math.IsNaN(rule.Limit) || math.IsInf(rule.Limit, 0) || rule.Limit <= 0 {
			return fmt.Errorf("%s.limit must be a positive finite number", prefix)
		}
		currency := strings.TrimSpace(rule.Currency)
		if currency == "" || strings.ContainsAny(currency, " \t\r\n") {
			return fmt.Errorf("%s.currency is required and must not contain whitespace", prefix)
		}
		key := account + "\x00" + period
		if seenRules[key] {
			return fmt.Errorf("%s duplicates budget for %s %s", prefix, account, period)
		}
		seenRules[key] = true
	}
	seenIDs := make(map[string]bool, len(cfg.Recurring))
	for index, template := range cfg.Recurring {
		prefix := fmt.Sprintf("recurring[%d]", index)
		id := strings.TrimSpace(template.ID)
		if id == "" {
			return fmt.Errorf("%s.id is required", prefix)
		}
		if strings.ContainsAny(template.ID, "\r\n") {
			return fmt.Errorf("%s.id must not contain newlines", prefix)
		}
		if seenIDs[id] {
			return fmt.Errorf("%s duplicates recurring id %q", prefix, id)
		}
		seenIDs[id] = true
		if template.Day < 1 || template.Day > 31 {
			return fmt.Errorf("%s.day must be between 1 and 31", prefix)
		}
		if err := budgetValidateNoNewlines(prefix+".name", template.Name); err != nil {
			return err
		}
		if err := budgetValidateNoNewlines(prefix+".payee", template.Payee); err != nil {
			return err
		}
		if err := budgetValidateNoNewlines(prefix+".narration", template.Narration); err != nil {
			return err
		}
		from := strings.TrimSpace(template.FromAccount)
		to := strings.TrimSpace(template.ToAccount)
		if from == "" || strings.ContainsAny(template.FromAccount, "\r\n") {
			return fmt.Errorf("%s.from_account is required and must not contain newlines", prefix)
		}
		if to == "" || strings.ContainsAny(template.ToAccount, "\r\n") {
			return fmt.Errorf("%s.to_account is required and must not contain newlines", prefix)
		}
		if from == to {
			return fmt.Errorf("%s.from_account and to_account must differ", prefix)
		}
		if math.IsNaN(template.Amount) || math.IsInf(template.Amount, 0) || template.Amount <= 0 {
			return fmt.Errorf("%s.amount must be a positive finite number", prefix)
		}
		currency := strings.TrimSpace(template.Currency)
		if currency == "" || strings.ContainsAny(currency, " \t\r\n") {
			return fmt.Errorf("%s.currency is required and must not contain whitespace", prefix)
		}
		for tagIndex, tag := range template.Tags {
			cleaned := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(tag), "#"))
			if cleaned == "" || strings.ContainsAny(cleaned, " \t\r\n") {
				return fmt.Errorf("%s.tags[%d] is invalid", prefix, tagIndex)
			}
		}
	}
	return nil
}

func budgetValidateNoNewlines(field, value string) error {
	if strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("%s must not contain newlines", field)
	}
	return nil
}

func budgetResolveCommitTarget(current *snapshot.Snapshot, month, requested string) (string, string, error) {
	entryPath, err := budgetEntryPath(current)
	if err != nil {
		return "", "", err
	}
	entryAbs, err := filepath.Abs(entryPath)
	if err != nil {
		return "", "", err
	}
	ledgerDir := filepath.Dir(entryAbs)
	requested = strings.TrimSpace(requested)
	if requested == "" {
		defaultPath := filepath.Join(ledgerDir, "transactions", month[:4], month+".bean")
		if info, statErr := os.Stat(defaultPath); statErr == nil && !info.IsDir() && strings.EqualFold(filepath.Ext(defaultPath), ".bean") {
			return defaultPath, budgetDisplayTarget(ledgerDir, defaultPath), nil
		}
		return entryAbs, budgetDisplayTarget(ledgerDir, entryAbs), nil
	}
	if file, display, ok := graphFile(current.Graph(), requested); ok {
		candidate, err := filepath.Abs(file.Path)
		if err != nil {
			return "", "", err
		}
		if !budgetWithinDir(ledgerDir, candidate) {
			return "", "", fmt.Errorf("target must stay inside the ledger directory")
		}
		if !strings.EqualFold(filepath.Ext(candidate), ".bean") {
			return "", "", fmt.Errorf("target must be a .bean file")
		}
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			return "", "", fmt.Errorf("target file is unavailable: %s", display)
		}
		return candidate, display, nil
	}
	candidate := requested
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(ledgerDir, candidate)
	}
	candidate, err = filepath.Abs(candidate)
	if err != nil {
		return "", "", err
	}
	if !budgetWithinDir(ledgerDir, candidate) {
		return "", "", fmt.Errorf("target must stay inside the ledger directory")
	}
	if !strings.EqualFold(filepath.Ext(candidate), ".bean") {
		return "", "", fmt.Errorf("target must be a .bean file")
	}
	info, err := os.Stat(candidate)
	if err != nil || info.IsDir() {
		return "", "", fmt.Errorf("target file is unavailable: %s", requested)
	}
	return candidate, budgetDisplayTarget(ledgerDir, candidate), nil
}

func budgetDisplayTarget(ledgerDir, path string) string {
	relative, err := filepath.Rel(ledgerDir, path)
	if err != nil {
		return filepath.Base(path)
	}
	return filepath.ToSlash(relative)
}

func budgetWithinDir(dir, path string) bool {
	relative, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	if relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return false
	}
	return !filepath.IsAbs(relative)
}

func budgetAtomicAppend(path, block string) ([]byte, os.FileMode, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	if info.IsDir() {
		return nil, 0, fmt.Errorf("target is a directory: %s", path)
	}
	mode := info.Mode().Perm()
	if mode == 0 {
		mode = 0o644
	}
	before, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	prefix := strings.TrimRight(string(before), "\r\n")
	block = strings.TrimSpace(block)
	var merged string
	if prefix == "" {
		merged = block + "\n"
	} else {
		merged = prefix + "\n\n" + block + "\n"
	}
	if err := budgetAtomicWrite(path, []byte(merged), mode); err != nil {
		return nil, 0, err
	}
	return before, mode, nil
}

func budgetAtomicWrite(path string, content []byte, mode os.FileMode) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), ".orangecount-budget-*")
	if err != nil {
		return err
	}
	name := temporary.Name()
	defer os.Remove(name)
	if err := temporary.Chmod(mode); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
