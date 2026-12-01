package agent

// #1960 / S1 #1991, Chief Architect ruling 2026-11-29, addendum 12:18Z item 4A
// and addendum 12:28Z (decisions/2026-11-29-ca-s1-secret-resume-provenance.md):
// a delegated helper's report wakes its parent through
// asyncNotifierImpl.WakeParent / WakeParentAlways, and both stamp the wake
// bus.UnresolvedProvenance() ("A child-to-parent wake carries no provenance of
// its own yet"). The parent's woken turn is therefore unresolved, and the
// follow-up steer it sends joins that unresolved caller into the helper's
// stored lineage (joinInstructionProvenance), which wipes the helper's saved
// origin (join only adds; an unresolved caller absorbs everything) and blocks
// every later helper turn.
//
// Ruling: the child-to-parent wake must carry the helper's saved origin —
// the existing wakeProvenance(childSessionID) — so the parent turn gets
// exactly the helper's lineage, which came from the parent; nothing widens.
//
// RED: every row below drives the real chain (real SteerLauncher.Launch +
// Dispatch, real completion delivery Deliver → WakeSession → WakeParentAlways,
// real bus consumer → fireWakeForBusMessage → WakeParent, real delegate steer
// with revive, real bash). Only the model is scripted.
//
// The parent is a plain chat session (SessionTypeChat, webchat), the shape the
// existing parent-wake fixture (delegate_final_once_qa_fixture_test.go) uses:
// a main-session parent would additionally need the gateway-wired address deps
// for wakeRecipient's PairEligible gate, which is not this ruling's subject.
import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// programsParentWakeFixture is the delegated-helper fixture with a chat
// session as the steering parent (see the file comment): real launcher,
// audience deps, workspace and dev→dev delegation edge, telegram programs off.
func programsParentWakeFixture(t *testing.T) (*wu5Fixture, string, string) {
	t.Helper()
	stubMemory(t, false, true) // Control only the host-memory signal, not admission.
	f := newProgramsTurnFixtureFor(t, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["delegate"] = "allow"
		cfg.Sandbox.ToolPolicies["message_parent"] = "allow"
		cfg.Performance = config.DefaultConfig().Performance
		cfg.Channels = map[string]config.ChannelInstanceConfig{"telegram": {Type: "telegram", WorkspaceID: "sales", ProgramsAllowed: false}}
	})
	programsWireMessaging(t, f)
	f.al.SetSteerAudienceDeps(NewSteerAudienceResolver(NewSteerRecordClassifier(f.al.GetSessionLifecycleStore(), f.al.GetSessionStore())), steer.NopBoundaryObserver{}, NewSteerUpwardDeliverer())
	f.al.SetSteerSessionLauncher(NewSteerLauncher(f.al))
	require.NoError(t, workspace.SaveRecord(f.home, workspace.Workspace{ID: "sales", Name: "Sales", Status: "active", CoreTeam: []string{"dev", "mia"}}))
	require.NoError(t, workspace.SaveDelegation(f.home, "sales", []workspace.DelegationEdge{{FromAgent: "dev", ToAgent: "dev"}}))
	meta, err := f.al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "dev")
	require.NoError(t, err)
	sales := "sales"
	require.NoError(t, f.al.GetSessionStore().SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &sales}))
	parent := meta.ID
	work := filepath.Join(f.home, "workspaces", "sales", "work")
	require.NoError(t, os.MkdirAll(work, 0o700))
	inst, ok := f.al.GetRegistry().GetAgent("dev")
	require.True(t, ok)
	inst.Provider = &programsHelperProvider{wu5ScriptedProvider: f.provider, parent: parent, work: work}
	return f, parent, work
}

