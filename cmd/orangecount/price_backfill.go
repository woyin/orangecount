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

	"orangecount/internal/ledger"
	"orangecount/internal/pricebatch"
	"orangecount/internal/pricesource"
)

const maxBackfillPoints = 366

// backfillDateSequence expands an inclusive [from, to] range into lookup dates.
// daily keeps Monday-Friday, weekly advances every 7 days and always includes
// to, and monthly emits month ends and always includes to.
func backfillDateSequence(from, to time.Time, step string) ([]string, error) {
	if from.After(to) {
		return nil, fmt.Errorf("--from %s is after --to %s", from.Format("2006-01-02"), to.Format("2006-01-02"))
	}
	spanDays := int(to.Sub(from)/(24*time.Hour)) + 1
	if spanDays > maxBackfillPoints {
		return nil, fmt.Errorf("date range spans %d days, exceeding the %d day limit", spanDays, maxBackfillPoints)
	}
	dates := make([]string, 0)
	appendDate := func(d time.Time) {
		dates = append(dates, d.Format("2006-01-02"))
	}
	switch step {
	case "daily":
		for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
			if weekday := d.Weekday(); weekday == time.Saturday || weekday == time.Sunday {
				continue
			}
			appendDate(d)
		}
	case "weekly":
		for d := from; !d.After(to); d = d.AddDate(0, 0, 7) {
			appendDate(d)
			if !d.AddDate(0, 0, 7).Before(to) && d.Before(to) {
				appendDate(to)
				break
			}
		}
	case "monthly":
		monthEnd := time.Date(from.Year(), from.Month()+1, 0, 0, 0, 0, 0, time.UTC)
		for !monthEnd.After(to) {
			if !monthEnd.Before(from) {
				appendDate(monthEnd)
			}
			monthEnd = time.Date(monthEnd.Year(), monthEnd.Month()+2, 0, 0, 0, 0, 0, time.UTC)
		}
		if len(dates) == 0 || dates[len(dates)-1] != to.Format("2006-01-02") {
			appendDate(to)
		}
	default:
		return nil, fmt.Errorf("invalid --step %q: expected daily, weekly, or monthly", step)
	}
	if len(dates) > maxBackfillPoints {
		return nil, fmt.Errorf("date range produces %d points, exceeding the %d point limit", len(dates), maxBackfillPoints)
	}
	return dates, nil
}

func hasExactPrice(ev ledger.Evaluation, quote pricesource.Quote) bool {
	parsed, err := ledger.ParseDecimal(quote.Rate)
	if err != nil {
		return false
	}
	for _, existing := range ev.Prices[quote.Base] {
		if existing.Currency != quote.Quote || existing.Date.Raw != quote.Date {
			continue
		}
		if existing.Amount.Cmp(parsed) == 0 {
			return true
		}
	}
	return false
}

