// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"orangecount/internal/report"
	"orangecount/internal/snapshot"
)

func runDoctor(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "text", "output format (text or json)")
	configFlag := fs.String("config", "", "price route config file (defaults to orangecount.prices.json next to the ledger if present)")
	buildOptions := buildOptionsFlag(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "text" && *format != "json" {
		fmt.Fprintf(stderr, "orangecount doctor: unsupported format %q (expected text or json)\n", *format)
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "orangecount doctor: expected exactly one entry ledger path")
		return 2
	}

	entry := fs.Arg(0)
	configPath := discoverRouteConfig(*configFlag, filepath.Dir(entry))

	result := snapshot.BuildWithOptions(entry, *buildOptions)
	if result.Snapshot == nil || result.Err != nil {
		if len(result.Diagnostics) > 0 {
			_ = renderDiagnostics(stderr, "en", false, result.Diagnostics)
		}
		if result.Err != nil {
			fmt.Fprintf(stderr, "orangecount doctor: %v\n", result.Err)
		} else {
			fmt.Fprintln(stderr, "orangecount doctor: ledger has no valid snapshot")
		}
		return 1
	}

	rep := report.BuildDoctorReport(result.Snapshot.Evaluation(), configPath, time.Now())

	if *format == "json" {
		encoder := json.NewEncoder(stdout)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(rep); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	} else if err := renderDoctorHuman(stdout, rep); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	if rep.ErrorCount > 0 || hasDiagnosticErrors(result.Diagnostics) {
		return 1
	}
	return 0
}

func renderDoctorHuman(w io.Writer, rep report.DoctorReport) error {
	var err error
	line := func(format string, args ...any) {
		if err != nil {
			return
		}
		_, err = fmt.Fprintf(w, format, args...)
	}

	line("Status: %s\n", rep.Status)
	line("Checked At: %s\n", rep.CheckedAt)
	line("\nErrors/Warnings: %d errors, %d warnings\n", rep.ErrorCount, rep.WarningCount)

	line("\nMissing Prices (%d)\n", len(rep.MissingPrices))
	if len(rep.MissingPrices) == 0 {
		line("  (none)\n")
	}
	for _, commodity := range rep.MissingPrices {
		line("  - %s\n", commodity)
	}

	line("\nStale Prices (%d)\n", len(rep.StalePrices))
	if len(rep.StalePrices) == 0 {
		line("  (none)\n")
	}
	for _, issue := range rep.StalePrices {
		pair := issue.Commodity
		if issue.QuoteCurrency != "" {
			pair += "/" + issue.QuoteCurrency
		}
		detail := fmt.Sprintf("  - %s", pair)
		if issue.LastPrice != "" {
			detail += " last=" + issue.LastPrice
		}
		if issue.LastDate != "" {
			detail += " date=" + issue.LastDate
		}
		if issue.AgeDays != nil {
			detail += fmt.Sprintf(" age=%dd", *issue.AgeDays)
		}
		detail += fmt.Sprintf(" max=%dd", issue.MaxAgeDays)
		if issue.Source != "" {
			detail += " source=" + issue.Source
		}
		line("%s\n", detail)
	}

	line("\nInactive Zero Accounts (%d)\n", len(rep.InactiveZeroAccounts))
	if len(rep.InactiveZeroAccounts) == 0 {
		line("  (none)\n")
	}
	for _, issue := range rep.InactiveZeroAccounts {
		detail := fmt.Sprintf("  - %s", issue.Account)
		if issue.Opened != "" {
			detail += " opened=" + issue.Opened
		}
		if issue.LastEntryDate != "" {
			detail += " last_entry=" + issue.LastEntryDate
		}
		detail += fmt.Sprintf(" days_since_last_entry=%d", issue.DaysSinceLastEntry)
		line("%s\n", detail)
	}

	line("\nDuplicate Candidates (%d)\n", len(rep.DuplicateCandidates))
	if len(rep.DuplicateCandidates) == 0 {
		line("  (none)\n")
	}
	for _, issue := range rep.DuplicateCandidates {
		detail := fmt.Sprintf("  - %s", issue.Date)
		if issue.Payee != "" {
			detail += " " + issue.Payee
		}
		if issue.Narration != "" {
			detail += " " + issue.Narration
		}
		if issue.Amount != "" {
			detail += " " + issue.Amount
			if issue.Currency != "" {
				detail += " " + issue.Currency
			}
		}
		detail += fmt.Sprintf(" x%d", issue.Count)
		if len(issue.Accounts) > 0 {
			detail += " [" + strings.Join(issue.Accounts, ", ") + "]"
		}
		line("%s\n", detail)
	}

	line("\nSuggestions (%d)\n", len(rep.Suggestions))
	for _, suggestion := range rep.Suggestions {
		line("  - %s\n", suggestion)
	}
	return err
}
