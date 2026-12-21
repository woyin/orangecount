// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"orangecount/internal/authoring"
	"orangecount/internal/ledger"
	"orangecount/internal/pricesource"
	"orangecount/internal/snapshot"
)

type priceQuoteRows []pricesource.Quote

func (rows *priceQuoteRows) String() string {
	if rows == nil || len(*rows) == 0 {
		return ""
	}
	parts := make([]string, 0, len(*rows))
	for _, quote := range *rows {
		parts = append(parts, strings.Join([]string{quote.Date, quote.Base, quote.Quote, quote.Rate}, ","))
	}
	return strings.Join(parts, ";")
}

func (rows *priceQuoteRows) Set(value string) error {
	fields := strings.Split(value, ",")
	if len(fields) != 4 {
		return fmt.Errorf("quote row must be DATE,BASE,QUOTE,RATE")
	}
	for index := range fields {
		fields[index] = strings.TrimSpace(fields[index])
	}
	*rows = append(*rows, pricesource.Quote{Date: fields[0], Base: fields[1], Quote: fields[2], Rate: fields[3]})
	return nil
}

type priceOptions struct {
	source            string
	name              string
	base              string
	quote             string
	date              string
	symbol            string
	product           string
	rate              string
	csvPath           string
	quoteRows         priceQuoteRows
	target            string
	snapshotID        string
	expectedDirective string
	buildOptions      *snapshot.BuildOptions
	endpoint          string
	cacheDir          string
	config            string
}

func addPriceSourceFlags(fs *flag.FlagSet, options *priceOptions) {
	fs.StringVar(&options.source, "source", "", "price source: manual, fixed, csv, ecb, eastmoney, yahoo, or sge")
	fs.StringVar(&options.name, "name", "", "source name (optional)")
	fs.StringVar(&options.base, "base", "", "base currency")
	fs.StringVar(&options.quote, "quote", "", "quote currency")
	fs.StringVar(&options.date, "date", "", "valuation date (YYYY-MM-DD)")
	fs.StringVar(&options.rate, "rate", "", "fixed rate for the fixed source")
	fs.StringVar(&options.csvPath, "csv", "", "CSV price file for the csv source")
	fs.StringVar(&options.endpoint, "endpoint", "", "online price source endpoint override")
	fs.StringVar(&options.config, "config", "", "price route config file; selects the source when --source is omitted")
	fs.StringVar(&options.product, "product", "", "SGE product code (for example AU9999 or SHAU)")
	fs.StringVar(&options.symbol, "symbol", "", "Yahoo chart symbol (for example AAPL)")
	fs.StringVar(&options.cacheDir, "cache-dir", pricesource.DefaultCacheDir(), "persistent cache directory for online fetch/preview (empty disables caching)")
	fs.Var(&options.quoteRows, "quote-row", "manual quote row DATE,BASE,QUOTE,RATE (repeatable)")
}

func (o priceOptions) spec() (pricesource.Spec, error) {
	kind := strings.ToLower(strings.TrimSpace(o.source))
	spec := pricesource.Spec{
		Kind:     kind,
		Name:     o.name,
		Base:     o.base,
		Quote:    o.quote,
		Date:     o.date,
		Symbol:   strings.TrimSpace(o.symbol),
		Product:  strings.TrimSpace(o.product),
		Rate:     o.rate,
		Quotes:   append([]pricesource.Quote(nil), o.quoteRows...),
		Endpoint: strings.TrimSpace(o.endpoint),
	}
	path := strings.TrimSpace(o.csvPath)
	if kind == "csv" {
		if path == "" {
			return spec, fmt.Errorf("csv source requires --csv FILE")
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return spec, fmt.Errorf("read CSV price source: %w", err)
		}
		spec.CSV = string(content)
		return spec, nil
	}
	if path != "" {
		return spec, fmt.Errorf("--csv is only valid with --source csv")
	}
	if strings.TrimSpace(o.endpoint) != "" && kind != "ecb" && kind != "eastmoney" && kind != "yahoo" && kind != "sge" {
		return spec, fmt.Errorf("--endpoint is only valid with an online source")
	}
	if strings.TrimSpace(o.product) != "" && kind != "sge" {
		return spec, fmt.Errorf("--product is only valid with --source sge")
	}
	symbol := strings.TrimSpace(o.symbol)
	if kind == "yahoo" {
		if symbol == "" {
			return spec, fmt.Errorf("yahoo source requires --symbol SYMBOL")
		}
	} else if symbol != "" {
		return spec, fmt.Errorf("--symbol is only valid with --source yahoo")
	}
	return spec, nil
}

