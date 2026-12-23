// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"orangecount/internal/authoring"
	"orangecount/internal/ledger"
	"orangecount/internal/quickentry"
	"orangecount/internal/snapshot"
	"orangecount/internal/source"
)

const quickEntryManifestPath = "/manifest.webmanifest"
const quickEntryServiceWorkerPath = "/sw.js"

// handleWebManifest serves the installable PWA manifest for the quick-entry
// standalone shell. It is static and independent of the ledger state.
func (s *Server) handleWebManifest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><rect width="512" height="512" rx="96" fill="#0f172a"/><circle cx="256" cy="256" r="132" fill="#3b82f6"/><path d="M144 256h224M256 144v224" stroke="#f8fafc" stroke-width="32" stroke-linecap="round"/></svg>`
	icon := "data:image/svg+xml," + url.PathEscape(svg)
	manifest := struct {
		Name            string `json:"name"`
		ShortName       string `json:"short_name"`
		StartURL        string `json:"start_url"`
		Scope           string `json:"scope"`
		Display         string `json:"display"`
		ThemeColor      string `json:"theme_color"`
		BackgroundColor string `json:"background_color"`
		Icons           []struct {
			Src     string `json:"src"`
			Sizes   string `json:"sizes"`
			Type    string `json:"type"`
			Purpose string `json:"purpose"`
		} `json:"icons"`
	}{
		Name:            "OrangeCount",
		ShortName:       "OrangeCount",
		StartURL:        "/quick-entry",
		Scope:           "/",
		Display:         "standalone",
		ThemeColor:      "#3b82f6",
		BackgroundColor: "#0f172a",
	}
	manifest.Icons = append(manifest.Icons, struct {
		Src     string `json:"src"`
		Sizes   string `json:"sizes"`
		Type    string `json:"type"`
		Purpose string `json:"purpose"`
	}{Src: icon, Sizes: "any", Type: "image/svg+xml", Purpose: "any maskable"})
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(manifest)
}

// serviceWorkerSource is a deliberately minimal network-first service worker.
// Only the static application shell is cached; ledger data under /api/ and
// /__orangecount/ always goes straight to the network and is never stored.
const serviceWorkerSource = `const CACHE_NAME = "orangecount-shell-v1";
const SHELL_ASSETS = ["/", "/app.js", "/app.css", "/manifest.webmanifest"];
self.addEventListener("install", (event) => {
  event.waitUntil(caches.open(CACHE_NAME).then((cache) => cache.addAll(SHELL_ASSETS)).then(() => self.skipWaiting()));
});
self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((key) => key !== CACHE_NAME).map((key) => caches.delete(key))))
      .then(() => self.clients.claim())
  );
});
self.addEventListener("fetch", (event) => {
  const request = event.request;
  if (request.method !== "GET") return;
  const url = new URL(request.url);
  if (url.origin !== self.location.origin) return;
  if (url.pathname.startsWith("/api/") || url.pathname.startsWith("/__orangecount/")) {
    return;
  }
  const network = fetch(request).then((response) => {
    if (response && response.ok && SHELL_ASSETS.includes(url.pathname)) {
      const copy = response.clone();
      caches.open(CACHE_NAME).then((cache) => cache.put(request, copy)).catch(() => {});
    }
    return response;
  });
  event.respondWith(
    network.catch(() => caches.match(request).then((cached) => cached || caches.match("/")))
  );
});
`

// handleServiceWorker serves the static shell-only service worker.
func (s *Server) handleServiceWorker(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	w.Header().Set("Content-Type", "application/javascript")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Service-Worker-Allowed", "/")
	_, _ = w.Write([]byte(serviceWorkerSource))
}

// quickEntryRequest is the JSON payload shared by preview and commit. Amount
// accepts either a JSON number or a decimal string so both frontends and
// scripts can call the API without guessing.
type quickEntryRequest struct {
	Date        string          `json:"date"`
	Kind        string          `json:"kind"`
	Amount      json.RawMessage `json:"amount"`
	Currency    string          `json:"currency"`
	FromAccount string          `json:"from_account"`
	ToAccount   string          `json:"to_account"`
	Payee       string          `json:"payee"`
	Narration   string          `json:"narration"`
	Tags        quickEntryTags  `json:"tags"`
	SnapshotID  string          `json:"snapshot_id"`
	Target      string          `json:"target"`
}

type quickEntryTags []string

func (t *quickEntryTags) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		*t = nil
		return nil
	}
	if data[0] == '[' {
		var list []string
		if err := json.Unmarshal(data, &list); err != nil {
			return err
		}
		*t = list
		return nil
	}
	if data[0] == '"' {
		var raw string
		if err := json.Unmarshal(data, &raw); err != nil {
			return err
		}
		fields := strings.FieldsFunc(raw, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t' || r == '\n'
		})
		*t = fields
		return nil
	}
	return fmt.Errorf("tags must be an array of strings")
}

type quickEntryAccount struct {
	Alias   string `json:"alias"`
	Account string `json:"account"`
}

type quickEntryMetaResponse struct {
	SnapshotID      string              `json:"snapshot_id"`
	Currency        string              `json:"currency"`
	QuickAccounts   []quickEntryAccount `json:"quick_accounts"`
	PaymentAccounts []string            `json:"payment_accounts"`
	ExpenseAccounts []string            `json:"expense_accounts"`
	IncomeAccounts  []string            `json:"income_accounts"`
	RecentPayees    []string            `json:"recent_payees"`
	DefaultTarget   string              `json:"default_target"`
}

type quickEntryPreviewResponse struct {
	Valid      bool            `json:"valid"`
	SnapshotID string          `json:"snapshot_id"`
	Kind       string          `json:"kind"`
	Date       string          `json:"date"`
	Amount     string          `json:"amount"`
	Currency   string          `json:"currency"`
	Target     string          `json:"target"`
	Path       string          `json:"path"`
	Text       string          `json:"text"`
	Preview    string          `json:"preview"`
	Entry      authoring.Entry `json:"entry"`
}

type quickEntryCommitResponse struct {
	Published   bool                 `json:"published"`
	SnapshotID  string               `json:"snapshot_id,omitempty"`
	Target      string               `json:"target,omitempty"`
	Path        string               `json:"path,omitempty"`
	Text        string               `json:"text,omitempty"`
	Preview     string               `json:"preview,omitempty"`
	Backup      string               `json:"backup,omitempty"`
	Diagnostics []diagnosticResponse `json:"diagnostics,omitempty"`
	Error       string               `json:"error,omitempty"`
}

type quickEntryCompiled struct {
	Entry    authoring.Entry
	Text     string
	Target   string
	Date     string
	Kind     string
	Amount   string
	Currency string
}

var (
	quickEntryDateRegex     = regexp.MustCompile(`\A\d{4}-\d{2}-\d{2}\z`)
	quickEntryAmountRegex   = regexp.MustCompile(`\A\d+(\.\d+)?\z`)
	quickEntryCurrencyRegex = regexp.MustCompile(`\A[A-Z][A-Z0-9'._\-]{0,23}\z`)
	quickEntryTagRegex      = regexp.MustCompile(`\A[A-Za-z0-9\-_/.]{1,}\z`)
)

