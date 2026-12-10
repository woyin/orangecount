// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orangecount/internal/ledger"
	"orangecount/internal/snapshot"
	"orangecount/internal/source"
)

func TestHandleDocumentSecurityHeaders(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	if err := os.WriteFile(entry, []byte("2000-01-01 open Assets:Cash USD\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	docRoot := filepath.Join(dir, "docs")
	if err := os.MkdirAll(docRoot, 0o700); err != nil {
		t.Fatal(err)
	}

	activeFiles := map[string]string{
		"evil.html":  "<script>alert(1)</script>",
		"evil.htm":   "<script>alert(1)</script>",
		"evil.xhtml": "<html xmlns='http://www.w3.org/1999/xhtml'/>",
		"evil.svg":   "<svg xmlns='http://www.w3.org/2000/svg'/>",
		"evil.xml":   "<root/>",
		"evil.js":    "alert(1)",
		"evil.mjs":   "export default 1",
		"UPPER.SVG":  "<svg/>",
	}
	safeFiles := map[string]string{
		"receipt.pdf": "%PDF-1.4\n",
		"photo.png":   "\x89PNG\r\n\x1a\n",
		"notes.txt":   "hello",
	}
	for name, body := range activeFiles {
		if err := os.WriteFile(filepath.Join(docRoot, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range safeFiles {
		if err := os.WriteFile(filepath.Join(docRoot, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	roots, err := source.NewDocumentRoots([]string{docRoot})
	if err != nil {
		t.Fatal(err)
	}
	built := snapshot.Build(entry)
	if built.Snapshot == nil {
		t.Fatalf("build failed: %+v", built.Diagnostics)
	}
	server, err := NewServer(Config{Store: snapshot.NewStore(built.Snapshot), DocumentRoots: roots, Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}

	for name := range activeFiles {
		rec := httptest.NewRecorder()
		server.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/documents/"+name, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status=%d", name, rec.Code)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s: X-Content-Type-Options=%q want nosniff", name, got)
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != "default-src 'none'; sandbox" {
			t.Fatalf("%s: CSP=%q want sandbox policy", name, got)
		}
		if got := rec.Header().Get("Content-Disposition"); got != "attachment" {
			t.Fatalf("%s: Content-Disposition=%q want attachment", name, got)
		}
	}

	for name := range safeFiles {
		rec := httptest.NewRecorder()
		server.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/documents/"+name, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status=%d", name, rec.Code)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s: X-Content-Type-Options=%q want nosniff", name, got)
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != "" {
			t.Fatalf("%s: unexpected CSP=%q for safe inline preview", name, got)
		}
		if got := rec.Header().Get("Content-Disposition"); got != "" {
			t.Fatalf("%s: unexpected Content-Disposition=%q for safe inline preview", name, got)
		}
	}
}

type repeatingReader struct {
	remaining int64
	chunk     []byte
}

func (r *repeatingReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	n := len(p)
	if int64(n) > r.remaining {
		n = int(r.remaining)
	}
	for i := 0; i < n; i++ {
		p[i] = 'a'
	}
	r.remaining -= int64(n)
	return n, nil
}

func TestHandleDocumentUploadMethodSizeAndSymlinkEscape(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	ledgerText := "2000-01-01 open Assets:Cash USD\n2000-01-01 open Assets:Bank USD\n"
	if err := os.WriteFile(entry, []byte(ledgerText), 0o600); err != nil {
		t.Fatal(err)
	}
	docRoot := filepath.Join(dir, "docs")
	outside := filepath.Join(dir, "outside")
	if err := os.MkdirAll(filepath.Join(docRoot, "Assets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	// Create a symlink inside the document root pointing outside it.
	if err := os.Symlink(outside, filepath.Join(docRoot, "Assets", "Cash")); err != nil {
		t.Fatal(err)
	}
	// Create a real file under Assets/Bank to test move-into-symlink escape.
	bankDir := filepath.Join(docRoot, "Assets", "Bank")
	if err := os.MkdirAll(bankDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bankDir, "stmt.pdf"), []byte("%PDF"), 0o600); err != nil {
		t.Fatal(err)
	}

	roots, err := source.NewDocumentRoots([]string{docRoot})
	if err != nil {
		t.Fatal(err)
	}
	built := snapshot.Build(entry)
	if built.Snapshot == nil {
		t.Fatalf("build failed: %+v", built.Diagnostics)
	}
	server, err := NewServer(Config{Store: snapshot.NewStore(built.Snapshot), DocumentRoots: roots, Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Direct GET to handleDocumentUpload returns 405 Method Not Allowed.
	rec := httptest.NewRecorder()
	server.handleDocumentUpload(rec, httptest.NewRequest(http.MethodGet, "/__orangecount/fava/document", nil), built.Snapshot)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST" {
		t.Fatalf("GET upload: status=%d allow=%q", rec.Code, rec.Header().Get("Allow"))
	}

	// 2. Upload exceeding maxDocumentUploadBytes returns 413.
	boundary := "testboundary123"
	prefix := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"account\"\r\n\r\nAssets:Bank\r\n" +
		"--" + boundary + "\r\nContent-Disposition: form-data; name=\"file\"; filename=\"huge.bin\"\r\nContent-Type: application/octet-stream\r\n\r\n"
	suffix := "\r\n--" + boundary + "--\r\n"
	oversized := io.MultiReader(
		strings.NewReader(prefix),
		&repeatingReader{remaining: maxDocumentUploadBytes + 1024},
		strings.NewReader(suffix),
	)
	bigReq := httptest.NewRequest(http.MethodPost, "/__orangecount/fava/document", oversized)
	bigReq.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	bigRec := httptest.NewRecorder()
	server.Handler().ServeHTTP(bigRec, bigReq)
	if bigRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload: status=%d body=%s", bigRec.Code, bigRec.Body.String())
	}

	// 3. Upload targeting symlinked account folder is rejected and writes nothing outside.
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("account", "Assets:Cash")
	part, err := writer.CreateFormFile("file", "escape.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("secret"))
	_ = writer.Close()
	escReq := httptest.NewRequest(http.MethodPost, "/__orangecount/fava/document", &body)
	escReq.Header.Set("Content-Type", writer.FormDataContentType())
	escRec := httptest.NewRecorder()
	server.Handler().ServeHTTP(escRec, escReq)
	if escRec.Code != http.StatusBadRequest {
		t.Fatalf("symlink upload escape: status=%d body=%s", escRec.Code, escRec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(outside, "escape.txt")); !os.IsNotExist(err) {
		t.Fatalf("symlink upload wrote file outside document root: err=%v", err)
	}

	// 4. Move targeting symlinked account folder is rejected and moves nothing outside.
	moveReq := httptest.NewRequest(http.MethodPost, "/__orangecount/fava/move-document", strings.NewReader(`{"filename":"Assets/Bank/stmt.pdf","account":"Assets:Cash","new_name":"moved.pdf"}`))
	moveReq.Header.Set("Content-Type", "application/json")
	moveRec := httptest.NewRecorder()
	server.Handler().ServeHTTP(moveRec, moveReq)
	if moveRec.Code != http.StatusBadRequest {
		t.Fatalf("symlink move escape: status=%d body=%s", moveRec.Code, moveRec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(outside, "moved.pdf")); !os.IsNotExist(err) {
		t.Fatalf("symlink move wrote file outside document root: err=%v", err)
	}
}

func TestNewServerConfiguresTimeouts(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	if err := os.WriteFile(entry, []byte("2000-01-01 open Assets:Cash USD\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	built := snapshot.Build(entry)
	if built.Snapshot == nil {
		t.Fatalf("build failed: %+v", built.Diagnostics)
	}
	server, err := NewServer(Config{Store: snapshot.NewStore(built.Snapshot), Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	if server.http.ReadHeaderTimeout <= 0 || server.http.ReadTimeout <= 0 || server.http.IdleTimeout <= 0 {
		t.Fatalf("timeouts not configured: readHeader=%v read=%v idle=%v", server.http.ReadHeaderTimeout, server.http.ReadTimeout, server.http.IdleTimeout)
	}
}

func TestPlanningCommitErrorSetsJSONContentType(t *testing.T) {
	server, entry := newPlanningTestServer(t, planningTestLedger)
	previewReq := map[string]any{
		"content": "2000-01-25 custom \"orangecount.planned-flow.v1\" \"房租\"\n  name: \"房租\"\n  expected_date: 2000-01-25\n  amount: 50 CNY\n  direction: outflow\n  commitment: committed\n  account: Assets:Bank\n",
	}
	previewBytes, _ := json.Marshal(previewReq)
	code, payload := planningJSON(t, server, http.MethodPost, "/__orangecount/fava/planning-preview", string(previewBytes))
	if code != http.StatusOK || payload["valid"] != true {
		t.Fatalf("preview failed: status=%d payload=%+v", code, payload)
	}
	token, _ := payload["token"].(string)

	// Mutate the file on disk without reloading the store so authoring.Publish
	// returns ErrSourceChanged (409) and exercises the error write path.
	if err := os.WriteFile(entry, []byte(planningTestLedger+"\n; external edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	commitBody, _ := json.Marshal(map[string]any{"token": token})
	req := httptest.NewRequest(http.MethodPost, "/__orangecount/fava/planning-commit", bytes.NewReader(commitBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("commit status=%d want 409 body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type=%q want application/json; charset=utf-8", ct)
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON body: %v (%s)", err, rec.Body.String())
	}
	if resp["published"] != false {
		t.Fatalf("expected published=false, got %+v", resp)
	}
}

func TestImportPreviewPropagatesEvalOptions(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	ledgerText := "2000-01-01 open Assets:Cash USD\n2000-01-01 open Expenses:Food USD\n"
	if err := os.WriteFile(entry, []byte(ledgerText), 0o600); err != nil {
		t.Fatal(err)
	}
	tol, err := ledger.ParseDecimal("0.05")
	if err != nil {
		t.Fatal(err)
	}
	// Build snapshot with DefaultTolerance = 0.05.
	built := snapshot.BuildWithOptions(entry, snapshot.BuildOptions{
		Evaluation: ledger.EvalOptions{
			SemanticsProfile: ledger.V3,
			DefaultTolerance: tol,
		},
	})
	if built.Snapshot == nil {
		t.Fatalf("build failed: %+v", built.Diagnostics)
	}
	server, err := NewServer(Config{Store: snapshot.NewStore(built.Snapshot), Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}

	// Import a transaction that is off by 0.03 USD: fails under default
	// EvalOptions{} (tolerance 0), succeeds when snapshot's 0.05 tolerance
	// is propagated.
	importBean := "2000-01-05 * \"Cafe\"\n  Expenses:Food 10.03 USD\n  Assets:Cash -10.00 USD\n"
	reqBody, _ := json.Marshal(map[string]any{
		"path":    "cafe.bean",
		"adapter": "beancount",
		"content": importBean,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/import/preview", bytes.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Valid       bool                 `json:"valid"`
		Diagnostics []diagnosticResponse `json:"diagnostics"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !resp.Valid {
		t.Fatalf("expected import preview valid with snapshot DefaultTolerance=0.05, got diagnostics=%+v", resp.Diagnostics)
	}

	// Also verify directly that evaluateImportMerged propagates SemanticsProfile.
	file, bag := ledger.ParseText("cafe.bean", []byte(importBean))
	if bag.HasErrors() {
		t.Fatalf("parse failed: %+v", bag.All())
	}
	merged := evaluateImportMerged(built.Snapshot, file)
	if merged.SemanticsProfile != ledger.V3 {
		t.Fatalf("SemanticsProfile=%q want %q", merged.SemanticsProfile, ledger.V3)
	}
}
