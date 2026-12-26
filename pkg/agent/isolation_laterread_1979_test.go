//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-029: a read error in the copy that shows up after the copy check has
// passed (while its branches and HEAD are read) is reported with the same fixed
// reason as the copy check's (refusal1979Unread), never with system error text,
// and the log keeps the system error and the path it happened at.
//
// The reason reaches a person in the hand-over note, the removal note and the
// end-of-copy note, and in the recorded result that the status line shows. The
// object folder is read by the copy check itself, which runs again before the
// hand-over and before the removal.

import (
	"context"
	"errors"
	"fmt"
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

func TestIsolationLaterReadError1979_NotesGiveThePlainReason(t *testing.T) {
	steps := []struct {
		name string
		// changed: the helper committed work, so the run hands it over.
		changed  bool
		run      func(c session.IsolationCopy, wsDir string) isolationEndResult
		note     func(copyDir string) string
		recorded func(c *session.IsolationCopy) string
	}{
		{
			name:    "hand_over",
			changed: true,
			run: func(c session.IsolationCopy, wsDir string) isolationEndResult {
				return handOverIsolationCopy(context.Background(), c, wsDir)
			},
			note: func(copyDir string) string {
				return fmt.Sprintf("helper finished in its own copy of work/proj, but its branch could not be "+
					"carried into work/proj (%q). The copy stays at folder %s. Nothing was merged.",
					refusal1979Unread, copyDir)
			},
			recorded: func(c *session.IsolationCopy) string { return c.FetchFailure },
		},
		{
			name: "removal",
			run: func(c session.IsolationCopy, _ string) isolationEndResult {
				return removeIsolationCopy(context.Background(), c, nil)
			},
			note: func(copyDir string) string {
				return "Its isolated copy was not removed (" + refusal1979Unread + "). It stays at folder " +
					copyDir + "."
			},
			recorded: func(c *session.IsolationCopy) string { return c.NotRemoved },
		},
		{
			name: "end_of_copy_check",
			run: func(c session.IsolationCopy, wsDir string) isolationEndResult {
				return settleIsolationCopy(context.Background(), c, wsDir)
			},
			note: func(copyDir string) string {
				return "Its isolated copy was not removed (the end-of-copy check could not decide: " +
					refusal1979Unread + "). It stays at folder " + copyDir + "."
			},
			recorded: func(c *session.IsolationCopy) string { return c.CheckFailure },
		},
	}
	// The permission shapes need a user that permissions stop; the instrument
	// check below fails loudly for one they do not stop.
	shapes := []struct {
		name   string
		rel    string
		folder bool
		// seenByCheck: the copy check itself reads it.
		seenByCheck bool
	}{
		{name: "a_branch_folder_without_permission", rel: ".git/refs/heads", folder: true},
		{name: "head_without_permission", rel: ".git/HEAD"},
		{name: "an_object_folder_without_permission", rel: ".git/objects/zz", folder: true, seenByCheck: true},
	}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			for _, step := range steps {
				t.Run(step.name, func(t *testing.T) {
					home, wsDir := iso1979Home(t)
					proj := filepath.Join(wsDir, "work", "proj")
					base := iso1979Repo(t, proj)
					copyDir := isolationCopyDir(home, "ws-1", "session-late")
					branch := gitevidence.ChildCopyBranch("session-late")
					if err := gitevidence.CreateChildCopy(context.Background(), proj, copyDir, branch, base); err != nil {
						t.Fatalf("setup: the copy: %v", err)
					}
					if step.changed {
						iso1979Commit(t, copyDir, "helper.txt", "work of the helper")
					}
					p := filepath.Join(copyDir, filepath.FromSlash(shape.rel))
					if shape.folder {
						if err := os.MkdirAll(p, 0o755); err != nil {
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
					verr := gitevidence.VerifyCopyGitDir(copyDir, proj)
					if shape.seenByCheck {
						if verr == nil || errors.Is(verr, gitevidence.ErrCopyUnsafe) || errors.Is(verr, gitevidence.ErrCopyMissing) {
							t.Fatalf("instrument: want the copy check to stop on a read error, got %v", verr)
						}
					} else if verr != nil {
						t.Fatalf("instrument: want the copy check to pass, so the error shows up later: %v", verr)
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
						BoundAt: &at, EndMark: &session.IsolationEndMark{RunID: "run-late", At: at},
					}
					res := step.run(c, wsDir)
					settled := settledIsolationCopy(c, res, "helper")
					if line, want := isolationEndLine("helper", *settled, res), step.note(copyDir); line != want {
						t.Errorf("note = %q\nwant %q", line, want)
					}
					if got := step.recorded(settled); got != refusal1979Unread {
						t.Errorf("recorded result = %q, want %q", got, refusal1979Unread)
					}
					kept := false
					logged := read()
					for _, line := range strings.Split(logged, "\n") {
						if strings.Contains(line, pathErr.Err.Error()) && strings.Contains(line, pathErr.Path) {
							kept = true
						}
					}
					if !kept {
						t.Errorf("no log line keeps the system error %q with its path %q; the log:\n%s",
							pathErr.Err.Error(), pathErr.Path, logged)
					}
					restore()
					if _, err := os.Lstat(filepath.Join(copyDir, ".git")); err != nil {
						t.Errorf("the copy was touched: %v", err)
					}
				})
			}
		})
	}
}
