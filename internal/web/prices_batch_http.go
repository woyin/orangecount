// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"orangecount/internal/authoring"
	"orangecount/internal/ledger"
	"orangecount/internal/pricebatch"
	"orangecount/internal/pricesource"
	"orangecount/internal/snapshot"
)

// priceBatchPreview binds one staged batch preview to the snapshot, target
// file, canonical directive and update count it was produced from.
type priceBatchPreview struct {
	SnapshotID string
	Target     string
	Directive  string
	Count      int
}

type priceBatchPreviewStore struct {
	store *previewStore[priceBatchPreview]
}

func newPriceBatchPreviewStore() *priceBatchPreviewStore {
	return &priceBatchPreviewStore{store: newPreviewStore[priceBatchPreview]()}
}

// Store stages a batch preview under a fresh random single-use token.
func (s *priceBatchPreviewStore) Store(preview priceBatchPreview) string {
	if s == nil {
		return ""
	}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return ""
	}
	id := hex.EncodeToString(token[:])
	s.store.Store(id, preview)
	return id
}

// Take consumes a single-use preview token so a replayed commit cannot publish
// the same batch twice.
func (s *priceBatchPreviewStore) Take(id string) (priceBatchPreview, bool) {
	if s == nil {
		return priceBatchPreview{}, false
	}
	return s.store.Take(id)
}

func (s *priceBatchPreviewStore) len() int {
	if s == nil {
		return 0
	}
	return s.store.len()
}

// priceBatchPreviewStores holds one preview store per Server without adding a
// field to the Server struct.
var priceBatchPreviewStores sync.Map

// priceBatchPreviewStore returns the lazily created per-server preview store.
func (s *Server) priceBatchPreviewStore() *priceBatchPreviewStore {
	if s == nil {
		return nil
	}
	if existing, ok := priceBatchPreviewStores.Load(s); ok {
		return existing.(*priceBatchPreviewStore)
	}
	created := newPriceBatchPreviewStore()
	actual, _ := priceBatchPreviewStores.LoadOrStore(s, created)
	return actual.(*priceBatchPreviewStore)
}

type priceBatchPreviewRequest struct {
	Date        string `json:"date,omitempty"`
	Quote       string `json:"quote,omitempty"`
	Target      string `json:"target,omitempty"`
	Concurrency int    `json:"concurrency,omitempty"`
}

type priceBatchUpdate struct {
	Commodity string                       `json:"commodity"`
	Quote     pricesource.Quote            `json:"quote"`
	Source    string                       `json:"source"`
	Cache     pricesource.CacheDiagnostics `json:"cache"`
}

type priceBatchSkippedItem struct {
	Commodity string `json:"commodity"`
	Quote     string `json:"quote,omitempty"`
	Source    string `json:"source,omitempty"`
	Reason    string `json:"reason"`
}

type priceBatchFailedItem struct {
	Commodity string `json:"commodity"`
	Quote     string `json:"quote,omitempty"`
	Source    string `json:"source,omitempty"`
	Error     string `json:"error"`
}

type priceBatchPreviewResponse struct {
	Valid      bool                    `json:"valid"`
	PreviewID  string                  `json:"preview_id"`
	Token      string                  `json:"token"`
	SnapshotID string                  `json:"snapshot_id"`
	Target     string                  `json:"target"`
	Date       string                  `json:"date"`
	Count      int                     `json:"count"`
	Directive  string                  `json:"directive"`
	Updates    []priceBatchUpdate      `json:"updates"`
	Skipped    []priceBatchSkippedItem `json:"skipped"`
	Failed     []priceBatchFailedItem  `json:"failed"`
}

// decodeStrictJSONBody decodes one JSON object while rejecting unknown fields.
// When allowEmpty is true an empty body decodes as the zero value.
func decodeStrictJSONBody(w http.ResponseWriter, r *http.Request, target any, limit int64, allowEmpty bool) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		if allowEmpty && errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("request body must contain one JSON object")
	}
	return nil
}

