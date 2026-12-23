// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"orangecount/internal/authoring"
	"orangecount/internal/pricebatch"
	"orangecount/internal/pricesource"
	"orangecount/internal/snapshot"
)

func splitCommodityList(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	commodities := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			commodities = append(commodities, trimmed)
		}
	}
	return commodities
}

func runPriceBackfill(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("price backfill", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fromFlag := fs.String("from", "", "start date YYYY-MM-DD (required)")
	toFlag := fs.String("to", "", "end date YYYY-MM-DD (default: today)")
	freqFlag := fs.String("freq", pricebatch.DefaultBackfillFreq, "sample frequency: weekly, monthly, or daily")
	commoditiesFlag := fs.String("commodities", "", "comma-separated commodities to backfill (default: every routed holding)")
	configFlag := fs.String("config", "", "price route config file (defaults to orangecount.prices.json next to ledger)")
	targetFlag := fs.String("target", "", "override target ledger file in the include graph")
	concurrencyFlag := fs.Int("concurrency", 0, "override concurrent range lookups (1..16)")
	endpointFlag := fs.String("endpoint", "", "override online price source endpoint (for tests or local mirrors)")
	dryRunFlag := fs.Bool("dry-run", false, "preview the backfill plan without writing to the ledger (default when --apply is omitted)")
	applyFlag := fs.Bool("apply", false, "atomically append the previewed backfill block to the target ledger file")
	snapshotIDFlag := fs.String("snapshot-id", "", "snapshot ID required with --apply")
	expectedDirectiveFlag := fs.String("expected-directive", "", "canonical directive block from dry-run; required with --apply")
	sortTargetFlag := fs.Bool("sort-target", false, "sort and deduplicate price directives in the target file")
	jsonFlag := fs.Bool("json", false, "output JSON")
	buildOpts := buildOptionsFlag(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "orangecount price backfill: expected entry ledger path")
		return 2
	}
	if *dryRunFlag && *applyFlag {
		fmt.Fprintln(stderr, "orangecount price backfill: --dry-run and --apply cannot be combined")
		return 2
	}

	fromText := strings.TrimSpace(*fromFlag)
	if fromText == "" {
		fmt.Fprintln(stderr, "orangecount price backfill: --from is required")
		return 2
	}
	if _, err := time.Parse("2006-01-02", fromText); err != nil {
		fmt.Fprintf(stderr, "orangecount price backfill: invalid --from %q: expected YYYY-MM-DD\n", fromText)
		return 2
	}
	toText := strings.TrimSpace(*toFlag)
	if toText == "" {
		toText = time.Now().Format("2006-01-02")
	}
	if _, err := time.Parse("2006-01-02", toText); err != nil {
		fmt.Fprintf(stderr, "orangecount price backfill: invalid --to %q: expected YYYY-MM-DD\n", toText)
		return 2
	}
	if fromText > toText {
		fmt.Fprintln(stderr, "orangecount price backfill: --from must not be after --to")
		return 2
	}
	freq := strings.ToLower(strings.TrimSpace(*freqFlag))
	if freq == "" {
		freq = pricebatch.DefaultBackfillFreq
	}
	switch freq {
	case pricesource.SampleDaily, pricesource.SampleWeekly, pricesource.SampleMonthly:
	default:
		fmt.Fprintf(stderr, "orangecount price backfill: invalid --freq %q: expected weekly, monthly, or daily\n", *freqFlag)
		return 2
	}
	if *concurrencyFlag < 0 || *concurrencyFlag > 16 {
		fmt.Fprintln(stderr, "orangecount price backfill: --concurrency must be between 1 and 16")
		return 2
	}

	snapshotID := strings.TrimSpace(*snapshotIDFlag)
	expectedDirective := strings.TrimSpace(*expectedDirectiveFlag)
	if *applyFlag && snapshotID == "" {
		fmt.Fprintln(stderr, "orangecount price backfill: --snapshot-id is required with --apply")
		return 2
	}

	entry := fs.Arg(0)
	configPath := discoverRouteConfig(*configFlag, filepath.Dir(entry))
	if configPath == "" {
		fmt.Fprintf(stderr, "orangecount price backfill: route config is required: pass --config or place %s next to the ledger\n", pricesource.RouteConfigFilename)
		return 1
	}
	config, err := pricesource.LoadRouteConfigFile(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price backfill: load price route config %s: %v\n", configPath, err)
		return 1
	}

	store, built, code := loadPriceStore(entry, stderr, buildOpts)
	if code != 0 {
		return code
	}
	if *applyFlag && built.Snapshot.ID != snapshotID {
		fmt.Fprintf(stderr, "orangecount price backfill: snapshot changed: expected %s, current %s\n", snapshotID, built.Snapshot.ID)
		return 1
	}

	target, err := resolveBatchTarget(built.Snapshot, *targetFlag, config.Target)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price backfill: %v\n", err)
		return 1
	}

	concurrency := config.Concurrency
	if *concurrencyFlag > 0 {
		concurrency = *concurrencyFlag
	}

	plan, err := pricebatch.BuildBackfillPlan(context.Background(), built.Snapshot.Evaluation(), config, pricebatch.BackfillOptions{
		FromDate:    fromText,
		ToDate:      toText,
		Freq:        freq,
		Commodities: splitCommodityList(*commoditiesFlag),
		Concurrency: concurrency,
		Endpoint:    strings.TrimSpace(*endpointFlag),
	})
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price backfill: %v\n", err)
		return 1
	}
	directive := strings.TrimSpace(plan.Directive)
	if *applyFlag && len(plan.Quotes) > 0 && expectedDirective == "" {
		fmt.Fprintln(stderr, "orangecount price backfill: --expected-directive is required with --apply to bind previewed quotes")
		return 2
	}

	// A sort-only request must still revalidate the ledger before writing.
	sortChanged := false
	var sortedContent string
	if *sortTargetFlag {
		content, readErr := targetFileContent(built.Snapshot, target)
		if readErr != nil {
			fmt.Fprintf(stderr, "orangecount price backfill: %v\n", readErr)
			return 1
		}
		sortedContent = pricebatch.SortAndDedupPriceFile(content)
		sortChanged = sortedContent != content
	}

	if *applyFlag {
		if len(plan.Quotes) == 0 && !(*sortTargetFlag && sortChanged) {
			fmt.Fprintln(stderr, "orangecount price backfill: no candidate quotes to apply")
			return 1
		}
		currentID := snapshotID
		backup := ""
		if len(plan.Quotes) > 0 {
			if directive != expectedDirective {
				fmt.Fprintln(stderr, "orangecount price backfill: quotes changed since preview, expected-directive does not match")
				return 1
			}
			newID, publishedBackup, publishErr := publishPriceBatch(store, currentID, target, plan.Quotes)
			if publishErr != nil {
				fmt.Fprintf(stderr, "orangecount price backfill: %v\n", publishErr)
				return 1
			}
			currentID = newID
			backup = publishedBackup
		}
		if *sortTargetFlag {
			reloaded := store.Reload(entry, snapshotBuildOptions(buildOpts))
			if reloaded.Snapshot == nil {
				fmt.Fprintln(stderr, "orangecount price backfill: ledger has no valid snapshot after append")
				return 1
			}
			content, readErr := targetFileContent(reloaded.Snapshot, target)
			if readErr != nil {
				fmt.Fprintf(stderr, "orangecount price backfill: %v\n", readErr)
				return 1
			}
			sorted := pricebatch.SortAndDedupPriceFile(content)
			if sorted != content {
				change, changeErr := authoring.Replace(target, []byte(sorted))
				if changeErr != nil {
					fmt.Fprintf(stderr, "orangecount price backfill: %v\n", changeErr)
					return 1
				}
				writer, writerErr := authoring.NewWriter(store)
				if writerErr != nil {
					fmt.Fprintf(stderr, "orangecount price backfill: %v\n", writerErr)
					return 1
				}
				result, publishErr := writer.Publish(currentID, change)
				if publishErr != nil {
					if len(result.Build.Diagnostics) > 0 {
						_ = renderDiagnostics(stderr, "en", false, result.Build.Diagnostics)
					}
					fmt.Fprintf(stderr, "orangecount price backfill: sort target: %v\n", publishErr)
					return 1
				}
				currentID = result.Build.Snapshot.ID
				backup = result.Backup
				sortChanged = true
			} else {
				sortChanged = false
			}
		}
		payload := struct {
			Published   bool                         `json:"published"`
			SnapshotID  string                       `json:"snapshot_id"`
			Backup      string                       `json:"backup"`
			Target      string                       `json:"target"`
			From        string                       `json:"from"`
			To          string                       `json:"to"`
			Freq        string                       `json:"freq"`
			Commodities []string                     `json:"commodities"`
			Count       int                          `json:"count"`
			Directive   string                       `json:"directive"`
			Quotes      []pricesource.Quote          `json:"quotes"`
			Skipped     []pricebatch.BackfillSkip    `json:"skipped"`
			Failed      []pricebatch.BackfillFailure `json:"failed"`
			SortTarget  bool                         `json:"sort_target"`
			SortChanged bool                         `json:"sort_changed"`
		}{
			Published:   true,
			SnapshotID:  currentID,
			Backup:      backup,
			Target:      target,
			From:        plan.FromDate,
			To:          plan.ToDate,
			Freq:        plan.Freq,
			Commodities: plan.Commodities,
			Count:       len(plan.Quotes),
			Directive:   directive,
			Quotes:      plan.Quotes,
			Skipped:     plan.Skipped,
			Failed:      plan.Failed,
			SortTarget:  *sortTargetFlag,
			SortChanged: sortChanged,
		}
		if err := writePriceJSON(stdout, payload); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}

	if *jsonFlag {
		payload := struct {
			DryRun      bool                         `json:"dry_run"`
			SnapshotID  string                       `json:"snapshot_id"`
			Target      string                       `json:"target"`
			From        string                       `json:"from"`
			To          string                       `json:"to"`
			Freq        string                       `json:"freq"`
			Commodities []string                     `json:"commodities"`
			Count       int                          `json:"count"`
			Directive   string                       `json:"directive"`
			Quotes      []pricesource.Quote          `json:"quotes"`
			Skipped     []pricebatch.BackfillSkip    `json:"skipped"`
			Failed      []pricebatch.BackfillFailure `json:"failed"`
			SortTarget  bool                         `json:"sort_target"`
			SortChanged bool                         `json:"sort_changed"`
		}{
			DryRun:      true,
			SnapshotID:  built.Snapshot.ID,
			Target:      target,
			From:        plan.FromDate,
			To:          plan.ToDate,
			Freq:        plan.Freq,
			Commodities: plan.Commodities,
			Count:       len(plan.Quotes),
			Directive:   directive,
			Quotes:      plan.Quotes,
			Skipped:     plan.Skipped,
			Failed:      plan.Failed,
			SortTarget:  *sortTargetFlag,
			SortChanged: sortChanged,
		}
		if err := writePriceJSON(stdout, payload); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}

	if directive != "" {
		fmt.Fprintln(stdout, directive)
	} else {
		fmt.Fprintln(stdout, "No new price updates.")
	}
	if *sortTargetFlag {
		fmt.Fprintf(stdout, "Sort target: %s (changed: %t)\n", target, sortChanged)
	}
	fmt.Fprintf(stdout, "\nTarget: %s | Snapshot: %s | Range: %s..%s (%s) | Commodities: %d | Updates: %d | Skipped: %d | Failed: %d\n",
		target, built.Snapshot.ID, plan.FromDate, plan.ToDate, plan.Freq, len(plan.Commodities), len(plan.Quotes), len(plan.Skipped), len(plan.Failed))
	for _, f := range plan.Failed {
		fmt.Fprintf(stdout, "FAILED %s (%s): %s\n", f.Base, f.Source, f.Error)
	}
	return 0
}

// targetFileContent returns the current on-disk bytes of a graph display path.
func targetFileContent(current *snapshot.Snapshot, target string) (string, error) {
	graph := current.Graph()
	if graph == nil {
		return "", fmt.Errorf("no source graph")
	}
	id, ok := graph.FileIDForDisplayPath(target)
	if !ok {
		return "", fmt.Errorf("target file %q is not in the ledger include graph", target)
	}
	file := graph.File(id)
	if file == nil {
		return "", fmt.Errorf("target file %q is unavailable", target)
	}
	return string(file.Data), nil
}

// snapshotBuildOptions normalizes nil build options to the default evaluation.
func snapshotBuildOptions(options *snapshot.BuildOptions) snapshot.BuildOptions {
	if options != nil {
		return *options
	}
	return snapshot.BuildOptions{}
}
