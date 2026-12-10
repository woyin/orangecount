// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestUserGuideDocumentsEveryCLICommand mechanically enforces that every
// subcommand dispatched by runWithInput in main.go appears in docs/user-guide.md.
func TestUserGuideDocumentsEveryCLICommand(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}

	var commands []string
	ast.Inspect(file, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "runWithInput" {
			return true
		}
		ast.Inspect(fn.Body, func(inner ast.Node) bool {
			cc, ok := inner.(*ast.CaseClause)
			if !ok {
				return true
			}
			for _, expr := range cc.List {
				lit, ok := expr.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				if name, err := strconv.Unquote(lit.Value); err == nil && name != "" {
					commands = append(commands, name)
				}
			}
			return true
		})
		return false
	})
	if len(commands) == 0 {
		t.Fatal("failed to extract CLI subcommands from runWithInput")
	}

	guidePath := filepath.Join("..", "..", "docs", "user-guide.md")
	guideBytes, err := os.ReadFile(guidePath)
	if err != nil {
		t.Fatalf("read %s: %v", guidePath, err)
	}
	guide := string(guideBytes)

	for _, cmd := range commands {
		needle := "orangecount " + cmd
		if !strings.Contains(guide, needle) {
			t.Errorf("CLI subcommand %q is not documented in docs/user-guide.md (expected %q)", cmd, needle)
		}
	}
}
