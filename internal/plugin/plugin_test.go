// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package plugin

import (
	"errors"
	"reflect"
	"testing"

	"orangecount/internal/diagnostic"
	"orangecount/internal/source"
)

type fixtureValidator struct {
	label string
}

func (v fixtureValidator) Validate(input ValidationInput) []diagnostic.Diagnostic {
	if v.label == "report" {
		return []diagnostic.Diagnostic{diagnostic.New("T-PLUGIN", diagnostic.Warning, source.Span{})}
	}
	return nil
}

func testDescriptor(name, version string) Descriptor {
	return Descriptor{
		Name:         name,
		Version:      version,
		Kind:         KindValidator,
		Capabilities: []Capability{CapabilityReadOnly},
	}
}

func TestRegistryStableRegistrationOrderAndDedup(t *testing.T) {
	alpha := testDescriptor("example.alpha", "1.0.0")
	beta := testDescriptor("example.beta", "2.0.0")

	first := NewRegistry()
	for _, descriptor := range []Descriptor{alpha, beta} {
		if err := first.Register(descriptor, fixtureValidator{label: descriptor.Name}); err != nil {
			t.Fatalf("register %s: %v", descriptor.Name, err)
		}
	}
	second := NewRegistry()
	for _, descriptor := range []Descriptor{beta, alpha} {
		if err := second.Register(descriptor, fixtureValidator{label: descriptor.Name}); err != nil {
			t.Fatalf("register %s: %v", descriptor.Name, err)
		}
	}

	firstSet, secondSet := first.Set(), second.Set()
	if !reflect.DeepEqual(firstSet.Descriptors(), secondSet.Descriptors()) {
		t.Fatalf("descriptor order depends on registration order: %+v vs %+v", firstSet.Descriptors(), secondSet.Descriptors())
	}
	if firstSet.Version() == "" || firstSet.Version() != secondSet.Version() {
		t.Fatalf("set version is unstable: %q vs %q", firstSet.Version(), secondSet.Version())
	}
	got := firstSet.Descriptors()
	if len(got) != 2 || got[0].Name != alpha.Name || got[1].Name != beta.Name {
		t.Fatalf("descriptors are not sorted by name: %+v", got)
	}

	before := firstSet.Version()
	duplicate := testDescriptor(alpha.Name, alpha.Version)
	duplicate.Capabilities = []Capability{CapabilityReadOnly, CapabilityReadOnly}
	if err := first.Register(duplicate, fixtureValidator{label: "ignored"}); err != nil {
		t.Fatalf("identical duplicate rejected: %v", err)
	}
	after := first.Set()
	if after.Len() != 2 || after.Version() != before {
		t.Fatalf("duplicate registration changed set: len=%d version=%q want %q", after.Len(), after.Version(), before)
	}
	if len(after.Descriptors()[0].Capabilities) != 1 {
		t.Fatalf("duplicate capabilities were not canonicalized: %+v", after.Descriptors()[0])
	}
}

func TestRegistryRejectsConflictingDuplicate(t *testing.T) {
	registry := NewRegistry()
	original := testDescriptor("example.validator", "1.0.0")
	if err := registry.Register(original, fixtureValidator{}); err != nil {
		t.Fatal(err)
	}
	version := registry.Set().Version()

	conflict := testDescriptor("example.validator", "2.0.0")
	if err := registry.Register(conflict, fixtureValidator{}); !errors.Is(err, ErrDuplicatePlugin) {
		t.Fatalf("conflicting duplicate error=%v, want %v", err, ErrDuplicatePlugin)
	}
	got := registry.Set()
	if got.Version() != version || !reflect.DeepEqual(got.Descriptors()[0], original) {
		t.Fatalf("conflict changed registry state: %+v", got.Descriptors())
	}
}

