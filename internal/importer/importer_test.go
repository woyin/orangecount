// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package importer

import (
	"strings"
	"testing"
)

func TestBeancountImporterPassesStandardSourceThrough(t *testing.T) {
	const source = "2000-01-01 open Assets:Cash USD\n2000-01-02 * \"seed\"\n  Assets:Cash 1 USD\n  Equity:Imported -1 USD\n"
	result, err := Beancount{}.Import(Input{Path: "ledger.bean", Content: source})
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := result.CanonicalSource()
	if err != nil || rendered != source {
		t.Fatalf("rendered=%q err=%v want %q", rendered, err, source)
	}
	if (Beancount{}).Detect(DetectInput{Path: "notes.txt"}) {
		t.Fatal("beancount accepted an unrelated extension")
	}
}

func TestCSVImporterPreservesHistoricalRenderingAndAllOrNothing(t *testing.T) {
	const content = "date,payee,account,amount,currency,narration\n2000-01-03,Cafe,Assets:Cash,5,USD,Lunch\n"
	result, err := CSV{}.Import(Input{Path: "bank.csv", Content: content, Mapping: map[string]string{"offset_account": "Equity:Imported"}})
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := result.CanonicalSource()
	if err != nil {
		t.Fatal(err)
	}
	const want = "2000-01-03 * \"Cafe\" \"Lunch\"\n  Assets:Cash 5 USD\n  Equity:Imported -5 USD\n"
	if rendered != want {
		t.Fatalf("rendered=%q want %q", rendered, want)
	}
	result, err = CSV{}.Import(Input{
		Path:       "bank.csv",
		Content:    content,
		DateLayout: "%G-W%V-%u",
	})
	if err == nil || result.Source != "" {
		t.Fatalf("mismatched layout accepted: result=%+v err=%v", result, err)
	}
	badBatch := "date,account,amount\n2000-01-03,Assets:Cash,5\n2000-01-04,Assets:Cash,nope\n"
	if _, err := ConvertCSV(badBatch, nil, ""); err == nil || !strings.Contains(err.Error(), "CSV row 3") {
		t.Fatalf("bad batch err=%v", err)
	}
}
