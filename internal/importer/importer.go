// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

// Package importer defines the compiled-in Go importer plugin API and its
// registry. Importers convert external input into standard Beancount source
// text or structured authoring entries; they never write ledger files.
// Publication remains owned by internal/authoring.Writer.
package importer

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"orangecount/internal/authoring"
)

var (
	// ErrInvalidImporter marks a descriptor or implementation the registry
	// cannot accept.
	ErrInvalidImporter = errors.New("importer: invalid importer")
	// ErrDuplicateImporter marks a registration whose ID is already taken.
	ErrDuplicateImporter = errors.New("importer: duplicate importer")
	// ErrUnknownImporter marks a lookup for an unregistered adapter ID.
	ErrUnknownImporter = errors.New("importer: unknown importer")
	// ErrUndetected marks a request no registered importer recognized.
	ErrUndetected = errors.New("importer: no matching importer")
	// ErrInvalidResult marks an importer result carrying both source and
	// entries, or otherwise violating the result contract.
	ErrInvalidResult = errors.New("importer: invalid result")
)

// Descriptor declares one importer adapter and the metadata the web UI shows.
// OutputExtension is not serialized; when non-empty it replaces the input
// extension in the ledger source file name produced by a preview.
type Descriptor struct {
	ID              string   `json:"id"`
	Label           string   `json:"label"`
	Extensions      []string `json:"extensions"`
	Columns         []string `json:"columns,omitempty"`
	DateLayout      string   `json:"date_layout,omitempty"`
	OutputExtension string   `json:"-"`
}

// Validate reports whether d is a well-formed importer descriptor.
func (d Descriptor) Validate() error {
	_, err := normalizeDescriptor(d)
	return err
}

func normalizeDescriptor(d Descriptor) (Descriptor, error) {
	if strings.TrimSpace(d.ID) == "" || strings.TrimSpace(d.ID) != d.ID || strings.ContainsAny(d.ID, " \t\r\n") {
		return Descriptor{}, fmt.Errorf("%w: id must be a non-empty token", ErrInvalidImporter)
	}
	if strings.TrimSpace(d.Label) == "" {
		return Descriptor{}, fmt.Errorf("%w: label is required", ErrInvalidImporter)
	}
	if len(d.Extensions) == 0 {
		return Descriptor{}, fmt.Errorf("%w: at least one extension is required", ErrInvalidImporter)
	}
	extensions := make([]string, 0, len(d.Extensions))
	seen := make(map[string]bool, len(d.Extensions))
	for _, extension := range d.Extensions {
		normalized := strings.ToLower(strings.TrimSpace(extension))
		if normalized == "" || normalized != extension || !strings.HasPrefix(normalized, ".") || normalized == "." || strings.ContainsAny(normalized, "/\\ \t\r\n") {
			return Descriptor{}, fmt.Errorf("%w: invalid extension %q", ErrInvalidImporter, extension)
		}
		if !seen[normalized] {
			seen[normalized] = true
			extensions = append(extensions, normalized)
		}
	}
	d.Extensions = extensions
	d.Columns = append([]string(nil), d.Columns...)
	if d.OutputExtension != "" {
		normalized := strings.ToLower(strings.TrimSpace(d.OutputExtension))
		if normalized != d.OutputExtension || !strings.HasPrefix(normalized, ".") || normalized == "." || strings.ContainsAny(normalized, "/\\ \t\r\n") {
			return Descriptor{}, fmt.Errorf("%w: invalid output extension %q", ErrInvalidImporter, d.OutputExtension)
		}
		d.OutputExtension = normalized
	}
	return d, nil
}

func copyDescriptor(d Descriptor) Descriptor {
	d.Extensions = append([]string(nil), d.Extensions...)
	d.Columns = append([]string(nil), d.Columns...)
	return d
}

// DetectInput is the file name and raw content offered to importer detection.
type DetectInput struct {
	Path    string
	Content string
}

// Input carries one import request. Path is the display file name being
// imported, Content is the raw adapter input, Mapping holds optional adapter
// options, and DateLayout is the optional strftime layout declared for a date
// column.
type Input struct {
	Path       string
	Content    string
	Mapping    map[string]string
	DateLayout string
}

// Result is an importer's output: either standard Beancount source text or
// structured authoring entries. An empty result is valid for empty input.
// Carrying both violates the contract and is rejected before preview.
type Result struct {
	Source  string
	Entries []authoring.Entry
}

// Validate enforces the source-or-entries result contract.
func (r Result) Validate() error {
	if r.Source != "" && len(r.Entries) > 0 {
		return fmt.Errorf("%w: result carries both source and entries", ErrInvalidResult)
	}
	return nil
}

// CanonicalSource returns the standard Beancount source text represented by
// the result. Structured entries are rendered by authoring.SerializeEntries so
// every importer feeds the same preview and publication pipeline.
func (r Result) CanonicalSource() (string, error) {
	if err := r.Validate(); err != nil {
		return "", err
	}
	if len(r.Entries) > 0 {
		return authoring.SerializeEntries(r.Entries)
	}
	return r.Source, nil
}

// Importer is a compiled-in Go import adapter. Detect reports whether the
// adapter recognizes the offered file name/content; Import converts accepted
// input into source text or authoring entries.
// Implementations must be deterministic, side-effect free, and must not write
// ledger files.
type Importer interface {
	Descriptor() Descriptor
	Detect(input DetectInput) bool
	Import(input Input) (Result, error)
}

// ValidateFileName checks that raw is a safe single file name carrying one of
// descriptor's extensions.
func ValidateFileName(raw string, descriptor Descriptor) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("path is required")
	}
	if filepath.Base(raw) != raw || strings.ContainsAny(raw, `/\\`) {
		return "", fmt.Errorf("import path must be a file name")
	}
	ext := strings.ToLower(filepath.Ext(raw))
	for _, allowed := range descriptor.Extensions {
		if ext == strings.ToLower(allowed) {
			return raw, nil
		}
	}
	return "", fmt.Errorf("import path extension does not match adapter")
}

func pathExtension(path string) string {
	return strings.ToLower(filepath.Ext(strings.TrimSpace(path)))
}

func extensionAllowed(descriptor Descriptor, path string) (allowed, hasExtension bool) {
	ext := pathExtension(path)
	if ext == "" {
		return false, false
	}
	for _, candidate := range descriptor.Extensions {
		if ext == strings.ToLower(candidate) {
			return true, true
		}
	}
	return false, true
}

// NormalizeID lowercases and trims an adapter identifier.
func NormalizeID(id string) string {
	return strings.ToLower(strings.TrimSpace(id))
}
