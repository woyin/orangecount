// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

// Package plugin defines the compiled-in Go plugin core for OrangeCount.
// Plugins are ordinary Go packages registered explicitly at process start; no
// runtime loading or external interpreter participates in a build.
package plugin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"orangecount/internal/diagnostic"
	"orangecount/internal/ledger"
	"orangecount/internal/source"
)

// Kind classifies the contribution of a compiled-in plugin.
type Kind string

const (
	// KindValidator plugins inspect a ledger and report diagnostics without
	// changing evaluated state.
	KindValidator Kind = "validator"
	// KindReport plugins contribute read-only native report providers.
	KindReport Kind = "report"
	// KindPriceSource plugins contribute read-only offline price sources.
	KindPriceSource Kind = "pricesource"
	// KindAuthoring plugins contribute reviewed ledger-writing proposals.
	KindAuthoring Kind = "authoring"
	// KindImporter plugins contribute local ledger import adapters.
	KindImporter Kind = "importer"
)

// Valid reports whether k is a kind this build understands.
func (k Kind) Valid() bool {
	switch k {
	case KindValidator, KindReport, KindPriceSource, KindAuthoring, KindImporter:
		return true
	default:
		return false
	}
}

// Capability declares a bounded permission claimed by a plugin descriptor.
type Capability string

const (
	// CapabilityReadOnly permits reading the loaded source and evaluated
	// ledger and emitting diagnostics without mutating either.
	CapabilityReadOnly Capability = "read-only"
	// CapabilitySourceWrite permits reviewed writes to ledger source files.
	CapabilitySourceWrite Capability = "source-write"
)

// Valid reports whether c is a capability this build understands.
func (c Capability) Valid() bool {
	return c == CapabilityReadOnly || c == CapabilitySourceWrite
}

// Descriptor identifies one compiled-in plugin and declares its kind, version,
// and capabilities.
type Descriptor struct {
	Name         string       `json:"name"`
	Version      string       `json:"version"`
	Kind         Kind         `json:"kind"`
	Capabilities []Capability `json:"capabilities"`
	Description  string       `json:"description,omitempty"`
}

// Validate reports whether d is a well-formed descriptor supported by this
// build. Capability order and duplicates do not affect validity.
func (d Descriptor) Validate() error {
	_, err := normalizeDescriptor(d)
	return err
}

func normalizeDescriptor(d Descriptor) (Descriptor, error) {
	if err := validateToken("name", d.Name); err != nil {
		return Descriptor{}, err
	}
	if err := validateToken("version", d.Version); err != nil {
		return Descriptor{}, err
	}
	if !d.Kind.Valid() {
		return Descriptor{}, fmt.Errorf("%w: unsupported kind %q", ErrInvalidDescriptor, d.Kind)
	}
	capabilities := make([]Capability, 0, len(d.Capabilities))
	seen := make(map[Capability]bool, len(d.Capabilities))
	for _, capability := range d.Capabilities {
		if !capability.Valid() {
			return Descriptor{}, fmt.Errorf("%w: unsupported capability %q", ErrInvalidDescriptor, capability)
		}
		if !seen[capability] {
			seen[capability] = true
			capabilities = append(capabilities, capability)
		}
	}
	sort.Slice(capabilities, func(i, j int) bool { return capabilities[i] < capabilities[j] })
	for _, required := range requiredCapabilities(d.Kind) {
		if !seen[required] {
			return Descriptor{}, fmt.Errorf("%w: %s plugin requires %s capability", ErrInvalidDescriptor, d.Kind, required)
		}
	}
	d.Capabilities = capabilities
	return d, nil
}

// requiredCapabilities returns the bounded permissions a kind must claim.
func requiredCapabilities(kind Kind) []Capability {
	if kind == KindAuthoring {
		return []Capability{CapabilityReadOnly, CapabilitySourceWrite}
	}
	return []Capability{CapabilityReadOnly}
}

func validateToken(field, value string) error {
	if value == "" || strings.TrimSpace(value) != value || strings.ContainsAny(value, " \t\r\n") {
		return fmt.Errorf("%w: %s must be a non-empty token", ErrInvalidDescriptor, field)
	}
	return nil
}

var (
	// ErrInvalidDescriptor marks a descriptor or registration that cannot be
	// accepted by the registry.
	ErrInvalidDescriptor = errors.New("plugin: invalid descriptor")
	// ErrDuplicatePlugin marks a registration whose name conflicts with an
	// existing plugin carrying different metadata.
	ErrDuplicatePlugin = errors.New("plugin: conflicting plugin registration")
)

// ValidationInput is the read-only ledger view supplied to validators.
// Validators must not mutate the input or any collection reachable from it.
type ValidationInput struct {
	Graph      *source.Graph
	Parsed     map[source.FileID]*ledger.File
	Evaluation ledger.Evaluation
	Options    ledger.EvalOptions
}

