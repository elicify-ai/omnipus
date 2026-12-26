// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-032: a goal's evidence is read from the helper's copy, and that
// read is limited to 10 seconds. A helper that changes many files must still
// be judged: with 1,000 changed small files both reads of the copy finish
// inside the limit.
//
//   - the goal's "has anything changed since the last look?" question (the
//     reminder's path) answers with a marker of the copy, not with "could not
//     be read";
//   - the diff the verifier is shown lists the differences.
//
// The limit is the real one; nothing shortens or lengthens it.
//
// Uses the fixture of isolation_goal_evidence_row17_test.go.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	manyFiles1979Count = 1000
	manyFiles1979Limit = 10 * time.Second
)

func manyFiles1979Path(root string, i int) string {
	return filepath.Join(root, fmt.Sprintf("packages/module-%03d/source/file_%05d.txt", i%100, i))
}

// manyFiles1979Copy admits a helper whose copy holds a project of
// manyFiles1979Count small files, none of them changed yet. It returns the
// fixture, the helper's session and where its copy is.
func manyFiles1979Copy(t *testing.T) (*geRow17Fixture, string, *session.IsolationCopy) {
	t.Helper()
	f := geRow17Loop(t)
	for i := range manyFiles1979Count {
		p := manyFiles1979Path(f.proj, i)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(strings.Repeat(fmt.Sprintf("line %d\n", i), 60)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	geRow17Git(t, f.proj, "add", "-A")
	geRow17Git(t, f.proj, "commit", "-q", "-m", "many small files")
	// The copy is made from the project head that holds these files.
	f.head = geRow17Git(t, f.proj, "rev-parse", "HEAD")

	childID, _ := f.admitIsolatedChild(t)
	rec, found, err := f.al.nearestIsolationRecord(childID)
	if err != nil || !found || rec.Isolation == nil || !rec.Isolation.Bound() {
		t.Fatalf("PRECONDITION: the helper has no isolated copy (found %v, err %v)", found, err)
	}
	return f, childID, rec.Isolation
}

// manyFiles1979Change rewrites the first n project files of the copy.
func manyFiles1979Change(t *testing.T, copyDir string, n int) {
	t.Helper()
	for i := range n {
		// The file must already be in the copy, so each write is a change.
		p := manyFiles1979Path(copyDir, i)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("PRECONDITION: the copy lacks a project file: %v", err)
		}
		if err := os.WriteFile(p, []byte(fmt.Sprintf("changed %d\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIsolationCopyManyFiles1979_ReadsStayInsideTheLimit(t *testing.T) {
	f, childID, iso := manyFiles1979Copy(t)
	manyFiles1979Change(t, iso.Path, manyFiles1979Count)

	t.Run("goal_look_gives_a_marker", func(t *testing.T) {
		resetGoalTriggerStateForTest()
		t.Cleanup(resetGoalTriggerStateForTest)
		start := time.Now()
		_, lookErr := f.al.reminderScopedDiff(childID, geRow17WSID)
		took := time.Since(start)
		t.Logf("goal look over %d changed files took %s (error: %v)", manyFiles1979Count, took, lookErr)
		if lookErr != nil {
			t.Errorf("the goal look must read the copy, got: %v (FR-032)", lookErr)
		}
		if took > manyFiles1979Limit {
			t.Errorf("the goal look took %s, want at most %s (FR-032)", took, manyFiles1979Limit)
		}
		s := goalTriggers()
		s.mu.Lock()
		marker := s.diffBoundaryHash[childID]
		s.mu.Unlock()
		if !strings.HasPrefix(marker, goalCopyMarkerPrefix) || len(marker) == len(goalCopyMarkerPrefix) {
			t.Errorf("the goal look left no marker of the copy, boundary = %q (FR-032)", marker)
		}
	})

	t.Run("verifier_diff_lists_the_differences", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), manyFiles1979Limit)
		defer cancel()
		start := time.Now()
		diff, diffErr := gitevidence.DiffCopySinceBase(
			ctx, iso.SourceRepo, iso.Path, iso.BaseCommit, f.al.copyDiffSecretCheck())
		took := time.Since(start)
		t.Logf("verifier diff over %d changed files took %s (error: %v)", manyFiles1979Count, took, diffErr)
		if diffErr != nil {
			t.Fatalf("the verifier diff must be read, got: %v (FR-032)", diffErr)
		}
		if took > manyFiles1979Limit {
			t.Errorf("the verifier diff took %s, want at most %s (FR-032)", took, manyFiles1979Limit)
		}
		if diff.Evidence == nil || diff.Evidence.Total != manyFiles1979Count {
			t.Errorf("the verifier diff must list all %d changed files, got %+v (FR-032)",
				manyFiles1979Count, diff.Evidence != nil && diff.Evidence.Total == manyFiles1979Count)
		}
	})
}
