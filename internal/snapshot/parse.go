// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package snapshot

import (
	"runtime"
	"strings"
	"sync"

	"orangecount/internal/diagnostic"
	"orangecount/internal/ledger"
	"orangecount/internal/source"
)

// parseGraph mirrors ledger.ParseGraph for a snapshot build: it converts the
// graph's own issues into diagnostics and parses every source in graph.Order,
// accumulating syntax diagnostics in that same order. When the graph holds more
// than one file the per-file parses run concurrently, bounded by
// min(len(graph.Files), runtime.NumCPU()), but results are collected by their
// graph.Order index, so the returned map and the diagnostic sequence numbers
// are identical to the sequential pass.
func parseGraph(graph *source.Graph) (map[source.FileID]*ledger.File, *diagnostic.Bag) {
	parsed := make(map[source.FileID]*ledger.File)
	bag := new(diagnostic.Bag)
	if graph == nil {
		return parsed, bag
	}
	for _, issue := range graph.Diagnostics {
		severity := diagnostic.Error
		if strings.HasPrefix(issue.Code, "W-") {
			severity = diagnostic.Warning
		}
		path := issue.SourcePath
		if path == "" {
			path = issue.Path
		}
		d := diagnostic.New(issue.Code, severity, issue.Span).WithPath(path)
		for _, related := range issue.Related {
			d.Related = append(d.Related, diagnostic.Related{Span: related})
		}
		bag.Add(d)
	}
	// Each slot is written by exactly one worker (or by the sequential loop),
	// and the shared graph, SourceFile values and ledger parser tables are all
	// read-only, so the parse phase is race free.
	type parseJob struct {
		id   source.FileID
		src  *source.SourceFile
		file *ledger.File
		bag  *diagnostic.Bag
	}
	jobs := make([]parseJob, 0, len(graph.Order))
	for _, id := range graph.Order {
		if src := graph.File(id); src != nil {
			jobs = append(jobs, parseJob{id: id, src: src})
		}
	}
	workers := parseWorkers(len(graph.Files), len(jobs))
	if workers > 1 {
		work := make(chan int)
		var group sync.WaitGroup
		group.Add(workers)
		for worker := 0; worker < workers; worker++ {
			go func() {
				defer group.Done()
				for i := range work {
					jobs[i].file, jobs[i].bag = ledger.Parse(jobs[i].src)
				}
			}()
		}
		for i := range jobs {
			work <- i
		}
		close(work)
		group.Wait()
	} else {
		for i := range jobs {
			jobs[i].file, jobs[i].bag = ledger.Parse(jobs[i].src)
		}
	}
	for _, job := range jobs {
		parsed[job.id] = job.file
		bag.Extend(job.bag.All()...)
	}
	return parsed, bag
}

// parseWorkers bounds concurrent per-file parsing by min(files, NumCPU) and
// falls back to one worker for single-file or empty graphs.
func parseWorkers(files, jobs int) int {
	if files <= 1 || jobs <= 1 {
		return 1
	}
	workers := runtime.NumCPU()
	if workers > files {
		workers = files
	}
	if workers > jobs {
		workers = jobs
	}
	if workers < 1 {
		workers = 1
	}
	return workers
}