// handleQuickEntry dispatches the quick-entry meta/preview/commit endpoints.
// The full route table is wired centrally by Server.Handler; this handler owns
// the endpoint semantics and method checks.
func (s *Server) handleQuickEntry(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	switch path {
	case "/api/v1/quick-entry/meta":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.handleQuickEntryMeta(w, r)
	case "/api/v1/quick-entry/preview":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !requireSameOrigin(w, r) {
			return
		}
		s.handleQuickEntryPreview(w, r)
	case "/api/v1/quick-entry/commit":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !requireSameOrigin(w, r) {
			return
		}
		s.handleQuickEntryCommit(w, r)
	default:
		writeAPIError(w, http.StatusNotFound, "quick-entry endpoint not found")
	}
}

func (s *Server) handleQuickEntryMeta(w http.ResponseWriter, r *http.Request) {
	current := s.store.Current()
	if current == nil || current.Graph() == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
		return
	}
	evaluation := current.Evaluation()
	now := time.Now()
	if !current.BuiltAt.IsZero() {
		now = current.BuiltAt
	}
	today := ledger.Date{Year: now.Year(), Month: int(now.Month()), Day: now.Day(), Raw: now.Format("2006-01-02")}
	profile := quickentry.EffectiveProfile(&evaluation, today)

	response := quickEntryMetaResponse{
		SnapshotID:      current.ID,
		Currency:        firstOperatingCurrency(evaluation.Options),
		QuickAccounts:   make([]quickEntryAccount, 0, len(profile.Accounts)),
		PaymentAccounts: []string{},
		ExpenseAccounts: []string{},
		IncomeAccounts:  []string{},
		RecentPayees:    recentQuickEntryPayees(evaluation),
		DefaultTarget:   current.Graph().DisplayPath(current.Graph().Entry),
	}
	for _, rule := range profile.Accounts {
		response.QuickAccounts = append(response.QuickAccounts, quickEntryAccount{Alias: rule.Alias, Account: rule.Account})
	}
	accounts := make([]string, 0, len(evaluation.Accounts))
	for name := range evaluation.Accounts {
		accounts = append(accounts, name)
	}
	sort.Strings(accounts)
	for _, name := range accounts {
		switch {
		case strings.HasPrefix(name, "Assets:") || strings.HasPrefix(name, "Liabilities:"):
			response.PaymentAccounts = append(response.PaymentAccounts, name)
		case strings.HasPrefix(name, "Expenses:"):
			response.ExpenseAccounts = append(response.ExpenseAccounts, name)
		case strings.HasPrefix(name, "Income:"):
			response.IncomeAccounts = append(response.IncomeAccounts, name)
		}
	}
	writeJSON(w, response)
}

