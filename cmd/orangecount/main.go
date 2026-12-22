// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");

package main

import (
	"fmt"
	"io"
	"os"

	"orangecount/internal/diagnostic"
	"orangecount/internal/snapshot"
)

// version is the release version. A release build overrides it through
// -ldflags "-X main.version=$TAG", so a tagged binary reports its tag; a
// working-tree build keeps this value so the number never claims a release the
// checkout is not.
var version = "0.5.0-dev"

const defaultServeAddr = "127.0.0.1:5000"

func main() { os.Exit(runWithInput(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int { return runWithInput(args, nil, stdout, stderr) }

func runWithInput(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || (args[0] == "help" && len(args) == 1) {
		fmt.Fprintln(stdout, "orangecount check [--locale en|zh-CN] [--json] <entry.bean>")
		fmt.Fprintln(stdout, "check, query, report, serve and export support --semantics legacy|v3 (default v3) and --plugins builtin|none (default none)")
		fmt.Fprintln(stdout, "orangecount compare-semantics [--details] [--fail-on-change] <entry.bean>")
		fmt.Fprintf(stdout, "orangecount serve [--repair] [--addr %s] [--document-root DIR] <entry.bean>\n", defaultServeAddr)
		fmt.Fprintln(stdout, "orangecount query [--locale en|zh-CN] [--format json|csv] <entry.bean> <query>")
		fmt.Fprintln(stdout, "orangecount report [--semantics legacy|v3] [--format json|csv|text] [--param key=value] <entry.bean> <name>")
		fmt.Fprintln(stdout, "orangecount export -out FILE|DIR <entry.bean>")
		fmt.Fprintln(stdout, "orangecount dialectize -out FILE|DIR <entry.bean>")
		fmt.Fprintln(stdout, "orangecount price fetch|preview|apply|status|update|backfill [--source manual|fixed|csv|ecb|eastmoney|yahoo|sge|tencent | --config FILE] ... [--snapshot-id ID] [entry.bean]")
		fmt.Fprintln(stdout, "orangecount plugin list|describe [name]")
		fmt.Fprintln(stdout, "orangecount import list|preview [--adapter auto|alipay|wechat|cmb-credit|cgb-credit|csv|beancount] [--account ACCOUNT] <file>")
		fmt.Fprintln(stdout, "orangecount doctor [--format text|json] [--config FILE] <entry.bean>")
		fmt.Fprintln(stdout, "orangecount reconcile [--format text|json] [--window N] [--account FILTER] [--only-missing] <entry.bean> <statement> [statement...]")
		fmt.Fprintln(stdout, "orangecount help [--locale en|zh-CN] diagnostics/<CODE>")
		return 0
	}
	if args[0] == "version" || args[0] == "--version" {
		fmt.Fprintln(stdout, version)
		return 0
	}
	if args[0] == "price" {
		return runPrice(args[1:], stdout, stderr)
	}
	switch args[0] {
	case "compare-semantics":
		return runCompareSemantics(args[1:], stdout, stderr)
	case "help":
		return runHelp(args[1:], stdout, stderr)
	case "check":
		return runCheck(args[1:], stdout, stderr)
	case "serve":
		return runServe(args[1:], stdin, stdout, stderr)
	case "query":
		return runQuery(args[1:], stdout, stderr)
	case "report":
		return runReport(args[1:], stdout, stderr)
	case "plugin":
		return runPlugin(args[1:], stdout, stderr)
	case "import":
		return runImport(args[1:], stdout, stderr)
	case "doctor":
		return runDoctor(args[1:], stdout, stderr)
	case "reconcile":
		return runReconcile(args[1:], stdout, stderr)
	case "export":
		return runExport(args[1:], stdout, stderr)
	case "dialectize":
		return runDialectize(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "orangecount: unknown command %q\n", args[0])
		return 2
	}
}

func snapshotID(value *snapshot.Snapshot) string {
	if value == nil {
		return ""
	}
	return value.ID
}

func hasDiagnosticErrors(ds []diagnostic.Diagnostic) bool {
	for _, d := range ds {
		if d.Severity == diagnostic.Error {
			return true
		}
	}
	return false
}

func renderDiagnostics(w io.Writer, locale string, jsonOutput bool, ds []diagnostic.Diagnostic) error {
	if jsonOutput {
		return diagnostic.RenderJSON(w, ds, locale)
	}
	return diagnostic.RenderHuman(w, ds, locale)
}
