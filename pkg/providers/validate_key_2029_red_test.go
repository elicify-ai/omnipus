// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

// validate_key_2029_red_test.go — RED tests for issue #2029: the provider
// key check sends every provider except Bedrock to the OpenAI-style address
// {base}/chat/completions, so for an Anthropic-protocol row it calls an
// address that does not exist; a wrong Google or xAI key is classified
// valid; and a host that ANSWERED 404 is reported to the operator as
// "check your internet connection".
//
// Oracle: /workspace/logs/2029/report.md — section "Smallest fix (proposed,
// not built)" and its table "Failing tests first", plus the real upstream
// error bodies that investigation captured with a fake key (2026-11-30,
// zz2029_probe_test.go). Expected values derive from that report, never
// from running the implementation.
//
// Every test here asserts the CORRECT behaviour, so a FAIL today is the bug
// reproduction. The one exception is TestValidateKey_OpenAICompatible_Unchanged:
// it is the regression guard for fix step 1's "else probeCompletion
// unchanged" and must PASS before and after the fix.
//
// ValidateInput.Protocol (fix step 1) does not exist yet. Tests reach it
// through setProtocolField, a reflection bridge that sets the field when it
// exists and reports false when it does not, so this package COMPILES
// before the fix. On a catalog row the tests then proceed without the field
// — today's ValidateKey already reads the row's protocol and ignores it for
// anything but Bedrock — which puts today's failure on the behaviour assert
// where it belongs. The missing field is reported as a finding, not worked
// around: a fix that reads ONLY ValidateInput.Protocol will keep these
// tests red until callers pass it, which is the shape the report specifies.

package providers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers"
)

// setProtocolField sets in.Protocol through reflection (#2029 fix step 1
// adds the field). It returns false when the field does not exist yet so the
// caller can say so loudly and proceed — the package must compile before the
// fix lands, and the assert must fail on behaviour, not on the bridge.
func setProtocolField(t *testing.T, in *providers.ValidateInput, protocol string) bool {
	t.Helper()
	f := reflect.ValueOf(in).Elem().FieldByName("Protocol")
	if !f.IsValid() || f.Kind() != reflect.String {
		t.Logf("BLOCKED-observation: providers.ValidateInput has no Protocol field yet " +
			"(#2029 fix step 1 not implemented); continuing without it — " +
			"this test must still fail on the behaviour assert today and go green " +
			"once the probe dispatches on the protocol")
		return false
	}
	f.SetString(protocol)
	return true
}

// probeSeen is one upstream request as the stub observed it.
type probeSeen struct {
	Method, Path, Model, Authorization string
	XAPIKey, Bearer, AnthropicVersion  bool
}

// probeRecorder collects what the stub server saw, race-safely.
type probeRecorder struct {
	mu   sync.Mutex
	seen []probeSeen
}

func (r *probeRecorder) add(s probeSeen) {
	r.mu.Lock()
	r.seen = append(r.seen, s)
	r.mu.Unlock()
}

func (r *probeRecorder) list() []probeSeen {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]probeSeen(nil), r.seen...)
}

// postsTo returns the POST requests the stub saw at exactly path.
func (r *probeRecorder) postsTo(path string) []probeSeen {
	all := r.list()
	out := make([]probeSeen, 0, len(all))
	for _, s := range all {
		if s.Method == http.MethodPost && s.Path == path {
			out = append(out, s)
		}
	}
	return out
}

// readProbeModel decodes the "model" field of a stubbed request body.
func readProbeModel(req *http.Request) string {
	b, _ := io.ReadAll(req.Body)
	var v struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(b, &v)
	return v.Model
}

// newRecordingStub starts an httptest server that records every request and
// answers through respond. It is the same shape as the investigator's
// throwaway stubs in /workspace/logs/2029/zz2029_probe_test.go.
func newRecordingStub(
	t *testing.T,
	respond func(req *http.Request, model string) (status int, body string),
) (string, *probeRecorder) {
	t.Helper()
	rec := &probeRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		s := probeSeen{
			Method:           req.Method,
			Path:             req.URL.Path,
			Model:            readProbeModel(req),
			Authorization:    req.Header.Get("Authorization"),
			XAPIKey:          req.Header.Get("X-Api-Key") != "",
			Bearer:           strings.HasPrefix(req.Header.Get("Authorization"), "Bearer "),
			AnthropicVersion: req.Header.Get("Anthropic-Version") != "",
		}
		rec.add(s)
		status, body := respond(req, s.Model)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, rec
}

