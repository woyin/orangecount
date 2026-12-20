// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"fmt"
	"strings"
)

// Spec describes one offline source lookup for CLI and web callers. Kind is
// limited to the local manual, fixed, and csv sources; no network source is
// resolved implicitly or by name.
type Spec struct {
	Kind   string  `json:"source"`
	Name   string  `json:"name,omitempty"`
	Base   string  `json:"base"`
	Quote  string  `json:"quote"`
	Date   string  `json:"date"`
	Rate   string  `json:"rate,omitempty"`
	Quotes []Quote `json:"quotes,omitempty"`
	CSV    string  `json:"csv,omitempty"`
}

// Source builds the configured offline source and its lookup request.
func (s Spec) Source() (Source, Request, error) {
	request := Request{
		Base:  strings.TrimSpace(s.Base),
		Quote: strings.TrimSpace(s.Quote),
		Date:  strings.TrimSpace(s.Date),
	}
	kind := strings.ToLower(strings.TrimSpace(s.Kind))
	name := strings.TrimSpace(s.Name)
	switch kind {
	case "":
		return nil, Request{}, fmt.Errorf("%w: source is required (manual, fixed, or csv)", ErrInvalidSource)
	case "fixed":
		if name == "" {
			name = "fixed"
		}
		source, err := NewFixed(name, request.Base, request.Quote, strings.TrimSpace(s.Rate))
		return source, request, err
	case "manual":
		if name == "" {
			name = "manual"
		}
		source, err := NewManual(name, s.Quotes)
		return source, request, err
	case "csv":
		if name == "" {
			name = "csv"
		}
		source, err := ParseCSV(name, strings.NewReader(s.CSV))
		return source, request, err
	default:
		return nil, Request{}, fmt.Errorf("%w: unsupported source %q (offline manual, fixed, or csv only)", ErrInvalidSource, s.Kind)
	}
}

// Fetch resolves spec against an offline source and returns one quote.
func Fetch(ctx context.Context, spec Spec) (Quote, error) {
	source, request, err := spec.Source()
	if err != nil {
		return Quote{}, err
	}
	return source.Lookup(ctx, request)
}
