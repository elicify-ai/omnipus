// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gitevidence

// #1979: a copy that could only be partly removed must say so. With a
// complete copy the branch lives inside the folder, so the only survivor is a
// partly removed folder (spec presence table, "removal failed partway"): the
// engine reports the folder as not removed, names what remains, leaves it in
// place and retries nothing.
//
// The rig is a read-only folder inside the copy, ignored by a rule the base
// has, so the copy is still clean.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// pmRowStuckCopy is a clean engine-made copy holding one file that cannot be
// deleted.
func pmRowStuckCopy(t *testing.T) (ignRowShape, string) {
	t.Helper()
	rig := ignRowCopy(t, "stuck-pm1979/\n")
	stuck := filepath.Join(rig.copy, "stuck-pm1979")
	rigCPMkdir(t, stuck)
	inner := filepath.Join(stuck, "inner.txt")
	rigCPWrite(t, inner, "x", 0o644)
	if err := os.Chmod(stuck, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o755) })
	if probe := os.WriteFile(filepath.Join(stuck, "probe"), nil, 0o644); probe == nil {
		t.Fatal("PRECONDITION: this user can write into a read-only folder, so the removal cannot be made to fail")
	}
	return rig, inner
}

func pmRowAssertSurvivor(t *testing.T, rig ignRowShape, inner string) {
	t.Helper()
	res, err := RemoveChildCopy(context.Background(), rig.src, rig.copy, rig.branch, rig.base)
	if err == nil {
		t.Fatalf("a removal that could not finish reported no error (result %+v)", res)
	}
	if !strings.Contains(err.Error(), "stuck-pm1979") {
		t.Errorf("the error does not name what remains: %v", err)
	}
	if res.FolderRemoved || res.BranchRemoved {
		t.Errorf("result = %+v, want nothing reported as removed", res)
	}
	if _, statErr := os.Lstat(inner); statErr != nil {
		t.Errorf("the file that could not be deleted is gone: %v", statErr)
	}
	if err := os.Chmod(filepath.Dir(inner), 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	if _, statErr := os.Lstat(inner); statErr != nil {
		t.Errorf("the remains were removed by a later retry: %v", statErr)
	}
}

// The clean path: no end-of-run fetch happened, so the project has no branch.
func TestIsolationCopyRemovePartial_SurvivorFolderNamedOnCleanPath(t *testing.T) {
	rig, inner := pmRowStuckCopy(t)
	pmRowAssertSurvivor(t, rig, inner)
	if rigCPSourceHasBranch(t, rig.src, rig.branch) {
		t.Errorf("the project gained branch %s on the clean path", rig.branch)
	}
}

// After an earlier successful fetch (a continued helper): the same survivor.
func TestIsolationCopyRemovePartial_SurvivorFolderNamedAfterEarlierFetch(t *testing.T) {
	rig, inner := pmRowStuckCopy(t)
	ignRowFetch(t, rig)
	pmRowAssertSurvivor(t, rig, inner)
}
