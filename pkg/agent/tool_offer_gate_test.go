// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Regression coverage for the offered-tool gate (tool_offer_gate.go, wired in
// runTurn's per-tool loop) and for the "More tools" manifest note being left
// off an ADR-088 D3 narrowed request.
//
// UAT B-10 run 1: on the narrowed goal request that offered only set_goal and
// AskUserQuestion, a ToolSearch call still executed. The loop resolved every
// call against the agent's whole registry and whole-turn policy map, never
// against what the request offered, and the compressed manifest note on that
// same request told the model to "call ToolSearch".
package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// manifestNoteHeader is the first line ToolSurface.BuildManifest writes.
const manifestNoteHeader = "# More tools (load before use)"

// offerGateCaptureProvider returns scripted responses in order (then a plain
// "done") and records each request's messages and tool definitions.
type offerGateCaptureProvider struct {
	mu        sync.Mutex
	responses []*providers.LLMResponse
	msgs      [][]providers.Message
	defs      [][]providers.ToolDefinition
}

func (p *offerGateCaptureProvider) Chat(
	_ context.Context, messages []providers.Message, toolDefs []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	idx := len(p.msgs)
	p.msgs = append(p.msgs, append([]providers.Message(nil), messages...))
	p.defs = append(p.defs, append([]providers.ToolDefinition(nil), toolDefs...))
	if idx < len(p.responses) {
		return p.responses[idx], nil
	}
	return &providers.LLMResponse{Content: "done"}, nil
}

func (p *offerGateCaptureProvider) GetDefaultModel() string { return "offer-gate-capture" }

func (p *offerGateCaptureProvider) request(n int) ([]providers.Message, []providers.ToolDefinition, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if n < 0 || n >= len(p.msgs) {
		return nil, nil, false
	}
	return p.msgs[n], p.defs[n], true
}

// toolResultFor returns the content of the tool-role message answering callID.
func toolResultFor(msgs []providers.Message, callID string) (string, bool) {
	for _, m := range msgs {
		if m.Role == "tool" && m.ToolCallID == callID {
			return m.Content, true
		}
	}
	return "", false
}

func scriptedToolCall(id, name, args string) providers.ToolCall {
	return providers.ToolCall{
		ID: id, Type: "function", Name: name,
		Function: &providers.FunctionCall{Name: name, Arguments: args},
	}
}

// TestToolNotOfferedMessage_ListedVsHiddenWording pins the refusal text for the
// levels a tool that is not sent can have. A tool stored name_only or
// name_and_description has a line in the "More tools" block, so "It is listed
// under More tools" is true of it; a Hidden tool has no line there (S-38, C-1,
// Dataset D2 row 5), so the refusal must not claim one and must point the model
// straight at ToolSearch with the exact name it already has. The claim is
// checked against the block the very same turn state renders, not against a
// constant, so the sentence and the block cannot drift apart.
//
// (The former Tier 2 / Tier 3 split pins used bash, AskUserQuestion and
// set_goal — all upfront since ADR-090 §5.4, so they can never reach this
// refusal path: a Full tool is offered as a callable definition every turn.
// Before the original fix toolNotOfferedMessage told the model "It is listed
// under More tools" for every tool that was not sent, which was false for one
// with no line and could send the model hunting a listing that never existed.)
func TestToolNotOfferedMessage_ListedVsHiddenWording(t *testing.T) {
	al := newCompressedLoopWithServeWeb(t)
	worker, ok := al.registry.GetAgent("worker")
	require.True(t, ok, "worker (General Purpose) must be in the seeded roster")
	policyFiltered, policyMap := tools.FilterToolsByPolicy(worker.Tools.GetAll(), worker.AgentType, worker.LoadToolPolicy())

	ts := fakeTurnState(worker, "sess-not-offered-wording")
	ts.toolSurface = tools.ToolSurface{Levels: freshInstallLevels(map[string]string{
		"serve_web":         config.VisibilityNameAndDescription,
		"environment_setup": config.VisibilityNameOnly,
		"find_skills":       config.VisibilityHidden,
	})}
	note := al.buildToolManifestNote(ts, policyFiltered)

	for _, tc := range []struct {
		name, level string
		listed      bool
	}{
		{"serve_web", config.VisibilityNameAndDescription, true},
		{"environment_setup", config.VisibilityNameOnly, true},
		{"find_skills", config.VisibilityHidden, false},
	} {
		t.Run(tc.name+" stored "+tc.level, func(t *testing.T) {
			require.Equal(t, tc.level, ts.toolSurface.LevelOf(tc.name), "fixture: the stored level")
			require.Equal(t, tools.ManifestLazy, ts.toolSurface.TierOf(tc.name), "fixture: a tool that is not Full is not sent")
			_, filtered := policyMap[tc.name]
			require.True(t, filtered,
				"fixture: the worker's policy must allow or ask %s, or the gate leaves the call to the exec-time policy", tc.name)
			require.Equal(t, tc.listed, strings.Contains(note, "  - "+tc.name),
				"control: the More tools block lists exactly the name_only and name_and_description tools")

			msg, refused := al.toolNotOfferedRefusal(ts, offeredToolSet{}, tc.name, tc.name, policyMap, goalForcingDecision{}, true)
			require.True(t, refused, "a tool the request did not offer, policy allows and the session never loaded is refused")
			assert.Equal(t, tc.listed, strings.Contains(msg, "It is listed under More tools"),
				"%s: the refusal may say it is listed under More tools only when the block really lists it, got %q", tc.name, msg)
			assert.Contains(t, msg, "ToolSearch", "must point the model at ToolSearch, got %q", msg)
			if tc.listed {
				assert.Contains(t, msg, "load it with ToolSearch first", "%s: %q", tc.name, msg)
			} else {
				assert.Contains(t, msg, `"`+tc.name+`"`, "must name the exact tool to load, got %q", msg)
			}
		})
	}
}