func TestRegistryRejectsInvalidDescriptors(t *testing.T) {
	base := testDescriptor("example.validator", "1.0.0")
	cases := []struct {
		name       string
		descriptor Descriptor
		validator  Validator
	}{
		{name: "empty name", descriptor: Descriptor{Name: "", Version: "1.0.0", Kind: KindValidator, Capabilities: []Capability{CapabilityReadOnly}}, validator: fixtureValidator{}},
		{name: "padded name", descriptor: Descriptor{Name: " example", Version: "1.0.0", Kind: KindValidator, Capabilities: []Capability{CapabilityReadOnly}}, validator: fixtureValidator{}},
		{name: "empty version", descriptor: Descriptor{Name: "example.validator", Version: "", Kind: KindValidator, Capabilities: []Capability{CapabilityReadOnly}}, validator: fixtureValidator{}},
		{name: "unknown kind", descriptor: Descriptor{Name: "example.validator", Version: "1.0.0", Kind: "transform", Capabilities: []Capability{CapabilityReadOnly}}, validator: fixtureValidator{}},
		{name: "unknown capability", descriptor: Descriptor{Name: "example.validator", Version: "1.0.0", Kind: KindValidator, Capabilities: []Capability{"write"}}, validator: fixtureValidator{}},
		{name: "missing read-only capability", descriptor: Descriptor{Name: "example.validator", Version: "1.0.0", Kind: KindValidator}, validator: fixtureValidator{}},
		{name: "nil validator", descriptor: base, validator: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			registry := NewRegistry()
			if err := registry.Register(tc.descriptor, tc.validator); !errors.Is(err, ErrInvalidDescriptor) {
				t.Fatalf("Register error=%v, want %v", err, ErrInvalidDescriptor)
			}
			if !registry.Set().Empty() {
				t.Fatalf("invalid registration mutated registry: %+v", registry.Set().Descriptors())
			}
		})
	}
}

func TestPluginSetIsImmutableAndCarriesValidators(t *testing.T) {
	var empty PluginSet
	if !empty.Empty() || empty.Len() != 0 || empty.Version() != "" || len(empty.Descriptors()) != 0 {
		t.Fatalf("zero PluginSet is not baseline empty: %+v", empty)
	}

	registry := &Registry{}
	descriptor := testDescriptor("example.validator", "1.0.0")
	if err := registry.Register(descriptor, fixtureValidator{label: "report"}); err != nil {
		t.Fatal(err)
	}
	set := registry.Set()
	version := set.Version()
	if set.Empty() || set.Len() != 1 || version == "" {
		t.Fatalf("set=%+v version=%q", set.Descriptors(), version)
	}
	validators := set.Validators()
	if len(validators) != 1 || validators[0] == nil {
		t.Fatalf("validators not retained: %+v", validators)
	}
	if diagnostics := validators[0].Validate(ValidationInput{}); len(diagnostics) != 1 || diagnostics[0].Code != "T-PLUGIN" {
		t.Fatalf("validator not callable: %+v", diagnostics)
	}

	descriptors := set.Descriptors()
	descriptors[0].Name = "mutated"
	descriptors[0].Capabilities[0] = "mutated"
	if got := set.Descriptors(); got[0].Name != "example.validator" || got[0].Capabilities[0] != CapabilityReadOnly {
		t.Fatalf("descriptor accessor leaked mutable state: %+v", got)
	}
	if err := registry.Register(testDescriptor("example.other", "1.0.0"), fixtureValidator{}); err != nil {
		t.Fatal(err)
	}
	if set.Len() != 1 || set.Version() != version {
		t.Fatalf("later registry mutation changed earlier PluginSet: %+v", set.Descriptors())
	}
	if registry.Set().Version() == version {
		t.Fatal("new registration did not change set version")
	}
}

func TestPluginSetVersionTracksPluginVersion(t *testing.T) {
	build := func(version string) PluginSet {
		registry := NewRegistry()
		if err := registry.Register(testDescriptor("example.validator", version), fixtureValidator{}); err != nil {
			t.Fatal(err)
		}
		return registry.Set()
	}
	v1, v2 := build("1.0.0"), build("1.1.0")
	if v1.Version() == v2.Version() {
		t.Fatalf("plugin version did not affect set version: %q", v1.Version())
	}
	if build("1.0.0").Version() != v1.Version() {
		t.Fatal("same plugin descriptor produced a different set version")
	}
}
