// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package authoring

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"orangecount/internal/snapshot"
	"orangecount/internal/source"
)

var (
	ErrSnapshotChanged = errors.New("snapshot changed")
	ErrSourceChanged   = errors.New("source file changed")
	ErrTargetMissing   = errors.New("target file unavailable")
	ErrValidation      = errors.New("ledger validation failed")
	ErrInvalidProposal = errors.New("invalid ledger proposal")
	ErrIO              = errors.New("ledger publication I/O failed")
)

type classifiedError struct {
	kind error
	err  error
}

// Error returns the underlying failure message.
func (e classifiedError) Error() string { return e.err.Error() }

// Unwrap returns the sentinel error category for errors.Is matching.
func (e classifiedError) Unwrap() error { return e.kind }

func ioError(format string, args ...any) error {
	return classifiedError{kind: ErrIO, err: fmt.Errorf(format, args...)}
}

func invalidProposalError(format string, args ...any) error {
	return classifiedError{kind: ErrInvalidProposal, err: fmt.Errorf(format, args...)}
}

// Result reports the attempted build, backup display path, and optional receipt.
type Result struct {
	Build   snapshot.BuildResult
	Backup  string
	Receipt *Receipt
}

// Receipt identifies the exact publication that may be conditionally reverted.
type Receipt struct {
	target              string
	before              []byte
	after               []byte
	publishedSnapshotID string
}

// Writer serializes reviewed mutations against one snapshot store.
type Writer struct {
	mu    sync.Mutex
	store *snapshot.Store
}

// NewWriter constructs a reviewed ledger writer for store.
func NewWriter(store *snapshot.Store) (*Writer, error) {
	if store == nil {
		return nil, fmt.Errorf("nil snapshot store")
	}
	return &Writer{store: store}, nil
}

// Publish validates the expected snapshot and source bytes before applying change.
func (w *Writer) Publish(expectedSnapshotID string, change Change) (Result, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	current, file, err := w.resolve(expectedSnapshotID, change.target)
	if err != nil {
		return Result{}, err
	}
	before, err := os.ReadFile(file.Path)
	if err != nil {
		return Result{}, ioError("read target: %w", err)
	}
	if !bytes.Equal(before, file.Data) {
		return Result{}, fmt.Errorf("%w: %s", ErrSourceChanged, change.target)
	}
	after := change.apply(before)
	return w.publish(current.EntryPath, change.target, file.Path, before, after, true)
}

// Revert restores a publication only while its resulting snapshot and bytes remain current.
func (w *Writer) Revert(expectedSnapshotID string, receipt *Receipt) (Result, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if receipt == nil {
		return Result{}, fmt.Errorf("%w: receipt unavailable", ErrTargetMissing)
	}
	if expectedSnapshotID != receipt.publishedSnapshotID {
		return Result{}, fmt.Errorf("%w: publication is no longer current", ErrSnapshotChanged)
	}
	current, file, err := w.resolve(expectedSnapshotID, receipt.target)
	if err != nil {
		return Result{}, err
	}
	disk, err := os.ReadFile(file.Path)
	if err != nil {
		return Result{}, ioError("read target: %w", err)
	}
	if !bytes.Equal(disk, receipt.after) {
		return Result{}, fmt.Errorf("%w: %s", ErrSourceChanged, receipt.target)
	}
	return w.publish(current.EntryPath, receipt.target, file.Path, disk, receipt.before, false)
}

func (w *Writer) resolve(expectedSnapshotID, target string) (*snapshot.Snapshot, *sourceFile, error) {
	current := w.store.Current()
	if current == nil || current.ID != expectedSnapshotID {
		return nil, nil, fmt.Errorf("%w: reload before publishing", ErrSnapshotChanged)
	}
	graph := current.Graph()
	id, ok := graph.FileIDForDisplayPath(target)
	if !ok {
		return nil, nil, fmt.Errorf("%w: %s", ErrTargetMissing, target)
	}
	file := graph.File(id)
	if file == nil {
		return nil, nil, fmt.Errorf("%w: %s", ErrTargetMissing, target)
	}
	return current, &sourceFile{Path: file.Path, Data: file.Data}, nil
}

