//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-024, FR-029: when files the helper's copy holds (not its git data)
// cannot be read, the end-of-copy note, the removal note and the recorded result
// give the fixed reason unreadableFiles1979, with no system error text. The log
// keeps the copy folder and the system error. The note never shows success, and
// a file that cannot be read is not taken as a change.
//
// The note may also say what happened to the copy, after the fixed sentences.

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const unreadableFiles1979 = "Omnipus could not read all files in this copy"

func TestIsolationUnreadableFiles1979_NotesSayNotAllFilesCouldBeRead(t *testing.T) {
	steps := []struct {
		name string
		run  func(c session.IsolationCopy, wsDir string) isolationEndResult
		// note is the fixed text the note starts with.
		note     func(copyDir string) string
		recorded func(c *session.IsolationCopy) string
		// undecided: no changed or unchanged result may be recorded.
		undecided bool
	}{
		{
			name: "end_of_copy_check",
			run: func(c session.IsolationCopy, wsDir string) isolationEndResult {
				return settleIsolationCopy(context.Background(), c, wsDir)
			},
			note: func(copyDir string) string {
				return "Its isolated copy was not removed (the end-of-copy check could not decide: " +
					unreadableFiles1979 + "). It stays at folder " + copyDir + "."
			},
			recorded:  func(c *session.IsolationCopy) string { return c.CheckFailure },
			undecided: true,
		},
		{
			name: "removal",
			run: func(c session.IsolationCopy, _ string) isolationEndResult {
				return removeIsolationCopy(context.Background(), c, nil)
			},
			note: func(copyDir string) string {
				return "Its isolated copy was not removed (" + unreadableFiles1979 + "). It stays at folder " +
					copyDir + "."
			},
			recorded: func(c *session.IsolationCopy) string { return c.NotRemoved },
		},
	}
	// The shapes need a user that permissions stop; the instrument check below
	// fails loudly for one they do not stop.
	shapes := []struct {
		name   string
		rel    string
		folder bool
	}{
		{name: "a_folder_without_permission", rel: "made-by-helper", folder: true},
		{name: "a_file_without_permission", rel: "readme.txt"},
	}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			for _, step := range steps {
				t.Run(step.name, func(t *testing.T) {
					home, wsDir := iso1979Home(t)
					proj := filepath.Join(wsDir, "work", "proj")
					base := iso1979Repo(t, proj)
					copyDir := isolationCopyDir(home, "ws-1", "session-files")
					branch := gitevidence.ChildCopyBranch("session-files")
					if err := gitevidence.CreateChildCopy(context.Background(), proj, copyDir, branch, base); err != nil {
						t.Fatalf("setup: the copy: %v", err)
					}
					changed, err := gitevidence.CheckChildCopy(context.Background(), proj, copyDir, branch, base)
					if err != nil || changed {
						t.Fatalf("setup: the new copy must be clean: changed=%v err=%v", changed, err)
					}
					p := filepath.Join(copyDir, shape.rel)
					if shape.folder {
						if err = os.Mkdir(p, 0o755); err != nil {
							t.Fatal(err)
						}
					}
					info, err := os.Stat(p)
					if err != nil {
						t.Fatalf("setup: %v", err)
					}
					if err = os.Chmod(p, 0); err != nil {
						t.Fatal(err)
					}
					restore := func() { _ = os.Chmod(p, info.Mode().Perm()) }
					t.Cleanup(restore)

					var sysErr error
					if shape.folder {
						_, sysErr = os.ReadDir(p)
					} else {
						_, sysErr = os.ReadFile(p)
					}
					var pathErr *fs.PathError
					if !errors.As(sysErr, &pathErr) || !errors.Is(sysErr, fs.ErrPermission) {
						t.Fatalf("instrument: the shape does not stop a read (uid %d): %v", os.Geteuid(), sysErr)
					}
					if verr := gitevidence.VerifyCopyGitDir(copyDir, proj); verr != nil {
						t.Fatalf("instrument: the git data must stay readable: %v", verr)
					}

					prevSlog, prevOut, prevFlags := slog.Default(), log.Writer(), log.Flags()
					slog.SetDefault(slog.New(logger.NewSlogHandler())) // as the gateway wires it
					t.Cleanup(func() {
						slog.SetDefault(prevSlog)
						log.SetOutput(prevOut)
						log.SetFlags(prevFlags)
					})
					read := plainReason1979Log(t)

					at := time.Now().UTC()
					c := session.IsolationCopy{
						Repo: "work/proj", SourceRepo: proj, Path: copyDir, Branch: branch, BaseCommit: base,
						BoundAt: &at, EndMark: &session.IsolationEndMark{RunID: "run-files", At: at},
					}
					res := step.run(c, wsDir)
					settled := settledIsolationCopy(c, res, "helper")
					line, want := isolationEndLine("helper", *settled, res), step.note(copyDir)
					if line != want && !strings.HasPrefix(line, want+" ") {
						t.Errorf("note = %q\nwant it to start with %q", line, want)
					}
					if strings.Contains(line, pathErr.Err.Error()) {
						t.Errorf("note carries the system error: %q", line)
					}
					if res.removed || res.fetched {
						t.Errorf("success after a failed read: removed=%v, handed over=%v", res.removed, res.fetched)
					}
					if step.undecided && settled.Changed != nil {
						t.Errorf("recorded changed = %v after a failed read, want no decision", *settled.Changed)
					}
					if got := step.recorded(settled); got != unreadableFiles1979 {
						t.Errorf("recorded result = %q, want %q", got, unreadableFiles1979)
					}
					kept := false
					logged := read()
					for _, l := range strings.Split(logged, "\n") {
						if strings.Contains(l, pathErr.Err.Error()) && strings.Contains(l, copyDir) {
							kept = true
						}
					}
					if !kept {
						t.Errorf("no log line keeps the system error %q with the copy folder %q; the log:\n%s",
							pathErr.Err.Error(), copyDir, logged)
					}
					restore()
					if _, err := os.Lstat(filepath.Join(copyDir, ".git")); err != nil {
						t.Errorf("the copy was touched: %v", err)
					}
					if body, err := os.ReadFile(filepath.Join(copyDir, "readme.txt")); err != nil || string(body) != "one" {
						t.Errorf("the copy's file was touched: %q, %v", body, err)
					}
				})
			}
		})
	}
}
