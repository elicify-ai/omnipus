// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package session

// #1979 server-only isolation fields on the lifecycle record. Oracles: spec
// "delegation-isolated-workspace-spec.md" agent tool field table (written
// once, immutable), FR-014 (recorded facts retained across continuation),
// FR-015 (copy-removed marker), FR-036 and FR-037 (base written before the
// copy exists, never re-resolved), and the kept-copy presence table.

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const isoTestBase = "0123456789abcdef0123456789abcdef01234567"

func isoTestRecord(id string) *LifecycleRecord {
	return &LifecycleRecord{
		SessionID:      id,
		Generation:     1,
		State:          LifecycleRunning,
		OwnerScopeKind: OwnerScopeHuman,
		WorkspaceID:    "ws-1",
		AgentID:        "agent-1",
	}
}

func isoBool(b bool) *bool { return &b }

// isoBound returns a bound copy as admission writes it.
func isoBound(t *testing.T) *IsolationCopy {
	t.Helper()
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	return &IsolationCopy{
		Repo:       "work/my-project",
		BaseCommit: isoTestBase,
		SourceRepo: filepath.Join(t.TempDir(), "work", "my-project"),
		Path:       filepath.Join(t.TempDir(), "children", "sess-iso"),
		Branch:     "worktree-sess-iso",
		BoundAt:    &at,
	}
}

// The steps of FR-009/FR-037: request at launch, base before the copy
// exists, then the binding; each step survives a reload.
func TestLifecycleIsolation1979_WrittenInStepsAndReloaded(t *testing.T) {
	s := newTestLifecycleStore(t)
	rec := isoTestRecord("sess-iso")
	rec.State = LifecycleQueued
	rec.Isolation = &IsolationCopy{Repo: "work/my-project"}
	if err := s.Persist(rec); err != nil {
		t.Fatalf("persist request: %v", err)
	}
	bound := isoBound(t)
	if err := s.Mutate("sess-iso", func(r *LifecycleRecord) error {
		r.Isolation = &IsolationCopy{Repo: "work/my-project", BaseCommit: isoTestBase, SourceRepo: bound.SourceRepo}
		return nil
	}); err != nil {
		t.Fatalf("persist base before creation: %v", err)
	}
	got, err := s.Load("sess-iso")
	if err != nil {
		t.Fatal(err)
	}
	if got.Isolation == nil || got.Isolation.BaseCommit != isoTestBase || got.Isolation.Bound() {
		t.Fatalf("after the base write: %+v, want base recorded and no binding", got.Isolation)
	}
	if err = s.Mutate("sess-iso", func(r *LifecycleRecord) error {
		r.State = LifecycleRunning
		r.Isolation = bound
		return nil
	}); err != nil {
		t.Fatalf("persist binding: %v", err)
	}
	got, err = s.Load("sess-iso")
	if err != nil {
		t.Fatal(err)
	}
	c := got.Isolation
	if !c.Bound() || c.Path != bound.Path || c.Branch != bound.Branch || c.BaseCommit != isoTestBase || c.Changed != nil {
		t.Fatalf("reloaded binding = %+v, want %+v with no recorded check", c, bound)
	}
}

// Agent tool field table: base, source, folder, branch and bound-at are
// written once; the base is never re-resolved (FR-036).
func TestLifecycleIsolation1979_WrittenOnceValuesCannotChange(t *testing.T) {
	cases := map[string]func(c *IsolationCopy){
		"base_commit": func(c *IsolationCopy) { c.BaseCommit = strings.Repeat("f", 40) },
		"source_repo": func(c *IsolationCopy) { c.SourceRepo = c.SourceRepo + "-other" },
		"repo":        func(c *IsolationCopy) { c.Repo = "work/other" },
		"path":        func(c *IsolationCopy) { c.Path = c.Path + "-other" },
		"branch":      func(c *IsolationCopy) { c.Branch = "worktree-other" },
		"bound_at": func(c *IsolationCopy) {
			later := c.BoundAt.Add(time.Minute)
			c.BoundAt = &later
		},
		"binding dropped while isolation kept": func(c *IsolationCopy) { c.BoundAt = nil },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			s := newTestLifecycleStore(t)
			rec := isoTestRecord("sess-iso")
			rec.Isolation = isoBound(t)
			if err := s.Persist(rec); err != nil {
				t.Fatalf("persist: %v", err)
			}
			err := s.Mutate("sess-iso", func(r *LifecycleRecord) error {
				c := *r.Isolation
				mutate(&c)
				r.Isolation = &c
				return nil
			})
			if err == nil || !strings.Contains(err.Error(), "written once") {
				t.Fatalf("change of %s: err = %v, want a written-once refusal", name, err)
			}
			got, _ := s.Load("sess-iso")
			if got.Isolation.BaseCommit != isoTestBase || got.Isolation.Branch != "worktree-sess-iso" {
				t.Fatalf("refused write still changed the record: %+v", got.Isolation)
			}
		})
	}
}