func runPriceBackfill(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("price backfill", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fromFlag := fs.String("from", "", "start date YYYY-MM-DD (required)")
	toFlag := fs.String("to", "", "end date YYYY-MM-DD (required)")
	stepFlag := fs.String("step", "weekly", "date sequence step: daily, weekly, or monthly")
	commodityFlag := fs.String("commodity", "", "restrict lookups to one held commodity")
	configFlag := fs.String("config", "", "price route config file (defaults to orangecount.prices.json next to ledger)")
	quoteFlag := fs.String("quote", "", "override quote currency for all matched commodities")
	targetFlag := fs.String("target", "", "override target ledger file in the include graph")
	concurrencyFlag := fs.Int("concurrency", 0, "override concurrent online lookups (1..16)")
	cacheDirFlag := fs.String("cache-dir", pricesource.DefaultCacheDir(), "persistent cache directory for dry-run lookups (empty disables caching)")
	endpointFlag := fs.String("endpoint", "", "override online price source endpoint (for tests or local mirrors)")
	dryRunFlag := fs.Bool("dry-run", false, "preview candidate price updates without writing to the ledger (default when --apply is omitted)")
	applyFlag := fs.Bool("apply", false, "atomically append previewed price updates to the target ledger file")
	snapshotIDFlag := fs.String("snapshot-id", "", "snapshot ID required with --apply")
	expectedDirectiveFlag := fs.String("expected-directive", "", "canonical directive block from dry-run; required with --apply")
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
	toText := strings.TrimSpace(*toFlag)
	if fromText == "" {
		fmt.Fprintln(stderr, "orangecount price backfill: --from is required")
		return 2
	}
	if toText == "" {
		fmt.Fprintln(stderr, "orangecount price backfill: --to is required")
		return 2
	}
	from, err := time.Parse("2006-01-02", fromText)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price backfill: invalid --from %q: expected YYYY-MM-DD\n", fromText)
		return 2
	}
	to, err := time.Parse("2006-01-02", toText)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price backfill: invalid --to %q: expected YYYY-MM-DD\n", toText)
		return 2
	}
	if from.After(to) {
		fmt.Fprintln(stderr, "orangecount price backfill: --from must not be after --to")
		return 2
	}
	step := strings.ToLower(strings.TrimSpace(*stepFlag))
	switch step {
	case "daily", "weekly", "monthly":
	default:
		fmt.Fprintf(stderr, "orangecount price backfill: invalid --step %q: expected daily, weekly, or monthly\n", *stepFlag)
		return 2
	}
	dates, err := backfillDateSequence(from, to, step)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price backfill: %v\n", err)
		return 2
	}

	snapshotID := strings.TrimSpace(*snapshotIDFlag)
	expectedDirective := strings.TrimSpace(*expectedDirectiveFlag)
	if *applyFlag {
		if snapshotID == "" {
			fmt.Fprintln(stderr, "orangecount price backfill: --snapshot-id is required with --apply")
			return 2
		}
		if expectedDirective == "" {
			fmt.Fprintln(stderr, "orangecount price backfill: --expected-directive is required with --apply to bind previewed quotes")
			return 2
		}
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

	// Apply deliberately revalidates upstream with cache=nil so a quote that
	// changed after preview cannot be masked by a cached dry-run response.
	var cache *pricesource.QuoteCache
	if !*applyFlag {
		cache, err = openPriceCache(*cacheDirFlag)
		if err != nil {
			fmt.Fprintf(stderr, "orangecount price backfill: %v\n", err)
			return 1
		}
	}

	ev := built.Snapshot.Evaluation()
	commodities := pricebatch.Commodities(ev, to.Format("2006-01-02"))
	commodityFilter := strings.TrimSpace(*commodityFlag)
	if commodityFilter != "" {
		filtered := commodities[:0]
		for _, commodity := range commodities {
			if commodity == commodityFilter {
				filtered = append(filtered, commodity)
			}
		}
		commodities = filtered
	}

	type backfillRoute struct {
		commodity string
		quote     string
		route     pricesource.Route
	}
	routes := make([]backfillRoute, 0, len(commodities))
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
		routes = append(routes, backfillRoute{commodity: commodity, quote: quoteCurrency, route: route})
	}

	specs := make([]pricesource.Spec, 0, len(routes)*len(dates))
	specCommodities := make([]string, 0, len(routes)*len(dates))
	for _, date := range dates {
		for _, item := range routes {
			spec := item.route.Spec(item.commodity, item.quote, date)
			if endpointOverride != "" {
				spec.Endpoint = endpointOverride
			}
			specs = append(specs, spec)
			specCommodities = append(specCommodities, item.commodity)
		}
	}

	results, batchErr := pricesource.FetchBatch(context.Background(), specs, cache, concurrency)
	if batchErr != nil {
		fmt.Fprintf(stderr, "orangecount price backfill: %v\n", batchErr)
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
		if hasExactPrice(ev, q) {
			skipped = append(skipped, priceBatchSkipped{
				Commodity: commodity,
				Quote:     q.Quote,
				Source:    spec.Kind,
				Reason:    "unchanged",
			})
			continue
		}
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
			fmt.Fprintf(stderr, "orangecount price backfill: %v\n", err)
			return 1
		}
	}

	if *applyFlag {
		if len(candidateQuotes) == 0 {
			fmt.Fprintln(stderr, "orangecount price backfill: no candidate quotes to apply")
			return 1
		}
		if strings.TrimSpace(directive) != expectedDirective {
			fmt.Fprintln(stderr, "orangecount price backfill: quotes changed since preview, expected-directive does not match")
			return 1
		}
		newID, backup, err := publishPriceBatch(store, snapshotID, target, candidateQuotes)
		if err != nil {
			fmt.Fprintf(stderr, "orangecount price backfill: %v\n", err)
			return 1
		}
		payload := struct {
			Published  bool                  `json:"published"`
			SnapshotID string                `json:"snapshot_id"`
			Backup     string                `json:"backup"`
			Target     string                `json:"target"`
			From       string                `json:"from"`
			To         string                `json:"to"`
			Step       string                `json:"step"`
			Dates      []string              `json:"dates"`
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
			From:       fromText,
			To:         toText,
			Step:       step,
			Dates:      dates,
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
			From       string                `json:"from"`
			To         string                `json:"to"`
			Step       string                `json:"step"`
			Dates      []string              `json:"dates"`
			Count      int                   `json:"count"`
			Directive  string                `json:"directive"`
			Updates    []priceBatchCandidate `json:"updates"`
			Skipped    []priceBatchSkipped   `json:"skipped"`
			Failed     []priceBatchFailed    `json:"failed"`
		}{
			DryRun:     true,
			SnapshotID: built.Snapshot.ID,
			Target:     target,
			From:       fromText,
			To:         toText,
			Step:       step,
			Dates:      dates,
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
	fmt.Fprintf(stdout, "\nTarget: %s | Snapshot: %s | Range: %s..%s (%s) | Dates: %d | Updates: %d | Skipped: %d | Failed: %d\n",
		target, built.Snapshot.ID, fromText, toText, step, len(dates), len(updates), len(skipped), len(failed))
	for _, f := range failed {
		fmt.Fprintf(stdout, "FAILED %s (%s): %s\n", f.Commodity, f.Source, f.Error)
	}
	return 0
}
