//go:build s1seams

package gateway

// resource_incident_warn_test.go — FR-L2-7 (landing-2 spec §5; main spec
// §14.3's dated line, Chief Architect 2 Dec 21:40Z; D73; S-109; §6
// resources_low row whose incident keys are `resources:memory` /
// `resources:disk`).
//
// The oracle: a resource incident logs WARN "resource incident started"
// (`kind`, `resource`) when it opens and WARN "resource incident ended"
// (`kind`, `resource`, duration) when it resolves — NO provider fields. The
// disk incident is fed by the D73 disk observer, not by polling: a no-space
// failure of a write under the data folder opens `resources:disk` (repeats
// update the same entry), the next successful observed write resolves it,
// and the notification and preference stores' own writes
// (`<data>/notifications/`) are excluded in BOTH directions — they neither
// open nor resolve it, so the incident's own bookkeeping can never trigger
// or clear it. While the store cannot write either, the `resources_low`
// centre entry cannot be saved: one ERROR is logged and no centre entry is
// made (S-109, §8.2).
//
// The kind/resource VALUES are not individually pinned by the spec (only the
// field names and the incident identity `resources:disk` are), so the line
// asserts pin the message, the field names, the resource name and the
// absence of provider fields — the tightest spec-derivable oracle. RED: the
// s1seams compile gate (see incident_state_machine_test.go's header).
package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/notifications"
)

// resourceWarnLines returns the captured log lines carrying one WARN message.
// The file log is zerolog JSON ("message" key carries the text, written by
// logger.EnableFileLogging), so the level and field names are pinned as JSON
// keys.
func resourceWarnLines(t *testing.T, readLog func() string, msg string) []string {
	t.Helper()
	var lines []string
	for _, ln := range strings.Split(readLog(), "\n") {
		if strings.Contains(ln, msg) {
			lines = append(lines, ln)
		}
	}
	return lines
}

