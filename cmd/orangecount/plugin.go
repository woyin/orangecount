// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"

	"orangecount/internal/plugins/builtin"
)

func runPlugin(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "orangecount plugin: expected list or describe")
		return 2
	}
	switch args[0] {
	case "list":
		return runPluginList(args[1:], stdout, stderr)
	case "describe":
		return runPluginDescribe(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "orangecount plugin: unknown subcommand %q\n", args[0])
		return 2
	}
}

func runPluginList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("plugin list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "orangecount plugin list: unexpected positional arguments")
		return 2
	}
	return writePluginJSON(stdout, stderr, builtin.CurrentManifest())
}

func runPluginDescribe(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("plugin describe", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "orangecount plugin describe: expected exactly one plugin name")
		return 2
	}
	name := fs.Arg(0)
	descriptor, ok := builtin.Lookup(name)
	if !ok {
		fmt.Fprintf(stderr, "orangecount plugin describe: unknown plugin %q\n", name)
		return 1
	}
	return writePluginJSON(stdout, stderr, descriptor)
}

func writePluginJSON(stdout, stderr io.Writer, value any) int {
	encoder := json.NewEncoder(stdout)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
