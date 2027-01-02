// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	activity1460Field = "activity_description"
	activity1460Done  = "Activity fixture complete."
	activity1460ID    = session.ToolCallID("call_activity_1460")
)

// Capture at the provider edge; keep the real turn, schema selection, registry
// validation and dispatch. Encode on receipt so later mutation can't change what
// the model was offered.
type activity1460Provider struct {
	*testutil.ScenarioProvider
	firstDefinitions []byte
}

func (p *activity1460Provider) Chat(ctx context.Context, messages []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	if p.firstDefinitions == nil {
		var err error
		p.firstDefinitions, err = json.Marshal(defs)
		if err != nil {
			return nil, err
		}
	}
	return p.ScenarioProvider.Chat(ctx, messages, defs, model, opts)
}

func activity1460Advertised(t *testing.T, p *activity1460Provider, name string) map[string]any {
	t.Helper()
	var defs []providers.ToolDefinition
	require.NoError(t, json.Unmarshal(p.firstDefinitions, &defs), "decode first provider request")
	var found []map[string]any
	for _, def := range defs {
		if def.Function.Name == name {
			found = append(found, def.Function.Parameters)
		}
	}
	require.Len(t, found, 1, "fixture tool %q must be offered exactly once", name)
	return found[0]
}

// The tool edge is inert so even the Bash fixture cannot spawn a process.
// Its embedded tool still supplies the real schema to discovery and validation.
type activity1460Recorder struct {
	tools.Tool
	mu          sync.Mutex
	invocations []map[string]any
}

func (r *activity1460Recorder) Execute(_ context.Context, args map[string]any) *tools.ToolResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.invocations = append(r.invocations, maps.Clone(args))
	return tools.NewToolResult("Activity fixture invoked.")
}

func (r *activity1460Recorder) requireInvocations(t *testing.T, want ...map[string]any) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	require.Equal(t, want, r.invocations, "exact argument maps at the tool's Execute boundary")
}

func activity1460Object() map[string]any {
	return map[string]any{
		"type": "object", "additionalProperties": false, "required": []any{"item"},
		"properties": map[string]any{"item": map[string]any{"type": "string"}},
	}
}

func activity1460Loop(t *testing.T, p *activity1460Provider, names ...string) (*AgentLoop, *tools.ToolRegistry) {
	t.Helper()
	al := newAutoTestLoop(t, p, false, func(cfg *config.Config) {
		cfg.Tools.FilterSensitiveData = true
		cfg.Sandbox.ToolPolicies = make(map[string]string, len(names))
		for _, name := range names {
			cfg.Sandbox.ToolPolicies[name] = "allow"
		}
		offerToolLevels(cfg, names...)
	})
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "fixture agent must exist")
	allowed := make(map[string]config.ToolPolicy, len(names))
	for _, name := range names {
		allowed[name] = config.ToolPolicyAllow
	}
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{GlobalPolicies: allowed, Policies: allowed})
	return al, inst.Tools
}

