// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"orangecount/internal/report"
)

const cliReportFixture = "option \"operating_currency\" \"USD\"\n" +
	"2000-01-01 open Assets:Cash USD\n" +
	"2000-01-01 open Assets:Broker SH\n" +
	"2000-01-01 open Equity:Opening USD\n" +
	"2000-01-01 open Expenses:Food USD\n" +
	"2000-01-01 commodity SH\n" +
	"2000-01-02 * \"seed\"\n" +
	"  Assets:Cash 100 USD\n" +
	"  Equity:Opening -100 USD\n" +
	"2000-01-03 * \"buy\"\n" +
	"  Assets:Broker 2 SH {10 USD}\n" +
	"  Assets:Cash -20 USD\n" +
	"2000-01-04 price SH 15 USD\n" +
	"2000-01-05 * \"lunch\" #food\n" +
	"  Expenses:Food 5 USD\n" +
	"  Assets:Cash -5 USD\n" +
	"2000-01-06 event \"location\" \"Paris\"\n" +
	"2000-02-01 event \"location\" \"London\"\n" +
	"2000-01-07 document Assets:Cash \"receipt.pdf\" #proof ^doc\n"

func TestRunReportAllCoreReportsEndToEnd(t *testing.T) {
	entry := writeLedger(t, cliReportFixture)
	for _, id := range report.CoreReportIDs() {
		t.Run(id, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run([]string{"report", entry, id}, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("code=%d stderr=%q", code, stderr.String())
			}
			var doc report.Report
			if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
				t.Fatalf("json=%q err=%v", stdout.String(), err)
			}
			wantTables := 1
			if id == "portfolio" {
				wantTables = 3
			}
			if doc.ID != id || len(doc.Tables) != wantTables {
				t.Fatalf("report=%+v", doc)
			}
			if err := doc.Validate(); err != nil {
				t.Fatalf("invalid report IR: %v", err)
			}
			wantFirstID := "main"
			if id == "portfolio" {
				wantFirstID = "positions"
			}
			if doc.Tables[0].ID != wantFirstID || len(doc.Tables[0].Fields) == 0 {
				t.Fatalf("table=%+v", doc.Tables[0])
			}
			if stderr.Len() != 0 {
				t.Fatalf("stderr=%q", stderr.String())
			}
		})
	}
}

