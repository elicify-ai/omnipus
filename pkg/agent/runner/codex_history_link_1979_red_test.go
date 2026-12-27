//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package runner

// #1979 the Codex driver checks a copy's link to the project's history against
// the project before a first run and a resume, and still opens only the copy's
// own .git for writing (spec "delegation-isolated-workspace-spec.md" FR-011
// and FR-029 as amended).

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
)

// historyLink1979Run is a project with one commit, a copy of it, and the
// options of a Codex run in that copy.
func historyLink1979Run(t *testing.T) (RunOptions, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(root, "project")
	mustGit1979(t, root, "init", "-q", "-b", "main", proj)
	if err := os.WriteFile(filepath.Join(proj, "readme.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit1979(t, proj, "add", "-A")
	mustGit1979(t, proj, "commit", "-q", "-m", "one")
	copyDir := filepath.Join(root, "children", "history-link-1979")
	if err := gitevidence.CreateChildCopy(context.Background(), proj, copyDir,
		gitevidence.ChildCopyBranch("history-link-1979"), mustGit1979(t, proj, "rev-parse", "HEAD")); err != nil {
		t.Fatalf("setup: the copy: %v", err)
	}
	return RunOptions{
		WorkDir: copyDir, IsolatedCopyDir: copyDir, IsolatedCopySourceRepo: proj,
		Input: "task", MaxTurns: 3, RunID: "run-history-link-1979",
	}, proj
}

func historyLink1979Set(t *testing.T, copyDir, content string) {
	t.Helper()
	info := filepath.Join(copyDir, ".git", "objects", "info")
	if err := os.MkdirAll(info, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(info, "alternates"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// historyLink1979Clone is another repository with the same history; it returns
// its objects folder.
func historyLink1979Clone(t *testing.T, proj, name string) string {
	t.Helper()
	other := filepath.Join(filepath.Dir(proj), name)
	mustGit1979(t, proj, "clone", "-q", "--bare", "--no-hardlinks", ".", other)
	return filepath.Join(other, "objects")
}

func TestCodexHistoryLink1979_ChangedLinkRefusesFirstRunAndResume(t *testing.T) {
	// A program that does not exist: should Run ever get past the refusal,
	// the error would be about the program, not the copy.
	old := codexBinName
	codexBinName = filepath.Join(t.TempDir(), "codex-must-not-start")
	t.Cleanup(func() { codexBinName = old })

	const changed = "its link to the project's history was changed"
	const unread = "Omnipus could not read all of its git data"
	for _, row := range []struct {
		name   string
		spoil  func(t *testing.T, copyDir, proj string)
		reason string
	}{
		{"another_folder_with_the_same_history", func(t *testing.T, copyDir, proj string) {
			historyLink1979Set(t, copyDir, historyLink1979Clone(t, proj, "other.git")+"\n")
		}, changed},
		{"no_link_file", func(t *testing.T, copyDir, _ string) {
			link := filepath.Join(copyDir, ".git", "objects", "info", "alternates")
			if err := os.Rename(link, filepath.Join(copyDir, ".git", "history-link-1979-was")); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
		}, changed},
		{"the_line_through_a_link", func(t *testing.T, copyDir, proj string) {
			via := filepath.Join(t.TempDir(), "history-link-1979-via")
			if err := os.Symlink(filepath.Join(proj, ".git", "objects"), via); err != nil {
				t.Fatal(err)
			}
			historyLink1979Set(t, copyDir, via+"\n")
		}, changed},
		{"the_project_path_leads_elsewhere", func(t *testing.T, _, proj string) {
			elsewhere := proj + "-other"
			mustGit1979(t, proj, "clone", "-q", "--no-hardlinks", ".", elsewhere)
			if err := os.Rename(proj, proj+"-was"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, proj); err != nil {
				t.Fatal(err)
			}
		}, changed},
		{"the_project_was_moved", func(t *testing.T, _, proj string) {
			if err := os.Rename(proj, proj+"-moved"); err != nil {
				t.Fatal(err)
			}
		}, unread},
	} {
		t.Run(row.name, func(t *testing.T) {
			opts, proj := historyLink1979Run(t)
			copyDir := opts.IsolatedCopyDir
			row.spoil(t, copyDir, proj)
			before := snapshot1979(t, copyDir)
			want := fmt.Sprintf("The helper's turn was refused: its isolated copy at %s could not be checked safely (%s). "+
				"The copy stays at %s. Delegate new work instead.", copyDir, row.reason, copyDir)
			check := func(phase string, started bool, err error) {
				t.Helper()
				if started || err == nil {
					t.Fatalf("%s: a run in this copy was started (error %v)", phase, err)
				}
				if msg := err.Error(); msg != want {
					t.Errorf("%s: refusal\n got: %q\nwant: %q", phase, msg, want)
				}
			}

			d := NewCodexDriver(nil)
			ch, err := d.Run(context.Background(), opts)
			check("first run", ch != nil, err)
			d.mu.Lock()
			d.nativeID = "thread-1"
			d.mu.Unlock()
			ch, err = d.ResumeWith(context.Background(), opts)
			check("resume", ch != nil, err)

			if got := addDirValues1979(d.buildArgs(opts)); len(got) != 0 {
				t.Errorf("--add-dir values = %v, want none", got)
			}
			if after := snapshot1979(t, copyDir); after != before {
				t.Errorf("the copy changed:\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}
}

// A fresh copy is accepted, and the only extra writable folder is its own
// .git: nothing of the project.
func TestCodexHistoryLink1979_FreshCopyOpensOnlyItsOwnGit(t *testing.T) {
	opts, _ := historyLink1979Run(t)
	if err := codexRefuseUnsafeCopy(opts); err != nil {
		t.Fatalf("a fresh copy was refused: %v", err)
	}
	want := []string{filepath.Join(opts.IsolatedCopyDir, ".git")}
	for _, phase := range []string{"first run", "resume"} {
		if phase == "resume" {
			opts.resumeNativeID = "thread-1"
		}
		if got := addDirValues1979(NewCodexDriver(nil).buildArgs(opts)); !slices.Equal(got, want) {
			t.Errorf("%s: --add-dir values = %v, want exactly %v", phase, got, want)
		}
	}
}
