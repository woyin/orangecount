// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

// Package gateutil holds small helpers shared by release-gate CLI tools under
// tools/ (favagates and paritygates).
package gateutil

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var goTestDecl = regexp.MustCompile(`^func ((?:Test|Benchmark|Example)[A-Za-z0-9_]+)\s*\(`)

// IndexGoTests walks root and collects every top-level Go Test, Benchmark, and
// Example function name declared in *_test.go files. Walk and read errors are
// returned directly so callers fail closed instead of accepting missing or
// unreadable trees.
func IndexGoTests(root string) (map[string]bool, error) {
	tests := map[string]bool{}
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "node_modules", "dist", "staging", ".venv", "__pycache__", ".pi", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, "_test.go") {
			return nil
		}
		data, readErr := os.ReadFile(name)
		if readErr != nil {
			return readErr
		}
		for _, line := range strings.Split(string(data), "\n") {
			if match := goTestDecl.FindStringSubmatch(strings.TrimSpace(line)); match != nil {
				tests[match[1]] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return tests, nil
}

// ResolvePath resolves path relative to root unless path is already absolute.
func ResolvePath(root, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(root, path)
}

// SplitCSV splits a comma-separated string into trimmed, non-empty items.
func SplitCSV(value string) []string {
	parts := []string{}
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			parts = append(parts, part)
		}
	}
	return parts
}

// WriteJSON encodes value as indented JSON followed by a trailing newline.
func WriteJSON(w io.Writer, value any) error {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", encoded)
	return err
}
