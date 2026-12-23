// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrInvalidCache reports a malformed cache configuration or cache file.
var ErrInvalidCache = errors.New("invalid price cache")

// CacheStatus classifies how one quote lookup interacted with the persistent
// cache.
type CacheStatus string

const (
	// CacheStatusHit means an unexpired compatible cached quote was served.
	CacheStatusHit CacheStatus = "hit"
	// CacheStatusMiss means the cache was consulted but no usable quote was
	// found, so the upstream source produced a fresh quote.
	CacheStatusMiss CacheStatus = "miss"
	// CacheStatusBypass means the cache was not consulted at all, either
	// because caching is disabled or because the source is offline.
	CacheStatusBypass CacheStatus = "bypass"
)

// CacheDiagnostics describes how FetchCachedWithDiagnostics resolved a quote.
// It is additive observability metadata: Quote itself and the JSON produced
// for a Quote are unchanged.
type CacheDiagnostics struct {
	Status      CacheStatus `json:"status"`
	Hit         bool        `json:"hit"`
	Source      string      `json:"source,omitempty"`
	Kind        string      `json:"kind,omitempty"`
	Reason      string      `json:"reason,omitempty"`
	Stored      bool        `json:"stored,omitempty"`
	StoreFailed bool        `json:"store_failed,omitempty"`
	CachedAt    *time.Time  `json:"cached_at,omitempty"`
	ExpiresAt   *time.Time  `json:"expires_at,omitempty"`
}

// QuoteCacheStats is a snapshot of one QuoteCache instance's counters. Hits
// and misses count lookups through Get and FetchCachedWithDiagnostics; stores
// and store failures count Put attempts.
type QuoteCacheStats struct {
	Hits          uint64 `json:"hits"`
	Misses        uint64 `json:"misses"`
	Stores        uint64 `json:"stores"`
	StoreFailures uint64 `json:"store_failures"`
	Entries       int    `json:"entries"`
}

const (
	defaultQuoteCacheTTL      = 6 * time.Hour
	defaultQuoteCacheCapacity = 1024
	defaultQuoteCacheFileName = "quotes.json"
	quoteCacheVersion         = 1

	// A cache lock directory older than quoteCacheLockStaleAfter is treated as
	// abandoned by a crashed writer and reclaimed, so a single crash cannot
	// disable cache writes permanently. Writes are short, so a live holder
	// never reaches this age.
	quoteCacheLockStaleAfter = 30 * time.Second
	quoteCacheLockAttempts   = 50
	quoteCacheLockWait       = 10 * time.Millisecond
)

// onlineKinds are the source kinds that fetch live quotes over the network.
// They are the only kinds the persistent cache stores, and the CLI uses the
// same set to require an explicit --expected-directive on apply.
var onlineKinds = map[string]bool{
	"ecb":       true,
	"cfets":     true,
	"eastmoney": true,
	"yahoo":     true,
	"sge":       true,
	"tencent":   true,
}

// IsOnlineKind reports whether kind names a network-backed price source.
func IsOnlineKind(kind string) bool {
	return onlineKinds[strings.ToLower(strings.TrimSpace(kind))]
}

// DefaultCacheDir returns the per-user price cache directory
// (<user cache>/orangecount/prices). It returns "" when the operating system
// cannot report a cache directory, which callers treat as caching disabled.
func DefaultCacheDir() string {
	base, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(base) == "" {
		return ""
	}
	return filepath.Join(base, "orangecount", "prices")
}

