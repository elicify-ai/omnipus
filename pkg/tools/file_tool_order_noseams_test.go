//go:build !windows && !s1seams

package tools

import "testing"

func TestFilePathKey_NormalizesCaseAndUnicode(t *testing.T) {
	t.Helper()
	t.Fatal("BLOCKED: tools.FilePathKey needs the s1seams file lock seam — required by spec Files and notes / CA ruling point 5")
}

func TestFileToolOrder_OverwriteOffSingleWinner(t *testing.T) {
	t.Helper()
	t.Fatal("BLOCKED: deterministic overwrite-off contenders need the s1seams file change lock seam — required by spec B4")
}

func TestFileToolOrder_CancellationWhileWaiting(t *testing.T) {
	t.Helper()
	t.Fatal("BLOCKED: cancellation while waiting needs the s1seams file change lock seam — required by spec B4")
}

func TestFileToolOrder_WaiterWhoseRealPathChangedRefused(t *testing.T) {
	t.Helper()
	t.Fatal("BLOCKED: a waiter whose real path changed needs the s1seams file change lock seam — required by spec B4 / CA ruling point 5")
}

func TestFileToolOrder_CollisionBindsProductionLock(t *testing.T) {
	t.Helper()
	t.Fatal("BLOCKED: the production stripe collision proof needs tools.FilePathKey and the s1seams lock seam — required by spec B4")
}