func recentQuickEntryPayees(evaluation ledger.Evaluation) []string {
	type payeeCandidate struct {
		payee string
		date  string
		order int
	}
	var candidates []payeeCandidate
	for index, record := range evaluation.Entries {
		var tx ledger.Transaction
		switch value := record.Directive.(type) {
		case ledger.Transaction:
			tx = value
		case *ledger.Transaction:
			tx = *value
		default:
			continue
		}
		payee := strings.TrimSpace(tx.Payee)
		if payee == "" {
			continue
		}
		date := record.Date.Raw
		if date == "" {
			date = tx.Date.Raw
		}
		candidates = append(candidates, payeeCandidate{payee: payee, date: date, order: index})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].date != candidates[j].date {
			return candidates[i].date > candidates[j].date
		}
		return candidates[i].order > candidates[j].order
	})
	seen := make(map[string]struct{}, len(candidates))
	result := make([]string, 0, 20)
	for _, candidate := range candidates {
		if len(result) >= 20 {
			break
		}
		if _, ok := seen[candidate.payee]; ok {
			continue
		}
		seen[candidate.payee] = struct{}{}
		result = append(result, candidate.payee)
	}
	return result
}

func (s *Server) handleQuickEntryPreview(w http.ResponseWriter, r *http.Request) {
	current := s.store.Current()
	if current == nil || current.Graph() == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
		return
	}
	var request quickEntryRequest
	if err := decodeJSONBody(w, r, &request, 1<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	compiled, err := compileQuickEntry(current, request)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, quickEntryPreviewResponse{
		Valid:      true,
		SnapshotID: current.ID,
		Kind:       compiled.Kind,
		Date:       compiled.Date,
		Amount:     compiled.Amount,
		Currency:   compiled.Currency,
		Target:     compiled.Target,
		Path:       compiled.Target,
		Text:       compiled.Text,
		Preview:    compiled.Text,
		Entry:      compiled.Entry,
	})
}

