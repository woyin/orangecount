// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"orangecount/internal/plugin"
	"orangecount/internal/plugins/builtin"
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
