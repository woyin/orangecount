// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

type planningPreview struct {
	Content, Target, SnapshotID string
	ReplaceStart, ReplaceEnd    int
}

type planningPreviewStore struct {
	store *previewStore[planningPreview]
}

func newPlanningPreviewStore() *planningPreviewStore {
	return &planningPreviewStore{store: newPreviewStore[planningPreview]()}
}

// Store saves a planning preview and returns its generated identifier.
func (s *planningPreviewStore) Store(p planningPreview) string {
	if s == nil {
		return ""
	}
	sum := sha256.Sum256([]byte(p.Content + p.Target + p.SnapshotID + time.Now().String()))
	id := hex.EncodeToString(sum[:])[:16]
	s.store.Store(id, p)
	return id
}

// Take retrieves and removes the planning preview associated with id.
func (s *planningPreviewStore) Take(id string) (planningPreview, bool) {
	if s == nil {
		return planningPreview{}, false
	}
	return s.store.Take(id)
}
