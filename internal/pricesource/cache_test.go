// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func cacheQuote(rate string) Quote {
	return Quote{Base: "USD", Quote: "JPY", Date: "2026-12-18", Rate: rate}
}

func TestPriceCacheRefresh(t *testing.T) {
	dir := t.TempDir()
	a, _ := NewQuoteCache(dir, QuoteCacheOptions{})
	b, _ := NewQuoteCache(dir, QuoteCacheOptions{})
	a.Get("key")
	if err := b.Put("key", "ecb", cacheQuote("22.5")); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.Get("key"); !ok {
		t.Fatal("long-lived cache missed external write")
	}
}

func TestQuoteCachePersistsAcrossInstances(t *testing.T) {
	dir := t.TempDir()
	first, err := NewQuoteCache(dir, QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Put("key", "ecb", cacheQuote("22.5")); err != nil {
		t.Fatal(err)
	}
	second, err := NewQuoteCache(dir, QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	quote, ok := second.Get("key")
	if !ok || quote != cacheQuote("22.5") {
		t.Fatalf("reloaded quote=%+v ok=%v", quote, ok)
	}
	data, err := os.ReadFile(filepath.Join(dir, "quotes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(data) {
		t.Fatalf("cache file is not valid JSON: %s", data)
	}
	leftovers, err := filepath.Glob(filepath.Join(dir, ".quotes-*.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(leftovers) != 0 {
		t.Fatalf("atomic write left temp files: %v", leftovers)
	}
}

func TestQuoteCacheExpiresAfterTTL(t *testing.T) {
	cache, err := NewQuoteCache(t.TempDir(), QuoteCacheOptions{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cache.now = func() time.Time { return clock }
	if err := cache.Put("key", "ecb", cacheQuote("22.5")); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.Get("key"); !ok {
		t.Fatal("quote missing while fresh")
	}
	clock = clock.Add(2 * time.Hour)
	if _, ok := cache.Get("key"); ok {
		t.Fatal("expired quote still served")
	}
}

func TestQuoteCacheHonorsCapacity(t *testing.T) {
	cache, err := NewQuoteCache(t.TempDir(), QuoteCacheOptions{Capacity: 2})
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cache.now = func() time.Time { return clock }
	for index, key := range []string{"a", "b", "c"} {
		clock = clock.Add(time.Minute)
		rate := "2" + string(rune('0'+index))
		if err := cache.Put(key, "ecb", cacheQuote(rate)); err != nil {
			t.Fatal(err)
		}
	}
	cache.mu.Lock()
	size := len(cache.entries)
	cache.mu.Unlock()
	if size > 2 {
		t.Fatalf("cache size=%d, want <= 2", size)
	}
	if _, ok := cache.Get("a"); ok {
		t.Fatal("oldest entry was not evicted")
	}
	if _, ok := cache.Get("c"); !ok {
		t.Fatal("newest entry missing")
	}
}

func TestQuoteCacheIsolatesKeys(t *testing.T) {
	cache, err := NewQuoteCache(t.TempDir(), QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	request := Request{Base: "USD", Quote: "JPY", Date: "2026-12-18"}
	sourceA := "ecb|ecb"
	sourceB := "eastmoney|eastmoney"
	if err := cache.Put(cacheKey(sourceA, request), "ecb", cacheQuote("22.5")); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.Get(cacheKey(sourceB, request)); ok {
		t.Fatal("different source served the same entry")
	}
	otherDate := request
	otherDate.Date = "2026-12-17"
	if _, ok := cache.Get(cacheKey(sourceA, otherDate)); ok {
		t.Fatal("different request date served the same entry")
	}
	if _, ok := cache.Get(cacheKey(sourceA, request)); !ok {
		t.Fatal("matching entry missing")
	}
}

func TestQuoteCacheTreatsCorruptFileAsEmpty(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "quotes.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	cache, err := NewQuoteCache(dir, QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.Get("key"); ok {
		t.Fatal("corrupt cache served an entry")
	}
	if err := cache.Put("key", "ecb", cacheQuote("22.5")); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewQuoteCache(dir, QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.Get("key"); !ok {
		t.Fatal("cache was not replaced after corruption")
	}
}

func TestQuoteCacheIsConcurrencySafe(t *testing.T) {
	cache, err := NewQuoteCache(t.TempDir(), QuoteCacheOptions{Capacity: 8})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for worker := 0; worker < 32; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			key := "key-" + string(rune('a'+worker%8))
			_ = cache.Put(key, "ecb", cacheQuote("22.5"))
			if quote, ok := cache.Get(key); ok && quote != cacheQuote("22.5") {
				t.Errorf("worker %d got quote %+v", worker, quote)
			}
		}(worker)
	}
	wg.Wait()
	cache.mu.Lock()
	size := len(cache.entries)
	cache.mu.Unlock()
	if size > cache.capacity {
		t.Fatalf("cache size=%d, want <= %d", size, cache.capacity)
	}
}

func TestQuoteCacheReclaimsStaleLock(t *testing.T) {
	dir := t.TempDir()
	cache, err := NewQuoteCache(dir, QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// A crashed writer leaves its lock directory behind.
	lock := filepath.Join(dir, "quotes.json.lock")
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-2 * quoteCacheLockStaleAfter)
	if err := os.Chtimes(lock, stale, stale); err != nil {
		t.Fatal(err)
	}
	if err := cache.Put("key", "ecb", cacheQuote("22.5")); err != nil {
		t.Fatalf("Put with stale lock: %v", err)
	}
	if _, ok := cache.Get("key"); !ok {
		t.Fatal("entry was not written after reclaiming the stale lock")
	}
	if _, err := os.Stat(lock); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lock was not released: %v", err)
	}
}

func TestQuoteCacheRespectsFreshLock(t *testing.T) {
	dir := t.TempDir()
	cache, err := NewQuoteCache(dir, QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(dir, "quotes.json.lock")
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	cache.SetLockRetryForTest(2, time.Millisecond)
	// A fresh lock is a live holder, not a crash: Put must fail rather than
	// steal it and race the holder's write.
	if err := cache.Put("key", "ecb", cacheQuote("22.5")); err == nil {
		t.Fatal("a fresh lock must not be reclaimed")
	}
	if _, err := os.Stat(filepath.Join(dir, "quotes.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cache was written while a live lock was held: %v", err)
	}
}

func TestFetchCachedServesOnlineQuotesFromDisk(t *testing.T) {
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
	cache, err := NewQuoteCache(t.TempDir(), QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{Kind: "ecb", Endpoint: server.URL, Base: "USD", Quote: "JPY", Date: "2026-12-18"}
	for run := 0; run < 2; run++ {
		quote, err := FetchCached(context.Background(), spec, cache)
		if err != nil {
			t.Fatal(err)
		}
		if quote.Rate != "22.5" {
			t.Fatalf("run %d quote=%+v", run, quote)
		}
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("upstream requests=%d, want 2 (first run only)", got)
	}
}

func TestFetchCachedBypassesCacheForOfflineSources(t *testing.T) {
	dir := t.TempDir()
	cache, err := NewQuoteCache(dir, QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{Kind: "fixed", Base: "EUR", Quote: "USD", Date: "2026-08-06", Rate: "1.10"}
	quote, err := FetchCached(context.Background(), spec, cache)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "1.10" {
		t.Fatalf("quote=%+v", quote)
	}
	if _, err := os.Stat(filepath.Join(dir, "quotes.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("offline source wrote a cache file: %v", err)
	}
}

func TestDefaultCacheDirUsesUserCacheDirectory(t *testing.T) {
	dir := DefaultCacheDir()
	if dir == "" {
		t.Skip("operating system does not report a user cache directory")
	}
	if !strings.HasSuffix(filepath.ToSlash(dir), "orangecount/prices") {
		t.Fatalf("DefaultCacheDir()=%q", dir)
	}
}

func TestNewQuoteCacheRejectsInvalidOptions(t *testing.T) {
	if _, err := NewQuoteCache("  ", QuoteCacheOptions{}); !errors.Is(err, ErrInvalidCache) {
		t.Fatalf("blank dir err=%v", err)
	}
	if _, err := NewQuoteCache(t.TempDir(), QuoteCacheOptions{TTL: -time.Second}); !errors.Is(err, ErrInvalidCache) {
		t.Fatalf("negative TTL err=%v", err)
	}
	if _, err := NewQuoteCache(t.TempDir(), QuoteCacheOptions{Capacity: -1}); !errors.Is(err, ErrInvalidCache) {
		t.Fatalf("negative capacity err=%v", err)
	}
}

func diagnosticsECBServer(t *testing.T, usdRate string, requests *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests != nil {
			requests.Add(1)
		}
		w.Header().Set("Content-Type", "text/csv")
		if strings.Contains(r.URL.Path, "USD") {
			_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-12-18," + usdRate + "\n"))
			return
		}
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.JPY.EUR.SP00.A,D,JPY,EUR,2026-12-18,162.0000\n"))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestQuoteJSONIsUnchanged(t *testing.T) {
	data, err := json.Marshal(cacheQuote("22.5"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"base":"USD","quote":"JPY","date":"2026-12-18","rate":"22.5"}`
	if string(data) != want {
		t.Fatalf("quote JSON=%s want=%s", data, want)
	}
}

func TestFetchCachedWithDiagnosticsReportsOutcomes(t *testing.T) {
	var requests atomic.Int32
	server := diagnosticsECBServer(t, "7.2000", &requests)
	cache, err := NewQuoteCache(t.TempDir(), QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{Kind: "ecb", Endpoint: server.URL, Base: "USD", Quote: "JPY", Date: "2026-12-18"}

	quote, diagnostics, err := FetchCachedWithDiagnostics(context.Background(), spec, cache)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "22.5" {
		t.Fatalf("quote=%+v", quote)
	}
	if diagnostics.Status != CacheStatusMiss || diagnostics.Hit || diagnostics.Stored != true ||
		diagnostics.StoreFailed || diagnostics.Source != "ecb" || diagnostics.Kind != "ecb" ||
		diagnostics.Reason != "not_cached" || diagnostics.CachedAt != nil || diagnostics.ExpiresAt != nil {
		t.Fatalf("miss diagnostics=%+v", diagnostics)
	}
	stats := cache.Stats()
	if stats.Hits != 0 || stats.Misses != 1 || stats.Stores != 1 || stats.StoreFailures != 0 || stats.Entries != 1 {
		t.Fatalf("stats after miss=%+v", stats)
	}

	quote, diagnostics, err = FetchCachedWithDiagnostics(context.Background(), spec, cache)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "22.5" {
		t.Fatalf("quote=%+v", quote)
	}
	if diagnostics.Status != CacheStatusHit || !diagnostics.Hit || diagnostics.Stored ||
		diagnostics.StoreFailed || diagnostics.Source != "ecb" || diagnostics.Kind != "ecb" ||
		diagnostics.Reason != "" || diagnostics.CachedAt == nil || diagnostics.ExpiresAt == nil {
		t.Fatalf("hit diagnostics=%+v", diagnostics)
	}
	stats = cache.Stats()
	if stats.Hits != 1 || stats.Misses != 1 || stats.Stores != 1 || stats.StoreFailures != 0 || stats.Entries != 1 {
		t.Fatalf("stats after hit=%+v", stats)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("upstream requests=%d, want 2", got)
	}

	fixed := Spec{Kind: "fixed", Base: "EUR", Quote: "USD", Date: "2026-08-06", Rate: "1.10"}
	quote, diagnostics, err = FetchCachedWithDiagnostics(context.Background(), fixed, cache)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "1.10" {
		t.Fatalf("quote=%+v", quote)
	}
	if diagnostics.Status != CacheStatusBypass || diagnostics.Hit || diagnostics.Stored ||
		diagnostics.Reason != "offline_source" || diagnostics.Source != "fixed" || diagnostics.Kind != "fixed" {
		t.Fatalf("offline diagnostics=%+v", diagnostics)
	}

	quote, diagnostics, err = FetchCachedWithDiagnostics(context.Background(), spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "22.5" {
		t.Fatalf("quote=%+v", quote)
	}
	if diagnostics.Status != CacheStatusBypass || diagnostics.Hit || diagnostics.Stored ||
		diagnostics.Reason != "cache_disabled" || diagnostics.Source != "ecb" || diagnostics.Kind != "ecb" {
		t.Fatalf("disabled diagnostics=%+v", diagnostics)
	}
}

func TestFetchCachedWithDiagnosticsPersistsAcrossInstances(t *testing.T) {
	var requests atomic.Int32
	server := diagnosticsECBServer(t, "7.2000", &requests)
	dir := t.TempDir()
	first, err := NewQuoteCache(dir, QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{Kind: "ecb", Endpoint: server.URL, Base: "USD", Quote: "JPY", Date: "2026-12-18"}
	if _, diagnostics, err := FetchCachedWithDiagnostics(context.Background(), spec, first); err != nil || diagnostics.Status != CacheStatusMiss || !diagnostics.Stored {
		t.Fatalf("first diagnostics=%+v err=%v", diagnostics, err)
	}

	second, err := NewQuoteCache(dir, QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	quote, diagnostics, err := FetchCachedWithDiagnostics(context.Background(), spec, second)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "22.5" {
		t.Fatalf("quote=%+v", quote)
	}
	if diagnostics.Status != CacheStatusHit || !diagnostics.Hit || diagnostics.Source != "ecb" || diagnostics.CachedAt == nil {
		t.Fatalf("persisted hit diagnostics=%+v", diagnostics)
	}
	stats := second.Stats()
	if stats.Hits != 1 || stats.Misses != 0 || stats.Stores != 0 || stats.Entries != 1 {
		t.Fatalf("stats=%+v", stats)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("upstream requests=%d, want 2", got)
	}
}

func TestFetchCachedWithDiagnosticsIsolatesSourceIdentity(t *testing.T) {
	var requestsA, requestsB atomic.Int32
	serverA := diagnosticsECBServer(t, "7.2000", &requestsA)
	serverB := diagnosticsECBServer(t, "8.0000", &requestsB)
	cache, err := NewQuoteCache(t.TempDir(), QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	specA := Spec{Kind: "ecb", Endpoint: serverA.URL, Base: "USD", Quote: "JPY", Date: "2026-12-18"}
	specB := specA
	specB.Endpoint = serverB.URL

	check := func(spec Spec, wantStatus CacheStatus, wantRate string) {
		t.Helper()
		quote, diagnostics, err := FetchCachedWithDiagnostics(context.Background(), spec, cache)
		if err != nil {
			t.Fatal(err)
		}
		if quote.Rate != wantRate {
			t.Fatalf("endpoint=%s quote=%+v wantRate=%s", spec.Endpoint, quote, wantRate)
		}
		if diagnostics.Status != wantStatus {
			t.Fatalf("endpoint=%s diagnostics=%+v wantStatus=%s", spec.Endpoint, diagnostics, wantStatus)
		}
	}
	check(specA, CacheStatusMiss, "22.5")
	check(specA, CacheStatusHit, "22.5")
	check(specB, CacheStatusMiss, "20.25")
	check(specA, CacheStatusHit, "22.5")
	check(specB, CacheStatusHit, "20.25")

	named := specA
	named.Name = "custom-feed"
	check(named, CacheStatusMiss, "22.5")
	check(named, CacheStatusHit, "22.5")

	stats := cache.Stats()
	if stats.Hits != 4 || stats.Misses != 3 || stats.Stores != 3 || stats.StoreFailures != 0 || stats.Entries != 3 {
		t.Fatalf("stats=%+v", stats)
	}
	if got := requestsA.Load(); got != 4 {
		t.Fatalf("server A requests=%d, want 4", got)
	}
	if got := requestsB.Load(); got != 2 {
		t.Fatalf("server B requests=%d, want 2", got)
	}
}

func TestQuoteCacheStatsCountLookupsAndExpiry(t *testing.T) {
	cache, err := NewQuoteCache(t.TempDir(), QuoteCacheOptions{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cache.now = func() time.Time { return clock }
	if err := cache.Put("key", "ecb", cacheQuote("22.5")); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.Get("key"); !ok {
		t.Fatal("fresh key missing")
	}
	if _, ok := cache.Get("missing"); ok {
		t.Fatal("unknown key hit")
	}
	clock = clock.Add(2 * time.Hour)
	if _, ok := cache.Get("key"); ok {
		t.Fatal("expired key hit")
	}
	if err := cache.Put("bad", "ecb", Quote{Base: "USD"}); err == nil {
		t.Fatal("invalid quote store succeeded")
	}
	stats := cache.Stats()
	if stats.Hits != 1 || stats.Misses != 2 || stats.Stores != 1 || stats.StoreFailures != 1 || stats.Entries != 0 {
		t.Fatalf("stats=%+v", stats)
	}
	var nilCache *QuoteCache
	if stats := nilCache.Stats(); stats != (QuoteCacheStats{}) {
		t.Fatalf("nil stats=%+v", stats)
	}
	if _, ok := nilCache.Get("key"); ok {
		t.Fatal("nil cache hit")
	}
}

func TestFetchCachedWithDiagnosticsReportsCacheReadError(t *testing.T) {
	var requests atomic.Int32
	server := diagnosticsECBServer(t, "7.2000", &requests)
	dir := t.TempDir()
	path := filepath.Join(dir, "quotes.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	cache, err := NewQuoteCache(dir, QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{Kind: "ecb", Endpoint: server.URL, Base: "USD", Quote: "JPY", Date: "2026-12-18"}
	quote, diagnostics, err := FetchCachedWithDiagnostics(context.Background(), spec, cache)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "22.5" {
		t.Fatalf("quote=%+v", quote)
	}
	if diagnostics.Status != CacheStatusMiss || diagnostics.Reason != "cache_error" || diagnostics.Hit || !diagnostics.Stored {
		t.Fatalf("diagnostics=%+v", diagnostics)
	}
	stats := cache.Stats()
	if stats.Hits != 0 || stats.Misses != 1 || stats.Stores != 1 || stats.StoreFailures != 0 || stats.Entries != 1 {
		t.Fatalf("stats=%+v", stats)
	}
	data, err := os.ReadFile(path)
	if err != nil || !json.Valid(data) {
		t.Fatalf("cache was not replaced: %q err=%v", data, err)
	}
	if _, diagnostics, err := FetchCachedWithDiagnostics(context.Background(), spec, cache); err != nil || diagnostics.Status != CacheStatusHit {
		t.Fatalf("second diagnostics=%+v err=%v", diagnostics, err)
	}
}

func TestFetchCachedWithDiagnosticsReportsStoreFailure(t *testing.T) {
	var requests atomic.Int32
	server := diagnosticsECBServer(t, "7.2000", &requests)
	dir := t.TempDir()
	cache, err := NewQuoteCache(dir, QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(dir, "quotes.json.lock")
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	cache.SetLockRetryForTest(2, time.Millisecond)
	spec := Spec{Kind: "ecb", Endpoint: server.URL, Base: "USD", Quote: "JPY", Date: "2026-12-18"}
	quote, diagnostics, err := FetchCachedWithDiagnostics(context.Background(), spec, cache)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "22.5" {
		t.Fatalf("quote=%+v", quote)
	}
	if diagnostics.Status != CacheStatusMiss || diagnostics.Hit || diagnostics.Stored || !diagnostics.StoreFailed {
		t.Fatalf("diagnostics=%+v", diagnostics)
	}
	source, request, err := spec.Source()
	if err != nil {
		t.Fatal(err)
	}
	key := cacheKey(cacheSourceID(spec, source), request)
	cache.mu.Lock()
	_, present := cache.entries[key]
	cache.mu.Unlock()
	if present {
		t.Fatal("failed store remained readable in memory")
	}
	stats := cache.Stats()
	if stats.Hits != 0 || stats.Misses != 1 || stats.Stores != 0 || stats.StoreFailures != 1 || stats.Entries != 0 {
		t.Fatalf("stats=%+v", stats)
	}
	if _, err := os.Stat(filepath.Join(dir, "quotes.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed store wrote cache file: %v", err)
	}
}

func TestFetchCachedWithDiagnosticsReturnsUpstreamError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	dir := t.TempDir()
	cache, err := NewQuoteCache(dir, QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{Kind: "ecb", Endpoint: server.URL, Base: "USD", Quote: "JPY", Date: "2026-12-18"}
	quote, diagnostics, err := FetchCachedWithDiagnostics(context.Background(), spec, cache)
	if err == nil {
		t.Fatal("upstream failure returned no error")
	}
	if quote != (Quote{}) {
		t.Fatalf("quote=%+v", quote)
	}
	if diagnostics.Status != CacheStatusMiss || diagnostics.Hit || diagnostics.Stored || diagnostics.StoreFailed || diagnostics.Source != "ecb" {
		t.Fatalf("diagnostics=%+v", diagnostics)
	}
	stats := cache.Stats()
	if stats.Hits != 0 || stats.Misses != 1 || stats.Stores != 0 || stats.Entries != 0 {
		t.Fatalf("stats=%+v", stats)
	}
	if _, err := os.Stat(filepath.Join(dir, "quotes.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("upstream failure wrote cache file: %v", err)
	}
}
