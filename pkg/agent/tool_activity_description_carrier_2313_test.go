// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"encoding/json"
	"maps"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// F5: a real admitted non-Bash call carries model-authored activity separately
// from genuine arguments, both at live start and in the completed transcript.
func Test2313ToolActivityDescriptionCarrier(t *testing.T) {
	const fakeFirst, fakeSecond = "fixture-private-alpha", "fixture-private-bravo"
	const prefix = "Reviewing records "
	// F5 caps at 80 characters, not bytes. The 81st rune is visibly different.
	atCap := prefix + strings.Repeat("é", 80-len(prefix))
	type scenario struct {
		name, description, want string
		provided, owned, masked bool
	}
	for _, tc := range []scenario{
		{name: "normalized_and_capped", provided: true, description: "  Reviewing\r\nrecords\t " + strings.TrimPrefix(atCap, prefix) + "X", want: atCap},
		{name: "sensitive_values_removed", provided: true, masked: true, description: "Reviewing " + fakeFirst + " near " + fakeSecond + " for review"},
		{name: "omitted"},
		{name: "blank", provided: true, description: " \r\n\t "},
		{name: "tool_owned", provided: true, owned: true, description: "Keep this genuine argument"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live, saved := run2313ToolActivityCarrier(t, tc.description, tc.provided, tc.owned, []string{fakeFirst, fakeSecond})
			for _, carrier := range []struct {
				name string
				text *string
			}{{"live start", live}, {"reopened completed call", saved}} {
				if !tc.masked && tc.want == "" {
					assert.Nil(t, carrier.text, "%s must omit activity_description, not synthesize a label from arguments", carrier.name)
					continue
				}
				if !assert.NotNil(t, carrier.text, "%s must carry separate activity_description metadata", carrier.name) {
					continue
				}
				if !tc.masked {
					assert.Equal(t, tc.want, *carrier.text, "%s must normalize the model's text to one line and cap it at 80 runes", carrier.name)
					continue
				}
				assert.NotContains(t, *carrier.text, fakeFirst, "%s exposed the first synthetic sensitive value", carrier.name)
				assert.NotContains(t, *carrier.text, fakeSecond, "%s exposed the second synthetic sensitive value", carrier.name)
				assert.Regexp(t, `^Reviewing [^\r\n]*near [^\r\n]*for review$`, *carrier.text, "%s must retain the ordinary model-authored text on one line", carrier.name)
			}
			assert.Equal(t, live, saved, "the completed transcript must preserve the live display metadata")
		})
	}
}

func run2313ToolActivityCarrier(t *testing.T, description string, provided, owned bool, sensitive []string) (live, saved *string) {
	t.Helper()
	const name = "activity_carrier_lookup"
	const callID = session.ToolCallID("call_activity_carrier_2313")
	const item = "ledger-argument-not-display-text"
	args := map[string]any{"item": item}
	if provided {
		args[activity1460Field] = description
	}
	rawArgs, err := json.Marshal(args)
	require.NoError(t, err)
	p := &activity1460Provider{ScenarioProvider: testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{scriptedToolCall(string(callID), name, string(rawArgs))}).
		WithText(activity1460Done)}
	al, registry := activity1460Loop(t, p, name)
	cfg := al.GetConfig()
	cfg.RegisterSensitiveValues(sensitive)
	t.Cleanup(func() { cfg.RegisterSensitiveValues(nil) })

	schema := activity1460Object() // Closed schema guards stripping before validation.
	wantArgs := map[string]any{"item": item}
	if owned {
		props, hasProps := schema["properties"].(map[string]any)
		require.True(t, hasProps, "fixture properties must be a map[string]any")
		props[activity1460Field] = map[string]any{"type": "string"}
		schema["required"] = []any{"item", activity1460Field}
		wantArgs[activity1460Field] = description
	}
	recorder := &activity1460Recorder{Tool: &autoStubTool{name: name, params: schema}}
	registry.Register(recorder)

	type startSnapshot struct {
		payload ToolExecStartPayload
		raw     []byte
		err     error
	}
	var mu sync.Mutex
	var starts []startSnapshot
	al.SetEventSyncTap(func(event Event) {
		if start, ok := event.Payload.(ToolExecStartPayload); ok && start.ToolCallID == callID {
			raw, marshalErr := json.Marshal(start) //nolint:musttag // Serialize the real internal event, including its untagged fields, to verify the emitted metadata.
			start.Arguments = maps.Clone(start.Arguments)
			mu.Lock()
			defer mu.Unlock()
			starts = append(starts, startSnapshot{payload: start, raw: raw, err: marshalErr})
		}
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })
	sid, done, _ := uat6cChiefStartTurn(t, al, make(chan struct{}))
	result := uat6cReceive(t, done, "activity description carrier turn completion")
	require.NoError(t, result.err)
	require.Equal(t, activity1460Done, result.text)
	activity1460Advertised(t, p, name)
	recorder.requireInvocations(t, wantArgs)

	mu.Lock()
	snapshots := append([]startSnapshot(nil), starts...)
	mu.Unlock()
	require.Len(t, snapshots, 1, "one live start for the invoked fixture call")
	start := snapshots[0]
	require.NoError(t, start.err, "serialize live start as emitted")
	require.Equal(t, sid, start.payload.SessionID)
	require.Equal(t, name, start.payload.Tool)
	assert.Equal(t, wantArgs, start.payload.Arguments, "live argument map is only genuine tool input")

	reopened, err := session.NewUnifiedStore(al.GetSessionStore().BaseDir())
	require.NoError(t, err, "open a fresh reader over the real transcript directory")
	t.Cleanup(func() { assert.NoError(t, reopened.Close()) })
	calls := toolCallsFor(t, reopened, sid, callID)
	require.Len(t, calls, 1, "settlement must leave one saved call for the admitted ID")
	require.Equal(t, "success", calls[0].Status, "the reopened record must be the completed call")
	require.Equal(t, name, calls[0].Tool)
	assert.Equal(t, wantArgs, calls[0].Parameters, "saved argument map is only genuine tool input")
	rawSaved, err := json.Marshal(calls[0])
	require.NoError(t, err, "serialize the reopened call")
	// ToolExecStartPayload is an internal event with untagged fields, unlike
	// the persisted ToolCall; accept its default Go spelling or an explicit tag.
	return activity2313SerializedText(t, start.raw, "live start", activity1460Field, "ActivityDescription"),
		activity2313SerializedText(t, rawSaved, "reopened completed call", activity1460Field)
}

// Decode only top-level fields, so a leaked argument cannot satisfy the
// assertion and the test builds against a baseline with neither carrier field.
func activity2313SerializedText(t *testing.T, raw []byte, carrier string, keys ...string) *string {
	t.Helper()
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fields), "decode serialized %s", carrier)
	var text *string
	for _, key := range keys {
		if value, ok := fields[key]; ok {
			require.Nil(t, text, "%s has duplicate activity description fields", carrier)
			require.NoError(t, json.Unmarshal(value, &text), "%s.%s must be text", carrier, key)
			require.NotNil(t, text, "%s.%s must be omitted rather than null", carrier, key)
		}
	}
	return text
}