// anthropicRespond behaves like api.anthropic.com behind prefix: only
// {prefix}/v1/messages exists, it authenticates the key from x-api-key, and
// every other address — including the OpenAI-style /chat/completions the
// key check sends today — answers 404 not_found_error.
func anthropicRespond(prefix, goodKey string) func(*http.Request, string) (int, string) {
	return func(req *http.Request, _ string) (int, string) {
		if req.Method == http.MethodPost && req.URL.Path == prefix+"/v1/messages" {
			if req.Header.Get("X-Api-Key") != goodKey {
				return http.StatusUnauthorized,
					`{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`
			}
			return http.StatusOK,
				`{"id":"msg_1","type":"message","role":"assistant","model":"probe","content":[{"type":"text","text":"h"}],"stop_reason":"max_tokens","usage":{"input_tokens":1,"output_tokens":1}}`
		}
		return http.StatusNotFound,
			`{"type":"error","error":{"type":"not_found_error","message":"Not Found"}}`
	}
}

// requireStubSeen fails the test when the stub saw no request at all — an
// empty recording would mean the probe never ran and the asserts below
// would pass vacuously (the false-green check).
func requireStubSeen(t *testing.T, rec *probeRecorder) {
	t.Helper()
	if len(rec.list()) == 0 {
		t.Fatalf("instrument check: the stub server saw no request — the probe did not run")
	}
}

// probeAnthropic runs one ValidateKey call against an Anthropic-protocol
// stub mounted at prefix and asserts the probe reached {prefix}/v1/messages
// the way the chat runtime does: POST, x-api-key, anthropic-version, no
// Bearer (report §6 saw exactly this shape from the runtime). The probe
// base is srv.URL + prefix, plus "/v1" when baseEndsInV1 (the MiniMax-style
// catalog base of report table row 3). It returns the result so each test
// can assert its own outcome on top.
func probeAnthropic(t *testing.T, providerID, goodKey, apiKey, prefix, model string, baseEndsInV1 bool) providers.ValidationResult {
	t.Helper()
	srvURL, rec := newRecordingStub(t, anthropicRespond(prefix, goodKey))
	base := srvURL + prefix
	if baseEndsInV1 {
		base += "/v1"
	}
	in := providers.ValidateInput{
		ProviderID:   providerID,
		ProviderName: "Anthropic",
		BaseURL:      base,
		APIKey:       apiKey,
		ProbeModels:  []string{model},
	}
	setProtocolField(t, &in, "anthropic")
	res := providers.ValidateKey(context.Background(), in, providers.NoopChecker{})

	requireStubSeen(t, rec)
	posts := rec.postsTo(prefix + "/v1/messages")
	if len(posts) != 1 {
		t.Fatalf("the key check never probed POST %s; upstream saw: %+v", prefix+"/v1/messages", rec.list())
	}
	p := posts[0]
	if !p.XAPIKey {
		t.Errorf("POST %s must carry the key in x-api-key; saw Authorization=%q", p.Path, p.Authorization)
	}
	if !p.AnthropicVersion {
		t.Errorf("POST %s must carry the anthropic-version header", p.Path)
	}
	if p.Authorization != "" {
		t.Errorf("POST %s must NOT carry an Authorization/Bearer header; saw %q", p.Path, p.Authorization)
	}
	if p.Model != model {
		t.Errorf("probe body model: want %q, got %q", model, p.Model)
	}
	return res
}

// TestValidateKey_Anthropic_ProbesMessagesEndpoint is report table row 1: a
// VALID Anthropic-protocol key must classify valid, and the check must ask
// the address the chat runtime actually uses — POST {base minus /v1}/v1/
// messages with x-api-key and anthropic-version and no Bearer.
func TestValidateKey_Anthropic_ProbesMessagesEndpoint(t *testing.T) {
	res := probeAnthropic(t, "anthropic", "good", "good", "", "claude-sonnet-4-6", false)
	if res.Outcome != providers.OutcomeValid {
		t.Errorf("valid Anthropic key: want outcome valid, got %s (message=%q raw=%q)",
			res.Outcome, res.Message, res.RawDetail)
	}
	if res.ProbedModel != "claude-sonnet-4-6" {
		t.Errorf("ProbedModel: want claude-sonnet-4-6, got %q", res.ProbedModel)
	}
}

