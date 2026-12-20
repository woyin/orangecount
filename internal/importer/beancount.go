// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package importer

import (
	"regexp"
	"strings"
)

var beancountDirective = regexp.MustCompile(`\A(?:\d{4}-\d{2}-\d{2}\s+(?:txn|[*!&?]|open|close|commodity|pad|balance|price|note|event|query|custom|document)\b|(?:option|include|plugin|pushtag|poptag|pushmeta|popmeta)\b)`)

// Beancount imports standard Beancount source text unchanged. Validation and
// evaluation happen in the preview pipeline; this adapter only recognizes and
// passes through source text.
type Beancount struct{}

// NewBeancount returns the standard Beancount text importer.
func NewBeancount() Importer { return Beancount{} }

// Descriptor returns the Beancount adapter metadata.
func (Beancount) Descriptor() Descriptor {
	return Descriptor{
		ID:         "beancount",
		Label:      "Beancount source",
		Extensions: []string{".bean", ".beancount"},
	}
}

// Detect recognizes Beancount file extensions, or directive-shaped content when
// the file name has no extension.
func (b Beancount) Detect(input DetectInput) bool {
	if allowed, hasExtension := extensionAllowed(b.Descriptor(), input.Path); hasExtension {
		return allowed
	}
	for _, line := range strings.Split(input.Content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, ";") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		return beancountDirective.MatchString(trimmed)
	}
	return false
}

// Import returns the supplied Beancount source unchanged.
func (Beancount) Import(input Input) (Result, error) {
	return Result{Source: input.Content}, nil
}
