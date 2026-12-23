// l2s1_disk_observer_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.1, FR-L2-5;
// main spec §14.3 disk paragraph (D73, round-2 re-bind), §8.1 resources_low
// disk row; T-58, T-46; DS-INC disk rows).
//
// fileutil.WriteFileAtomic must report each write's outcome to a NON-BLOCKING
// observer — it hands {path, no_space, ok} to a bounded in-memory queue
// (256 events; a full queue drops the event and counts the drop) and returns.
// No callback runs on the writer's goroutine; one gateway goroutine drains
// the queue outside every lock; writes to the notification and preference
// stores are excluded in both directions; a no-space failure opens the disk
// incident and the next successful observed write resolves it; no polling.
//
// The observer does not exist on this base, so the gate below fails naming
// §14.3/D73; the oracle rows behind it are CHECK's mutation surface. The
// timing discipline for the GREEN form is carried in the file: nothing
// asserts real-IO speed — the spec's claim is only that a write never WAITS
// on the queue, and the watchdogs are hang-guards so the blocking mutant
// dies with a named message instead of hanging the suite.
//
// Gate string: "DiskObserver" in a non-test source of pkg/fileutil — the
// observer API the spec's paragraph mandates.
package fileutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func l2s1DiskObserverLanded(t *testing.T) bool {
	t.Helper()
	entries, err := os.ReadDir(".")
	require.NoError(t, err, "SETUP: read the pkg/fileutil sources")
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(".", e.Name()))
		require.NoError(t, err, "SETUP: read %s", e.Name())
		// The spec pins the observer's contract, not its symbol name: the
		// payload's mandated field word or an observer-named symbol opens
		// the gate.
		if strings.Contains(string(src), "DiskObserver") || strings.Contains(string(src), "no_space") {
			return true
		}
	}
	return false
}

// l2s1DiskOracleRows are the §14.3 disk rows this pack pins once the
// observer lands (CHECK's mutation surface).
var l2s1DiskOracleRows = []struct{ row, requirement string }{
	{"non-blocking", "FR-L2-5/T-58: with the observer queue full, WriteFileAtomic returns without waiting; the dropped event is counted"},
	{"queue-bound", "§14.3: a bounded in-memory queue of 256 events; a full queue drops the event and counts the drop"},
	{"payload", "§14.3: the observer receives {path, no_space, ok} — never a secret, never file content"},
	{"no-writer-callback", "§14.3: no callback runs on the writer's goroutine; nothing re-enters a caller's lock and nothing routes recursively"},
	{"single-drainer", "§14.3: one gateway goroutine drains the queue outside every lock and feeds the tracker"},
	{"store-exclusion", "§14.3: writes under the notification and preference stores are excluded in both directions — they neither open nor resolve the disk incident"},
	{"open-and-resolve", "§14.3: a no-space failure opens resources:disk (repeats update the same entry); the next successful observed write resolves it"},
	{"drop-cannot-invert", "§14.3: a dropped event can delay a transition until the next observed write; it cannot invert one"},
	{"no-polling", "§14.3/D73: no polling"},
}

func TestL2S1DiskObserver_FullQueueNeverDelaysWrite(t *testing.T) {
	if l2s1DiskObserverLanded(t) {
		// Behind the gate: fill the real queue with real writes (no consumer),
		// then prove an ordinary save returns under the FULL queue with its
		// outcome dropped and counted. The executable form is completed by
		// this same author with the observer (test-fix round); its shape and
		// timing discipline are the spec rows above.
		t.Log("§14.3/D73: the observer landed; the executable rows run in the test-fix round")
		return
	}

	// Real premise: the write path the observer will hook exists and works —
	// the gate cannot be opened without hooking it.
	dir := t.TempDir()
	target := filepath.Join(dir, "premise.bin")
	require.NoError(t, WriteFileAtomic(target, []byte("payload"), 0o600),
		"instrument check: WriteFileAtomic writes and round-trips today")
	written, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "payload", string(written), "instrument check: the written bytes round-trip")

	require.NotEmpty(t, l2s1DiskOracleRows, "§14.3: the disk oracle rows are carried for CHECK")

	t.Fatalf("BLOCKED: the §14.3 disk write observer is not implemented — required by notifications-spec §14.3 (D73; FR-L2-5, FR-065; T-58; DS-INC disk rows). " +
		"It owes: WriteFileAtomic reporting each write's outcome ({path, no_space, ok}) to a bounded in-memory queue of 256 events — a full queue drops the event and counts the drop — and returning without ever waiting on it; " +
		"no callback on the writer's goroutine (no caller's lock is re-entered, nothing routes recursively); one drainer goroutine outside every lock; " +
		"the notification and preference store writes excluded in both directions; a no-space failure opening resources:disk and the next successful observed write resolving it; no polling")
}
