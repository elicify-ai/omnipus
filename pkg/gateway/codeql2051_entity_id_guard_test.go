package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// #2051 — Chief Architect ruling, recorded in
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1519-r8-v1-v7.md,
// "06:35Z #2051 CodeQL clean-up": validateEntityID refuses
// control characters, and every create path for a chosen id refuses the same
// characters. The expected values below come from that ruling and the spec's
// F-B row (unicode.IsControl alphabet: C0 0x00-0x1F, DEL 0x7F, C1 0x80-0x9F),
// not from running the code. U+2028/U+2029 are line/paragraph separators, not
// control characters, and stay admitted (out of the ruling's scope).

// codeQL2051ControlIDValues enumerates the alphabet the ruling refuses. The
// named rows of the spec sit first; the sweeps close the whole closed range so
// a boundary regression (e.g. an off-by-one at 0x1F or 0x9F) cannot pass.
func codeQL2051ControlIDValues() map[string]string {
	refuse := map[string]string{
		"line_break_lf":  "a\nb",
		"line_break_cr":  "a\rb",
		"tab":            "a\tb",
		"del_7f":         "a\x7fb",
		"c1_nel_85":      "a\u0085b",
		"nul":            "a\x00b",
		"c1_boundary_9f": "a\u009fb",
	}
	for c := rune(0x01); c <= 0x1f; c++ {
		refuse["c0_"+fmt.Sprintf("%02x", c)] = "a" + string(c) + "b"
	}
	for c := rune(0x80); c <= 0x9f; c++ {
		refuse["c1_"+fmt.Sprintf("%02x", c)] = "a" + string(c) + "b"
	}
	return refuse
}

// TestValidateEntityIDRefusesControlCharacters is CA-required table test (a):
// the helper refuses every control character while every existing refusal and
// every ordinary id keeps its today behaviour.
func TestValidateEntityIDRefusesControlCharacters(t *testing.T) {
	t.Run("control characters are refused", func(t *testing.T) {
		for name, id := range codeQL2051ControlIDValues() {
			t.Run(name, func(t *testing.T) {
				err := validateEntityID(id)
				require.Error(t, err,
					"CA 2026-12-04 06:31Z, validateEntityID refuses control characters (#2051): id %q must be refused", id)
			})
		}
	})

	t.Run("URL-decoded line break is refused", func(t *testing.T) {
		// The request transport delivers %0A already decoded; decode exactly
		// as the router does and refuse the decoded value.
		decoded, err := url.PathUnescape("a%0Ab")
		require.NoError(t, err, "fixture: %0A must decode")
		require.Equal(t, "a\nb", decoded, "fixture: %0A decodes to a line break")
		require.Error(t, validateEntityID(decoded),
			"CA 2026-12-04 06:31Z, validateEntityID refuses control characters (#2051)")
	})

	t.Run("existing refusals are unchanged", func(t *testing.T) {
		for _, id := range []string{"", "/", "\\", "..", "a/../b", `a\b`} {
			require.Error(t, validateEntityID(id),
				"existing refusal must survive F-B for id %q", id)
		}
	})

	t.Run("ordinary ids still pass", func(t *testing.T) {
		// UUID, ULID, dotted/underscored names, non-ASCII letters, and the two
		// Unicode line separators the ruling leaves out.
		for _, id := range []string{
			"3f6b3cf0-9c46-4b6e-8d0f-2f6a1e9c7b21",
			"01JDEM0DEM0DEM0DEM0DEM0DEM", // ULID-shaped
			"my-server_1.v2",
			"café",
			"ws\u2028name",
			"ws\u2029name",
			"session\xff\xfe-id", // invalid UTF-8: ranging yields U+FFFD, not a control
		} {
			require.NoError(t, validateEntityID(id),
				"ordinary id %q must keep passing validateEntityID", id)
		}
	})
}

