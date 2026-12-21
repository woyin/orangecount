// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

// Package builtin declares the compiled-in plugin manifest for OrangeCount.
// Each built-in validator, report, price source, authoring entry, and import
// adapter has an explicit stable descriptor; nothing is discovered or loaded
// at runtime.
package builtin

import (
	"fmt"
	"sort"

	"orangecount/internal/plugin"
	"orangecount/internal/report"
)

// Version is the manifest version shared by every built-in plugin descriptor.
// Bump it when a built-in capability's contract changes.
const Version = "1.0.0"

const validatorName = "builtin.validator.core"

var (
	priceSourceKinds    = []string{"csv", "eastmoney", "ecb", "fixed", "manual", "sge", "tencent", "yahoo"}
	authoringEntryTypes = []string{"balance", "note", "price", "transaction"}
	importerAdapters    = []string{"beancount", "csv"}
)

// Manifest is the stable, serializable inventory of compiled-in plugin
// descriptors ordered by plugin name.
type Manifest struct {
	Plugins []plugin.Descriptor `json:"plugins"`
}

// Descriptors returns every compiled-in plugin descriptor ordered by name.
// The result is a defensive copy so callers cannot mutate the manifest.
func Descriptors() []plugin.Descriptor {
	descriptors := make([]plugin.Descriptor, 0, 1+len(report.CoreReportIDs())+len(priceSourceKinds)+len(authoringEntryTypes)+len(importerAdapters))
	descriptors = append(descriptors, validatorDescriptor())
	for _, id := range report.CoreReportIDs() {
		descriptors = append(descriptors, reportDescriptor(id))
	}
	for _, kind := range priceSourceKinds {
		descriptors = append(descriptors, priceSourceDescriptor(kind))
	}
	for _, entryType := range authoringEntryTypes {
		descriptors = append(descriptors, authoringDescriptor(entryType))
	}
	for _, adapter := range importerAdapters {
		descriptors = append(descriptors, importerDescriptor(adapter))
	}
	sort.Slice(descriptors, func(i, j int) bool { return descriptors[i].Name < descriptors[j].Name })
	return cloneDescriptors(descriptors)
}

// CurrentManifest returns the stable manifest of compiled-in plugins.
func CurrentManifest() Manifest {
	return Manifest{Plugins: Descriptors()}
}

// Lookup returns the descriptor registered under name.
func Lookup(name string) (plugin.Descriptor, bool) {
	for _, descriptor := range Descriptors() {
		if descriptor.Name == name {
			return cloneDescriptor(descriptor), true
		}
	}
	return plugin.Descriptor{}, false
}

// Register explicitly adds every compiled-in plugin descriptor to registry.
// The built-in validator implementation is supplied for validator descriptors;
// other kinds contribute metadata-only descriptors.
func Register(registry *plugin.Registry) error {
	if registry == nil {
		return fmt.Errorf("%w: nil registry", plugin.ErrInvalidDescriptor)
	}
	for _, descriptor := range Descriptors() {
		var validator plugin.Validator
		if descriptor.Kind == plugin.KindValidator {
			validator = coreValidator{}
		}
		if err := registry.Register(descriptor, validator); err != nil {
			return err
		}
	}
	return nil
}

// NewRegistry creates a registry populated with every compiled-in plugin.
func NewRegistry() (*plugin.Registry, error) {
	registry := plugin.NewRegistry()
	if err := Register(registry); err != nil {
		return nil, err
	}
	return registry, nil
}

// Set returns the immutable plugin set containing every compiled-in plugin.
func Set() (plugin.PluginSet, error) {
	registry, err := NewRegistry()
	if err != nil {
		return plugin.PluginSet{}, err
	}
	return registry.Set(), nil
}

func validatorDescriptor() plugin.Descriptor {
	return plugin.Descriptor{
		Name:         validatorName,
		Version:      Version,
		Kind:         plugin.KindValidator,
		Capabilities: []plugin.Capability{plugin.CapabilityReadOnly},
		Description:  "Compiled-in read-only validation baseline",
	}
}

func reportDescriptor(id string) plugin.Descriptor {
	return plugin.Descriptor{
		Name:         "builtin.report." + id,
		Version:      Version,
		Kind:         plugin.KindReport,
		Capabilities: []plugin.Capability{plugin.CapabilityReadOnly},
		Description:  "Compiled-in report provider: " + id,
	}
}

func priceSourceDescriptor(kind string) plugin.Descriptor {
	description := "Compiled-in price source: " + kind
	if kind == "eastmoney" {
		description = "Compiled-in experimental online price source: eastmoney (China fund historical NAV)"
	}
	if kind == "yahoo" {
		description = "Compiled-in experimental online price source: yahoo chart"
	}
	if kind == "sge" {
		description = "Compiled-in online price source: Shanghai Gold Exchange"
	}
	return plugin.Descriptor{
		Name:         "builtin.pricesource." + kind,
		Version:      Version,
		Kind:         plugin.KindPriceSource,
		Capabilities: []plugin.Capability{plugin.CapabilityReadOnly},
		Description:  description,
	}
}

func authoringDescriptor(entryType string) plugin.Descriptor {
	return plugin.Descriptor{
		Name:         "builtin.authoring." + entryType,
		Version:      Version,
		Kind:         plugin.KindAuthoring,
		Capabilities: []plugin.Capability{plugin.CapabilityReadOnly, plugin.CapabilitySourceWrite},
		Description:  "Compiled-in reviewed authoring entry: " + entryType,
	}
}

func importerDescriptor(adapter string) plugin.Descriptor {
	return plugin.Descriptor{
		Name:         "builtin.importer." + adapter,
		Version:      Version,
		Kind:         plugin.KindImporter,
		Capabilities: []plugin.Capability{plugin.CapabilityReadOnly},
		Description:  "Compiled-in local import adapter: " + adapter,
	}
}

func cloneDescriptors(descriptors []plugin.Descriptor) []plugin.Descriptor {
	out := make([]plugin.Descriptor, len(descriptors))
	for i, descriptor := range descriptors {
		out[i] = cloneDescriptor(descriptor)
	}
	return out
}

func cloneDescriptor(descriptor plugin.Descriptor) plugin.Descriptor {
	descriptor.Capabilities = append([]plugin.Capability(nil), descriptor.Capabilities...)
	return descriptor
}