func TestGoalTurn_NarrowedRequest_RefusesUnofferedToolsAndOmitsManifestNote(t *testing.T) {
	provider := &offerGateCaptureProvider{responses: []*providers.LLMResponse{{
		ToolCalls: []providers.ToolCall{
			scriptedToolCall("call-search", "ToolSearch", `{"names":["probe_lookup"]}`),
			scriptedToolCall("call-probe", "probe_lookup", `{}`),
		},
	}}}
	al, _ := newGoalLoopTestLoop(t, provider, func(cfg *config.Config) {
		// List the stub probe_lookup under More tools (name_and_description) so
		// the note is guaranteed non-empty for this agent: a Hidden tool has no
		// line, the note would render as "" and "no note on the narrowed
		// request" would prove nothing. Every other static tool keeps its
		// fresh-install level.
		cfg.Sandbox.ToolVisibility = freshInstallLevels(map[string]string{"probe_lookup": config.VisibilityNameAndDescription})
	})
	agentInst, ok := al.GetRegistry().GetAgent("native-agent")
	require.True(t, ok, "native-agent not registered")

	probe := &fixedResultTool{name: "probe_lookup", result: `{"found":true}`}
	al.RegisterTool(probe)
	agentInst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{
		tools.SetGoalToolName:         config.ToolPolicyAllow,
		tools.AskUserQuestionToolName: config.ToolPolicyAllow,
		"ToolSearch":                  config.ToolPolicyAllow,
		"probe_lookup":                config.ToolPolicyAllow,
	}})
	store, sid := newGoalTestSession(t, al, agentInst.ID)
	setActiveGoalRecordless(t, store, sid, "goal-offer-gate-1", "organize my week")

	opts := processOptions{
		SessionKey: "goal-offer-gate-session", Channel: "webchat", ChatID: "c1",
		UserMessage:     "organize my week",
		TranscriptStore: store, TranscriptSessionID: sid,
		DefaultResponse: "done", UserInitiated: true,
	}
	ts := newTurnState(agentInst, opts, al.newTurnEventScope(agentInst.ID, opts.SessionKey))
	_, err := al.runTurn(context.Background(), ts)
	require.NoError(t, err)

	firstMsgs, firstDefs, ok := provider.request(0)
	require.True(t, ok, "provider was never called")
	offered := toolNamesOf(firstDefs)
	require.ElementsMatch(t, []string{tools.SetGoalToolName, tools.AskUserQuestionToolName}, offered,
		"test precondition: request 1 is the narrowed goal door")
	// Positive control: for this very turn state the note is non-empty, so its
	// absence below is the narrowed-request rule, not an empty manifest.
	policyFiltered, _ := tools.FilterToolsByPolicy(agentInst.Tools.GetAll(), agentInst.AgentType, agentInst.LoadToolPolicy())
	require.Contains(t, al.buildToolManifestNote(ts, policyFiltered), manifestNoteHeader,
		"test precondition: this agent has a non-empty More tools note to withhold")
	for _, m := range firstMsgs {
		assert.NotContains(t, m.Content, manifestNoteHeader,
			"the narrowed request must not carry the More tools note that tells the model to call ToolSearch")
	}

	assert.Equal(t, int32(0), probe.calls.Load(), "a tool the narrowed request did not offer must not run")
	assert.False(t, al.sessionLoadedTools(ts.manifestBucket())["probe_lookup"],
		"the un-offered ToolSearch call must not have run and loaded anything")

	secondMsgs, _, ok := provider.request(1)
	require.True(t, ok, "the turn must continue to a second request after the refusals")
	for _, callID := range []string{"call-search", "call-probe"} {
		content, found := toolResultFor(secondMsgs, callID)
		require.True(t, found, "call %s must have a paired tool result", callID)
		assert.Contains(t, content, "is not available in this request", "call %s", callID)
		assert.Contains(t, content, "register the goal with set_goal", "call %s", callID)
	}
}