// openPriceCache builds the persistent online price cache for a directory. An
// empty directory disables caching, and the returned cache is nil in that case.
func openPriceCache(dir string) (*pricesource.QuoteCache, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, nil
	}
	return pricesource.NewQuoteCache(dir, pricesource.QuoteCacheOptions{})
}

// routeConfigPath returns the route config to load. An explicit --config wins;
// otherwise entryDir/orangecount.prices.json is used when it exists. A blank
// entryDir means no ledger-relative discovery (price fetch has no ledger).
func (o priceOptions) routeConfigPath(entryDir string) string {
	if explicit := strings.TrimSpace(o.config); explicit != "" {
		return explicit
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

// resolveSpec builds the price spec for a subcommand. With --source it uses the
// explicit flags; without it, the route config selects an online source. When
// neither is available it returns an error and performs no network access.
func (o priceOptions) resolveSpec(entryDir string) (pricesource.Spec, error) {
	if strings.TrimSpace(o.source) != "" {
		if strings.TrimSpace(o.config) != "" {
			return pricesource.Spec{}, fmt.Errorf("--config cannot be combined with --source")
		}
		return o.spec()
	}
	configPath := o.routeConfigPath(entryDir)
	if configPath == "" {
		return pricesource.Spec{}, fmt.Errorf("source is required: pass --source or --config, or place %s next to the ledger", pricesource.RouteConfigFilename)
	}
	if strings.TrimSpace(o.rate) != "" || strings.TrimSpace(o.csvPath) != "" || len(o.quoteRows) > 0 {
		return pricesource.Spec{}, fmt.Errorf("--rate, --csv and --quote-row are not valid with a route config")
	}
	config, err := pricesource.LoadRouteConfigFile(configPath)
	if err != nil {
		return pricesource.Spec{}, fmt.Errorf("load price route config %s: %w", configPath, err)
	}
	base := strings.TrimSpace(o.base)
	if base == "" {
		return pricesource.Spec{}, fmt.Errorf("--base is required for route selection")
	}
	route, ok, err := config.Select(base)
	if err != nil {
		return pricesource.Spec{}, err
	}
	if !ok {
		return pricesource.Spec{}, fmt.Errorf("%w: %q in %s", pricesource.ErrNoRoute, base, configPath)
	}
	spec := route.Spec(base, o.quote, o.date)
	if spec.Quote == "" {
		spec.Quote = strings.TrimSpace(config.DefaultQuote)
	}
	if name := strings.TrimSpace(o.name); name != "" {
		spec.Name = name
	}
	if symbol := strings.TrimSpace(o.symbol); symbol != "" {
		spec.Symbol = symbol
	}
	if product := strings.TrimSpace(o.product); product != "" {
		spec.Product = product
	}
	if endpoint := strings.TrimSpace(o.endpoint); endpoint != "" {
		spec.Endpoint = endpoint
	}
	return spec, nil
}

func runPrice(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "orangecount price: expected fetch, preview, apply, status, update, or backfill")
		return 2
	}
	switch args[0] {
	case "fetch":
		return runPriceFetch(args[1:], stdout, stderr)
	case "preview":
		return runPricePreview(args[1:], stdout, stderr)
	case "apply":
		return runPriceApply(args[1:], stdout, stderr)
	case "status":
		return runPriceStatus(args[1:], stdout, stderr)
	case "update":
		return runPriceUpdate(args[1:], stdout, stderr)
	case "backfill":
		return runPriceBackfill(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "orangecount price: unknown subcommand %q\n", args[0])
		return 2
	}
}

