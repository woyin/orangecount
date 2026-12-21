// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package main

import (
	"fmt"

	"orangecount/internal/authoring"
	"orangecount/internal/pricesource"
	"orangecount/internal/snapshot"
)

// validatePriceBatch checks that a batch is non-empty, every quote is valid,
// and no quote repeats the same pair and date. It returns the price entries in
// submission order so directive rendering and publication share one contract.
func validatePriceBatch(quotes []pricesource.Quote) ([]authoring.Entry, error) {
	if len(quotes) == 0 {
		return nil, fmt.Errorf("%w: no quotes", pricesource.ErrInvalidQuote)
	}
	entries := make([]authoring.Entry, 0, len(quotes))
	seen := make(map[string]struct{}, len(quotes))
	for index, quote := range quotes {
		if err := quote.Validate(); err != nil {
			return nil, fmt.Errorf("quote %d: %w", index+1, err)
		}
		key := quote.Base + "\x00" + quote.Quote + "\x00" + quote.Date
		if _, exists := seen[key]; exists {
			return nil, fmt.Errorf("%w: duplicate quote for %s/%s on %s", pricesource.ErrInvalidQuote, quote.Base, quote.Quote, quote.Date)
		}
		seen[key] = struct{}{}
		entries = append(entries, authoring.PriceEntry(quote.Date, quote.Base, quote.Rate, quote.Quote))
	}
	return entries, nil
}

// priceBatchDirective renders a validated quote batch as one canonical
// blank-line-separated block of price directives.
func priceBatchDirective(quotes []pricesource.Quote) (string, error) {
	entries, err := validatePriceBatch(quotes)
	if err != nil {
		return "", err
	}
	return authoring.SerializeEntries(entries)
}

// publishPriceBatch atomically appends all quotes as one authoring change
// against the expected snapshot. Validation failures and stale snapshots never
// modify the ledger; a successful publication returns the new snapshot ID and
// the backup display path.
func publishPriceBatch(store *snapshot.Store, snapshotID, target string, quotes []pricesource.Quote) (newID, backup string, err error) {
	directive, err := priceBatchDirective(quotes)
	if err != nil {
		return "", "", err
	}
	change, err := authoring.Append(target, directive)
	if err != nil {
		return "", "", err
	}
	writer, err := authoring.NewWriter(store)
	if err != nil {
		return "", "", err
	}
	result, err := writer.Publish(snapshotID, change)
	if err != nil {
		return "", "", err
	}
	return result.Build.Snapshot.ID, result.Backup, nil
}
