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
	"os"
	"path/filepath"
	"strings"

	"orangecount/internal/importer"
)

// importGenericCSVID is the catch-all CSV adapter. Its Detect accepts any
// ".csv" file name, so an unfiltered registry Detect would shadow every later
// CSV adapter (wechat sorts after csv).
const importGenericCSVID = "csv"

// runImport implements `orangecount import list|preview`. Every preview path
// only reads the input file and writes Beancount text to stdout; it never
// writes to disk.
func runImport(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "orangecount import: expected a subcommand: list or preview")
		return 2
	}
	switch args[0] {
	case "list":
		return runImportList(args[1:], stdout, stderr)
	case "preview":
		return runImportPreview(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "orangecount import: unknown subcommand %q (want list or preview)\n", args[0])
		return 2
	}
}

// runImportList prints every registered core importer descriptor.
func runImportList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("import list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "text", "output format: text or json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "orangecount import list: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	descriptors := importer.NewCoreRegistry().Descriptors()
	switch strings.ToLower(strings.TrimSpace(*format)) {
	case "text":
		fmt.Fprintln(stdout, "ID\tLABEL\tEXTENSIONS")
		for _, descriptor := range descriptors {
			fmt.Fprintf(stdout, "%s\t%s\t%s\n", descriptor.ID, descriptor.Label, strings.Join(descriptor.Extensions, ","))
		}
	case "json":
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(descriptors); err != nil {
			fmt.Fprintf(stderr, "orangecount import list: %v\n", err)
			return 1
		}
	default:
		fmt.Fprintf(stderr, "orangecount import list: unsupported format %q (want text or json)\n", *format)
		return 2
	}
	return 0
}

// runImportPreview converts one input file into Beancount source on stdout.
func runImportPreview(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("import preview", flag.ContinueOnError)
	fs.SetOutput(stderr)
	adapter := fs.String("adapter", "auto", "importer adapter ID, or auto to detect from the input")
	account := fs.String("account", "", "main account override for the imported statement")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "orangecount import preview: expected exactly one input file")
		return 2
	}
	path := fs.Arg(0)
	raw, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(stderr, "orangecount import preview: cannot read input: %v\n", err)
		return 1
	}
	registry := importer.NewCoreRegistry()
	name := filepath.Base(path)
	content := string(raw)

	var implementation importer.Importer
	selected := strings.ToLower(strings.TrimSpace(*adapter))
	if selected == "" || selected == "auto" {
		implementation, err = detectImportAdapter(registry, importer.DetectInput{Path: name, Content: content})
		if err != nil {
			fmt.Fprintf(stderr, "orangecount import preview: %v\n", err)
			return 2
		}
	} else {
		implementation, err = registry.Resolve(selected)
		if err != nil {
			fmt.Fprintf(stderr, "orangecount import preview: %v (registered adapters: %s)\n", err, strings.Join(registry.IDs(), ", "))
			return 2
		}
	}

	mapping := map[string]string{}
	if value := strings.TrimSpace(*account); value != "" {
		mapping["account"] = value
	}
	descriptor := implementation.Descriptor()
	result, err := implementation.Import(importer.Input{Path: name, Content: content, Mapping: mapping})
	if err == nil {
		err = result.Validate()
	}
	if err != nil {
		fmt.Fprintf(stderr, "orangecount import preview: %s: %v\n", descriptor.ID, err)
		return 1
	}
	source, err := result.CanonicalSource()
	if err != nil {
		fmt.Fprintf(stderr, "orangecount import preview: %s: %v\n", descriptor.ID, err)
		return 1
	}
	fmt.Fprint(stdout, source)
	return 0
}

// detectImportAdapter asks the registry in sorted ID order, but prefers a
// format-specific adapter over the generic CSV catch-all so a WeChat statement
// is not misread as generic CSV.
func detectImportAdapter(registry *importer.Registry, input importer.DetectInput) (importer.Importer, error) {
	var fallback importer.Importer
	for _, id := range registry.IDs() {
		implementation, ok := registry.Lookup(id)
		if !ok || !implementation.Detect(input) {
			continue
		}
		if id != importGenericCSVID {
			return implementation, nil
		}
		if fallback == nil {
			fallback = implementation
		}
	}
	if fallback != nil {
		return fallback, nil
	}
	return nil, fmt.Errorf("%w: %q", importer.ErrUndetected, input.Path)
}
