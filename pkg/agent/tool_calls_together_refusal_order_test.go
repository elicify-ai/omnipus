package agent

// #2486 R1: a refused skill change must wait for the call in front of it.
// One model answer holds a lookup at its server and then asks to write into a
// skill folder while edit_skill is denied. While the lookup is still running,
// nothing of the later call may be saved in the model history or shown live.
// After release both results exist in reply order, the write is refused, and
// the file on disk is unchanged.
// Expected values come from docs/internal/specs/2486-tool-calls-together.md
// (R1, "Prepare - turn, reply order", "Barriers and admission").

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	refusalOrderLookupCall = "refusal-order-lookup-2486"
	refusalOrderWriteCall  = "refusal-order-write-2486"
	refusalOrderLookupPath = "/refusal-order-lookup"
	refusalOrderMarker     = "REFUSAL-ORDER-LOOKUP-MARKER-2486"
	refusalOrderWritten    = "REFUSAL-ORDER-WRITTEN-CONTENT-2486"
	// Bounded window while the lookup is held. Reaching the later call emits
	// nothing until its refusal is admitted, so the absence window is bounded.
	refusalOrderAbsence = 500 * time.Millisecond
	refusalOrderSettle  = 15 * time.Second
	refusalOrderInitial = "KEEP\n"
)

type refusalOrderEvent struct {
	kind   EventKind
	tool   string
	callID string
	reason string
}

type refusalOrderTap struct {
	mu     sync.Mutex
	events []refusalOrderEvent
}

func newRefusalOrderTap(t *testing.T, al *AgentLoop) *refusalOrderTap {
	t.Helper()
	tap := &refusalOrderTap{}
	al.SetEventSyncTap(func(evt Event) {
		row := refusalOrderEvent{kind: evt.Kind}
		if evt.Kind == EventKindToolExecSkipped {
			payload, ok := evt.Payload.(ToolExecSkippedPayload)
			if !ok {
				return
			}
			row.tool, row.reason = payload.Tool, payload.Reason
		} else {
			var tool, callID string
			switch payload := evt.Payload.(type) {
			case ToolExecStartPayload:
				tool, callID = payload.Tool, string(payload.ToolCallID)
			case ToolExecEndPayload:
				tool, callID = payload.Tool, string(payload.ToolCallID)
			default:
				return
			}
			row.tool, row.callID = tool, callID
		}
		tap.mu.Lock()
		tap.events = append(tap.events, row)
		tap.mu.Unlock()
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })
	return tap
}

func (tap *refusalOrderTap) snapshot() []refusalOrderEvent {
	tap.mu.Lock()
	defer tap.mu.Unlock()
	return append([]refusalOrderEvent(nil), tap.events...)
}

func refusalOrderEventsString(events []refusalOrderEvent) string {
	parts := make([]string, 0, len(events))
	for _, ev := range events {
		parts = append(parts, string(ev.kind)+" tool="+ev.tool+" call="+ev.callID+" reason="+ev.reason)
	}
	return strings.Join(parts, "; ")
}

func refusalOrderEventCount(events []refusalOrderEvent, kind EventKind, callID string) int {
	count := 0
	for _, ev := range events {
		if ev.kind == kind && ev.callID == callID {
			count++
		}
	}
	return count
}

func refusalOrderSkippedIndex(events []refusalOrderEvent, tool string) int {
	for i, ev := range events {
		if ev.kind == EventKindToolExecSkipped && ev.tool == tool {
			return i
		}
	}
	return -1
}

func refusalOrderSkippedCount(events []refusalOrderEvent, tool string) int {
	count := 0
	for _, ev := range events {
		if ev.kind == EventKindToolExecSkipped && ev.tool == tool {
			count++
		}
	}
	return count
}

// refusalOrderFirstIndex returns the index of the first event of this kind for
// callID, or -1.
func refusalOrderFirstIndex(events []refusalOrderEvent, kind EventKind, callID string) int {
	for i, ev := range events {
		if ev.kind == kind && ev.callID == callID {
			return i
		}
	}
	return -1
}

type refusalOrderHome struct {
	cfg       *config.Config
	skillFile string
	skillDir  string
}