type sourceFile struct {
	Path string
	Data []byte
}

// Repair validates a single replacement against the entire rejected ledger.
// A repair never publishes a partial snapshot or writes a failed preview.
func (w *Writer) Repair(ctx context.Context, revision, target string, after []byte) (Result, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	graph, current, options := w.store.RepairView()
	if graph == nil || current != revision || graph.ChangedOnDisk() {
		return Result{}, ErrSnapshotChanged
	}
	id, ok := graph.FileIDForDisplayPath(target)
	if !ok {
		return Result{}, ErrTargetMissing
	}
	file := graph.File(id)
	entry := graph.Path(graph.Entry)
	candidate, err := source.LoadGraphWithOptions(ctx, entry, source.LoadOptions{Overlay: map[string][]byte{file.Path: after}})
	if err != nil {
		return Result{}, ioError("preview repair: %w", err)
	}
	preview := snapshot.BuildGraphWithOptions(candidate, options)
	if preview.Snapshot == nil {
		return Result{Build: preview}, ErrValidation
	}
	before, err := os.ReadFile(file.Path)
	if err != nil || !bytes.Equal(before, file.Data) || graph.ChangedOnDisk() || w.store.Current() != nil {
		return Result{}, ErrSourceChanged
	}
	return w.publish(entry, target, file.Path, before, after, false)
}

func (w *Writer) publish(entry, target, path string, before, after []byte, receipt bool) (Result, error) {
	// Restoring the rejected input after a failed repair is expected to leave no valid snapshot.
	repair := w.store.Current() == nil
	info, err := os.Stat(path)
	if err != nil {
		return Result{}, ioError("stat target: %w", err)
	}
	suffix, err := writeBackup(path, before, info.Mode().Perm())
	if err != nil {
		return Result{}, ioError("write backup: %w", err)
	}
	backupDisplay := target + suffix
	if err := atomicWrite(path, after, info.Mode().Perm()); err != nil {
		return Result{Backup: backupDisplay}, ioError("replace target: %w", err)
	}
	built := w.store.Reload(entry, snapshot.BuildOptions{})
	if built.Snapshot == nil {
		if restoreErr := atomicWrite(path, before, info.Mode().Perm()); restoreErr != nil {
			return Result{Build: built, Backup: backupDisplay}, ioError("restore target after validation failure: %w", restoreErr)
		}
		if rollback := w.store.Reload(entry, snapshot.BuildOptions{}); rollback.Snapshot == nil && !repair {
			if rollback.Err != nil {
				return Result{Build: built, Backup: backupDisplay}, fmt.Errorf("%w: rollback reload failed: %w", ErrValidation, rollback.Err)
			}
			return Result{Build: built, Backup: backupDisplay}, fmt.Errorf("%w: rollback reload did not produce a valid snapshot", ErrValidation)
		}
		return Result{Build: built, Backup: backupDisplay}, fmt.Errorf("%w", ErrValidation)
	}
	result := Result{Build: built, Backup: backupDisplay}
	if receipt {
		result.Receipt = &Receipt{
			target: target, before: append([]byte(nil), before...), after: append([]byte(nil), after...),
			publishedSnapshotID: built.Snapshot.ID,
		}
	}
	return result, nil
}

// Reserve the name in the same operation that creates the backup. Even a
// dangling symlink or a concurrent writer must count as an occupied slot.
func writeBackup(path string, data []byte, mode os.FileMode) (string, error) {
	for index := 0; ; index++ {
		suffix := ".orangecount.bak"
		if index > 0 {
			suffix += fmt.Sprintf(".%d", index)
		}
		f, err := os.OpenFile(path+suffix, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if _, err = f.Write(data); err == nil {
			err = f.Sync()
		}
		if err = errors.Join(err, f.Close()); err != nil {
			_ = os.Remove(path + suffix)
			return "", err
		}
		return suffix, nil
	}
}

func atomicWrite(path string, content []byte, mode os.FileMode) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), ".orangecount-write-*")
	if err != nil {
		return err
	}
	name := temporary.Name()
	defer os.Remove(name)
	if err := temporary.Chmod(mode); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
