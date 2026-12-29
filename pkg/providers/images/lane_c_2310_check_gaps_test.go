package images

import (
	"encoding/base64"
	"errors"
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// T-17: the public constructor uses the one 660s request/body deadline;
// the concrete HTTP client factory used to validate and send has no own limit.
func TestLaneC2310Gap04aPublicCallerHasNoCompetingClientTimeout(t *testing.T) {
	conn := laneCConnection("openrouter", 1024)
	c, err := NewCaller(conn)
	if err != nil {
		t.Fatalf("NewCaller: %v", err)
	}
	impl, ok := c.(*caller)
	if !ok || impl.limit != 660*time.Second {
		t.Fatalf("public caller = %T, want the caller with the T-17 limit of 660s", c)
	}
	client, err := newHTTPClient(conn.Proxy)
	if err != nil {
		t.Fatalf("public caller's HTTP client factory: %v", err)
	}
	defer client.CloseIdleConnections()
	if client.Timeout != 0 {
		t.Errorf("HTTP client Timeout = %v, want 0 (only the 660s request deadline)", client.Timeout)
	}
}

// FR-08: the inventory has exactly these rows, and lookup and construction
// agree on which connections are available.
func TestLaneC2310Gap25OffersAndCallerAcceptExactlyTheProvenRows(t *testing.T) {
	fixed := []Offer{
		{Provider: "openrouter", Name: "OpenRouter", ListName: "OpenRouter"},
		{Provider: "openai-chatgpt", Name: "ChatGPT", ListName: "ChatGPT", Models: []Model{{ID: "gpt-image-2", Name: "ChatGPT images", CanChange: new(true)}}},
		{Provider: "minimax-coding-plan", Name: "MiniMax", ListName: "MiniMax Token Plan (minimax.io)", MaxAllInputsBytes: 47 * laneCMiB, Models: []Model{{ID: "MiniMax-H3-Image", Name: "MiniMax-H3-Image", CanChange: new(true)}}},
		{Provider: "minimax", Name: "MiniMax", ListName: "MiniMax (minimax.io)", MaxAllInputsBytes: 47 * laneCMiB, Models: []Model{{ID: "MiniMax-H3-Image", Name: "MiniMax-H3-Image", CanChange: new(true)}}},
	}
	wantProviders := []string{"openrouter", "openai-chatgpt", "minimax-coding-plan", "openai", "google", "minimax"}
	offers := Offers()
	gotProviders := make([]string, 0, len(offers))
	for _, row := range offers {
		gotProviders = append(gotProviders, row.Provider)
		if got, ok := OfferFor(row.Provider); !ok || !reflect.DeepEqual(got, row) {
			t.Errorf("OfferFor(%q) = %+v/%t, want inventory row %+v/true", row.Provider, got, ok, row)
		}
	}
	if !slices.Equal(gotProviders, wantProviders) {
		t.Errorf("Offers provider ids = %q, want exactly %q in order", gotProviders, wantProviders)
	}
	for _, row := range fixed {
		if got, ok := OfferFor(row.Provider); !ok || !reflect.DeepEqual(got, row) {
			t.Errorf("OfferFor(%q) = %+v/%t, want %+v/true", row.Provider, got, ok, row)
		}
	}
	for _, row := range []struct {
		provider string
		models   []string
	}{
		{"openai", []string{"gpt-image-2.6-flare", "gpt-image-2.6-sunburst", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst"}},
		{"google", []string{"gemini-nano-banana-3", "gemini-nano-banana-2.1", "gemini-3.1-flash-lite-image", "gemini-3-pro-image"}},
	} {
		offer, _ := OfferFor(row.provider)
		ids := make([]string, len(offer.Models))
		for i, m := range offer.Models {
			ids[i] = m.ID
			if m.CanChange == nil || !*m.CanChange {
				t.Errorf("%s/%s must explicitly support editing", row.provider, m.ID)
			}
		}
		if !slices.Equal(ids, row.models) {
			t.Errorf("%s models = %q, want %q", row.provider, ids, row.models)
		}
	}
	for _, provider := range wantProviders {
		if c, err := NewCaller(laneCConnection(provider, 1024)); err != nil || c == nil {
			t.Errorf("NewCaller(%q) did not accept offered row: %v", provider, err)
		}
	}
	for _, provider := range []string{"anthropic", "not-a-provider-row"} {
		if got, ok := OfferFor(provider); ok || !reflect.DeepEqual(got, Offer{}) {
			t.Errorf("unproven OfferFor(%q) = %+v/%t, want empty/false", provider, got, ok)
		}
		c, err := NewCaller(laneCConnection(provider, 1024))
		if c != nil || err == nil || err.Error() != fmt.Sprintf("provider %q cannot make pictures", provider) {
			t.Errorf("NewCaller(%q) = %T/%v, want unproven-provider refusal", provider, c, err)
		}
	}
}

type laneCGapErrorAnswer struct {
	status int
	body   string
}

type laneCGapErrorRow struct {
	name, source string
	wantCase     FailureCase
	wantKind     FailureKind
	answers      []laneCGapErrorAnswer
}

func laneCGapErrorTable(t *testing.T, p laneCProbe, rows []laneCGapErrorRow) {
	t.Helper()
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			for i, a := range row.answers {
				t.Run(fmt.Sprintf("%d-fixture-%d", a.status, i+1), func(t *testing.T) {
					t.Logf("oracle: %s + #2310 Error lines", row.source)
					srv, count := laneCRespond(t, a.status, []byte(a.body))
					got, err := laneCCaller(t, laneCConnection(p.provider, 1024), srv.URL, laneCGuard).Create(laneCWithGuard(t), laneCRequest(p))
					e := laneCFailure(t, got, err, row.wantCase, row.wantKind)
					if e.Status != a.status || count.Load() != 1 {
						t.Errorf("failure status/request count = %d/%d, want %d/1", e.Status, count.Load(), a.status)
					}
				})
			}
		})
	}
}