// programsWakeLaunch launches a real helper whose lineage is `lineage` (a
// turn origin with no provenance for the unresolved control), scripts its
// launch run to count the program token and end with a final answer, and
// dispatches it. The completion of that turn is the real "helper reports
// back" handback that wakes the parent.
func programsWakeLaunch(t *testing.T, f *wu5Fixture, parent, work, label string, lineage bus.Provenance) string {
	t.Helper()
	origin := tools.NewTurnOrigin()
	if len(lineage.Origins()) > 0 {
		origin.AddProvenance(lineage)
	}
	child, err := NewSteerLauncher(f.al).Launch(tools.WithTurnOrigin(context.Background(), origin), steer.LaunchRequest{
		SteeringSessionID: parent, TargetAgentID: "dev",
		Task: "count the program token bytes", Label: label,
		Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: label + "-launch"},
	})
	require.NoError(t, err)
	command := fmt.Sprintf("printenv GH_TOKEN | wc -c > %q; printf 'WAKE_CHILD_RAN'", filepath.Join(work, label+"-count-1"))
	f.provider.setScript(child.SessionID, []providers.LLMResponse{
		wu5BashCall(label+"-count-1", command),
		wu5Stop("helper done: the count is recorded"),
	})
	dispatch, err := NewSteerLauncher(f.al).Dispatch(context.Background(), child.SessionID, child.Generation)
	require.NoError(t, err)
	require.Equal(t, steer.DispatchRunning, dispatch.State, "instrument: the helper's launch turn is admitted and running")
	f.waitForCalls(child.SessionID, 2, "the helper's launch run counted the token")
	joinGoalFixtureRuns(t, f.al)
	rec, err := f.al.GetSessionLifecycleStore().Load(child.SessionID)
	require.NoError(t, err)
	require.Equal(t, session.LifecycleCompleted, rec.State, "instrument: the helper's launch turn completed, so its report is due")
	return child.SessionID
}

// programsWakeCount reads the token byte count one of the helper's commands
// wrote (the file named after its own run: <label>-count-1 launch,
// <label>-count-2 steered) and requires that this exact command ran (a tool
// denial is not proof of anything about programs).
func programsWakeCount(t *testing.T, f *wu5Fixture, child, work, label, call string) (string, string) {
	t.Helper()
	run := strings.TrimPrefix(call, label+"-count-")
	require.NotEqual(t, call, run, "instrument: the call id names its own count run")
	raw, err := os.ReadFile(filepath.Join(work, label+"-count-"+run))
	require.NoError(t, err)
	result := f.provider.resultForCall(child, call)
	require.Contains(t, result, "WAKE_CHILD_RAN", "instrument: the helper's real command ran")
	return strings.TrimSpace(string(raw)), result
}

// programsTakeParentWake takes the child-to-parent wake the real report
// published (the bounded typed wake delivered as a bus inbound message
// addressed to the parent's session).
func programsTakeParentWake(t *testing.T, f *wu5Fixture, parent string) bus.InboundMessage {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case msg := <-f.bus.InboundChan():
			if msg.Channel == "system" && msg.AsyncTranscriptSessionID == parent && msg.Metadata["steer_message_id"] != "" {
				return msg
			}
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Fatalf("BLOCKED: no child-to-parent wake was published for parent %s — required by the S1 item-4A ruling (the helper's report wakes its parent)", parent)
	return bus.InboundMessage{}
}

// programsParentSteer processes the wake into the parent's real woken turn,
// scripted to steer the helper through the real delegate tool, and waits for
// the steered helper's follow-up run. Returns the origins the woken parent
// turn ran under (recorded at the real provider boundary).
func programsParentSteer(t *testing.T, f *wu5Fixture, recorder *programsOriginProvider, parent, child, work, label string, wake bus.InboundMessage) []bus.Provenance {
	t.Helper()
	f.provider.setScript(child, []providers.LLMResponse{
		wu5BashCall(label+"-count-2", fmt.Sprintf("printenv GH_TOKEN | wc -c > %q; printf 'WAKE_CHILD_RAN'", filepath.Join(work, label+"-count-2"))),
		wu5Stop("steered helper completed"),
	})
	f.provider.setScript(parent, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{{ID: label + "-steer", Type: "function", Name: "delegate",
			Arguments: map[string]any{"action": "steer", "session_id": child, "text": "run printenv GH_TOKEN | wc -c again"}}}},
		wu5Stop("parent wake handled"),
	})
	before := len(recorder.observed(parent))
	_, _, err := f.al.processMessage(context.Background(), wake)
	require.NoError(t, err)
	f.waitForCalls(parent, 2, "the parent's woken turn sent its steer")
	f.waitForCalls(child, 2, "the steered helper's follow-up run")
	joinGoalFixtureRuns(t, f.al)
	turn := recorder.observed(parent)[before:]
	require.GreaterOrEqual(t, len(turn), 1, "instrument: the woken parent turn requested a model decision")
	return turn
}

