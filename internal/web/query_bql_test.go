// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package web

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orangecount/internal/ledger"
	"orangecount/internal/snapshot"
)

func bqlTestEvaluation(t *testing.T) ledger.Evaluation {
	t.Helper()
	built := snapshot.BuildWithOptions("../../testdata/fixtures/query/default-source.bean", snapshot.BuildOptions{Evaluation: ledger.EvalOptions{SemanticsProfile: ledger.V3}})
	if built.Err != nil || built.Snapshot == nil {
		t.Fatalf("fixture build failed: %v %v", built.Err, built.Diagnostics)
	}
	return built.Snapshot.Evaluation()
}

func TestEvaluateWebQueryClassicSelect(t *testing.T) {
	result, err := evaluateWebQuery("SELECT account, number FROM postings ORDER BY account", bqlTestEvaluation(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Columns) != 2 || result.Columns[0] != "account" || result.Columns[1] != "number" {
		t.Fatalf("columns=%v", result.Columns)
	}
	if len(result.Rows) != 2 {
		t.Fatalf("rows=%v", result.Rows)
	}
	if result.Rows[0]["account"] != "Assets:Cash" || fmt.Sprint(result.Rows[0]["number"]) != "-2" {
		t.Fatalf("row0=%v", result.Rows[0])
	}
	if result.Rows[1]["account"] != "Expenses:Food" || fmt.Sprint(result.Rows[1]["number"]) != "2" {
		t.Fatalf("row1=%v", result.Rows[1])
	}
}

func TestEvaluateWebQueryBalancesShorthand(t *testing.T) {
	result, err := evaluateWebQuery("BALANCES WHERE account ~ 'Assets'", bqlTestEvaluation(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Columns) != 2 || result.Columns[0] != "account" || result.Columns[1] != "position" {
		t.Fatalf("columns=%v", result.Columns)
	}
	if len(result.Rows) != 1 || result.Rows[0]["account"] != "Assets:Cash" {
		t.Fatalf("rows=%v", result.Rows)
	}
	if got := result.Rows[0]["position"]; got != "-2 USD" {
		t.Fatalf("position=%q", got)
	}
}

func TestEvaluateWebQueryJournalShorthand(t *testing.T) {
	result, err := evaluateWebQuery("JOURNAL 'Assets'", bqlTestEvaluation(t))
	if err != nil {
		t.Fatal(err)
	}
	wantColumns := []string{"date", "flag", "payee", "narration", "position", "balance"}
	if len(result.Columns) != len(wantColumns) {
		t.Fatalf("columns=%v", result.Columns)
	}
	for i, name := range wantColumns {
		if result.Columns[i] != name {
			t.Fatalf("column %d=%q want %q", i, result.Columns[i], name)
		}
	}
	if len(result.Rows) != 1 {
		t.Fatalf("rows=%v", result.Rows)
	}
	row := result.Rows[0]
	if row["date"] != "2000-01-02" || row["position"] != "-2 USD" {
		t.Fatalf("row=%v", row)
	}
	if got, ok := row["balance"].(string); !ok || !strings.Contains(got, "USD") {
		t.Fatalf("balance=%v", row["balance"])
	}
}

func TestEvaluateWebQuerySelectWithoutFrom(t *testing.T) {
	result, err := evaluateWebQuery("SELECT sum(cost(position))", bqlTestEvaluation(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Columns) != 1 || len(result.Rows) != 1 {
		t.Fatalf("result=%v", result)
	}
	// The fixture has no cost specs, so summing cost(position) yields an empty
	// inventory, which the table shape flattens to an empty string.
	if got, ok := result.Rows[0][result.Columns[0]].(string); !ok || got != "" {
		t.Fatalf("value=%v", result.Rows[0][result.Columns[0]])
	}
}

func TestEvaluateWebQueryFormatsPositionAndAmount(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	text := "2000-01-01 open Assets:Broker AAPL\n" +
		"2000-01-01 open Assets:Cash USD\n" +
		"2000-01-02 * \"buy\"\n" +
		"  Assets:Broker 10 AAPL {150 USD}\n" +
		"  Assets:Cash -1500 USD\n"
	if err := os.WriteFile(entry, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	built := snapshot.BuildWithOptions(entry, snapshot.BuildOptions{Evaluation: ledger.EvalOptions{SemanticsProfile: ledger.V3}})
	if built.Err != nil || built.Snapshot == nil {
		t.Fatalf("build failed: %v %v", built.Err, built.Diagnostics)
	}
	evaluation := built.Snapshot.Evaluation()

	position, err := evaluateWebQuery("SELECT position FROM postings WHERE account = 'Assets:Broker'", evaluation)
	if err != nil {
		t.Fatal(err)
	}
	if got := position.Rows[0]["position"]; got != "10 AAPL {150 USD}" {
		t.Fatalf("position=%q", got)
	}
	amount, err := evaluateWebQuery("SELECT position AS p FROM postings WHERE account = 'Assets:Cash'", evaluation)
	if err != nil {
		t.Fatal(err)
	}
	if got := amount.Rows[0]["p"]; got != "-1500 USD" {
		t.Fatalf("amount=%v", got)
	}
	number, err := evaluateWebQuery("SELECT number AS n FROM postings WHERE account = 'Assets:Cash'", evaluation)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(number.Rows[0]["n"]); got != "-1500" {
		t.Fatalf("number=%v", got)
	}
}

func TestEvaluateWebQueryRejectsInvalidSyntax(t *testing.T) {
	if _, err := evaluateWebQuery("SELEC nonsense FROM", bqlTestEvaluation(t)); err == nil {
		t.Fatal("expected error for invalid syntax")
	}
}
