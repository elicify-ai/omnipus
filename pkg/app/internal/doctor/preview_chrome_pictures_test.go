// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package doctor

// RED tests — Office preview redesign #2054, lane B backend, stage 2, R2.10
// (design §3.1 doctor row + the Chief Architect's inline ruling 2026-12-03
// 13:13Z): doctor reports Chrome for document pictures ONLY when it is
// missing (WARN-PREVIEW-004), following doctor's warnings-only rule — no
// "available" line. The check stays offline and read-only like the rest of
// doctor: it classifies what the runtime's resolver can see (the ADR-052
// managed layout under $OMNIPUS_HOME) and never launches anything.
//
// Why "silent when found" is the contract and not a weakening: doctor prints
// only warnings and exits 1 when there are any (command.go::runDoctor), so a
// line saying Chrome is available would fail every healthy machine's doctor
// run. The healthy signal is NO Chrome-for-document-pictures warning at all —
// the absence test below pins the WARN-PREVIEW-004 line for the other arm.
//
// RED expectation (baseline f5fa94e1d): doctor's preview check knows only the
// LibreOffice/PDF-renderer rows — no warning mentions Chrome for document
// pictures, so every assertion below fails on the baseline. Fix pass 2 note:
// the earlier "reports available" row contradicted the ruling (it demanded a
// warning on a healthy machine); it is rewritten here to the ruling's shape.
//
// Traces to: R2.10 (with its inline ruling), S7 (absence reported on a
// machine without Chrome), design §3.1 stage 2–3 doctor row.

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// previewChromeCode is the warning code the ruling names for this line
// (R2.10's ruling: "doctor reports Chrome only when it is missing
// (WARN-PREVIEW-004)"), pinned as a literal so the row compiles against the
// spec text.
const previewChromeCode = "WARN-PREVIEW-004"

// chromePicturesWarnings filters doctor warnings down to the new line: the
// one that talks about Chrome and document pictures. The exact sentence is
// the implementer's wording (voice skill); this pin is the design row's
// subject matter, so the assertion matches on both terms.
func chromePicturesWarnings(warnings []warning) []warning {
	var matched []warning
	for _, w := range warnings {
		lower := strings.ToLower(w.message)
		if strings.Contains(lower, "chrome") && strings.Contains(lower, "document pictures") {
			matched = append(matched, w)
		}
	}
	return matched
}

// managedLayoutIsRuntimeTier says whether the managed-download layout is a
// place the runtime looks for Chrome on this machine. Chrome-for-testing
// ships a Linux build for amd64 only (browser installer.go::cftPlatform
// refuses linux/arm64), so there the managed layout is never scanned. A
// fixed platform fact, independent of the product under test.
func managedLayoutIsRuntimeTier() bool {
	return runtime.GOOS == "linux" && runtime.GOARCH == "amd64"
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
// under the ruling's code — the operator learns why document pictures might
// be missing.
func TestDoctor_ChromePicturesLine_ExistsAndReportsAbsence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	warnings := checkConfig(&config.Config{})
	matched := chromePicturesWarnings(warnings)
	require.Len(t, matched, 1, "doctor must carry exactly one Chrome-for-document-pictures line (R2.10); got %v", warnings)
	require.Equal(t, previewChromeCode, matched[0].code,
		"the absence line carries the ruling's WARN-PREVIEW-004 code (R2.10 ruling)")
	require.Contains(t, matched[0].message, "Chrome")
	require.Contains(t, matched[0].message, "document pictures")
	// S7: the absence is reported, not silently skipped — the line must say
	// the pictures are not available (any of the honest phrasings; it must
	// not read as if Chrome were present).
	require.True(t, containsAny(matched[0].message,
		[]string{"not available", "unavailable", "not installed", "missing", "absent", "no Chrome"}),
		"without Chrome the doctor line must report the absence (S7): %s", matched[0].message)
}

// TestDoctor_ChromePicturesLine_SilentWhenAvailableWithoutLaunching pins the
// other arm of R2.10's ruling and the read-only posture: with a Chrome binary
// seeded at the managed layout, doctor emits NO Chrome-for-document-pictures
// warning (doctor is warnings-only and exits 1 on any warning — a found-Chrome
// line would fail every healthy machine) and never runs the binary (the
// double leaves a marker file if launched).
func TestDoctor_ChromePicturesLine_SilentWhenAvailableWithoutLaunching(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	marker := filepath.Join(t.TempDir(), "chrome-was-launched.marker")
	bin := seedManagedChromeDouble(t, home, marker)

	cfg := &config.Config{}
	if !managedLayoutIsRuntimeTier() {
		// No managed download exists for this platform, so the runtime never
		// scans the managed layout here: point the documented
		// tools.browser.exec_path at the same double instead.
		cfg.Tools.Browser.ExecPath = bin
	}
	warnings := checkConfig(cfg)
	matched := chromePicturesWarnings(warnings)
	require.Empty(t, matched,
		"with a resolvable Chrome doctor must stay silent on this check (R2.10 ruling: report only "+
			"when missing, warnings-only doctor — an available line would exit 1 on a healthy machine); got %v", matched)

	_, err := os.Stat(marker)
	require.True(t, errors.Is(err, os.ErrNotExist), "doctor classified Chrome WITHOUT launching it (R2.10: offline, read-only) — the seeded double was executed (marker %s exists)", marker)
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
