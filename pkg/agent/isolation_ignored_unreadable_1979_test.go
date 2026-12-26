//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-024, FR-029: a file that the project's .gitignore leaves out is not
// one of the copy's changes. A helper's copy that is otherwise unchanged and
// holds such a file without read permission is still removed as usual, with no
// failure reason.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/session"
)

func TestIsolationUnreadableIgnoredFile1979_UnchangedCopyIsStillRemoved(t *testing.T) {
	steps := []struct {
		name string
		run  func(c session.IsolationCopy, wsDir string) isolationEndResult
	}{
		{"end_of_copy_check", func(c session.IsolationCopy, wsDir string) isolationEndResult {
			return settleIsolationCopy(context.Background(), c, wsDir)
		}},
		{"removal", func(c session.IsolationCopy, _ string) isolationEndResult {
			return removeIsolationCopy(context.Background(), c, nil)
		}},
	}
	shapes := []struct {
		name string
		rule string
		rel  string
	}{
		{name: "in_an_ignored_folder", rule: "node_modules/", rel: "node_modules/dep/index.js"},
		{name: "matched_by_an_ignored_file_rule", rule: "*.log", rel: "build.log"},
	}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			for _, step := range steps {
				t.Run(step.name, func(t *testing.T) {
					home, wsDir := iso1979Home(t)
					proj := filepath.Join(wsDir, "work", "proj")
					iso1979Repo(t, proj)
					base := iso1979Commit(t, proj, ".gitignore", shape.rule+"\n")
					copyDir := isolationCopyDir(home, "ws-1", "session-ignored")
					branch := gitevidence.ChildCopyBranch("session-ignored")
					if err := gitevidence.CreateChildCopy(context.Background(), proj, copyDir, branch, base); err != nil {
						t.Fatalf("setup: the copy: %v", err)
					}
					p := filepath.Join(copyDir, filepath.FromSlash(shape.rel))
					if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(p, []byte("built\n"), 0o644); err != nil {
						t.Fatal(err)
					}
					changed, err := gitevidence.CheckChildCopy(context.Background(), proj, copyDir, branch, base)
					if err != nil || changed {
						t.Fatalf("instrument: the ignored file must leave the copy unchanged: changed=%v err=%v", changed, err)
					}
					if err = os.Chmod(p, 0); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = os.Chmod(p, 0o644) })
					if _, err = os.ReadFile(p); !errors.Is(err, fs.ErrPermission) {
						t.Fatalf("instrument: the file must not be readable (uid %d): %v", os.Geteuid(), err)
					}

					at := time.Now().UTC()
					c := session.IsolationCopy{
						Repo: "work/proj", SourceRepo: proj, Path: copyDir, Branch: branch, BaseCommit: base,
						BoundAt: &at, EndMark: &session.IsolationEndMark{RunID: "run-ignored", At: at},
					}
					res := step.run(c, wsDir)
					settled := settledIsolationCopy(c, res, "helper")
					const want = "helper left work/proj unchanged, so its isolated copy was removed."
					if line := isolationEndLine("helper", *settled, res); line != want {
						t.Errorf("note = %q\nwant %q", line, want)
					}
					if !res.removed || res.fetched {
						t.Errorf("removed=%v, handed over=%v, want removed only", res.removed, res.fetched)
					}
					if settled.Changed == nil || *settled.Changed {
						t.Errorf("recorded changed = %v, want false", settled.Changed)
					}
					if settled.CheckFailure != "" || settled.NotRemoved != "" {
						t.Errorf("recorded failure: check %q, not removed %q; want none", settled.CheckFailure, settled.NotRemoved)
					}
					if _, err = os.Lstat(copyDir); !errors.Is(err, fs.ErrNotExist) {
						t.Errorf("the copy folder is still there: %v", err)
					}
				})
			}
		})
	}
}
