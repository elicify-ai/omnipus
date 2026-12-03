// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

// provider_keycheck_2029_red_test.go — RED tests for issue #2029 at the
// Settings surfaces: PUT /api/v1/providers/{id} (the save-time key check)
// and POST /api/v1/providers/{id}/test (the Test button).
//
// Oracle: /workspace/logs/2029/report.md — "Smallest fix (proposed, not
// built)" and its table "Failing tests first". Expected values derive from
// that report, never from running the implementation.
//
//   - A custom row saved with protocol "anthropic" must have its protocol
//     reach the key-check probe, which must then call POST {base minus
//     /v1}/v1/messages with x-api-key and anthropic-version and no Bearer —
//     the address the chat runtime uses. Today the probe goes to
//     {base}/chat/completions regardless (report §1, §3).
//   - A NEW catalog row saved without a model must be probed and STORED
//     with a model from its catalog row, never the "default" placeholder
//     (report §5, fix step 2).
//   - A running local server that answers 404 model-not-found must not be
//     reported as "the local server doesn't seem to be running" (report §4,
//     fix step 3).
//
// Each test asserts the CORRECT behaviour, so a FAIL today is the bug
// reproduction. No production code is changed by this file; the harness
// mirrors provider_validation_test.go (same stub style, same rate-limit
// isolation, no live provider calls).

package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/onboarding"
	providers_pkg "github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// newKeyCheck2029API builds a restAPI against an empty config (no provider
// rows yet), with the REAL process catalog wired for admission, a unlocked
// credential store, and a synchronous no-op reload — the same wiring
// provider_validation_test.go uses.
func newKeyCheck2029API(t *testing.T) *restAPI {
	t.Helper()
	t.Setenv("OMNIPUS_MASTER_KEY", testMasterKeyValidation)

	tmpDir := t.TempDir()
	require.NoError(t, os.WriteFile(tmpDir+"/config.json",
		[]byte(`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[]}`), 0o600))

	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:         tmpDir,
				DefaultModel: config.DefaultModel{Model: "test-model"},
				MaxTokens:    4096,
			},
		},
	}
	msgBus := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	al.SetReloadFunc(func() error {
		defer al.ClearReloadPending()
		return nil
	})

	credStore := credentials.NewStore(tmpDir + "/credentials.json")
	require.NoError(t, credentials.Unlock(credStore))

	api := &restAPI{
		agentLoop:     al,
		homePath:      tmpDir,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(tmpDir),
		taskStore:     task.New(tmpDir + "/tasks"),
		credStore:     credStore,
	}
	api.providerCatalog = providers_pkg.ProviderCatalog()
	return api
}

// kc2029Seen is one upstream request as a kc2029 stub observed it.
type kc2029Seen struct {
	Method, Path, Model, Authorization string
	XAPIKey, Bearer, AnthropicVersion  bool
}

// kc2029Recorder collects what a kc2029 stub saw, race-safely.
type kc2029Recorder struct {
	mu   sync.Mutex
	seen []kc2029Seen
}

func (r *kc2029Recorder) add(s kc2029Seen) {
	r.mu.Lock()
	r.seen = append(r.seen, s)
	r.mu.Unlock()
}

func (r *kc2029Recorder) list() []kc2029Seen {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]kc2029Seen(nil), r.seen...)
}

// postsTo returns the POST requests the stub saw at exactly path.
func (r *kc2029Recorder) postsTo(path string) []kc2029Seen {
	all := r.list()
	out := make([]kc2029Seen, 0, len(all))
	for _, s := range all {
		if s.Method == http.MethodPost && s.Path == path {
			out = append(out, s)
		}
	}
	return out
}

// kc2029ReadModel decodes the "model" field of a stubbed request body.
func kc2029ReadModel(req *http.Request) string {
	b, _ := io.ReadAll(req.Body)
	var v struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(b, &v)
	return v.Model
}

// kc2029Observe records one request and returns its model.
func kc2029Observe(r *kc2029Recorder, req *http.Request) string {
	s := kc2029Seen{
		Method:           req.Method,
		Path:             req.URL.Path,
		Model:            kc2029ReadModel(req),
		Authorization:    req.Header.Get("Authorization"),
		XAPIKey:          req.Header.Get("X-Api-Key") != "",
		Bearer:           strings.HasPrefix(req.Header.Get("Authorization"), "Bearer "),
		AnthropicVersion: req.Header.Get("Anthropic-Version") != "",
	}
	r.add(s)
	return s.Model
}

// kc2029AnthropicStub behaves like an Anthropic-protocol endpoint mounted at
// the stub root: only /v1/messages exists (authenticating x-api-key) plus a
// GET /models list (the /test route resolves probe candidates through it);
// every other address — including /chat/completions, where the key check
// sends its probe today — answers 404 not_found_error.
func kc2029AnthropicStub(t *testing.T, goodKey string) (string, *kc2029Recorder) {
	t.Helper()
	rec := &kc2029Recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		kc2029Observe(rec, req)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/models"):
			_, _ = io.WriteString(w, `{"data":[{"id":"claude-sonnet-4-6"}]}`)
		case req.Method == http.MethodPost && req.URL.Path == "/v1/messages":
			if req.Header.Get("X-Api-Key") != goodKey {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"probe","content":[{"type":"text","text":"h"}],"stop_reason":"max_tokens","usage":{"input_tokens":1,"output_tokens":1}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"not_found_error","message":"Not Found"}}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, rec
}

// kc2029OpenAIStub behaves like api.openai.com for an unknown model id: a
// valid key asking for the placeholder model "default" gets 404
// model_not_found (the observed upstream shape); any other model id gets a
// valid completion.
func kc2029OpenAIStub(t *testing.T) (string, *kc2029Recorder) {
	t.Helper()
	rec := &kc2029Recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		m := kc2029Observe(rec, req)
		w.Header().Set("Content-Type", "application/json")
		if req.Method != http.MethodPost || req.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"message":"not found"}}`)
			return
		}
		if m == "default" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"message":"The model `+"`default`"+` does not exist or you do not have access to it.","type":"invalid_request_error","param":null,"code":"model_not_found"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"c","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"h"},"finish_reason":"length"}]}`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, rec
}

// kc2029OllamaStub behaves like a RUNNING local Ollama server whose pulled
// models do not include the one asked for: every POST answers 404 with
// Ollama's model-not-found body.
func kc2029OllamaStub(t *testing.T) (string, *kc2029Recorder) {
	t.Helper()
	rec := &kc2029Recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		kc2029Observe(rec, req)
		w.Header().Set("Content-Type", "application/json")
		if req.Method == http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"message":"model \"llama3.1\" not found, try pulling it first","type":"api_error","param":null,"code":null}}`)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"models":[]}`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, rec
}

// kc2029NoEnumerationStub behaves like a private Anthropic-protocol
// deployment that offers NO model list: GET /v1/models — and every other
// address except the one real completion — answers 404, and POST /v1/
// messages succeeds only with the good key AND the deployment's own model
// id. A probe can therefore only pass by firing the row's STORED model at
// /v1/messages; there is nothing to enumerate a candidate from. Unlike
// kc2029AnthropicStub, which always offers a model list, this stub can see
// the /test gap where the stored model is never passed to the key check.
func kc2029NoEnumerationStub(t *testing.T, goodKey, goodModel string) (string, *kc2029Recorder) {
	t.Helper()
	rec := &kc2029Recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		m := kc2029Observe(rec, req)
		w.Header().Set("Content-Type", "application/json")
		if req.Method == http.MethodPost && req.URL.Path == "/v1/messages" &&
			req.Header.Get("X-Api-Key") == goodKey && m == goodModel {
			_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"`+goodModel+`","content":[{"type":"text","text":"h"}],"stop_reason":"max_tokens","usage":{"input_tokens":1,"output_tokens":1}}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"not_found_error","message":"this deployment offers no model list"}}`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, rec
}

// kc2029EnumeratedAnthropicStub behaves like a private Anthropic-protocol
// deployment that DOES offer a model list: GET /v1/models answers exactly
// goodModel, and POST /v1/messages succeeds only with the good key AND that
// model — any other model id, including the generated new-row placeholder
// "default" (no host serves it), is answered 404 model-not-found. Where
// kc2029AnthropicStub accepts any model and kc2029NoEnumerationStub offers
// no list at all, this stub can see whether /test KEPT enumerating a real
// deployment model when a saved row only carries the placeholder.
func kc2029EnumeratedAnthropicStub(t *testing.T, goodKey, goodModel string) (string, *kc2029Recorder) {
	t.Helper()
	rec := &kc2029Recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		m := kc2029Observe(rec, req)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case req.Method == http.MethodGet && req.URL.Path == "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"`+goodModel+`"}]}`)
		case req.Method == http.MethodPost && req.URL.Path == "/v1/messages" &&
			req.Header.Get("X-Api-Key") == goodKey && m == goodModel:
			_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"`+goodModel+`","content":[{"type":"text","text":"h"}],"stop_reason":"max_tokens","usage":{"input_tokens":1,"output_tokens":1}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"not_found_error","message":"no such model or address"}}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, rec
}

