// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

// Package snapshot builds and publishes immutable, fully evaluated ledger
// views. A failed build never replaces the last valid view.
package snapshot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"orangecount/internal/diagnostic"
	"orangecount/internal/dialect"
	"orangecount/internal/ledger"
	"orangecount/internal/plugin"
	"orangecount/internal/source"
)

// BuildOptions parameterizes evaluation when building a snapshot.
type BuildOptions struct {
	Evaluation ledger.EvalOptions
	// Plugins is the immutable compiled-in plugin set bound into the snapshot
	// identity and executed as read-only validators during the build. Its zero
	// value is the empty plugin set.
	Plugins plugin.PluginSet
}

// Snapshot is an immutable published ledger view. Its fields are read-only by
// convention; callers should use Evaluation() and Diagnostics() to receive
// defensive copies of mutable collections.
type Snapshot struct {
	ID        string
	BuiltAt   time.Time
	EntryPath string

	graph       *source.Graph
	parsed      map[source.FileID]*ledger.File
	evaluation  *ledger.Evaluation
	diagnostics []diagnostic.Diagnostic
	options     BuildOptions

	// sourceParsed is the pre-dialect-expansion parse map. The directive
	// catalogue is indexed from it, so it stays referenced (read-only) until
	// the catalogue is built lazily on first access.
	sourceParsed map[source.FileID]*ledger.File

	// directiveOnce guards the lazy directive catalogue build, so a Snapshot
	// is only ever used by pointer and never copied by value.
	directiveOnce sync.Once
	directives    DirectiveCatalogue
}

// BuildResult is the outcome of one build attempt.
type BuildResult struct {
	Snapshot *Snapshot
	// Graph is the source graph from the latest attempted build. It is kept
	// even when Snapshot is nil so local diagnostics can explain a failed
	// reload without publishing an invalid accounting view.
	Graph       *source.Graph
	Diagnostics []diagnostic.Diagnostic
	Err         error
	// Evaluation may be partial on an invalid build; only Snapshot is safe
	// for publication. Migration diagnostics can inspect this attempt locally.
	evaluation *ledger.Evaluation
	documents  []DocumentDeclaration
}

// Build reads, parses, evaluates, and validates an include graph. Snapshot is
// nil whenever an error diagnostic prevents safe publication.
func Build(entry string) BuildResult { return BuildWithOptions(entry, BuildOptions{}) }

// BuildWithOptions runs Build with explicit evaluation options.
func BuildWithOptions(entry string, options BuildOptions) BuildResult {
	graph, err := source.LoadGraph(entry)
	if err != nil {
		bag := diagnostic.Bag{}
		bag.Add(diagnostic.New("E-INCLUDE-READ", diagnostic.Error, source.Span{}).WithPath(entry))
		// LoadGraph can still return a partial graph (for example, when an
		// included file is unreadable). Keep it available for bounded source
		// context even though no accounting snapshot may be published.
		parsed, _ := parseGraph(graph)
		return BuildResult{Graph: graph, Diagnostics: bag.All(), Err: err, documents: documentDeclarations(graph, parsed)}
	}
	return BuildGraphWithOptions(graph, options)
}

