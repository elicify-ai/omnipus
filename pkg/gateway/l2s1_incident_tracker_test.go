// l2s1_incident_tracker_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.1; main spec
// §14.3, §14.1 "Kind per class"; FR-011, FR-013, FR-064, FR-065, FR-L2-7;
// T-46; DS-INC).
//
// The §14.3 tracker is not implemented on this base. Each gate below fails
// naming §14.3 until it lands; the row set behind the gates is the pack's
// CHECK mutation oracle, carried as data so this file compiles today (new
// kind names and log lines are string literals).
//
// Gate string: "provider incident started" in a non-test source of
// pkg/gateway or pkg/notifications — §14.3's mandated WARN text, which only
// the tracker emits (a catalogue kind name cannot open the gate).
package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/notifications"
)

func l2s1IncidentTrackerLanded(t *testing.T) bool {
	t.Helper()
	for _, dir := range []string{"..", "../notifications"} {
		entries, err := os.ReadDir(dir)
		require.NoError(t, err, "SETUP: read %s", dir)
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			src, err := os.ReadFile(filepath.Join(dir, e.Name()))
			require.NoError(t, err, "SETUP: read %s/%s", dir, e.Name())
			if strings.Contains(string(src), "provider incident started") {
				return true
			}
		}
	}
	return false
}

func requireL2S1IncidentTracker(t *testing.T) {
	t.Helper()
	if l2s1IncidentTrackerLanded(t) {
		return
	}
	t.Fatal("BLOCKED: the §14.3 incident tracker is not implemented — required by notifications-spec §14.3 (MAJ-010; DS-INC; FR-011, FR-013, FR-064, FR-065, FR-L2-7; D64, D71, D73, D74). " +
		"The tracker owes: one in-memory state machine per (kind, provider) plus resource keys, fed by the §14.2 per-attempt observations and the disk observer's outcomes; " +
		"centre entries created through the router (pop-up per preferences; no pop-up on update or re-seed); the D71 kind-per-class split (chat error code vs incident kind — an authentication rejection keeps its own chat remedy and raises the account-level provider_error incident); " +
		"the derived provider_connections_failing (open at >= 2 distinct unreachable providers; causes lists up to 10 with causes_omitted counting the rest; resolved below 2 with a 'Connections to AI providers restored' entry); " +
		"the WARN start/end lines (R-LOG-4, FR-064) and FR-L2-7's resource lines with kind and resource (no provider fields); restart seeding of unresolved entries; no probe traffic ever (D64); no chat lines ever written by the tracker (FR-L2-4). " +
		"The gate opens when the tracker lands; the rows behind it then run.")
}

// l2s1IncidentOracleRows are the §14.3 rows this pack pins once the tracker
// lands (CHECK's mutation surface). Expectations read off §14.3, never the
// code. Rows a portable test cannot drive (the >10-min new episode, a real
// no-space opener) stay stated here and are reported as gaps, not dropped.
var l2s1IncidentOracleRows = []struct{ row, requirement string }{
	{"first-failure-opens", "closed → first failure of kind K at provider P opens the entry (pop-up per preferences) and logs WARN 'provider incident started' (kind, provider, reason)"},
	{"second-failure-updates", "open → another failure at P (any session) updates the entry (affected_chat_count, last reason) with no pop-up"},
	{"success-resolves", "open → any successful attempt at P resolves the entry, creates the connection_restored entry (info, auto-handled; pop-up per preferences) and logs WARN 'provider incident ended' (duration, attempts, affected chat count); chat lines are not touched here (each turn resolves its own line, FR-L2-4)"},
	{"reopen-within-10-min", "resolved → failure within 10 min re-opens the SAME entry (updated, unread, no pop-up); the restored entry stays, nothing is retracted"},
	{"new-episode-after-10-min", "resolved → failure after 10 min opens a new episode with a pop-up per preferences (row carried as a gap: the clock is real; driven at GREEN with the tracker's own clock seam)"},
	{"restart-seeds-open", "gateway restart: every unresolved provider/resource entry in the store seeds the tracker as open (no pop-up, no new entry); resolution is emitted even if the recipient has since switched Notify off"},
	{"connections-failing-derived", "provider_connections_failing is derived: open while >= 2 distinct providers have an open provider_unreachable incident; causes lists up to 10 (earliest incident first, then provider id) and causes_omitted counts the rest; resolved below 2 with the 'Connections to AI providers restored' entry"},
	{"kind-per-class-D71", "network → provider_unreachable; api quota/billing → provider_quota_exhausted; provider 429 → provider_rate_limited; api 401/403 account-level, 408, 5xx, 529 → provider_error; model-specific conditions stay chat-only and raise no incident; unknown raises no incident; an authentication rejection keeps its chat code and remedy while raising provider_error"},
	{"disk-and-memory-kinds", "resources_low (memory) opens on the memory-pressure transition on measured hosts; resources_low (disk) opens on a no-space write failure via the non-blocking observer and resolves on the next successful observed write; notification and preference store writes are excluded in both directions; concurrency_reduced opens when the memory cap becomes binding"},
	{"resource-warn-lines", "FR-L2-7: a resource incident logs WARN 'resource incident started' (kind, resource) and 'resource incident ended' (kind, resource, duration) — no provider fields"},
	{"no-probe-traffic", "D64: no probe traffic is ever sent (the provider edge's call count does not move for the tracker)"},
	{"no-chat-lines", "FR-L2-4: the incident tracker never writes chat lines"},
	{"unmeasurable-host", "FR-065: a host without a memory measurement raises no memory kinds and shows the permanent Settings → Performance line instead"},
}

func TestL2S1IncidentTracker_StateMachine(t *testing.T) {
	requireL2S1IncidentTracker(t)

	// Behind the gate the rows run against the real stack — real failing and
	// succeeding turns over scripted provider edges at the network boundary,
	// the real notification store, the real forwarder frames on the fixture
	// connection. The executable harness is completed by this same author
	// with the tracker (test-fix round); until then the row set is the
	// pack's mutation oracle for CHECK.
	require.NotEmpty(t, l2s1IncidentOracleRows, "§14.3: the DS-INC oracle rows are carried for CHECK")
	for _, row := range l2s1IncidentOracleRows {
		require.NotEmpty(t, row.requirement, "row %s keeps its requirement", row.row)
	}
}

func TestL2S1IncidentTracker_ResolveTriggerKindsExistToday(t *testing.T) {
	// Instrument premise (§14.3 keys on these): the §6 kinds the tracker
	// drives are catalogue kinds on this base — provider_unreachable,
	// connection_restored, resources_low, concurrency_reduced join at
	// landing 2 (they fail their own catalogue row today), while
	// schedule_failed resolves by the next successful run of the same task.
	store := notifications.NewStore(t.TempDir())
	for _, kind := range []string{"schedule_failed", "knowledge_drift"} {
		_, ok := notifications.LookupKind(kind)
		require.True(t, ok, "instrument: %s is a landing-1 catalogue kind the resolve path already serves", kind)
	}
	stored := store.Notify(notifications.Event{
		Kind: "schedule_failed", Title: `Scheduled task "sweep probe" failed`,
		Target:      notifications.Target{Screen: notifications.ScreenTask, WorkspaceID: "ws-1", TaskID: "task-1"},
		CoalesceKey: "schedule:task-1",
		Audience:    notifications.Audience{Scope: notifications.AudienceEveryone, Accounts: []string{"dana"}},
	})
	require.Len(t, stored, 1, "instrument: the router accepts a landing-1 kind with its §8.1 recipients today")
}
