// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// legacyQuoteCacheSourceID reproduces the source-identity hash used by cache
// files written before the diagnostics work, using only the standard library
// so it stays frozen even if cacheSourceID changes. An upgrade must keep
// serving these entries, otherwise an existing on-disk cache is silently
// invalidated and its entries linger as unreachable dead weight.
func legacyQuoteCacheSourceID(kind, name, symbol, product, endpoint string) string {
	data, _ := json.Marshal([]string{strings.ToLower(strings.TrimSpace(kind)), name, symbol, product, endpoint})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func legacyQuoteCacheKey(sourceID, base, quote, date string) string {
	return strings.Join([]string{sourceID, base, quote, date}, "\x00")
}

// TestQuoteCacheServesLegacyOnDiskEntries freezes the persisted cache key
// derivation. A cache file written by an earlier release must still produce a
// hit, so changing the identity hash requires a quoteCacheVersion bump.
func TestQuoteCacheServesLegacyOnDiskEntries(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/csv")
		if strings.Contains(r.URL.Path, "USD") {
			_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,7.2000\n"))
			return
		}
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.JPY.EUR.SP00.A,D,JPY,EUR,2026-12-18,162.0000\n"))
	}))
	defer server.Close()

	dir := t.TempDir()
	now := time.Now().UTC()
	entry := quoteCacheEntry{
		Key:       legacyQuoteCacheKey(legacyQuoteCacheSourceID("ecb", "ecb", "", "", server.URL), "USD", "JPY", "2026-12-18"),
		Source:    "ecb",
		Quote:     Quote{Base: "USD", Quote: "JPY", Date: "2026-12-18", Rate: "22.5"},
		StoredAt:  now,
		ExpiresAt: now.Add(time.Hour),
	}
	data, err := json.Marshal(quoteCacheFile{Version: quoteCacheVersion, Entries: []quoteCacheEntry{entry}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "quotes.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	cache, err := NewQuoteCache(dir, QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	quote, err := FetchCached(context.Background(), Spec{Kind: "ecb", Endpoint: server.URL, Base: "USD", Quote: "JPY", Date: "2026-12-18"}, cache)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "22.5" {
		t.Fatalf("legacy cache entry not served: quote=%+v", quote)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("upstream called %d times for a legacy cached entry; the on-disk key format changed without a version bump", got)
	}
}

// TestQuoteJSONContractIsStable freezes the wire shape of a resolved quote.
// Cache diagnostics are additive to the surrounding response and must never
// change the quote object itself, which existing CLI and Web clients parse.
func TestQuoteJSONContractIsStable(t *testing.T) {
	data, err := json.Marshal(Quote{Base: "USD", Quote: "JPY", Date: "2026-12-18", Rate: "22.5"})
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"base":"USD","quote":"JPY","date":"2026-12-18","rate":"22.5"}`
	if string(data) != want {
		t.Fatalf("quote JSON=%s want=%s", data, want)
	}
}
