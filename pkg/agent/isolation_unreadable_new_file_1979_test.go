//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-024, FR-029: a new file in a helper's copy, one git does not track
// and .gitignore does not leave out, is one of the copy's changes. When it
// cannot be read, the end-of-copy note, the removal note and the recorded
// result give the fixed reason unreadableFiles1979, never that the changes are
// kept, and the copy folder and the system error go to the log. This also
// holds when a tracked file of the copy has changed too.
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

func TestIsolationUnreadableNewFile1979_NotesSayNotAllFilesCouldBeRead(t *testing.T) {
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
	shapes := []struct {
		name string
		rel  string
		// editTracked: the helper also changed a tracked file, which stays
		// readable.
		editTracked bool
	}{
		{name: "a_new_file", rel: "made-by-helper.txt"},
		{name: "a_new_file_in_a_new_folder", rel: "made-by-helper/notes.txt"},
		{name: "a_new_file_beside_a_changed_file", rel: "made-by-helper.txt", editTracked: true},
	}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			for _, step := range steps {
				t.Run(step.name, func(t *testing.T) {
					home, wsDir := iso1979Home(t)
					proj := filepath.Join(wsDir, "work", "proj")
					base := iso1979Repo(t, proj)
					copyDir := isolationCopyDir(home, "ws-1", "session-new-file")
					branch := gitevidence.ChildCopyBranch("session-new-file")
					if err := gitevidence.CreateChildCopy(context.Background(), proj, copyDir, branch, base); err != nil {
						t.Fatalf("setup: the copy: %v", err)
					}
					p := filepath.Join(copyDir, filepath.FromSlash(shape.rel))
					if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(p, []byte("made\n"), 0o644); err != nil {
						t.Fatal(err)
					}
					tracked := filepath.Join(copyDir, "readme.txt")
					if shape.editTracked {
						if err := os.WriteFile(tracked, []byte("two\n"), 0o644); err != nil {
							t.Fatal(err)
						}
						if got := iso1979Git(t, copyDir, "diff", "--name-only"); got != "readme.txt" {
							t.Fatalf("instrument: git must report the tracked file as changed, got %q", got)
						}
					}
					changed, err := gitevidence.CheckChildCopy(context.Background(), proj, copyDir, branch, base)
					if err != nil || !changed {
						t.Fatalf("instrument: the new file must be a change of the copy: changed=%v err=%v", changed, err)
					}
					if err = os.Chmod(p, 0); err != nil {
						t.Fatal(err)
					}
					restore := func() { _ = os.Chmod(p, 0o644) }
					t.Cleanup(restore)
					_, sysErr := os.ReadFile(p)
					var pathErr *fs.PathError
					if !errors.As(sysErr, &pathErr) || !errors.Is(sysErr, fs.ErrPermission) {
						t.Fatalf("instrument: the file must not be readable (uid %d): %v", os.Geteuid(), sysErr)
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
						BoundAt: &at, EndMark: &session.IsolationEndMark{RunID: "run-new-file", At: at},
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
					if _, err = os.Lstat(filepath.Join(copyDir, ".git")); err != nil {
						t.Errorf("the copy was touched: %v", err)
					}
					if body, rerr := os.ReadFile(p); rerr != nil || string(body) != "made\n" {
						t.Errorf("the new file was touched: %q, %v", body, rerr)
					}
					if shape.editTracked {
						if body, rerr := os.ReadFile(tracked); rerr != nil || string(body) != "two\n" {
							t.Errorf("the changed file was touched: %q, %v", body, rerr)
						}
					}
				})
			}
		})
	}
}