// kc2029RequireSeen fails the test when the stub saw no request at all.
func kc2029RequireSeen(t *testing.T, rec *kc2029Recorder) {
	t.Helper()
	if len(rec.list()) == 0 {
		t.Fatalf("instrument check: the stub server saw no request — the probe did not run")
	}
}

// TestPutProvider_CustomAnthropicRow_ProbesMessages is report table row 4:
// a custom row (id not in the catalog) saved with protocol "anthropic" must
// have that protocol reach the save-time key check, which must then probe
// POST {base minus /v1}/v1/messages with x-api-key and anthropic-version
// and no Bearer — and classify the valid key as valid. Today the request's
// protocol never reaches the probe: ValidateInput has no Protocol field and
// a custom row has no catalog row to read one from, so the probe goes to
// /chat/completions, the Anthropic-shaped stub answers 404, and the row is
// saved with a false "unreachable" warning (report §1 custom row, §3).
func TestPutProvider_CustomAnthropicRow_ProbesMessages(t *testing.T) {
	api := newKeyCheck2029API(t)
	srvURL, rec := kc2029AnthropicStub(t, "good")

	body := `{"api_key":"good","api_base":"` + srvURL + `","protocol":"anthropic","model":"claude-sonnet-4-6"}`
	w := doPutProvider(t, api, "my-proxy", body)
	require.Equal(t, http.StatusOK, w.Code, "a valid-key save must succeed; body=%s", w.Body.String())

	kc2029RequireSeen(t, rec)
	posts := rec.postsTo("/v1/messages")
	if len(posts) != 1 {
		t.Fatalf("the save-time key check never probed POST /v1/messages for a protocol-anthropic custom row; upstream saw: %+v", rec.list())
	}
	p := posts[0]
	if !p.XAPIKey {
		t.Errorf("POST /v1/messages must carry the key in x-api-key; saw Authorization=%q", p.Authorization)
	}
	if !p.AnthropicVersion {
		t.Errorf("POST /v1/messages must carry the anthropic-version header")
	}
	if p.Authorization != "" {
		t.Errorf("POST /v1/messages must NOT carry an Authorization/Bearer header; saw %q", p.Authorization)
	}
	if p.Model != "claude-sonnet-4-6" {
		t.Errorf("probe body model: want the row's model claude-sonnet-4-6, got %q", p.Model)
	}

	var provider gen.Provider
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &provider))
	// providerPutRespond attaches a validation object only for WARNING
	// outcomes; a VALID key saves with no validation field at all
	// (rest_providers.go, R-D step 7). Today the probe hits /chat/completions
	// on the Anthropic-shaped stub, classifies unreachable, and the save
	// carries the false warning — which is exactly what this assert refuses.
	assert.Nil(t, provider.Validation,
		"a valid Anthropic-protocol key must save without an unreachable warning; body=%s", w.Body.String())
}

// TestProviderTest_CustomAnthropicRow is report table row 4's second half:
// the Settings Test button (POST /providers/{id}/test) on a stored custom
// row with protocol "anthropic" must probe POST {base minus /v1}/v1/
// messages too — the stored row's protocol must reach the probe, and a
// valid key must come back valid (no validation warning object at all).
// Today the /test handler builds its ValidateInput without any protocol, so
// the probe goes to /chat/completions and reports "unreachable" forever
// (report §1 "Custom row saved with protocol: anthropic | No", §3).
func TestProviderTest_CustomAnthropicRow(t *testing.T) {
	api := newKeyCheck2029API(t)
	srvURL, rec := kc2029AnthropicStub(t, "good")

	require.NoError(t, api.credStore.Set("my-proxy_API_KEY", "good"))
	cfgJSON := map[string]any{
		"version": 1,
		"agents":  map[string]any{"defaults": map[string]any{}, "list": []any{}},
		"providers": []any{map[string]any{
			"model_name":  "my-proxy",
			"provider":    "my-proxy",
			"model":       "claude-sonnet-4-6",
			"api_base":    srvURL,
			"protocol":    "anthropic",
			"custom":      true,
			"api_key_ref": "my-proxy_API_KEY",
		}},
	}
	b, err := json.Marshal(cfgJSON)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(api.homePath+"/config.json", b, 0o600))

	w := doProviderTest(t, api, "my-proxy")
	require.Equal(t, http.StatusOK, w.Code, "provider test must return 200; body=%s", w.Body.String())

	kc2029RequireSeen(t, rec)
	posts := rec.postsTo("/v1/messages")
	if len(posts) != 1 {
		t.Fatalf("the /test key check never probed POST /v1/messages for a protocol-anthropic custom row; upstream saw: %+v", rec.list())
	}
	if !posts[0].XAPIKey {
		t.Errorf("POST /v1/messages must carry the key in x-api-key; saw Authorization=%q", posts[0].Authorization)
	}

	var result gen.OperationResult
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	assert.True(t, result.Success, "a valid key must test successfully; body=%s", w.Body.String())
	assert.Nil(t, result.Validation,
		"a VALID key must return no validation warning object; body=%s", w.Body.String())
}

// TestProviderTest_CustomAnthropicRow_StoredModelWithoutEnumeration is
// finding C1 (CHECK, BLOCK): /test on a SAVED custom anthropic row whose
// host offers no model enumeration must pass the row's STORED model to the
// key check — report "Smallest fix" step 1 says /test passes the stored
// protocol AND model — and so probe POST /v1/messages with it, coming back
// valid with no warning. Today /test passes the stored protocol but not the
// stored model: with no GET /v1/models list to resolve a candidate from it
// fires no POST at all and answers with the false "not running" advice
// (report §3, "custom row, protocol anthropic, /test button — always
// unreachable"). Every existing stub in this file offers model enumeration,
// so no earlier row could see this.
func TestProviderTest_CustomAnthropicRow_StoredModelWithoutEnumeration(t *testing.T) {
	api := newKeyCheck2029API(t)
	srvURL, rec := kc2029NoEnumerationStub(t, "good", "known-deployment")

	require.NoError(t, api.credStore.Set("my-proxy_API_KEY", "good"))
	cfgJSON := map[string]any{
		"version": 1,
		"agents":  map[string]any{"defaults": map[string]any{}, "list": []any{}},
		"providers": []any{map[string]any{
			"model_name":  "my-proxy",
			"provider":    "my-proxy",
			"model":       "known-deployment",
			"api_base":    srvURL,
			"protocol":    "anthropic",
			"custom":      true,
			"api_key_ref": "my-proxy_API_KEY",
		}},
	}
	b, err := json.Marshal(cfgJSON)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(api.homePath+"/config.json", b, 0o600))

	w := doProviderTest(t, api, "my-proxy")
	require.Equal(t, http.StatusOK, w.Code, "provider test must return 200; body=%s", w.Body.String())

	kc2029RequireSeen(t, rec)
	posts := rec.postsTo("/v1/messages")
	if len(posts) != 1 {
		t.Fatalf("the /test key check never probed POST /v1/messages using the row's stored model on a host without model enumeration; upstream saw: %+v", rec.list())
	}
	if posts[0].Model != "known-deployment" {
		t.Errorf("probe body model: want the row's stored model known-deployment, got %q", posts[0].Model)
	}
	if !posts[0].XAPIKey {
		t.Errorf("POST /v1/messages must carry the key in x-api-key; saw Authorization=%q", posts[0].Authorization)
	}

	var result gen.OperationResult
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	assert.True(t, result.Success, "the stored valid key and model must test successfully without any model list; body=%s", w.Body.String())
	assert.Nil(t, result.Validation,
		"a successful inference probe must return no unreachable warning; body=%s", w.Body.String())
}