// TestRestToolResultsControlCharacterIDRefusedBeforeStore pins the REST side
// (F-B-REST representative): a request whose path id carries a control
// character gets the handler's existing 400 for an invalid id — same status,
// same body text as for an id with "/" — and never reaches the store.
func TestRestToolResultsControlCharacterIDRefusedBeforeStore(t *testing.T) {
	api := &restAPI{homePath: t.TempDir()}

	t.Run("line-break session id gets the invalid-id 400", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet,
			"/api/v1/sessions/"+url.PathEscape("s\n1")+"/tool-results/ref-2051", nil)
		require.Equal(t, "/api/v1/sessions/s\n1/tool-results/ref-2051", request.URL.Path,
			"fixture: the real request parser must decode %0A into the path segment")
		response := httptest.NewRecorder()
		api.HandleToolResults(response, request)

		require.Equal(t, http.StatusBadRequest, response.Code,
			"CA 2026-12-04 06:31Z, validateEntityID refuses control characters (#2051)")
		require.JSONEq(t, `{"error":"invalid session_id"}`, response.Body.String(),
			"the control-char refusal must reuse the handler's existing invalid-id body")
	})

	t.Run("same status and body as the slash refusal", func(t *testing.T) {
		response := httptest.NewRecorder()
		api.HandleToolResults(response, httptest.NewRequest(http.MethodGet,
			"/api/v1/sessions/s/1/tool-results/ref-2051", nil))
		require.Equal(t, http.StatusBadRequest, response.Code)
		require.JSONEq(t, `{"error":"invalid session_id"}`, response.Body.String(),
			"the control-char refusal must match today's '/' refusal exactly")
	})

	t.Run("the store is never reached", func(t *testing.T) {
		_, statErr := os.Stat(filepath.Join(api.homePath, "tool_results"))
		require.True(t, errors.Is(statErr, os.ErrNotExist),
			"the refused request must stop before the store creates anything")
	})
}

// codeQL2051ConfigBytes reads the fixture config.json bytes for the
// nothing-written assertions of the create-path rows.
func codeQL2051ConfigBytes(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "fixture: read config.json")
	return raw
}

// TestAddMCPServerRestRefusesControlCharacterName is the REST create-path test
// (spec section 3 last row / section 4 row 1): addMCPServer already calls
// validateEntityID(req.Name), so F-B alone must refuse a control-bearing name
// with the existing 400 and write nothing to config.json.
func TestAddMCPServerRestRefusesControlCharacterName(t *testing.T) {
	for name, server := range map[string]string{
		"line_break": "srv\nx",
		"tab":        "srv\tx",
		"del":        "srv\x7fx",
	} {
		t.Run(name, func(t *testing.T) {
			api, configPath := codeQL2051LoopAPI(t)
			before := codeQL2051ConfigBytes(t, configPath)

			body, err := json.Marshal(map[string]any{
				"name":      server,
				"transport": "stdio",
				"command":   "npx",
			})
			require.NoError(t, err)
			response := httptest.NewRecorder()
			api.addMCPServer(response, httptest.NewRequest(http.MethodPost,
				"/api/v1/mcp-servers", bytes.NewReader(body)))

			require.Equal(t, http.StatusBadRequest, response.Code,
				"CA 2026-12-04 06:31Z, validateEntityID refuses control characters (#2051): create path must refuse %q", server)
			require.Contains(t, response.Body.String(), "invalid server name",
				"the create path must reuse addMCPServer's existing refusal body")
			require.Equal(t, before, codeQL2051ConfigBytes(t, configPath),
				"nothing may be written to config.json for a refused name")
		})
	}
}