// Validator inspects a ledger without mutating it and returns diagnostics.
// Implementations must be deterministic and free of external side effects.
type Validator interface {
	Validate(input ValidationInput) []diagnostic.Diagnostic
}

type registration struct {
	descriptor Descriptor
	validator  Validator
}

// Registry collects compiled-in plugin registrations. The zero value is an
// empty registry ready for use. Registration is idempotent for identical
// descriptors and rejects conflicting duplicates.
type Registry struct {
	mu      sync.RWMutex
	entries map[string]registration
}

// NewRegistry returns an empty plugin registry.
func NewRegistry() *Registry { return &Registry{entries: map[string]registration{}} }

// Register adds a plugin implementation to the registry. Registering the same
// canonical descriptor more than once is a no-op; the first implementation is
// retained. A descriptor with the same name but different metadata returns
// ErrDuplicatePlugin and leaves the registry unchanged.
func (r *Registry) Register(descriptor Descriptor, validator Validator) error {
	if r == nil {
		return fmt.Errorf("%w: nil registry", ErrInvalidDescriptor)
	}
	normalized, err := normalizeDescriptor(descriptor)
	if err != nil {
		return err
	}
	if normalized.Kind == KindValidator && validator == nil {
		return fmt.Errorf("%w: validator is nil", ErrInvalidDescriptor)
	}
	if normalized.Kind != KindValidator && validator != nil {
		return fmt.Errorf("%w: %s plugin does not accept a validator", ErrInvalidDescriptor, normalized.Kind)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.entries == nil {
		r.entries = make(map[string]registration)
	}
	existing, ok := r.entries[normalized.Name]
	if ok {
		if descriptorsEqual(existing.descriptor, normalized) {
			return nil
		}
		return fmt.Errorf("%w: %s", ErrDuplicatePlugin, normalized.Name)
	}
	r.entries[normalized.Name] = registration{descriptor: copyDescriptor(normalized), validator: validator}
	return nil
}

func descriptorsEqual(a, b Descriptor) bool {
	if a.Name != b.Name || a.Version != b.Version || a.Kind != b.Kind || a.Description != b.Description || len(a.Capabilities) != len(b.Capabilities) {
		return false
	}
	for i := range a.Capabilities {
		if a.Capabilities[i] != b.Capabilities[i] {
			return false
		}
	}
	return true
}

func copyDescriptor(d Descriptor) Descriptor {
	d.Capabilities = append([]Capability(nil), d.Capabilities...)
	return d
}

// Set returns an immutable, deterministically ordered snapshot of the current
// registrations. Later registry mutations do not affect the returned set.
func (r *Registry) Set() PluginSet {
	if r == nil {
		return PluginSet{}
	}
	r.mu.RLock()
	entries := make([]registration, 0, len(r.entries))
	for _, entry := range r.entries {
		entry.descriptor = copyDescriptor(entry.descriptor)
		entries = append(entries, entry)
	}
	r.mu.RUnlock()
	sort.Slice(entries, func(i, j int) bool { return entries[i].descriptor.Name < entries[j].descriptor.Name })
	return PluginSet{entries: entries}
}

// PluginSet is an immutable, deterministically ordered set of compiled-in
// plugins. Its zero value is the empty set.
type PluginSet struct {
	entries []registration
}

// Empty reports whether the set contains no plugins.
func (s PluginSet) Empty() bool { return len(s.entries) == 0 }

// Len returns the number of plugins in the set.
func (s PluginSet) Len() int { return len(s.entries) }

// Descriptors returns defensive copies of the set's descriptors ordered by
// plugin name.
func (s PluginSet) Descriptors() []Descriptor {
	out := make([]Descriptor, len(s.entries))
	for i, entry := range s.entries {
		out[i] = copyDescriptor(entry.descriptor)
	}
	return out
}

// Validators returns the registered validator implementations in the same
// order as Descriptors. Entries for non-validator plugins are nil.
func (s PluginSet) Validators() []Validator {
	out := make([]Validator, len(s.entries))
	for i, entry := range s.entries {
		out[i] = entry.validator
	}
	return out
}

// Version returns a deterministic identity over the set's descriptors and
// their versions. The empty set has an empty version so callers preserve
// baseline snapshot identities when no plugin is registered.
func (s PluginSet) Version() string {
	if len(s.entries) == 0 {
		return ""
	}
	type descriptorIdentity struct {
		Name         string
		Version      string
		Kind         Kind
		Capabilities []Capability
	}
	descriptors := make([]descriptorIdentity, len(s.entries))
	for i, entry := range s.entries {
		descriptors[i] = descriptorIdentity{
			Name:         entry.descriptor.Name,
			Version:      entry.descriptor.Version,
			Kind:         entry.descriptor.Kind,
			Capabilities: append([]Capability(nil), entry.descriptor.Capabilities...),
		}
	}
	identity, _ := json.Marshal(descriptors)
	sum := sha256.Sum256(identity)
	return hex.EncodeToString(sum[:])[:16]
}