func Test1460ActivityDescription_AdvertisesOnlyOnEligibleModelSchemaCopies(t *testing.T) {
	const plain, owned, array, union = "activity_plain", "activity_owned", "activity_array", "activity_union"
	baseOwned := activity1460Object()
	ownedProps, hasOwnedProps := baseOwned["properties"].(map[string]any)
	require.True(t, hasOwnedProps, "fixture properties must be a map[string]any")
	ownedProps[activity1460Field] = map[string]any{"type": "integer", "description": "Tool-owned counter."}
	cases := []struct {
		name   string
		schema map[string]any
	}{
		{plain, activity1460Object()},
		{owned, baseOwned},
		{array, map[string]any{"type": "array", "items": map[string]any{"type": "string"}}},
		{union, map[string]any{"oneOf": []any{activity1460Object(), map[string]any{"type": "string"}}}},
	}
	p := &activity1460Provider{ScenarioProvider: testutil.NewScenario().WithText(activity1460Done)}
	al, registry := activity1460Loop(t, p, plain, owned, array, union)
	stubs := make(map[string]*autoStubTool, len(cases))
	for _, tc := range cases {
		// Each stub gets its own independently constructed copy, not the oracle.
		raw, err := json.Marshal(tc.schema)
		require.NoError(t, err)
		stub := &autoStubTool{name: tc.name}
		require.NoError(t, json.Unmarshal(raw, &stub.params))
		registry.Register(stub)
		stubs[tc.name] = stub
	}
	release := make(chan struct{})
	_, done, _ := uat6cChiefStartTurn(t, al, release)
	result := uat6cReceive(t, done, "schema advertisement turn")
	require.NoError(t, result.err)
	require.Equal(t, activity1460Done, result.text)

	for _, tc := range cases {
		advertised := activity1460Advertised(t, p, tc.name)
		if tc.name == plain {
			required, _ := advertised["required"].([]any)
			if !assert.ElementsMatch(t, []any{"item", activity1460Field}, required, "model-facing %s required = %v; want item and activity_description", tc.name, required) {
				assert.Equal(t, tc.schema, stubs[tc.name].Parameters(), "model advertisement must not modify tool schema")
				continue
			}
			props, ok := advertised["properties"].(map[string]any)
			require.True(t, ok, "plain object must keep its properties")
			field, ok := props[activity1460Field].(map[string]any)
			if !ok {
				t.Fatalf("model-facing %s schema is missing the activity_description property", tc.name)
			}
			assert.Equal(t, "string", field["type"], "activity_description must be text")
			prompt, _ := field["description"].(string)
			assert.NotEmpty(t, strings.TrimSpace(prompt), "model needs an explanation for the new field")
			delete(props, activity1460Field) // Only the decoded provider snapshot.
			advertised["required"] = []any{"item"}
		}
		assert.Equal(t, tc.schema, advertised, "%s: preserve all other schema constraints", tc.name)
		assert.Equal(t, tc.schema, stubs[tc.name].Parameters(), "%s: model advertisement must not modify tool schema", tc.name)
	}
}

func Test1460ActivityDescription_StripsOnlyOmnipusOwnedInputBeforeInvocation(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		want      map[string]any
	}{
		{"provided", `{"item":"ledger","activity_description":"Checking the ledger"}`, map[string]any{"item": "ledger"}},
		{"omitted", `{"item":"ledger"}`, map[string]any{"item": "ledger"}},
		{"blank", `{"item":"ledger","activity_description":" \t\n "}`, map[string]any{"item": "ledger"}},
		{"not_text", `{"item":"ledger","activity_description":false}`, map[string]any{"item": "ledger"}},
		{"tool_owned", `{"item":"ledger","activity_description":17}`, map[string]any{"item": "ledger", activity1460Field: float64(17)}},
		{"unaugmented_union", `{"item":"ledger","activity_description":17}`, map[string]any{"item": "ledger", activity1460Field: float64(17)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const name = "activity_lookup"
			p := &activity1460Provider{ScenarioProvider: testutil.NewScenario().WithToolCall(name, tc.raw).WithText(activity1460Done)}
			al, registry := activity1460Loop(t, p, name)
			schema := activity1460Object() // Closed schema: validating before stripping rejects the extra field.
			switch tc.name {
			case "tool_owned":
				props, hasProps := schema["properties"].(map[string]any)
				require.True(t, hasProps, "fixture properties must be a map[string]any")
				props[activity1460Field] = map[string]any{"type": "integer"}
				schema["required"] = []any{"item", activity1460Field}
			case "unaugmented_union":
				// This branch allows the same-named input as an ordinary extra.
				schema["additionalProperties"] = true
				schema = map[string]any{"oneOf": []any{schema, map[string]any{"type": "string"}}}
			}
			recorder := &activity1460Recorder{Tool: &autoStubTool{name: name, params: schema}}
			registry.Register(recorder)
			_, done, _ := uat6cChiefStartTurn(t, al, make(chan struct{}))
			result := uat6cReceive(t, done, "activity argument turn")
			require.NoError(t, result.err)
			require.Equal(t, activity1460Done, result.text)
			activity1460Advertised(t, p, name)
			recorder.requireInvocations(t, tc.want)
		})
	}
}