// TestProviderTest_CatalogRow_SavedModelKeepsCatalogCandidates is CHECK
// finding C4 guard 1: /test on a SAVED CATALOG row that carries a distinct
// model must keep the catalog document as its probe candidates (FR-022) —
// never fire the operator's saved model. The saved value here is
// deliberately NOT a catalog candidate: a stale or retired operator choice
// must fall through the catalog's bounded candidate probe, not become the
// one model a usable key is judged by. The existing catalog regression
// fixture (rest_probe_catalog_test.go) saves NO model on purpose, so it
// cannot see this. The expected candidate sequence derives from the served
// catalog document via expectedProbeCandidates (FR-022 / A-20, first active
// tool-calling text models in document order), never from the
// implementation.
func TestProviderTest_CatalogRow_SavedModelKeepsCatalogCandidates(t *testing.T) {
	const providerID = "zai"
	const savedModel = "operator-saved-stale-choice"
	candidates := expectedProbeCandidates(t, providerID)
	require.NotEmpty(t, candidates, "instrument check: the zai catalog row lists no probe candidates")
	require.NotContains(t, candidates, savedModel,
		"instrument check: the saved value must not itself be a catalog candidate, or this row cannot discriminate")

	// The stub answers 200 only for the catalog document's own probe
	// candidates; the saved model — and any other non-catalog id — gets
	// 404 model_not_found, the answer the catalog fall-through exists to
	// step past.
	allowed := make(map[string]bool, len(candidates))
	for _, m := range candidates {
		allowed[m] = true
	}
	rec, base := startProbeRecorder(t, func(model string, w http.ResponseWriter) {
		if !allowed[model] {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"model_not_found","code":404}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hi"}}]}`))
	})

	api := newKeyCheck2029API(t)
	require.NoError(t, api.credStore.Set(providerID+"_API_KEY", "good"))
	cfgJSON := map[string]any{
		"version": 1,
		"agents":  map[string]any{"defaults": map[string]any{}, "list": []any{}},
		"providers": []any{map[string]any{
			"model_name":  providerID,
			"provider":    providerID,
			"model":       savedModel,
			"api_base":    base,
			"api_key_ref": providerID + "_API_KEY",
		}},
	}
	b, err := json.Marshal(cfgJSON)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(api.homePath+"/config.json", b, 0o600))

	w := doProviderTest(t, api, providerID)
	require.Equal(t, http.StatusOK, w.Code, "provider test must return 200; body=%s", w.Body.String())

	gets, probed := rec.snapshot()
	assert.Zero(t, gets,
		"FR-022: a catalog row's key check must not pre-fetch GET /models")
	require.Equal(t, candidates[:1], probed,
		"a saved model must not become a catalog row's probe candidate — the catalog document decides; upstream saw %v", probed)

	var result gen.OperationResult
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	assert.True(t, result.Success,
		"a valid key must test successfully via the catalog candidate; body=%s", w.Body.String())
	assert.Nil(t, result.Validation,
		"the catalog candidate answered 200, so the outcome is valid and carries no warning; body=%s", w.Body.String())
}

// TestProviderTest_CustomAnthropicRow_StoredPlaceholderKeepsEnumeration is
// CHECK finding C4 guard 2: /test on a SAVED custom anthropic row whose
// stored model is the generated new-row placeholder "default" must keep
// live candidate resolution — enumerate a real model from the deployment
// (GET /v1/models) and probe POST /v1/messages with THAT model — never POST
// the placeholder itself, which no host serves (report §5, fix step 2: a
// new row saved without a model stores a marker, not a model). The existing
// "no default" row exercises PUT creation of a new catalog row, not /test
// on a saved row, so it cannot see this. The request sequence is asserted
// exactly: enumeration first, then exactly one completion POST carrying the
// enumerated model.
func TestProviderTest_CustomAnthropicRow_StoredPlaceholderKeepsEnumeration(t *testing.T) {
	api := newKeyCheck2029API(t)
	srvURL, rec := kc2029EnumeratedAnthropicStub(t, "good", "served-deployment")

	require.NoError(t, api.credStore.Set("my-private-gateway_API_KEY", "good"))
	cfgJSON := map[string]any{
		"version": 1,
		"agents":  map[string]any{"defaults": map[string]any{}, "list": []any{}},
		"providers": []any{map[string]any{
			"model_name":  "my-private-gateway",
			"provider":    "my-private-gateway",
			"model":       "default",
			"api_base":    srvURL,
			"protocol":    "anthropic",
			"custom":      true,
			"api_key_ref": "my-private-gateway_API_KEY",
		}},
	}
	b, err := json.Marshal(cfgJSON)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(api.homePath+"/config.json", b, 0o600))

	w := doProviderTest(t, api, "my-private-gateway")
	require.Equal(t, http.StatusOK, w.Code, "provider test must return 200; body=%s", w.Body.String())

	kc2029RequireSeen(t, rec)
	posts := rec.postsTo("/v1/messages")
	if len(posts) != 1 {
		t.Fatalf("the placeholder row must resolve a real deployment model and probe POST /v1/messages exactly once; upstream saw: %+v", rec.list())
	}
	if posts[0].Model != "served-deployment" {
		t.Errorf("probe body model: want the enumerated deployment model served-deployment, got %q — the \"default\" placeholder is a stored marker, never a model to POST", posts[0].Model)
	}
	if !posts[0].XAPIKey {
		t.Errorf("POST /v1/messages must carry the key in x-api-key; saw Authorization=%q", posts[0].Authorization)
	}
	seen := rec.list()
	if len(seen) != 2 || seen[0].Method != http.MethodGet || seen[0].Path != "/v1/models" ||
		seen[1].Method != http.MethodPost || seen[1].Path != "/v1/messages" {
		t.Fatalf("the placeholder must keep live candidate resolution — GET /v1/models first, then the completion POST; upstream saw: %+v", seen)
	}

	var result gen.OperationResult
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	assert.True(t, result.Success,
		"the valid key against the enumerated deployment model must test successfully; body=%s", w.Body.String())
	assert.Nil(t, result.Validation,
		"a successful inference probe must return no unreachable warning; body=%s", w.Body.String())
}

// TestPutProvider_NewCatalogRowWithoutModel_ProbesCatalogModel is report
// table row 5 / fix step 2: adding a NEW catalog row without a model must
// probe AND store a model from that row's catalog document — never the
// "default" placeholder. Today the server writes model "default"
// (providerPutResolveExisting), probes it, and stores it (report §5).
// The expected model set derives from the catalog document itself (an
// active, tool-calling model of the row), not from the implementation.
func TestPutProvider_NewCatalogRowWithoutModel_ProbesCatalogModel(t *testing.T) {
	api := newKeyCheck2029API(t)
	srvURL, rec := kc2029OpenAIStub(t)

	// The catalog document is the spec source: the set of active,
	// tool-calling models the openai row lists. The probe and the stored row
	// must pick from it.
	row, ok := providers_pkg.CatalogProvider("openai")
	require.True(t, ok, "the embedded catalog must carry the openai row")
	allowed := make(map[string]bool, len(row.Models))
	for _, m := range row.Models {
		if m.Status == catalog.StatusActive && m.ToolCall {
			allowed[m.ID] = true
		}
	}
	require.NotEmpty(t, allowed, "instrument check: the openai catalog row lists no active tool-calling models")

	body := `{"api_key":"good","api_base":"` + srvURL + `/v1"}`
	w := doPutProvider(t, api, "openai", body)
	require.Equal(t, http.StatusOK, w.Code, "a valid-key save must succeed; body=%s", w.Body.String())

	kc2029RequireSeen(t, rec)
	posts := rec.postsTo("/v1/chat/completions")
	require.Len(t, posts, 1, "the save-time key check must probe exactly once; upstream saw %+v", rec.list())
	probed := posts[0].Model
	assert.NotEqual(t, "default", probed,
		"the key check must never fire the \"default\" placeholder at a real provider")
	assert.True(t, allowed[probed],
		"the probed model %q must be a model of the openai catalog row", probed)

	raw, err := os.ReadFile(api.homePath + "/config.json")
	require.NoError(t, err)
	var stored map[string]any
	require.NoError(t, json.Unmarshal(raw, &stored))
	list, _ := stored["providers"].([]any)
	require.Len(t, list, 1, "the save must persist exactly one provider row; config=%s", string(raw))
	entry, _ := list[0].(map[string]any)
	storedModel, _ := entry["model"].(string)
	assert.NotEqual(t, "default", storedModel,
		"the stored row must not carry the \"default\" placeholder")
	assert.Equal(t, probed, storedModel,
		"the stored model must be the model the key check actually probed")
}

