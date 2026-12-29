package images

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

type documentedKeyError struct {
	name   string
	status int
	body   string
	caseID FailureCase
	kind   FailureKind
}

// Error codes are from the providers' error references, not recorded calls.
// OpenAI moderation and Google content fixtures use one status from the
// supported range; the vendor documents the code but not an HTTP status.
func TestDocumentedImageKeyConnectionsClassifyKnownAndUnknownErrors(t *testing.T) {
	examples := map[string][]documentedKeyError{
		"openai": {
			{"wrong key", 401, `{"error":{"code":"invalid_api_key","message":"Incorrect API key provided"}}`, CaseKeyRejected, KindSignInAgain},
			{"no credit", 429, `{"error":{"code":"credit_balance_exhausted","message":"Credit balance exhausted"}}`, CaseOutOfCredit, KindNoCredit},
			{"content refused", 400, `{"error":{"type":"image_generation_user_error","code":"moderation_blocked"}}`, CaseContentRules, KindRefused},
			{"organization spend cap is not exhausted credit", 429, `{"error":{"code":"organization_spend_limit_exceeded"}}`, CaseProviderError, KindOther},
			{"project spend cap is not exhausted credit", 429, `{"error":{"code":"project_spend_limit_exceeded"}}`, CaseProviderError, KindOther},
			{"key spend cap is not exhausted credit", 429, `{"error":{"code":"api_key_spend_limit_exceeded"}}`, CaseProviderError, KindOther},
			{"organization usage cap is not exhausted credit", 429, `{"error":{"code":"organization_usage_limit_exceeded"}}`, CaseProviderError, KindOther},
			{"unmapped quota code does not become no credit", 429, `{"error":{"type":"insufficient_quota","code":"fixture_unknown_billing_failure"}}`, CaseProviderError, KindOther},
			{"rate limited", 429, `{"error":{"code":"slow_down"}}`, CaseTooManyRequests, KindOther},
		},
		"google": {
			{"wrong key", 401, `{"error":{"code":"authentication"}}`, CaseKeyRejected, KindSignInAgain},
			{"no credit", 402, `{"error":{"code":"payment_required"}}`, CaseOutOfCredit, KindNoCredit},
			{"content refused", 400, `{"error":{"code":"image_safety"}}`, CaseContentRules, KindRefused},
			{"content refused inside 200", 200, `{"status":"completed","errors":[{"code":"image_prohibited_content"}]}`, CaseContentRules, KindRefused},
			{"daily quota is not a rate limit", 429, `{"error":{"code":"quota_exceeded"}}`, CaseProviderError, KindOther},
			{"rate limited", 429, `{"error":{"code":"rate_limit_exceeded"}}`, CaseTooManyRequests, KindOther},
		},
		"minimax": {
			{"wrong key", 401, `{"type":"error","error":{"type":"authorized_error","message":"login fail (1004)","http_code":"401"}}`, CaseKeyRejected, KindSignInAgain},
			{"no credit", 402, `{"type":"error","error":{"type":"insufficient_balance_error","message":"insufficient balance (1008)","http_code":"402"}}`, CaseOutOfCredit, KindNoCredit},
			{"content refused", 422, `{"type":"error","error":{"type":"unprocessable_entity_error","message":"input content failed safety check: prompt (1026)","http_code":"422"}}`, CaseContentRules, KindRefused},
			{"content refused inside 200", 200, `{"data":[{"error":{"code":"1027","message":"output image failed content safety check"}}]}`, CaseContentRules, KindRefused},
		},
	}
	for _, tc := range documentedKeyConnections {
		t.Run(tc.provider, func(t *testing.T) {
			rows := append(examples[tc.provider], documentedKeyError{"unknown error", 500, `{"error":{"code":"fixture_unknown_error","message":"unclassified fixture error"}}`, CaseProviderError, KindOther})
			for _, row := range rows {
				t.Run(row.name, func(t *testing.T) {
					srv, count := laneCRespond(t, row.status, []byte(row.body))
					out, err := laneCCaller(t, laneCConnection(tc.provider, 1024), srv.URL, laneCGuard).Create(laneCWithGuard(t), tc.request())
					require.EqualValues(t, 1, count.Load(), "failure never causes a retry")
					refusal := laneCFailure(t, out, err, row.caseID, row.kind)
					require.Equal(t, row.status, refusal.Status)
				})
			}
		})
	}
}

