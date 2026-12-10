// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package gateutil

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestIndexGoTestsCollectsAndSkipsIgnoredDirs(t *testing.T) {
	root := t.TempDir()
	writeFile := func(rel, body string) {
		t.Helper()
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	writeFile("pkg/a_test.go", "package pkg\n\nfunc TestAlpha(t *testing.T) {}\nfunc BenchmarkBeta(b *testing.B) {}\nfunc ExampleGamma() {}\nfunc helper() {}\n")
	writeFile("testdata/ignored_test.go", "package td\n\nfunc TestIgnored(t *testing.T) {}\n")
	writeFile("node_modules/ignored_test.go", "package nm\n\nfunc TestNodeIgnored(t *testing.T) {}\n")

	index, err := IndexGoTests(root)
	if err != nil {
		t.Fatalf("IndexGoTests failed: %v", err)
	}
	for _, want := range []string{"TestAlpha", "BenchmarkBeta", "ExampleGamma"} {
		if !index[want] {
			t.Errorf("expected %s to be indexed", want)
		}
	}
	for _, unwanted := range []string{"helper", "TestIgnored", "TestNodeIgnored"} {
		if index[unwanted] {
			t.Errorf("did not expect %s to be indexed", unwanted)
		}
	}
}

func TestIndexGoTestsFailsClosedOnMissingOrUnreadable(t *testing.T) {
	if _, err := IndexGoTests(filepath.Join(t.TempDir(), "does-not-exist")); err == nil {
		t.Fatal("expected error for missing root directory")
	}

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod 0000 permission test requires non-root POSIX")
	}

	root := t.TempDir()
	testFile := filepath.Join(root, "unreadable_test.go")
	if err := os.WriteFile(testFile, []byte("package p\nfunc TestHidden(t *testing.T) {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(testFile, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(testFile, 0o600) })

	if _, err := IndexGoTests(root); err == nil {
		t.Fatal("expected error for unreadable *_test.go file")
	}
}

func TestResolvePathSplitCSVWriteJSON(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "file.md")
	if got := ResolvePath("/repo", abs); got != abs {
		t.Fatalf("ResolvePath absolute = %q, want %q", got, abs)
	}
	if got := ResolvePath("/repo", "docs/a.md"); got != filepath.Join("/repo", "docs/a.md") {
		t.Fatalf("ResolvePath relative = %q", got)
	}

	parts := SplitCSV(" internal , , cmd,web/src ")
	if strings.Join(parts, "|") != "internal|cmd|web/src" {
		t.Fatalf("SplitCSV = %v", parts)
	}

	var buf bytes.Buffer
	if err := WriteJSON(&buf, map[string]int{"a": 1}); err != nil {
		t.Fatalf("WriteJSON failed: %v", err)
	}
	if buf.String() != "{\n  \"a\": 1\n}\n" {
		t.Fatalf("WriteJSON output = %q", buf.String())
	}
}