// TestPutProvider_Ollama_UnknownModel_NotReportedAsServerDown is report
// table row 10 / fix step 3's local-server half: a RUNNING local server
// (the stub answers — it was reached) that says the model is not pulled
// must not be reported as "the local server doesn't seem to be running".
// Today a 404 classifies unreachable and, on a loopback base, the message
// tells the operator to start a server that is already running (report §4).
func TestPutProvider_Ollama_UnknownModel_NotReportedAsServerDown(t *testing.T) {
	api := newKeyCheck2029API(t)
	srvURL, rec := kc2029OllamaStub(t)

	body := `{"api_key":"local-key","api_base":"` + srvURL + `","model":"llama3.1"}`
	w := doPutProvider(t, api, "ollama", body)
	require.Equal(t, http.StatusOK, w.Code,
		"a wrong model name is not a wrong key; the save must proceed; body=%s", w.Body.String())

	kc2029RequireSeen(t, rec)
	require.Len(t, rec.postsTo("/chat/completions"), 1,
		"the probe must have been fired exactly once at the running local server; upstream saw %+v", rec.list())

	var provider gen.Provider
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &provider))
	require.NotNil(t, provider.Validation, "a warning save must return its validation result; body=%s", w.Body.String())
	msg := ""
	if provider.Validation.Message != nil {
		msg = *provider.Validation.Message
	}
	assert.NotContains(t, msg, "doesn't seem to be running",
		"the server WAS reached (it answered 404 model-not-found); the message must not claim it is not running; message=%q", msg)
	assert.NotContains(t, msg, "server",
		"the message must not point at the local server for a model-not-found answer; message=%q", msg)
	assert.Contains(t, msg, "not found",
		"the message must say the address or model was not found; message=%q", msg)
}

// TestPutProvider_OpenaiNewRowWithoutModel_ProbesFirstRecommendedModel is the
// tests gate's strengthening of
// TestPutProvider_NewCatalogRowWithoutModel_ProbesCatalogModel (finding 1):
// "a model of the row" is not enough. The doc says a built-in provider saved
// with no model is saved and checked with "the first recommended chat model"
// (docs/providers-and-models.md) — ADR-068 FR-030/FR-036's Recommended-for-chat
// rule (active, tool-calling, context window >= 128000, release_date
// descending, id ascending on ties, at most three). That is a DIFFERENT id
// than the document-order DefaultProbeModel the key check would fall back to:
// for the embedded openai row the recommended rule's newest eligible model is
// gpt-6.1-terra, while DefaultProbeModel picks gpt-4 (context window 8192,
// excluded by the recommended rule). A regression that probes and stores
// gpt-4 — a model a real OpenAI account can answer "not found" — must die
// here. The expected id is re-derived from the served catalog document by
// expectedRecommendedCandidates, never read off the implementation.
func TestPutProvider_OpenaiNewRowWithoutModel_ProbesFirstRecommendedModel(t *testing.T) {
	api := newKeyCheck2029API(t)
	srvURL, rec := kc2029OpenAIStub(t)

	recommended := expectedRecommendedCandidates(t, "openai")
	require.NotEmpty(t, recommended,
		"instrument check: the openai catalog row lists no Recommended-for-chat models")
	wantModel := recommended[0]
	require.NotEqual(t, "default", wantModel,
		"instrument check: the first recommended model must not be the \"default\" placeholder, or this row cannot discriminate")
	require.NotEqual(t, providers_pkg.DefaultProbeModel("openai"), wantModel,
		"instrument check: the openai row's first recommended model must differ from the document-order "+
			"DefaultProbeModel, or the regression this row guards is indistinguishable — revise the row")

	body := `{"api_key":"good","api_base":"` + srvURL + `/v1"}`
	w := doPutProvider(t, api, "openai", body)
	require.Equal(t, http.StatusOK, w.Code, "a valid-key save must succeed; body=%s", w.Body.String())

	kc2029RequireSeen(t, rec)
	posts := rec.postsTo("/v1/chat/completions")
	require.Len(t, posts, 1, "the save-time key check must probe exactly once; upstream saw %+v", rec.list())
	assert.Equal(t, wantModel, posts[0].Model,
		"a new catalog row saved without a model must be probed with its first RECOMMENDED chat model "+
			"(active, tool-calling, context >= 128000, newest release first), not the document-order DefaultProbeModel")

	raw, err := os.ReadFile(api.homePath + "/config.json")
	require.NoError(t, err)
	var stored map[string]any
	require.NoError(t, json.Unmarshal(raw, &stored))
	list, _ := stored["providers"].([]any)
	require.Len(t, list, 1, "the save must persist exactly one provider row; config=%s", string(raw))
	entry, _ := list[0].(map[string]any)
	storedModel, _ := entry["model"].(string)
	assert.Equal(t, wantModel, storedModel,
		"the stored model must be the first recommended chat model — the same model the key check probed")

	var provider gen.Provider
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &provider))
	assert.Nil(t, provider.Validation,
		"the recommended model answered 200, so the key is valid and the save carries no warning; body=%s", w.Body.String())
}

// TestOnboardingCompleteCustom_AnthropicEndpoint_ProbesMessages is the tests
// gate's finding 3a: checkOnboardingKey must hand a custom row's protocol to
// the key check (in.Protocol), so completing setup with a custom endpoint that
// speaks Anthropic probes the address the chat runtime will use — POST
// {base minus /v1}/v1/messages with x-api-key and anthropic-version and no
// Bearer — not the OpenAI-style /chat/completions, which an Anthropic host
// answers 404 and turns a valid key into a false "unreachable" warning. The
// closest existing onboarding row is openai-compatible by body and asserts
// /chat/completions, so it cannot see this.
func TestOnboardingCompleteCustom_AnthropicEndpoint_ProbesMessages(t *testing.T) {
	srvURL, rec := kc2029AnthropicStub(t, "k")
	api, tmpDir := newCustomOnboardingAPI(t, false)

	body := customCompleteBody(srvURL, map[string]string{
		"endpoint": srvURL,
		"protocol": "anthropic",
		"model":    "claude-sonnet-4-6",
	})
	w := postComplete(t, api, body)
	require.Equal(t, http.StatusOK, w.Code,
		"a valid-key custom Anthropic endpoint must complete setup; body=%s", w.Body.String())

	kc2029RequireSeen(t, rec)
	posts := rec.postsTo("/v1/messages")
	if len(posts) != 1 {
		t.Fatalf("the onboarding key check must probe the Anthropic address POST /v1/messages exactly once; "+
			"upstream saw: %+v", rec.list())
	}
	p := posts[0]
	if !p.XAPIKey {
		t.Errorf("POST /v1/messages must carry the key in x-api-key; saw Authorization=%q", p.Authorization)
	}
	if !p.AnthropicVersion {
		t.Errorf("POST /v1/messages must carry the anthropic-version header")
	}
	if p.Authorization != "" {
		t.Errorf("POST /v1/messages must NOT carry an Authorization/Bearer header; saw %q", p.Authorization)
	}
	if p.Model != "claude-sonnet-4-6" {
		t.Errorf("probe body model: want the chosen model claude-sonnet-4-6, got %q", p.Model)
	}

	resp := decodeResponse(t, w)
	_, hasWarning := resp["warning"]
	assert.False(t, hasWarning,
		"a valid Anthropic key must complete setup without a key warning; body=%s", w.Body.String())

	saved := readSavedConfig(t, tmpDir)
	require.Len(t, saved.Providers, 1, "exactly one provider row must be saved")
	assert.Equal(t, "anthropic", saved.Providers[0]["protocol"],
		"the saved row must carry the protocol the key check was driven with")
}