// BuildGraphWithOptions evaluates an already loaded graph. Migration callers
// use the same immutable bytes for both profiles, even if files change on disk.
func BuildGraphWithOptions(graph *source.Graph, options BuildOptions) BuildResult {
	if graph == nil {
		return BuildResult{Err: fmt.Errorf("nil source graph")}
	}
	normalized, err := options.Evaluation.Normalized()
	if err != nil {
		return BuildResult{Graph: graph, Err: err, Diagnostics: []diagnostic.Diagnostic{diagnostic.New("E-EVAL-OPTION", diagnostic.Error, source.Span{})}}
	}
	options.Evaluation = normalized
	parsed, parseBag := parseGraph(graph)
	documents := documentDeclarations(graph, parsed)
	// The directive catalogue is indexed from this pre-expansion parse and
	// built lazily on first access; the build keeps only the read-only map.
	sourceParsed := parsed
	// Dialect shorthand lines are compiled into ordinary transactions before
	// evaluation so every downstream view behaves exactly as on a standard
	// ledger (ADR-0045 E3).
	parsed, _, dialectBag := dialect.Expand(graph, parsed)
	var evaluation *ledger.Evaluation
	pluginBlocked := false
	for _, d := range parseBag.All() {
		pluginBlocked = pluginBlocked || d.Code == "E-PLUGIN-UNSUPPORTED"
	}
	if (options.Evaluation.SemanticsProfile == ledger.V3 && parseBag.HasErrors()) || pluginBlocked {
		// A malformed declaration must not also configure the evaluator and
		// manufacture secondary semantic errors from incomplete syntax.
		evaluation = &ledger.Evaluation{SemanticsProfile: options.Evaluation.SemanticsProfile, EvaluationRevision: options.Evaluation.SemanticsProfile.EvaluationRevision(), ActiveExtensions: []string{}}
	} else {
		evaluation = ledger.Evaluate(graph, parsed, options.Evaluation)
	}
	bag := diagnostic.Bag{}
	bag.Extend(parseBag.All()...)
	bag.Extend(dialectBag...)
	for _, d := range evaluation.Diagnostics {
		bag.Add(d)
	}
	diagnostics := bag.All()
	if bag.HasErrors() || !evaluation.Valid {
		return BuildResult{Graph: graph, Diagnostics: diagnostics, evaluation: evaluation, documents: documents}
	}
	if !options.Plugins.Empty() {
		runPluginValidators(&bag, options.Plugins, graph, parsed, evaluation, options.Evaluation)
		diagnostics = bag.All()
		if bag.HasErrors() {
			return BuildResult{Graph: graph, Diagnostics: diagnostics, evaluation: evaluation, documents: documents}
		}
	}
	id := snapshotIDWithOptions(graph, options)
	return BuildResult{Snapshot: &Snapshot{ID: id, BuiltAt: time.Now().UTC(), EntryPath: graph.Path(graph.Entry), graph: graph, parsed: parsed, evaluation: evaluation, diagnostics: append([]diagnostic.Diagnostic(nil), diagnostics...), options: options, sourceParsed: sourceParsed}, Graph: graph, Diagnostics: diagnostics, evaluation: evaluation, documents: documents}
}

// runPluginValidators executes compiled-in read-only validators in the
// immutable set's deterministic descriptor order. Each validator receives
// fresh defensive copies so a mutating implementation cannot alter the
// published snapshot, the evaluated accounting state, or a later validator's
// view. All returned diagnostics are merged into the build bag; callers decide
// publication from the combined severities.
func runPluginValidators(bag *diagnostic.Bag, plugins plugin.PluginSet, graph *source.Graph, parsed map[source.FileID]*ledger.File, evaluation *ledger.Evaluation, options ledger.EvalOptions) {
	for _, validator := range plugins.Validators() {
		if validator == nil {
			continue
		}
		input := plugin.ValidationInput{
			Graph:      cloneGraph(graph),
			Parsed:     cloneParsed(parsed),
			Evaluation: cloneEvaluation(*evaluation),
			Options:    options,
		}
		bag.Extend(validator.Validate(input)...)
	}
}

func samePluginSet(a, b plugin.PluginSet) bool {
	return reflect.DeepEqual(a.Descriptors(), b.Descriptors())
}

func snapshotID(graph *source.Graph) string {
	options, _ := (ledger.EvalOptions{}).Normalized()
	return snapshotIDWithOptions(graph, BuildOptions{Evaluation: options})
}

func snapshotIDWithOptions(graph *source.Graph, options BuildOptions) string {
	hash := sha256.New()
	if graph == nil {
		return ""
	}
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
		Plugins        string `json:"plugins,omitempty"`
	}{options.Evaluation.SemanticsProfile, options.Evaluation.SemanticsProfile.EvaluationRevision(), options.Evaluation.DefaultTolerance.String(), options.Evaluation.InferDecimalTolerance, options.Plugins.Version()})
	hash.Write(identity)
	return hex.EncodeToString(hash.Sum(nil))[:16]
}

