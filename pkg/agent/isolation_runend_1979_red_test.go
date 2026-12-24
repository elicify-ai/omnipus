//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 run end of a helper's own copy, through the real run end step:
//   - the folder-only-work sentence appears when a file is left uncommitted,
//     also when a rule the helper committed hides it (spec
//     "delegation-isolated-workspace-spec.md", FR-012/FR-013; only rules at
//     the base count);
//   - the run end finishes even when the copy holds a named pipe where git
//     would read a file, and the helper's work is kept (FR-024: a check that
//     cannot decide keeps the copy).

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	runEnd1979OutsideSentence   = "Some of its work is only in that folder, not on the branch: uncommitted files or commits on another branch."
	runEnd1979UncheckedSentence = "It could not be checked whether all its work is on the branch, so please look in that folder too."
)

func TestIsolationRunEndCopyState1979(t *testing.T) {
	t.Run("folder_only_work_sentence", runEnd1979SentenceRows)
	t.Run("named_pipe_in_the_copy", runEnd1979PipeRows)
}

// runEnd1979Child launches and starts an isolated helper on a project whose
// base ignores *.log, and returns it with its bound copy.
func runEnd1979Child(t *testing.T) (gitdir1979Child, string, string, string) {
	t.Helper()
	_, wsDir := iso1979Home(t)
	project := filepath.Join(wsDir, "work", "proj")
	iso1979Repo(t, project)
	iso1979Commit(t, project, ".gitignore", "*.log\n")
	c, err := gitdir1979Launch(t)
	if err != nil {
		t.Fatalf("setup: launch: %v", err)
	}
	rec := gitdir1979Start(t, c)
	return c, project, rec.Isolation.Path, rec.Isolation.Branch
}

// runEnd1979KeptResult checks the parent got the kept-copy result with the
// all-work-on-branch question answered, so that a missing folder-only-work
// sentence means all work is on the branch.
func runEnd1979KeptResult(t *testing.T, all string) {
	t.Helper()
	if !strings.Contains(all, "Its changes are kept, not merged") || strings.Contains(all, "could not be checked whether") {
		t.Fatalf("setup: the parent got no checked result about the kept copy:\n%s", all)
	}
}

// runEnd1979ParentTexts is the text of every message the helper sent its
// parent: notices and the hand-back.
func runEnd1979ParentTexts(t *testing.T, c gitdir1979Child) []string {
	t.Helper()
	msgs, _, _, err := c.al.GetMessageInboxStore().Drain(c.parentID, c.id, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, m := range msgs {
		kind, err := m.Discriminator()
		if err != nil {
			t.Fatal(err)
		}
		switch kind {
		case "handback":
			body, err := m.AsSessionMessageHandback()
			if err != nil {
				t.Fatal(err)
			}
			texts = append(texts, body.ResultSoFar)
		case "error":
			body, err := m.AsSessionMessageError()
			if err != nil {
				t.Fatal(err)
			}
			texts = append(texts, body.Text)
		}
	}
	return texts
}

func runEnd1979SentenceRows(t *testing.T) {
	rows := []struct {
		name    string
		prepare func(t *testing.T, copyDir string)
		want    int
	}{
		{"uncommitted_file_beside_committed_work", func(t *testing.T, copyDir string) {
			iso1979Commit(t, copyDir, "done.txt", "committed work")
			gitdir1979Write(t, filepath.Join(copyDir, "open.txt"), "not committed\n")
		}, 1},
		{"uncommitted_file_hidden_by_a_committed_new_rule", func(t *testing.T, copyDir string) {
			gitdir1979Write(t, filepath.Join(copyDir, "keep/.gitignore"), "notes.txt\n")
			iso1979Git(t, copyDir, "add", "keep/.gitignore")
			iso1979Git(t, copyDir, "commit", "-q", "-m", "add rules")
			gitdir1979Write(t, filepath.Join(copyDir, "keep/notes.txt"), "not committed\n")
		}, 1},
		{"only_leftovers_the_base_ignores", func(t *testing.T, copyDir string) {
			iso1979Commit(t, copyDir, "done.txt", "committed work")
			gitdir1979Write(t, filepath.Join(copyDir, "run.log"), "leftover\n")
		}, 0},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			c, _, copyDir, _ := runEnd1979Child(t)
			row.prepare(t, copyDir)

			c.release()
			gitdir1979AwaitHandBack(t, c)

			rec, err := c.al.GetSessionLifecycleStore().Load(c.id)
			if err != nil || rec.Isolation == nil || !rec.Isolation.BranchFetched {
				t.Fatalf("record after the run end = %+v, error = %v; want the branch taken into the project", rec, err)
			}
			all := strings.Join(runEnd1979ParentTexts(t, c), "\n")
			runEnd1979KeptResult(t, all)
			if got := strings.Count(all, runEnd1979OutsideSentence); got != row.want {
				t.Errorf("the sentence appears %d times in the parent's messages, want %d:\n%s", got, row.want, all)
			}
		})
	}
}

