// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package builtin

import (
	"orangecount/internal/diagnostic"
	"orangecount/internal/plugin"
	"orangecount/internal/source"
)

// coreValidator is the compiled-in read-only validation baseline. It adds no
// ledger rules beyond core evaluation, so enabling it cannot change valid
// accounting results; it only rejects plugin inputs that are not a valid
// evaluated ledger.
type coreValidator struct{}

func (coreValidator) Validate(input plugin.ValidationInput) []diagnostic.Diagnostic {
	if input.Evaluation.Valid {
		return nil
	}
	return []diagnostic.Diagnostic{diagnostic.New("E-PLUGIN-VALIDATOR", diagnostic.Error, source.Span{}, "plugin validation requires a valid evaluated ledger")}
}