// TestOnboardingProbeProvider_CustomAnthropicEndpoint_ProbesMessages is the
// tests gate's finding 3b: the probe-provider route's customProbeProtocol must
// pass the request's protocol to the key check, so an Anthropic custom
// endpoint is probed at POST /v1/messages with x-api-key and no Bearer — the
// same verdict complete will later act on. A probe that silently falls back to
// /chat/completions reports a working endpoint as unreachable before the
// operator has saved anything.
func TestOnboardingProbeProvider_CustomAnthropicEndpoint_ProbesMessages(t *testing.T) {
	srvURL, rec := kc2029AnthropicStub(t, "k")
	api, _ := newCustomOnboardingAPI(t, false)

	prov := map[string]any{
		"id":       "my-proxy",
		"auth":     "api_key",
		"api_key":  "k",
		"model":    "claude-sonnet-4-6",
		"api_base": srvURL,
		"protocol": "anthropic",
	}
	b, err := json.Marshal(prov)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/onboarding/probe-provider",
		strings.NewReader(string(b)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.HandleOnboardingProbeProvider(w, withFreshInstallConfig(req))
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())

	kc2029RequireSeen(t, rec)
	posts := rec.postsTo("/v1/messages")
	if len(posts) != 1 {
		t.Fatalf("the probe route must probe the Anthropic address POST /v1/messages exactly once; "+
			"upstream saw: %+v", rec.list())
	}
	if !posts[0].XAPIKey {
		t.Errorf("POST /v1/messages must carry the key in x-api-key; saw Authorization=%q", posts[0].Authorization)
	}
	if posts[0].Authorization != "" {
		t.Errorf("POST /v1/messages must NOT carry an Authorization/Bearer header; saw %q", posts[0].Authorization)
	}

	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp),
		"probe response must be JSON (body=%s)", w.Body.String())
	assert.Equal(t, true, resp["success"],
		"the valid key must probe successfully; body=%s", w.Body.String())
	assert.Equal(t, "claude-sonnet-4-6", resp["probed_model"],
		"the probe must report the model it actually exercised; body=%s", w.Body.String())
	_, hasValidation := resp["validation"]
	assert.False(t, hasValidation,
		"a valid key's probe must return no validation object; body=%s", w.Body.String())
}

// kc2029RequireZaiAnthropicSecondary is the instrument check for the zai
// secondary-protocol rows: it reads the catalog ROW's own protocols list (the
// served document, not providers.CatalogEndpoint — that function is one of the
// mutants these rows must kill) and fails loudly when the zai row stops
// listing a secondary anthropic protocol, the state that gives the rows
// something to pin.
func kc2029RequireZaiAnthropicSecondary(t *testing.T) {
	t.Helper()
	row, ok := providers_pkg.CatalogProvider("zai")
	require.True(t, ok, "instrument check: the embedded catalog must carry the zai row")
	offered := false
	for _, ep := range row.Protocols {
		if ep.Protocol == catalog.ProtocolAnthropic {
			offered = true
		}
	}
	require.True(t, offered,
		"instrument check: the zai catalog row no longer lists a secondary anthropic protocol — "+
			"the rows below have nothing left to pin and must be re-derived")
}

// TestZaiSecondaryAnthropicProtocol_ProbedAtItsOwnAddress is the tests gate's
// finding 3c: a CATALOG row saved with one of its OTHER listed protocols is
// checked over that protocol (docs/providers-and-models.md). The zai row's
// catalog document lists anthropic as a secondary protocol, so a zai row saved
// with protocol anthropic must be probed the way an Anthropic host is asked —
// POST {base minus /v1}/v1/messages with x-api-key and anthropic-version and
// no Bearer — on all three surfaces that run the key check: the save itself,
// the Settings Test button, and a key-only change (which carries no protocol
// of its own and must fall back to the STORED row's protocol). A resolver that
// ignores the requested protocol and returns the row's primary
// (openai-compatible) pair sends every one of these probes to
// /chat/completions, which the Anthropic-shaped stub answers 404 — the false
// "unreachable" this issue is about. The saved model is the row's first
// catalog probe candidate (expectedProbeCandidates, FR-022); the stub accepts
// any model, so this row pins the address and the headers, not the candidate
// rule (TestProviderTest_CatalogRow_SavedModelKeepsCatalogCandidates owns
// candidates).
func TestZaiSecondaryAnthropicProtocol_ProbedAtItsOwnAddress(t *testing.T) {
	const providerID = "zai"
	candidates := expectedProbeCandidates(t, providerID)
	require.NotEmpty(t, candidates,
		"instrument check: the zai catalog row lists no probe candidates")
	savedModel := candidates[0]
	kc2029RequireZaiAnthropicSecondary(t)

	// requireMessagesProbe asserts the one request the stub saw was the
	// Anthropic address in the Anthropic shape: exactly one POST
	// /v1/messages, key in x-api-key, anthropic-version, no Bearer.
	requireMessagesProbe := func(t *testing.T, rec *kc2029Recorder, what string) {
		t.Helper()
		kc2029RequireSeen(t, rec)
		posts := rec.postsTo("/v1/messages")
		if len(posts) != 1 {
			t.Fatalf("%s must probe the secondary protocol's own address POST /v1/messages exactly once; "+
				"upstream saw: %+v", what, rec.list())
		}
		p := posts[0]
		if !p.XAPIKey {
			t.Errorf("%s: POST /v1/messages must carry the key in x-api-key; saw Authorization=%q",
				what, p.Authorization)
		}
		if !p.AnthropicVersion {
			t.Errorf("%s: POST /v1/messages must carry the anthropic-version header", what)
		}
		if p.Authorization != "" {
			t.Errorf("%s: POST /v1/messages must NOT carry an Authorization/Bearer header; saw %q",
				what, p.Authorization)
		}
	}

	t.Run("save_probes_messages", func(t *testing.T) {
		api := newKeyCheck2029API(t)
		srvURL, rec := kc2029AnthropicStub(t, "good")

		body := `{"api_key":"good","api_base":"` + srvURL + `","protocol":"anthropic","model":"` + savedModel + `"}`
		w := doPutProvider(t, api, providerID, body)
		require.Equal(t, http.StatusOK, w.Code,
			"a valid-key save must succeed; body=%s", w.Body.String())

		requireMessagesProbe(t, rec, "saving a zai row with its secondary anthropic protocol")
		if got := rec.postsTo("/v1/messages")[0].Model; got != savedModel {
			t.Errorf("probe body model: want the saved model %s, got %q", savedModel, got)
		}

		var provider gen.Provider
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &provider))
		assert.Nil(t, provider.Validation,
			"the secondary protocol's probe answered 200, so the key is valid and the save carries no warning; body=%s", w.Body.String())

		raw, err := os.ReadFile(api.homePath + "/config.json")
		require.NoError(t, err)
		var stored map[string]any
		require.NoError(t, json.Unmarshal(raw, &stored))
		list, _ := stored["providers"].([]any)
		require.Len(t, list, 1, "the save must persist exactly one provider row; config=%s", string(raw))
		entry, _ := list[0].(map[string]any)
		assert.Equal(t, "anthropic", entry["protocol"],
			"the saved catalog row must persist the secondary protocol it was saved with")
		_, hasCustom := entry["custom"]
		assert.False(t, hasCustom,
			"a catalog row must not gain a custom flag, whichever of its protocols is saved")
	})

	t.Run("test_button_probes_messages", func(t *testing.T) {
		api := newKeyCheck2029API(t)
		srvURL, rec := kc2029AnthropicStub(t, "good")
		require.NoError(t, api.credStore.Set(providerID+"_API_KEY", "good"))
		cfgJSON := map[string]any{
			"version": 1,
			"agents":  map[string]any{"defaults": map[string]any{}, "list": []any{}},
			"providers": []any{map[string]any{
				"model_name":  providerID,
				"provider":    providerID,
				"model":       savedModel,
				"api_base":    srvURL,
				"protocol":    "anthropic",
				"api_key_ref": providerID + "_API_KEY",
			}},
		}
		b, err := json.Marshal(cfgJSON)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(api.homePath+"/config.json", b, 0o600))

		w := doProviderTest(t, api, providerID)
		require.Equal(t, http.StatusOK, w.Code,
			"provider test must return 200; body=%s", w.Body.String())

		requireMessagesProbe(t, rec, "the Test button on a zai row stored with its secondary anthropic protocol")

		var result gen.OperationResult
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		assert.True(t, result.Success,
			"the valid key must test successfully over the stored secondary protocol; body=%s", w.Body.String())
		assert.Nil(t, result.Validation,
			"a successful probe over the secondary protocol must return no unreachable warning; body=%s", w.Body.String())
	})

	t.Run("key_only_change_probes_messages", func(t *testing.T) {
		api := newKeyCheck2029API(t)
		srvURL, rec := kc2029AnthropicStub(t, "good")
		require.NoError(t, api.credStore.Set(providerID+"_API_KEY", "good"))
		seedProviderConfig(t, api, map[string]any{
			"provider":    providerID,
			"model":       savedModel,
			"api_base":    srvURL,
			"protocol":    "anthropic",
			"api_key_ref": providerID + "_API_KEY",
		})

		// A key-only change carries no protocol of its own: the STORED row's
		// secondary protocol decides the address, exactly as it decides which
		// address a chat dials.
		w := doPutProvider(t, api, providerID, `{"api_key":"good"}`)
		require.Equal(t, http.StatusOK, w.Code,
			"a key-only change must succeed; body=%s", w.Body.String())

		requireMessagesProbe(t, rec, "a key-only change on a zai row stored with its secondary anthropic protocol")

		var provider gen.Provider
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &provider))
		assert.Nil(t, provider.Validation,
			"the key-only re-check over the stored secondary protocol must not warn; body=%s", w.Body.String())

		raw, err := os.ReadFile(api.homePath + "/config.json")
		require.NoError(t, err)
		var stored map[string]any
		require.NoError(t, json.Unmarshal(raw, &stored))
		list, _ := stored["providers"].([]any)
		require.Len(t, list, 1, "the re-save must keep exactly one provider row; config=%s", string(raw))
		entry, _ := list[0].(map[string]any)
		assert.Equal(t, "anthropic", entry["protocol"],
			"the key-only change must keep the stored secondary protocol on the row")
	})
}

