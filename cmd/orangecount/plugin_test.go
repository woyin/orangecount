// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"reflect"
	"strings"
	"testing"

	"orangecount/internal/plugin"
	"orangecount/internal/plugins/builtin"
	"orangecount/internal/snapshot"
)

func TestRunPluginListReturnsBuiltinManifest(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"plugin", "list"}, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var manifest builtin.Manifest
	if err := json.Unmarshal(stdout.Bytes(), &manifest); err != nil {
		t.Fatalf("invalid manifest JSON: %v (%q)", err, stdout.String())
	}
	if !reflect.DeepEqual(manifest.Plugins, builtin.Descriptors()) {
		t.Fatalf("manifest plugins=%+v want=%+v", manifest.Plugins, builtin.Descriptors())
	}
	names := make(map[string]bool, len(manifest.Plugins))
	for _, descriptor := range manifest.Plugins {
		names[descriptor.Name] = true
	}
	for _, want := range []string{
		"builtin.validator.core",
		"builtin.report.accounts",
		"builtin.pricesource.eastmoney",
		"builtin.pricesource.manual",
		"builtin.authoring.price",
		"builtin.importer.csv",
	} {
		if !names[want] {
			t.Fatalf("plugin list is missing %q: %s", want, stdout.String())
		}
	}
}

func TestRunPluginDescribeReturnsDescriptor(t *testing.T) {
	for _, want := range builtin.Descriptors() {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"plugin", "describe", want.Name}, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
			t.Fatalf("describe %s code=%d stdout=%q stderr=%q", want.Name, code, stdout.String(), stderr.String())
		}
		var got plugin.Descriptor
		if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
			t.Fatalf("describe %s invalid JSON: %v", want.Name, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("describe %s=%+v want=%+v", want.Name, got, want)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"plugin", "describe", "builtin.missing"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "unknown plugin") {
		t.Fatalf("unknown plugin code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestRunPluginValidationAndErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	for _, args := range [][]string{
		{"plugin"},
		{"plugin", "bogus"},
		{"plugin", "list", "extra"},
		{"plugin", "list", "--bad"},
		{"plugin", "describe"},
		{"plugin", "describe", "a", "b"},
		{"plugin", "describe", "--bad", "builtin.validator.core"},
	} {
		stdout.Reset()
		stderr.Reset()
		if code := run(args, &stdout, &stderr); code != 2 {
			t.Fatalf("args=%v code=%d stdout=%q stderr=%q", args, code, stdout.String(), stderr.String())
		}
	}
	if code := runPluginList(nil, failingWriter{}, &stderr); code != 1 {
		t.Fatalf("failing list writer code=%d", code)
	}
	if code := runPluginDescribe([]string{"builtin.validator.core"}, failingWriter{}, &stderr); code != 1 {
		t.Fatalf("failing describe writer code=%d", code)
	}
	stdout.Reset()
	if code := run(nil, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "orangecount plugin") {
		t.Fatalf("help code=%d stdout=%q", code, stdout.String())
	}
}

func parseTestBuildOptions(t *testing.T, args ...string) *snapshot.BuildOptions {
	t.Helper()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	options := buildOptionsFlag(fs)
	if err := fs.Parse(args); err != nil {
		t.Fatalf("parse %v: %v", args, err)
	}
	return options
}

