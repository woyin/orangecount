// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package plugin

import (
	"errors"
	"testing"
)

func TestRegistryAcceptsNonValidatorKinds(t *testing.T) {
	readOnly := []Capability{CapabilityReadOnly}
	cases := []struct {
		name       string
		descriptor Descriptor
	}{
		{name: "report", descriptor: Descriptor{Name: "example.report", Version: "1.0.0", Kind: KindReport, Capabilities: readOnly}},
		{name: "pricesource", descriptor: Descriptor{Name: "example.pricesource", Version: "1.0.0", Kind: KindPriceSource, Capabilities: readOnly}},
		{name: "importer", descriptor: Descriptor{Name: "example.importer", Version: "1.0.0", Kind: KindImporter, Capabilities: readOnly}},
		{name: "authoring", descriptor: Descriptor{Name: "example.authoring", Version: "1.0.0", Kind: KindAuthoring, Capabilities: []Capability{CapabilitySourceWrite, CapabilityReadOnly}}},
	}
	registry := NewRegistry()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := registry.Register(tc.descriptor, nil); err != nil {
				t.Fatalf("register %s: %v", tc.name, err)
			}
		})
	}
	set := registry.Set()
	if set.Len() != len(cases) {
		t.Fatalf("set len=%d want=%d", set.Len(), len(cases))
	}
	for index, descriptor := range set.Descriptors() {
		if descriptor.Kind == KindAuthoring {
			if len(descriptor.Capabilities) != 2 || descriptor.Capabilities[0] != CapabilityReadOnly || descriptor.Capabilities[1] != CapabilitySourceWrite {
				t.Fatalf("authoring capabilities were not canonicalized: %+v", descriptor.Capabilities)
			}
		}
		if set.Validators()[index] != nil {
			t.Fatalf("non-validator %q yielded a validator", descriptor.Name)
		}
	}
}

func TestRegistryRejectsInvalidKindCapabilitiesAndValidators(t *testing.T) {
	cases := []struct {
		name       string
		descriptor Descriptor
		validator  Validator
	}{
		{
			name:       "authoring missing source-write",
			descriptor: Descriptor{Name: "example.authoring", Version: "1.0.0", Kind: KindAuthoring, Capabilities: []Capability{CapabilityReadOnly}},
		},
		{
			name:       "report missing read-only",
			descriptor: Descriptor{Name: "example.report", Version: "1.0.0", Kind: KindReport},
		},
		{
			name:       "non-validator with validator",
			descriptor: Descriptor{Name: "example.report", Version: "1.0.0", Kind: KindReport, Capabilities: []Capability{CapabilityReadOnly}},
			validator:  fixtureValidator{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			registry := NewRegistry()
			if err := registry.Register(tc.descriptor, tc.validator); !errors.Is(err, ErrInvalidDescriptor) {
				t.Fatalf("Register error=%v want %v", err, ErrInvalidDescriptor)
			}
			if !registry.Set().Empty() {
				t.Fatalf("invalid registration mutated registry: %+v", registry.Set().Descriptors())
			}
		})
	}
}

func TestRegistryDuplicateComparesDescription(t *testing.T) {
	registry := NewRegistry()
	ready := Descriptor{Name: "example.report", Version: "1.0.0", Kind: KindReport, Capabilities: []Capability{CapabilityReadOnly}, Description: "first"}
	if err := registry.Register(ready, nil); err != nil {
		t.Fatal(err)
	}
	changed := ready
	changed.Description = "second"
	if err := registry.Register(changed, nil); !errors.Is(err, ErrDuplicatePlugin) {
		t.Fatalf("changed description error=%v want %v", err, ErrDuplicatePlugin)
	}
}