// Graph exposes the parsed include graph; nil when the snapshot is nil.
func (s *Snapshot) Graph() *source.Graph {
	if s == nil {
		return nil
	}
	return s.graph
}

// Valid reports whether the snapshot carries an evaluation safe to publish.
func (s *Snapshot) Valid() bool { return s != nil && s.evaluation != nil && s.evaluation.Valid }

// EvalOptions returns the normalized evaluation options used to build this
// snapshot.
func (s *Snapshot) EvalOptions() ledger.EvalOptions {
	if s == nil {
		return ledger.EvalOptions{}
	}
	return s.options.Evaluation
}

// AccountExists reports whether name is a known account in the evaluated
// ledger without copying the full Evaluation.
func (s *Snapshot) AccountExists(name string) bool {
	if s == nil || s.evaluation == nil {
		return false
	}
	_, ok := s.evaluation.Accounts[name]
	return ok
}

// AccountCount returns the number of accounts in the evaluated ledger without
// copying the full Evaluation.
func (s *Snapshot) AccountCount() int {
	if s == nil || s.evaluation == nil {
		return 0
	}
	return len(s.evaluation.Accounts)
}

// Options returns a shallow copy of the ledger's declared options without
// deep-copying the full Evaluation.
func (s *Snapshot) Options() map[string]string {
	if s == nil || s.evaluation == nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(s.evaluation.Options))
	for k, v := range s.evaluation.Options {
		out[k] = v
	}
	return out
}

// Parsed returns a defensive copy of the per-file parsed ASTs.
func (s *Snapshot) Parsed() map[source.FileID]*ledger.File {
	if s == nil {
		return nil
	}
	return cloneParsed(s.parsed)
}

// Evaluation returns a deep copy of the evaluated ledger state.
func (s *Snapshot) Evaluation() ledger.Evaluation {
	if s == nil || s.evaluation == nil {
		return ledger.Evaluation{}
	}
	return cloneEvaluation(*s.evaluation)
}

// Diagnostics returns a copy of the build's diagnostics.
func (s *Snapshot) Diagnostics() []diagnostic.Diagnostic {
	if s == nil {
		return nil
	}
	return append([]diagnostic.Diagnostic(nil), s.diagnostics...)
}

func cloneParsed(parsed map[source.FileID]*ledger.File) map[source.FileID]*ledger.File {
	copyFiles := make(map[source.FileID]*ledger.File, len(parsed))
	for id, file := range parsed {
		copyFiles[id] = cloneValue(reflect.ValueOf(file)).Interface().(*ledger.File)
	}
	return copyFiles
}

func cloneEvaluation(value ledger.Evaluation) ledger.Evaluation {
	return cloneValue(reflect.ValueOf(value)).Interface().(ledger.Evaluation)
}

// Store atomically retains the most recently valid snapshot and separately
// exposes diagnostics from the latest attempted reload.
type Store struct {
	mu          sync.RWMutex
	reloadMu    sync.Mutex
	current     *Snapshot
	attempted   *source.Graph
	diagnostics []diagnostic.Diagnostic
	options     BuildOptions
	bound       bool
}

// NewStore creates a store seeded with an optional initial snapshot.
func NewStore(initial *Snapshot) *Store {
	store := &Store{current: initial}
	if initial != nil {
		store.attempted = initial.Graph()
		store.options, store.bound = initial.options, true
	}
	return store
}

// Current returns the latest published snapshot, or nil.
func (s *Store) Current() *Snapshot {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

// Diagnostics returns the diagnostics of the latest attempted reload.
func (s *Store) Diagnostics() []diagnostic.Diagnostic {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]diagnostic.Diagnostic(nil), s.diagnostics...)
}

// LatestGraph returns the immutable source graph from the latest attempted
// build. It may describe an invalid build and therefore must not be used as a
// published accounting snapshot.
func (s *Store) LatestGraph() *source.Graph {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.attempted
}

