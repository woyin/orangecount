// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package main

import (
	"encoding/json"
	stderrors "errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"orangecount/internal/diagnostic"
	"orangecount/internal/report"
	"orangecount/internal/snapshot"
)

func runReport(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	buildOptions := buildOptionsFlag(fs)
	locale := fs.String("locale", "en", "diagnostic display locale (en or zh-CN)")
	format := fs.String("format", "json", "report format (json, csv or text)")
	jsonOutput := fs.Bool("json", false, "alias for --format json")
	csvOutput := fs.Bool("csv", false, "alias for --format csv")
	textOutput := fs.Bool("text", false, "alias for --format text")
	from := fs.String("from", "", "journal start date (YYYY-MM-DD, inclusive)")
	to := fs.String("to", "", "journal end date (YYYY-MM-DD, inclusive)")
	asOf := fs.String("as-of", "", "holdings as-of date (YYYY-MM-DD)")
	fs.StringVar(asOf, "as_of", "", "alias for --as-of")
	valuation := fs.String("valuation", "", "holdings valuation (at-cost or market-value)")
	currency := fs.String("currency", "", "holdings display currency")
	aggregation := fs.String("aggregation", "", "holdings aggregation (all, by_account, by_currency, by_root_account, by_cost_currency, by_commodity)")
	account := fs.String("account", "", "account subtree filter")
	filter := fs.String("filter", "", "FQL text filter")
	period := fs.String("period", "", "period filter (all, year, quarter, month)")
	timeFilter := fs.String("time", "", "time filter (all, YYYY, YYYY-MM, YYYY-Qn)")
	excludeCash := fs.Bool("exclude-cash", false, "portfolio: exclude report-currency cash positions")
	fallback := fs.String("fallback", "", "portfolio price fallback (none or cost)")
	targets := fs.String("targets", "", "portfolio asset-class targets (Class=Weight, repeatable pairs)")
	var rawParams []string
	fs.Func("param", "report parameter key=value (repeatable)", func(value string) error {
		rawParams = append(rawParams, value)
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *locale != "en" && *locale != "zh-CN" {
		fmt.Fprintf(stderr, "orangecount: unsupported locale %q\n", *locale)
		return 2
	}
	selectedFormat, ok := selectReportFormat(*format, *jsonOutput, *csvOutput, *textOutput, stderr)
	if !ok {
		return 2
	}
	if fs.NArg() != 2 {
		fmt.Fprintln(stderr, "orangecount report: expected an entry ledger path and a report name")
		return 2
	}
	entry, name := resolveReportArgs(fs.Arg(0), fs.Arg(1))
	if !knownCoreReport(name) {
		fmt.Fprintf(stderr, "orangecount report: unknown report %q\n", name)
		return 2
	}
	flagValues := map[string]string{
		"from":        *from,
		"to":          *to,
		"as_of":       *asOf,
		"valuation":   *valuation,
		"currency":    *currency,
		"aggregation": *aggregation,
		"account":     *account,
		"filter":      *filter,
		"period":      *period,
		"time":        *timeFilter,
		"fallback":    *fallback,
		"targets":     *targets,
	}
	if *excludeCash {
		flagValues["exclude_cash"] = "true"
	}
	params, ok := reportParams(rawParams, flagValues, stderr)
	if !ok {
		return 2
	}
	result := snapshot.BuildWithOptions(entry, *buildOptions)
	if result.Snapshot == nil || result.Err != nil || hasDiagnosticErrors(result.Diagnostics) {
		if err := diagnostic.RenderHuman(stderr, result.Diagnostics, *locale); err != nil {
			return 1
		}
		return 1
	}
	registry, err := report.NewCoreRegistry(result.Snapshot.Evaluation())
	if err != nil {
		fmt.Fprintf(stderr, "orangecount report: %s\n", err)
		return 1
	}
	value, err := registry.Build(report.Request{Report: name, Params: params})
	if err != nil {
		fmt.Fprintf(stderr, "orangecount report: %s\n", err)
		if stderrors.Is(err, report.ErrUnknownReport) {
			return 2
		}
		return 1
	}
	return writeReport(stdout, stderr, value, selectedFormat)
}

func selectReportFormat(format string, jsonOutput, csvOutput, textOutput bool, stderr io.Writer) (string, bool) {
	selected := 0
	if jsonOutput {
		selected++
	}
	if csvOutput {
		selected++
	}
	if textOutput {
		selected++
	}
	if selected > 1 {
		fmt.Fprintln(stderr, "orangecount report: --json, --csv and --text cannot be combined")
		return "", false
	}
	switch {
	case jsonOutput:
		format = "json"
	case csvOutput:
		format = "csv"
	case textOutput:
		format = "text"
	}
	if format != "json" && format != "csv" && format != "text" {
		fmt.Fprintf(stderr, "orangecount report: unsupported format %q\n", format)
		return "", false
	}
	return format, true
}

func resolveReportArgs(first, second string) (entry, name string) {
	entry, name = first, strings.ToLower(strings.TrimSpace(second))
	if !knownCoreReport(name) {
		firstCandidate := strings.ToLower(strings.TrimSpace(first))
		if knownCoreReport(firstCandidate) {
			return second, firstCandidate
		}
	}
	return entry, name
}

func knownCoreReport(name string) bool {
	for _, id := range report.CoreReportIDs() {
		if id == name {
			return true
		}
	}
	return false
}

func reportParams(rawParams []string, flagValues map[string]string, stderr io.Writer) (map[string]string, bool) {
	params := make(map[string]string, len(rawParams)+len(flagValues))
	for _, raw := range rawParams {
		key, value, found := strings.Cut(raw, "=")
		key = strings.TrimSpace(key)
		if !found || key == "" {
			fmt.Fprintf(stderr, "orangecount report: invalid --param %q (expected key=value)\n", raw)
			return nil, false
		}
		params[key] = value
	}
	for key, value := range flagValues {
		if value != "" {
			params[key] = value
		}
	}
	return params, true
}

func writeReport(stdout, stderr io.Writer, value report.Report, format string) int {
	switch format {
	case "csv":
		for index, table := range value.Tables {
			if index > 0 {
				if _, err := fmt.Fprintln(stdout); err != nil {
					fmt.Fprintln(stderr, err)
					return 1
				}
			}
			if err := table.WriteCSV(stdout); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
		}
		return 0
	case "text":
		for index, table := range value.Tables {
			if index > 0 {
				if _, err := fmt.Fprintln(stdout); err != nil {
					fmt.Fprintln(stderr, err)
					return 1
				}
			}
			if err := table.WriteText(stdout); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
		}
		return 0
	default:
		encoder := json.NewEncoder(stdout)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(value); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
}