// newRefusalOrderHome builds the loop config with one installed skill "foo"
// granted to the agent, holding notes.md with refusalOrderInitial.
func newRefusalOrderHome(t *testing.T) *refusalOrderHome {
	t.Helper()
	cfg, tmpHome := baseLoopDenialTestConfig(t)
	t.Setenv(config.EnvHome, tmpHome)
	t.Setenv(config.EnvBuiltinSkills, t.TempDir())
	skillsDir := filepath.Join(tmpHome, "skills")
	skillDir := menuSkill(t, skillsDir, "foo", "fixture skill", menuG1)
	skillFile := filepath.Join(skillDir, "notes.md")
	require.NoError(t, os.WriteFile(skillFile, []byte(refusalOrderInitial), 0o644))
	mia := cfg.Agents.List[0]
	mia.Skills = []string{"foo"}
	cfg.Agents.List[0] = persistSkillGrantFixture(t, tmpHome, mia)
	return &refusalOrderHome{cfg: cfg, skillFile: skillFile, skillDir: skillDir}
}

func newRefusalOrderLoop(t *testing.T, home *refusalOrderHome, calls []providers.ToolCall, writePolicy config.ToolPolicy) (*AgentLoop, *testutil.ScenarioProvider) {
	t.Helper()
	provider := testutil.NewScenario().WithToolCalls(calls).WithText("done-refusal-order")
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustNewAgentLoop(t, home.cfg, msgBus, provider)
	t.Cleanup(al.Close)
	fetchTool, err := tools.NewWebFetchToolWithConfig(50_000, "", "", 0, []string{"127.0.0.0/8"})
	require.NoError(t, err, "SETUP: build the real fetch tool with a loopback whitelist")
	al.RegisterTool(fetchTool)
	for _, id := range al.GetRegistry().ListAgentIDs() {
		inst, ok := al.GetRegistry().GetAgent(id)
		require.True(t, ok)
		inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{
			"write_file": writePolicy,
			"fetch_url":  config.ToolPolicyAllow,
			"edit_skill": config.ToolPolicyDeny,
		}})
	}
	offerToolLevels(al.GetConfig(), "write_file", "fetch_url", "edit_skill")
	return al, provider
}

func refusalOrderWriteCalls(t *testing.T, url, skillFile string) []providers.ToolCall {
	t.Helper()
	args, err := json.Marshal(map[string]any{
		"path": skillFile, "content": refusalOrderWritten, "overwrite": true,
	})
	require.NoError(t, err)
	return []providers.ToolCall{
		togetherFetchCall(refusalOrderLookupCall, url+refusalOrderLookupPath),
		autoToolCall(refusalOrderWriteCall, "write_file", string(args)),
	}
}