const laneCORFailures = "OpenRouter Errors and Debugging: https://openrouter.ai/docs/api/reference/errors-and-debugging"
const laneCGenericAnswer = `{"error":{"message":"fixture error response"}}`

func TestLaneC2310Gap26OpenRouterClassifiesEachDocumentedErrorBranch(t *testing.T) {
	laneCGapErrorTable(t, laneCProbes[0], []laneCGapErrorRow{
		{"invalid-key", laneCORFailures + " (401)", CaseKeyRejected, KindSignInAgain, []laneCGapErrorAnswer{{401, laneCGenericAnswer}}},
		{"in-flight-budget", laneCORFailures + " (402 limit_source: in-flight budget)", CaseTooManyRequests, KindOther, []laneCGapErrorAnswer{{402, `{"error":{"message":"fixture error response","metadata":{"limit_source":"openrouter_in_flight_budget"}}}`}}},
		{"credits-exhausted", laneCORFailures + " (ordinary 402)", CaseOutOfCredit, KindNoCredit, []laneCGapErrorAnswer{{402, laneCGenericAnswer}}},
		{"flagged-input", laneCORFailures + " (403 flagged_input)", CaseContentRules, KindRefused, []laneCGapErrorAnswer{{403, `{"error":{"message":"fixture error response","metadata":{"flagged_input":"made up"}}}`}}},
		{"rate-limited", laneCORFailures + " (429)", CaseTooManyRequests, KindOther, []laneCGapErrorAnswer{{429, laneCGenericAnswer}}},
		{"other-403", laneCORFailures + " (403 can be an unrelated restriction)", CaseProviderError, KindOther, []laneCGapErrorAnswer{{403, laneCGenericAnswer}}},
	})
}

func TestLaneC2310GapChatGPTClassifiesSignInQuotaAndRateErrors(t *testing.T) {
	const httpSemantics = "HTTP Semantics, RFC 9110 §15; RFC 6585 §4 for 429"
	const codex = "OpenAI Codex public client test (not a ChatGPT image API contract): https://github.com/openai/codex/blob/main/codex-rs/codex-api/src/endpoint/responses_websocket.rs"
	laneCGapErrorTable(t, laneCProbes[1], []laneCGapErrorRow{
		{"sign-in-ended", httpSemantics + " (401 on a sign-in connection)", CaseSignInEnded, KindSignInAgain, []laneCGapErrorAnswer{{401, laneCGenericAnswer}}},
		{"plan-used-up", codex + " (429 usage_limit_reached)", CasePlanUsedUp, KindPlanUsedUp, []laneCGapErrorAnswer{{429, `{"error":{"type":"usage_limit_reached","message":"fixture error response"}}`}}},
		{"rate-limited", httpSemantics + " (other 429)", CaseTooManyRequests, KindOther, []laneCGapErrorAnswer{{429, laneCGenericAnswer}}},
		{"other-error", httpSemantics + " (500)", CaseProviderError, KindOther, []laneCGapErrorAnswer{{500, laneCGenericAnswer}}},
	})
}

const (
	laneCMMErrors = "MiniMax error codes: https://platform.minimax.io/docs/api-reference/errorcode.md"
	laneCMMH3     = "MiniMax H3 HTTP status and message suffix: https://platform.minimax.io/docs/api-reference/image-generation-h3-edits.md"
)

