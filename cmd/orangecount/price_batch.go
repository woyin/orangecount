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
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"orangecount/internal/ledger"
	"orangecount/internal/pricebatch"
	"orangecount/internal/pricesource"
	"orangecount/internal/snapshot"
)

type priceBatchCandidate struct {
	Commodity string                       `json:"commodity"`
	Quote     pricesource.Quote            `json:"quote"`
	Source    string                       `json:"source"`
	Cache     pricesource.CacheDiagnostics `json:"cache"`
}

type priceBatchSkipped struct {
	Commodity string `json:"commodity"`
	Quote     string `json:"quote,omitempty"`
	Source    string `json:"source,omitempty"`
	Reason    string `json:"reason"`
}

type priceBatchFailed struct {
	Commodity string `json:"commodity"`
	Quote     string `json:"quote,omitempty"`
	Source    string `json:"source,omitempty"`
	Error     string `json:"error"`
}

func discoverRouteConfig(explicit, entryDir string) string {
	if p := strings.TrimSpace(explicit); p != "" {
		return p
	}
	if strings.TrimSpace(entryDir) == "" {
		return ""
	}
	candidate := filepath.Join(entryDir, pricesource.RouteConfigFilename)
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate
	}
	return ""
}

func runPriceStatus(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("price status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configFlag := fs.String("config", "", "price route config file (defaults to orangecount.prices.json next to ledger if present)")
	dateFlag := fs.String("date", "", "as-of date YYYY-MM-DD (default: today)")
	quoteFlag := fs.String("quote", "", "override default quote currency")
	maxAgeFlag := fs.Int("max-age-days", -1, "override stale threshold in days (default: config max_age_days or 3)")
	jsonFlag := fs.Bool("json", false, "output JSON instead of a table")
	buildOpts := buildOptionsFlag(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "orangecount price status: expected entry ledger path")
		return 2
	}
	entry := fs.Arg(0)
	asOf := strings.TrimSpace(*dateFlag)
	if asOf == "" {
		asOf = time.Now().Format("2006-01-02")
	}

	var config *pricesource.RouteConfig
	configPath := discoverRouteConfig(*configFlag, filepath.Dir(entry))
	if configPath != "" {
		loaded, err := pricesource.LoadRouteConfigFile(configPath)
		if err != nil {
			fmt.Fprintf(stderr, "orangecount price status: load price route config %s: %v\n", configPath, err)
			return 1
		}
		config = loaded
	}

	_, built, code := loadPriceStore(entry, stderr, buildOpts)
	if code != 0 {
		return code
	}

	report, err := pricebatch.EvaluateStatus(built.Snapshot.Evaluation(), config, asOf, *quoteFlag, *maxAgeFlag)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price status: %v\n", err)
		return 1
	}

	if *jsonFlag {
		payload := struct {
			SnapshotID   string                       `json:"snapshot_id"`
			Date         string                       `json:"date"`
			DefaultQuote string                       `json:"default_quote,omitempty"`
			MaxAgeDays   int                          `json:"max_age_days"`
			Config       string                       `json:"config,omitempty"`
			Items        []pricebatch.CommodityStatus `json:"items"`
		}{
			SnapshotID:   built.Snapshot.ID,
			Date:         report.Date,
			DefaultQuote: report.DefaultQuote,
			MaxAgeDays:   report.MaxAgeDays,
			Config:       configPath,
			Items:        report.Items,
		}
		if err := writePriceJSON(stdout, payload); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}

	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "Commodity\tQuote\tSource\tLast Price\tLast Date\tAge\tStatus")
	for _, item := range report.Items {
		quote := item.QuoteCurrency
		if quote == "" {
			quote = "-"
		}
		source := item.Source
		if source == "" {
			source = "-"
		}
		lastPrice := item.LastPrice
		if lastPrice == "" {
			lastPrice = "-"
		}
		lastDate := item.LastDate
		if lastDate == "" {
			lastDate = "-"
		}
		age := "-"
		if item.AgeDays != nil {
			age = fmt.Sprintf("%dd", *item.AgeDays)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			item.Commodity, quote, source, lastPrice, lastDate, age, item.Status)
	}
	if err := tw.Flush(); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func runPriceUpdate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("price update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dryRunFlag := fs.Bool("dry-run", false, "preview candidate price updates without writing to the ledger (default when --apply is omitted)")
	applyFlag := fs.Bool("apply", false, "atomically append previewed price updates to the target ledger file")
	configFlag := fs.String("config", "", "price route config file (defaults to orangecount.prices.json next to ledger)")
	dateFlag := fs.String("date", "", "price lookup date YYYY-MM-DD (default: today)")
	quoteFlag := fs.String("quote", "", "override quote currency for all matched commodities")
	targetFlag := fs.String("target", "", "override target ledger file in the include graph")
	concurrencyFlag := fs.Int("concurrency", 0, "override concurrent online lookups (1..16)")
	cacheDirFlag := fs.String("cache-dir", pricesource.DefaultCacheDir(), "persistent cache directory for dry-run lookups (empty disables caching)")
	endpointFlag := fs.String("endpoint", "", "override online price source endpoint (for tests or local mirrors)")
	snapshotIDFlag := fs.String("snapshot-id", "", "snapshot ID required with --apply")
	expectedDirectiveFlag := fs.String("expected-directive", "", "canonical directive block from dry-run; required with --apply")
	jsonFlag := fs.Bool("json", false, "output JSON")
	buildOpts := buildOptionsFlag(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "orangecount price update: expected entry ledger path")
		return 2
	}
	if *dryRunFlag && *applyFlag {
		fmt.Fprintln(stderr, "orangecount price update: --dry-run and --apply cannot be combined")
		return 2
	}

	entry := fs.Arg(0)
	asOf := strings.TrimSpace(*dateFlag)
	if asOf == "" {
		asOf = time.Now().Format("2006-01-02")
	}
	if _, err := time.Parse("2006-01-02", asOf); err != nil {
		fmt.Fprintf(stderr, "orangecount price update: invalid --date %q: expected YYYY-MM-DD\n", asOf)
		return 2
	}

	snapshotID := strings.TrimSpace(*snapshotIDFlag)
	expectedDirective := strings.TrimSpace(*expectedDirectiveFlag)
	if *applyFlag {
		if snapshotID == "" {
			fmt.Fprintln(stderr, "orangecount price update: --snapshot-id is required with --apply")
			return 2
		}
		if expectedDirective == "" {
			fmt.Fprintln(stderr, "orangecount price update: --expected-directive is required with --apply to bind previewed quotes")
			return 2
		}
	}

	configPath := discoverRouteConfig(*configFlag, filepath.Dir(entry))
	if configPath == "" {
		fmt.Fprintf(stderr, "orangecount price update: route config is required: pass --config or place %s next to the ledger\n", pricesource.RouteConfigFilename)
		return 1
	}
	config, err := pricesource.LoadRouteConfigFile(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price update: load price route config %s: %v\n", configPath, err)
		return 1
	}

	store, built, code := loadPriceStore(entry, stderr, buildOpts)
	if code != 0 {
		return code
	}
	if *applyFlag && built.Snapshot.ID != snapshotID {
		fmt.Fprintf(stderr, "orangecount price update: snapshot changed: expected %s, current %s\n", snapshotID, built.Snapshot.ID)
		return 1
	}

	target, err := resolveBatchTarget(built.Snapshot, *targetFlag, config.Target)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price update: %v\n", err)
		return 1
	}

	concurrency := config.Concurrency
	if *concurrencyFlag > 0 {
		concurrency = *concurrencyFlag
	}

	var cache *pricesource.QuoteCache
	if !*applyFlag {
		cache, err = openPriceCache(*cacheDirFlag)
		if err != nil {
			fmt.Fprintf(stderr, "orangecount price update: %v\n", err)
			return 1
		}
	}

	ev := built.Snapshot.Evaluation()
	commodities := pricebatch.Commodities(ev, asOf)
	specs := make([]pricesource.Spec, 0, len(commodities))
	specCommodities := make([]string, 0, len(commodities))
	skipped := make([]priceBatchSkipped, 0)
	failed := make([]priceBatchFailed, 0)

	quoteOverride := strings.TrimSpace(*quoteFlag)
	endpointOverride := strings.TrimSpace(*endpointFlag)
	defaultQuote := strings.TrimSpace(config.DefaultQuote)
	if defaultQuote == "" {
		defaultQuote = firstOperatingCurrency(ev)
	}

	for _, commodity := range commodities {
		route, ok, selectErr := config.Select(commodity)
		if selectErr != nil {
			failed = append(failed, priceBatchFailed{Commodity: commodity, Error: selectErr.Error()})
			continue
		}
		if !ok {
			if commodity != defaultQuote {
				skipped = append(skipped, priceBatchSkipped{Commodity: commodity, Quote: defaultQuote, Reason: "unrouted"})
			}
			continue
		}
		quoteCurrency := quoteOverride
		if quoteCurrency == "" {
			quoteCurrency = strings.TrimSpace(route.Quote)
		}
		if quoteCurrency == "" {
			quoteCurrency = defaultQuote
		}
		if commodity == quoteCurrency {
			continue
		}
		if quoteCurrency == "" {
			failed = append(failed, priceBatchFailed{Commodity: commodity, Source: route.Source, Error: "quote currency is required"})
			continue
		}
		spec := route.Spec(commodity, quoteCurrency, asOf)
		if endpointOverride != "" {
			spec.Endpoint = endpointOverride
		}
		specs = append(specs, spec)
		specCommodities = append(specCommodities, commodity)
	}

	results, batchErr := pricesource.FetchBatch(context.Background(), specs, cache, concurrency)
	if batchErr != nil {
		fmt.Fprintf(stderr, "orangecount price update: %v\n", batchErr)
		return 1
	}

	updates := make([]priceBatchCandidate, 0, len(results))
	candidateQuotes := make([]pricesource.Quote, 0, len(results))
	seenQuotes := make(map[string]struct{}, len(results))

	for i, res := range results {
		commodity := specCommodities[i]
		spec := specs[i]
		if res.Err != nil {
			failed = append(failed, priceBatchFailed{
				Commodity: commodity,
				Quote:     spec.Quote,
				Source:    spec.Kind,
				Error:     res.Err.Error(),
			})
			continue
		}
		q := res.Quote
		if existing, ok := pricebatch.Latest(ev, q.Base, q.Quote, q.Date); ok && existing.Date.Raw == q.Date {
			if parsed, err := ledger.ParseDecimal(q.Rate); err == nil && existing.Amount.Cmp(parsed) == 0 {
				skipped = append(skipped, priceBatchSkipped{
					Commodity: commodity,
					Quote:     q.Quote,
					Source:    spec.Kind,
					Reason:    "unchanged",
				})
				continue
			}
		}
		dedupKey := q.Base + "\x00" + q.Quote + "\x00" + q.Date
		if _, exists := seenQuotes[dedupKey]; exists {
			skipped = append(skipped, priceBatchSkipped{
				Commodity: commodity,
				Quote:     q.Quote,
				Source:    spec.Kind,
				Reason:    "duplicate",
			})
			continue
		}
		seenQuotes[dedupKey] = struct{}{}
		updates = append(updates, priceBatchCandidate{
			Commodity: commodity,
			Quote:     q,
			Source:    spec.Kind,
			Cache:     res.Cache,
		})
		candidateQuotes = append(candidateQuotes, q)
	}

	var directive string
	if len(candidateQuotes) > 0 {
		directive, err = priceBatchDirective(candidateQuotes)
		if err != nil {
			fmt.Fprintf(stderr, "orangecount price update: %v\n", err)
			return 1
		}
	}

	if *applyFlag {
		if len(candidateQuotes) == 0 {
			fmt.Fprintln(stderr, "orangecount price update: no candidate quotes to apply")
			return 1
		}
		if strings.TrimSpace(directive) != expectedDirective {
			fmt.Fprintln(stderr, "orangecount price update: quotes changed since preview, expected-directive does not match")
			return 1
		}
		newID, backup, err := publishPriceBatch(store, snapshotID, target, candidateQuotes)
		if err != nil {
			fmt.Fprintf(stderr, "orangecount price update: %v\n", err)
			return 1
		}
		payload := struct {
			Published  bool                  `json:"published"`
			SnapshotID string                `json:"snapshot_id"`
			Backup     string                `json:"backup"`
			Target     string                `json:"target"`
			Date       string                `json:"date"`
			Count      int                   `json:"count"`
			Directive  string                `json:"directive"`
			Updates    []priceBatchCandidate `json:"updates"`
			Skipped    []priceBatchSkipped   `json:"skipped"`
			Failed     []priceBatchFailed    `json:"failed"`
		}{
			Published:  true,
			SnapshotID: newID,
			Backup:     backup,
			Target:     target,
			Date:       asOf,
			Count:      len(candidateQuotes),
			Directive:  directive,
			Updates:    updates,
			Skipped:    skipped,
			Failed:     failed,
		}
		if err := writePriceJSON(stdout, payload); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}

	if *jsonFlag {
		payload := struct {
			DryRun     bool                  `json:"dry_run"`
			SnapshotID string                `json:"snapshot_id"`
			Target     string                `json:"target"`
			Date       string                `json:"date"`
			Count      int                   `json:"count"`
			Directive  string                `json:"directive"`
			Updates    []priceBatchCandidate `json:"updates"`
			Skipped    []priceBatchSkipped   `json:"skipped"`
			Failed     []priceBatchFailed    `json:"failed"`
		}{
			DryRun:     true,
			SnapshotID: built.Snapshot.ID,
			Target:     target,
			Date:       asOf,
			Count:      len(candidateQuotes),
			Directive:  directive,
			Updates:    updates,
			Skipped:    skipped,
			Failed:     failed,
		}
		if err := writePriceJSON(stdout, payload); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}

	if directive != "" {
		fmt.Fprintln(stdout, strings.TrimSpace(directive))
	} else {
		fmt.Fprintln(stdout, "No new price updates.")
	}
	fmt.Fprintf(stdout, "\nTarget: %s | Snapshot: %s | Updates: %d | Skipped: %d | Failed: %d\n",
		target, built.Snapshot.ID, len(updates), len(skipped), len(failed))
	for _, f := range failed {
		fmt.Fprintf(stdout, "FAILED %s (%s): %s\n", f.Commodity, f.Source, f.Error)
	}
	return 0
}

func resolveBatchTarget(current *snapshot.Snapshot, flagTarget, configTarget string) (string, error) {
	graph := current.Graph()
	if graph == nil {
		return "", fmt.Errorf("no source graph")
	}
	target := strings.TrimSpace(flagTarget)
	if target == "" {
		target = strings.TrimSpace(configTarget)
	}
	if target == "" {
		target = graph.DisplayPath(graph.Entry)
	}
	id, ok := graph.FileIDForDisplayPath(target)
	if !ok {
		return "", fmt.Errorf("target file %q is not in the ledger include graph", target)
	}
	return graph.DisplayPath(id), nil
}

func firstOperatingCurrency(ev ledger.Evaluation) string {
	raw := strings.TrimSpace(ev.Options["operating_currency"])
	if raw == "" {
		return ""
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	if len(parts) == 0 {
		return ""
	}
	return strings.TrimSpace(parts[0])
}
