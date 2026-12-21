// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestImportAdapterListQueriesRegistryAndKeepsWireShape pins that both import
// adapter endpoints are projections of the Go importer registry and still emit
// the historical adapter payload bytes clients depend on.
func TestImportAdapterListQueriesRegistryAndKeepsWireShape(t *testing.T) {
	server, _ := newAdapterServer(t, importDateFixture)
	const beancountFragment = `{"extensions":[".bean",".beancount"],"id":"beancount","label":"Beancount source"}`
	const csvFragment = `{"columns":["date","payee","account","amount","currency","narration"],"date_layout":"strftime layout of the date column; blank means %Y-%m-%d","extensions":[".csv"],"id":"csv","label":"Generic CSV"}`
	for _, path := range []string{"/api/v1/import/adapters", "/__orangecount/fava/import?kind=adapters"} {
		response := get(t, server, path)
		if response.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%q", path, response.Code, response.Body.String())
		}
		body := response.Body.String()
		for _, fragment := range []string{beancountFragment, csvFragment} {
			if !strings.Contains(body, fragment) {
				t.Fatalf("%s body=%q missing %q", path, body, fragment)
			}
		}
		if strings.Index(body, beancountFragment) > strings.Index(body, csvFragment) {
			t.Fatalf("%s adapter order is not sorted by registry ID: %q", path, body)
		}
	}
}

// TestImportPreviewDetectsAdapterAndCommitsThroughWriter covers the registry
// detection path through POST /api/v1/import/preview and verifies the commit
// still publishes via authoring.Writer.
func TestImportPreviewDetectsAdapterAndCommitsThroughWriter(t *testing.T) {
	server, dir := newAdapterServer(t, importDateFixture)
	preview := post(t, server, "/api/v1/import/preview",
		`{"path":"bank.csv","mapping":{"offset_account":"Equity:Imported"},"content":"date,account,amount\n2000-01-03,Assets:Cash,5\n"}`)
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), "preview_id") {
		t.Fatalf("detected csv preview status=%d body=%q", preview.Code, preview.Body.String())
	}
	var payload struct {
		PreviewID string `json:"preview_id"`
		Path      string `json:"path"`
		Rows      struct {
			Rows []map[string]any `json:"rows"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(preview.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.PreviewID == "" || payload.Path != "bank.bean" || len(payload.Rows.Rows) == 0 {
		t.Fatalf("payload=%+v body=%q", payload, preview.Body.String())
	}
	commit := post(t, server, "/api/v1/import/commit",
		`{"preview_id":"`+payload.PreviewID+`","target":"main.bean"}`)
	if commit.Code != http.StatusOK || !strings.Contains(commit.Body.String(), `"published":true`) {
		t.Fatalf("commit status=%d body=%q", commit.Code, commit.Body.String())
	}
	published, err := os.ReadFile(filepath.Join(dir, "main.bean"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(published), `2000-01-03 * ""`) || !strings.Contains(string(published), "Assets:Cash 5 USD") {
		t.Fatalf("committed source=%q", published)
	}
	beancountPreview := post(t, server, "/api/v1/import/preview",
		`{"path":"extra.bean","content":"2000-01-04 * \"bean\"\n  Assets:Cash 1 USD\n  Equity:Imported -1 USD\n"}`)
	if beancountPreview.Code != http.StatusOK || !strings.Contains(beancountPreview.Body.String(), "preview_id") {
		t.Fatalf("detected beancount preview status=%d body=%q", beancountPreview.Code, beancountPreview.Body.String())
	}
}
