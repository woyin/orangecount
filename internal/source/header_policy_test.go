// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package source

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGoSourceFilesCarryApacheHeader mechanically enforces the repository
// Apache-2.0 source header policy across all original Go source files.
func TestGoSourceFilesCarryApacheHeader(t *testing.T) {
	root := filepath.Join("..", "..")
	roots := []string{"cmd", "internal", "tools"}
	for _, dir := range roots {
		base := filepath.Join(root, dir)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if d.Name() == "assets" || d.Name() == ".venv" || d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			head := string(data)
			if len(head) > 300 {
				head = head[:300]
			}
			if !strings.Contains(head, "Copyright") || !strings.Contains(head, "Apache License, Version 2.0") {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s: missing Apache-2.0 copyright header", filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
}
