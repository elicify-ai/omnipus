//go:build windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPlanResumeRestore_ResumeJunction(t *testing.T) {
	f := newPlanRestore(t, false)
	other := planRestoreOtherFolder(t)
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Dir(f.target), other).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	f.checkOtherFolder(t, other)
}
