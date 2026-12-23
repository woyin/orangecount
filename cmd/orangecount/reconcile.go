// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"orangecount/internal/importer"
	"orangecount/internal/reconcile"
	"orangecount/internal/snapshot"
)

func runReconcile(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("reconcile", flag.ContinueOnError)
	fs.SetOutput(stderr)
	buildOptions := buildOptionsFlag(fs)
	format := fs.String("format", "text", "output format (text or json)")
	window := fs.Int("window", 2, "date matching window in days (default 2)")
	accountFilter := fs.String("account", "", "optional account substring filter for ledger matching and extra detection")
	fromDate := fs.String("from", "", "optional inclusive start date (YYYY-MM-DD)")
	toDate := fs.String("to", "", "optional inclusive end date (YYYY-MM-DD)")
	excludeCardPassthrough := fs.Bool("exclude-card-passthrough", false, "defer all wallet credit-card passthrough items even outside supplied card periods")
	onlyMissing := fs.Bool("only-missing", false, "in text format, omit matched details and focus on summary, deduped count, missing, and extra items")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	fmtMode := strings.ToLower(strings.TrimSpace(*format))
	if fmtMode != "text" && fmtMode != "json" {
		fmt.Fprintf(stderr, "orangecount reconcile: unsupported format %q (expected text or json)\n", *format)
		return 2
	}
	if *window < 0 {
		fmt.Fprintln(stderr, "orangecount reconcile: --window must be non-negative")
		return 2
	}
	if fs.NArg() < 2 {
		fmt.Fprintln(stderr, "orangecount reconcile: expected <entry.bean> and at least one statement file")
		return 2
	}

	entryPath := fs.Arg(0)
	statementPaths := fs.Args()[1:]

	built := snapshot.BuildWithOptions(entryPath, *buildOptions)
	if built.Snapshot == nil || built.Err != nil {
		if built.Err != nil {
			fmt.Fprintf(stderr, "orangecount reconcile: %v\n", built.Err)
		} else {
			fmt.Fprintln(stderr, "orangecount reconcile: ledger has no valid snapshot")
		}
		return 1
	}

	registry := importer.NewCoreRegistry()
	sources := make([]reconcile.Source, 0, len(statementPaths))
	for _, stmtPath := range statementPaths {
		raw, err := os.ReadFile(stmtPath)
		if err != nil {
			fmt.Fprintf(stderr, "orangecount reconcile: read %s: %v\n", stmtPath, err)
			return 2
		}
		content := string(raw)
		adapter, err := registry.Detect(importer.DetectInput{Path: stmtPath, Content: content})
		if err != nil {
			fmt.Fprintf(stderr, "orangecount reconcile: detect %s: %v\n", stmtPath, err)
			return 2
		}
		res, err := registry.Convert(adapter.Descriptor().ID, importer.Input{Path: stmtPath, Content: content})
		if err != nil {
			fmt.Fprintf(stderr, "orangecount reconcile: parse %s (%s): %v\n", stmtPath, adapter.Descriptor().ID, err)
			return 1
		}
		sources = append(sources, reconcile.Source{
			Path:      filepath.Base(stmtPath),
			AdapterID: adapter.Descriptor().ID,
			Entries:   res.Entries,
		})
	}

	report := reconcile.Reconcile(built.Snapshot.Evaluation(), sources, reconcile.Options{
		DateWindowDays:         *window,
		AccountFilter:          strings.TrimSpace(*accountFilter),
		From:                   strings.TrimSpace(*fromDate),
		To:                     strings.TrimSpace(*toDate),
		ExcludeCardPassthrough: *excludeCardPassthrough,
	})

	if fmtMode == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			fmt.Fprintf(stderr, "orangecount reconcile: encode json: %v\n", err)
			return 1
		}
		return 0
	}

	writeReconcileText(stdout, report, *onlyMissing)
	return 0
}