func Test1460ActivityDescription_BashKeepsInvocationAndMasksDisplayCopy(t *testing.T) {
	const command = "echo fixture"
	const fakeSecret = "fake-1460-credential-never-real"
	const tail = "outside-the-display-cap"
	description := "Checking\nfixture " + fakeSecret + " " + strings.Repeat("é", 85) + " " + tail
	wantInvocation := map[string]any{"command": command, "description": description}
	raw, err := json.Marshal(wantInvocation)
	require.NoError(t, err)
	p := &activity1460Provider{ScenarioProvider: testutil.NewScenario().WithToolCalls([]providers.ToolCall{{
		ID: string(activity1460ID), Function: &providers.FunctionCall{Name: "bash", Arguments: string(raw)},
	}}).WithToolCall("bash", `{"command":"echo omitted"}`).WithText(activity1460Done)}
	al, registry := activity1460Loop(t, p, "bash")
	cfg := al.GetConfig()
	cfg.RegisterSensitiveValues([]string{fakeSecret})
	t.Cleanup(func() { cfg.RegisterSensitiveValues(nil) })
	bash, ok := registry.Get("bash")
	require.True(t, ok, "fixture must use the registered Bash schema")
	require.IsType(t, &tools.ExecTool{}, bash)
	wantSchema, err := json.Marshal(bash.Parameters())
	require.NoError(t, err)
	recorder := &activity1460Recorder{Tool: bash}
	registry.RegisterReplacing(recorder)

	var mu sync.Mutex
	var starts []ToolExecStartPayload
	al.SetEventSyncTap(func(event Event) {
		if start, isStart := event.Payload.(ToolExecStartPayload); isStart && start.ToolCallID == activity1460ID {
			mu.Lock()
			defer mu.Unlock()
			start.Arguments = maps.Clone(start.Arguments)
			starts = append(starts, start)
		}
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })
	sid, done, _ := uat6cChiefStartTurn(t, al, make(chan struct{}))
	result := uat6cReceive(t, done, "Bash description turn")
	require.NoError(t, result.err)
	require.Equal(t, activity1460Done, result.text)
	recorder.requireInvocations(t, wantInvocation, map[string]any{"command": "echo omitted"})
	advertised := activity1460Advertised(t, p, "bash")
	required, _ := advertised["required"].([]any)
	assert.ElementsMatch(t, []any{"description"}, required, "Bash's existing description is required only for the model")
	delete(advertised, "required")
	gotSchema, err := json.Marshal(advertised)
	require.NoError(t, err)
	assert.JSONEq(t, string(wantSchema), string(gotSchema), "Bash must not get an added activity_description or any other schema change")
	registeredSchema, err := json.Marshal(recorder.Parameters())
	require.NoError(t, err)
	assert.JSONEq(t, string(wantSchema), string(registeredSchema), "Bash's invocation schema must remain unchanged")

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, starts, 1, "the fixture call must have one live start")
	require.Equal(t, sid, starts[0].SessionID)
	require.Equal(t, "bash", starts[0].Tool)
	calls := toolCallsFor(t, al.GetSessionStore(), sid, activity1460ID)
	require.NotEmpty(t, calls, "saved display copy of the Bash call")
	shown, ok := starts[0].Arguments["description"].(string)
	require.True(t, ok, "Bash start must carry the display description in its existing argument copy")
	assert.True(t, strings.HasPrefix(shown, "Checking fixture "), "display retains and normalizes the useful prefix: %q", shown)
	assert.NotContains(t, shown, "\n", "description is one line")
	assert.NotContains(t, shown, fakeSecret, "display must mask the credential even before the cap")
	assert.Contains(t, shown, "ééé", "masking must preserve the ordinary text after the credential")
	assert.NotContains(t, shown, tail, "display must omit the over-cap tail")
	assert.True(t, utf8.ValidString(shown), "the display cap must not split a UTF-8 character")
	assert.LessOrEqual(t, utf8.RuneCountInString(shown), 80, "F5 display cap")
	wantDisplay := map[string]any{"command": command, "description": shown}
	assert.Equal(t, wantDisplay, starts[0].Arguments, "the live copy only changes the description")
	for _, call := range calls {
		assert.Equal(t, wantDisplay, call.Parameters, "saved %s copy must match the live display copy", call.Status)
	}
}