func (s *Server) handleQuickEntryCommit(w http.ResponseWriter, r *http.Request) {
	current := s.store.Current()
	if current == nil || current.Graph() == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
		return
	}
	var request quickEntryRequest
	if err := decodeJSONBody(w, r, &request, 1<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	expected := strings.TrimSpace(request.SnapshotID)
	if expected == "" {
		writeAPIError(w, http.StatusBadRequest, "snapshot_id is required")
		return
	}
	if expected != current.ID {
		writeAPIError(w, http.StatusConflict, "ledger changed since preview; reload and retry")
		return
	}
	compiled, err := compileQuickEntry(current, request)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	change, err := authoring.Append(compiled.Target, compiled.Text)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := s.authoring.Publish(current.ID, change)
	if err != nil {
		status := authoringStatus(err)
		writeJSONStatus(w, status, quickEntryCommitResponse{
			Target:      compiled.Target,
			Path:        compiled.Target,
			Backup:      result.Backup,
			Diagnostics: diagnosticsPayload(result.Build.Diagnostics, current.Graph()),
			Error:       err.Error(),
		})
		return
	}
	newSnapshotID := ""
	newGraph := current.Graph()
	if result.Build.Snapshot != nil {
		newSnapshotID = result.Build.Snapshot.ID
		if graph := result.Build.Snapshot.Graph(); graph != nil {
			newGraph = graph
		}
	}
	writeJSON(w, quickEntryCommitResponse{
		Published:   true,
		SnapshotID:  newSnapshotID,
		Target:      compiled.Target,
		Path:        compiled.Target,
		Text:        compiled.Text,
		Preview:     compiled.Text,
		Backup:      result.Backup,
		Diagnostics: diagnosticsPayload(result.Build.Diagnostics, newGraph),
	})
}

func compileQuickEntry(current *snapshot.Snapshot, request quickEntryRequest) (quickEntryCompiled, error) {
	graph := current.Graph()
	if graph == nil {
		return quickEntryCompiled{}, fmt.Errorf("no source graph")
	}
	date := strings.TrimSpace(request.Date)
	if !validQuickEntryDate(date) {
		return quickEntryCompiled{}, fmt.Errorf("date is required and must be YYYY-MM-DD")
	}
	txnDate := ledger.Date{
		Year:  quickEntryAtoi(date[0:4]),
		Month: quickEntryAtoi(date[5:7]),
		Day:   quickEntryAtoi(date[8:10]),
		Raw:   date,
	}
	kind := strings.ToLower(strings.TrimSpace(request.Kind))
	switch kind {
	case "expense", "income", "transfer":
	default:
		return quickEntryCompiled{}, fmt.Errorf("kind must be expense, income, or transfer")
	}
	amountRaw := strings.TrimSpace(quickEntryAmountValue(request.Amount))
	if amountRaw == "" {
		return quickEntryCompiled{}, fmt.Errorf("amount is required")
	}
	if !quickEntryAmountRegex.MatchString(amountRaw) {
		return quickEntryCompiled{}, fmt.Errorf("amount must be a positive decimal number")
	}
	amount, err := ledger.ParseDecimal(amountRaw)
	if err != nil || amount.Sign() <= 0 {
		return quickEntryCompiled{}, fmt.Errorf("amount must be a positive decimal number")
	}
	canonicalAmount := amount.String()

	evaluation := current.Evaluation()
	currency := strings.TrimSpace(request.Currency)
	if currency == "" {
		currency = firstOperatingCurrency(evaluation.Options)
	}
	if currency == "" {
		return quickEntryCompiled{}, fmt.Errorf("currency is required")
	}
	if !quickEntryCurrencyRegex.MatchString(currency) {
		return quickEntryCompiled{}, fmt.Errorf("invalid currency %q", currency)
	}
	profile := quickentry.EffectiveProfile(&evaluation, txnDate)
	resolveAccount := func(value, field string) (string, error) {
		value = strings.TrimSpace(value)
		if value == "" {
			return "", fmt.Errorf("%s is required", field)
		}
		for _, rule := range profile.Accounts {
			if rule.Alias == value {
				value = rule.Account
				break
			}
		}
		if !ledger.ValidAccountName(value) {
			return "", fmt.Errorf("%s is not a valid account: %q", field, value)
		}
		return value, nil
	}
	fromAccount, err := resolveAccount(request.FromAccount, "from_account")
	if err != nil {
		return quickEntryCompiled{}, err
	}
	toAccount, err := resolveAccount(request.ToAccount, "to_account")
	if err != nil {
		return quickEntryCompiled{}, err
	}
	if fromAccount == toAccount {
		return quickEntryCompiled{}, fmt.Errorf("from_account and to_account must differ")
	}
	tags, err := normalizeQuickEntryTags(request.Tags)
	if err != nil {
		return quickEntryCompiled{}, err
	}
	entry := authoring.Entry{
		Type:      "transaction",
		Date:      date,
		Flag:      "*",
		Payee:     strings.TrimSpace(request.Payee),
		Narration: strings.TrimSpace(request.Narration),
		Tags:      tags,
		Postings: []authoring.Posting{
			{Account: fromAccount, Amount: "-" + canonicalAmount, Currency: currency},
			{Account: toAccount, Amount: canonicalAmount, Currency: currency},
		},
	}
	text, err := authoring.SerializeEntries([]authoring.Entry{entry})
	if err != nil {
		return quickEntryCompiled{}, err
	}
	target, err := resolveQuickEntryTarget(graph, date, request.Target)
	if err != nil {
		return quickEntryCompiled{}, err
	}
	return quickEntryCompiled{
		Entry:    entry,
		Text:     text,
		Target:   target,
		Date:     date,
		Kind:     kind,
		Amount:   canonicalAmount,
		Currency: currency,
	}, nil
}