// FR-014: a recorded check result is kept across continuation (a new
// generation copies the record forward), until a new disposition writes one.
func TestLifecycleIsolation1979_RecordedResultRetainedAcrossGenerations(t *testing.T) {
	s := newTestLifecycleStore(t)
	rec := isoTestRecord("sess-iso")
	rec.State = LifecycleCompleted
	rec.Isolation = isoBound(t)
	rec.Isolation.Changed = isoBool(true)
	if err := s.Persist(rec); err != nil {
		t.Fatalf("persist kept copy: %v", err)
	}
	if err := s.Mutate("sess-iso", func(r *LifecycleRecord) error {
		r.Generation++
		r.ResumedFrom = "sess-iso"
		r.State = LifecycleQueued
		return nil
	}); err != nil {
		t.Fatalf("continue: %v", err)
	}
	got, err := s.Load("sess-iso")
	if err != nil {
		t.Fatal(err)
	}
	if got.Generation != 2 || got.Isolation.Changed == nil || !*got.Isolation.Changed {
		t.Fatalf("after continuation: generation %d, changed %v; want 2 and the retained true", got.Generation, got.Isolation.Changed)
	}
}

// FR-015: a clean final end clears the binding and writes the marker; the
// record stays told apart from a never-isolated one.
func TestLifecycleIsolation1979_CopyRemovedMarkerReplacesBinding(t *testing.T) {
	s := newTestLifecycleStore(t)
	rec := isoTestRecord("sess-iso")
	rec.Isolation = isoBound(t)
	if err := s.Persist(rec); err != nil {
		t.Fatal(err)
	}
	removedAt := time.Date(2026, 12, 23, 11, 0, 0, 0, time.UTC)
	if err := s.Mutate("sess-iso", func(r *LifecycleRecord) error {
		r.State = LifecycleCompleted
		r.Isolation = nil
		r.IsolationCopyRemoved = &IsolationCopyRemoved{Outcome: LifecycleCompleted, RemovedAt: removedAt}
		return nil
	}); err != nil {
		t.Fatalf("final end with removal: %v", err)
	}
	got, err := s.Load("sess-iso")
	if err != nil {
		t.Fatal(err)
	}
	if got.Isolation != nil || got.IsolationCopyRemoved == nil || got.IsolationCopyRemoved.Outcome != LifecycleCompleted {
		t.Fatalf("after removal: isolation %+v, marker %+v", got.Isolation, got.IsolationCopyRemoved)
	}
}

