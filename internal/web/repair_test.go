// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orangecount/internal/ledger"
	"orangecount/internal/snapshot"
)

func TestRepairPreservesMixedLineEndings(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	if err := os.WriteFile(entry, []byte("bad\n; keep\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	store := snapshot.NewStore(nil)
	link := filepath.Join(dir, "link.bean")
	if err := os.Symlink(entry, link); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink("absent", entry+".orangecount.bak"); err != nil {
		t.Fatal(err)
	}
	store.Reload(link, snapshot.BuildOptions{Evaluation: ledger.EvalOptions{SemanticsProfile: ledger.V3}})
	server, err := NewServer(Config{Store: store, RepairLocale: "en"})
	if err != nil {
		t.Fatal(err)
	}
	_, revision, _ := store.RepairView()
	form := url.Values{"revision": {revision}, "content": {"2000-01-01 open Assets:Cash USD\r\n; keep\r\n"}}
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:5555/?file=main.bean", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://127.0.0.1:5555")
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	got, _ := os.ReadFile(entry)
	if string(got) != "2000-01-01 open Assets:Cash USD\n; keep\r\n" {
		t.Errorf("unexpected bytes: %q", got)
	}
	for _, name := range []string{link, entry + ".orangecount.bak"} {
		if _, err := os.Readlink(name); err != nil {
			t.Errorf("symlink replaced: %v", err)
		}
	}
	if mustReadFile(t, entry+".orangecount.bak.1") != "bad\n; keep\r\n" {
		t.Error("wrong backup")
	}
}

func TestRestrictedRepair(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	child := filepath.Join(dir, "child.bean")
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const original = "invalid ; </textarea><script>\n"
	write(entry, "include \"child.bean\"\n")
	write(child, original)
	store := snapshot.NewStore(nil)
	store.Reload(entry, snapshot.BuildOptions{Evaluation: ledger.EvalOptions{SemanticsProfile: ledger.V3}})
	server, err := NewServer(Config{Store: store, RepairLocale: "zh-CN"})
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	const origin = "http://127.0.0.1:5555"
	const page = "/?file=child.bean"
	_, rev, _ := store.RepairView()
	request := func(path, from, content string, want int) string {
		t.Helper()
		method := http.MethodGet
		if content != "" {
			method = http.MethodPost
		}
		body := url.Values{"revision": {rev}, "content": {content}}
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", from)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d, want %d: %s", path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	if body := request(page, "", "", 200); !strings.Contains(body, rev) || !strings.Contains(body, "E-PARSE") || strings.Contains(body, "<script>") {
		t.Fatal(body)
	}
	for _, path := range []string{"/api/v1/import", "/api/v1/reports/journal", "/__orangecount/fava/ledger-data"} {
		request(path, "", "", 503)
	}
	const valid = "2000-01-01 open Assets:Cash USD\n"
	request("/?file=../other.bean", origin, valid, 404)
	request(page, "https://example.com", valid, 403)
	request(page, "", valid, 403)
	request(page, origin, "include \"missing.bean\"\n", 422)
	if mustReadFile(t, child) != original || store.Current() != nil {
		t.Fatal("invalid repair changed ledger")
	}
	if _, err := os.Stat(child + ".orangecount.bak"); !os.IsNotExist(err) {
		t.Fatal("invalid repair created backup")
	}
	write(entry, "; external change\ninclude \"child.bean\"\n")
	request(page, origin, valid, 409)
	store.Reload(entry, snapshot.BuildOptions{})
	request(page, origin, valid, 409)
	_, rev, _ = store.RepairView()
	request(page, origin, valid, 303)
	if store.Current() == nil || mustReadFile(t, child) != valid || mustReadFile(t, child+".orangecount.bak") != original {
		t.Fatal("repair failed to publish or back up")
	}
	request("/api/v1/status", "", "", 200)
}