// TestValidateKey_Anthropic_WrongKeyBlocks is report table row 2: a WRONG
// Anthropic key answered 401 at /v1/messages must classify invalid_key and
// block the save. Today the check never reaches an endpoint that checks
// keys, so the wrong key is waved through as "unreachable" (report §3).
func TestValidateKey_Anthropic_WrongKeyBlocks(t *testing.T) {
	res := probeAnthropic(t, "anthropic", "good", "WRONG", "", "claude-sonnet-4-6", false)
	if res.Outcome != providers.OutcomeInvalidKey {
		t.Errorf("wrong Anthropic key: want outcome invalid_key, got %s (raw=%q)",
			res.Outcome, res.RawDetail)
	}
	if !res.Blocks() {
		t.Errorf("a 401 from /v1/messages must block the save (Blocks()=false, outcome=%s)", res.Outcome)
	}
}

// TestValidateKey_AnthropicBaseEndingInV1_NotDoubled is report table row 3:
// a MiniMax-style catalog base that already ends in /v1 must probe
// {base minus /v1}/v1/messages — .../anthropic/v1/messages — never a doubled
// /v1/v1/messages and never /chat/completions.
func TestValidateKey_AnthropicBaseEndingInV1_NotDoubled(t *testing.T) {
	res := probeAnthropic(t, "minimax", "good", "good", "/anthropic", "MiniMax-M2.1", true)
	if res.Outcome != providers.OutcomeValid {
		t.Errorf("valid key on a /v1-suffixed Anthropic base: want valid, got %s (raw=%q)",
			res.Outcome, res.RawDetail)
	}
}

// TestValidateKey_OpenAICompatible_Unchanged is the regression guard (report
// table row 7): an openai-compatible row must STILL be probed with POST
// {base}/chat/completions carrying the Bearer key. It must pass before and
// after the fix.
func TestValidateKey_OpenAICompatible_Unchanged(t *testing.T) {
	srvURL, rec := newRecordingStub(t, func(req *http.Request, _ string) (int, string) {
		if req.URL.Path == "/v1/chat/completions" {
			return http.StatusOK,
				`{"id":"c","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"h"},"finish_reason":"length"}]}`
		}
		return http.StatusNotFound, `{"error":{"message":"not found","type":"invalid_request_error"}}`
	})
	in := providers.ValidateInput{
		ProviderID:   "openai",
		ProviderName: "OpenAI",
		BaseURL:      srvURL + "/v1",
		APIKey:       "good",
		ProbeModels:  []string{"gpt-6.1-sol"},
	}
	setProtocolField(t, &in, "openai-compatible")
	res := providers.ValidateKey(context.Background(), in, providers.NoopChecker{})

	requireStubSeen(t, rec)
	posts := rec.postsTo("/v1/chat/completions")
	if len(posts) != 1 {
		t.Fatalf("openai-compatible probe: want exactly one POST /v1/chat/completions, upstream saw %+v", rec.list())
	}
	if posts[0].Authorization != "Bearer good" {
		t.Errorf("openai-compatible probe must carry the Bearer key; Authorization=%q", posts[0].Authorization)
	}
	if res.Outcome != providers.OutcomeValid {
		t.Errorf("valid OpenAI-compatible key: want valid, got %s (raw=%q)", res.Outcome, res.RawDetail)
	}
	if res.ProbedModel != "gpt-6.1-sol" {
		t.Errorf("ProbedModel: want gpt-6.1-sol, got %q", res.ProbedModel)
	}
}

// geminiWrongKeyBody is the REAL body Google's OpenAI-compatible endpoint
// answers a wrong key with (captured 2026-11-30 with a fake key; report
// "Evidence files"): a top-level JSON ARRAY whose error object today's
// parser never reads.
const geminiWrongKeyBody = "[{\n  \"error\": {\n    \"code\": 400,\n    \"message\": \"Please pass a valid API key\",\n    \"status\": \"INVALID_ARGUMENT\"\n  }\n}\n]"

