// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package snapshot

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"orangecount/internal/diagnostic"
	"orangecount/internal/ledger"
	"orangecount/internal/plugin"
	"orangecount/internal/source"
)

type snapshotStubValidator struct{}

func (snapshotStubValidator) Validate(plugin.ValidationInput) []diagnostic.Diagnostic {
	return nil
}

func testPluginDescriptor(name, version string) plugin.Descriptor {
	return plugin.Descriptor{
		Name:         name,
		Version:      version,
		Kind:         plugin.KindValidator,
		Capabilities: []plugin.Capability{plugin.CapabilityReadOnly},
	}
}

func buildPluginSet(t *testing.T, descriptors ...plugin.Descriptor) plugin.PluginSet {
	t.Helper()
	registry := plugin.NewRegistry()
	for _, descriptor := range descriptors {
		if err := registry.Register(descriptor, snapshotStubValidator{}); err != nil {
			t.Fatalf("register %s: %v", descriptor.Name, err)
		}
	}
	return registry.Set()
}

func baselineSnapshotID(graph *source.Graph, options BuildOptions) string {
	hash := sha256.New()
	for _, id := range graph.Order {
		file := graph.File(id)
		if file == nil {
			continue
		}
		hash.Write([]byte(file.Path))
		hash.Write([]byte{0})
		hash.Write(file.Data)
		hash.Write([]byte{0})
	}
	identity, _ := json.Marshal(struct {
		Profile        ledger.SemanticsProfile
		Revision       string
		Tolerance      string
		InferTolerance bool
	}{options.Evaluation.SemanticsProfile, options.Evaluation.SemanticsProfile.EvaluationRevision(), options.Evaluation.DefaultTolerance.String(), options.Evaluation.InferDecimalTolerance})
	hash.Write(identity)
	return hex.EncodeToString(hash.Sum(nil))[:16]
}

func TestEmptyPluginSetPreservesBaselineSnapshotID(t *testing.T) {
	entry := "../../testdata/fixtures/semantics/lifo-explicit.bean"
	result := Build(entry)
	if result.Snapshot == nil {
		t.Fatalf("build failed: %+v", result.Diagnostics)
	}
	options, err := (ledger.EvalOptions{}).Normalized()
	if err != nil {
		t.Fatal(err)
	}
	baseline := baselineSnapshotID(result.Graph, BuildOptions{Evaluation: options})
	if result.Snapshot.ID != baseline {
		t.Fatalf("empty plugin set changed snapshot ID: got=%s want=%s", result.Snapshot.ID, baseline)
	}
	explicit := BuildWithOptions(entry, BuildOptions{Evaluation: options, Plugins: plugin.PluginSet{}})
	if explicit.Snapshot == nil || explicit.Snapshot.ID != baseline {
		t.Fatalf("explicit empty plugin set changed snapshot ID: %+v", explicit)
	}
}

func TestPluginSetVersionChangesSnapshotIDStably(t *testing.T) {
	entry := "../../testdata/fixtures/semantics/lifo-explicit.bean"
	base := Build(entry)
	if base.Snapshot == nil {
		t.Fatalf("build failed: %+v", base.Diagnostics)
	}
	first := BuildWithOptions(entry, BuildOptions{Plugins: buildPluginSet(t, testPluginDescriptor("example.validator", "1.0.0"))})
	if first.Snapshot == nil {
		t.Fatalf("plugin build failed: %+v", first.Diagnostics)
	}
	if first.Snapshot.ID == base.Snapshot.ID {
		t.Fatal("non-empty plugin set did not change snapshot ID")
	}

	alpha := testPluginDescriptor("example.alpha", "1.0.0")
	beta := testPluginDescriptor("example.beta", "2.0.0")
	forward := BuildWithOptions(entry, BuildOptions{Plugins: buildPluginSet(t, alpha, beta)})
	reverse := BuildWithOptions(entry, BuildOptions{Plugins: buildPluginSet(t, beta, alpha)})
	if forward.Snapshot == nil || reverse.Snapshot == nil {
		t.Fatalf("plugin builds failed: %+v / %+v", forward.Diagnostics, reverse.Diagnostics)
	}
	if forward.Snapshot.ID != reverse.Snapshot.ID {
		t.Fatalf("snapshot ID depends on plugin registration order: %s vs %s", forward.Snapshot.ID, reverse.Snapshot.ID)
	}

	changedVersion := BuildWithOptions(entry, BuildOptions{Plugins: buildPluginSet(t, testPluginDescriptor("example.validator", "1.1.0"))})
	if changedVersion.Snapshot == nil {
		t.Fatalf("changed plugin version build failed: %+v", changedVersion.Diagnostics)
	}
	if changedVersion.Snapshot.ID == first.Snapshot.ID {
		t.Fatal("plugin version did not change snapshot ID")
	}
}
