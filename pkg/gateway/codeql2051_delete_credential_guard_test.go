package gateway

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/stretchr/testify/require"
)

// #2051 row CP-2: credential keys are chosen freely at create time (POST
// credentials, MCP env/header refs, channel and mailbox refs), so DELETE keeps
// exactly today's key rule — refuse "", "/", "\\", "..", NUL with 400
// "invalid credential key"; a key with a tab or line break is NOT refused by
// the key check, so no saved credential can become undeletable. deleteCredential
// must therefore STOP calling validateEntityID (which F-B tightens) and use a
// local check with today's rule.
//
// Expected values come from spec section 1 row CP-2, not from the code. These
// rows are green on the pre-F-B base BY DESIGN: the spec keeps today's caller
// behaviour unchanged; the rows guard the boundary after F-B lands.

// TestDeleteCredentialControlCharacterKeyStaysDeletable pins the pass side of
// today's rule: a saved key carrying a tab, a line break or a C1 character
// (all refused by F-B's validateEntityID, none refused by today's key rule)
// must stay deletable after F-B.
func TestDeleteCredentialControlCharacterKeyStaysDeletable(t *testing.T) {
	for name, key := range map[string]string{
		"tab":           "k\tx",
		"line_break":    "k\nx",
		"c1_nel_85":     "k\u0085x",
		"u2028":         "k\u2028x",
		"invalid_utf-8": "k\xffx",
	} {
		t.Run(name, func(t *testing.T) {
			if name == "invalid_utf-8" {
				// CA be99652, credential-names ruling addendum: this name
				// must be refused at Store.Set, never saved for deletion.
				codeQL2051InvalidNameRefusal(t, key)
				return
			}
			api, _ := codeQL2051LoopAPI(t)
			require.NoError(t, api.credStore.Set(key, "codeql2051-secret"),
				"fixture: the store must accept the key at create time (keys are chosen freely)")

			request := codeQL2051WithUser(httptest.NewRequest(http.MethodDelete,
				"/api/v1/credentials/"+url.PathEscape(key), nil))
			require.Equal(t, "/api/v1/credentials/"+key, request.URL.Path,
				"fixture: the real request parser must decode the control-bearing key")
			response := httptest.NewRecorder()
			api.HandleCredentials(response, request)

			require.Equal(t, http.StatusOK, response.Code,
				"CP-2: a saved key with %s must stay deletable; deleteCredential must not inherit F-B's validateEntityID refusal", name)
			_, err := api.credStore.Get(key)
			var notFound *credentials.NotFoundError
			require.ErrorAs(t, err, &notFound,
				"CP-2: the deletion must really remove the stored credential")
		})
	}
}

// TestDeleteCredentialTodayRefusalsUnchanged pins the refuse side of today's
// rule: "", "/", "\\", ".." and NUL keep the existing 400.
func TestDeleteCredentialTodayRefusalsUnchanged(t *testing.T) {
	for name, target := range map[string]string{
		"path_separator": "/api/v1/credentials/a/b", // sub "a/b" contains "/"
		"backslash":      "/api/v1/credentials/a%5Cb",
		"dot_dot":        "/api/v1/credentials/a..b",
		"nul":            "/api/v1/credentials/a%00b",
	} {
		t.Run(name, func(t *testing.T) {
			api, _ := codeQL2051BareAPI(t)
			response := httptest.NewRecorder()
			api.HandleCredentials(response, codeQL2051WithUser(
				httptest.NewRequest(http.MethodDelete, target, nil)))

			require.Equal(t, http.StatusBadRequest, response.Code,
				"CP-2: today's refusal must survive for %s", name)
			require.Contains(t, response.Body.String(), "invalid credential key",
				"CP-2: the refusal body text is unchanged")
		})
	}
}
