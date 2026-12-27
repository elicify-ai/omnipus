//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-029: when the copy check cannot finish because something in the copy
// cannot be read, the reason a person reads is one fixed text
// (refusal1979Unread) with no system error text. The log keeps the system error
// and the path it happened at.
//
// The reason reaches a person in three places: the refused turn, the end-of-copy
// note, and the recorded check result that the status line shows.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
)

func TestIsolationPlainReason1979_UnreadableCopyNamesAPlainCause(t *testing.T) {
	// replaceInfo moves the object store's info folder away and lets put make
	// something else in its place: looking for the alternates file inside it
	// then fails with a system error other than "does not exist".
	replaceInfo := func(t *testing.T, copyDir string, put func(info string) error) {
		t.Helper()
		info := filepath.Join(copyDir, ".git", "objects", "info")
		if err := os.Rename(info, info+"-kept"); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if err := put(info); err != nil {
			t.Fatal(err)
		}
	}
	// noRead takes every permission from the folder dir.
	noRead := func(t *testing.T, dir string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	}
	// lookAt and list are the system calls the check cannot get past.
	lookAt := func(parts ...string) func(string) error {
		return func(copyDir string) error {
			_, err := os.Lstat(filepath.Join(append([]string{copyDir}, parts...)...))
			return err
		}
	}
	list := func(parts ...string) func(string) error {
		return func(copyDir string) error {
			_, err := os.ReadDir(filepath.Join(append([]string{copyDir}, parts...)...))
			return err
		}
	}
	alternates := lookAt(".git", "objects", "info", "alternates")
	for _, shape := range []struct {
		name  string
		spoil func(t *testing.T, copyDir string)
		stops func(copyDir string) error
	}{
		{"a_file_where_a_folder_belongs", func(t *testing.T, copyDir string) {
			replaceInfo(t, copyDir, func(info string) error { return os.WriteFile(info, nil, 0o600) })
		}, alternates},
		{"a_link_that_loops", func(t *testing.T, copyDir string) {
			replaceInfo(t, copyDir, func(info string) error { return os.Symlink("info", info) })
		}, alternates},
		// The permission rows need a user that permissions stop; the
		// instrument check below fails loudly for one they do not stop.
		{"a_folder_without_permission", func(t *testing.T, copyDir string) {
			noRead(t, filepath.Join(copyDir, ".git", "objects", "info"))
		}, alternates},
		{"an_object_folder_without_permission", func(t *testing.T, copyDir string) {
			noRead(t, filepath.Join(copyDir, ".git", "objects", "zz"))
		}, list(".git", "objects", "zz")},
		{"the_git_folder_without_permission", func(t *testing.T, copyDir string) {
			noRead(t, filepath.Join(copyDir, ".git"))
		}, lookAt(".git", "commondir")},
		{"the_copy_folder_without_permission", func(t *testing.T, copyDir string) {
			noRead(t, copyDir)
		}, lookAt(".git")},
	} {
		t.Run(shape.name, func(t *testing.T) {
			home, wsDir := iso1979Home(t)
			proj := filepath.Join(wsDir, "work", "proj")
			base := iso1979Repo(t, proj)
			copyDir := isolationCopyDir(home, "ws-1", "session-plain")
			branch := gitevidence.ChildCopyBranch("session-plain")
			if err := gitevidence.CreateChildCopy(context.Background(), proj, copyDir, branch, base); err != nil {
				t.Fatalf("setup: the copy: %v", err)
			}
			if err := gitevidence.VerifyCopyGitDir(copyDir, proj); err != nil {
				t.Fatalf("setup: the new copy is refused: %v", err)
			}
			shape.spoil(t, copyDir)

			if err := shape.stops(copyDir); err == nil || errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("instrument: the shape does not stop a read (uid %d): %v", os.Geteuid(), err)
			}
			verr := gitevidence.VerifyCopyGitDir(copyDir, proj)
			if verr == nil || errors.Is(verr, gitevidence.ErrCopyUnsafe) || errors.Is(verr, gitevidence.ErrCopyMissing) {
				t.Fatalf("instrument: want the check to stop on a read error, got %v", verr)
			}

			at := time.Now().UTC()
			t.Run("turn_refusal", func(t *testing.T) {
				al, _ := newSteerAL(t)
				rec := &session.LifecycleRecord{
					SessionID: "session-plain", Generation: 1, State: session.LifecycleRunning,
					OwnerScopeKind: session.OwnerScopeHuman, WorkspaceID: "ws-1", AgentID: "worker",
					Isolation: &session.IsolationCopy{
						Repo: "work/proj", BaseCommit: base, SourceRepo: proj,
						Path: copyDir, Branch: branch, BoundAt: &at,
					},
				}
				if err := al.GetSessionLifecycleStore().Persist(rec); err != nil {
					t.Fatalf("setup: record: %v", err)
				}
				_, err := al.withIsolationTurnRoot(context.Background(), rec)
				want := refusal1979Sentence(refusal1979Turn, copyDir, refusal1979Unread)
				if !errors.Is(err, errIsolationCopyUnusable) || err.Error() != want {
					t.Errorf("turn root refusal = %v\nwant %q", err, want)
				}
			})

			t.Run("end_of_copy_note", func(t *testing.T) {
				c := session.IsolationCopy{
					Repo: "work/proj", SourceRepo: proj, Path: copyDir, Branch: branch, BaseCommit: base,
					BoundAt: &at, EndMark: &session.IsolationEndMark{RunID: "run-plain", At: at},
				}
				res := settleIsolationCopy(context.Background(), c, wsDir)
				settled := settledIsolationCopy(c, res, "helper")
				line := isolationEndLine("helper", *settled, res)
				want := "Its isolated copy was not removed (the end-of-copy check could not decide: " +
					refusal1979Unread + "). It stays at folder " + copyDir + "."
				if line != want {
					t.Errorf("end-of-copy note = %q\nwant %q", line, want)
				}
				if settled.CheckFailure != refusal1979Unread {
					t.Errorf("recorded check result = %q, want %q", settled.CheckFailure, refusal1979Unread)
				}
				// Give the copy folder back its permissions to look inside.
				_ = os.Chmod(copyDir, 0o755)
				if _, err := os.Lstat(filepath.Join(copyDir, ".git")); err != nil {
					t.Errorf("the copy was touched: %v", err)
				}
			})
		})
	}
}

