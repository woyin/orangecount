// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"fmt"
	"testing"
)

func TestImportPreviewStoreExpiresReplacesAndDiscardsPreviews(t *testing.T) {
	now := int64(100)
	previews := newImportPreviewStore()
	previews.store.nowUnix = func() int64 { return now }
	previews.Store("first", importPreview{Path: "first.bean", Content: "first"})
	// Import previews use Peek semantics: Take does not consume the entry.
	if preview, ok := previews.Take("first"); !ok || preview.Path != "first.bean" {
		t.Fatalf("stored preview=%+v ok=%v", preview, ok)
	}
	if _, ok := previews.Take("first"); !ok {
		t.Fatal("import preview should remain available on second Take until Discard")
	}
	previews.Store("first", importPreview{Path: "first.bean", Content: "replacement"})
	if previews.len() != 1 {
		t.Fatalf("replacement grew store to %d", previews.len())
	}
	now += int64(importPreviewTTL.Seconds()) + 1
	if _, ok := previews.Take("first"); ok || previews.len() != 0 {
		t.Fatal("expired preview remained available")
	}
	previews.Store("second", importPreview{Path: "second.bean"})
	previews.Discard("second")
	if _, ok := previews.Take("second"); ok {
		t.Fatal("discarded preview remained available")
	}
}

func TestImportPreviewStoreSafelyHandlesNilAndEmptyKeys(t *testing.T) {
	var previews *importPreviewStore
	previews.Store("id", importPreview{})
	if preview, ok := previews.Take("id"); ok || preview != (importPreview{}) || previews.len() != 0 {
		t.Fatalf("nil store preview=%+v ok=%v len=%d", preview, ok, previews.len())
	}
	previews.Discard("id")
	actual := newImportPreviewStore()
	actual.Store("", importPreview{Path: "ignored"})
	if actual.len() != 0 {
		t.Fatal("empty preview ID was stored")
	}

	var quick *quickPreviewStore
	if token := quick.Store(nil, "main.bean"); token != "" || quick.len() != 0 {
		t.Fatalf("nil quick store token=%q len=%d", token, quick.len())
	}
	if _, ok := quick.Take("x"); ok {
		t.Fatal("nil quick store Take returned ok")
	}

	var planning *planningPreviewStore
	if token := planning.Store(planningPreview{}); token != "" {
		t.Fatalf("nil planning store token=%q", token)
	}
	if _, ok := planning.Take("x"); ok {
		t.Fatal("nil planning store Take returned ok")
	}
}

func TestImportPreviewStoreEvictsExpiredOnStoreAndFallsBackToWallClock(t *testing.T) {
	previews := newImportPreviewStore()
	previews.store.nowUnix = func() int64 { return 100 }
	previews.store.items["expired"] = previewEntry[importPreview]{expires: 100}
	previews.Store("next", importPreview{Path: "next.bean"})
	if _, ok := previews.store.items["expired"]; ok {
		t.Fatal("expired preview was not evicted")
	}
	previews.store.nowUnix = nil
	if previews.store.now() <= 0 {
		t.Fatal("nil preview clock did not use wall time")
	}
}

func TestPreviewStoreDeterministicEvictionAndConsumeSemantics(t *testing.T) {
	store := newPreviewStore[string]()
	// Pin clock to a single second so all entries share the same expires
	// timestamp and eviction must break ties deterministically by seq.
	store.nowUnix = func() int64 { return 1000 }
	for i := 0; i < maxPreviews; i++ {
		store.Store(fmt.Sprintf("k-%d", i), fmt.Sprintf("v-%d", i))
	}
	store.Store("overflow", "v-overflow")
	if store.len() != maxPreviews {
		t.Fatalf("len=%d, want %d", store.len(), maxPreviews)
	}
	if _, ok := store.Peek("k-0"); ok {
		t.Fatal("oldest entry k-0 must be evicted first on same-second tie")
	}
	if v, ok := store.Take("k-1"); !ok || v != "v-1" {
		t.Fatalf("Take(k-1) = (%q, %v), want (v-1, true)", v, ok)
	}
	if _, ok := store.Take("k-1"); ok {
		t.Fatal("Take must consume entry so second Take returns false")
	}
}
