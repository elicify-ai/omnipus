// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

// validate_key_listfetch_2029_test.go — fix-row 6 tests for issue #2029: a
// row with no catalog models (an operator-typed custom address, a local
// runtime) has its probe models fetched LIVE, and when that model-list
// request fails the check used to fall through to BuildMessage and blame
// the operator's internet connection — even though the host had ANSWERED,
// for example with 404 because the address path has a typo (`…/v1x`).
// On a loopback base the same fall-through claimed "the local server
// doesn't seem to be running" for a server that had just answered.
//
// Oracle: /workspace/logs/2029/fix/brief-fix-row6.md R1 (a reached host's
// not-found style answer carries the "answered, but the address or model
// was not found" message, outcome unchanged), R2 (a real transport failure
// keeps the generic text) and R4 (SEC-16: the key never appears in a
// message); message texts and the status set are report.md fix step 3
// (reachedNotFoundStatuses = 404/405/410/422). Expected values derive from
// those documents, never from running the implementation.
//
// Row-6 scope note (brief): the chat-probe path's not-found message is
// already covered by validate_key_2029_red_test.go. These tests cover the
// path that never reaches a chat probe: the live model-list fetch fails and
// no candidate model exists, so ValidateKey returns early.
//
// TestValidateKey_ListFetchTransportFailure_KeepsInternetText is the R2
// regression guard: it asserts today's (correct) generic text for a real
// transport failure and must PASS before and after the fix, like the red
// pack's TestValidateKey_OpenAICompatible_Unchanged.

package providers_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
)

// fakeKey is a distinctive fake API key: no message may ever carry it
// (SEC-16, brief R4).
const fakeKey = "sk-typo-fake-KEY-9f3a"

// listFetch404Body is the body a reached host answers a wrong address with;
// its content must never surface to the operator (SEC-16).
const listFetch404Body = `{"error":{"message":"not found","type":"invalid_request_error"}}`

// getsTo returns the GET requests the stub saw at exactly path.
func getsTo(r *probeRecorder, path string) []probeSeen {
	all := r.list()
	out := make([]probeSeen, 0, len(all))
	for _, s := range all {
		if s.Method == http.MethodGet && s.Path == path {
			out = append(out, s)
		}
	}
	return out
}

// requireListFetchProbed fails the test when the stub saw no GET on the
// model-list path — an empty recording would mean the fetch never ran and
// the message asserts below would pass vacuously (the false-green check).
func requireListFetchProbed(t *testing.T, r *probeRecorder, path string) {
	t.Helper()
	if len(getsTo(r, path)) == 0 {
		t.Fatalf("instrument check: the stub saw no GET %s — the live model-list fetch never ran; upstream saw %+v", path, r.list())
	}
}

// listFetch404Result runs one ValidateKey call for a row with no catalog
// models whose live model-list fetch is answered with status (a not-found
// style answer, brief R1). providerID is deliberately NOT a catalog id, so
// no catalog candidate exists and the fetch is the only source of probe
// models; remote chooses the locality — true reaches the loopback stub
// through its IPv4-mapped IPv6 URL (mappedRemoteURL, remote to
// isLoopbackBaseURL, the reported case), false keeps the plain loopback
// URL. It asserts the fetch actually ran and returns the result.
func listFetch404Result(t *testing.T, providerID string, status int, remote bool) providers.ValidationResult {
	t.Helper()
	srvURL, rec := newRecordingStub(t, func(_ *http.Request, _ string) (int, string) {
		return status, listFetch404Body
	})
	base := srvURL + "/v1"
	if remote {
		base = mappedRemoteURL(srvURL) + "/v1"
	}
	in := providers.ValidateInput{
		ProviderID:   providerID,
		ProviderName: "Acme",
		BaseURL:      base,
		APIKey:       fakeKey,
		// No ProbeModels, no Catalog: the live fetch is the only source.
	}
	res := providers.ValidateKey(context.Background(), in, providers.NoopChecker{})
	requireListFetchProbed(t, rec, "/v1/models")
	return res
}

// assertNotFoundMessage carries the message asserts shared by the R1 rows:
// the documented reached-host sentence, none of the two wrong attributions,
// and no key anywhere (SEC-16).
func assertNotFoundMessage(t *testing.T, res providers.ValidationResult) {
	t.Helper()
	if !strings.Contains(res.Message, "answered, but the address or model was not found") {
		t.Errorf("a reached host's not-found answer must carry the documented sentence; message=%q", res.Message)
	}
	if strings.Contains(res.Message, "internet connection") {
		t.Errorf("a host that ANSWERED must not be blamed on the internet; message=%q", res.Message)
	}
	if strings.Contains(res.Message, "doesn't seem to be running") {
		t.Errorf("a host that ANSWERED must not be reported as a server that is not running; message=%q", res.Message)
	}
	if strings.Contains(res.Message, fakeKey) {
		t.Errorf("SEC-16: the message must never contain the API key; message=%q", res.Message)
	}
}

