package security_test

// File purpose: shared helpers for PR-D security tests.
//
// These helpers sit alongside (and deliberately do NOT modify) D1's
// ssrf_matrix_test.go / sandbox_enforcement tests and D3's workflow +
// security_payloads. They are local to the security_test package so that if
// D3 later lifts them into pkg/testutil we can delete this file.
//
// Single-user model (operator directive, 2026-07): the role/RBAC-matrix
// scaffolding (authRole, matrixRequest/matrixExpect/matrixCase,
// gatewayWithRBAC, mustHaveRole) that used to live here was deleted along
// with authz_matrix_test.go — see unauth_access_test.go, which replaces it.
// The re-auth / CSRF helpers below remain in active use by csrf_test.go,
// credential_leakage_test.go, xss_test.go, and supply_chain_test.go.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// startFakeProviderUpstream starts a loopback stand-in for an OpenAI-compatible
// provider that accepts ANY api key: GET /models returns a one-model catalog and
// POST /chat/completions returns a minimal completion, so
// pkg/providers.ValidateKey classifies the key as `valid`.
//
// HandleCompleteOnboarding (pkg/gateway/rest_onboarding.go) now probes the
// submitted api_key before completing onboarding. Every security test in this
// package that onboards an admin needs to point provider.endpoint at a stand-in
// like this one — otherwise the probe makes a live call to api.openai.com /
// api.anthropic.com, which both fails hermeticity (network-dependent test) and,
// on an egress-restricted runner, silently flips the result from a real 401
// (blocked) to Unreachable (200, proceeds) — a red/green that depends on the
// runner's network rather than the code under test.
//
// This is the tests/security counterpart of pkg/gateway's identically-named
// unexported helper in rest_onboarding_test.go; it cannot be reused directly
// because this file lives in the external security_test package.
func startFakeProviderUpstream(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/models"):
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o-mini"}]}`))
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hi"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// randSuffix returns a short timestamp-based suffix suitable for making test
// identifiers unique across parallel runs. It is NOT cryptographic.
func randSuffix() string {
	return fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
}

// signedInPerson is the session a local-mode onboarding answer issues: the
// omnipus-session cookie and the CSRF cookie. Since issue #2229 no sign-in
// answer carries a bearer token, so this pair is how a test acts as the
// onboarded person. A person is needed, not the CLI token, wherever the
// caller must re-type a password: POST /api/v1/auth/reauth verifies the
// context user's password (pkg/gateway/rest_integrations_auth.go::HandleReAuth),
// and the CLI identity has none.
type signedInPerson struct {
	session *http.Cookie
	csrf    *http.Cookie
}

// personFromAnswer reads the session and CSRF cookies off a sign-in answer and
// fails the test when either is missing.
func personFromAnswer(t *testing.T, resp *http.Response) signedInPerson {
	t.Helper()
	var p signedInPerson
	for _, c := range resp.Cookies() {
		switch c.Name {
		case middleware.SessionCookieName:
			p.session = c
		case middleware.CSRFCookieName, middleware.CSRFCookieNameHTTP:
			p.csrf = c
		}
	}
	require.NotNil(t, p.session, "the sign-in answer must set the omnipus-session cookie")
	require.NotEmpty(t, p.session.Value, "the omnipus-session cookie must carry a value")
	require.NotNil(t, p.csrf, "the sign-in answer must set a CSRF cookie")
	require.NotEmpty(t, p.csrf.Value, "the CSRF cookie must carry a value")
	return p
}

// attachSession adds only the session cookie (for a caller that supplies its
// own CSRF pair, or a safe method).
func (p signedInPerson) attachSession(r *http.Request) {
	r.AddCookie(&http.Cookie{Name: p.session.Name, Value: p.session.Value})
}

// attach adds the session cookie plus the issued CSRF cookie and its echo in
// X-Csrf-Token, so a state-changing cookie request passes the double submit.
func (p signedInPerson) attach(r *http.Request) {
	p.attachSession(r)
	r.AddCookie(&http.Cookie{Name: p.csrf.Name, Value: p.csrf.Value})
	r.Header.Set(middleware.CSRFHeaderName, p.csrf.Value)
}

// endDevModeBypass turns gateway.dev_mode_bypass off after onboarding and
// waits until the signed-in person's session cookie is what authenticates.
//
// Why: a harness gateway started without WithBearerAuth has
// dev_mode_bypass=true (pkg/agent/testutil/gateway_harness.go buildConfig),
// and onboarding leaves that flag as it is. While it is on, checkBearerAuth
// answers every request WITHOUT a Bearer header as the synthetic bypass user
// before it looks at the session cookie (pkg/gateway/auth.go checkBearerAuth,
// the dev_mode_bypass short-circuit ahead of ResolveUserFromCookie). The old
// tests sent the onboarding answer's bearer and so never took that branch;
// since issue #2229 they sign in by cookie, so the flag must go first, as on
// a production install (dev_mode_bypass defaults to false). Same technique as
// pkg/gateway rest_retention_reload_integration_test.go: rewrite config.json,
// then POST /reload with the gateway's CLI bearer (the gateway must be
// started with testutil.WithCLIToken()).
//
// The wait ends only when a cookie-only GET of /api/v1/security/rate-limits
// answers 200: that route is behind RequireNotBypass (503 while the bypass is
// on) and withAuth (401 without a valid session), so 200 proves both that
// the bypass is off and that the cookie authenticates the person.
func endDevModeBypass(t *testing.T, gw *testutil.TestGateway, person signedInPerson) {
	t.Helper()
	require.NotEmpty(t, gw.CLIToken(), "endDevModeBypass needs a gateway started with testutil.WithCLIToken()")

	raw, err := os.ReadFile(gw.ConfigPath())
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	gwMap, ok := m["gateway"].(map[string]any)
	require.True(t, ok, "config.json must carry a gateway object")
	gwMap["dev_mode_bypass"] = false
	rewritten, err := json.MarshalIndent(m, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(gw.ConfigPath(), rewritten, 0o600))

	reload, err := http.NewRequest(http.MethodPost, gw.URL+"/reload", nil)
	require.NoError(t, err)
	reload.Header.Set("Authorization", "Bearer "+gw.CLIToken())
	resp, err := gw.HTTPClient.Do(reload)
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode, "POST /reload with the CLI bearer must succeed (body=%s)", string(body))

	deadline := time.Now().Add(5 * time.Second)
	last := 0
	for {
		probe, perr := http.NewRequest(http.MethodGet, gw.URL+"/api/v1/security/rate-limits", nil)
		require.NoError(t, perr)
		probe.Header.Set("Origin", gw.URL)
		person.attachSession(probe)
		presp, perr := gw.HTTPClient.Do(probe)
		if perr == nil {
			last = presp.StatusCode
			_ = presp.Body.Close()
			if last == http.StatusOK {
				// Negative control on the same gateway: the same route with no
				// credential must now be refused 401, so the 200 above came
				// from the session cookie and not from an open door.
				bare, berr := http.NewRequest(http.MethodGet, gw.URL+"/api/v1/security/rate-limits", nil)
				require.NoError(t, berr)
				bare.Header.Set("Origin", gw.URL)
				bresp, berr := gw.HTTPClient.Do(bare)
				require.NoError(t, berr)
				_ = bresp.Body.Close()
				require.Equal(t, http.StatusUnauthorized, bresp.StatusCode,
					"endDevModeBypass: with the bypass off, a request with no credential must be refused 401")
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("endDevModeBypass: a cookie-only GET /api/v1/security/rate-limits did not answer 200 within 5s (last status %d) — the bypass is still on or the session cookie does not authenticate", last)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// onboardCSRFAdmin onboards a single password-backed admin into a freshly
// booted gateway and returns the admin's signed-in session (issue #2229: the
// answer carries no token). Used by the CSRF happy path, which needs a real
// password user to mint a re-auth consent token (the synthetic env-token
// admin from WithBearerAuth has no password hash). Seeding gateway.users via
// onboarding disables the legacy env-token bearer, so callers must
// authenticate with the returned session thereafter. The gateway must be
// started with testutil.WithCLIToken(): endDevModeBypass needs it.
func onboardCSRFAdmin(t *testing.T, gw *testutil.TestGateway, password string) signedInPerson {
	t.Helper()
	onboardBody := map[string]any{
		"provider": map[string]any{
			"auth_method": "api_key",
			"id":          "openai",
			"api_key":     "sk-test-csrf-" + randSuffix(),
			"model":       "gpt-4o",
			"endpoint":    startFakeProviderUpstream(t),
		},
		"admin": map[string]any{
			"username": "csrfadmin",
			"password": password,
		},
	}
	buf, err := json.Marshal(onboardBody)
	require.NoError(t, err)
	req, err := gw.NewRequest(http.MethodPost, "/api/v1/onboarding/complete",
		bytes.NewReader(buf))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := gw.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	require.Equal(t, http.StatusOK, resp.StatusCode,
		"onboarding must succeed to seed the CSRF admin (body=%s)", string(raw))
	requireOnboardingAnswerShape(t, raw, "csrfadmin")
	person := personFromAnswer(t, resp)

	// Turn the harness's dev_mode_bypass off and wait until the seeded admin's
	// session cookie authenticates (see endDevModeBypass for why).
	endDevModeBypass(t, gw, person)
	return person
}

// requireOnboardingAnswerShape checks the body of a successful
// POST /api/v1/onboarding/complete against its contract
// (contracts/components/schemas/OnboardingCompleteResponse.yaml): a JSON
// object, no "token" field (issue #2229: no sign-in answer carries a
// token), only the contract's fields, and the username that was set up.
func requireOnboardingAnswerShape(t *testing.T, raw []byte, wantUsername string) {
	t.Helper()
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fields),
		"the onboarding answer must be a JSON object (body=%s)", string(raw))
	_, hasToken := fields["token"]
	require.False(t, hasToken,
		"issue #2229: the onboarding answer must carry no token field (body=%s)", string(raw))
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var answer generated.OnboardingCompleteResponse
	require.NoError(t, dec.Decode(&answer),
		"the onboarding answer must hold only the contract's fields (body=%s)", string(raw))
	require.Equal(t, wantUsername, answer.Username,
		"the onboarding answer must name the account that was set up (body=%s)", string(raw))
}

// reAuthHeader mirrors pkg/gateway's unexported const of the same name — the
// header the caller replays a single-use re-auth consent token in (Spec-6
// FR-12.2). The re-auth gate (requireReAuth) sits on several sensitive PUT
// routes (/performance, /security/sandbox-config, /providers/{id},
// /agents/{id}/tools; the retired /security/tool-policies is gone, C-22 row 6, and
// its replacement PATCH /security/permissions needs no token, C-2) and rejects an otherwise-authorized
// request that lacks this token with 403. Re-declared here (not imported)
// because tests/security is an external package.
const reAuthHeader = "X-Reauth-Token"

// mintReAuthToken performs the real HTTP consent round-trip:
// POST /api/v1/auth/reauth {"password": <password>} as the signed-in person
// (session cookie + CSRF pair), returning the single-use consent token the
// handler mints. Attach it to the very next sensitive PUT via the
// X-Reauth-Token header.
//
// This is the external-package counterpart to pkg/gateway's withReAuthAdmin
// helper: those handler-level tests mint straight from the in-memory store;
// these tests drive the gateway over HTTP, so the token MUST be obtained via
// the password-verifying /auth/reauth endpoint. The person must therefore
// have a real password hash (an onboarded admin) — the synthetic env-token
// admin and the CLI token have none and cannot mint. The token is single-use,
// so call this once per gated request.
func mintReAuthToken(t *testing.T, client *http.Client, baseURL, origin string, person signedInPerson, password string) string {
	t.Helper()
	payload, err := json.Marshal(map[string]string{"password": password})
	require.NoError(t, err)
	req, err := http.NewRequest(http.MethodPost, baseURL+"/api/v1/auth/reauth",
		bytes.NewReader(payload))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	person.attach(req)
	resp, err := client.Do(req)
	require.NoError(t, err, "POST /api/v1/auth/reauth must not error")
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	require.Equal(t, http.StatusOK, resp.StatusCode,
		"re-auth must succeed to mint a consent token (body=%s)", string(raw))
	var rresp struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(raw, &rresp),
		"re-auth response must be JSON with a token (body=%s)", string(raw))
	require.NotEmpty(t, rresp.Token, "re-auth must mint a non-empty consent token")
	return rresp.Token
}

// isReAuthGatedPUT reports whether (method, path) is a sensitive PUT guarded by
// requireReAuth (Spec-6 FR-12.2). A test issuing one of these as an authorized
// admin must attach a freshly minted X-Reauth-Token or it will 403 at the
// re-auth gate before reaching the handler logic the test means to exercise.
// Matched by suffix/substring because IDs vary (/providers/{id},
// /agents/{id}/tools).
func isReAuthGatedPUT(method, path string) bool {
	if method != http.MethodPut {
		return false
	}
	switch {
	case strings.HasSuffix(path, "/performance"),
		strings.HasSuffix(path, "/security/sandbox-config"),
		strings.HasSuffix(path, "/tools"): // /agents/{id}/tools
		return true
	case strings.Contains(path, "/providers/"): // PUT /providers/{id}
		return true
	}
	return false
}

// testCSRFToken is the fixed value used by non-browser test clients that
// just need to satisfy the CSRF double-submit compare (issue #97). The
// middleware only verifies that cookie == header, not that either matches
// a server-side secret — a server-issued cookie prevents cross-origin
// forgery because attackers cannot read it, not because the server
// remembers it. Same-origin test callers can therefore pick any value,
// provided they send it on both sides.
const testCSRFToken = "test-csrf-any-value"

// withCSRF attaches the test CSRF cookie and header to a state-changing
// request so it passes the CSRF middleware. Pure convenience over the
// three-line "AddCookie + Header.Set + ..." idiom.
func withCSRF(req *http.Request) *http.Request {
	req.AddCookie(&http.Cookie{Name: "__Host-csrf", Value: testCSRFToken})
	req.Header.Set("X-Csrf-Token", testCSRFToken)
	return req
}