func parsePriceFlags(name string, args []string, stderr io.Writer, options *priceOptions, withTarget, withSnapshot bool) (*flag.FlagSet, bool) {
	fs := flag.NewFlagSet("price "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	addPriceSourceFlags(fs, options)
	if withTarget {
		fs.StringVar(&options.target, "target", "", "target ledger file in the include graph")
	}
	if withSnapshot {
		fs.StringVar(&options.snapshotID, "snapshot-id", "", "snapshot ID the apply is bound to")
		fs.StringVar(&options.expectedDirective, "expected-directive", "", "directive returned by preview; required for online sources to prevent quote drift")
	}
	options.buildOptions = buildOptionsFlag(fs)
	if err := fs.Parse(args); err != nil {
		return fs, false
	}
	return fs, true
}

func runPriceFetch(args []string, stdout, stderr io.Writer) int {
	var options priceOptions
	fs, ok := parsePriceFlags("fetch", args, stderr, &options, false, false)
	if !ok {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "orangecount price fetch: unexpected positional arguments")
		return 2
	}
	spec, err := options.resolveSpec("")
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price fetch: %v\n", err)
		return 1
	}
	cache, err := openPriceCache(options.cacheDir)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price fetch: %v\n", err)
		return 1
	}
	quote, cacheDiagnostics, err := pricesource.FetchCachedWithDiagnostics(context.Background(), spec, cache)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price fetch: %v\n", err)
		return 1
	}
	if err := writePriceJSON(stdout, struct {
		Quote pricesource.Quote            `json:"quote"`
		Cache pricesource.CacheDiagnostics `json:"cache"`
	}{Quote: quote, Cache: cacheDiagnostics}); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func runPricePreview(args []string, stdout, stderr io.Writer) int {
	var options priceOptions
	fs, ok := parsePriceFlags("preview", args, stderr, &options, true, false)
	if !ok {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "orangecount price preview: expected exactly one entry ledger path")
		return 2
	}
	spec, err := options.resolveSpec(filepath.Dir(fs.Arg(0)))
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price preview: %v\n", err)
		return 1
	}
	cache, err := openPriceCache(options.cacheDir)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price preview: %v\n", err)
		return 1
	}
	_, built, code := loadPriceStore(fs.Arg(0), stderr, options.buildOptions)
	if code != 0 {
		return code
	}
	proposal, err := buildPriceProposal(context.Background(), spec, built.Snapshot, options.target, cache)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price preview: %v\n", err)
		return 1
	}
	if err := writePriceJSON(stdout, struct {
		Valid      bool                         `json:"valid"`
		SnapshotID string                       `json:"snapshot_id"`
		Target     string                       `json:"target"`
		Quote      pricesource.Quote            `json:"quote"`
		Cache      pricesource.CacheDiagnostics `json:"cache"`
		Entry      authoring.Entry              `json:"entry"`
		Directive  string                       `json:"directive"`
	}{Valid: true, SnapshotID: built.Snapshot.ID, Target: proposal.Target, Quote: proposal.Quote, Cache: proposal.Cache, Entry: proposal.Entry, Directive: proposal.Directive}); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func runPriceApply(args []string, stdout, stderr io.Writer) int {
	var options priceOptions
	fs, ok := parsePriceFlags("apply", args, stderr, &options, true, true)
	if !ok {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "orangecount price apply: expected exactly one entry ledger path")
		return 2
	}
	snapshotID := strings.TrimSpace(options.snapshotID)
	if snapshotID == "" {
		fmt.Fprintln(stderr, "orangecount price apply: --snapshot-id is required")
		return 2
	}
	spec, err := options.resolveSpec(filepath.Dir(fs.Arg(0)))
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price apply: %v\n", err)
		return 1
	}
	expectedDirective := strings.TrimSpace(options.expectedDirective)
	if pricesource.IsOnlineKind(spec.Kind) && expectedDirective == "" {
		fmt.Fprintf(stderr, "orangecount price apply: --expected-directive is required for online source %q to bind the previewed quote\n", spec.Kind)
		return 2
	}
	store, built, code := loadPriceStore(fs.Arg(0), stderr, options.buildOptions)
	if code != 0 {
		return code
	}
	if built.Snapshot.ID != snapshotID {
		fmt.Fprintf(stderr, "orangecount price apply: snapshot changed: expected %s, current %s\n", snapshotID, built.Snapshot.ID)
		return 1
	}
	// Apply deliberately re-fetches from the upstream without consulting the
	// cache, so a quote that changed after preview is still detected.
	proposal, err := buildPriceProposal(context.Background(), spec, built.Snapshot, options.target, nil)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price apply: %v\n", err)
		return 1
	}
	if expectedDirective != "" && expectedDirective != proposal.Directive {
		fmt.Fprintln(stderr, "orangecount price apply: quote changed since preview, expected-directive does not match")
		return 1
	}
	change, err := authoring.Append(proposal.Target, proposal.Directive)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price apply: %v\n", err)
		return 1
	}
	writer, err := authoring.NewWriter(store)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount price apply: %v\n", err)
		return 1
	}
	result, err := writer.Publish(snapshotID, change)
	if err != nil {
		if len(result.Build.Diagnostics) > 0 {
			_ = renderDiagnostics(stderr, "en", false, result.Build.Diagnostics)
		}
		fmt.Fprintf(stderr, "orangecount price apply: %v\n", err)
		return 1
	}
	if err := writePriceJSON(stdout, struct {
		Published  bool              `json:"published"`
		SnapshotID string            `json:"snapshot_id"`
		Backup     string            `json:"backup"`
		Target     string            `json:"target"`
		Directive  string            `json:"directive"`
		Quote      pricesource.Quote `json:"quote"`
		Entry      authoring.Entry   `json:"entry"`
	}{Published: true, SnapshotID: result.Build.Snapshot.ID, Backup: result.Backup, Target: proposal.Target, Directive: proposal.Directive, Quote: proposal.Quote, Entry: proposal.Entry}); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

