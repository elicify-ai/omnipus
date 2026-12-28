package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

const laneB2ImagePairKey = "agents.defaults.image_creation_model"

func (f *laneB2ImageRESTFixture) wireTools() *runContextWithOptions {
	rc := &runContextWithOptions{
		homePath: f.api.homePath, configPath: f.api.configPath(), cfg: f.api.agentLoop.GetConfig(),
		agentLoop: f.api.agentLoop, credStore: f.api.credStore, runningServices: &services{restAPIRef: f.api},
		centralMCPReg: tools.NewMCPRegistry(),
	}
	rc.wireSystemTools()
	return rc
}

func laneB2RegisteredImageTool(t *testing.T, rc *runContextWithOptions, name string) tools.Tool {
	t.Helper()
	tool, found := rc.centralBuiltinReg.Get(name)
	if !found {
		t.Fatalf("BLOCKED: %s not registered — required by #2310 T-05/T-15", name)
	}
	return tool
}

func laneB2SetConfigArgs(key string, value any) map[string]any {
	return map[string]any{"key": key, "value": value}
}

func laneB2ConfigBody(t *testing.T, defaults map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"agents": map[string]any{"defaults": defaults}})
	require.NoError(t, err)
	return string(raw)
}

func laneB2ExpectImageToolRefusal(t *testing.T, r *tools.ToolResult, message string) {
	t.Helper()
	require.True(t, r.IsError, r.ForLLM)
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(r.ForLLM), &got))
	require.Equal(t, map[string]any{"success": false, "error": map[string]any{
		"code": "INVALID_INPUT", "message": message,
		"suggestion": "Nothing was changed. list_models shows in image_models what can be chosen",
	}}, got)
}

// T-05 / S-32: all three writers must give the same semantic refusal
// before mutating stored or running config. The real gateway boot registry's
// set_config runs the same named-operation writer it uses in the product.
func TestLaneB22310ImageModelRefusalsMatchAcrossTheThreeWriters(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	resp, err := server.Client().Get(server.URL)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
	require.EqualValues(t, 1, requests.Load(), "instrument: requests to the configured own address are observable")
	own := laneB2ImageProvider("openrouter", "chat-route", laneB2OpenRouterRef)
	own.APIBase = server.URL
	own.Protocol = "openai-compatible"
	const unsupportedRef = "B2_IMAGES_UNPROVEN_ANTHROPIC_REF"
	f := newLaneB2ImageREST(t, []*config.ModelConfig{own,
		laneB2ImageProvider("minimax-coding-plan", "MiniMax-M3", laneB2MiniMaxRef),
		laneB2ImageProvider("anthropic", "anthropic-fixture-model", unsupportedRef),
		{Provider: "openai-chatgpt", Model: "gpt-5.4", AuthMethod: config.AuthMethodSignIn},
	}, laneB2OpenRouterRef, laneB2MiniMaxRef, unsupportedRef)
	f.requireRoute(t, laneB2ImageModelPath)
	set := laneB2RegisteredImageTool(t, f.wireTools(), "set_config")
	const chosen = "MiniMax-H3-Image"
	laneB2ImageExpectModel(t, f.request(http.MethodPut, laneB2ImageModelPath, laneB2ImagePutBody(t, "minimax-coding-plan", chosen)), "minimax-coding-plan", chosen, "ready", "")
	before := f.raw(t)
	for _, tc := range []struct{ name, provider, model, field, message string }{
		{"blank_provider", " ", "x", "provider", "provider is required"},
		{"blank_model", "minimax-coding-plan", " ", "model", "model is required"},
		{"unknown", "never-configured", "x", "provider", "provider not configured"},
		{"unproven", "anthropic", "anthropic-fixture-model", "provider", "provider cannot make pictures"},
		{"signed_out", "openai-chatgpt", "gpt-image-2", "provider", "provider not connected"},
		{"own_address", "openrouter", "x", "provider", "provider uses its own address"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pair := map[string]any{"provider": tc.provider, "model": tc.model}
			defaults := map[string]any{"image_creation_model": pair}
			for _, call := range []struct{ path, body string }{
				{laneB2ImageModelPath, laneB2ImagePutBody(t, tc.provider, tc.model)},
				{"/api/v1/config", laneB2ConfigBody(t, defaults)},
			} {
				e := laneB2ImageError(t, f.request(http.MethodPut, call.path, call.body), http.StatusBadRequest)
				require.NotNil(t, e.Field)
				require.Equal(t, tc.field, *e.Field, call.path)
				require.Equal(t, tc.message, e.Error, call.path)
				require.Equal(t, before, f.raw(t), call.path)
			}
			leaf, value := laneB2ImageProviderKey, tc.provider
			if tc.field == "model" {
				leaf, value = laneB2ImageModelKey, tc.model
			}
			for _, args := range []map[string]any{
				laneB2SetConfigArgs(laneB2ImagePairKey, pair),
				laneB2SetConfigArgs("agents.defaults", defaults),
				laneB2SetConfigArgs(leaf, value),
			} {
				laneB2ExpectImageToolRefusal(t, set.Execute(t.Context(), args), tc.message)
				require.Equal(t, before, f.raw(t), "tool key %v", args["key"])
			}
			laneB2ImageExpectModel(t, f.request(http.MethodGet, laneB2ImageModelPath, ""), "minimax-coding-plan", chosen, "ready", "")
			require.EqualValues(t, 1, requests.Load(), "no validation request reached the configured private destination")
		})
	}
	f.expectAudit(t, []string{"", "", "minimax-coding-plan", chosen})
}