func writeReconcileText(w io.Writer, rep reconcile.Report, onlyMissing bool) {
	s := rep.Summary
	fmt.Fprintf(w, "Reconcile Summary (%s .. %s)\n", s.DateRangeFrom, s.DateRangeTo)
	fmt.Fprintf(w, "  Raw statement items:    %d\n", s.TotalRawItems)
	fmt.Fprintf(w, "  Cross-channel deduped:  %d\n", s.CrossChannelDeduped)
	fmt.Fprintf(w, "  Unique statement items: %d\n", s.UniqueStatementItems)
	fmt.Fprintf(w, "  Matched in ledger:      %d\n", s.MatchedCount)
	fmt.Fprintf(w, "  Offset refunds (0-net): %d\n", s.OffsetRefundCount)
	fmt.Fprintf(w, "  Amount diff hints:      %d\n", s.AmountDiffCount)
	fmt.Fprintf(w, "  Deferred (unbilled):    %d\n", s.DeferredCount)
	fmt.Fprintf(w, "  Missing in ledger:      %d\n", s.MissingCount)
	fmt.Fprintf(w, "  Extra in ledger:        %d\n", s.ExtraCount)

	if len(rep.AmountDiffs) > 0 {
		fmt.Fprintf(w, "\nAmount Diff Hints (%d)\n", len(rep.AmountDiffs))
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "STMT_DATE\tSTMT_AMT\tLEDGER_AMT\tDIFF\tSTMT_DESC\tLEDGER_DESC")
		for _, d := range rep.AmountDiffs {
			sDesc := strings.TrimSpace(strings.TrimSpace(d.Statement.Payee) + " " + strings.TrimSpace(d.Statement.Narration))
			lDesc := strings.TrimSpace(strings.TrimSpace(d.LedgerPayee) + " " + strings.TrimSpace(d.LedgerNarration))
			fmt.Fprintf(tw, "%s\t%s %s\t%s %s\t%s\t%s\t%s\n",
				d.Statement.Date, d.Statement.Amount, d.Currency, d.LedgerAmount, d.Currency, d.Diff, sDesc, lDesc)
		}
		_ = tw.Flush()
	}

	if len(rep.Missing) > 0 {
		fmt.Fprintf(w, "\nMissing in Ledger (%d)\n", len(rep.Missing))
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "DATE\tDIR\tAMOUNT\tCHANNEL\tMETHOD\tPAYEE / NARRATION")
		for _, item := range rep.Missing {
			ch := item.AdapterID
			if len(item.MergedFrom) > 1 {
				ch = strings.Join(item.MergedFrom, "+")
			}
			desc := strings.TrimSpace(strings.TrimSpace(item.Payee) + " " + strings.TrimSpace(item.Narration))
			fmt.Fprintf(tw, "%s\t%s\t%s %s\t%s\t%s\t%s\n",
				item.Date, item.Direction, item.Amount, item.Currency, ch, item.PaymentMethod, desc)
		}
		_ = tw.Flush()
	}

	if !onlyMissing && len(rep.Matched) > 0 {
		fmt.Fprintf(w, "\nMatched in Ledger (%d)\n", len(rep.Matched))
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "STMT_DATE\tLEDGER_DATE\tDELTA\tAMOUNT\tCHANNEL\tLEDGER_DESC")
		for _, m := range rep.Matched {
			desc := strings.TrimSpace(strings.TrimSpace(m.LedgerPayee) + " " + strings.TrimSpace(m.LedgerNarration))
			fmt.Fprintf(tw, "%s\t%s\t%+dd\t%s %s\t%s\t%s\n",
				m.Statement.Date, m.LedgerDate, m.DateDeltaDays, m.Statement.Amount, m.Statement.Currency, m.Statement.AdapterID, desc)
		}
		_ = tw.Flush()
	}

	if len(rep.Extra) > 0 {
		fmt.Fprintf(w, "\nExtra in Ledger (%d)\n", len(rep.Extra))
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "DATE\tAMOUNT\tACCOUNTS\tPAYEE / NARRATION")
		for _, ex := range rep.Extra {
			desc := strings.TrimSpace(strings.TrimSpace(ex.Payee) + " " + strings.TrimSpace(ex.Narration))
			fmt.Fprintf(tw, "%s\t%s %s\t%s\t%s\n",
				ex.Date, ex.Amount, ex.Currency, strings.Join(ex.Accounts, ","), desc)
		}
		_ = tw.Flush()
	}
}
