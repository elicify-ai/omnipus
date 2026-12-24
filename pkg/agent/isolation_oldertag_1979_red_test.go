//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-012: a tag whose commit is already on the helper's branch holds no
// extra work, whether it is a lightweight or an annotated tag; a tag on a
// commit that is not on the branch does, and the parent is told. Every case
// goes through the real run end step.

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestIsolationRunEndOlderTag1979(t *testing.T) {
	rows := []struct {
		name string
		// tag puts a tag into the copy and returns the commit it names.
		tag  func(t *testing.T, copyDir, older string) string
		want int
	}{
		{"lightweight_tag_on_the_branch_history", func(t *testing.T, copyDir, older string) string {
			iso1979Git(t, copyDir, "tag", "history-marker", older)
			return older
		}, 0},
		{"annotated_tag_on_the_branch_history", func(t *testing.T, copyDir, older string) string {
			iso1979Git(t, copyDir, "tag", "-a", "history-marker", "-m", "saved history", older)
			return older
		}, 0},
		{"annotated_tag_on_a_commit_not_on_the_branch", func(t *testing.T, copyDir, older string) string {
			side := iso1979Git(t, copyDir, "commit-tree", older+"^{tree}", "-p", older, "-m", "side work")
			iso1979Git(t, copyDir, "tag", "-a", "side-marker", "-m", "side work", side)
			return side
		}, 1},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			_, wsDir := iso1979Home(t)
			project := filepath.Join(wsDir, "work", "proj")
			older := iso1979Repo(t, project)
			base := iso1979Commit(t, project, "base-work.txt", "project base after the older commit\n")
			c, err := gitdir1979Launch(t)
			if err != nil {
				t.Fatalf("setup: launch: %v", err)
			}
			rec := gitdir1979Start(t, c)
			if rec.Isolation.BaseCommit != base {
				t.Fatalf("setup: recorded base = %s, want %s", rec.Isolation.BaseCommit, base)
			}
			tagged := row.tag(t, rec.Isolation.Path, older)
			onBranch := row.want == 0
			if _, gitErr := iso1979GitErr(rec.Isolation.Path, "merge-base", "--is-ancestor", tagged, rec.Isolation.Branch); (gitErr == nil) != onBranch {
				t.Fatalf("setup: tagged commit on the branch = %t, want %t", gitErr == nil, onBranch)
			}

			c.release()
			gitdir1979AwaitHandBack(t, c)

			cur, err := c.al.GetSessionLifecycleStore().Load(c.id)
			if err != nil || cur.Isolation == nil || !cur.Isolation.BranchFetched {
				t.Fatalf("record after the run end = %+v, error = %v; want the copy kept and its branch taken", cur, err)
			}
			all := strings.Join(runEnd1979ParentTexts(t, c), "\n")
			runEnd1979KeptResult(t, all)
			if got := strings.Count(all, runEnd1979OutsideSentence); got != row.want {
				t.Errorf("the sentence appears %d times in the parent's messages, want %d:\n%s", got, row.want, all)
			}
		})
	}
}