func TestLaneB22310ImageModelOtherWritersMergeOrClearWhileSignedOut(t *testing.T) {
	f := newLaneB2ImageREST(t, []*config.ModelConfig{laneB2ImageProvider("openrouter", "chat-route", laneB2OpenRouterRef)}, laneB2OpenRouterRef)
	f.requireRoute(t, laneB2ImageModelPath)
	set := laneB2RegisteredImageTool(t, f.wireTools(), "set_config")
	const old = "typed/keep-provider"
	const newer = "typed/replacement"
	setOK := func(key string, value any) {
		t.Helper()
		r := set.Execute(t.Context(), laneB2SetConfigArgs(key, value))
		require.False(t, r.IsError, r.ForLLM)
	}
	restOK := func(body string) {
		t.Helper()
		w := f.request(http.MethodPut, "/api/v1/config", body)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	}
	setOK(laneB2ImagePairKey, nil)
	f.expectDisk(t, "", "")
	absent := f.raw(t)
	for _, tc := range []struct{ leaf, value, missing, message string }{
		{"provider", "openrouter", "model", "model is required"},
		{"model", old, "provider", "provider is required"},
	} {
		pair := map[string]any{tc.leaf: tc.value}
		e := laneB2ImageError(t, f.request(http.MethodPut, "/api/v1/config", laneB2ConfigBody(t, map[string]any{"image_creation_model": pair})), 400)
		require.NotNil(t, e.Field)
		require.Equal(t, tc.missing, *e.Field)
		require.Equal(t, tc.message, e.Error)
		require.Equal(t, absent, f.raw(t), "REST half-pair must not change config bytes")
		for _, args := range []map[string]any{laneB2SetConfigArgs(laneB2ImagePairKey, pair), laneB2SetConfigArgs(laneB2ImagePairKey+"."+tc.leaf, tc.value), laneB2SetConfigArgs("agents.defaults", map[string]any{"image_creation_model": pair})} {
			laneB2ExpectImageToolRefusal(t, set.Execute(t.Context(), args), tc.message)
			require.Equal(t, absent, f.raw(t), "tool half-pair at %v must not change config bytes", args["key"])
		}
		f.expectDisk(t, "", "")
	}
	f.expectAudit(t)
	require.NotEmpty(t, absent, "fixture began with an actual config file")
	restOK(laneB2ConfigBody(t, map[string]any{"image_creation_model": map[string]any{"provider": "openrouter", "model": old}}))
	setOK(laneB2ImagePairKey, map[string]any{"model": newer})
	f.expectDisk(t, "openrouter", newer)
	before := f.raw(t)
	e := laneB2ImageError(t, f.request(http.MethodPut, "/api/v1/config", laneB2ConfigBody(t, map[string]any{"image_creation_model": map[string]any{"model": "replace-not-merge"}})), 400)
	require.NotNil(t, e.Field)
	require.Equal(t, "provider", *e.Field)
	require.Equal(t, "provider is required", e.Error)
	require.Equal(t, before, f.raw(t))

	require.NoError(t, f.api.credStore.Delete(laneB2OpenRouterRef))
	restOK(`{"gateway":{"port":8083}}`)
	setOK("agents.defaults", map[string]any{"temperature": 0.125})
	f.expectDisk(t, "openrouter", newer)
	require.Equal(t, 8083, f.api.agentLoop.GetConfig().Gateway.Port)
	temperature := f.api.agentLoop.GetConfig().Agents.Defaults.Temperature
	require.NotNil(t, temperature)
	require.Equal(t, 0.125, *temperature)
	laneB2ImageExpectModel(t, f.request(http.MethodGet, laneB2ImageModelPath, ""), "openrouter", newer, "unavailable", "not_connected")
	setOK(laneB2ImagePairKey, nil)
	f.expectDisk(t, "", "")
	require.NoError(t, f.api.credStore.Set(laneB2OpenRouterRef, "fixture-only-restored"))
	setOK(laneB2ImagePairKey, map[string]any{"provider": "openrouter", "model": newer})
	require.NoError(t, f.api.credStore.Delete(laneB2OpenRouterRef))
	restOK(laneB2ConfigBody(t, map[string]any{"temperature": 0.25}))
	f.expectDisk(t, "", "")
	require.Equal(t, "no image model", laneB2ImageError(t, f.request(http.MethodGet, laneB2ImageModelPath, ""), 404).Error)
	expectImageWriterAudit(t, f.audit,
		imageWriterAudit{[2]string{}, [2]string{"openrouter", old}, laneB2Source},
		imageWriterAudit{[2]string{"openrouter", old}, [2]string{"openrouter", newer}, ""},
		imageWriterAudit{[2]string{"openrouter", newer}, [2]string{}, ""},
		imageWriterAudit{[2]string{}, [2]string{"openrouter", newer}, ""},
		imageWriterAudit{[2]string{"openrouter", newer}, [2]string{}, laneB2Source},
	)
}