// xaiWrongKeyBody is the REAL x.ai body for a wrong key (captured
// 2026-11-30 with a fake key): "error" is a plain string, not the object
// envelope today's parser expects.
const xaiWrongKeyBody = `{"code":"invalid-argument","error":"Incorrect API key provided. You can obtain an API key from https://console.x.ai."}`

// TestValidateKey_GeminiArrayErrorBody_WrongKey is report table row 8: a
// wrong Google (Gemini) key answered 400 with the real array body must
// classify invalid_key. Today the array body is not read and a 400 counts
// as valid, so a wrong key is reported valid (report §3).
func TestValidateKey_GeminiArrayErrorBody_WrongKey(t *testing.T) {
	res := validateAgainstFixedAnswer(t, "google", "google", http.StatusBadRequest, geminiWrongKeyBody)
	if res.Outcome != providers.OutcomeInvalidKey {
		t.Errorf("wrong Gemini key (400 array body): want invalid_key, got %s (raw=%q)", res.Outcome, res.RawDetail)
	}
}

// TestValidateKey_StringErrorField_WrongKey is report table row 9: a wrong
// xAI key answered 400 with the real plain-string error field must classify
// invalid_key. Today the string field defeats the parser and the 400 counts
// as valid (report §3).
func TestValidateKey_StringErrorField_WrongKey(t *testing.T) {
	res := validateAgainstFixedAnswer(t, "xai", "openai-compatible", http.StatusBadRequest, xaiWrongKeyBody)
	if res.Outcome != providers.OutcomeInvalidKey {
		t.Errorf("wrong xAI key (400 string error): want invalid_key, got %s (raw=%q)", res.Outcome, res.RawDetail)
	}
}

// validateAgainstFixedAnswer runs one ValidateKey call whose stub answers
// status/body at POST {base}/chat/completions — the classification surface
// report fix step 4 changes.
func validateAgainstFixedAnswer(t *testing.T, providerID, protocol string, status int, body string) providers.ValidationResult {
	t.Helper()
	srvURL, rec := newRecordingStub(t, func(req *http.Request, _ string) (int, string) {
		if req.URL.Path == "/v1/chat/completions" {
			return status, body
		}
		return http.StatusNotFound, `{"error":{"message":"not found"}}`
	})
	in := providers.ValidateInput{
		ProviderID:   providerID,
		ProviderName: "X",
		BaseURL:      srvURL + "/v1",
		APIKey:       "wrong-key-under-test",
		ProbeModels:  []string{"first-catalog-model"},
	}
	setProtocolField(t, &in, protocol)
	res := providers.ValidateKey(context.Background(), in, providers.NoopChecker{})
	requireStubSeen(t, rec)
	if len(rec.postsTo("/v1/chat/completions")) != 1 {
		t.Fatalf("instrument check: the stub was not probed at POST /v1/chat/completions; saw %+v", rec.list())
	}
	return res
}

// mappedRemoteURL rewrites a stub URL's 127.0.0.1 host into its IPv4-mapped
// IPv6 form. The dial reaches the same stub, but the URL is NOT loopback to
// isLoopbackBaseURL — so BuildMessage treats it as a reached REMOTE host,
// exactly the reported case, and cannot fall into the local-server advice.
func mappedRemoteURL(srvURL string) string {
	return strings.Replace(srvURL, "127.0.0.1", "[::ffff:127.0.0.1]", 1)
}

// TestBuildMessage_ReachedHostNotFound_DoesNotBlameNetwork is report table
// row 10 / fix step 3: a host that ANSWERED 404 was reached — the operator's
// internet is fine — so the message must never say "check your internet
// connection"; it must say the address or model was not found ("… answered,
// but the address or model was not found").
func TestBuildMessage_ReachedHostNotFound_DoesNotBlameNetwork(t *testing.T) {
	srvURL, rec := newRecordingStub(t, func(_ *http.Request, _ string) (int, string) {
		return http.StatusNotFound, ""
	})
	in := providers.ValidateInput{
		ProviderID:   "openai",
		ProviderName: "OpenAI",
		BaseURL:      mappedRemoteURL(srvURL) + "/v1",
		APIKey:       "k",
		ProbeModels:  []string{"gpt-6.1-sol"},
	}
	setProtocolField(t, &in, "openai-compatible")
	res := providers.ValidateKey(context.Background(), in, providers.NoopChecker{})
	requireStubSeen(t, rec)

	if strings.Contains(res.Message, "internet connection") {
		t.Errorf("a host that ANSWERED 404 must not be blamed on the internet; message=%q", res.Message)
	}
	if !strings.Contains(res.Message, "not found") {
		t.Errorf("a reached host's 404 must say the address or model was not found; message=%q", res.Message)
	}
}

