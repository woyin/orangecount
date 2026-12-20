// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Registry maps unique source names to offline price sources.
type Registry struct {
	mu      sync.RWMutex
	sources map[string]Source
}

// NewRegistry constructs an empty price source registry.
func NewRegistry() *Registry {
	return &Registry{sources: make(map[string]Source)}
}

// Register adds source under its Name. Duplicate names are rejected.
func (r *Registry) Register(source Source) error {
	if source == nil {
		return fmt.Errorf("%w: source is required", ErrInvalidSource)
	}
	name := source.Name()
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidSource)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sources == nil {
		r.sources = make(map[string]Source)
	}
	if _, exists := r.sources[name]; exists {
		return fmt.Errorf("%w: %q", ErrDuplicateSource, name)
	}
	r.sources[name] = source
	return nil
}

// Get returns the registered source named name.
func (r *Registry) Get(name string) (Source, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	source, ok := r.sources[name]
	return source, ok
}

// Lookup asks the named source for one quote.
func (r *Registry) Lookup(ctx context.Context, name string, request Request) (Quote, error) {
	source, ok := r.Get(name)
	if !ok {
		return Quote{}, fmt.Errorf("%w: %q", ErrSourceNotFound, name)
	}
	return source.Lookup(ctx, request)
}

// Names returns registered source names in sorted order.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.sources))
	for name := range r.sources {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
