// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"orangecount/internal/authoring"
)

// quickPreview is a compiled-but-not-yet-published quick-entry batch. The
// server holds it briefly so the commit step can validate that the client is
// publishing exactly what was previewed, without re-interpreting free text.
type quickPreview struct {
	Token   string
	Entries []authoring.Entry
	Target  string
}

type quickPreviewStore struct {
	store *previewStore[quickPreview]
}

func newQuickPreviewStore() *quickPreviewStore {
	return &quickPreviewStore{store: newPreviewStore[quickPreview]()}
}

// Store stages a preview batch and returns its single-use token; expired
// batches drop on write and, at capacity, the oldest is evicted.
func (s *quickPreviewStore) Store(entries []authoring.Entry, target string) string {
	if s == nil {
		return ""
	}
	// Single-use token derived from the entries and the current time so two
	// identical batches still get distinct tokens.
	hasher := sha256.New()
	hasher.Write([]byte(time.Now().Format(time.RFC3339Nano)))
	for _, e := range entries {
		hasher.Write([]byte(e.Date))
		hasher.Write([]byte(e.Narration))
		for _, p := range e.Postings {
			hasher.Write([]byte(p.Account))
			hasher.Write([]byte(p.Amount))
			hasher.Write([]byte(p.Currency))
		}
	}
	token := hex.EncodeToString(hasher.Sum(nil))[:16]
	s.store.Store(token, quickPreview{
		Token:   token,
		Entries: entries,
		Target:  target,
	})
	return token
}

// Take consumes a single-use preview token. A replayed commit gets false,
// which is how the duplicate-guard contract is enforced: one preview, one
// commit, no retry duplication.
func (s *quickPreviewStore) Take(token string) (quickPreview, bool) {
	if s == nil {
		return quickPreview{}, false
	}
	return s.store.Take(token)
}

func (s *quickPreviewStore) len() int {
	if s == nil {
		return 0
	}
	return s.store.len()
}
