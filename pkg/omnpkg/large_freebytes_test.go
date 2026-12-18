package omnpkg_test

// LJT-20, spec-large-files-jobs.md r2 LJ-23 and DLJ-10: FreeBytes asks the
// operating system (a real call answers more than zero, a missing folder is
// an error), and the test seam replaces and restores it. The admission rule
// itself is the ledger's (large_ledger_test.go). Runs on Linux CI and in
// windows-omnpkg-tests.

import (
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestLJFreeBytesReal(t *testing.T) {
	free, err := omnpkg.FreeBytes(t.TempDir())
	if err != nil {
		t.Fatalf("FreeBytes: %v", err)
	}
	if free <= 0 {
		t.Fatalf("FreeBytes = %d, want > 0 on a real folder", free)
	}
	if _, err = omnpkg.FreeBytes(filepath.Join(t.TempDir(), "missing", "folder")); err == nil {
		t.Fatal("FreeBytes of a missing folder must fail, not report a number")
	}
}

func TestLJFreeBytesSeam(t *testing.T) {
	dir := t.TempDir()
	asked := ""
	restore := omnpkg.SetFreeBytesForTest(func(d string) (int64, error) { asked = d; return 1234, nil })
	got, err := omnpkg.FreeBytes(dir)
	if err != nil || got != 1234 || asked != dir {
		t.Fatalf("seam: got %d err %v asked %q", got, err, asked)
	}
	restore()
	asked = ""
	if _, err = omnpkg.FreeBytes(dir); err != nil {
		t.Fatalf("real call after restore: %v", err)
	}
	if asked != "" {
		t.Fatal("the seam was still called after restore")
	}
}