// TestValidateKey_ListFetch404_CustomAddress_SaysNotFoundNotInternet is
// brief R1 for a custom address (the reported Z.ai/OpenRouter typo shape):
// the host answered the live model-list fetch with a not-found style
// status, so the outcome stays Unreachable (warning, the save proceeds)
// but the message must say the address or model was not found — never the
// internet-connection text. Every status of reachedNotFoundStatuses must
// trigger it: dropping any one must fail here.
func TestValidateKey_ListFetch404_CustomAddress_SaysNotFoundNotInternet(t *testing.T) {
	statuses := []int{
		http.StatusNotFound,
		http.StatusMethodNotAllowed,
		http.StatusGone,
		http.StatusUnprocessableEntity,
	}
	for _, status := range statuses {
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			res := listFetch404Result(t, "acme-typo", status, true)
			if res.Outcome != providers.OutcomeUnreachable {
				t.Errorf("HTTP %d from a reached host stays a warning outcome (unreachable), got %s (message=%q)",
					status, res.Outcome, res.Message)
			}
			if res.Blocks() {
				t.Errorf("HTTP %d from a reached host must not block the save", status)
			}
			if res.ProbedModel != "" {
				t.Errorf("no chat probe can have run when the model-list fetch failed; ProbedModel=%q", res.ProbedModel)
			}
			assertNotFoundMessage(t, res)
		})
	}
}

// TestValidateKey_ListFetch404_Loopback_NotServerDown is brief R1 for the
// loopback locality: a RUNNING local server that answers the model-list
// fetch with 404 must get the not-found sentence, not "the local server
// doesn't seem to be running" (the same misattribution the red pack's
// gateway row fixed for the chat probe, on the list-fetch path here).
func TestValidateKey_ListFetch404_Loopback_NotServerDown(t *testing.T) {
	res := listFetch404Result(t, "acme-local-typo", http.StatusNotFound, false)
	if res.Outcome != providers.OutcomeUnreachable {
		t.Errorf("a reached loopback host stays a warning outcome (unreachable), got %s (message=%q)",
			res.Outcome, res.Message)
	}
	assertNotFoundMessage(t, res)
}

// TestValidateKey_ListFetch404_AnthropicProtocol_SaysNotFound is brief R1
// for the Anthropic protocol path: with protocol anthropic the live list is
// fetched at {base minus /v1}/v1/models with the protocol's headers; a 404
// there (a typo address behind an anthropic-protocol custom row) must get
// the not-found sentence, not the loopback server-down text.
func TestValidateKey_ListFetch404_AnthropicProtocol_SaysNotFound(t *testing.T) {
	srvURL, rec := newRecordingStub(t, func(_ *http.Request, _ string) (int, string) {
		return http.StatusNotFound,
			`{"type":"error","error":{"type":"not_found_error","message":"Not Found"}}`
	})
	in := providers.ValidateInput{
		ProviderID:   "acme-anthropic-typo",
		ProviderName: "Acme",
		BaseURL:      srvURL + "/v1",
		APIKey:       fakeKey,
		Protocol:     catalog.ProtocolAnthropic,
	}
	res := providers.ValidateKey(context.Background(), in, providers.NoopChecker{})
	requireListFetchProbed(t, rec, "/v1/models")

	if res.Outcome != providers.OutcomeUnreachable {
		t.Errorf("a reached anthropic host stays a warning outcome (unreachable), got %s (message=%q)",
			res.Outcome, res.Message)
	}
	assertNotFoundMessage(t, res)
}

// TestValidateKey_ListFetchTransportFailure_KeepsInternetText is brief R2's
// regression guard: a real transport failure (no answer at all — the server
// was closed, connection refused) keeps the generic internet-connection
// text. It must pass before and after the fix.
func TestValidateKey_ListFetchTransportFailure_KeepsInternetText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	closedURL := srv.URL
	srv.Close() // force the transport error: nothing is listening any more

	res := providers.ValidateKey(context.Background(), providers.ValidateInput{
		ProviderID:   "acme-typo",
		ProviderName: "Acme",
		BaseURL:      mappedRemoteURL(closedURL) + "/v1",
		APIKey:       fakeKey,
	}, providers.NoopChecker{})

	if res.Outcome != providers.OutcomeUnreachable {
		t.Errorf("a transport failure stays a warning outcome (unreachable), got %s (message=%q)",
			res.Outcome, res.Message)
	}
	if !strings.Contains(res.Message, "check your internet connection") {
		t.Errorf("a real transport failure keeps the generic text; message=%q", res.Message)
	}
	if strings.Contains(res.Message, "not found") {
		t.Errorf("a transport failure must NOT claim an address/model answer; message=%q", res.Message)
	}
	if strings.Contains(res.Message, fakeKey) {
		t.Errorf("SEC-16: the message must never contain the API key; message=%q", res.Message)
	}
}

// ── Fix-row 6b: pins for behaviour that already holds ─────────────────────────