func runEnd1979PipeRows(t *testing.T) {
	rows := []struct {
		name   string
		commit bool
		// carried: the branch still reaches the project and only the
		// all-work-on-branch comparison cannot be decided. Otherwise the
		// end-of-copy check itself cannot be decided.
		carried bool
		// place puts the named pipe into the copy and returns its path.
		place func(t *testing.T, copyDir string) string
	}{
		{"in_place_of_packed_refs", true, false, func(t *testing.T, copyDir string) string {
			p := filepath.Join(copyDir, ".git", "packed-refs")
			if err := os.Rename(p, p+".moved"); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			return runEnd1979Pipe(t, p)
		}},
		{"as_an_ignore_file_in_a_new_folder", true, true, func(t *testing.T, copyDir string) string {
			gitdir1979Write(t, filepath.Join(copyDir, "new/result.txt"), "not committed\n")
			return runEnd1979Pipe(t, filepath.Join(copyDir, "new", ".gitignore"))
		}},
		{"as_an_ignore_file_with_nothing_committed", false, false, func(t *testing.T, copyDir string) string {
			gitdir1979Write(t, filepath.Join(copyDir, "new/result.txt"), "not committed\n")
			return runEnd1979Pipe(t, filepath.Join(copyDir, "new", ".gitignore"))
		}},
		{"as_an_attributes_file", true, true, func(t *testing.T, copyDir string) string {
			return runEnd1979Pipe(t, filepath.Join(copyDir, ".gitattributes"))
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			c, project, copyDir, branch := runEnd1979Child(t)
			var tip string
			if row.commit {
				tip = iso1979Commit(t, copyDir, "done.txt", "committed work")
			}
			pipe := row.place(t, copyDir)
			// Registered after the loop's own cleanup so it runs first: a
			// stuck reader is let go before the loop is closed.
			t.Cleanup(func() { runEnd1979Unblock(t, pipe) })

			before := runEnd1979Files(t, copyDir)
			if ref := before[filepath.Join(".git", "refs", "heads", branch)]; ref == "" || (row.commit && strings.TrimSpace(ref) != tip) {
				t.Fatalf("setup: the copy's loose ref of %s = %q", branch, ref)
			}
			if row.commit && before["done.txt"] != "committed work" {
				t.Fatalf("setup: done.txt = %q in the copy before the end", before["done.txt"])
			}

			c.release()
			gitdir1979AwaitHandBack(t, c) // fails after 30 s: the run end is stuck

			// The copy, every file in it and its refs stay as they were.
			runEnd1979CopyUnchanged(t, before, runEnd1979Files(t, copyDir))
			rec, err := c.al.GetSessionLifecycleStore().Load(c.id)
			if err != nil {
				t.Fatal(err)
			}
			if rec.Isolation == nil || rec.IsolationCopyRemoved != nil {
				t.Fatalf("record after the run end = %+v; want the copy still bound and never recorded removed", rec)
			}
			all := strings.Join(runEnd1979ParentTexts(t, c), "\n")
			if strings.Contains(all, "isolated copy was removed") {
				t.Errorf("a removal is claimed:\n%s", all)
			}
			got, gitErr := iso1979GitErr(project, "rev-parse", "-q", "--verify", "refs/heads/"+branch)
			if !row.carried {
				runEnd1979CheckFailed(t, all, copyDir)
				if rec.Isolation.Changed != nil || rec.Isolation.BranchFetched {
					t.Errorf("record = %+v; want no decided result and nothing taken into the project", rec.Isolation)
				}
				if gitErr == nil {
					t.Errorf("the project has %s at %q although the check could not decide", branch, got)
				}
				return
			}
			if gitErr != nil || strings.TrimSpace(got) != tip {
				t.Errorf("project branch %s = %q (%v), want the helper's commit %s", branch, got, gitErr, tip)
			}
			if !rec.Isolation.BranchFetched || !rec.Isolation.WorkOutsideUnchecked {
				t.Errorf("record = %+v; want the branch taken in and the comparison recorded as not checked", rec.Isolation)
			}
			if !strings.Contains(all, "Its changes are kept, not merged: folder "+copyDir+", branch "+branch+" in ") {
				t.Errorf("the parent is not told the copy is kept:\n%s", all)
			}
			if n := strings.Count(all, runEnd1979UncheckedSentence); n != 1 {
				t.Errorf("the not-checked sentence appears %d times, want 1:\n%s", n, all)
			}
			if strings.Contains(all, runEnd1979OutsideSentence) {
				t.Errorf("work outside the branch is claimed although it could not be checked:\n%s", all)
			}
		})
	}
}