// TestBuildMessage_ReachedHostNotFound_AllStatusesAndLocalities is the tests
// gate's strengthening of
// TestBuildMessage_ReachedHostNotFound_DoesNotBlameNetwork (findings 2 and 4),
// left untouched. Two strengthenings in one table:
//
//   - Finding 2: the reached-host rule is not a 404 rule. 405, 410 and 422
//     prove the host was reached just as well (reachedNotFoundStatuses), and
//     the doc names all four statuses (docs/providers-and-models.md). Dropping
//     any of 405/410/422 from that set must fail here, not only the 404 the
//     old row pins.
//   - Finding 4: the message is the documented sentence — "<provider>
//     answered, but the address or model was not found. Check the address and
//     the model name." — not merely any text containing "not found".
//
// Each case runs twice: against a REMOTE-looking host (the loopback stub
// reached through its IPv4-mapped IPv6 URL, the reported case) and against a
// LOOPBACK host — where the same regression would put the answer on the
// "the local server doesn't seem to be running" sentence instead. Either way
// the operator is told to check a server that answered.
func TestBuildMessage_ReachedHostNotFound_AllStatusesAndLocalities(t *testing.T) {
	statuses := []int{
		http.StatusNotFound,
		http.StatusMethodNotAllowed,
		http.StatusGone,
		http.StatusUnprocessableEntity,
	}
	localities := []struct {
		name string
		// remote rewrites the stub URL so it is no longer loopback to
		// isLoopbackBaseURL (mappedRemoteURL), exercising the internet sentence
		// branch; local keeps the plain 127.0.0.1 URL, exercising the
		// local-server branch.
		remote bool
	}{
		{name: "remote_host", remote: true},
		{name: "loopback_host", remote: false},
	}
	for _, status := range statuses {
		for _, loc := range localities {
			t.Run(fmt.Sprintf("status_%d_%s", status, loc.name), func(t *testing.T) {
				srvURL, rec := newRecordingStub(t, func(_ *http.Request, _ string) (int, string) {
					return status, `{"error":{"message":"not found"}}`
				})
				base := srvURL + "/v1"
				if loc.remote {
					base = mappedRemoteURL(srvURL) + "/v1"
				}
				in := providers.ValidateInput{
					ProviderID:   "openai",
					ProviderName: "OpenAI",
					BaseURL:      base,
					APIKey:       "k",
					ProbeModels:  []string{"gpt-6.1-sol"},
				}
				setProtocolField(t, &in, "openai-compatible")
				res := providers.ValidateKey(context.Background(), in, providers.NoopChecker{})
				requireStubSeen(t, rec)

				if res.Outcome != providers.OutcomeUnreachable {
					t.Errorf("HTTP %d from a REACHED host is a warning outcome (unreachable, the save proceeds), got %s (message=%q)",
						status, res.Outcome, res.Message)
				}
				if !strings.Contains(res.Message, "answered, but the address or model was not found") {
					t.Errorf("HTTP %d from a reached host must carry the documented reached-host sentence; message=%q",
						status, res.Message)
				}
				if !strings.Contains(res.Message, "Check the address and the model name") {
					t.Errorf("HTTP %d from a reached host must carry the documented remediation sentence; message=%q",
						status, res.Message)
				}
				if strings.Contains(res.Message, "internet connection") {
					t.Errorf("a host that ANSWERED HTTP %d must not be blamed on the internet; message=%q",
						status, res.Message)
				}
				if strings.Contains(res.Message, "doesn't seem to be running") {
					t.Errorf("a host that ANSWERED HTTP %d must not be reported as a server that is not running; message=%q",
						status, res.Message)
				}
			})
		}
	}
}