func resolveQuickEntryTarget(graph *source.Graph, date, requested string) (string, error) {
	if graph == nil {
		return "", fmt.Errorf("no source graph")
	}
	if target := strings.TrimSpace(requested); target != "" {
		if _, ok := graph.FileIDForDisplayPath(target); !ok {
			return "", fmt.Errorf("target file %q is not in the ledger include graph", target)
		}
		return target, nil
	}
	if len(date) >= 7 {
		candidate := "transactions/" + date[0:4] + "/" + date[0:7] + ".bean"
		if _, ok := graph.FileIDForDisplayPath(candidate); ok {
			return candidate, nil
		}
	}
	return graph.DisplayPath(graph.Entry), nil
}

func normalizeQuickEntryTags(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	tags := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, value := range raw {
		tag := strings.TrimSpace(value)
		tag = strings.TrimPrefix(tag, "#")
		if tag == "" {
			continue
		}
		if !quickEntryTagRegex.MatchString(tag) {
			return nil, fmt.Errorf("invalid tag %q", value)
		}
		if _, ok := seen[tag]; ok {
			continue
		}
		seen[tag] = struct{}{}
		tags = append(tags, tag)
	}
	if len(tags) == 0 {
		return nil, nil
	}
	return tags, nil
}

func quickEntryAmountValue(raw json.RawMessage) string {
	data := bytes.TrimSpace(raw)
	if len(data) == 0 || string(data) == "null" {
		return ""
	}
	if data[0] == '"' {
		var text string
		if err := json.Unmarshal(data, &text); err != nil {
			return ""
		}
		return text
	}
	return string(data)
}

func validQuickEntryDate(date string) bool {
	if !quickEntryDateRegex.MatchString(date) {
		return false
	}
	parsed, err := time.Parse("2006-01-02", date)
	return err == nil && parsed.Format("2006-01-02") == date
}

func quickEntryAtoi(value string) int {
	n := 0
	for _, r := range value {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}