// TestValidateKey_ListFetch500_KeepsGenericText pins the Chief Architect's
// ruling on fix row 6's 5xx open point (evidence-check6.md, "R3 open
// point"): a host that ANSWERS 500 to the model-list request keeps the
// generic BuildMessage text of its locality — the internet-connection
// sentence for a remote-looking address, the local-server sentence for a
// loopback one. Only 404/405/410/422 (reachedNotFoundStatuses) switch to
// the "answered, but … not found" sentence; 500 is not in that set, and a
// later change that puts it there must fail here.
//
// Like the row-6 tests this describes behaviour that already holds, so it
// is green from birth; its failability is proven separately against a
// mutated scratch copy of validate.go (row6b-mutant-a-500.log).
func TestValidateKey_ListFetch500_KeepsGenericText(t *testing.T) {
	localities := []struct {
		name      string
		remote    bool
		wantText  string // the sentence today's text must carry
		forbidden string // the not-found sentence it must NOT drift into
	}{
		{
			name:      "remote_host",
			remote:    true,
			wantText:  "check your internet connection",
			forbidden: "answered, but the address or model was not found",
		},
		{
			name:      "loopback_host",
			remote:    false,
			wantText:  "doesn't seem to be running",
			forbidden: "answered, but the address or model was not found",
		},
	}
	for _, loc := range localities {
		t.Run(loc.name, func(t *testing.T) {
			srvURL, rec := newRecordingStub(t, func(_ *http.Request, _ string) (int, string) {
				return http.StatusInternalServerError, `{"error":{"message":"internal server error"}}`
			})
			base := srvURL + "/v1"
			if loc.remote {
				base = mappedRemoteURL(srvURL) + "/v1"
			}
			res := providers.ValidateKey(context.Background(), providers.ValidateInput{
				ProviderID:   "acme-500",
				ProviderName: "Acme",
				BaseURL:      base,
				APIKey:       fakeKey,
				// No ProbeModels, no Catalog: the live fetch is the only source.
			}, providers.NoopChecker{})
			requireListFetchProbed(t, rec, "/v1/models")

			if res.Outcome != providers.OutcomeUnreachable {
				t.Errorf("HTTP 500 from a reached host stays a warning outcome (unreachable), got %s (message=%q)",
					res.Outcome, res.Message)
			}
			if res.Blocks() {
				t.Errorf("HTTP 500 from a reached host must not block the save")
			}
			if !strings.Contains(res.Message, loc.wantText) {
				t.Errorf("HTTP 500 keeps today's generic text of the locality; want text containing %q, got %q",
					loc.wantText, res.Message)
			}
			if strings.Contains(res.Message, loc.forbidden) {
				t.Errorf("HTTP 500 is not in reachedNotFoundStatuses and must not carry the not-found sentence; message=%q",
					res.Message)
			}
			if strings.Contains(res.Message, fakeKey) {
				t.Errorf("SEC-16: the message must never contain the API key; message=%q", res.Message)
			}
		})
	}
}

// TestValidateKey_ListFetchRefusedLoopback_KeepsServerDownText pins the
// loopback half of fix-row 6b R2: a connection that is REFUSED — the local
// server really is not running, no answer at all — keeps the loopback
// server-down text on the list-fetch path. The row-6 guard
// (TestValidateKey_ListFetchTransportFailure_KeepsInternetText) covers only
// the non-loopback (mapped) refusal; TestValidateKey_TransportError pins
// the outcome with a Catalog (the fetch never runs there) and
// TestBuildMessage_Unreachable_LoopbackVsRemote pins BuildMessage's text
// directly — neither covers this composition through ValidateKey, so it is
// added here. Green from birth; failability proven against a mutated
// scratch copy (row6b-mutant-b-loopback.log).
func TestValidateKey_ListFetchRefusedLoopback_KeepsServerDownText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	closedURL := srv.URL
	srv.Close() // force the refusal: nothing is listening on the loopback port

	res := providers.ValidateKey(context.Background(), providers.ValidateInput{
		ProviderID:   "acme-down",
		ProviderName: "Acme",
		BaseURL:      closedURL + "/v1", // plain loopback URL — no mappedRemoteURL
		APIKey:       fakeKey,
		// No ProbeModels, no Catalog: the live fetch is the only source.
	}, providers.NoopChecker{})

	if res.Outcome != providers.OutcomeUnreachable {
		t.Errorf("a refused connection stays a warning outcome (unreachable), got %s (message=%q)",
			res.Outcome, res.Message)
	}
	if res.Blocks() {
		t.Error("a refused connection must not block the save")
	}
	if !strings.Contains(res.Message, "doesn't seem to be running") {
		t.Errorf("a refused LOOPBACK connection keeps the server-down text; message=%q", res.Message)
	}
	if strings.Contains(res.Message, "internet connection") {
		t.Errorf("a refused loopback connection must not be blamed on the internet; message=%q", res.Message)
	}
	if strings.Contains(res.Message, "answered, but the address or model was not found") {
		t.Errorf("a refused connection has no answer and must not carry the not-found sentence; message=%q", res.Message)
	}
	if strings.Contains(res.Message, fakeKey) {
		t.Errorf("SEC-16: the message must never contain the API key; message=%q", res.Message)
	}
}
