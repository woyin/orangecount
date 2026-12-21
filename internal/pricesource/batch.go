// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"strings"
	"sync"
)

const (
	minBatchConcurrency = 1
	maxBatchConcurrency = 16
)

// BatchResult is the outcome of one FetchBatch item. Err isolates per-spec
// failures so one bad lookup never aborts the rest of the batch.
type BatchResult struct {
	Quote Quote
	Cache CacheDiagnostics
	Err   error
}

// FetchBatch resolves each spec with FetchCachedWithDiagnostics and returns
// one result per input in the original order. Concurrency is clamped to the
// inclusive range 1..16. Individual lookup errors are stored on the matching
// result; the returned error is non-nil only when cancellation interrupts the
// batch. On cancellation no further specs are dispatched, and results that
// were not dispatched report the cancellation error.
func FetchBatch(ctx context.Context, specs []Spec, cache *QuoteCache, concurrency int) ([]BatchResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	results := make([]BatchResult, len(specs))
	if len(specs) == 0 {
		return results, nil
	}
	workers := normalizeBatchConcurrency(concurrency)
	if err := ctx.Err(); err != nil {
		for index, spec := range specs {
			results[index] = BatchResult{Cache: cancelledCacheDiagnostics(spec), Err: err}
		}
		return results, err
	}

	jobs := make(chan int)
	var wait sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for index := range jobs {
				if err := ctx.Err(); err != nil {
					results[index] = BatchResult{Cache: cancelledCacheDiagnostics(specs[index]), Err: err}
					continue
				}
				quote, diagnostics, err := FetchCachedWithDiagnostics(ctx, specs[index], cache)
				results[index] = BatchResult{Quote: quote, Cache: diagnostics, Err: err}
			}
		}()
	}

	dispatched := 0
	var dispatchErr error
	for dispatched < len(specs) {
		if err := ctx.Err(); err != nil {
			dispatchErr = err
			break
		}
		select {
		case <-ctx.Done():
			dispatchErr = ctx.Err()
		case jobs <- dispatched:
			dispatched++
			continue
		}
		break
	}
	close(jobs)
	wait.Wait()

	if dispatchErr != nil {
		for index := dispatched; index < len(specs); index++ {
			results[index] = BatchResult{Cache: cancelledCacheDiagnostics(specs[index]), Err: dispatchErr}
		}
		return results, dispatchErr
	}
	if err := ctx.Err(); err != nil {
		return results, err
	}
	return results, nil
}

func normalizeBatchConcurrency(concurrency int) int {
	if concurrency < minBatchConcurrency {
		return minBatchConcurrency
	}
	if concurrency > maxBatchConcurrency {
		return maxBatchConcurrency
	}
	return concurrency
}

func cancelledCacheDiagnostics(spec Spec) CacheDiagnostics {
	return CacheDiagnostics{
		Kind:   strings.ToLower(strings.TrimSpace(spec.Kind)),
		Status: CacheStatusBypass,
		Reason: "cancelled",
	}
}