// quoteCacheEntry is one persisted resolved quote. Key isolates both the
// source identity and the request, so two sources or two requests can never
// serve each other's quote.
type quoteCacheEntry struct {
	Key       string    `json:"key"`
	Source    string    `json:"source"`
	Quote     Quote     `json:"quote"`
	StoredAt  time.Time `json:"stored_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

type quoteCacheFile struct {
	Version int               `json:"version"`
	Entries []quoteCacheEntry `json:"entries"`
}

// QuoteCache is a persistent, bounded, TTL-limited JSON cache of resolved
// online price quotes. It lives entirely outside the ledger: reads and writes
// only touch the configured cache directory. Writes are atomic (temp file plus
// rename) and every method is safe for concurrent use within one process.
//
// A missing, empty, unreadable, or corrupt cache file is treated as an empty
// cache and replaced on the next successful write, so cache state can never
// block a price lookup.
type QuoteCache struct {
	path     string
	ttl      time.Duration
	capacity int

	now func() time.Time

	// Lock retry tuning defaults to the package constants; tests may shorten it.
	lockAttempts int
	lockWait     time.Duration

	mu            sync.Mutex
	entries       map[string]quoteCacheEntry
	hits          uint64
	misses        uint64
	stores        uint64
	storeFailures uint64
}

// QuoteCacheOptions configures a persistent quote cache. TTL and Capacity
// default to six hours and 1024 entries; FileName defaults to quotes.json.
type QuoteCacheOptions struct {
	TTL      time.Duration
	Capacity int
	FileName string
}

// NewQuoteCache creates a persistent cache rooted at dir. No file is written
// until the first successful Put.
func NewQuoteCache(dir string, options QuoteCacheOptions) (*QuoteCache, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, fmt.Errorf("%w: cache directory is required", ErrInvalidCache)
	}
	ttl := options.TTL
	if ttl == 0 {
		ttl = defaultQuoteCacheTTL
	}
	if ttl < 0 {
		return nil, fmt.Errorf("%w: TTL cannot be negative", ErrInvalidCache)
	}
	capacity := options.Capacity
	if capacity == 0 {
		capacity = defaultQuoteCacheCapacity
	}
	if capacity < 1 {
		return nil, fmt.Errorf("%w: capacity must be positive", ErrInvalidCache)
	}
	name := strings.TrimSpace(options.FileName)
	if name == "" {
		name = defaultQuoteCacheFileName
	}
	return &QuoteCache{
		path:         filepath.Join(dir, name),
		ttl:          ttl,
		capacity:     capacity,
		now:          time.Now,
		lockAttempts: quoteCacheLockAttempts,
		lockWait:     quoteCacheLockWait,
		entries:      make(map[string]quoteCacheEntry),
	}, nil
}

// SetLockRetryForTest shortens the lock retry budget for tests. Production
// callers never use it, so the default cross-process lock timeout is unchanged.
func (c *QuoteCache) SetLockRetryForTest(attempts int, wait time.Duration) {
	if c == nil {
		return
	}
	if attempts > 0 {
		c.lockAttempts = attempts
	}
	if wait >= 0 {
		c.lockWait = wait
	}
}

// Get returns the unexpired quote stored under key. Expired entries are
// dropped. Cache read failures are treated as misses.
func (c *QuoteCache) Get(key string) (Quote, bool) {
	entry, ok, _ := c.lookup(key)
	c.recordLookup(ok)
	return entry.Quote, ok
}

// lookup returns the stored entry without updating statistics so callers can
// validate compatibility before deciding whether the lookup was a hit.
func (c *QuoteCache) lookup(key string) (quoteCacheEntry, bool, error) {
	if c == nil {
		return quoteCacheEntry{}, false, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	loadErr := c.loadLocked()
	if loadErr != nil {
		return quoteCacheEntry{}, false, loadErr
	}
	entry, ok := c.entries[key]
	if !ok {
		return quoteCacheEntry{}, false, nil
	}
	if !c.now().Before(entry.ExpiresAt) {
		delete(c.entries, key)
		return quoteCacheEntry{}, false, nil
	}
	return entry, true, nil
}

func (c *QuoteCache) recordLookup(hit bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if hit {
		c.hits++
	} else {
		c.misses++
	}
	c.mu.Unlock()
}

// Stats returns a snapshot of this cache instance's counters and the number
// of live entries currently loaded from disk.
func (c *QuoteCache) Stats() QuoteCacheStats {
	if c == nil {
		return QuoteCacheStats{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.loadLocked()
	return QuoteCacheStats{
		Hits:          c.hits,
		Misses:        c.misses,
		Stores:        c.stores,
		StoreFailures: c.storeFailures,
		Entries:       len(c.entries),
	}
}

// Put stores quote under key and rewrites the cache file atomically. The quote
// must validate; an invalid quote is rejected without touching the file. A
// failed write rolls back the in-memory entry so a store failure is never
// served as a cache hit.
func (c *QuoteCache) Put(key, source string, quote Quote) error {
	if c == nil {
		return nil
	}
	if err := quote.Validate(); err != nil {
		c.mu.Lock()
		c.storeFailures++
		c.mu.Unlock()
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// Serialize the read-modify-rename across CLI and server processes.
	if err := os.MkdirAll(filepath.Dir(c.path), 0700); err != nil {
		c.storeFailures++
		return err
	}
	lock := c.path + ".lock"
	if err := acquireCacheLock(lock, c.lockAttempts, c.lockWait); err != nil {
		c.storeFailures++
		return err
	}
	defer os.Remove(lock)
	_ = c.loadLocked()
	now := c.now()
	c.pruneExpiredLocked(now)
	if _, exists := c.entries[key]; !exists {
		c.evictToCapacityLocked()
	}
	previous, existed := c.entries[key]
	c.entries[key] = quoteCacheEntry{
		Key:       key,
		Source:    source,
		Quote:     quote,
		StoredAt:  now,
		ExpiresAt: now.Add(c.ttl),
	}
	if err := c.persistLocked(now); err != nil {
		if existed {
			c.entries[key] = previous
		} else {
			delete(c.entries, key)
		}
		c.storeFailures++
		return err
	}
	c.stores++
	return nil
}

// acquireCacheLock creates the cross-process lock directory, waiting out a
// live concurrent holder. A lock directory whose modification time predates
// quoteCacheLockStaleAfter is treated as abandoned by a crashed process and is
// reclaimed, so a crash can never permanently disable cache writes.
func acquireCacheLock(lock string, attempts int, wait time.Duration) error {
	if attempts <= 0 {
		attempts = quoteCacheLockAttempts
	}
	if wait <= 0 {
		wait = quoteCacheLockWait
	}
	for attempt := 0; ; attempt++ {
		err := os.Mkdir(lock, 0700)
		if err == nil {
			return nil
		}
		if !os.IsExist(err) {
			return err
		}
		if info, statErr := os.Stat(lock); statErr == nil && time.Since(info.ModTime()) > quoteCacheLockStaleAfter {
			if removeErr := os.Remove(lock); removeErr == nil || os.IsNotExist(removeErr) {
				continue
			}
		}
		if attempt >= attempts {
			return err
		}
		time.Sleep(wait)
	}
}

// loadLocked reloads the cache file into c.entries. A missing or empty file
// is an empty cache with no error; unreadable, malformed, or unsupported-version
// files are treated as an empty cache and reported so diagnostics can explain
// the miss.
func (c *QuoteCache) loadLocked() error {
	clear(c.entries)
	data, err := os.ReadFile(c.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read price cache: %w", err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	var file quoteCacheFile
	if err := json.Unmarshal(data, &file); err != nil {
		return fmt.Errorf("%w: decode price cache: %v", ErrInvalidCache, err)
	}
	if file.Version != quoteCacheVersion {
		return fmt.Errorf("%w: unsupported price cache version %d", ErrInvalidCache, file.Version)
	}
	now := c.now()
	for _, entry := range file.Entries {
		if entry.Key == "" || !now.Before(entry.ExpiresAt) {
			continue
		}
		if err := entry.Quote.Validate(); err != nil {
			continue
		}
		c.entries[entry.Key] = entry
	}
	return nil
}

func (c *QuoteCache) pruneExpiredLocked(now time.Time) {
	for key, entry := range c.entries {
		if !now.Before(entry.ExpiresAt) {
			delete(c.entries, key)
		}
	}
}

func (c *QuoteCache) evictToCapacityLocked() {
	for len(c.entries) >= c.capacity {
		oldestKey := ""
		var oldest time.Time
		for key, entry := range c.entries {
			if oldestKey == "" || entry.StoredAt.Before(oldest) {
				oldestKey, oldest = key, entry.StoredAt
			}
		}
		if oldestKey == "" {
			return
		}
		delete(c.entries, oldestKey)
	}
}

func (c *QuoteCache) persistLocked(now time.Time) error {
	entries := make([]quoteCacheEntry, 0, len(c.entries))
	for _, entry := range c.entries {
		if !now.Before(entry.ExpiresAt) {
			continue
		}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].StoredAt.Equal(entries[j].StoredAt) {
			return entries[i].Key < entries[j].Key
		}
		return entries[i].StoredAt.Before(entries[j].StoredAt)
	})
	data, err := json.MarshalIndent(quoteCacheFile{Version: quoteCacheVersion, Entries: entries}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode price cache: %w", err)
	}
	return writeCacheFileAtomic(c.path, data)
}

// writeCacheFileAtomic writes data to a sibling temp file, fsyncs it, and
// renames it over path so a reader never observes a partial file.
func writeCacheFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create price cache directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".quotes-*.tmp")
	if err != nil {
		return fmt.Errorf("create price cache temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write price cache temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync price cache temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close price cache temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace price cache %s: %w", path, err)
	}
	return nil
}

// cacheKey isolates a request within one source identity.
func cacheKey(sourceID string, request Request) string {
	return strings.Join([]string{sourceID, request.Base, request.Quote, request.Date}, "\x00")
}

// cacheSourceID identifies the source configuration, including any endpoint
// override, so an official endpoint and a local mirror never share entries.
func cacheSourceID(spec Spec, source Source) string {
	data, _ := json.Marshal([]string{strings.ToLower(strings.TrimSpace(spec.Kind)), source.Name(), spec.Symbol, spec.Product, spec.Endpoint})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// FetchCached resolves spec like Fetch. Network-backed source kinds consult
// cache first and store a successful quote, so repeated fetch and preview calls
// avoid the upstream within the cache TTL. A nil cache or an offline source
// kind falls back to the uncached Fetch. Cache write failures are ignored: the
// fetched quote is still returned. Call FetchCachedWithDiagnostics when the
// cache outcome is needed.
func FetchCached(ctx context.Context, spec Spec, cache *QuoteCache) (Quote, error) {
	quote, _, err := FetchCachedWithDiagnostics(ctx, spec, cache)
	return quote, err
}

// FetchCachedWithDiagnostics behaves exactly like FetchCached and also reports
// whether the quote came from the cache, a fresh upstream lookup, or a bypass,
// along with the source identity. Cache read and write failures never block a
// quote lookup: read errors become misses with Reason "cache_error", and write
// failures set StoreFailed while the fresh quote is still returned.
func FetchCachedWithDiagnostics(ctx context.Context, spec Spec, cache *QuoteCache) (Quote, CacheDiagnostics, error) {
	kind := strings.ToLower(strings.TrimSpace(spec.Kind))
	diagnostics := CacheDiagnostics{Kind: kind}
	if cache == nil || !IsOnlineKind(spec.Kind) {
		diagnostics.Status = CacheStatusBypass
		if IsOnlineKind(spec.Kind) {
			diagnostics.Reason = "cache_disabled"
		} else {
			diagnostics.Reason = "offline_source"
		}
		quote, err := Fetch(ctx, spec)
		if err != nil {
			return Quote{}, diagnostics, err
		}
		if source, _, sourceErr := spec.Source(); sourceErr == nil {
			diagnostics.Source = source.Name()
		}
		return quote, diagnostics, nil
	}
	source, request, err := spec.Source()
	if err != nil {
		diagnostics.Status = CacheStatusBypass
		diagnostics.Reason = "invalid_source"
		return Quote{}, diagnostics, err
	}
	diagnostics.Source = source.Name()
	if err := checkContext(ctx); err != nil {
		diagnostics.Status = CacheStatusBypass
		diagnostics.Reason = "cancelled"
		return Quote{}, diagnostics, err
	}
	if err := request.Validate(); err != nil {
		diagnostics.Status = CacheStatusBypass
		diagnostics.Reason = "invalid_request"
		return Quote{}, diagnostics, err
	}
	key := cacheKey(cacheSourceID(spec, source), request)
	entry, ok, loadErr := cache.lookup(key)
	if ok && cachedQuoteMatches(entry.Quote, request, source, kind) {
		cache.recordLookup(true)
		diagnostics.Status = CacheStatusHit
		diagnostics.Hit = true
		if strings.TrimSpace(entry.Source) != "" {
			diagnostics.Source = entry.Source
		}
		storedAt := entry.StoredAt
		expiresAt := entry.ExpiresAt
		diagnostics.CachedAt = &storedAt
		diagnostics.ExpiresAt = &expiresAt
		return entry.Quote, diagnostics, nil
	}
	cache.recordLookup(false)
	diagnostics.Status = CacheStatusMiss
	switch {
	case loadErr != nil:
		diagnostics.Reason = "cache_error"
	case ok:
		diagnostics.Reason = "stale_quote"
	default:
		diagnostics.Reason = "not_cached"
	}
	quote, err := source.Lookup(ctx, request)
	if err != nil {
		return Quote{}, diagnostics, err
	}
	if putErr := cache.Put(key, source.Name(), quote); putErr != nil {
		diagnostics.StoreFailed = true
	} else {
		diagnostics.Stored = true
	}
	return quote, diagnostics, nil
}

// cachedQuoteMatches preserves the compatibility rule for serving cached
// quotes: the pair must match, the quote may not be newer than the request,
// and only ECB and eastmoney may serve an older quote date.
func cachedQuoteMatches(quote Quote, request Request, source Source, kind string) bool {
	if quote.Base != request.Base || quote.Quote != request.Quote || quote.Date > request.Date {
		return false
	}
	if quote.Date == request.Date {
		return true
	}
	if strings.TrimSpace(source.Name()) == "" {
		return false
	}
	return kind == "ecb" || kind == "cfets" || kind == "eastmoney" || kind == "tencent"
}