// ── Round-2 rows: the NO-OVERRIDE default base (CHECK4 finding I1) ──────────
//
// The three TestZaiSecondaryAnthropicProtocol_ProbedAtItsOwnAddress subtests
// above pass an explicit api_base, so the override always outranks whatever
// base the resolver returns and the no-override branch — a catalog row saved
// with its secondary protocol and NO api_base of its own, probed at THAT
// protocol's own catalog address — is untested there. CHECK4 demonstrated the
// surviving mutant: a protocol-preserving, base-swapping fault at the gateway
// bridge (keyCheckEndpoint returning providers.APIBaseFor(providerID), the
// row's PRIMARY catalog address, instead of the selected endpoint's own
// ep.API) passes all three subtests, because the explicit api_base wins on
// those fixture inputs. The rows below close that gap at two layers:
//
//   - a pure, no-egress oracle: keyCheckEndpoint and providers.CatalogEndpoint
//     must resolve the zai secondary protocol to the requested protocol AND
//     its own document address, distinct from the row's primary address
//     (ADR-067 FR-013: a selected secondary protocol is served by its own
//     protocols[] entry; FR-012: the catalog base is the default an explicit
//     api_base merely outranks). An unoffered protocol must resolve to
//     nothing, never silently to the primary pair (FR-013 / A-8).
//   - a real-flow row: a TEST catalog document installed through the same
//     providers.SetCatalog extension point the gateway boots through (and
//     restored afterwards), whose row carries DISTINCT dialable HTTP peers
//     for its primary and secondary protocols. A save, a Test-button press
//     and a key-only change — none of them carrying an api_base — must probe
//     the secondary peer in the Anthropic shape and leave the primary peer
//     completely untouched.
//
// W1 (additive — no existing row is edited): the shipped first-recommended
// row's discriminator depends on the real openai document keeping its first
// RECOMMENDED model different from its first DOCUMENT-ORDER model, which a
// valid catalog refresh could reorder away. The deterministic fixture row
// below pins the rule on input data this file owns — two deliberately
// distinct candidates whose recommended-first and document-order-first differ
// by construction — so no data refresh can silently vacate the discrimination.
// kc2029RequireZaiAnthropicIsSecondary is likewise the additive strengthening
// of kc2029RequireZaiAnthropicSecondary: it also pins WHICH protocol is the
// row's primary, so a refresh that flipped anthropic to primary could not
// silently stop the rows below exercising a secondary protocol at all.
//
// Oracle sources: ADR-067 FR-012/FR-013, ADR-068 FR-030/FR-036, FR-022, the
// served catalog document (the addresses below are read out of
// pkg/providers/catalog/data/providers_catalog.json, never off the resolver
// outputs), /workspace/logs/2029/report.md "Smallest fix" step 1 (the
// Anthropic probe shape), and /workspace/logs/2029/gate/evidence-check4.md
// finding I1 (the surviving mutant these rows kill).

const (
	// kc2029ZaiPrimaryAddress / kc2029ZaiAnthropicAddress are the zai row's
	// two documented addresses, taken from the served registry catalog
	// document (ADR-067 D11) under FR-013's rule that the selected
	// protocols[] entry carries its own api. The primary and the secondary
	// are different addresses — that difference is what makes a
	// base-selection regression observable.
	kc2029ZaiPrimaryAddress   = "https://api.z.ai/api/paas/v4"
	kc2029ZaiAnthropicAddress = "https://api.z.ai/api/anthropic"

	// The round-2 fixture row's two deliberately distinct candidates
	// (W1): "beta-old" is the fixture's first candidate in DOCUMENT order
	// (the FR-022 rule's answer); "alpha-new" is its first RECOMMENDED
	// model (ADR-068 FR-030/FR-036: context >= 128000, release_date
	// descending, id ascending). The two rules must not be allowed to
	// agree, or the first-recommended discrimination is vacuous.
	kc2029FixtureDocFirstModel    = "beta-old"
	kc2029FixtureRecommendedModel = "alpha-new"

	// kc2029FixtureExplicitModel is the model a round-2 save sends
	// explicitly, deliberately unlike any fixture catalog model, so the
	// address rows pin the request's own model rather than a candidate
	// rule (the candidate rules have their own rows above).
	kc2029FixtureExplicitModel = "fixture-explicit-model"
)

// kc2029RequireZaiAnthropicIsSecondary is round 2's strengthened instrument
// check for the zai secondary-protocol rows (W1). Like
// kc2029RequireZaiAnthropicSecondary it reads the catalog ROW's own protocols
// list (the served document, not providers.CatalogEndpoint — that function is
// one of the mutants these rows must kill) — and additionally pins the
// primary protocol and both documented addresses, failing loudly when a
// catalog refresh changes any of the facts the rows below are built on.
func kc2029RequireZaiAnthropicIsSecondary(t *testing.T) {
	t.Helper()
	row, ok := providers_pkg.CatalogProvider("zai")
	require.True(t, ok, "instrument check: the embedded catalog must carry the zai row")
	require.Equal(t, catalog.ProtocolOpenAICompatible, row.Protocol,
		"instrument check: the zai row's PRIMARY protocol must stay openai-compatible — "+
			"a refresh that made anthropic primary would leave the rows below exercising "+
			"a primary protocol, not a secondary one; re-derive them")
	require.Equal(t, kc2029ZaiPrimaryAddress, row.API,
		"instrument check: the zai row's primary address no longer matches the served "+
			"catalog document this file cites; re-derive kc2029ZaiPrimaryAddress")
	anthropicAPI := ""
	for _, ep := range row.Protocols {
		if ep.Protocol == catalog.ProtocolAnthropic {
			anthropicAPI = ep.API
		}
	}
	require.NotEmpty(t, anthropicAPI,
		"instrument check: the zai catalog row no longer offers a secondary anthropic "+
			"protocol — the rows below have nothing left to pin and must be re-derived")
	require.Equal(t, kc2029ZaiAnthropicAddress, anthropicAPI,
		"instrument check: the zai row's secondary anthropic address no longer matches "+
			"the served catalog document this file cites; re-derive kc2029ZaiAnthropicAddress")
	require.NotEqual(t, row.API, anthropicAPI,
		"instrument check: the zai row's primary and secondary addresses must differ, "+
			"or no base-selection regression is observable on this row")
}