// RepairView captures the rejected graph and its evaluation profile together.
// The revision covers every file, including files other than the editor target.
func (s *Store) RepairView() (*source.Graph, string, BuildOptions) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.current != nil || s.attempted == nil {
		return nil, "", BuildOptions{}
	}
	return s.attempted, snapshotIDWithOptions(s.attempted, s.options), s.options
}

// Publish atomically installs a candidate snapshot plus its diagnostics;
// false means nothing changed (nil receiver or candidate).
func (s *Store) Publish(candidate *Snapshot, diagnostics []diagnostic.Diagnostic) bool {
	if s == nil || candidate == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bound && (candidate.options.Evaluation.SemanticsProfile != s.options.Evaluation.SemanticsProfile || !samePluginSet(candidate.options.Plugins, s.options.Plugins)) {
		return false
	}
	s.options, s.bound = candidate.options, true
	s.current = candidate
	s.attempted = candidate.Graph()
	s.diagnostics = append([]diagnostic.Diagnostic(nil), diagnostics...)
	return true
}

// Reload rebuilds from entry, keeps the attempted graph and diagnostics, and
// publishes the snapshot only when the build succeeded.
func (s *Store) Reload(entry string, options BuildOptions) BuildResult {
	if s == nil {
		return BuildResult{Err: fmt.Errorf("nil snapshot store")}
	}
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	s.mu.Lock()
	if s.bound && options.Evaluation.SemanticsProfile == "" {
		options.Evaluation = s.options.Evaluation
	}
	if s.bound && options.Plugins.Empty() {
		options.Plugins = s.options.Plugins
	}
	normalized, err := options.Evaluation.Normalized()
	if err == nil && s.bound && normalized.SemanticsProfile != s.options.Evaluation.SemanticsProfile {
		err = fmt.Errorf("changing semantics requires a new snapshot store")
	}
	if err == nil && s.bound && !samePluginSet(options.Plugins, s.options.Plugins) {
		err = fmt.Errorf("changing plugins requires a new snapshot store")
	}
	if err != nil {
		s.mu.Unlock()
		return BuildResult{Err: err, Diagnostics: []diagnostic.Diagnostic{diagnostic.New("E-EVAL-OPTION", diagnostic.Error, source.Span{})}}
	}
	options.Evaluation = normalized
	s.options, s.bound = options, true
	s.mu.Unlock()
	result := BuildWithOptions(entry, options)
	s.mu.Lock()
	s.attempted = result.Graph
	s.diagnostics = append([]diagnostic.Diagnostic(nil), result.Diagnostics...)
	if result.Snapshot != nil {
		s.current = result.Snapshot
	}
	s.mu.Unlock()
	return result
}

// WatchOptions tunes the polling loop: how often to stat the graph and how
// long to debounce write bursts.
type WatchOptions struct {
	PollInterval time.Duration
	Debounce     time.Duration
}

func (o WatchOptions) normalized() WatchOptions {
	if o.PollInterval <= 0 {
		o.PollInterval = 250 * time.Millisecond
	}
	if o.Debounce <= 0 {
		o.Debounce = 150 * time.Millisecond
	}
	return o
}

// ReloadResult reports a watched reload's build outcome and whether a valid
// snapshot was published.
type ReloadResult struct {
	BuildResult
	Published bool
}

// Watch polls the resolved include graph without external dependencies. It
// debounces bursts of file writes and invokes callback after each attempted
// reload. The loop ends cleanly when ctx is canceled.
func (s *Store) Watch(ctx context.Context, entry string, options BuildOptions, watch WatchOptions, callback func(ReloadResult)) error {
	if s == nil {
		return fmt.Errorf("nil snapshot store")
	}
	return s.watch(ctx, entry, options, watch, callback, source.LoadGraph)
}