func TestCompressedRequest_UnloadedLazyToolRefusedUntilToolSearchLoadsIt(t *testing.T) {
	tmpHome := t.TempDir()
	workspaceDir := filepath.Join(tmpHome, "workspace")
	require.NoError(t, os.MkdirAll(workspaceDir, 0o755))

	// find_skills is ManifestLazy and policy-allowed for the seeded default
	// agent (load_tool_e2e_test.go uses the same tool for the same reason).
	const lazyTool = "find_skills"
	scenario := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{scriptedToolCall("direct-1", lazyTool, `{"query":"test"}`)}).
		WithToolCalls([]providers.ToolCall{
			scriptedToolCall("load-1", "ToolSearch", `{"names":["find_skills"]}`),
			scriptedToolCall("after-load-1", lazyTool, `{"query":"test"}`),
		}).
		WithText("done")
	recorder := newPerCallRecorder(scenario)

	al := mustNewAgentLoop(t, newE2ECfg(t, workspaceDir), bus.NewMessageBus(), recorder)
	defer al.Close()
	defaultAgent := al.GetRegistry().primaryChatAgentForTest()
	require.NotNil(t, defaultAgent)
	realTool, ok := defaultAgent.Tools.Get(lazyTool)
	require.True(t, ok, "test precondition: %s must be registered", lazyTool)
	require.Equal(t, tools.ManifestLazy, freshSurface.TierOf(lazyTool), "test precondition: %s is lazy", lazyTool)
	counter := &countingPassthroughTool{Tool: realTool}
	al.RegisterTool(counter)

	reply, err := al.processDirectWithChannelPrimaryForTest(context.Background(), "find some skills", "offer-gate-lazy", "cli", "test")
	require.NoError(t, err, "reply=%q", reply)
	require.Equal(t, 3, recorder.CallCount(), "three scripted provider rounds")

	afterDirect := recorder.MessagesForCall(1)
	content, found := toolResultFor(afterDirect, "direct-1")
	require.True(t, found, "the refused direct call must have a paired tool result")
	assert.Contains(t, content, "is not available in this request")
	// find_skills starts Hidden (Dataset D7 row 18): it has no line in the "More
	// tools" block, so the refusal must not claim it is listed there (see
	// TestToolNotOfferedMessage_ListedVsHiddenWording) — it must instead point
	// the model straight at ToolSearch with the exact name.
	assert.NotContains(t, content, "It is listed under More tools")
	assert.Contains(t, content, "ToolSearch")
	assert.Contains(t, content, `"find_skills"`)

	assert.Equal(t, int32(1), counter.calls.Load(),
		"only the call made after ToolSearch loaded the tool (same response) may run; the direct call before it must not")
	final := recorder.MessagesForCall(2)
	afterLoad, found := toolResultFor(final, "after-load-1")
	require.True(t, found)
	assert.False(t, strings.Contains(afterLoad, "is not available in this request"),
		"a lazy tool loaded by ToolSearch earlier in the same response is callable (ADR-071), got %q", afterLoad)
}