// handlePriceBatchPreview validates the request locally, loads the route
// config next to the ledger entry, fetches candidate quotes and stages a
// single-use preview. Missing or invalid config fails with 400 before any
// upstream request is made.
func (s *Server) handlePriceBatchPreview(w http.ResponseWriter, r *http.Request, current *snapshot.Snapshot) {
	if !requireSameOrigin(w, r) {
		return
	}
	if current == nil || current.Graph() == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
		return
	}
	var request priceBatchPreviewRequest
	if err := decodeStrictJSONBody(w, r, &request, 4<<20, true); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	asOf := strings.TrimSpace(request.Date)
	if asOf == "" {
		asOf = time.Now().Format("2006-01-02")
	}
	if _, err := time.Parse("2006-01-02", asOf); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid date: expected YYYY-MM-DD")
		return
	}
	if request.Concurrency != 0 && (request.Concurrency < 1 || request.Concurrency > 16) {
		writeAPIError(w, http.StatusBadRequest, "concurrency must be between 1 and 16")
		return
	}

	entryPath := strings.TrimSpace(current.Evaluation().EntryPath)
	if entryPath == "" {
		writeAPIError(w, http.StatusBadRequest, "price route config is required: ledger entry path is unavailable")
		return
	}
	configPath := filepath.Join(filepath.Dir(entryPath), pricesource.RouteConfigFilename)
	info, statErr := os.Stat(configPath)
	if statErr != nil || info.IsDir() {
		writeAPIError(w, http.StatusBadRequest, "price route config is required: pass orangecount.prices.json next to the ledger")
		return
	}
	config, err := pricesource.LoadRouteConfigFile(configPath)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid price route config: "+err.Error())
		return
	}

	target, err := resolvePriceBatchTarget(current, request.Target, config.Target)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	concurrency := config.Concurrency
	if request.Concurrency > 0 {
		concurrency = request.Concurrency
	}

	ev := current.Evaluation()
	commodities := pricebatch.Commodities(ev, asOf)
	specs := make([]pricesource.Spec, 0, len(commodities))
	specCommodities := make([]string, 0, len(commodities))
	skipped := make([]priceBatchSkippedItem, 0)
	failed := make([]priceBatchFailedItem, 0)

	quoteOverride := strings.TrimSpace(request.Quote)
	defaultQuote := strings.TrimSpace(config.DefaultQuote)
	if defaultQuote == "" {
		defaultQuote = webFirstOperatingCurrency(ev)
	}

	for _, commodity := range commodities {
		route, ok, selectErr := config.Select(commodity)
		if selectErr != nil {
			failed = append(failed, priceBatchFailedItem{Commodity: commodity, Error: selectErr.Error()})
			continue
		}
		if !ok {
			if commodity != defaultQuote {
				skipped = append(skipped, priceBatchSkippedItem{Commodity: commodity, Quote: defaultQuote, Reason: "unrouted"})
			}
			continue
		}
		quoteCurrency := quoteOverride
		if quoteCurrency == "" {
			quoteCurrency = strings.TrimSpace(route.Quote)
		}
		if quoteCurrency == "" {
			quoteCurrency = defaultQuote
		}
		if commodity == quoteCurrency {
			continue
		}
		if quoteCurrency == "" {
			failed = append(failed, priceBatchFailedItem{Commodity: commodity, Source: route.Source, Error: "quote currency is required"})
			continue
		}
		spec := route.Spec(commodity, quoteCurrency, asOf)
		specs = append(specs, spec)
		specCommodities = append(specCommodities, commodity)
	}

	results, batchErr := pricesource.FetchBatch(r.Context(), specs, s.priceCache, concurrency)
	if batchErr != nil {
		writePriceSourceError(w, batchErr)
		return
	}

	updates := make([]priceBatchUpdate, 0, len(results))
	candidateQuotes := make([]pricesource.Quote, 0, len(results))
	seenQuotes := make(map[string]struct{}, len(results))

	for index, result := range results {
		commodity := specCommodities[index]
		spec := specs[index]
		if result.Err != nil {
			failed = append(failed, priceBatchFailedItem{
				Commodity: commodity,
				Quote:     spec.Quote,
				Source:    spec.Kind,
				Error:     result.Err.Error(),
			})
			continue
		}
		quote := result.Quote
		if existing, ok := pricebatch.Latest(ev, quote.Base, quote.Quote, quote.Date); ok && existing.Date.Raw == quote.Date {
			if parsed, parseErr := ledger.ParseDecimal(quote.Rate); parseErr == nil && existing.Amount.Cmp(parsed) == 0 {
				skipped = append(skipped, priceBatchSkippedItem{
					Commodity: commodity,
					Quote:     quote.Quote,
					Source:    spec.Kind,
					Reason:    "unchanged",
				})
				continue
			}
		}
		dedupKey := quote.Base + "\x00" + quote.Quote + "\x00" + quote.Date
		if _, exists := seenQuotes[dedupKey]; exists {
			skipped = append(skipped, priceBatchSkippedItem{
				Commodity: commodity,
				Quote:     quote.Quote,
				Source:    spec.Kind,
				Reason:    "duplicate",
			})
			continue
		}
		seenQuotes[dedupKey] = struct{}{}
		updates = append(updates, priceBatchUpdate{
			Commodity: commodity,
			Quote:     quote,
			Source:    spec.Kind,
			Cache:     result.Cache,
		})
		candidateQuotes = append(candidateQuotes, quote)
	}

	directive, err := serializePriceBatchQuotes(candidateQuotes)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	previewID := s.priceBatchPreviewStore().Store(priceBatchPreview{
		SnapshotID: current.ID,
		Target:     target,
		Directive:  directive,
		Count:      len(candidateQuotes),
	})
	if previewID == "" {
		writeAPIError(w, http.StatusInternalServerError, "failed to allocate price batch preview token")
		return
	}
	writeJSON(w, priceBatchPreviewResponse{
		Valid:      true,
		PreviewID:  previewID,
		Token:      previewID,
		SnapshotID: current.ID,
		Target:     target,
		Date:       asOf,
		Count:      len(candidateQuotes),
		Directive:  directive,
		Updates:    updates,
		Skipped:    skipped,
		Failed:     failed,
	})
}

