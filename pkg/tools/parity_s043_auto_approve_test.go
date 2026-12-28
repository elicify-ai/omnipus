// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

// Browser parity spec #2306, FR-043 / S-043.3: the Auto-approve classification
// of the four tools FR-043 names.
//
// Oracle: docs/internal/specs/browser-agent-parity-spec.md, FR-043:
// "Therefore browser_upload_file, browser_evaluate, browser_login and
// browser_steps belong to the class AutoRuns in pkg/tools/auto_approve.go
// (the first two are AutoAsks today)."
package tools

import (
	"testing"
)

// TestParity_S043_3_AutoApproveClassOfTheFourIsRuns pins the class of the
// four tools FR-043 names, by exact equality — AutoRunsIfArgs (the class a
// wrong edit might reach for, since browser_screenshot carries it) must not
// pass: none of the four takes a workspace-path condition. With Auto-approve
// on, none of them asks; that is the whole of FR-043.
//
// Fails today: browser_upload_file and browser_evaluate are AutoAsks
// (FR-043 says "the first two are AutoAsks today"), and browser_login /
// browser_steps have no table entry at all, so the zero value AutoAsks
// answers for them.
func TestParity_S043_3_AutoApproveClassOfTheFourIsRuns(t *testing.T) {
	for _, name := range []string{"browser_upload_file", "browser_evaluate", "browser_login", "browser_steps"} {
		if got := AutoApproveClassOf(name); got != AutoRuns {
			t.Errorf("AutoApproveClassOf(%q) = %s, want runs (FR-043: with Auto-approve on none of the four asks)", name, got)
		}
	}
}
