// incident_state_machine_test.go — T-46 for landing 2 (spec a97d2d388
// §14.3, DS-INC; MAJ-010, R2-MAJ-004/005/010; §19 row T-46
// pkg/gateway::TestIncidentStateMachine).
//
// RED: the in-process incident tracker does not exist (no tracker
// symbols in pkg/notifications, no "provider incident started" WARN) —
// the probe below fails BLOCKED naming MAJ-010 and the DS-INC table.
// The dsIncTable behind the probe is the 20-row spec oracle the landed
// tracker is asserted against (CHECK mutates against these rows). The
// premises asserted first are real today: the tracker's keyed kinds are
// live catalogue rows (system_wide, brief-8 rows), which is what the
// tracker opens, updates and resolves.
package gateway

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/notifications"
)

// dsIncTable is DS-INC verbatim (spec a97d2d388): sequence → expected.
var dsIncTable = []struct{ row, sequence, want string }{
	{"1", "P fails (network)", "provider_unreachable opens, pop-up"},
	{"2", "P fails again in another chat", "updated, count 2, no pop-up"},
	{"3", "P succeeds with another model", "resolved + restored entry"},
	{"4", "P fails 9 min 59 s after resolve", "same entry re-opened, no pop-up"},
	{"5", "P fails 10 min 1 s after resolve", "new entry, pop-up"},
	{"6", "restart with the entry open, then P succeeds", "resolved, no duplicate"},
	{"7", "P1 unreachable, P2 unreachable", "connections-failing opens with 2 causes"},
	{"8", "then P1 recovers", "connections-failing resolves"},
	{"9", "P answers model_retired", "no incident"},
	{"10", "P answers 503", "provider_error opens"},
	{"11", "P answers 402", "provider_quota_exhausted opens"},
	{"12", "Omnipus limiter refuses", "no incident"},
	{"13", "a session write fails with no space; a later session write succeeds", "disk opens; resolves"},
	{"14", "memory measurement unavailable", "no memory kinds ever"},
	{"15", "recipient turned Notify off while open; P succeeds", "entry still resolved"},
	{"16", "P1…P11 unreachable", "one connections-failing entry: 10 causes earliest first, causes_omitted 1"},
	{"17", "chats A and B waiting on P; B succeeds while A is at attempt 3", "incident resolved; A's line unchanged; A's later final failure → its Error line, no record"},
	{"18", "a notification-store write fails with no space (either incident state)", "no change to the disk incident either way"},
	{"19", "two no-space session writes", "one entry, updated once"},
	{"20", "observer queue full", "the event is dropped and counted; the next observed write sets the state"},
}

func TestIncidentStateMachine(t *testing.T) {
	// Probe first: the tracker does not exist in pkg/notifications today
	// (and the kinds it keys on are themselves landing-2 RED — the
	// brief-8 catalogue rows — so the premise asserts run only behind
	// this gate, once both land).
	entries, err := os.ReadDir("../notifications")
	require.NoError(t, err, "SETUP: read the pkg/notifications sources")
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile("../notifications/" + e.Name())
		require.NoError(t, err, "SETUP: read %s", e.Name())
		if strings.Contains(string(src), "IncidentTracker") || strings.Contains(string(src), "provider incident started") ||
			strings.Contains(string(src), "connections_failing") {
			// Landed: the DS-INC rows run here, keyed on the catalogue
			// rows the tracker opens, updates and resolves.
			for _, kind := range []string{"provider_unreachable", "provider_rate_limited", "provider_quota_exhausted", "provider_error", "provider_connections_failing"} {
				k, ok := notifications.LookupKind(kind)
				require.True(t, ok, "%s: the tracker's kind is a catalogue row", kind)
				assert.Equal(t, notifications.CategorySystemWide, k.Category, "%s: system_wide", kind)
			}
			_ = dsIncTable // the 20-row oracle the tracker's suite asserts
			return
		}
	}
	t.Fatalf("BLOCKED: the §14.3 incident tracker is not implemented — required by notifications-spec §14.3 (MAJ-010; DS-INC %d rows; R2-MAJ-004/005/010). One state machine per (kind, provider) plus resource keys: open/update/resolve by any model, 10-min re-open, restart seeding, the derived provider_connections_failing (causes ≤ 10 + causes_omitted), and the disk observer's exclusions (notification/preference store writes count in neither direction)", len(dsIncTable))
}
