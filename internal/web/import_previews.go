// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

// importPreview is a reviewed-but-not-yet-published ledger addition.
// It is intentionally kept outside Server so the server's HTTP lifecycle
// does not also own preview retention and synchronization policy.
type importPreview struct {
	Path    string
	Content string
}

// importPreviewTTL bounds how long a preview may wait before being committed.
const importPreviewTTL = defaultPreviewTTL

// maxImportPreviews caps the number of previews retained simultaneously.
const maxImportPreviews = maxPreviews

// importPreviewStore owns the concurrent, bounded, expiring preview cache.
// Its interface is deliberately limited to the reviewed-write lifecycle:
// store a preview, retrieve a live preview (without consuming it), or discard
// a published preview.
type importPreviewStore struct {
	store *previewStore[importPreview]
}

func newImportPreviewStore() *importPreviewStore {
	return &importPreviewStore{store: newPreviewStore[importPreview]()}
}

// Store remembers an import preview under its id for the later commit
// request; a nil store or empty id is a no-op.
func (s *importPreviewStore) Store(id string, preview importPreview) {
	if s == nil {
		return
	}
	s.store.Store(id, preview)
}

// Take returns a live import preview without consuming it; the caller discards
// it explicitly after publication via Discard.
func (s *importPreviewStore) Take(id string) (importPreview, bool) {
	if s == nil {
		return importPreview{}, false
	}
	return s.store.Peek(id)
}

// Discard removes the import preview associated with id from the store.
func (s *importPreviewStore) Discard(id string) {
	if s == nil {
		return
	}
	s.store.Discard(id)
}

func (s *importPreviewStore) len() int {
	if s == nil {
		return 0
	}
	return s.store.len()
}