func TestCLIPluginsFlagDefaultsAndBuiltinBinding(t *testing.T) {
	entry := writeLedger(t, "2000-01-01 open Assets:Cash USD\n2000-01-01 open Equity:Opening USD\n2000-01-02 * \"seed\"\n  Assets:Cash 1 USD\n  Equity:Opening -1 USD\n")
	defaults := parseTestBuildOptions(t)
	if !defaults.Plugins.Empty() {
		t.Fatalf("default plugin set is not empty: %+v", defaults.Plugins.Descriptors())
	}
	none := parseTestBuildOptions(t, "--plugins", "none")
	if !none.Plugins.Empty() {
		t.Fatalf("--plugins none selected %d plugins", none.Plugins.Len())
	}
	enabled := parseTestBuildOptions(t, "--plugins", "builtin")
	want, err := builtin.Set()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(enabled.Plugins.Descriptors(), want.Descriptors()) || enabled.Plugins.Version() != want.Version() {
		t.Fatalf("--plugins builtin=%+v want=%+v", enabled.Plugins.Descriptors(), want.Descriptors())
	}

	baseline := snapshot.BuildWithOptions(entry, *defaults)
	if baseline.Snapshot == nil {
		t.Fatalf("baseline build failed: %+v", baseline.Diagnostics)
	}
	withBuiltin := snapshot.BuildWithOptions(entry, *enabled)
	if withBuiltin.Snapshot == nil {
		t.Fatalf("builtin build failed: %+v", withBuiltin.Diagnostics)
	}
	if withBuiltin.Snapshot.ID == baseline.Snapshot.ID {
		t.Fatal("builtin plugin set was not bound into snapshot identity")
	}
	if !reflect.DeepEqual(withBuiltin.Diagnostics, baseline.Diagnostics) ||
		!reflect.DeepEqual(withBuiltin.Snapshot.Evaluation(), baseline.Snapshot.Evaluation()) {
		t.Fatal("builtin plugin set changed baseline ledger results")
	}

	var stdout, stderr bytes.Buffer
	_, store, code := serveInitialSnapshot(entry, "en", &stdout, &stderr, *enabled, false)
	if code != 0 || store == nil || store.Current() == nil || store.Current().ID != withBuiltin.Snapshot.ID {
		t.Fatalf("serve initial snapshot code=%d store=%v stdout=%q stderr=%q", code, store, stdout.String(), stderr.String())
	}
	reloaded := store.Reload(entry, snapshot.BuildOptions{})
	if reloaded.Snapshot == nil || reloaded.Snapshot.ID != withBuiltin.Snapshot.ID {
		t.Fatalf("serve reload dropped builtin plugin set: %+v", reloaded.Diagnostics)
	}
}

func TestCLIPluginsFlagCommandsAcceptBuiltinAndNone(t *testing.T) {
	entry := writeLedger(t, "2000-01-01 open Assets:Cash USD\n2000-01-01 open Equity:Opening USD\n2000-01-02 * \"seed\"\n  Assets:Cash 1 USD\n  Equity:Opening -1 USD\n")
	for _, base := range [][]string{
		{"check", entry},
		{"query", "--csv", entry, "SELECT account FROM accounts ORDER BY account"},
		{"report", "--format", "csv", entry, "accounts"},
	} {
		var baselineOut, baselineErr bytes.Buffer
		if code := run(base, &baselineOut, &baselineErr); code != 0 || baselineErr.Len() != 0 {
			t.Fatalf("args=%v code=%d stdout=%q stderr=%q", base, code, baselineOut.String(), baselineErr.String())
		}
		for _, value := range []string{"none", "builtin"} {
			args := append([]string{base[0], "--plugins", value}, base[1:]...)
			var stdout, stderr bytes.Buffer
			if code := run(args, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
				t.Fatalf("args=%v code=%d stdout=%q stderr=%q", args, code, stdout.String(), stderr.String())
			}
			if stdout.String() != baselineOut.String() {
				t.Fatalf("args=%v changed output: %q vs %q", args, stdout.String(), baselineOut.String())
			}
		}
	}
}

func TestCLIPluginsFlagRejectsUnknownValue(t *testing.T) {
	entry := writeLedger(t, "2000-01-01 open Assets:Cash USD\n")
	for _, command := range [][]string{
		{"check", "--plugins", "bogus", entry},
		{"query", "--plugins", "bogus", entry, "SELECT 1"},
		{"report", "--plugins", "bogus", entry, "accounts"},
		{"serve", "--plugins", "bogus", entry},
		{"export", "--plugins", "bogus", entry},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(command, &stdout, &stderr); code != 2 {
			t.Fatalf("args=%v code=%d stdout=%q stderr=%q", command, code, stdout.String(), stderr.String())
		}
		if !strings.Contains(stderr.String(), "unsupported plugin set") || !strings.Contains(stderr.String(), "expected builtin or none") {
			t.Fatalf("args=%v stderr=%q", command, stderr.String())
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"check", "--plugins=", entry}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "unsupported plugin set") {
		t.Fatalf("empty plugin set code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}