func newRefusalOrderLookup(t *testing.T, gate *togetherGate) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc(refusalOrderLookupPath, func(w http.ResponseWriter, r *http.Request) {
		gate.arrive(refusalOrderLookupPath)
		defer gate.leave(refusalOrderLookupPath)
		gate.holdContext(r.Context(), refusalOrderLookupPath)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, refusalOrderMarker)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func refusalOrderToolMessages(inst *AgentInstance, key string) []providers.Message {
	var out []providers.Message
	for _, m := range inst.Sessions.GetHistory(key) {
		if m.Role == "tool" {
			out = append(out, m)
		}
	}
	return out
}

func refusalOrderHasSavedCall(inst *AgentInstance, key, callID, marker string) (providers.Message, bool) {
	for _, m := range refusalOrderToolMessages(inst, key) {
		if m.ToolCallID == callID || strings.Contains(m.Content, marker) {
			return m, true
		}
	}
	return providers.Message{}, false
}

func refusalOrderAssertFileKept(t *testing.T, home *refusalOrderHome) {
	t.Helper()
	content, err := os.ReadFile(home.skillFile)
	require.NoError(t, err)
	assert.Equal(t, refusalOrderInitial, string(content), "the refused write changed no file")
	entries, err := os.ReadDir(home.skillDir)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	assert.ElementsMatch(t, []string{"SKILL.md", ".omnipus-identity", "notes.md"}, names,
		"no other file was written into the skill folder")
}

// TestToolCallsTogether_RefusedSkillChangeWaitsForEarlierCall holds the first
// call at its server and checks that the denied skill write in the same answer
// neither saves a model result nor shows a live event before the first call
// finishes. The second subtest is the positive control: with the lookup not
// held, an ordinary policy refusal is observed by the same tap and history
// checks, so an empty result means "not yet", not "never seen".
func TestToolCallsTogether_RefusedSkillChangeWaitsForEarlierCall(t *testing.T) {
	t.Run("denied skill write waits for a held lookup", refusalOrderDeniedSkillWriteHeld)
	t.Run("ordinary policy refusal is observed after the lookup (control)", refusalOrderOrdinaryDenialControl)
}

func refusalOrderDeniedSkillWriteHeld(t *testing.T) {
	gate := newTogetherGate(refusalOrderLookupPath)
	t.Cleanup(gate.releaseAll)
	home := newRefusalOrderHome(t)
	server := newRefusalOrderLookup(t, gate)
	calls := refusalOrderWriteCalls(t, server.URL, home.skillFile)
	al, provider := newRefusalOrderLoop(t, home, calls, config.ToolPolicyAllow)
	tap := newRefusalOrderTap(t, al)
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "SETUP: the test agent must be registered")
	key := directTurnHistoryKeyForTest("mia", "cli", "direct")

	turnDone := startDeadlineCaseTurn(t, deadlineCaseWatchdog(t), func(ctx context.Context) error {
		_, err := al.processDirectPrimaryForTest(ctx, "run the scripted tool calls", "refusal-order-held")
		return err
	})
	_, entered := waitTogetherPaths(gate, []string{refusalOrderLookupPath}, refusalOrderSettle)
	require.True(t, entered, "the held lookup body must enter its server")

	// Bounded absence window: the refusal events and the saved result of call 1
	// are checked repeatedly while call 0's body is still held open.
	timer := time.NewTimer(refusalOrderAbsence)
	defer timer.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
watching:
	for {
		select {
		case <-timer.C:
			break watching
		case <-tick.C:
		case <-turnDone:
			gate.releaseAll()
			t.Fatalf("the turn finished while the lookup body was still held")
		}
		events := tap.snapshot()
		if ev := events; refusalOrderSkippedCount(ev, "write_file") > 0 {
			gate.releaseAll()
			t.Fatalf("while the lookup body was held, call 1 was shown live as skipped; spec R1 requires the refusal to wait for the call in front of it; events: %s",
				refusalOrderEventsString(ev))
		}
		for _, ev := range events {
			if ev.kind == EventKindToolExecEnd && ev.callID != refusalOrderLookupCall {
				gate.releaseAll()
				t.Fatalf("while the lookup body was held, a later call ended live (tool=%q call=%q); events: %s",
					ev.tool, ev.callID, refusalOrderEventsString(events))
			}
		}
		if msg, found := refusalOrderHasSavedCall(inst, key, refusalOrderWriteCall, "skill_edit_denied"); found {
			gate.releaseAll()
			t.Fatalf("while the lookup body was held, call 1 was already saved in the model history as %q; spec R1 requires result order call 0 then call 1", msg.Content)
		}
	}
	events := tap.snapshot()
	require.Equal(t, 1, refusalOrderEventCount(events, EventKindToolExecStart, refusalOrderLookupCall),
		"while held, the lookup call has one live start; events: %s", refusalOrderEventsString(events))
	require.Empty(t, gate.finishedPaths(), "the held lookup body has not finished before release")

	gate.releaseOne(refusalOrderLookupPath)
	select {
	case err := <-turnDone:
		require.NoError(t, err, "the scripted turn must finish after the lookup is released")
	case <-time.After(refusalOrderSettle):
		gate.releaseAll()
		t.Fatal("the turn did not finish after the lookup body was released")
	}

	history := refusalOrderToolMessages(inst, key)
	require.Len(t, history, 2, "the model history must hold one tool result per call")
	assert.Equal(t, refusalOrderLookupCall, history[0].ToolCallID, "model history result 1 belongs to call 0")
	assert.Contains(t, history[0].Content, refusalOrderMarker, "call 0 result carries the lookup content")
	assert.Equal(t, refusalOrderWriteCall, history[1].ToolCallID, "model history result 2 belongs to call 1")
	assert.Contains(t, history[1].Content, "skill_edit_denied", "call 1 is refused as a denied skill change")
	assert.Contains(t, history[1].Content, "foo", "the refusal names the skill")
	assert.NotContains(t, history[1].Content, refusalOrderWritten, "the refusal carries no written content")

	model := togetherToolMessages(provider.LastMessages())
	require.Len(t, model, 2, "the request after the batch carries two tool results")
	assert.Equal(t, refusalOrderLookupCall, model[0].ToolCallID, "the model receives result 1 for call 0")
	assert.Contains(t, model[0].Content, refusalOrderMarker)
	assert.Equal(t, refusalOrderWriteCall, model[1].ToolCallID, "the model receives result 2 for call 1")
	assert.Contains(t, model[1].Content, "skill_edit_denied")

	events = tap.snapshot()
	require.Equal(t, 1, refusalOrderSkippedCount(events, "write_file"),
		"the refused call is shown live as skipped exactly once; events: %s", refusalOrderEventsString(events))
	assert.Zero(t, refusalOrderEventCount(events, EventKindToolExecStart, refusalOrderWriteCall),
		"the refused call never starts; events: %s", refusalOrderEventsString(events))
	assert.Zero(t, refusalOrderEventCount(events, EventKindToolExecEnd, refusalOrderWriteCall),
		"the refused call never has a started end; events: %s", refusalOrderEventsString(events))
	lookupEnd := refusalOrderFirstIndex(events, EventKindToolExecEnd, refusalOrderLookupCall)
	skipped := refusalOrderSkippedIndex(events, "write_file")
	require.GreaterOrEqual(t, lookupEnd, 0, "call 0 has one live end; events: %s", refusalOrderEventsString(events))
	require.GreaterOrEqual(t, skipped, 0, "call 1 has one live skipped event; events: %s", refusalOrderEventsString(events))
	assert.Less(t, lookupEnd, skipped, "call 0 ends live before call 1's refusal is shown; events: %s",
		refusalOrderEventsString(events))

	refusalOrderAssertFileKept(t, home)
}