// TestPutProviderControlCharacterIDRefused is the provider create-path test
// (spec section 4 row 3): PUT /providers/{id} admits through
// validateEntityID(sub), so F-B alone must refuse a control-bearing id with
// the existing field-id 400 and leave config.json untouched. The refusal sits
// before the auth gate, so a bare fixture proves the admission order too: on
// the pre-F-B base the control-bearing id is admitted past it and the request
// fails later (401 at auth), which is exactly the gap F-B closes.
func TestPutProviderControlCharacterIDRefused(t *testing.T) {
	for name, id := range map[string]string{
		"line_break": "p\nx",
		"tab":        "p\tx",
	} {
		t.Run(name, func(t *testing.T) {
			api, configPath := codeQL2051BareAPI(t)
			// Close the pre-auth onboarding window explicitly. On the unfixed
			// base an admitted id then gets the intended 401, not a nil-loop
			// panic later in provider decoding. The fixed edge still returns 400.
			api.onboardingStateUnknown = true
			before := codeQL2051ConfigBytes(t, configPath)

			body, err := json.Marshal(map[string]any{
				"provider": id,
				"model":    "test-model-2051",
				"api_base": "http://127.0.0.1:1", // refuses instantly, offline and online
				"api_key":  "sk-2051-fixture",
			})
			require.NoError(t, err)
			request := httptest.NewRequest(http.MethodPut,
				"/api/v1/providers/"+url.PathEscape(id), bytes.NewReader(body))
			response := httptest.NewRecorder()
			api.putProviderHTTP(response, request, id)

			require.Equal(t, http.StatusBadRequest, response.Code,
				"CA 2026-12-04 06:31Z, validateEntityID refuses control characters (#2051): PUT provider id %q must be refused", id)
			require.Contains(t, response.Body.String(), "invalid provider id",
				"the create path must reuse providerPutAdmit's existing refusal body")
			require.Equal(t, before, codeQL2051ConfigBytes(t, configPath),
				"nothing may be written to config.json for a refused provider id")
		})
	}
}

// TestCodeQL2051_OnboardingCustomProviderRefusesControlCharacterID is spec
// section 4's onboarding row: onboarding with a custom provider id holding a
// control character is refused by the custom path's admission gate
// (rest_onboarding.go refuseCustomProvider, check C1 — the same
// validateEntityID rule), and nothing is saved. The control character sits
// mid-string because the gate trims leading/trailing space first; a padded id
// would legitimately survive trimming. On the base commit the gate admits
// both ids (it falls through to providers.Admit and returns false), so this
// test is red there for the create-path gap the ruling closes.
// CA 2026-12-04 06:31Z, validateEntityID refuses control characters (#2051).
func TestCodeQL2051_OnboardingCustomProviderRefusesControlCharacterID(t *testing.T) {
	for name, id := range map[string]string{
		"tab":        "pad\tx-2051",
		"del_0x7f":   "srv\x7fx-2051",
		"line_break": "srv\nx-2051",
		"c1_padding": "srv\u0085x-2051",
	} {
		t.Run(name, func(t *testing.T) {
			ro := &restAPIHandleCompleteOnboarding{
				w: httptest.NewRecorder(),
				provider: onboardingProviderChoice{
					AuthMethod: config.AuthMethodAPIKey,
					ID:         id,
					Endpoint:   "http://127.0.0.1:9", // refuses instantly if ever probed
					Protocol:   "openai-compatible",
					Model:      "model-2051",
					APIKey:     "sk-2051-fixture",
				},
			}

			refused := ro.refuseCustomProvider()

			require.True(t, refused,
				"CA 2026-12-04 06:31Z, validateEntityID refuses control characters (#2051): the custom-provider gate must refuse id %q", id)
			recorder, ok := ro.w.(*httptest.ResponseRecorder)
			require.True(t, ok, "fixture: the recorder must be reachable")
			require.Equal(t, http.StatusBadRequest, recorder.Code,
				"CA 2026-12-04 06:31Z: the refusal must be an HTTP 400 on field id")
			// Exact refusal body, decoded (not a substring probe: the JSON
			// encoding escapes the message's quotes).
			var refusal gen.ErrorResponse
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &refusal),
				"fixture: the refusal body must be the generated error shape")
			require.Equal(t, onboardingCustomIDShapeMsg, refusal.Error,
				"the create path must reuse onboarding's existing id-shape refusal text")
			require.NotNil(t, refusal.Field, "the id-shape refusal must name a field")
			require.Equal(t, "id", *refusal.Field,
				"the id-shape refusal must name the id field")
			// "Nothing saved": the gate returning true is the handler's
			// refusal branch — it writes no provider row and no credential.
			// The recorder never carrying a success code is that branch's
			// visible fingerprint.
			require.NotEqual(t, http.StatusOK, recorder.Code)
		})
	}
}
