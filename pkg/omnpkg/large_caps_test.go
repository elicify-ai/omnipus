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
	if omnpkg.CapEntries != 50000 {
		t.Errorf("entries cap %d, want 50,000", omnpkg.CapEntries)
	}
	if omnpkg.CapManifestBytes != 32*1024*1024 {
		t.Errorf("manifest cap %d, want 32 MiB", omnpkg.CapManifestBytes)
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
	agentFile := omnpkg.EntryCapFor("omnipus/agents/a1/SOUL.md")
	if agentFile.MaxBytes != 1048576 || agentFile.Limit != "agent_file" {
		t.Fatalf("agent file cap = %+v, want 1 MiB agent_file", agentFile)
	}
	other := omnpkg.EntryCapFor("omnipus/other/x")
	if other.MaxBytes != omnpkg.CapDecodedBytes || other.Limit != "decoded" {
		t.Fatalf("unlisted prefix cap = %+v, want the decoded cap", other)
	}
	// The bare prefix itself is not an agent file.
	if bare := omnpkg.EntryCapFor("omnipus/agents/"); bare.Limit != "decoded" {
		t.Fatalf("bare prefix cap = %+v, want the decoded cap", bare)
	}

	restore := omnpkg.SetEntryCapForTest("omnipus/blob/", 512<<20, "lj_blob")
	got := omnpkg.EntryCapFor("omnipus/blob/one.bin")
	if got.MaxBytes != 512<<20 || got.Limit != "file" || got.Type != "lj_blob" {
		t.Fatalf("test row = %+v, want 512 MiB, limit file, type lj_blob", got)
	}
	// Longest prefix wins over the agent row.
	restoreInner := omnpkg.SetEntryCapForTest("omnipus/agents/a1/big/", 7, "lj_inner")
	if inner := omnpkg.EntryCapFor("omnipus/agents/a1/big/x"); inner.MaxBytes != 7 || inner.Type != "lj_inner" {
		t.Fatalf("longest prefix did not win: %+v", inner)
	}
	if outer := omnpkg.EntryCapFor("omnipus/agents/a1/SOUL.md"); outer.Limit != "agent_file" {
		t.Fatalf("agent row changed by an unrelated test row: %+v", outer)
	}
	restoreInner()
	restore()
	if after := omnpkg.EntryCapFor("omnipus/blob/one.bin"); after.Limit != "decoded" {
		t.Fatalf("restore left the test row in place: %+v", after)
	}
}