func refusalOrderOrdinaryDenialControl(t *testing.T) {
	gate := newTogetherGate(refusalOrderLookupPath)
	t.Cleanup(gate.releaseAll)
	gate.releaseAll() // the lookup answers at once, like an ordinary fast call
	home := newRefusalOrderHome(t)
	server := newRefusalOrderLookup(t, gate)
	calls := refusalOrderWriteCalls(t, server.URL, home.skillFile)
	// write_file's own policy is deny: the ordinary refusal path.
	al, _ := newRefusalOrderLoop(t, home, calls, config.ToolPolicyDeny)
	tap := newRefusalOrderTap(t, al)
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "SETUP: the test agent must be registered")
	key := directTurnHistoryKeyForTest("mia", "cli", "direct")

	turnDone := startDeadlineCaseTurn(t, deadlineCaseWatchdog(t), func(ctx context.Context) error {
		_, err := al.processDirectPrimaryForTest(ctx, "run the scripted tool calls", "refusal-order-control")
		return err
	})
	select {
	case err := <-turnDone:
		require.NoError(t, err, "the control turn must finish")
	case <-time.After(refusalOrderSettle):
		t.Fatal("the control turn did not finish")
	}

	events := tap.snapshot()
	require.Equal(t, 1, refusalOrderSkippedCount(events, "write_file"),
		"positive control: the ordinary policy denial is shown live as one skipped event; events: %s",
		refusalOrderEventsString(events))
	for _, ev := range events {
		if ev.kind == EventKindToolExecSkipped && ev.tool == "write_file" {
			assert.Contains(t, ev.reason, "permission_denied", "the ordinary denial reason")
		}
	}

	history := refusalOrderToolMessages(inst, key)
	require.Len(t, history, 2, "the model history holds one tool result per call")
	assert.Equal(t, refusalOrderLookupCall, history[0].ToolCallID)
	assert.Contains(t, history[0].Content, refusalOrderMarker)
	assert.Equal(t, refusalOrderWriteCall, history[1].ToolCallID)
	assert.Contains(t, history[1].Content, "permission_denied", "the ordinary denial result")
	assert.NotContains(t, history[1].Content, "skill_edit_denied", "the control is the ordinary policy denial")

	refusalOrderAssertFileKept(t, home)
}
