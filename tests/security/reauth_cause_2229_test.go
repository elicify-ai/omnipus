package security_test

// File purpose: diagnostic for issue #2229 (CA 16:43Z). After the security
// tests moved from the onboarding answer's bearer to the session cookie,
// TestCredentialLeakage got 401 "password is incorrect" from POST
// /api/v1/auth/reauth. This test separates the two possible causes and logs
// one "diag2229" line per step, so the job log shows which one it is:
//
//   - login_status: POST /api/v1/auth/login with the onboarded password.
//     200 = the stored password matches (not a product fault in onboarding's
//     password storage); 401 = onboarding stored something else.
//   - The steps after it show whether the harness's dev_mode_bypass answers
//     the cookie request as the bypass user (a test-setup cause).
//
// It is a diagnostic: it asserts only what it needs to proceed and logs the
// statuses it is meant to show.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
)

func TestReauthCause2229_LoginAndBypass(t *testing.T) {
	gw := testutil.StartTestGateway(t, testutil.WithCLIToken())
	const password = "securepass123"

	onboardBody, err := json.Marshal(map[string]any{
		"provider": map[string]any{
			"auth_method": "api_key",
			"id":          "openai",
			"api_key":     "sk-test-diag2229-" + randSuffix(),
			"model":       "gpt-4o",
			"endpoint":    startFakeProviderUpstream(t),
		},
		"admin": map[string]any{"username": "diagadmin", "password": password},
	})
	require.NoError(t, err)
	req, err := gw.NewRequest(http.MethodPost, "/api/v1/onboarding/complete", bytes.NewReader(onboardBody))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := gw.Do(req)
	require.NoError(t, err)
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode, "onboarding must succeed (body=%s)", string(raw))
	t.Logf("diag2229 onboarding_status=%d", resp.StatusCode)

	// Step 1: sign in with the same password, right after onboarding.
	loginReq, err := gw.NewRequest(http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(`{"username":"diagadmin","password":"`+password+`"}`))
	require.NoError(t, err)
	loginReq.Header.Set("Content-Type", "application/json")
	loginResp, err := gw.Do(loginReq)
	require.NoError(t, err)
	loginRaw, _ := io.ReadAll(loginResp.Body)
	_ = loginResp.Body.Close()
	t.Logf("diag2229 login_status=%d (200 = stored password matches; 401 = product fault)", loginResp.StatusCode)
	if loginResp.StatusCode != http.StatusOK {
		t.Logf("diag2229 login_body=%s", string(loginRaw))
		return
	}
	person := personFromAnswer(t, loginResp)

	// Step 2: the same cookie on a RequireNotBypass route, bypass still on.
	probe := func(label string) {
		r, perr := http.NewRequest(http.MethodGet, gw.URL+"/api/v1/security/rate-limits", nil)
		require.NoError(t, perr)
		r.Header.Set("Origin", gw.URL)
		person.attachSession(r)
		pr, perr := gw.HTTPClient.Do(r)
		require.NoError(t, perr)
		_ = pr.Body.Close()
		t.Logf("diag2229 %s_rate_limits_status=%d (503 = answered as the dev-mode bypass user; 200 = answered as the person)", label, pr.StatusCode)
	}
	reauth := func(label string) {
		r, perr := http.NewRequest(http.MethodPost, gw.URL+"/api/v1/auth/reauth",
			strings.NewReader(`{"password":"`+password+`"}`))
		require.NoError(t, perr)
		r.Header.Set("Origin", gw.URL)
		r.Header.Set("Content-Type", "application/json")
		person.attach(r)
		rr, perr := gw.HTTPClient.Do(r)
		require.NoError(t, perr)
		body, _ := io.ReadAll(rr.Body)
		_ = rr.Body.Close()
		// The 200 body carries a consent token: log the body only on refusal.
		if rr.StatusCode == http.StatusOK {
			t.Logf("diag2229 %s_reauth_status=%d", label, rr.StatusCode)
		} else {
			t.Logf("diag2229 %s_reauth_status=%d body=%s", label, rr.StatusCode, strings.TrimSpace(string(body)))
		}
	}
	probe("bypass_on")
	reauth("bypass_on")

	// Step 3: bypass off (config.json + CLI-bearer /reload), then the same calls.
	endDevModeBypass(t, gw, person)
	probe("bypass_off")
	reauth("bypass_off")
}