type documentedUnexpectedAnswer struct{ name, fields, form string }

const documentedPictureAddressPlaceholder = "FIXTURE_PICTURE_ADDRESS"

func documentedUnexpectedAnswers(provider, picture string) []documentedUnexpectedAnswer {
	if provider == "google" {
		done := `"status":"completed",`
		block := func(content string) string {
			return done + `"steps":[{"type":"model_output","content":[` + content + `]}]`
		}
		inline := `"steps":[{"type":"model_output","content":[{"type":"image","data":"` + picture + `","mime_type":"image/png"}]}]`
		return []documentedUnexpectedAnswer{
			{"missing status", inline, "status missing"},
			{"failed status with a picture", `"status":"failed",` + inline, "status is failed"},
			{"unknown status with a picture", `"status":"fixture-private-status",` + inline, "status is not a documented one"},
			{"missing steps", `"status":"completed"`, "steps missing or empty"},
			{"empty list", done + `"steps":[]`, "steps missing or empty"},
			{"only thought step", done + `"steps":[{"type":"thought","content":[]}]`, "steps without model_output"},
			{"output without picture or text", block(``), "model_output has no image"},
			{"missing image data", block(`{"type":"image","mime_type":"image/png"}`), "image without data"},
			{"address instead of picture", block(`{"type":"image","uri":"FIXTURE_PICTURE_ADDRESS","mime_type":"image/png"}`), "image has an address (uri) instead of data"},
			{"text instead of picture", block(`{"type":"text","text":"fixture returned words, not pixels"}`), "model_output has text but no image"},
			{"invalid base64", block(`{"type":"image","data":"%%%","mime_type":"image/png"}`), "picture data is not base64"},
			{"no valid picture after valid earlier block", block(`{"type":"image","data":"` + picture + `","mime_type":"image/png"},{"type":"image","data":"bm90IGFuIGltYWdl","mime_type":"image/png"}`), "picture is not PNG, JPEG or WebP"},
		}
	}
	return []documentedUnexpectedAnswer{
		{"missing data field", `"created":0`, "data missing or empty"},
		{"empty list", `"data":[]`, "data missing or empty"},
		{"missing picture field", `"data":[{"revised_prompt":"words only"}]`, "data[0].b64_json missing or empty"},
		{"address instead of picture", `"data":[{"url":"FIXTURE_PICTURE_ADDRESS"}]`, "data[0] has an address (url) instead of b64_json"},
		{"text instead of picture", `"data":[{"b64_json":"bm90IGFuIGltYWdl"}]`, "picture is not PNG, JPEG or WebP"},
		{"not a picture object", `"data":["text string"]`, "not JSON, or a field has another type"},
		{"invalid base64 before valid later item", `"data":[{"b64_json":"%%%"},{"b64_json":"` + picture + `"}]`, "picture data is not base64"},
	}
}

func TestDocumentedImageKeyConnectionsRejectUnexpectedSuccessfulAnswers(t *testing.T) {
	picture := base64.StdEncoding.EncodeToString(laneCPNG(t, 1, 1, color.Black))
	for _, tc := range documentedKeyConnections {
		t.Run(tc.provider, func(t *testing.T) {
			for _, row := range documentedUnexpectedAnswers(tc.provider, picture) {
				t.Run(row.name, func(t *testing.T) {
					readLog := laneCLog(t)
					// Provider-controlled extras are not diagnoses and may contain
					// sensitive data. This fixture places all three values in the
					// actual reply, even for an otherwise missing picture field.
					fields := row.fields
					forbidden := []string{laneCKey, laneCPrompt, picture, "fixture-private-status"}
					var downloadCount *atomic.Int32
					if strings.Contains(fields, documentedPictureAddressPlaceholder) {
						download, count := laneCTarget(t)
						downloadCount = count
						address := download.URL + "/generated.png"
						fields = strings.ReplaceAll(fields, documentedPictureAddressPlaceholder, address)
						forbidden = append(forbidden, address)
					}
					usage := `{"input_tokens":7,"output_tokens":23,"total_tokens":30}`
					if tc.provider == "google" {
						usage = `{"total_input_tokens":7,"total_output_tokens":23,"total_tokens":79}`
					}
					body := []byte(fmt.Sprintf(`{%s,"usage":%s,"fixture_debug":{"key":%q,"prompt":%q,"image":%q}}`, fields, usage, laneCKey, laneCPrompt, picture))
					server, calls := laneCRespond(t, http.StatusOK, body)
					out, err := laneCCaller(t, laneCConnection(tc.provider, 1024), server.URL, laneCGuard).Create(laneCWithGuard(t), tc.request())
					require.EqualValues(t, 1, calls.Load(), "exactly one request at the original address; no retry")
					if downloadCount != nil {
						require.Zero(t, downloadCount.Load(), "a supplied picture address is not downloaded")
					}
					refusal := laneCFailure(t, out, err, CaseNoUsablePicture, KindOther)
					require.Equal(t, http.StatusOK, refusal.Status)
					log := readLog()
					laneCNoLogStrings(t, log, forbidden...)
					assertDocumentedMalformedAnswerLog(t, log, tc, row.form)
				})
			}
		})
	}
}