func TestRunReportFormatsEndToEnd(t *testing.T) {
	entry := writeLedger(t, cliReportFixture)
	var stdout, stderr bytes.Buffer

	if code := run([]string{"report", entry, "balance-sheet"}, &stdout, &stderr); code != 0 {
		t.Fatalf("json code=%d stderr=%q", code, stderr.String())
	}
	var doc report.Report
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.ID != "balance-sheet" || doc.Tables[0].Fields[0].Name != "account" || len(doc.Tables[0].Rows) == 0 {
		t.Fatalf("balance sheet=%+v", doc)
	}
	if !strings.Contains(stdout.String(), "\"75\"") {
		t.Fatalf("exact cash balance missing from JSON: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"report", "--format", "csv", entry, "prices"}, &stdout, &stderr); code != 0 {
		t.Fatalf("csv code=%d stderr=%q", code, stderr.String())
	}
	if got, want := stdout.String(), "date,currency,amount,quote_currency\n2000-01-04,SH,15,USD\n"; got != want {
		t.Fatalf("prices csv=%q want=%q", got, want)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"report", "--csv", entry, "commodities"}, &stdout, &stderr); code != 0 {
		t.Fatalf("commodities csv code=%d stderr=%q", code, stderr.String())
	}
	if got, want := stdout.String(), "currency,units,average_cost,book_value\nSH,2,10,20\n"; got != want {
		t.Fatalf("commodities csv=%q want=%q", got, want)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"report", "--text", entry, "events"}, &stdout, &stderr); code != 0 {
		t.Fatalf("text code=%d stderr=%q", code, stderr.String())
	}
	for _, needle := range []string{"date", "type", "value", "Paris", "London"} {
		if !strings.Contains(stdout.String(), needle) {
			t.Fatalf("events text missing %q: %q", needle, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"report", "--format", "text", entry, "documents"}, &stdout, &stderr); code != 0 {
		t.Fatalf("documents text code=%d stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "receipt.pdf") {
		t.Fatalf("documents text=%q", stdout.String())
	}
}

func TestRunReportParametersAndFilters(t *testing.T) {
	entry := writeLedger(t, cliReportFixture)
	var stdout, stderr bytes.Buffer

	if code := run([]string{"report", "--format", "csv", "--from", "2000-01-05", "--to", "2000-01-05", entry, "journal"}, &stdout, &stderr); code != 0 {
		t.Fatalf("journal range code=%d stderr=%q", code, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 3 || !strings.Contains(stdout.String(), "Expenses:Food") || strings.Contains(stdout.String(), "seed") {
		t.Fatalf("journal range csv=%q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"report", "--format", "csv", "--filter", "narration:lunch", "--param", "tag=FOOD", entry, "journal"}, &stdout, &stderr); code != 0 {
		t.Fatalf("journal filter code=%d stderr=%q", code, stderr.String())
	}
	if strings.Contains(stdout.String(), "seed") || !strings.Contains(stdout.String(), "lunch") || strings.Count(strings.TrimSpace(stdout.String()), "\n") != 2 {
		t.Fatalf("journal filter csv=%q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"report", "--csv", "--account", "Assets", entry, "accounts"}, &stdout, &stderr); code != 0 {
		t.Fatalf("accounts filter code=%d stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Assets:Cash") || !strings.Contains(stdout.String(), "Assets:Broker") || strings.Contains(stdout.String(), "Equity") {
		t.Fatalf("accounts filter csv=%q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"report", "--format", "csv", "--as-of", "2000-01-04", "--valuation", "market-value", "--currency", "USD", entry, "holdings"}, &stdout, &stderr); code != 0 {
		t.Fatalf("holdings code=%d stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Assets:Broker,SH,2,USD,10,,30,USD,market,surviving-lots") {
		t.Fatalf("holdings csv=%q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"report", "--format", "csv", "--as_of", "2000-01-04", "--valuation", "market-value", "--currency", "USD", "--aggregation", "by_commodity", entry, "holdings"}, &stdout, &stderr); code != 0 {
		t.Fatalf("holdings aggregation code=%d stderr=%q", code, stderr.String())
	}
	if !strings.HasPrefix(stdout.String(), "currency,units,average_cost,book_value\n") || !strings.Contains(stdout.String(), "SH,2,10,20") {
		t.Fatalf("holdings aggregation csv=%q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"report", "--format", "csv", "--time", "2000-01", entry, "events"}, &stdout, &stderr); code != 0 {
		t.Fatalf("events time code=%d stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Paris") || strings.Contains(stdout.String(), "London") {
		t.Fatalf("events time csv=%q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"report", "--format", "csv", entry, "statistics"}, &stdout, &stderr); code != 0 {
		t.Fatalf("statistics code=%d stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "directive,count") || !strings.Contains(stdout.String(), "transaction,3") {
		t.Fatalf("statistics csv=%q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"report", "--format", "csv", "--semantics", "legacy", "accounts", entry}, &stdout, &stderr); code != 0 {
		t.Fatalf("swapped args/legacy code=%d stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "account,currency,balance,opened") {
		t.Fatalf("swapped args csv=%q", stdout.String())
	}
}

func TestRunReportPortfolioInvestmentFlags(t *testing.T) {
	entry := writeLedger(t, cliReportFixture)
	runPortfolio := func(t *testing.T, args ...string) report.Report {
		t.Helper()
		var stdout, stderr bytes.Buffer
		full := append([]string{"report"}, args...)
		full = append(full, entry, "portfolio")
		if code := run(full, &stdout, &stderr); code != 0 {
			t.Fatalf("args=%v code=%d stderr=%q", args, code, stderr.String())
		}
		var doc report.Report
		if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
			t.Fatalf("json=%q err=%v", stdout.String(), err)
		}
		if err := doc.Validate(); err != nil {
			t.Fatalf("invalid report IR: %v", err)
		}
		return doc
	}

	base := runPortfolio(t)
	if got := len(base.Tables[0].Rows); got != 2 {
		t.Fatalf("baseline positions rows=%d want 2", got)
	}

	excluded := runPortfolio(t, "--exclude-cash")
	if got := len(excluded.Tables[0].Rows); got != 1 {
		t.Fatalf("--exclude-cash positions rows=%d want 1: %+v", got, excluded.Tables[0].Rows)
	}
	if excluded.Tables[0].Rows[0][0] != "SH" {
		t.Fatalf("--exclude-cash kept non-cash row only, got %+v", excluded.Tables[0].Rows[0])
	}

	costFallback := runPortfolio(t, "--param", "date=2000-01-03", "--fallback", "cost")
	foundFallback := false
	for _, row := range costFallback.Tables[0].Rows {
		if row[0] == "SH" {
			foundFallback = true
			if row[6] != "20" {
				t.Fatalf("--fallback cost SH market_value=%v want 20", row[6])
			}
		}
	}
	if !foundFallback {
		t.Fatalf("--fallback cost missing SH row: %+v", costFallback.Tables[0].Rows)
	}

	targeted := runPortfolio(t, "--targets", "Other=40,Cash=30")
	classes := targeted.Tables[2]
	hasTarget := false
	for _, row := range classes.Rows {
		if len(row) > 7 && row[7] != nil {
			hasTarget = true
		}
	}
	if !hasTarget {
		t.Fatalf("--targets did not populate target_pct: %+v", classes.Rows)
	}

	// Positional args after flags must stay compatible with existing parsing.
	var stdout, stderr bytes.Buffer
	if code := run([]string{"report", "--exclude-cash", "--fallback", "cost", "--targets", "Other=40,Cash=30", entry, "portfolio"}, &stdout, &stderr); code != 0 {
		t.Fatalf("combined flags code=%d stderr=%q", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr=%q", stderr.String())
	}
}

func TestRunReportValidationAndErrors(t *testing.T) {
	entry := writeLedger(t, cliReportFixture)
	valid := entry
	invalid := writeLedger(t, "2000-01-01 open Assets:Cash USD\n2000-01-01 open Assets:Cash USD\n")
	var stdout, stderr bytes.Buffer

	if code := run([]string{"report", "--locale", "fr", valid, "accounts"}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "unsupported locale") {
		t.Fatalf("bad locale code=%d stderr=%q", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"report", "--json", "--csv", valid, "accounts"}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "cannot be combined") {
		t.Fatalf("conflicting formats code=%d stderr=%q", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"report", "--format", "xml", valid, "accounts"}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "unsupported format") {
		t.Fatalf("bad format code=%d stderr=%q", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"report", valid}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "expected an entry") {
		t.Fatalf("missing args code=%d stderr=%q", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"report", "--bad", valid, "accounts"}, &stdout, &stderr); code != 2 {
		t.Fatalf("bad flag code=%d stderr=%q", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"report", valid, "nope"}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "unknown report") {
		t.Fatalf("unknown report code=%d stderr=%q", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"report", "--param", "lonely", valid, "accounts"}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "invalid --param") {
		t.Fatalf("bad param code=%d stderr=%q", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"report", invalid, "accounts"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "E-EVAL-OPEN") {
		t.Fatalf("invalid ledger code=%d stderr=%q", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"report", "--from", "tomorrow", valid, "journal"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "orangecount report:") {
		t.Fatalf("provider error code=%d stderr=%q", code, stderr.String())
	}
	stderr.Reset()
	if code := runReport([]string{"--format", "json", valid, "accounts"}, failingWriter{}, &stderr); code != 1 {
		t.Fatalf("failing json writer code=%d stderr=%q", code, stderr.String())
	}
	stderr.Reset()
	if code := runReport([]string{"--format", "csv", valid, "accounts"}, failingWriter{}, &stderr); code != 1 {
		t.Fatalf("failing csv writer code=%d stderr=%q", code, stderr.String())
	}
	stderr.Reset()
	if code := runReport([]string{"--format", "text", valid, "accounts"}, failingWriter{}, &stderr); code != 1 {
		t.Fatalf("failing text writer code=%d stderr=%q", code, stderr.String())
	}
}

func TestRunReportHelpMentionsCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "orangecount report") {
		t.Fatalf("help code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}
