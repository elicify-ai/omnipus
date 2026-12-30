// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"encoding/json"
	"maps"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	activity2313HookTool = "activity_hook_lookup"
	activity2313HookCall = session.ToolCallID("call_activity_hook_2313")
	activity2313HookItem = "replacement-ledger-argument"
	activity2313HookArgs = `{"item":"replacement-ledger-argument"}`
)

type activity2313BeforeToolHook struct {
	rewrite bool
	seen    atomic.Int32
}

func (h *activity2313BeforeToolHook) BeforeTool(_ context.Context, call *ToolCallHookRequest) (*ToolCallHookRequest, HookDecision, error) {
	if call.Tool != activity2313HookTool {
		return nil, HookDecision{Action: HookActionContinue}, nil
	}
	h.seen.Add(1)
	next := call.Clone()
	if !h.rewrite {
		return next, HookDecision{Action: HookActionContinue}, nil
	}
	next.Arguments["item"] = activity2313HookItem
	return next, HookDecision{Action: HookActionModify}, nil
}

func (*activity2313BeforeToolHook) AfterTool(_ context.Context, _ *ToolResultHookResponse) (*ToolResultHookResponse, HookDecision, error) {
	return nil, HookDecision{Action: HookActionContinue}, nil
}

type activity2313AfterLLMHook struct{}

func (*activity2313AfterLLMHook) BeforeLLM(_ context.Context, _ *LLMHookRequest) (*LLMHookRequest, HookDecision, error) {
	return nil, HookDecision{Action: HookActionContinue}, nil
}

func (*activity2313AfterLLMHook) AfterLLM(_ context.Context, response *LLMHookResponse) (*LLMHookResponse, HookDecision, error) {
	next := response.Clone()
	if next.Response != nil {
		for i, call := range next.Response.ToolCalls {
			if call.ID != string(activity2313HookCall) {
				continue
			}
			// Keep the name and ID; replace only the genuine input, in both
			// representations. The same-name sibling remains an exact clone.
			call.Arguments = map[string]any{"item": activity2313HookItem}
			call.Function.Arguments = activity2313HookArgs
			next.Response.ToolCalls[i] = call
			return next, HookDecision{Action: HookActionModify}, nil
		}
	}
	return nil, HookDecision{Action: HookActionContinue}, nil
}