type priceProposal struct {
	Quote     pricesource.Quote
	Cache     pricesource.CacheDiagnostics
	Entry     authoring.Entry
	Target    string
	Directive string
}

func buildPriceProposal(ctx context.Context, spec pricesource.Spec, current *snapshot.Snapshot, requestedTarget string, cache *pricesource.QuoteCache) (priceProposal, error) {
	quote, cacheDiagnostics, err := pricesource.FetchCachedWithDiagnostics(ctx, spec, cache)
	if err != nil {
		return priceProposal{}, err
	}
	entry := authoring.PriceEntry(quote.Date, quote.Base, quote.Rate, quote.Quote)
	directive, err := authoring.SerializeEntries([]authoring.Entry{entry})
	if err != nil {
		return priceProposal{}, err
	}
	graph := current.Graph()
	if graph == nil {
		return priceProposal{}, fmt.Errorf("no source graph")
	}
	target := strings.TrimSpace(requestedTarget)
	if target == "" {
		target = graph.DisplayPath(graph.Entry)
	}
	id, ok := graph.FileIDForDisplayPath(target)
	if !ok {
		return priceProposal{}, fmt.Errorf("target file %q is not in the ledger include graph", target)
	}
	return priceProposal{Quote: quote, Cache: cacheDiagnostics, Entry: entry, Target: graph.DisplayPath(id), Directive: directive}, nil
}

func loadPriceStore(entry string, stderr io.Writer, options *snapshot.BuildOptions) (*snapshot.Store, snapshot.BuildResult, int) {
	store := snapshot.NewStore(nil)
	buildOptions := snapshot.BuildOptions{Evaluation: ledger.EvalOptions{SemanticsProfile: ledger.V3}}
	if options != nil {
		buildOptions = *options
	}
	built := store.Reload(entry, buildOptions)
	if built.Snapshot == nil || built.Graph == nil {
		if len(built.Diagnostics) > 0 {
			_ = renderDiagnostics(stderr, "en", false, built.Diagnostics)
		}
		if built.Err != nil {
			fmt.Fprintf(stderr, "orangecount price: %v\n", built.Err)
		} else {
			fmt.Fprintln(stderr, "orangecount price: ledger has no valid snapshot")
		}
		return store, built, 1
	}
	return store, built, 0
}

func writePriceJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}
