// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"orangecount/internal/logging"
	"orangecount/internal/pricesource"
	"orangecount/internal/snapshot"
	"orangecount/internal/source"
	"orangecount/internal/web"
)

func runServe(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	buildOptions := buildOptionsFlag(fs)
	repair := fs.Bool("repair", false, "open a restricted editor if initial validation fails")
	locale := fs.String("locale", "en", "display locale (en or zh-CN)")
	addr := fs.String("addr", defaultServeAddr, "loopback listen address")
	sensitiveLogs := fs.Bool("sensitive-logs", false, "temporarily include sensitive diagnostic fields in local logs")
	priceCacheDir := fs.String("price-cache-dir", pricesource.DefaultCacheDir(), "persistent online price cache directory (empty disables caching)")
	pollInterval := fs.Duration("poll", 250*time.Millisecond, "include graph polling interval")
	debounce := fs.Duration("debounce", 150*time.Millisecond, "reload debounce duration")
	var documentRoots []string
	fs.Func("document-root", "explicit document attachment root (repeatable)", func(value string) error { documentRoots = append(documentRoots, value); return nil })
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *locale != "en" && *locale != "zh-CN" {
		fmt.Fprintf(stderr, "orangecount: unsupported locale %q\n", *locale)
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "orangecount serve: expected exactly one entry ledger path")
		return 2
	}
	entry, store, code := serveInitialSnapshot(fs.Arg(0), *locale, stdout, stderr, *buildOptions, *repair)
	if store == nil {
		return code
	}
	roots, err := source.NewDocumentRoots(documentRoots)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if code := resolveExistingPortConflict(*addr, stdin, stderr); code != 0 {
		return code
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	config := web.Config{Store: store, DocumentRoots: roots, Addr: *addr, Version: version, PriceCacheDir: *priceCacheDir}
	if store.Current() == nil {
		config.RepairLocale = *locale
	}
	server, serveDone, code := startServeLoop(ctx, config, stdin, stderr)
	if server == nil {
		return code
	}
	watchCtx, cancelWatch := context.WithCancel(ctx)
	watchDone := watchLedger(watchCtx, store, entry, *pollInterval, *debounce, logging.New(stderr, logging.Options{Sensitive: *sensitiveLogs}))
	defer func() {
		cancelWatch()
		<-watchDone
	}()
	fmt.Fprintf(stdout, "serving on http://%s\n", server.Addr())
	if err := <-serveDone; err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func serveInitialSnapshot(entry, locale string, stdout, stderr io.Writer, options snapshot.BuildOptions, repair bool) (string, *snapshot.Store, int) {
	store := snapshot.NewStore(nil)
	initial := store.Reload(entry, options)
	if err := renderDiagnostics(stdout, locale, false, initial.Diagnostics); err != nil {
		fmt.Fprintln(stderr, err)
		return entry, nil, 1
	}
	if initial.Err != nil || initial.Graph == nil || (initial.Snapshot == nil && !repair) {
		return entry, nil, 1
	}
	return entry, store, 0
}

func watchLedger(ctx context.Context, store *snapshot.Store, entry string, pollInterval, debounce time.Duration, logger *logging.Logger) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = store.Watch(ctx, entry, snapshot.BuildOptions{}, snapshot.WatchOptions{PollInterval: pollInterval, Debounce: debounce}, func(result snapshot.ReloadResult) {
			_ = logger.Event("reload", map[string]any{"reload": true, "published": result.Published, "snapshot_id": snapshotID(result.Snapshot)})
		})
	}()
	return done
}

func startServeLoop(ctx context.Context, config web.Config, stdin io.Reader, stderr io.Writer) (*web.Server, <-chan error, int) {
	for {
		candidate, err := web.NewServer(config)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return nil, nil, 2
		}
		done := make(chan error, 1)
		go func() { done <- candidate.Serve(ctx) }()
		readyErr := candidate.WaitReady(ctx)
		if readyErr == nil {
			return candidate, done, 0
		}
		<-done
		if ctx.Err() != nil {
			return nil, nil, 0
		}
		if errors.Is(readyErr, syscall.EADDRINUSE) {
			retry, promptErr := resolvePortConflict(config.Addr, stdin, stderr)
			if promptErr != nil {
				fmt.Fprintln(stderr, promptErr)
				return nil, nil, 1
			}
			if retry {
				continue
			}
		}
		fmt.Fprintln(stderr, readyErr)
		return nil, nil, 1
	}
}
