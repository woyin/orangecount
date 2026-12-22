// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"orangecount/internal/authoring"
	"orangecount/internal/pricesource"
	"orangecount/internal/snapshot"
	"orangecount/internal/source"
)

type pricePreview struct {
	Quote      pricesource.Quote
	Entry      authoring.Entry
	Directive  string
	Target     string
	SnapshotID string
}

// pricePreviewTTL bounds how long a preview may wait before being committed.
const pricePreviewTTL = defaultPreviewTTL

// maxPricePreviews caps the number of price previews retained simultaneously.
const maxPricePreviews = maxPreviews

type pricePreviewStore struct {
	store *previewStore[pricePreview]
}

func newPricePreviewStore() *pricePreviewStore {
	return &pricePreviewStore{store: newPreviewStore[pricePreview]()}
}

// Store stages a price preview and returns its single-use identifier. Expired
// entries drop on write and, at capacity, the oldest entry is evicted. Random
// tokens keep identical concurrent previews from overwriting one another and
// keep the staged quote bound to an unguessable identifier.
func (s *pricePreviewStore) Store(preview pricePreview) string {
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

// Take consumes a single-use preview identifier so a replayed commit cannot
// publish the same staged price twice.
func (s *pricePreviewStore) Take(id string) (pricePreview, bool) {
	if s == nil {
		return pricePreview{}, false
	}
	return s.store.Take(id)
}

func (s *pricePreviewStore) len() int {
	if s == nil {
		return 0
	}
	return s.store.len()
}

type priceRequest struct {
	pricesource.Spec
	Target           string `json:"target,omitempty"`
	ExpectedSnapshot string `json:"expected_snapshot_id,omitempty"`
	SnapshotID       string `json:"snapshot_id,omitempty"`
}

func (r priceRequest) expectedSnapshotID() string {
	if value := strings.TrimSpace(r.ExpectedSnapshot); value != "" {
		return value
	}
	return strings.TrimSpace(r.SnapshotID)
}

type pricePreviewResponse struct {
	Valid      bool                         `json:"valid"`
	PreviewID  string                       `json:"preview_id"`
	Token      string                       `json:"token"`
	SnapshotID string                       `json:"snapshot_id"`
	Target     string                       `json:"target"`
	Quote      pricesource.Quote            `json:"quote"`
	Cache      pricesource.CacheDiagnostics `json:"cache"`
	Entry      authoring.Entry              `json:"entry"`
	Directive  string                       `json:"directive"`
}

func (s *Server) handlePrices(w http.ResponseWriter, r *http.Request) {
	suffix := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/prices"), "/")
	if r.Method == http.MethodGet && suffix == "" {
		response := struct {
			Sources    []string `json:"sources"`
			SnapshotID string   `json:"snapshot_id,omitempty"`
		}{Sources: []string{"manual", "fixed", "csv", "ecb", "eastmoney", "sge", "tencent", "yahoo"}}
		if current := s.store.Current(); current != nil {
			response.SnapshotID = current.ID
		}
		writeJSON(w, response)
		return
	}
	if suffix == "status" {
		current := s.store.Current()
		if current == nil || current.Graph() == nil {
			writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
			return
		}
		s.handlePriceStatus(w, r, current)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.NotFound(w, r)
		return
	}
	switch suffix {
	case "fetch":
		s.handlePriceFetch(w, r)
	case "preview":
		current := s.store.Current()
		if current == nil || current.Graph() == nil {
			writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
			return
		}
		s.handlePricePreview(w, r, current)
	case "commit":
		current := s.store.Current()
		if current == nil || current.Graph() == nil {
			writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
			return
		}
		s.handlePriceCommit(w, r, current)
	case "batch-preview":
		current := s.store.Current()
		if current == nil || current.Graph() == nil {
			writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
			return
		}
		s.handlePriceBatchPreview(w, r, current)
	case "batch-commit":
		current := s.store.Current()
		if current == nil || current.Graph() == nil {
			writeAPIError(w, http.StatusServiceUnavailable, "no valid snapshot")
			return
		}
		s.handlePriceBatchCommit(w, r, current)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handlePriceFetch(w http.ResponseWriter, r *http.Request) {
	if !requireSameOrigin(w, r) {
		return
	}
	var request priceRequest
	if err := decodeJSONBody(w, r, &request, 4<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateWebPriceSpec(request.Spec); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	quote, cacheDiagnostics, err := pricesource.FetchCachedWithDiagnostics(r.Context(), request.Spec, s.priceCache)
	if err != nil {
		writePriceSourceError(w, err)
		return
	}
	writeJSON(w, struct {
		Quote pricesource.Quote            `json:"quote"`
		Cache pricesource.CacheDiagnostics `json:"cache"`
	}{Quote: quote, Cache: cacheDiagnostics})
}

func (s *Server) handlePricePreview(w http.ResponseWriter, r *http.Request, current *snapshot.Snapshot) {
	if !requireSameOrigin(w, r) {
		return
	}
	var request priceRequest
	if err := decodeJSONBody(w, r, &request, 4<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if expected := request.expectedSnapshotID(); expected != "" && expected != current.ID {
		writeAPIError(w, http.StatusConflict, "ledger changed; reload before previewing")
		return
	}
	if err := validateWebPriceSpec(request.Spec); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Resolve the target before touching an upstream source so an invalid or
	// out-of-graph target fails fast instead of spending a network request.
	target, err := resolvePriceTarget(current.Graph(), request.Target)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	quote, cacheDiagnostics, err := pricesource.FetchCachedWithDiagnostics(r.Context(), request.Spec, s.priceCache)
	if err != nil {
		writePriceSourceError(w, err)
		return
	}
	entry := authoring.PriceEntry(quote.Date, quote.Base, quote.Rate, quote.Quote)
	directive, err := authoring.SerializeEntries([]authoring.Entry{entry})
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	previewID := s.pricePreviews.Store(pricePreview{
		Quote: quote, Entry: entry, Directive: directive, Target: target, SnapshotID: current.ID,
	})
	if previewID == "" {
		writeAPIError(w, http.StatusInternalServerError, "failed to allocate price preview token")
		return
	}
	writeJSON(w, pricePreviewResponse{
		Valid: true, PreviewID: previewID, Token: previewID, SnapshotID: current.ID,
		Target: target, Quote: quote, Cache: cacheDiagnostics, Entry: entry, Directive: directive,
	})
}

func (s *Server) handlePriceCommit(w http.ResponseWriter, r *http.Request, current *snapshot.Snapshot) {
	if !requireSameOrigin(w, r) {
		return
	}
	var request struct {
		PreviewID        string `json:"preview_id"`
		Token            string `json:"token"`
		ExpectedSnapshot string `json:"expected_snapshot_id"`
		SnapshotID       string `json:"snapshot_id"`
	}
	if err := decodeJSONBody(w, r, &request, 64<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	previewID := strings.TrimSpace(request.PreviewID)
	if previewID == "" {
		previewID = strings.TrimSpace(request.Token)
	}
	preview, ok := s.pricePreviews.Take(previewID)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "price preview not found, expired, or already committed")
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
	serialized := preview.Directive
	if serialized == "" {
		var serializeErr error
		serialized, serializeErr = authoring.SerializeEntries([]authoring.Entry{preview.Entry})
		if serializeErr != nil {
			writeAPIError(w, http.StatusBadRequest, serializeErr.Error())
			return
		}
	}
	change, err := authoring.Append(display, serialized)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := s.authoring.Publish(current.ID, change)
	if err != nil {
		writeJSONStatus(w, authoringStatus(err), struct {
			Published   bool                 `json:"published"`
			Backup      string               `json:"backup,omitempty"`
			Diagnostics []diagnosticResponse `json:"diagnostics"`
		}{Backup: result.Backup, Diagnostics: diagnosticsPayload(result.Build.Diagnostics, current.Graph())})
		return
	}
	writeJSON(w, struct {
		Published  bool              `json:"published"`
		SnapshotID string            `json:"snapshot_id"`
		Backup     string            `json:"backup"`
		Target     string            `json:"target"`
		Directive  string            `json:"directive"`
		Quote      pricesource.Quote `json:"quote"`
		Entry      authoring.Entry   `json:"entry"`
	}{Published: true, SnapshotID: result.Build.Snapshot.ID, Backup: result.Backup, Target: display, Directive: serialized, Quote: preview.Quote, Entry: preview.Entry})
}

func resolvePriceTarget(graph *source.Graph, requested string) (string, error) {
	if graph == nil {
		return "", fmt.Errorf("no source graph")
	}
	target := strings.TrimSpace(requested)
	if target == "" {
		target = graph.DisplayPath(graph.Entry)
	}
	_, display, ok := graphFile(graph, target)
	if !ok {
		return "", fmt.Errorf("target file %q is not in the ledger include graph", target)
	}
	return display, nil
}

func validateWebPriceSpec(spec pricesource.Spec) error {
	if strings.TrimSpace(spec.Endpoint) != "" {
		return fmt.Errorf("custom price source endpoints are disabled in Web API")
	}
	return nil
}

// writePriceSourceError maps provider failures onto Web API statuses. Upstream
// rate limiting stays 429 so callers can back off; other upstream HTTP
// failures and malformed provider responses become 502 instead of leaking
// upstream semantics or misclassifying provider parse errors as bad requests.
// Anything unclassified here is still a provider-side failure (transport,
// decode, or read error), so the default is 502 rather than 500.
func writePriceSourceError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	var upstreamHTTP *pricesource.UpstreamHTTPError
	switch {
	case errors.As(err, &upstreamHTTP):
		if upstreamHTTP.Code == http.StatusTooManyRequests {
			status = http.StatusTooManyRequests
		}
	case errors.Is(err, pricesource.ErrUpstreamResponse):
		status = http.StatusBadGateway
	case errors.Is(err, pricesource.ErrNoQuote), errors.Is(err, pricesource.ErrSourceNotFound):
		status = http.StatusNotFound
	case errors.Is(err, pricesource.ErrInvalidSource),
		errors.Is(err, pricesource.ErrInvalidRequest),
		errors.Is(err, pricesource.ErrInvalidQuote),
		errors.Is(err, pricesource.ErrInvalidDecimal),
		errors.Is(err, pricesource.ErrInvalidRate):
		status = http.StatusBadRequest
	}
	writeAPIError(w, status, err.Error())
}
