// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package doctor

// RED tests — Office preview redesign #2054, lane B backend, stage 2, R2.10
// (design §3.1 doctor row): omnipus doctor gains a "Chrome available for
// document pictures" line. The line stays offline and read-only like the rest
// of doctor: it classifies what the runtime's resolver can see (the ADR-052
// managed layout under $OMNIPUS_HOME) and never launches anything.
//
// RED expectation (baseline f5fa94e1d): doctor's preview check knows only the
// LibreOffice/PDF-renderer rows — no warning mentions Chrome for document
// pictures, so every assertion below fails on the baseline.
//
// Traces to: R2.10, S7 (absence reported on a machine without Chrome),
// design §3.1 stage 2–3 doctor row.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// chromePicturesWarnings filters doctor warnings down to the new line: the
// one that talks about Chrome and document pictures. The exact sentence is
// the implementer's wording (voice skill); this pin is the design row's
// subject matter, so the assertion matches on both terms.
func chromePicturesWarnings(warnings []warning) []string {
	var matched []string
	for _, w := range warnings {
		lower := strings.ToLower(w.message)
		if strings.Contains(lower, "chrome") && strings.Contains(lower, "document pictures") {
			matched = append(matched, w.message)
		}
	}
	return matched
}

// seedManagedChromeDouble writes an executable shell-script double at the
// managed-install layout the browser package resolves on Linux
// (installer.go::findInstalledBinary over <home>/browser/chromium). It writes
// markerPath if anything ever runs it — doctor must not.
func seedManagedChromeDouble(t *testing.T, home, markerPath string) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("posix shell-script browser double (linux managed layout)")
	}
	bin := filepath.Join(home, "browser", "chromium", "131.0.6778.108", "chrome-linux64", "chrome")
	require.NoError(t, os.MkdirAll(filepath.Dir(bin), 0o755))
	require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\n touch '"+markerPath+"'\nexit 0\n"), 0o755))
	return bin
}

// TestDoctor_ChromePicturesLine_ExistsAndReportsAbsence pins R2.10/S7: on a
// machine where no Chrome can be classified, doctor says so on the new line
// — the operator learns why document pictures might be missing.
func TestDoctor_ChromePicturesLine_ExistsAndReportsAbsence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	warnings := checkConfig(&config.Config{})
	matched := chromePicturesWarnings(warnings)
	require.Len(t, matched, 1, "doctor must carry exactly one Chrome-for-document-pictures line (R2.10); got %v", warnings)
	require.Contains(t, matched[0], "Chrome")
	require.Contains(t, matched[0], "document pictures")
	// S7: the absence is reported, not silently skipped — the line must say
	// the pictures are not available (any of the honest phrasings; it must
	// not read as if Chrome were present).
	require.True(t, containsAny(matched[0],
		[]string{"not available", "unavailable", "not installed", "missing", "absent", "no Chrome"}),
		"without Chrome the doctor line must report the absence (S7): %s", matched[0])
}

// TestDoctor_ChromePicturesLine_ReportsAvailableWithoutLaunching pins the
// other classification arm and the read-only posture: with a Chrome binary
// seeded at the managed layout, doctor reports it available for document
// pictures — and never runs it (the double leaves a marker file if launched).
func TestDoctor_ChromePicturesLine_ReportsAvailableWithoutLaunching(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	marker := filepath.Join(t.TempDir(), "chrome-was-launched.marker")
	seedManagedChromeDouble(t, home, marker)

	warnings := checkConfig(&config.Config{})
	matched := chromePicturesWarnings(warnings)
	require.Len(t, matched, 1, "doctor must carry exactly one Chrome-for-document-pictures line (R2.10); got %v", warnings)
	require.Contains(t, matched[0], "available", "with a resolvable Chrome the doctor line must report it available: %s", matched[0])

	_, err := os.Stat(marker)
	require.True(t, os.IsNotExist(err), "doctor classified Chrome WITHOUT launching it (R2.10: offline, read-only) — the seeded double was executed (marker %s exists)", marker)
}

func containsAny(s string, needles []string) bool {
	lower := strings.ToLower(s)
	for _, want := range needles {
		if strings.Contains(lower, strings.ToLower(want)) {
			return true
		}
	}
	return false
}