func TestIncidentTracker_ResourceDiskWarnLinesAndStoreExclusions(t *testing.T) {
	f := newTrackerFixtureIn(t, []string{"rd"}, "", true)
	f.al.SetTurnWaitBudget(time.Millisecond)
	logs := captureTrackerLog(t)

	enospc := func(string, []byte) error {
		return os.NewSyscallError("write", syscall.ENOSPC)
	}
	started := func() []string {
		return resourceWarnLines(t, logs, "resource incident started")
	}
	ended := func() []string {
		return resourceWarnLines(t, logs, "resource incident ended")
	}
	// errorLines counts the log's ERROR-level lines. The fixture runs no
	// turns, so the only expected ERROR source is the tracker's failed
	// resources_low save (S-109's "one ERROR is logged").
	errorLines := func() []string {
		var lines []string
		for _, ln := range strings.Split(logs(), "\n") {
			if strings.Contains(ln, `"level":"error"`) {
				lines = append(lines, ln)
			}
		}
		return lines
	}
	// dataWrite probes a session-style write under the data folder — never
	// under <data>/notifications/ (§14.3: only writes under the data folder
	// count, and the notification/preference stores are excluded).
	dataWrite := func() error {
		return fileutil.WriteFileAtomic(filepath.Join(f.home, "session-write-probe.json"), []byte(`{"probe":true}`), 0o600)
	}
	// storeWrite is a notification-store write — the excluded class.
	storeWrite := func() error {
		_, err := f.store.Create(notifications.Notification{
			Recipient:   "tracker-owner",
			Type:        "approval_requested",
			Title:       "disk-exclusion probe",
			Severity:    "needs_you",
			CreatedAtMs: time.Now().UnixMilli(),
		})
		return err
	}

	// A no-space failure under the data folder opens resources:disk and logs
	// the WARN with kind and resource — no provider fields.
	restore := fileutil.SetWriteFaultForTest(enospc)
	require.Error(t, dataWrite(), "fixture: the faulted write fails with no space")
	require.Eventually(t, func() bool { return len(started()) >= 1 }, 10*time.Second, 10*time.Millisecond,
		"FR-L2-7 / §14.3: the no-space failure opens resources:disk and logs WARN 'resource incident started'")
	require.Len(t, started(), 1, "§14.3: one started line for the one incident")
	startLine := started()[0]
	for _, want := range []string{`"level":"warn"`, `"kind":`, `"resource":`, "disk"} {
		assert.Contains(t, startLine, want,
			"FR-L2-7: the started line names the kind and the resource (resources:disk)")
	}
	assert.NotContains(t, startLine, "provider",
		"FR-L2-7 / §14.3: a resource incident line has no provider fields")

	// S-109: the resources_low entry cannot be saved while the store cannot
	// write either — one ERROR is logged and no centre entry is made.
	f.drain(t)
	assert.Empty(t, f.createdOf("resources_low"),
		"S-109 / §8.2: the disk incident's own centre entry is not made while the store cannot write")
	require.Eventually(t, func() bool { return len(errorLines()) >= 1 }, 10*time.Second, 10*time.Millisecond,
		"S-109: one ERROR is logged for the failed save — log:\n%s", logs())

	// A repeated no-space failure only updates the same incident — no second
	// started line. The 300 ms pause lets the observer's queue drain before
	// the negative count (the same pattern the D64 controls use).
	require.Error(t, dataWrite())
	time.Sleep(300 * time.Millisecond)
	assert.Len(t, started(), 1,
		"§14.3: a repeated no-space failure updates the same entry — it logs no second started line")

	// Exclusion, resolving direction: a SUCCESSFUL notification-store write
	// must not resolve the open incident.
	restore()
	require.NoError(t, storeWrite(), "fixture: the store write succeeds once the fault is lifted")
	time.Sleep(300 * time.Millisecond)
	assert.Empty(t, ended(),
		"§14.3: notification-store writes are excluded from resolving the disk incident")

	// Exclusion, opening direction: a FAILED notification-store write
	// neither opens a second incident nor resolves the first.
	restoreNoSpace := fileutil.SetWriteFaultForTest(enospc)
	require.Error(t, storeWrite(), "fixture: the faulted store write fails with no space")
	time.Sleep(300 * time.Millisecond)
	assert.Len(t, started(), 1,
		"§14.3: a failed notification-store write neither opens a second incident nor resolves the first")
	assert.Empty(t, ended(),
		"§14.3: a failed notification-store write does not resolve the open incident")
	restoreNoSpace()

	// Resolution: the next successful observed write under the data folder
	// resolves resources:disk — WARN 'resource incident ended' with the
	// duration, still without provider fields.
	require.NoError(t, dataWrite(), "fixture: the probe write succeeds")
	require.Eventually(t, func() bool { return len(ended()) >= 1 }, 10*time.Second, 10*time.Millisecond,
		"§14.3 / FR-L2-7: the next successful observed write resolves resources:disk")
	require.Len(t, ended(), 1, "§14.3: one ended line for the one resolution")
	endLine := ended()[0]
	for _, want := range []string{`"level":"warn"`, `"kind":`, `"resource":`, "disk", "duration"} {
		assert.Contains(t, endLine, want,
			"FR-L2-7: the ended line names the kind and the resource and carries the duration (DOC-10 renders it duration_ms, §14.3's dated line says duration — the spec pins the field, not one spelling)")
	}
	assert.NotContains(t, endLine, "provider",
		"FR-L2-7 / §14.3: a resource incident line has no provider fields")

	// D73: no polling — after the transition the counts freeze; nothing
	// observes anything on its own.
	time.Sleep(300 * time.Millisecond)
	assert.Len(t, started(), 1, "D73: no polling — the open count is stable")
	assert.Len(t, ended(), 1, "D73: no polling — the resolved count is stable")
}
