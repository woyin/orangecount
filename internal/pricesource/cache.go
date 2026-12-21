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

// ErrInvalidCache reports a malformed cache configuration.
var ErrInvalidCache = errors.New("invalid price cache")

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
	"eastmoney": true,
	"yahoo":     true,
	"sge":       true,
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

	mu      sync.Mutex
	entries map[string]quoteCacheEntry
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
		path:     filepath.Join(dir, name),
		ttl:      ttl,
		capacity: capacity,
		now:      time.Now,
		entries:  make(map[string]quoteCacheEntry),
	}, nil
}

// Get returns the unexpired quote stored under key. Expired entries are
// dropped. Cache read failures are treated as misses.
func (c *QuoteCache) Get(key string) (Quote, bool) {
	if c == nil {
		return Quote{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked()
	entry, ok := c.entries[key]
	if !ok {
		return Quote{}, false
	}
	if !c.now().Before(entry.ExpiresAt) {
		delete(c.entries, key)
		return Quote{}, false
	}
	return entry.Quote, true
}

// Put stores quote under key and rewrites the cache file atomically. The quote
// must validate; an invalid quote is rejected without touching the file.
func (c *QuoteCache) Put(key, source string, quote Quote) error {
	if c == nil {
		return nil
	}
	if err := quote.Validate(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// Serialize the read-modify-rename across CLI and server processes.
	if err := os.MkdirAll(filepath.Dir(c.path), 0700); err != nil {
		return err
	}
	lock := c.path + ".lock"
	if err := acquireCacheLock(lock); err != nil {
		return err
	}
	defer os.Remove(lock)
	c.loadLocked()
	now := c.now()
	c.pruneExpiredLocked(now)
	if _, exists := c.entries[key]; !exists {
		c.evictToCapacityLocked()
	}
	c.entries[key] = quoteCacheEntry{
		Key:       key,
		Source:    source,
		Quote:     quote,
		StoredAt:  now,
		ExpiresAt: now.Add(c.ttl),
	}
	return c.persistLocked(now)
}

// acquireCacheLock creates the cross-process lock directory, waiting out a
// live concurrent holder. A lock directory whose modification time predates
// quoteCacheLockStaleAfter is treated as abandoned by a crashed process and is
// reclaimed, so a crash can never permanently disable cache writes.
func acquireCacheLock(lock string) error {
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
		if attempt >= quoteCacheLockAttempts {
			return err
		}
		time.Sleep(quoteCacheLockWait)
	}
}

func (c *QuoteCache) loadLocked() {
	clear(c.entries)
	data, err := os.ReadFile(c.path)
	if err != nil || len(bytes.TrimSpace(data)) == 0 {
		return
	}
	var file quoteCacheFile
	if err := json.Unmarshal(data, &file); err != nil || file.Version != quoteCacheVersion {
		return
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
// fetched quote is still returned.
func FetchCached(ctx context.Context, spec Spec, cache *QuoteCache) (Quote, error) {
	if cache == nil || !IsOnlineKind(spec.Kind) {
		return Fetch(ctx, spec)
	}
	source, request, err := spec.Source()
	if err != nil {
		return Quote{}, err
	}
	if err := checkContext(ctx); err != nil {
		return Quote{}, err
	}
	if err := request.Validate(); err != nil {
		return Quote{}, err
	}
	key := cacheKey(cacheSourceID(spec, source), request)
	if quote, ok := cache.Get(key); ok && quote.Base == request.Base && quote.Quote == request.Quote && quote.Date <= request.Date && (quote.Date == request.Date || source.Name() != "" && (strings.EqualFold(strings.TrimSpace(spec.Kind), "ecb") || strings.EqualFold(strings.TrimSpace(spec.Kind), "eastmoney"))) {
		return quote, nil
	}
	quote, err := source.Lookup(ctx, request)
	if err != nil {
		return Quote{}, err
	}
	_ = cache.Put(key, source.Name(), quote)
	return quote, nil
}