// #2313: model text describes the original action, not a hook-rewritten
// action. Keep it only for unchanged calls; do not derive a replacement label.
func Test2313ToolActivityDescriptionHooks(t *testing.T) {
	const originalItem = "original-ledger-argument"
	type fixtureCall struct {
		id                                    session.ToolCallID
		modelItem, modelText, wantItem, label string
	}
	unchanged := fixtureCall{
		id: activity2313HookCall, modelItem: originalItem, wantItem: originalItem,
		modelText: "  Reviewing\r\n original\tledger  ", label: "Reviewing original ledger",
	}
	rewritten := unchanged
	rewritten.wantItem, rewritten.label = activity2313HookItem, ""
	sibling := fixtureCall{
		id: "call_activity_hook_sibling_2313", modelItem: "sibling-ledger-argument", wantItem: "sibling-ledger-argument",
		modelText: "  Checking\n sibling\t ledger  ", label: "Checking sibling ledger",
	}
	for _, tc := range []struct {
		name  string
		hook  any
		calls []fixtureCall
	}{
		{"before_tool_continue_retains_sanitized_text", &activity2313BeforeToolHook{}, []fixtureCall{unchanged}},
		{"before_tool_same_name_rewrite_omits_text", &activity2313BeforeToolHook{rewrite: true}, []fixtureCall{rewritten}},
		{"after_llm_rewrite_omits_only_changed_call_text", &activity2313AfterLLMHook{}, []fixtureCall{rewritten, sibling}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []providers.ToolCall
			var wantInvocations []map[string]any
			for _, call := range tc.calls {
				args, err := json.Marshal(map[string]any{"item": call.modelItem, activity1460Field: call.modelText})
				require.NoError(t, err)
				calls = append(calls, scriptedToolCall(string(call.id), activity2313HookTool, string(args)))
				wantInvocations = append(wantInvocations, map[string]any{"item": call.wantItem})
			}
			p := &activity1460Provider{ScenarioProvider: testutil.NewScenario().WithToolCalls(calls).WithText(activity1460Done)}
			al, registry := activity1460Loop(t, p, activity2313HookTool)
			recorder := &activity1460Recorder{Tool: &autoStubTool{name: activity2313HookTool, params: activity1460Object()}}
			registry.Register(recorder)
			require.NoError(t, al.MountHook(NamedHook("activity-description-fixture", tc.hook)))

			var mu sync.Mutex
			starts := make(map[session.ToolCallID][]ToolExecStartPayload)
			al.SetEventSyncTap(func(event Event) {
				if start, ok := event.Payload.(ToolExecStartPayload); ok && start.Tool == activity2313HookTool {
					start.Arguments = maps.Clone(start.Arguments)
					mu.Lock()
					defer mu.Unlock()
					starts[start.ToolCallID] = append(starts[start.ToolCallID], start)
				}
			})
			t.Cleanup(func() { al.SetEventSyncTap(nil) })
			sid, done, _ := uat6cChiefStartTurn(t, al, make(chan struct{}))
			result := uat6cReceive(t, done, "activity hook turn completion")
			require.NoError(t, result.err)
			require.Equal(t, activity1460Done, result.text)
			activity1460Advertised(t, p, activity2313HookTool)
			if hook, ok := tc.hook.(*activity2313BeforeToolHook); ok {
				require.EqualValues(t, 1, hook.seen.Load(), "BeforeTool must see the fixture call once")
			}
			recorder.mu.Lock()
			invocations := append([]map[string]any(nil), recorder.invocations...)
			recorder.mu.Unlock()
			require.ElementsMatch(t, wantInvocations, invocations, "Execute receives exactly the genuine arguments for each call")

			mu.Lock()
			live := maps.Clone(starts)
			mu.Unlock()
			require.Len(t, live, len(tc.calls), "one live start ID per executed call")
			reopened, err := session.NewUnifiedStore(al.GetSessionStore().BaseDir())
			require.NoError(t, err, "open a fresh reader over the real transcript directory")
			t.Cleanup(func() { assert.NoError(t, reopened.Close()) })
			for _, call := range tc.calls {
				start := live[call.id]
				require.Len(t, start, 1, "one live start for %s", call.id)
				require.Equal(t, sid, start[0].SessionID)
				wantArgs := map[string]any{"item": call.wantItem}
				assert.Equal(t, wantArgs, start[0].Arguments, "live arguments for %s", call.id)

				saved := toolCallsFor(t, reopened, sid, call.id)
				require.Len(t, saved, 1, "one saved call after settlement for %s", call.id)
				require.Equal(t, "success", saved[0].Status, "the saved call for %s is completed", call.id)
				require.Equal(t, activity2313HookTool, saved[0].Tool)
				assert.Equal(t, wantArgs, saved[0].Parameters, "saved arguments for %s", call.id)
				assert2313HookActivityDescription(t, call.id, "live start", start[0], call.label)
				assert2313HookActivityDescription(t, call.id, "reopened result", saved[0], call.label)
			}
		})
	}
}

func assert2313HookActivityDescription(t *testing.T, id session.ToolCallID, carrier string, payload any, want string) {
	t.Helper()
	raw, err := json.Marshal(payload)
	require.NoError(t, err, "serialize %s for %s", carrier, id)
	got := activity2313SerializedText(t, raw, carrier, activity1460Field, "ActivityDescription")
	if want == "" {
		assert.Nil(t, got, "%s for %s must omit stale activity_description, not synthesize it from arguments", carrier, id)
		return
	}
	if assert.NotNil(t, got, "%s for %s must retain the model description", carrier, id) {
		assert.Equal(t, want, *got, "sanitized activity_description in %s for %s", carrier, id)
	}
}