// runEnd1979CheckFailed checks that the parent is told the check could not
// decide, that the copy was not removed and where it stays.
func runEnd1979CheckFailed(t *testing.T, all, copyDir string) {
	t.Helper()
	head := "Its isolated copy was not removed ("
	tail := "). It stays at folder " + copyDir + "."
	i := strings.Index(all, head)
	j := strings.Index(all, tail)
	if i < 0 || j < i+len(head) || !strings.Contains(all[i+len(head):j], "could not") {
		t.Errorf("the parent is not told that the check could not decide and the copy stays at %s:\n%s", copyDir, all)
	}
}

// runEnd1979Files maps every path below dir to what it holds: a plain file's
// bytes, or else its kind. Only plain files are opened, so a named pipe is
// never read. A missing dir gives an empty map.
func runEnd1979Files(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, walkErr error) error {
		if p == dir && errors.Is(walkErr, os.ErrNotExist) {
			return nil
		}
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			files[rel] = "kind " + d.Type().String()
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[rel] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("read the copy %s: %v", dir, err)
	}
	return files
}

// runEnd1979CopyUnchanged reports every path that is missing, added or holds
// something else after the run end.
func runEnd1979CopyUnchanged(t *testing.T, before, after map[string]string) {
	t.Helper()
	var diffs []string
	for p, was := range before {
		now, ok := after[p]
		switch {
		case !ok:
			diffs = append(diffs, "missing "+p)
		case now != was:
			diffs = append(diffs, "changed "+p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			diffs = append(diffs, "added "+p)
		}
	}
	if len(diffs) > 0 {
		slices.Sort(diffs)
		t.Errorf("the copy did not stay as it was (%d paths): %s", len(diffs), strings.Join(diffs[:min(len(diffs), 12)], ", "))
	}
}

func runEnd1979Pipe(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o644); err != nil {
		t.Fatalf("setup: make a named pipe at %s: %v", path, err)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("setup: %s is not a named pipe (%v)", path, err)
	}
	return path
}

// runEnd1979Unblock lets a reader stuck on the pipe finish: it opens the
// pipe for writing, puts an ordinary empty file in its place and closes.
// Opening for writing without waiting works only while a reader holds it.
func runEnd1979Unblock(t *testing.T, pipe string) {
	for i := 0; i < 40; i++ {
		fd, err := syscall.Open(pipe, syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			t.Logf("a reader was stuck on the pipe %s; released", filepath.Base(pipe))
			if os.Rename(pipe, pipe+".read") == nil {
				_ = os.WriteFile(pipe, nil, 0o644)
			}
			_ = syscall.Close(fd)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}
