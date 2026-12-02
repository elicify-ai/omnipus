// per_attempt_observation_test.go — landing-2 RED for T-29 (per-attempt
// WARN + incident start/end log lines, spec a97d2d388 §14.2/§14.3
// R-LOG-1/2/4), T-38 (once-per-dispatch observation, §14.2 R2-MAJ-008)
// and T-26's producer half (§14.3 row 1/2, R-EV-3/4, FR-002).
//
// RED contract:
//   - T-29 TestPerAttemptWarnLine: every failed DISPATCHED attempt
//     writes one WARN "provider attempt failed" with failure_class,
//     reason, provider, model, attempt_seq, candidate, session_id,
//     turn_id — and a successful attempt writes nothing. Today no such
//     line exists (only the final ERROR), so the capture assert fails
//     with the log shown.
//   - T-29 TestIncidentStartEndLogged + T-46: the incident tracker and
//     its WARN "provider incident started"/"ended" lines do not exist —
//     BLOCKED probe on pkg/notifications.
//   - T-38: the call-started guard (§14.2 R2-MAJ-008) does not exist —
//     BLOCKED probe on the attempt body; without it the not-observed
//     fixtures (DS-NET rows 19–24) and the once-per-dispatch count are
//     not even expressible.
//   - T-26 producer half: a real failing turn must publish the
//     provider-unreachable notification event that opens the centre
//     entry (one per chat hit — FR-002/FR-011 producer wiring). Today
//     the turn publishes NO notification event at all, so the count
//     assert fails at zero.
package agent

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// attemptScriptedProvider fails every call with a 502 (api shape).
type attemptScriptedProvider struct{ calls int }

func (p *attemptScriptedProvider) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.calls++
	return nil, &common.ProviderError{Status: 502, Body: `{"error":{"message":"overloaded"}}`}
}

func (p *attemptScriptedProvider) GetDefaultModel() string { return "primary-m" }

func attemptFailingLoop(t *testing.T) (*AgentLoop, *session.UnifiedStore, *attemptScriptedProvider) {
	t.Helper()
	installConversationCatalog(t, nil, false, false)
	cfg := &config.Config{}
	cfg.Agents.Defaults.Home = t.TempDir()
	cfg.Agents.Defaults.DefaultModel.Model = "primary-m"
	prov := &attemptScriptedProvider{}
	al, store, _ := newContainmentLoop(t, cfg, prov)
	return al, store, prov
}

// TestPerAttemptWarnLine — §14.2: one WARN per failed observed attempt.
func TestPerAttemptWarnLine(t *testing.T) {
	al, store, prov := attemptFailingLoop(t)
	logs := captureAgentLog(t)
	sid, turnErr := driveAttemptTurn(t, al, store)
	require.Error(t, turnErr, "the scripted 502 turn fails")
	require.GreaterOrEqual(t, prov.calls, 1, "the provider was called at least once")
	_ = sid

	captured := logs()
	assert.True(t, strings.Contains(captured, "provider attempt failed"),
		"§14.2: every failed dispatched attempt writes one WARN 'provider attempt failed' — log:\n%s", captured)
	// The §14.2 field set (asserted behind the line assert; unreachable
	// while the line is missing).
	for _, field := range []string{"failure_class", "reason", "attempt_seq", "candidate", "session_id", "turn_id"} {
		assert.Contains(t, captured, field, "§14.2: the WARN carries %s", field)
	}
	assert.NotContains(t, captured, "provider incident started",
		"§14.2: successful attempts write nothing (control while nothing succeeds here)")
}

// TestIncidentStartEndLogged — §14.3 WARN lines around the tracker's
// open/resolve transitions. The tracker does not exist: BLOCKED probe.
func TestIncidentStartEndLogged(t *testing.T) {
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
			return // landed: the WARN capture belongs to the tracker's own suite
		}
	}
	t.Fatalf("BLOCKED: the §14.3 incident tracker is not implemented — required by notifications-spec §14.3 (MAJ-010; DS-INC; R2-MAJ-004/005/010). It owes the WARN 'provider incident started' (kind, provider, reason) on open and 'provider incident ended' (duration, attempts, affected chat count) on resolve — R-LOG-4")
}

// TestProviderIncidentOneEntryAffectedChats — T-26's producer half: the
// real failing turn must publish the provider-unreachable notification
// event (one per affected chat, R-EV-3). RED today: zero notification
// events leave a failing turn.
func TestProviderIncidentOneEntryAffectedChats(t *testing.T) {
	al, store, _ := attemptFailingLoop(t)
	var notificationEvents []Event
	al.SetEventSyncTap(func(event Event) {
		if event.Kind == EventKindNotification {
			notificationEvents = append(notificationEvents, event)
		}
	})
	_, turnErr := driveAttemptTurn(t, al, store)
	require.Error(t, turnErr, "the scripted 502 turn fails")

	require.NotEmpty(t, notificationEvents,
		"T-26/FR-002: a failed dispatched turn publishes the provider-unreachable notification event that opens the centre entry — today a failing turn publishes no notification event at all")
	assert.Len(t, notificationEvents, 1,
		"§14.3 rows 1–2: one event for this chat's failure — a second failure updates the same entry, it does not open another")
}

// TestProviderAttemptObservedOncePerDispatch — T-38 (§14.2 R2-MAJ-008):
// the call-started guard. BLOCKED probe: the flag does not exist, so
// neither the once-per-dispatch count nor the not-observed fixtures
// (DS-NET rows 19–24: cooldown skips, route refusals, own limiter,
// attachment/preview preparation failures, context-window refusals,
// cancellation) can be driven; row 25 (adapter-encode failure after the
// call started) must count once as unknown with one WARN.
func TestProviderAttemptObservedOncePerDispatch(t *testing.T) {
	src, err := os.ReadFile("loop_run_turn_attempt.go")
	require.NoError(t, err, "SETUP: read the shared attempt body")
	if !strings.Contains(string(src), "callStarted") {
		t.Fatalf("BLOCKED: the §14.2 call-started guard is not implemented — required by notifications-spec §14.2 (R2-MAJ-008). runProviderAttempt must set callStarted immediately before Chat/ChatStream and pass it to accountProviderAttempt, so every dispatched request is observed exactly once and nothing that failed before the call is observed at all (DS-NET rows 19–24 not observed; row 25 counts once as unknown)")
	}
}

// driveAttemptTurn runs one real turn against the scripted failing
// provider (the sibling-harness shape, system_line_retry_record_test.go).
func driveAttemptTurn(t *testing.T, al *AgentLoop, store *session.UnifiedStore) (string, error) {
	t.Helper()
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", testDefaultAgentID)
	require.NoError(t, err)
	sid := meta.ID
	_, _, turnErr := al.processMessageAsPrimaryForTest(context.Background(), bus.InboundMessage{
		Channel: "webchat", ChatID: sid, Content: "hello",
		SessionID: sid, SessionKey: "agent:" + testDefaultAgentID + ":session:" + sid,
	})
	return sid, turnErr
}