func laneCMMSuffix(status, code int) laneCGapErrorAnswer {
	return laneCGapErrorAnswer{status, fmt.Sprintf(`{"type":"error","error":{"message":"fixture error response (%04d)","http_code":"%d"}}`, code, status)}
}

// Synthetic location/field encoding per #2310 18:12Z; the numeric meanings
// are from the vendor docs, not recorded HTTP-200 errors.
func laneCMMItem(code int) laneCGapErrorAnswer {
	return laneCGapErrorAnswer{200, fmt.Sprintf(`{"data":[{"error":{"code":%d,"message":"fixture item error"}}]}`, code)}
}

func TestLaneC2310Gap29MiniMaxDistinguishesCodesFromHTTPFallback(t *testing.T) {
	laneCGapErrorTable(t, laneCProbes[2], []laneCGapErrorRow{
		{"usage-limit", laneCMMErrors + " (2056, 2067), " + laneCMMH3 + "; 18:09Z ruling separates plan quota from credit", CasePlanUsedUp, KindPlanUsedUp, []laneCGapErrorAnswer{laneCMMSuffix(429, 2056), laneCMMSuffix(402, 2067)}},
		{"insufficient-balance", laneCMMErrors + " (1008, 2053), " + laneCMMH3 + "; 18:12Z item field", CaseOutOfCredit, KindNoCredit, []laneCGapErrorAnswer{laneCMMSuffix(402, 1008), laneCMMItem(2053)}},
		{"content-rules", laneCMMErrors + " (1026, 1027), " + laneCMMH3 + "; 18:12Z item field", CaseContentRules, KindRefused, []laneCGapErrorAnswer{laneCMMSuffix(422, 1026), laneCMMItem(1027)}},
		{"model-not-in-plan", laneCMMErrors + " (2068 is not an exhausted plan), " + laneCMMH3, CaseProviderError, KindOther, []laneCGapErrorAnswer{laneCMMSuffix(402, 2068)}},
		{"fallback-auth", laneCMMH3 + " (401 without a recognized code)", CaseKeyRejected, KindSignInAgain, []laneCGapErrorAnswer{{401, laneCGenericAnswer}}},
		{"fallback-credit", laneCMMH3 + " (402 without a recognized code)", CaseOutOfCredit, KindNoCredit, []laneCGapErrorAnswer{{402, laneCGenericAnswer}}},
		{"fallback-rate", laneCMMH3 + " (429 without a recognized code)", CaseTooManyRequests, KindOther, []laneCGapErrorAnswer{{429, laneCGenericAnswer}}},
		{"fallback-other", laneCMMH3 + " (500 without a recognized code)", CaseProviderError, KindOther, []laneCGapErrorAnswer{{500, laneCGenericAnswer}}},
	})
}

func TestLaneC2310Gap27TokenNumbersAreBoundedWholeAndNeverInferred(t *testing.T) {
	// #2310 Limits and T-45: only whole numbers 0..1,000,000,000; a missing
	// total remains missing even if input and output are both reported.
	picture := laneCPNG(t, 1, 1, color.Black)
	for _, tc := range []struct {
		name, usage string
		want        [3]*int
	}{
		{"zero-and-upper-bound", `{"prompt_tokens":0,"completion_tokens":1,"total_tokens":1000000000}`, [3]*int{new(0), new(1), new(1_000_000_000)}},
		{"above-maximum", `{"prompt_tokens":999999999,"completion_tokens":0,"total_tokens":1000000001}`, [3]*int{new(999_999_999), new(0), nil}},
		{"negative-fraction-and-text", `{"prompt_tokens":-1,"completion_tokens":1.25,"total_tokens":"12"}`, [3]*int{}},
		{"missing-total", `{"prompt_tokens":12,"completion_tokens":16}`, [3]*int{new(12), new(16), nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(fmt.Sprintf(`{"data":[{"b64_json":%q}],"usage":%s}`, base64.StdEncoding.EncodeToString(picture), tc.usage))
			got, err := laneCPictureCall(t, body, 1024)
			laneCResult(t, got, err, picture, tc.want)
		})
	}
}