func assertDocumentedMalformedAnswerLog(t *testing.T, log string, tc documentedKeyConnection, form string) {
	t.Helper()
	lines := laneCLogLines(log, laneCCallID, "picture call ended")
	require.Len(t, lines, 1, "one end diagnosis; the complete-write receipt is separate")
	var entry struct {
		Provider string `json:"connection"`
		Model    string `json:"model"`
		Status   int    `json:"status"`
		Outcome  string `json:"outcome"`
		Kind     string `json:"kind"`
		Form     string `json:"answer_form"`
	}
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &entry))
	require.Equal(t, tc.provider, entry.Provider)
	require.Equal(t, tc.model, entry.Model)
	require.Equal(t, http.StatusOK, entry.Status)
	require.Equal(t, "no_usable_picture", entry.Outcome)
	require.Equal(t, "other", entry.Kind)
	require.Equal(t, form, entry.Form)
}

// FR-14: even a redirect that would preserve the method and upload body is
// terminal. A separate local origin sees no request and no key header.
func TestDocumentedImageKeyConnectionsNeverForwardCredentialsOnRedirect(t *testing.T) {
	for _, tc := range documentedKeyConnections {
		t.Run(tc.provider, func(t *testing.T) {
			// A 303 does not need to replay the POST body. It exercises the
			// redirect policy independently of the body's no-replay guard.
			for _, status := range []int{http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
				t.Run(fmt.Sprint(status), func(t *testing.T) {
					var atOrigin, atTarget, keysAtTarget atomic.Int32
					target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						atTarget.Add(1)
						if r.Header.Get("Authorization") != "" || r.Header.Get("X-Goog-Api-Key") != "" {
							keysAtTarget.Add(1)
						}
						laneCDrain(t, r)
						w.WriteHeader(http.StatusNoContent)
					}))
					t.Cleanup(target.Close)
					control, err := http.NewRequestWithContext(laneCWithGuard(t), http.MethodGet, target.URL, nil)
					require.NoError(t, err)
					probe, err := target.Client().Do(control)
					require.NoError(t, err)
					require.NoError(t, probe.Body.Close())
					require.Equal(t, http.StatusNoContent, probe.StatusCode)
					require.EqualValues(t, 1, atTarget.Swap(0), "instrument: redirected origin is reachable and observed")
					origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						atOrigin.Add(1)
						checkDocumentedKeyHeaders(t, tc, r)
						laneCDrain(t, r)
						w.Header().Set("Location", target.URL+"/other-origin")
						w.WriteHeader(status)
						laneCWrite(t, w, []byte(`{"error":{"message":"redirect stopped"}}`))
					}))
					t.Cleanup(origin.Close)
					out, err := laneCCaller(t, laneCConnection(tc.provider, 1024), origin.URL, laneCGuard).Create(laneCWithGuard(t), tc.request())
					require.EqualValues(t, 1, atOrigin.Load(), "exactly one request at the authenticated origin")
					require.Zero(t, keysAtTarget.Load(), "credentials must not reach the other origin")
					require.Zero(t, atTarget.Load(), "the redirect must not be followed, even without keys")
					refusal := laneCFailure(t, out, err, CaseProviderError, KindOther)
					require.Equal(t, status, refusal.Status)
				})
			}
		})
	}
}
