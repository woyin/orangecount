// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package snapshot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"orangecount/internal/diagnostic"
	"orangecount/internal/ledger"
	"orangecount/internal/source"
)

func TestBuildAndFailedReloadRetainsPreviousSnapshot(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	valid := "2000-01-01 open Assets:Cash USD\n2000-01-01 open Equity:Opening USD\n2000-01-02 * \"ok\"\n  Assets:Cash 1 USD\n  Equity:Opening -1 USD\n"
	if err := os.WriteFile(entry, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	first := Build(entry)
	if first.Snapshot == nil {
		t.Fatalf("initial diagnostics=%+v err=%v", first.Diagnostics, first.Err)
	}
	store := NewStore(first.Snapshot)
	if err := os.WriteFile(entry, []byte("2000-01-01 open Assets:Cash USD\n2000-01-02 * \"broken\"\n  Assets:Cash 1 USD\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded := store.Reload(entry, BuildOptions{})
	if reloaded.Snapshot != nil || store.Current() != first.Snapshot || len(store.Diagnostics()) == 0 {
		t.Fatalf("reload=%+v current=%p first=%p diagnostics=%+v", reloaded, store.Current(), first.Snapshot, store.Diagnostics())
	}
}

func TestWatchDebouncesIncludeGraphChanges(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	if err := os.WriteFile(entry, []byte("2000-01-01 open Assets:Cash USD\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	first := Build(entry)
	if first.Snapshot == nil {
		t.Fatalf("initial diagnostics=%+v", first.Diagnostics)
	}
	store := NewStore(first.Snapshot)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	count := 0
	done := make(chan struct{})
	go func() {
		_ = store.Watch(ctx, entry, BuildOptions{}, WatchOptions{PollInterval: 10 * time.Millisecond, Debounce: 20 * time.Millisecond}, func(result ReloadResult) {
			mu.Lock()
			count++
			mu.Unlock()
			close(done)
		})
	}()
	time.Sleep(30 * time.Millisecond)
	if err := os.WriteFile(entry, []byte("2000-01-01 open Assets:Cash USD\n; changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("watcher did not reload")
	}
	cancel()
	mu.Lock()
	got := count
	mu.Unlock()
	if got != 1 {
		t.Fatalf("reload count=%d", got)
	}
}

func TestSnapshotPreservesEvaluationOptions(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	if err := os.WriteFile(entry, []byte(`option "title" "Probe Ledger"
option "operating_currency" "CNY"
2020-01-01 open Assets:Cash CNY
2020-01-01 open Equity:Opening CNY
2020-01-01 * "opening"
  Assets:Cash 1 CNY
  Equity:Opening
`), 0o644); err != nil {
		t.Fatal(err)
	}
	res := Build(entry)
	if res.Snapshot == nil {
		t.Fatalf("snapshot nil: %v", res.Err)
	}
	opts := res.Snapshot.Evaluation().Options
	if opts["title"] != "Probe Ledger" {
		t.Fatalf("title option lost: %v", opts)
	}
	if opts["operating_currency"] != "CNY" {
		t.Fatalf("operating_currency option lost: %v", opts)
	}
}

func TestBuildFailureAndSnapshotAccessorsAreSafeAndDefensive(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.bean")
	failed := Build(missing)
	if failed.Snapshot != nil || failed.Err == nil || len(failed.Diagnostics) != 1 || failed.Diagnostics[0].Code != "E-INCLUDE-READ" {
		t.Fatalf("failed build=%+v", failed)
	}
	if snapshotID(nil) != "" {
		t.Fatal("nil graph had a snapshot ID")
	}

	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	valid := "2000-01-01 open Assets:Cash USD\n2000-01-01 open Equity:Opening USD\n2000-01-02 * \"opening\"\n  Assets:Cash 1 USD\n  Equity:Opening -1 USD\n"
	if err := os.WriteFile(entry, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	result := Build(entry)
	if result.Snapshot == nil || !result.Snapshot.Valid() || result.Snapshot.Graph() == nil {
		t.Fatalf("snapshot=%+v", result)
	}
	parsed := result.Snapshot.Parsed()
	if len(parsed) != 1 {
		t.Fatalf("parsed=%v", parsed)
	}
	delete(parsed, result.Snapshot.Graph().Entry)
	if len(result.Snapshot.Parsed()) != 1 {
		t.Fatal("parsed accessor leaked its map")
	}
	evaluation := result.Snapshot.Evaluation()
	evaluation.Accounts["Assets:Cash"] = ledger.AccountState{}
	evaluation.Options["title"] = "changed"
	if result.Snapshot.Evaluation().Options["title"] == "changed" || result.Snapshot.Evaluation().Accounts["Assets:Cash"].Balances["USD"].String() != "1" {
		t.Fatal("evaluation accessor leaked mutable collections")
	}
	diagnostics := result.Snapshot.Diagnostics()
	diagnostics = append(diagnostics, diagnostic.New("E-TEST", diagnostic.Error, source.Span{}))
	if len(result.Snapshot.Diagnostics()) != len(result.Diagnostics) {
		t.Fatal("diagnostics accessor leaked its slice")
	}

	var nilSnapshot *Snapshot
	if nilSnapshot.Valid() || nilSnapshot.Graph() != nil || nilSnapshot.Parsed() != nil || nilSnapshot.Diagnostics() != nil || nilSnapshot.Evaluation().Valid {
		t.Fatal("nil snapshot accessors returned state")
	}
}

func TestStorePublishAndWatchOptionsRespectPublicationInvariants(t *testing.T) {
	var nilStore *Store
	if nilStore.Current() != nil || nilStore.Diagnostics() != nil || nilStore.Publish(nil, nil) {
		t.Fatal("nil store mutated or exposed state")
	}
	if err := nilStore.Watch(context.Background(), "ignored", BuildOptions{}, WatchOptions{}, nil); err == nil {
		t.Fatal("nil store watch did not fail")
	}
	if got := (WatchOptions{}).normalized(); got.PollInterval != 250*time.Millisecond || got.Debounce != 150*time.Millisecond {
		t.Fatalf("normalized defaults=%+v", got)
	}
	custom := WatchOptions{PollInterval: time.Millisecond, Debounce: 2 * time.Millisecond}.normalized()
	if custom.PollInterval != time.Millisecond || custom.Debounce != 2*time.Millisecond {
		t.Fatalf("custom watch options=%+v", custom)
	}

	store := NewStore(nil)
	if store.Publish(nil, []diagnostic.Diagnostic{diagnostic.New("E-TEST", diagnostic.Error, source.Span{})}) || store.Current() != nil {
		t.Fatal("nil candidate was published")
	}
	candidate := &Snapshot{ID: "candidate", evaluation: &ledger.Evaluation{Valid: true}}
	inputDiagnostics := []diagnostic.Diagnostic{diagnostic.New("W-TEST", diagnostic.Warning, source.Span{})}
	if !store.Publish(candidate, inputDiagnostics) || store.Current() != candidate {
		t.Fatal("candidate was not published")
	}
	inputDiagnostics[0].Code = "mutated"
	if got := store.Diagnostics()[0].Code; got != "W-TEST" {
		t.Fatalf("store diagnostics leaked input slice: %q", got)
	}
}

func TestGraphPatrolSignatureTracksStatIdentity(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	included := filepath.Join(dir, "extra.bean")
	mainLedger := "2000-01-01 open Assets:Cash USD\ninclude \"extra.bean\"\n"
	if err := os.WriteFile(entry, []byte(mainLedger), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(included, []byte("2000-01-01 open Equity:Opening USD\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	patrol := newGraphPatrol(entry)
	first := patrol.signature()
	if second := patrol.signature(); second != first {
		t.Fatal("stable ledger produced unstable signature")
	}

	// Content edit on the entry changes the signature.
	if err := os.WriteFile(entry, []byte(mainLedger+"; changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if second := patrol.signature(); second == first {
		t.Fatal("content change did not alter patrol signature")
	}

	// Deletion and re-appearance of an included file both change it.
	if err := os.Remove(included); err != nil {
		t.Fatal(err)
	}
	deleted := newGraphPatrol(entry).signature()
	if err := os.WriteFile(included, []byte("2000-01-01 open Equity:Opening USD\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	restored := newGraphPatrol(entry).signature()
	if deleted == restored {
		t.Fatal("included file deletion/recreation kept identical signature")
	}

	// A patrol over a missing entry still stats the entry path itself.
	missing := newGraphPatrol(filepath.Join(dir, "absent.bean"))
	if !strings.Contains(missing.signature(), ":missing\x00") {
		t.Fatalf("missing entry signature=%q", missing.signature())
	}
}

func TestWatchLoadsSourceGraphOnceWhileIdle(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "main.bean")
	contents := "2000-01-01 open Assets:Cash USD\n2000-01-01 open Equity:Opening USD\n"
	if err := os.WriteFile(entry, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(Build(entry).Snapshot)
	ctx, cancel := context.WithCancel(context.Background())
	loaded := make(chan struct{})
	done := make(chan error, 1)
	loadCount := 0
	loadGraph := func(path string) (*source.Graph, error) {
		loadCount++
		graph, err := source.LoadGraph(path)
		if loadCount == 1 {
			close(loaded)
		}
		return graph, err
	}
	const pollInterval = 5 * time.Millisecond
	go func() {
		done <- store.watch(ctx, entry, BuildOptions{}, WatchOptions{PollInterval: pollInterval}, nil, loadGraph)
	}()
	select {
	case <-loaded:
	case <-time.After(time.Second):
		cancel()
		<-done
		t.Fatal("watcher did not finish its initial graph load")
	}
	time.Sleep(10 * pollInterval)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("watcher returned an error: %v", err)
	}
	if loadCount != 1 {
		t.Fatalf("idle watcher loaded source graph %d times, want only the initial load", loadCount)
	}
}

func TestGraphPatrolWatchesPreviouslyMissingIncludeTargets(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	target := filepath.Join(dir, "late.bean")
	if err := os.WriteFile(entry, []byte("2000-01-01 open Assets:Cash USD\ninclude \"late.bean\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	patrol := newGraphPatrol(entry)
	before := patrol.signature()
	if err := os.WriteFile(target, []byte("2000-01-01 open Equity:Opening USD\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if after := patrol.signature(); after == before {
		t.Fatal("appearance of a previously missing include target was not detected")
	}
	// After a rebuild the patrol refreshes: the target is now a graph file
	// instead of a diagnostic path, and the signature is stable again.
	refreshed := patrolFromGraph(entry, Build(entry).Graph)
	if refreshed.signature() != refreshed.signature() {
		t.Fatal("refreshed patrol signature is unstable")
	}
}

func TestWatchReloadsWhenMissingIncludeTargetAppears(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	if err := os.WriteFile(entry, []byte("2000-01-01 open Assets:Cash USD\ninclude \"late.bean\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	first := Build(entry)
	// FD-0004: a missing include target is an error-severity diagnostic, so
	// the initial build publishes no snapshot; the store still watches.
	store := NewStore(first.Snapshot)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan ReloadResult, 1)
	go func() {
		_ = store.Watch(ctx, entry, BuildOptions{}, WatchOptions{PollInterval: 10 * time.Millisecond, Debounce: 20 * time.Millisecond}, func(result ReloadResult) {
			select {
			case done <- result:
			default:
			}
		})
	}()
	time.Sleep(30 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(dir, "late.bean"), []byte("2000-01-01 open Equity:Opening USD\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-done:
		if !result.Published {
			t.Fatalf("reload did not publish: diagnostics=%+v", result.Diagnostics)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("watcher ignored a missing include target appearing")
	}
}

func TestGlobDetectorNoticesNewMatchesAndMissingSearchDirectory(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	os.WriteFile(entry, []byte("include \"parts/**/*.bean\"\n"), 0600)
	attempt := Build(entry)
	detector := NewChangeDetector(entry, attempt.Graph)
	before := detector.Signature()
	os.MkdirAll(filepath.Join(dir, "parts", "nested"), 0700)
	os.WriteFile(filepath.Join(dir, "parts", "nested", "a.bean"), []byte("2000-01-01 open Assets:Cash USD\n"), 0600)
	if detector.Signature() == before {
		t.Fatal("new search directory was missed")
	}
	attempt = Build(entry)
	if attempt.Snapshot == nil {
		t.Fatalf("reload failed: %+v", attempt.Diagnostics)
	}
	detector = NewChangeDetector(entry, attempt.Graph)
	before = detector.Signature()
	os.WriteFile(filepath.Join(dir, "parts", "nested", "b.bean"), []byte("2000-01-01 open Equity:Opening USD\n"), 0600)
	if detector.Signature() == before {
		t.Fatal("new glob match was missed")
	}
	second := Build(entry)
	if second.Snapshot == nil || len(second.Snapshot.Evaluation().Accounts) != 2 {
		t.Fatalf("new file not evaluated: %+v", second.Diagnostics)
	}
}

func TestDetectorNoticesReplacementWithUnchangedSizeAndTime(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	os.WriteFile(entry, []byte("; original\n"), 0600)
	attempt := Build(entry)
	detector := NewChangeDetector(entry, attempt.Graph)
	before := detector.Signature()
	info, _ := os.Stat(entry)
	replacement := filepath.Join(dir, "replacement")
	os.WriteFile(replacement, []byte("; replaced\n"), 0600)
	os.Chtimes(replacement, info.ModTime(), info.ModTime())
	os.Rename(replacement, entry)
	if detector.Signature() == before {
		t.Fatal("new inode with unchanged attributes was missed")
	}
}

func TestV3SourceOrderUsesLineNumbersAcrossIncludedFiles(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	os.WriteFile(entry, []byte("2000-01-01 open Assets:Cash USD\n2000-01-01 open Equity:Opening USD\n2000-01-02 * \"parent\"\n  Assets:Cash 1 USD\n  Equity:Opening -1 USD\ninclude \"child.bean\"\n"), 0600)
	os.WriteFile(filepath.Join(dir, "child.bean"), []byte("2000-01-02 * \"child\"\n  Assets:Cash 2 USD\n  Equity:Opening -2 USD\n"), 0600)
	result := BuildWithOptions(entry, BuildOptions{Evaluation: ledger.EvalOptions{SemanticsProfile: ledger.V3}})
	if result.Snapshot == nil {
		t.Fatalf("invalid: %+v", result.Diagnostics)
	}
	names := []string{}
	for _, record := range result.Snapshot.Evaluation().Entries {
		if txn, ok := record.Directive.(*ledger.Transaction); ok {
			names = append(names, txn.Narration)
		}
	}
	if strings.Join(names, ",") != "child,parent" {
		t.Fatalf("wrong standard order: %v", names)
	}
	old := Build(entry)
	names = nil
	for _, record := range old.Snapshot.Evaluation().Entries {
		if txn, ok := record.Directive.(*ledger.Transaction); ok {
			names = append(names, txn.Narration)
		}
	}
	if strings.Join(names, ",") != "parent,child" {
		t.Fatalf("legacy order changed: %v", names)
	}
}

func TestPluginDeclarationNeverPublishesAValidSnapshot(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	os.WriteFile(entry, []byte("plugin \"public.example\"\n2000-01-01 open Assets:Cash USD\n"), 0600)
	for _, profile := range []ledger.SemanticsProfile{ledger.Legacy, ledger.V3} {
		result := BuildWithOptions(entry, BuildOptions{Evaluation: ledger.EvalOptions{SemanticsProfile: profile}})
		if result.Snapshot != nil {
			t.Fatalf("ignored plugin published for %s", profile)
		}
	}
}

func TestSnapshotLightweightAccessors(t *testing.T) {
	var nilSnap *Snapshot
	if nilSnap.Valid() || nilSnap.AccountExists("Assets:Cash") || nilSnap.AccountCount() != 0 {
		t.Fatal("nil snapshot accessors returned non-zero values")
	}
	if opts := nilSnap.EvalOptions(); opts.SemanticsProfile != "" {
		t.Fatalf("nil snapshot EvalOptions=%+v", opts)
	}

	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	content := "2000-01-01 open Assets:Cash USD\n2000-01-01 open Equity:Opening USD\n2000-01-02 * \"init\"\n  Assets:Cash 10 USD\n  Equity:Opening -10 USD\n"
	if err := os.WriteFile(entry, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	tol, err := ledger.ParseDecimal("0.05")
	if err != nil {
		t.Fatal(err)
	}
	res := BuildWithOptions(entry, BuildOptions{
		Evaluation: ledger.EvalOptions{
			SemanticsProfile:      ledger.V3,
			DefaultTolerance:      tol,
			InferDecimalTolerance: true,
		},
	})
	if res.Snapshot == nil {
		t.Fatalf("build failed: %+v", res.Diagnostics)
	}
	snap := res.Snapshot
	if !snap.Valid() {
		t.Fatal("expected valid snapshot")
	}
	if !snap.AccountExists("Assets:Cash") || !snap.AccountExists("Equity:Opening") || snap.AccountExists("Assets:Missing") {
		t.Fatal("AccountExists mismatch")
	}
	if got := snap.AccountCount(); got != 2 {
		t.Fatalf("AccountCount=%d want 2", got)
	}
	gotOpts := snap.EvalOptions()
	if gotOpts.SemanticsProfile != ledger.V3 || !gotOpts.InferDecimalTolerance || gotOpts.DefaultTolerance.String() != "0.05" {
		t.Fatalf("EvalOptions=%+v", gotOpts)
	}
}

func TestStoreReloadConcurrency(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.bean")
	base := "2000-01-01 open Assets:Cash USD\n2000-01-01 open Equity:Opening USD\n2000-01-02 * \"v0\"\n  Assets:Cash 1 USD\n  Equity:Opening -1 USD\n"
	if err := os.WriteFile(entry, []byte(base), 0o600); err != nil {
		t.Fatal(err)
	}
	initial := Build(entry)
	if initial.Snapshot == nil {
		t.Fatalf("initial build failed: %+v", initial.Diagnostics)
	}
	store := NewStore(initial.Snapshot)

	var wg sync.WaitGroup
	// Concurrent reloaders and readers to verify reloadMu serialization under -race.
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				_ = store.Reload(entry, BuildOptions{})
			}
		}()
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if cur := store.Current(); cur != nil {
					_ = cur.Valid()
					_ = cur.AccountCount()
					_ = cur.AccountExists("Assets:Cash")
				}
				_ = store.Diagnostics()
				_ = store.LatestGraph()
			}
		}()
	}
	wg.Wait()

	final := "2000-01-01 open Assets:Cash USD\n2000-01-01 open Equity:Opening USD\n2000-01-02 * \"final\"\n  Assets:Cash 99 USD\n  Equity:Opening -99 USD\n"
	if err := os.WriteFile(entry, []byte(final), 0o600); err != nil {
		t.Fatal(err)
	}
	res := store.Reload(entry, BuildOptions{})
	if res.Snapshot == nil || store.Current() != res.Snapshot {
		t.Fatalf("final reload failed: %+v", res)
	}
}
