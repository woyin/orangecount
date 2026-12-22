// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package importer

import (
	"fmt"
	"sort"
	"sync"
)

type registration struct {
	descriptor Descriptor
	importer   Importer
}

// Registry maps unique adapter IDs to compiled-in importers. The zero value is
// an empty registry ready for use; concurrent reads and registration are safe.
type Registry struct {
	mu            sync.RWMutex
	registrations map[string]registration
}

// NewRegistry builds a registry by registering importers in order. It fails on
// a nil, invalid, or duplicate importer.
func NewRegistry(importers ...Importer) (*Registry, error) {
	registry := &Registry{}
	for _, implementation := range importers {
		if err := registry.Register(implementation); err != nil {
			return nil, err
		}
	}
	return registry, nil
}

// NewCoreRegistry returns a registry with the built-in Beancount and CSV
// importers registered. Built-in descriptors are fixed, so registration cannot
// fail.
func NewCoreRegistry() *Registry {
	registry := &Registry{}
	for _, implementation := range []Importer{NewBeancount(), NewAlipay(), NewWeChat(), NewCMBCredit(), NewCGBCredit(), NewCSV()} {
		if err := registry.Register(implementation); err != nil {
			panic(fmt.Sprintf("importer: invalid core registration: %v", err))
		}
	}
	return registry
}

// Register adds implementation under its descriptor ID. Duplicate IDs are
// rejected and leave the registry unchanged.
func (r *Registry) Register(implementation Importer) error {
	if r == nil {
		return fmt.Errorf("%w: nil registry", ErrInvalidImporter)
	}
	if implementation == nil {
		return fmt.Errorf("%w: importer is nil", ErrInvalidImporter)
	}
	descriptor, err := normalizeDescriptor(implementation.Descriptor())
	if err != nil {
		return err
	}
	id := NormalizeID(descriptor.ID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.registrations == nil {
		r.registrations = make(map[string]registration)
	}
	if _, exists := r.registrations[id]; exists {
		return fmt.Errorf("%w: %q", ErrDuplicateImporter, descriptor.ID)
	}
	r.registrations[id] = registration{descriptor: copyDescriptor(descriptor), importer: implementation}
	return nil
}

// Lookup returns the importer registered for id.
func (r *Registry) Lookup(id string) (Importer, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.registrations[NormalizeID(id)]
	return entry.importer, ok
}

// IDs returns the registered adapter IDs in sorted order.
func (r *Registry) IDs() []string {
	if r == nil {
		return []string{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	ids := make([]string, 0, len(r.registrations))
	for id := range r.registrations {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Descriptors returns defensive copies of the registered descriptors in
// sorted ID order.
func (r *Registry) Descriptors() []Descriptor {
	if r == nil {
		return []Descriptor{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	ids := make([]string, 0, len(r.registrations))
	for id := range r.registrations {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	descriptors := make([]Descriptor, 0, len(ids))
	for _, id := range ids {
		descriptors = append(descriptors, copyDescriptor(r.registrations[id].descriptor))
	}
	return descriptors
}

// Resolve returns the named importer, normalizing adapter IDs and returning
// ErrUnknownImporter for an unregistered adapter.
func (r *Registry) Resolve(id string) (Importer, error) {
	implementation, ok := r.Lookup(id)
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownImporter, id)
	}
	return implementation, nil
}

// Detect asks the registered importers in sorted ID order and returns the
// first one recognizing input.
func (r *Registry) Detect(input DetectInput) (Importer, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil registry", ErrInvalidImporter)
	}
	r.mu.RLock()
	ids := make([]string, 0, len(r.registrations))
	for id := range r.registrations {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	implementations := make([]Importer, 0, len(ids))
	var genericCSV Importer
	for _, id := range ids {
		if id == "csv" {
			genericCSV = r.registrations[id].importer
			continue
		}
		implementations = append(implementations, r.registrations[id].importer)
	}
	if genericCSV != nil {
		implementations = append(implementations, genericCSV)
	}
	r.mu.RUnlock()
	for _, implementation := range implementations {
		if implementation.Detect(input) {
			return implementation, nil
		}
	}
	return nil, fmt.Errorf("%w: %q", ErrUndetected, input.Path)
}

// Convert dispatches input to the named importer and validates that the result
// carries only standard source text or entries.
func (r *Registry) Convert(adapter string, input Input) (Result, error) {
	implementation, err := r.Resolve(adapter)
	if err != nil {
		return Result{}, err
	}
	result, err := implementation.Import(input)
	if err != nil {
		return Result{}, err
	}
	if err := result.Validate(); err != nil {
		return Result{}, err
	}
	return result, nil
}