func (s *Store) watch(ctx context.Context, entry string, options BuildOptions, watch WatchOptions, callback func(ReloadResult), loadGraph func(string) (*source.Graph, error)) error {
	watch = watch.normalized()
	// Seed the patrol with one full graph load; every later tick stats the
	// known paths instead of re-reading file contents (ADR-0044).
	graph, _ := loadGraph(entry)
	patrol := patrolFromGraph(entry, graph)
	lastSignature := patrol.signature()
	ticker := time.NewTicker(watch.PollInterval)
	defer ticker.Stop()
	var changedAt time.Time
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-ticker.C:
			signature := patrol.signature()
			if signature != lastSignature {
				lastSignature = signature
				changedAt = now
			}
			if !changedAt.IsZero() && now.Sub(changedAt) >= watch.Debounce {
				result := s.Reload(entry, options)
				// Refresh the patrol from the attempted graph so newly included
				// files are watched and resolved misses stop being statted.
				patrol = patrolFromGraph(entry, result.Graph)
				lastSignature = patrol.signature()
				published := result.Snapshot != nil
				if callback != nil {
					callback(ReloadResult{BuildResult: result, Published: published})
				}
				changedAt = time.Time{}
			}
		}
	}
}

// graphPatrol is the stat-only change detector for the watch loop
// (ADR-0044). It never re-reads file contents: a change is a differing size
// or modification time on any watched path.
type graphPatrol struct {
	paths []string // sorted: entry, graph files, and recorded missing targets
}

// ChangeDetector shares the Store watcher's stat-only rules with embedders
// that own their reload queue. Constructing it from an attempted graph reads
// no files; Signature only stats the known files and missing include targets.
type ChangeDetector struct{ patrol *graphPatrol }

// NewChangeDetector creates a stat-only ChangeDetector watching entry and all paths referenced by graph.
func NewChangeDetector(entry string, graph *source.Graph) *ChangeDetector {
	return &ChangeDetector{patrol: patrolFromGraph(entry, graph)}
}

// Signature returns a stat-based fingerprint of the watched files to detect external modifications.
func (d *ChangeDetector) Signature() string { return d.patrol.signature() }

// newGraphPatrol seeds the watched paths with one full graph load. A missing
// entry still yields a patrol that stats the entry itself, so the ledger
// appearing later is detected.
func newGraphPatrol(entry string) *graphPatrol {
	graph, _ := source.LoadGraph(entry)
	return patrolFromGraph(entry, graph)
}

// patrolFromGraph derives the watched paths from an attempted graph: the
// entry, every loaded file, and every path reported by E-INCLUDE-READ so a
// previously missing include target is picked up when it appears.
func patrolFromGraph(entry string, graph *source.Graph) *graphPatrol {
	seen := map[string]bool{entry: true}
	paths := []string{entry}
	if graph != nil {
		for _, path := range graph.WatchPaths() {
			if !seen[path] {
				seen[path] = true
				paths = append(paths, path)
			}
		}
		for _, id := range graph.Order {
			if file := graph.File(id); file != nil && !seen[file.Path] {
				seen[file.Path] = true
				paths = append(paths, file.Path)
			}
		}
		for _, issue := range graph.Diagnostics {
			if issue.Code == "E-INCLUDE-READ" && !seen[issue.Path] {
				seen[issue.Path] = true
				paths = append(paths, issue.Path)
			}
		}
	}
	sort.Strings(paths)
	return &graphPatrol{paths: paths}
}

// signature renders the stat identity of every watched path. Missing paths
// are part of the signature, so both deletions and appearances change it.
func (p *graphPatrol) signature() string {
	var builder strings.Builder
	for _, path := range p.paths {
		info, err := os.Stat(path)
		if err != nil {
			fmt.Fprintf(&builder, "%s:missing\x00", path)
			continue
		}
		fmt.Fprintf(&builder, "%s:%d:%d:%s\x00", path, info.Size(), info.ModTime().UnixNano(), fileIdentity(info))
	}
	return builder.String()
}

func fileIdentity(info os.FileInfo) string {
	value := reflect.ValueOf(info.Sys())
	if value.Kind() == reflect.Pointer {
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return ""
	}
	var result strings.Builder
	for _, name := range []string{"Dev", "Ino"} {
		field := value.FieldByName(name)
		if field.IsValid() && field.CanInterface() {
			fmt.Fprintf(&result, "%v/", field.Interface())
		}
	}
	return result.String()
}
