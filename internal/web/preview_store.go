// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"sync"
	"time"
)

// defaultPreviewTTL bounds how long an uncommitted preview may live in memory.
const defaultPreviewTTL = 30 * time.Minute

// maxPreviews caps simultaneous retained previews per store.
const maxPreviews = 32

type previewEntry[T any] struct {
	value   T
	expires int64
	seq     int64
}

func (e previewEntry[T]) live(now int64) bool { return e.expires > now }

// previewStore is a concurrent, bounded, expiring map for reviewed-write
// previews. It retains at most maxPreviews live entries for defaultPreviewTTL,
// evicting the oldest entry (with insertion sequence tie-breaking) at capacity.
// All methods are nil-receiver safe.
type previewStore[T any] struct {
	mu      sync.Mutex
	items   map[string]previewEntry[T]
	seq     int64
	nowUnix func() int64
}

func newPreviewStore[T any]() *previewStore[T] {
	return &previewStore[T]{
		items:   make(map[string]previewEntry[T]),
		nowUnix: func() int64 { return time.Now().Unix() },
	}
}

// Store inserts or replaces value under id with a fresh TTL. A nil store or
// empty id is a no-op.
func (s *previewStore[T]) Store(id string, value T) {
	if s == nil || id == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items == nil {
		s.items = make(map[string]previewEntry[T])
	}
	now := s.now()
	for existingID, existing := range s.items {
		if !existing.live(now) {
			delete(s.items, existingID)
		}
	}
	expires := now + int64(defaultPreviewTTL/time.Second)
	if _, replacesExisting := s.items[id]; !replacesExisting && len(s.items) >= maxPreviews {
		var oldestID string
		var oldest previewEntry[T]
		for existingID, existing := range s.items {
			if oldestID == "" || existing.expires < oldest.expires || (existing.expires == oldest.expires && existing.seq < oldest.seq) {
				oldestID, oldest = existingID, existing
			}
		}
		delete(s.items, oldestID)
	}
	s.seq++
	s.items[id] = previewEntry[T]{value: value, expires: expires, seq: s.seq}
}

// Peek returns the live value for id without consuming it. Expired entries are
// removed on access.
func (s *previewStore[T]) Peek(id string) (T, bool) {
	var zero T
	if s == nil || id == "" {
		return zero, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.items[id]
	if !ok || !entry.live(s.now()) {
		delete(s.items, id)
		return zero, false
	}
	return entry.value, true
}

// Take consumes and returns the live value for id. Replayed calls return false.
func (s *previewStore[T]) Take(id string) (T, bool) {
	var zero T
	if s == nil || id == "" {
		return zero, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.items[id]
	if !ok || !entry.live(s.now()) {
		delete(s.items, id)
		return zero, false
	}
	delete(s.items, id)
	return entry.value, true
}

// Discard removes id if present.
func (s *previewStore[T]) Discard(id string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, id)
}

func (s *previewStore[T]) len() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.items)
}

func (s *previewStore[T]) now() int64 {
	if s != nil && s.nowUnix != nil {
		return s.nowUnix()
	}
	return time.Now().Unix()
}