// handlePriceBatchCommit consumes a staged preview and atomically appends its
// directive without consulting the network or the quote cache.
func (s *Server) handlePriceBatchCommit(w http.ResponseWriter, r *http.Request, current *snapshot.Snapshot) {
	if !requireSameOrigin(w, r) {
		return
	}
	if current == nil || current.Graph() == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
		return
	}
	var request struct {
		PreviewID        string `json:"preview_id"`
		Token            string `json:"token"`
		ExpectedSnapshot string `json:"expected_snapshot_id"`
		SnapshotID       string `json:"snapshot_id"`
	}
	if err := decodeStrictJSONBody(w, r, &request, 64<<10, false); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	previewID := strings.TrimSpace(request.PreviewID)
	if previewID == "" {
		previewID = strings.TrimSpace(request.Token)
	}
	preview, ok := s.priceBatchPreviewStore().Take(previewID)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "price batch preview not found, expired, or already committed")
		return
	}
	expected := strings.TrimSpace(request.ExpectedSnapshot)
	if expected == "" {
		expected = strings.TrimSpace(request.SnapshotID)
	}
	if preview.SnapshotID != current.ID || (expected != "" && expected != current.ID) {
		writeAPIError(w, http.StatusConflict, "ledger changed since preview; reload and re-preview")
		return
	}
	_, display, ok := graphFile(current.Graph(), preview.Target)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "target file is no longer in the ledger include graph")
		return
	}
	if preview.Count <= 0 || strings.TrimSpace(preview.Directive) == "" {
		writeAPIError(w, http.StatusBadRequest, "no price updates to publish")
		return
	}
	change, err := authoring.Append(display, preview.Directive)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writer, err := authoring.NewWriter(s.store)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	result, err := writer.Publish(current.ID, change)
	if err != nil {
		writeJSONStatus(w, authoringStatus(err), struct {
			Published   bool                 `json:"published"`
			Backup      string               `json:"backup,omitempty"`
			Diagnostics []diagnosticResponse `json:"diagnostics"`
		}{Backup: result.Backup, Diagnostics: diagnosticsPayload(result.Build.Diagnostics, current.Graph())})
		return
	}
	writeJSON(w, struct {
		Published  bool   `json:"published"`
		SnapshotID string `json:"snapshot_id"`
		Backup     string `json:"backup"`
		Target     string `json:"target"`
		Count      int    `json:"count"`
		Directive  string `json:"directive"`
	}{
		Published:  true,
		SnapshotID: result.Build.Snapshot.ID,
		Backup:     result.Backup,
		Target:     display,
		Count:      preview.Count,
		Directive:  preview.Directive,
	})
}

func resolvePriceBatchTarget(current *snapshot.Snapshot, requested, configTarget string) (string, error) {
	graph := current.Graph()
	if graph == nil {
		return "", fmt.Errorf("no source graph")
	}
	target := strings.TrimSpace(requested)
	if target == "" {
		target = strings.TrimSpace(configTarget)
	}
	if target == "" {
		target = graph.DisplayPath(graph.Entry)
	}
	id, ok := graph.FileIDForDisplayPath(target)
	if !ok {
		return "", fmt.Errorf("target file %q is not in the ledger include graph", target)
	}
	return graph.DisplayPath(id), nil
}

func serializePriceBatchQuotes(quotes []pricesource.Quote) (string, error) {
	if len(quotes) == 0 {
		return "", nil
	}
	entries := make([]authoring.Entry, 0, len(quotes))
	seen := make(map[string]struct{}, len(quotes))
	for index, quote := range quotes {
		if err := quote.Validate(); err != nil {
			return "", fmt.Errorf("quote %d: %w", index+1, err)
		}
		key := quote.Base + "\x00" + quote.Quote + "\x00" + quote.Date
		if _, exists := seen[key]; exists {
			return "", fmt.Errorf("%w: duplicate quote for %s/%s on %s", pricesource.ErrInvalidQuote, quote.Base, quote.Quote, quote.Date)
		}
		seen[key] = struct{}{}
		entries = append(entries, authoring.PriceEntry(quote.Date, quote.Base, quote.Rate, quote.Quote))
	}
	return authoring.SerializeEntries(entries)
}

func webFirstOperatingCurrency(ev ledger.Evaluation) string {
	raw := strings.TrimSpace(ev.Options["operating_currency"])
	if raw == "" {
		return ""
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	if len(parts) == 0 {
		return ""
	}
	return strings.TrimSpace(parts[0])
}