func TestLaneC2310Gap28ProviderEchoCannotPutDescriptionInLog(t *testing.T) {
	log := laneCLog(t)
	const safe = "vendor echoed description: "
	p := laneCProbes[0]
	r := laneCRequest(p)
	body := laneCJSON(t, map[string]any{"error": map[string]any{"message": safe + r.Prompt, "unexpected": r.Prompt}})
	srv, count := laneCRespond(t, 500, body)
	got, err := laneCCaller(t, laneCConnection(p.provider, 1024), srv.URL, laneCGuard).Create(laneCWithGuard(t), r)
	laneCFailure(t, got, err, CaseProviderError, KindOther)
	text := log()
	laneCNoLogStrings(t, text, r.Prompt)
	if n := len(laneCLogLines(text, r.CallID, "picture request written out")); n != 1 {
		t.Errorf("write receipts = %d, want 1", n)
	}
	if n := len(laneCLogLines(text, r.CallID, "picture call ended", safe+"[description]")); n != 1 {
		t.Errorf("cleaned end receipts = %d, want 1 with provider text minus description", n)
	}
	if count.Load() != 1 {
		t.Errorf("source posts = %d, want 1", count.Load())
	}
}

func TestCompleteImageHTTPBodyWithMalformedJSONIsUnusable(t *testing.T) {
	// Every byte promised by HTTP arrives, even though the JSON cannot be read.
	const malformed = `{"data":[{"b64_json":"fixture`
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		laneCDrain(t, r)
		w.Header().Set("Content-Length", strconv.Itoa(len(malformed)))
		w.WriteHeader(http.StatusOK)
		laneCWrite(t, w, []byte(malformed))
	}))
	t.Cleanup(srv.Close)
	p := laneCProbes[0]
	got, err := laneCCaller(t, laneCConnection(p.provider, 1024), srv.URL, laneCGuard).Create(laneCWithGuard(t), laneCRequest(p))
	e := laneCFailure(t, got, err, CaseNoUsablePicture, KindOther)
	if e.Status != http.StatusOK || count.Load() != 1 {
		t.Errorf("malformed JSON status/call count = %d/%d, want 200/1", e.Status, count.Load())
	}
}

// FR-13, the 18:12Z review and the lead's follow-up: use the approved
// wire mapping, not every available resolution. Omit an unsupported field.
func TestLaneC2310Gap31TranslatedOpenRouterQualityMatchesApprovedMapping(t *testing.T) {
	picture := laneCPNG(t, 1, 1, color.Black)
	p := laneCProbes[0]
	var checked, omitted int
	for _, model := range laneCRecordedModels(t) {
		maker, _, _ := strings.Cut(model.ID, "/")
		field, translated := map[string]string{"openai": "quality", "google": "resolution", "minimax": "resolution"}[maker]
		if !translated {
			continue
		}
		param, supported := model.Params[field]
		checked++
		if !supported {
			omitted++
		}
		t.Run(model.ID, func(t *testing.T) {
			p := p
			p.model = model.ID
			for _, level := range []string{"low", "medium", "high"} {
				t.Run("wire_"+level, func(t *testing.T) {
					body := laneCCaptureWire(t, p, picture, "square", level)
					if !supported {
						laneCAbsent(t, body, field)
						return
					}
					want := level // OpenAI's three named quality levels are distinct.
					if field == "resolution" {
						want = "1K" // Also all three levels on flash-lite, which has only 1K.
						if level == "high" && slices.Contains(param.Values, any("2K")) {
							want = "2K"
						}
					}
					if !slices.Contains(param.Values, any(want)) {
						t.Fatalf("approved %s=%q is not in the recorded model list %v", field, want, param.Values)
					}
					laneCField(t, body, field, want)
				})
			}
		})
	}
	if checked != 16 || omitted != 1 {
		t.Errorf("translated models checked/field omitted = %d/%d, want 16/1 from the recording", checked, omitted)
	}
}

func TestLaneC2310GapEmptySignInIsRefusedAfterRecheckWithoutSending(t *testing.T) {
	log := laneCLog(t)
	p := laneCProbes[1]
	srv, count := laneCRespond(t, 500, []byte(laneCGenericAnswer))
	conn := laneCConnection(p.provider, 1024)
	var order []string
	conn.SignIn = func() (string, string, error) { order = append(order, "sign-in"); return "", "", nil }
	conn.Recheck = func() error { order = append(order, "recheck"); return nil }
	r := laneCRequest(p)
	got, err := laneCCaller(t, conn, srv.URL, laneCGuard).Create(laneCWithGuard(t), r)
	e := laneCFailure(t, got, err, CaseSignInEnded, KindSignInAgain)
	if e.Status != 0 || count.Load() != 0 || !slices.Equal(order, []string{"sign-in", "recheck"}) {
		t.Errorf("empty sign-in status/calls/order = %d/%d/%v, want 0/0/[sign-in recheck]", e.Status, count.Load(), order)
	}
	if n := len(laneCLogLines(log(), r.CallID, "picture call ended", "the sign-in returned no token")); n != 1 {
		t.Errorf("empty sign-in end receipts with cause = %d, want 1", n)
	}
}