// Kept-copy presence table rules enforced at the write choke point.
func TestLifecycleIsolation1979_ValidationRefusesInconsistentFacts(t *testing.T) {
	cases := map[string]func(t *testing.T, r *LifecycleRecord){
		"empty repo": func(t *testing.T, r *LifecycleRecord) { r.Isolation = &IsolationCopy{} },
		"abbreviated base": func(t *testing.T, r *LifecycleRecord) {
			r.Isolation = &IsolationCopy{Repo: "work/p", BaseCommit: isoTestBase[:12]}
		},
		"check result without a binding": func(t *testing.T, r *LifecycleRecord) {
			r.Isolation = &IsolationCopy{Repo: "work/p", Changed: isoBool(false)}
		},
		"fetched branch without a binding": func(t *testing.T, r *LifecycleRecord) {
			r.Isolation = &IsolationCopy{Repo: "work/p", BranchFetched: true}
		},
		"fetch failure without a binding": func(t *testing.T, r *LifecycleRecord) {
			r.Isolation = &IsolationCopy{Repo: "work/p", FetchFailure: "copy unsafe"}
		},
		"fetched branch and fetch failure together": func(t *testing.T, r *LifecycleRecord) {
			c := isoBound(t)
			c.BranchFetched, c.FetchFailure = true, "copy unsafe"
			r.Isolation = c
		},
		"binding without base": func(t *testing.T, r *LifecycleRecord) {
			c := isoBound(t)
			c.BaseCommit = ""
			r.Isolation = c
		},
		"binding with relative path": func(t *testing.T, r *LifecycleRecord) {
			c := isoBound(t)
			c.Path = "children/sess-iso"
			r.Isolation = c
		},
		"folder and branch removed but kept": func(t *testing.T, r *LifecycleRecord) {
			c := isoBound(t)
			c.Changed, c.FolderRemoved, c.BranchRemoved = isoBool(false), true, true
			r.Isolation = c
		},
		"partial removal recorded as changed": func(t *testing.T, r *LifecycleRecord) {
			c := isoBound(t)
			c.Changed, c.FolderRemoved = isoBool(true), true
			r.Isolation = c
		},
		"partial removal without a recorded result": func(t *testing.T, r *LifecycleRecord) {
			c := isoBound(t)
			c.BranchRemoved = true
			r.Isolation = c
		},
		"marker together with a binding": func(t *testing.T, r *LifecycleRecord) {
			r.Isolation = isoBound(t)
			r.IsolationCopyRemoved = &IsolationCopyRemoved{Outcome: LifecycleCompleted, RemovedAt: time.Now()}
		},
		"marker with a non-final outcome": func(t *testing.T, r *LifecycleRecord) {
			r.IsolationCopyRemoved = &IsolationCopyRemoved{Outcome: LifecycleStopped, RemovedAt: time.Now()}
		},
		"marker without removed_at": func(t *testing.T, r *LifecycleRecord) {
			r.IsolationCopyRemoved = &IsolationCopyRemoved{Outcome: LifecycleFailed}
		},
	}
	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			s := newTestLifecycleStore(t)
			rec := isoTestRecord("sess-iso")
			set(t, rec)
			if err := s.Persist(rec); err == nil {
				t.Fatalf("Persist accepted %s", name)
			}
			if _, err := s.Load("sess-iso"); err == nil || !errors.Is(err, ErrLifecycleNotFound) {
				t.Fatalf("refused record was written (load err %v)", err)
			}
		})
	}
}

// A partial survivor is a valid recorded state (D3 row 10) and is not an
// intact checkout (S-1).
func TestLifecycleIsolation1979_PartialSurvivorIsRecorded(t *testing.T) {
	s := newTestLifecycleStore(t)
	rec := isoTestRecord("sess-iso")
	rec.State = LifecycleCompleted
	rec.Isolation = isoBound(t)
	rec.Isolation.Changed, rec.Isolation.FolderRemoved = isoBool(false), true
	if err := s.Persist(rec); err != nil {
		t.Fatalf("persist survivor: %v", err)
	}
	got, err := s.Load("sess-iso")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Isolation.Survivor() || !got.Isolation.Bound() || *got.Isolation.Changed {
		t.Fatalf("survivor record = %+v, want bound, survivor, changed=false", got.Isolation)
	}
	intact := isoBound(t)
	if intact.Survivor() {
		t.Fatal("an intact binding reported as a survivor")
	}
	var none *IsolationCopy
	if none.Bound() || none.Survivor() {
		t.Fatal("a nil isolation reported as bound or survivor")
	}
}

// Without isolation the disk record is unchanged: no new keys (D4 row 2).
func TestLifecycleIsolation1979_NoIsolationAddsNoKeys(t *testing.T) {
	raw, err := json.Marshal(isoTestRecord("sess-plain"))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"isolation"`, `"isolation_copy_removed"`} {
		if strings.Contains(string(raw), key) {
			t.Fatalf("non-isolated record carries %s: %s", key, raw)
		}
	}
}
