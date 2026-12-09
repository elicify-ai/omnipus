package omnpkg_test

// LJT-17 (caps part), spec-large-files-jobs.md LJ-21 and DLJ-8: one cap table
// with the proposed bundle-wide numbers (Q-LJ-1 A), per-prefix entry caps
// where the longest prefix wins, and a test-only row that is removed again.

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestLJCapsBundleWide(t *testing.T) {
	// Numbers from the spec's Caps table (proposed, Q-LJ-1 A).
	if omnpkg.CapBundleBytes != 8589934592 {
		t.Errorf("bundle cap %d, want 8 GiB", omnpkg.CapBundleBytes)
	}
	if omnpkg.CapDecodedBytes != 32*1024*1024*1024 {
		t.Errorf("decoded cap %d, want 32 GiB", omnpkg.CapDecodedBytes)
	}
	// Founder Q3 A (3 Dec 2026, 18:27Z): 250,000 entries per export.
	if omnpkg.CapEntries != 250000 {
		t.Errorf("entries cap %d, want 250,000", omnpkg.CapEntries)
	}
	// CA ruling 36 (3 Dec 2026), option A with founder Q3 A: 128 MiB.
	if omnpkg.CapManifestBytes != 128*1024*1024 {
		t.Errorf("manifest cap %d, want 128 MiB", omnpkg.CapManifestBytes)
	}
	// Base S6 and DLJ-3: 1 MiB per in-memory capture, 8 MiB per run.
	if omnpkg.CaptureMemoryFileMax != 1048576 || omnpkg.CaptureMemoryBudget != 8388608 {
		t.Errorf("capture memory rule %d/%d, want 1 MiB per file and 8 MiB per run",
			omnpkg.CaptureMemoryFileMax, omnpkg.CaptureMemoryBudget)
	}
	// Base r7 U2f, named limit L-V: 5,000 parts per item, 20,000 per import.
	if omnpkg.UndoPartsPerItem != 5000 || omnpkg.UndoPartsPerImport != 20000 {
		t.Errorf("undo part limits %d/%d, want 5,000 and 20,000",
			omnpkg.UndoPartsPerItem, omnpkg.UndoPartsPerImport)
	}
}

func TestLJCapsEntryLookup(t *testing.T) {
	agentFile := omnpkg.CapForElement(omnpkg.ElementTypeAgent)
	if agentFile.MaxBytes != 1048576 || agentFile.Limit != "agent_file" {
		t.Fatalf("agent file cap = %+v, want 1 MiB agent_file", agentFile)
	}
	other := omnpkg.CapForElement("lj_unregistered")
	if other.MaxBytes != omnpkg.CapDecodedBytes || other.Limit != "decoded" {
		t.Fatalf("unregistered type cap = %+v, want the decoded cap", other)
	}

	restore := omnpkg.SetKindCapForTest("lj_blob", "omnipus/blob/", 512<<20)
	got := omnpkg.CapForElement("lj_blob")
	if got.MaxBytes != 512<<20 || got.Limit != "file" || got.Type != "lj_blob" {
		t.Fatalf("test row = %+v, want 512 MiB, limit file, type lj_blob", got)
	}
	if outer := omnpkg.CapForElement(omnpkg.ElementTypeAgent); outer.Limit != "agent_file" {
		t.Fatalf("agent row changed by an unrelated test row: %+v", outer)
	}
	restore()
	if after := omnpkg.CapForElement("lj_blob"); after.Limit != "decoded" {
		t.Fatalf("restore left the test row in place: %+v", after)
	}
}