func TestLaneC2310GapRecheckLogsCleanCauseBeforeSending(t *testing.T) {
	log := laneCLog(t)
	p := laneCProbes[1]
	r := laneCRequest(p)
	veto := errors.New("fixture recheck refused: " + r.Prompt + " " + laneCToken + " " + laneCAccount)
	srv, count := laneCRespond(t, 500, []byte(laneCGenericAnswer))
	conn := laneCConnection(p.provider, 1024)
	conn.Recheck = func() error { return veto }
	got, err := laneCCaller(t, conn, srv.URL, laneCGuard).Create(laneCWithGuard(t), r)
	sameError := err == veto //nolint:errorlint // FR-16 requires the exact Recheck error, not a wrapper.
	if !sameError || got.Data != nil || got.Usage != (Usage{}) || count.Load() != 0 {
		t.Errorf("after Recheck veto: unchanged error=%t data=%d usage=%+v requests=%d; want true/0/empty/0", sameError, len(got.Data), got.Usage, count.Load())
	}
	text := log()
	laneCNoLogStrings(t, text, r.Prompt, laneCToken, laneCAccount)
	cause := "fixture recheck refused: [description] " + logger.MaskReplacement + " " + logger.MaskReplacement
	if n := len(laneCLogLines(text, r.CallID, "picture call ended", "failed before sending", cause)); n != 1 {
		t.Errorf("failed-before-sending receipts with exact cleaned cause = %d, want 1", n)
	}
	if n := len(laneCLogLines(text, r.CallID, "picture request written out")); n != 0 {
		t.Errorf("vetoed request write receipts = %d, want 0", n)
	}
}

func TestLaneC2310GapAllConnectionsUseExplicitProxyWithoutIdempotencyHeader(t *testing.T) {
	// FR-14: the proxy answers instead of forwarding; a direct fallback is
	// detectable at the local origin, not sent to any vendor host.
	for _, p := range laneCProbes {
		t.Run(p.provider, func(t *testing.T) {
			picture := laneCPNG(t, 1, 1, color.Black)
			answer := laneCRecordedAnswer(t, p, picture, p.createTokens)
			origin, direct := laneCRespond(t, 500, []byte(laneCGenericAnswer))
			var proxied atomic.Int32
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				proxied.Add(1)
				if r.Method != http.MethodPost || r.RequestURI != origin.URL+p.createPath {
					t.Errorf("proxy request = %s %q, want POST %s", r.Method, r.RequestURI, origin.URL+p.createPath)
				}
				if _, present := r.Header["Idempotency-Key"]; present {
					t.Error("image request carried Idempotency-Key")
				}
				laneCDrain(t, r)
				laneCWrite(t, w, answer)
			}))
			t.Cleanup(proxy.Close)
			conn := laneCConnection(p.provider, 1024)
			conn.Proxy = proxy.URL
			got, err := laneCCaller(t, conn, origin.URL, laneCGuard).Create(laneCWithGuard(t), laneCRequest(p))
			laneCResult(t, got, err, picture, [3]*int{&p.createTokens[0], &p.createTokens[1], &p.createTokens[2]})
			if proxied.Load() != 1 || direct.Load() != 0 {
				t.Errorf("proxy/direct requests = %d/%d, want 1/0", proxied.Load(), direct.Load())
			}
		})
	}
}

func TestLaneC2310GapCallerFormattingShowsOnlyProvider(t *testing.T) {
	conn := laneCConnection("openrouter", 1024)
	c, err := NewCaller(conn)
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"%s", "%v", "%+v", "%#v"} {
		if got := fmt.Sprintf(format, c); got != conn.Provider {
			t.Errorf("caller format %q did not yield only the provider (key present: %t)", format, strings.Contains(got, conn.APIKey))
		}
	}
}

func TestLaneC2310GapOpenRouterModelNameFallsBackToID(t *testing.T) {
	const id = "fixture/unnamed-picture-model"
	const body = `{"data":[{"id":"` + id + `","supported_parameters":{"aspect_ratio":{"type":"enum","values":["1:1"]}}}]}`
	srv, count := laneCRespond(t, 200, []byte(body))
	got, err := openRouterModels(laneCWithGuard(t), "", srv.URL, laneCGuard)
	laneCModelResults(t, got, err, []Model{{ID: id, Name: id}})
	if count.Load() != 1 {
		t.Errorf("model list requests = %d, want 1", count.Load())
	}
}