// TestZaiSecondaryProtocol_NoOverride_ResolverServesSecondaryAddress is
// CHECK4 finding I1's no-egress oracle: with NO operator api_base in play,
// the resolver chain a key check reads — providers.CatalogEndpoint and the
// gateway's keyCheckEndpoint bridge — must hand back the REQUESTED secondary
// protocol together with that protocol's OWN document address. A resolver
// that keeps the protocol but substitutes the row's primary address (either
// at the gateway bridge or inside CatalogEndpoint's own selection) sends the
// no-override probe to the wrong host — exactly the false "address or model
// not found" this issue is about — while every explicit-api_base row above
// stays green.
func TestZaiSecondaryProtocol_NoOverride_ResolverServesSecondaryAddress(t *testing.T) {
	kc2029RequireZaiAnthropicIsSecondary(t)

	t.Run("catalog_endpoint_serves_the_secondary_pair", func(t *testing.T) {
		ep, ok := providers_pkg.CatalogEndpoint("zai", catalog.ProtocolAnthropic)
		require.True(t, ok,
			"the zai row offers anthropic, so CatalogEndpoint must resolve it")
		require.Equal(t, catalog.ProtocolAnthropic, ep.Protocol,
			"the resolved protocol must stay the requested secondary protocol")
		require.Equal(t, kc2029ZaiAnthropicAddress, ep.API,
			"the resolved base must be the secondary protocol's own document address, "+
				"never the row's primary address")
	})

	t.Run("key_check_bridge_serves_the_secondary_pair", func(t *testing.T) {
		protocol, base := keyCheckEndpoint("zai", catalog.ProtocolAnthropic)
		require.Equal(t, catalog.ProtocolAnthropic, protocol,
			"the bridge must keep the requested secondary protocol")
		require.Equal(t, kc2029ZaiAnthropicAddress, base,
			"the bridge must hand the key check the secondary protocol's own document "+
				"address — the primary default (APIBaseFor) is the wrong-base fault class "+
				"CHECK4 demonstrated surviving the explicit-api_base rows")
	})

	t.Run("primary_protocol_control_stays_the_primary_pair", func(t *testing.T) {
		// The control that keeps the discrimination specific: the row's
		// primary protocol still resolves to the primary pair, so a failure
		// in the subtests above is a SECONDARY-selection fault, not a
		// broken resolver.
		ep, ok := providers_pkg.CatalogEndpoint("zai", catalog.ProtocolOpenAICompatible)
		require.True(t, ok, "the zai row's primary protocol must resolve")
		require.Equal(t, catalog.ProtocolOpenAICompatible, ep.Protocol)
		require.Equal(t, kc2029ZaiPrimaryAddress, ep.API)
		protocol, base := keyCheckEndpoint("zai", catalog.ProtocolOpenAICompatible)
		require.Equal(t, catalog.ProtocolOpenAICompatible, protocol)
		require.Equal(t, kc2029ZaiPrimaryAddress, base)
		// FR-012: APIBaseFor is the row's PRIMARY default — the very value a
		// base-swapping regression wrongly reaches for. Pinning it here keeps
		// the two sides of the discrimination visibly distinct at the data
		// layer too.
		require.Equal(t, kc2029ZaiPrimaryAddress, providers_pkg.APIBaseFor("zai"))
	})

	t.Run("unoffered_protocol_resolves_to_nothing_not_the_primary_pair", func(t *testing.T) {
		// FR-013 / A-8: a protocol the row does not offer is an error, never
		// a silent fallback to the primary pair — a resolver that answered
		// the primary pair here would send a row the operator cannot save
		// down the primary address anyway.
		_, ok := providers_pkg.CatalogEndpoint("zai", catalog.ProtocolOllama)
		require.False(t, ok,
			"zai does not offer ollama; CatalogEndpoint must not resolve it")
		protocol, base := keyCheckEndpoint("zai", catalog.ProtocolOllama)
		require.Empty(t, protocol,
			"an unoffered protocol must resolve to no protocol at this layer")
		require.Empty(t, base,
			"an unoffered protocol must resolve to no address, never the primary")
	})

	t.Run("unknown_id_keeps_the_given_protocol_and_no_base", func(t *testing.T) {
		// FR-035: a row the catalog does not know is a custom row — the
		// bridge keeps the given protocol and no catalog base, so the caller
		// falls back to the row's own api_base.
		protocol, base := keyCheckEndpoint("definitely-not-a-catalog-row", catalog.ProtocolAnthropic)
		require.Equal(t, catalog.ProtocolAnthropic, protocol)
		require.Empty(t, base)
	})
}

// kc2029InstallFixtureCatalog builds and installs the round-2 test catalog
// document: one row whose primary (openai-compatible) and secondary
// (anthropic) protocols sit on DISTINCT dialable HTTP peers. It is installed
// through the production extension point the gateway itself boots through
// (providers.SetCatalog) — the document is test INPUT data, not a mock of the
// resolver — and the previously installed catalog is restored on cleanup.
//
// The row id is "vllm" solely because that id is in DeriveLocality's local
// set, which lets the document carry loopback http peer URLs (FR-033 requires
// https non-loopback addresses on a cloud-classified row); the base-selection
// mechanism under test is id-generic. The primary peer URL carries the /v1
// suffix the OpenAI-compatible probe appends /chat/completions to.
func kc2029InstallFixtureCatalog(t *testing.T, primaryURL, secondaryURL string) {
	t.Helper()
	doc := strings.NewReplacer(
		"PRIMARY_PEER_URL", primaryURL,
		"SECONDARY_PEER_URL", secondaryURL,
	).Replace(`{
  "schema_version": "2.0.0",
  "version": "v2026.12.3",
  "updated_at": "2026-12-03T00:00:00Z",
  "source": "provider_keycheck_2029_red_test.go round-2 fixture (not a served document)",
  "default_resize_limits": {"long_edge_px": 6000, "max_bytes": 5242880},
  "providers": [{
    "id": "vllm",
    "name": "Key-check fixture (two peers)",
    "tier": "popular",
    "protocol": "openai-compatible",
    "api": "PRIMARY_PEER_URL",
    "protocols": [
      {"protocol": "openai-compatible", "api": "PRIMARY_PEER_URL"},
      {"protocol": "anthropic", "api": "SECONDARY_PEER_URL"}
    ],
    "auth_methods": ["api_key"],
    "models": [
      {"id": "beta-old", "name": "Beta Old", "release_date": "2026-01-01",
       "tool_call": true, "context_window": 200000, "max_output_tokens": 8192,
       "input_modalities": ["text"], "status": "active"},
      {"id": "alpha-new", "name": "Alpha New", "release_date": "2026-06-01",
       "tool_call": true, "context_window": 200000, "max_output_tokens": 8192,
       "input_modalities": ["text"], "status": "active"}
    ]
  }]
}`)
	installed, err := catalog.NewCatalog([]byte(doc))
	require.NoError(t, err, "instrument check: the round-2 fixture document must parse")
	previous := providers_pkg.ProviderCatalog()
	providers_pkg.SetCatalog(installed)
	t.Cleanup(func() { providers_pkg.SetCatalog(previous) })
}

// kc2029RequireSecondaryPeerProbe asserts the secondary peer saw exactly the
// one Anthropic-shaped probe — POST /v1/messages, key in x-api-key,
// anthropic-version, no Bearer — and the primary peer saw NOTHING at all:
// the selected secondary protocol sends the whole check to its own catalog
// address, never to the row's primary peer.
func kc2029RequireSecondaryPeerProbe(t *testing.T, secondary, primary *kc2029Recorder, what, wantModel string) {
	t.Helper()
	kc2029RequireSeen(t, secondary)
	posts := secondary.postsTo("/v1/messages")
	if len(posts) != 1 {
		t.Fatalf("%s must probe the secondary peer's own address POST /v1/messages "+
			"exactly once; upstream saw: %+v", what, secondary.list())
	}
	p := posts[0]
	if !p.XAPIKey {
		t.Errorf("%s: POST /v1/messages must carry the key in x-api-key; saw Authorization=%q",
			what, p.Authorization)
	}
	if !p.AnthropicVersion {
		t.Errorf("%s: POST /v1/messages must carry the anthropic-version header", what)
	}
	if p.Authorization != "" {
		t.Errorf("%s: POST /v1/messages must NOT carry an Authorization/Bearer header; saw %q",
			what, p.Authorization)
	}
	if wantModel != "" && p.Model != wantModel {
		t.Errorf("%s: probe body model: want %s, got %q", what, wantModel, p.Model)
	}
	require.Empty(t, primary.list(),
		"%s must not touch the row's primary peer at all — with no api_base the check "+
			"runs at the selected protocol's own catalog address", what)
}