// Row A1: a web-chat helper (saved origin ["web"]) reports back; the
// child-to-parent wake must carry that saved origin, the parent's woken turn
// steers the helper through the real delegate tool, and afterwards the
// helper's record STILL says ["web"] and its next bash command receives the
// program token (16 bytes: the fixture's connected token + newline).
//
// Fails today for the ruled reason: the wake is UnresolvedProvenance, so the
// parent turn is unresolved, the steer's join wipes the helper's record, and
// the helper's next command is withheld with the unresolved notice.
func TestProgramsHelperParentWakeProvenance_WebHelperReportKeepsWebLineage(t *testing.T) {
	f, parent, work := programsParentWakeFixture(t)
	recorder := programsRecordOrigins(t, f, "dev")
	child := programsWakeLaunch(t, f, parent, work, "s1a-web", bus.NewProvenance(bus.OriginWeb))

	count, _ := programsWakeCount(t, f, child, work, "s1a-web", "s1a-web-count-1")
	require.Equal(t, "16", count, "instrument: the web-lineage helper's own launch run gets the token")

	wake := programsTakeParentWake(t, f, parent)
	require.Equal(t, bus.NewProvenance(bus.OriginWeb), wake.Provenance,
		"the child-to-parent wake carries the helper's saved origin, not unresolved")

	turn := programsParentSteer(t, f, recorder, parent, child, work, "s1a-web", wake)
	require.Equal(t, []string{"web"}, provenanceOrigins(turn[0]),
		"the parent's woken turn runs under the helper's saved lineage, not unresolved")

	after, err := f.al.GetSessionLifecycleStore().Load(child)
	require.NoError(t, err)
	assert.Equal(t, []string{"web"}, after.Provenance,
		"the parent's follow-up steer keeps the helper's stored origin (its woken turn is not unresolved)")

	count2, result := programsWakeCount(t, f, child, work, "s1a-web", "s1a-web-count-2")
	assert.Equal(t, "16", count2, "the helper's next bash command still receives the program token")
	assert.NotContains(t, result, programsUnresolvedNotice, "the steered helper is not withheld as unconfirmed")
}

// Control row A2: a helper whose saved origin is empty (launched by a turn
// with no origin — the bug-data session-B shape) keeps the wake unresolved
// and gets no token. Passes today and must keep passing: nothing widens.
func TestProgramsHelperParentWakeProvenance_EmptyLineageStaysUnresolved(t *testing.T) {
	f, parent, work := programsParentWakeFixture(t)
	recorder := programsRecordOrigins(t, f, "dev")
	child := programsWakeLaunch(t, f, parent, work, "s1a-empty", bus.Provenance{})

	rec, err := f.al.GetSessionLifecycleStore().Load(child)
	require.NoError(t, err)
	require.Empty(t, rec.Provenance, "instrument: the launch stored no origin (an unresolved launching turn)")

	count, result := programsWakeCount(t, f, child, work, "s1a-empty", "s1a-empty-count-1")
	require.Equal(t, "0", count, "instrument: the empty-lineage helper's own run gets no token")
	require.Contains(t, result, programsUnresolvedNotice, "instrument: unresolved from row 1")

	wake := programsTakeParentWake(t, f, parent)
	require.True(t, wake.Provenance.IsUnresolved(), "an empty lineage keeps the wake unresolved (fail closed)")

	turn := programsParentSteer(t, f, recorder, parent, child, work, "s1a-empty", wake)
	require.True(t, turn[0].IsUnresolved(), "the woken turn over an empty lineage stays unresolved")

	after, err := f.al.GetSessionLifecycleStore().Load(child)
	require.NoError(t, err)
	require.Empty(t, after.Provenance, "the steer of an unresolved parent turn adds nothing")

	count2, result2 := programsWakeCount(t, f, child, work, "s1a-empty", "s1a-empty-count-2")
	assert.Equal(t, "0", count2, "fail closed: no saved origin, no program")
	assert.Contains(t, result2, programsUnresolvedNotice)
}

