//go:build windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRestoreCommit_HistoryJunction(t *testing.T) {
	work, other, hash := restoreHistories(t)
	junction := filepath.Join(work, ".git")
	restoreOK(t, os.RemoveAll(junction))
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, filepath.Join(other, ".git")).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	assertOwnHistory(t, work, hash)
}