// FR-06: the bound counts characters, not UTF-8 bytes. The dedicated
// route rejects an overlong request at the contract boundary; the other
// writers give the exact semantic error because they accept generic config.
func TestLaneB22310ImageModelWritersEnforceThe256CharacterLimit(t *testing.T) {
	f := newLaneB2ImageREST(t, []*config.ModelConfig{laneB2ImageProvider("openrouter", "chat-route", laneB2OpenRouterRef)}, laneB2OpenRouterRef)
	f.requireRoute(t, laneB2ImageModelPath)
	set := laneB2RegisteredImageTool(t, f.wireTools(), "set_config")
	const provider, message = "openrouter", "model must be at most 256 characters"
	body := func(model string) string {
		return laneB2ConfigBody(t, map[string]any{"image_creation_model": map[string]any{"provider": provider, "model": model}})
	}
	model255, model256, model257 := strings.Repeat("é", 255), strings.Repeat("é", 256), strings.Repeat("é", 257)
	laneB2ImageExpectModel(t, f.request(http.MethodPut, laneB2ImageModelPath, laneB2ImagePutBody(t, provider, model255)), provider, model255, "ready", "")
	res := f.request(http.MethodPut, "/api/v1/config", body(model256))
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	r := set.Execute(t.Context(), laneB2SetConfigArgs(laneB2ImageModelKey, model255))
	require.False(t, r.IsError, r.ForLLM)
	laneB2ImageExpectModel(t, f.request(http.MethodPut, laneB2ImageModelPath, laneB2ImagePutBody(t, provider, model256)), provider, model256, "ready", "")
	f.expectDisk(t, provider, model256)
	before := f.raw(t)
	err := laneB2ImageError(t, f.request(http.MethodPut, laneB2ImageModelPath, laneB2ImagePutBody(t, provider, model257)), http.StatusBadRequest)
	require.Nil(t, err.Field)
	require.True(t, strings.HasPrefix(err.Error, "request body does not match ImageModelUpdateRequest: "), err.Error)
	require.Equal(t, before, f.raw(t), "typed request refusal")
	err = laneB2ImageError(t, f.request(http.MethodPut, "/api/v1/config", body(model257)), http.StatusBadRequest)
	require.NotNil(t, err.Field)
	require.Equal(t, "model", *err.Field)
	require.Equal(t, message, err.Error)
	require.Equal(t, before, f.raw(t), "generic request refusal")
	laneB2ExpectImageToolRefusal(t, set.Execute(t.Context(), laneB2SetConfigArgs(laneB2ImageModelKey, model257)), message)
	require.Equal(t, before, f.raw(t), "tool refusal")
	laneB2ImageExpectModel(t, f.request(http.MethodGet, laneB2ImageModelPath, ""), provider, model256, "ready", "")
	expectImageWriterAudit(t, f.audit,
		imageWriterAudit{[2]string{}, [2]string{provider, model255}, laneB2Source},
		imageWriterAudit{[2]string{provider, model255}, [2]string{provider, model256}, laneB2Source},
		imageWriterAudit{[2]string{provider, model256}, [2]string{provider, model255}, ""},
		imageWriterAudit{[2]string{provider, model255}, [2]string{provider, model256}, laneB2Source},
	)
}

type imageWriterAudit struct {
	before, after [2]string
	sourceIP      string
}

func expectImageWriterAudit(t *testing.T, dir string, want ...imageWriterAudit) {
	t.Helper()
	entries := readAuditEntries(t, dir, laneB2ImageAuditEvent)
	require.Len(t, entries, len(want), "each persisted pair change emits one entry; no other operation does")
	for i, row := range want {
		details := map[string]any{
			"old_provider": row.before[0], "old_model": row.before[1],
			"new_provider": row.after[0], "new_model": row.after[1],
		}
		if row.sourceIP != "" {
			details["source_ip"] = row.sourceIP
		}
		require.Equal(t, "allow", entries[i]["decision"], "event %d", i+1)
		require.Equal(t, details, entries[i]["details"], "event %d", i+1)
	}
}