// plainReason1979Log records the log at the level a default install uses
// (gateway log_level "warn") and returns a reader of what was written. A marker
// line shows that the capture works.
func plainReason1979Log(t *testing.T) func() string {
	t.Helper()
	const marker = "log capture marker 1979"
	path := filepath.Join(t.TempDir(), "log.jsonl")
	level := logger.GetLevel()
	if err := logger.EnableFileLogging(path); err != nil {
		t.Fatalf("instrument: log file: %v", err)
	}
	t.Cleanup(func() { logger.DisableFileLogging(); logger.SetLevel(level) })
	logger.SetLevel(logger.WARN)
	logger.WarnCF("test", marker, nil)
	return func() string {
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), marker) {
			t.Fatalf("instrument: the log capture recorded nothing: %v", err)
		}
		return string(data)
	}
}

// The person reads the plain reason; the log keeps the system error and the
// path it happened at. The run is a helper's real next turn, so the log may be
// written by the turn's refusal or by the end-of-copy check.
func TestIsolationPlainReason1979_LogKeepsTheSystemError(t *testing.T) {
	f := newRefusal1979Tree(t)
	inner := refusal1979Delegate(t, f.al, f.helper.id, refusal1979InnerTask, nil)
	refusal1979Dispatch(t, inner)
	f.prov.awaitCall(t, refusal1979InnerTask)
	f.releaseHelper()
	iso1979WaitTurn(t, f.al, f.helper.id)
	refusal1979Unreadable(t, f.copyDir)
	_, sysErr := os.Lstat(filepath.Join(f.copyDir, ".git", "objects", "info", "alternates"))
	var pathErr *fs.PathError
	if !errors.As(sysErr, &pathErr) || errors.Is(sysErr, fs.ErrNotExist) {
		t.Fatalf("instrument: the copy can still be read: %v", sysErr)
	}
	read := plainReason1979Log(t)

	f.releaseInner()

	refusal1979Await(t, f.copyDir, func() []string { return runEnd1979ParentTexts(t, f.helper) },
		func() bool { return f.prov.count(refusal1979HelperTask) > 1 })
	iso1979WaitTurn(t, f.al, f.helper.id)
	log := read()
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, pathErr.Err.Error()) && strings.Contains(line, pathErr.Path) {
			return
		}
	}
	t.Errorf("no log line keeps the system error %q with its path %q; the log:\n%s",
		pathErr.Err.Error(), pathErr.Path, log)
}
