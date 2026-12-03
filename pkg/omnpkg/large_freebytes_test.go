package omnpkg_test

// LJT-20, spec-large-files-jobs.md LJ-23 and DLJ-10: FreeBytes asks the
// operating system (a real call answers more than zero), and the free-space
// rule is "free >= 2 x content bytes", refused as insufficient_disk with
// needed_bytes and free_bytes. Runs on Linux CI and in windows-omnpkg-tests.

import (
	"errors"
	"math"
	"strconv"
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
	if _, err = omnpkg.FreeBytes(t.TempDir() + "/missing/folder"); err == nil {
		t.Fatal("FreeBytes of a missing folder must fail, not report a number")
	}
}

func TestLJFreeBytesEnsureBoundary(t *testing.T) {
	const content = 1000
	var free int64
	asked := ""
	restore := omnpkg.SetFreeBytesForTest(func(dir string) (int64, error) { asked = dir; return free, nil })
	defer restore()

	free = 2*content - 1
	err := omnpkg.EnsureFreeSpace("/data/backups", content)
	pe := ljPackageError(t, err, "insufficient_disk")
	if pe.Detail["needed_bytes"] != strconv.Itoa(2*content) || pe.Detail["free_bytes"] != strconv.Itoa(2*content-1) {
		t.Fatalf("details = %v, want needed_bytes 2000, free_bytes 1999", pe.Detail)
	}
	if asked != "/data/backups" {
		t.Fatalf("free space asked for %q, want the target folder", asked)
	}

	free = 2 * content
	if err = omnpkg.EnsureFreeSpace("/data/backups", content); err != nil {
		t.Fatalf("exactly 2 x content must pass: %v", err)
	}
	if err = omnpkg.EnsureFreeSpace("/data/backups", 0); err != nil {
		t.Fatalf("zero content must pass: %v", err)
	}

	// Twice a huge size does not wrap around to a small number.
	free = math.MaxInt64 - 1
	err = omnpkg.EnsureFreeSpace("/data/backups", math.MaxInt64/2+1)
	ljPackageError(t, err, "insufficient_disk")

	if err = omnpkg.EnsureFreeSpace("/data/backups", -1); err == nil {
		t.Fatal("negative content size must be refused")
	}
}

func TestLJFreeBytesSeamError(t *testing.T) {
	boom := errors.New("statfs failed")
	restore := omnpkg.SetFreeBytesForTest(func(string) (int64, error) { return 0, boom })
	defer restore()
	err := omnpkg.EnsureFreeSpace("/data", 10)
	if !errors.Is(err, boom) {
		t.Fatalf("a failing free-space call must be returned, got %v", err)
	}
}