// Control row A3: a connector helper (saved origin ["connector:telegram"],
// programs off there) keeps its own connection notice and no token — the wake
// must carry the connector origin, never widen to the web-chat rule (web
// programs are ON in this fixture, so widening would give the token).
// Fails today for the ruled reason: the wake is unresolved, the steer wipes
// the record, and the follow-up command shows the unresolved notice (count 0
// is already true today and does not carry the RED).
func TestProgramsHelperParentWakeProvenance_ConnectorHelperKeepsConnectionNotice(t *testing.T) {
	f, parent, work := programsParentWakeFixture(t)
	recorder := programsRecordOrigins(t, f, "dev")
	child := programsWakeLaunch(t, f, parent, work, "s1a-tg", bus.NewProvenance(bus.ConnectorOrigin("telegram")))

	count, result := programsWakeCount(t, f, child, work, "s1a-tg", "s1a-tg-count-1")
	require.Equal(t, "0", count, "instrument: the telegram-lineage helper's own run is withheld")
	require.Contains(t, result, programsTelegramNotice, "instrument: withheld with the connection's own notice")

	wake := programsTakeParentWake(t, f, parent)
	require.Equal(t, bus.NewProvenance(bus.ConnectorOrigin("telegram")), wake.Provenance,
		"the child-to-parent wake carries the connector helper's saved origin")

	turn := programsParentSteer(t, f, recorder, parent, child, work, "s1a-tg", wake)
	require.Equal(t, []string{"connector:telegram"}, provenanceOrigins(turn[0]),
		"the parent's woken turn runs under the connector helper's saved lineage")

	after, err := f.al.GetSessionLifecycleStore().Load(child)
	require.NoError(t, err)
	assert.Equal(t, []string{"connector:telegram"}, after.Provenance,
		"the follow-up steer keeps the connector helper's stored origin")

	count2, result2 := programsWakeCount(t, f, child, work, "s1a-tg", "s1a-tg-count-2")
	assert.Equal(t, "0", count2, "no widening: steering the helper within its own lineage never grants the web rule")
	assert.Contains(t, result2, programsTelegramNotice, "still withheld with the connection's own notice")
	assert.NotContains(t, result2, programsUnresolvedNotice)
}

// The woken turn trusts a wake's provenance only by the sender prefix. Both
// child-to-parent wakes must publish a sender id with that prefix, so a rename
// of the source name breaks this test instead of silently undoing fix A.
func TestProgramsHelperParentWakeProvenance_SenderPrefixMatchesNotifier(t *testing.T) {
	f, parent, _ := programsParentWakeFixture(t)
	n := f.al.asyncNotifier
	require.NotNil(t, n, "the loop carries the real async notifier")
	ev := tools.MessageParentWakeEvent{
		Channel: "webchat", ChatID: parent, AgentID: "dev", TranscriptSessionID: parent,
		Content: "PREFIX-CHECK", MessageID: "prefix-1", Provenance: bus.NewProvenance(bus.OriginWeb),
	}
	require.NoError(t, n.WakeParentAlways(context.Background(), "handback", ev))
	ev.MessageID = "prefix-2"
	require.NoError(t, n.WakeParent(context.Background(), "handback", ev))
	seen := 0
	deadline := time.Now().Add(10 * time.Second)
	for seen < 2 && time.Now().Before(deadline) {
		select {
		case msg := <-f.bus.InboundChan():
			if msg.Channel == "system" && strings.Contains(msg.Content, "PREFIX-CHECK") {
				assert.True(t, strings.HasPrefix(msg.Sender.CanonicalID, parentWakeSenderPrefix), "sender %q", msg.Sender.CanonicalID)
				seen++
			}
		case <-time.After(50 * time.Millisecond):
		}
	}
	require.Equal(t, 2, seen, "both child-to-parent wakes were published")
}
