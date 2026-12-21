// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package report

import (
	stderrors "errors"
	"fmt"
	"sort"
)

// ErrUnknownReport is returned by Registry.Build when Request.Report has no
// registered provider.
var ErrUnknownReport = stderrors.New("unknown report")

// Request selects one report and carries its normalized string parameters.
// Params is optional; callers pass already normalized values so identical
// report inputs always build the same IR.
type Request struct {
	Report string            `json:"report"`
	Params map[string]string `json:"params,omitempty"`
}

// Param returns the parameter value, or an empty string when absent.
func (r Request) Param(name string) string {
	return r.Params[name]
}

// Provider builds one native report identified by ID. Build must be
// deterministic for identical requests and immutable inputs, and the returned
// Report.ID must equal ID.
type Provider interface {
	ID() string
	Build(request Request) (Report, error)
}

// Registry maps stable report IDs to providers. The zero value is ready to
// use. Register during setup; concurrent lookups and builds are safe once
// registration is complete.
type Registry struct {
	providers map[string]Provider
}

// NewRegistry registers providers in order and fails on nil, empty-ID, or
// duplicate providers.
func NewRegistry(providers ...Provider) (*Registry, error) {
	registry := &Registry{}
	for _, provider := range providers {
		if err := registry.Register(provider); err != nil {
			return nil, err
		}
	}
	return registry, nil
}

// Register adds one provider. Provider IDs must be non-empty and unique.
func (r *Registry) Register(provider Provider) error {
	if r == nil {
		return stderrors.New("nil report registry")
	}
	if provider == nil {
		return stderrors.New("nil report provider")
	}
	id := provider.ID()
	if id == "" {
		return stderrors.New("report provider has empty ID")
	}
	if r.providers == nil {
		r.providers = make(map[string]Provider)
	}
	if _, exists := r.providers[id]; exists {
		return fmt.Errorf("duplicate report provider %q", id)
	}
	r.providers[id] = provider
	return nil
}

// Lookup returns the provider registered for id.
func (r *Registry) Lookup(id string) (Provider, bool) {
	if r == nil {
		return nil, false
	}
	provider, ok := r.providers[id]
	return provider, ok
}

// IDs returns the registered report IDs in sorted order.
func (r *Registry) IDs() []string {
	if r == nil {
		return []string{}
	}
	ids := make([]string, 0, len(r.providers))
	for id := range r.providers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Build dispatches request to its registered provider, checks that the
// returned report identifies itself as that provider, and validates the IR.
func (r *Registry) Build(request Request) (Report, error) {
	provider, ok := r.Lookup(request.Report)
	if !ok {
		return Report{}, fmt.Errorf("%w: %q", ErrUnknownReport, request.Report)
	}
	report, err := provider.Build(request)
	if err != nil {
		return Report{}, fmt.Errorf("report %q: %w", request.Report, err)
	}
	if report.ID != provider.ID() {
		return Report{}, fmt.Errorf("report provider %q returned report %q", provider.ID(), report.ID)
	}
	if err := report.Validate(); err != nil {
		return Report{}, err
	}
	return report, nil
}