// TestCatalogSecondaryProtocol_NoApiBase_ProbesSecondaryPeerOnly is finding
// I1's real-flow half: on a catalog row whose protocols sit on distinct HTTP
// peers, every surface that runs the key check — the save itself, the
// Settings Test button, and a key-only change (which carries no protocol of
// its own and must fall back to the STORED row's protocol) — must send the
// probe to the SECONDARY peer's address when the row's protocol is the
// secondary one, and never contact the primary peer. A base-swapping fault
// (bridge or CatalogEndpoint) that kept the protocol but dialed the primary
// peer shows up here as requests on the wrong peer, whatever the outcome
// classification says.
func TestCatalogSecondaryProtocol_NoApiBase_ProbesSecondaryPeerOnly(t *testing.T) {
	t.Run("save_without_api_base_probes_the_secondary_peer_only", func(t *testing.T) {
		primaryURL, primaryRec := kc2029OpenAIStub(t)
		secondaryURL, secondaryRec := kc2029AnthropicStub(t, "good")
		kc2029InstallFixtureCatalog(t, primaryURL+"/v1", secondaryURL)
		api := newKeyCheck2029API(t)

		// No api_base anywhere: the catalog default for the SELECTED
		// protocol is the only address the check can use.
		body := `{"api_key":"good","protocol":"anthropic","model":"` + kc2029FixtureExplicitModel + `"}`
		w := doPutProvider(t, api, "vllm", body)
		require.Equal(t, http.StatusOK, w.Code,
			"a valid-key save must succeed; body=%s", w.Body.String())

		kc2029RequireSecondaryPeerProbe(t, secondaryRec, primaryRec,
			"saving a fixture row with its secondary anthropic protocol and no api_base",
			kc2029FixtureExplicitModel)

		var provider gen.Provider
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &provider))
		assert.Nil(t, provider.Validation,
			"the secondary peer answered 200, so the key is valid and the save carries "+
				"no warning; body=%s", w.Body.String())

		raw, err := os.ReadFile(api.homePath + "/config.json")
		require.NoError(t, err)
		var stored map[string]any
		require.NoError(t, json.Unmarshal(raw, &stored))
		list, _ := stored["providers"].([]any)
		require.Len(t, list, 1, "the save must persist exactly one provider row; config=%s", string(raw))
		entry, _ := list[0].(map[string]any)
		assert.Equal(t, "anthropic", entry["protocol"],
			"the saved catalog row must persist the secondary protocol it was saved with")
		assert.Equal(t, kc2029FixtureExplicitModel, entry["model"],
			"the row must keep the model the save sent")
		_, hasBase := entry["api_base"]
		assert.False(t, hasBase,
			"a catalog row saved without an api_base must not gain one — the catalog "+
				"default is the default, never a persisted override (FR-012); config=%s", string(raw))
		_, hasCustom := entry["custom"]
		assert.False(t, hasCustom,
			"a catalog row must not gain a custom flag, whichever of its protocols is saved")
	})

	t.Run("test_button_without_api_base_probes_the_secondary_peer_only", func(t *testing.T) {
		primaryURL, primaryRec := kc2029OpenAIStub(t)
		secondaryURL, secondaryRec := kc2029AnthropicStub(t, "good")
		kc2029InstallFixtureCatalog(t, primaryURL+"/v1", secondaryURL)
		api := newKeyCheck2029API(t)
		require.NoError(t, api.credStore.Set("vllm_API_KEY", "good"))
		seedProviderConfig(t, api, map[string]any{
			"provider":    "vllm",
			"model":       kc2029FixtureExplicitModel,
			"protocol":    "anthropic",
			"api_key_ref": "vllm_API_KEY",
		})

		w := doProviderTest(t, api, "vllm")
		require.Equal(t, http.StatusOK, w.Code,
			"provider test must return 200; body=%s", w.Body.String())

		kc2029RequireSecondaryPeerProbe(t, secondaryRec, primaryRec,
			"the Test button on a fixture row stored with its secondary protocol and no api_base",
			"")

		var result gen.OperationResult
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		assert.True(t, result.Success,
			"the valid key must test successfully over the stored secondary protocol; body=%s", w.Body.String())
		assert.Nil(t, result.Validation,
			"a successful probe over the secondary protocol must return no unreachable "+
				"warning; body=%s", w.Body.String())
	})

	t.Run("key_only_change_without_api_base_probes_the_secondary_peer_only", func(t *testing.T) {
		primaryURL, primaryRec := kc2029OpenAIStub(t)
		secondaryURL, secondaryRec := kc2029AnthropicStub(t, "good")
		kc2029InstallFixtureCatalog(t, primaryURL+"/v1", secondaryURL)
		api := newKeyCheck2029API(t)
		require.NoError(t, api.credStore.Set("vllm_API_KEY", "good"))
		seedProviderConfig(t, api, map[string]any{
			"provider":    "vllm",
			"model":       kc2029FixtureExplicitModel,
			"protocol":    "anthropic",
			"api_key_ref": "vllm_API_KEY",
		})

		// A key-only change carries no protocol of its own: the STORED row's
		// secondary protocol decides the address, exactly as it decides
		// which address a chat dials.
		w := doPutProvider(t, api, "vllm", `{"api_key":"good"}`)
		require.Equal(t, http.StatusOK, w.Code,
			"a key-only change must succeed; body=%s", w.Body.String())

		kc2029RequireSecondaryPeerProbe(t, secondaryRec, primaryRec,
			"a key-only change on a fixture row stored with its secondary protocol and no api_base",
			"")

		raw, err := os.ReadFile(api.homePath + "/config.json")
		require.NoError(t, err)
		var stored map[string]any
		require.NoError(t, json.Unmarshal(raw, &stored))
		list, _ := stored["providers"].([]any)
		require.Len(t, list, 1, "the re-save must keep exactly one provider row; config=%s", string(raw))
		entry, _ := list[0].(map[string]any)
		assert.Equal(t, "anthropic", entry["protocol"],
			"the key-only change must keep the stored secondary protocol on the row")
		_, hasBase := entry["api_base"]
		assert.False(t, hasBase,
			"the key-only change must not introduce an api_base; config=%s", string(raw))
	})
}

// TestPutProvider_NewRowWithoutModel_DeterministicFixture_ProbesRecommendedFirst
// is warning W1's durable discriminator, additive to the shipped
// TestPutProvider_OpenaiNewRowWithoutModel_ProbesFirstRecommendedModel row:
// the shipped row's precondition (the real openai document's first
// RECOMMENDED model differing from its first DOCUMENT-ORDER model) can expire
// through a valid catalog refresh with no product regression. This row pins
// the same behaviour on fixture input this file owns — a row whose two
// candidates are built so the recommended rule (ADR-068 FR-030/FR-036) and
// the document-order rule (FR-022) answer DIFFERENTLY by construction — so
// the discrimination cannot silently go vacuous. The oracle values are
// literals derived from the fixture above and the documented rules, never
// from the implementation's own selection.
func TestPutProvider_NewRowWithoutModel_DeterministicFixture_ProbesRecommendedFirst(t *testing.T) {
	primaryURL, rec := kc2029OpenAIStub(t)
	secondaryURL, secondaryRec := kc2029AnthropicStub(t, "good")
	kc2029InstallFixtureCatalog(t, primaryURL+"/v1", secondaryURL)
	api := newKeyCheck2029API(t)

	// Instrument checks: the fixture means what the rows below assume, under
	// the independent oracles — recommended-first and document-order-first
	// are deliberately DIFFERENT models, and neither is the "default"
	// placeholder.
	require.Equal(t,
		[]string{kc2029FixtureRecommendedModel, kc2029FixtureDocFirstModel},
		expectedRecommendedCandidates(t, "vllm"),
		"instrument check: the fixture's RECOMMENDED order (active, tool-calling, "+
			"context >= 128000, release_date descending) must put alpha-new first")
	require.Equal(t,
		[]string{kc2029FixtureDocFirstModel, kc2029FixtureRecommendedModel},
		expectedProbeCandidates(t, "vllm"),
		"instrument check: the fixture's DOCUMENT order must put beta-old first, so the "+
			"two selection rules answer differently by construction")

	// No model, no protocol, no api_base: the row is entirely catalog-driven.
	w := doPutProvider(t, api, "vllm", `{"api_key":"good"}`)
	require.Equal(t, http.StatusOK, w.Code,
		"a valid-key save must succeed; body=%s", w.Body.String())

	kc2029RequireSeen(t, rec)
	posts := rec.postsTo("/v1/chat/completions")
	require.Len(t, posts, 1, "the save-time key check must probe exactly once; upstream saw %+v", rec.list())
	assert.Equal(t, kc2029FixtureRecommendedModel, posts[0].Model,
		"a new catalog row saved without a model must be probed with its first RECOMMENDED "+
			"model (active, tool-calling, context >= 128000, newest release first) — not the "+
			"document-order candidate and not the \"default\" placeholder")
	assert.Empty(t, secondaryRec.list(),
		"the primary-protocol row must not touch the secondary peer")

	raw, err := os.ReadFile(api.homePath + "/config.json")
	require.NoError(t, err)
	var stored map[string]any
	require.NoError(t, json.Unmarshal(raw, &stored))
	list, _ := stored["providers"].([]any)
	require.Len(t, list, 1, "the save must persist exactly one provider row; config=%s", string(raw))
	entry, _ := list[0].(map[string]any)
	storedModel, _ := entry["model"].(string)
	assert.Equal(t, kc2029FixtureRecommendedModel, storedModel,
		"the stored model must be the first recommended model — the same model the key check probed")
	assert.NotEqual(t, "default", storedModel,
		"the placeholder must never reach the stored row")

	var provider gen.Provider
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &provider))
	assert.Nil(t, provider.Validation,
		"the recommended model answered 200, so the key is valid and the save carries "+
			"no warning; body=%s", w.Body.String())
}
