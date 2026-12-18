// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// /api/v1/auth/validate limiter counts by outcome (#1604, CA shape 2026-12-10).
//
// The limiter on /auth/validate (validateLimiter, 30 per minute per IP) must
// count ONLY failed checks — a 401 / invalid token — and never a successful
// validation. Every wrong guess still counts, so guessing tokens is still
// stopped at 30 per minute per IP.
//
// These tests drive the REAL route registration (registerAdditionalEndpoints)
// so the composition of withAuth and the limiter is what is under test, not a
// test-only copy of it.

package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

const validateOutcomeGoodToken = "validate-outcome-good-token-1604"

// newValidateOutcomeMux builds the real route table with exactly one valid
// bearer token (the legacy OMNIPUS_BEARER_TOKEN path: no accounts, no CLI
// token, no dev-mode bypass), and clears ip's bucket in the shared
// validateLimiter so the test starts from an empty window.
func newValidateOutcomeMux(t *testing.T, ip string) *http.ServeMux {
	t.Helper()
	withEdition(t, config.EditionCore)
	api := newAuthModeTestAPI(t)
	t.Setenv("OMNIPUS_BEARER_TOKEN", validateOutcomeGoodToken)

	require.Equal(t, 30, validateLimiter.limit, "the /auth/validate ceiling stays 30 per window")
	require.Equal(t, time.Minute, validateLimiter.window, "the /auth/validate window stays one minute")
	clearValidateBucket(ip)
	t.Cleanup(func() { clearValidateBucket(ip) })

	return authModeRealMux(t, api)
}

func clearValidateBucket(ip string) {
	validateLimiter.mu.Lock()
	defer validateLimiter.mu.Unlock()
	delete(validateLimiter.windows, ip)
}

// validateOnce sends one GET /api/v1/auth/validate from ip with the given
// token and returns the status code.
func validateOnce(t *testing.T, mux *http.ServeMux, ip, token string) int {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/auth/validate", nil)
	r.RemoteAddr = ip + ":40000"
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w.Code
}

// Given 31 successful validations from one IP inside one minute,
// Then every one of them answers 200 — a success is never counted.
func TestValidateLimiter_SuccessfulChecksAreNotCounted(t *testing.T) {
	const ip = "203.0.113.41"
	mux := newValidateOutcomeMux(t, ip)

	for i := 1; i <= 31; i++ {
		require.Equalf(t, http.StatusOK, validateOnce(t, mux, ip, validateOutcomeGoodToken),
			"successful validation %d/31 must pass; successes must not use the 30/min budget", i)
	}
}

// Given 30 failed validations from one IP inside one minute (each a 401),
// Then the 31st failed one is refused with 429 — every wrong guess counts.
func TestValidateLimiter_ThirtyFirstFailedCheckIsRefused(t *testing.T) {
	const ip = "203.0.113.42"
	mux := newValidateOutcomeMux(t, ip)

	for i := 1; i <= 30; i++ {
		require.Equalf(t, http.StatusUnauthorized, validateOnce(t, mux, ip, fmt.Sprintf("wrong-guess-%d", i)),
			"failed validation %d/30 must answer 401", i)
	}
	require.Equal(t, http.StatusTooManyRequests, validateOnce(t, mux, ip, "wrong-guess-31"),
		"the 31st failed validation in the minute must be refused with 429")
}

// Given a mix of successes and failures from one IP inside one minute,
// Then only the failures count: 40 successes interleaved with 29 failures all
// pass, the 30th failure still answers 401, and the 31st failure gets 429.
// Once the IP is over its failure budget, a valid token is refused with 429
// too — answering 200 there would tell a guesser which token is right.
func TestValidateLimiter_MixCountsOnlyFailures(t *testing.T) {
	const ip = "203.0.113.43"
	mux := newValidateOutcomeMux(t, ip)

	failures := 0
	for i := 1; i <= 40; i++ {
		require.Equalf(t, http.StatusOK, validateOnce(t, mux, ip, validateOutcomeGoodToken),
			"success %d must pass after %d failures", i, failures)
		if failures < 29 {
			failures++
			require.Equalf(t, http.StatusUnauthorized, validateOnce(t, mux, ip, fmt.Sprintf("mix-wrong-%d", failures)),
				"failure %d must answer 401, not 429: successes in between must not count", failures)
		}
	}
	require.Equal(t, 29, failures)

	require.Equal(t, http.StatusUnauthorized, validateOnce(t, mux, ip, "mix-wrong-30"),
		"the 30th failure is still inside the budget and answers 401")
	require.Equal(t, http.StatusTooManyRequests, validateOnce(t, mux, ip, "mix-wrong-31"),
		"the 31st failure in the minute must be refused with 429")
	require.Equal(t, http.StatusTooManyRequests, validateOnce(t, mux, ip, validateOutcomeGoodToken),
		"over the failure budget, a valid token is refused too (no token oracle)")
}

// Given 40 CORS preflight requests from one IP, Then none is refused and none
// uses the failure budget: a preflight is not a token check.
func TestValidateLimiter_PreflightIsNotCounted(t *testing.T) {
	const ip = "203.0.113.44"
	mux := newValidateOutcomeMux(t, ip)

	for i := 1; i <= 40; i++ {
		r := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/validate", nil)
		r.RemoteAddr = ip + ":40000"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		require.Equalf(t, http.StatusNoContent, w.Code, "preflight %d must answer 204", i)
	}
	for i := 1; i <= 30; i++ {
		require.Equalf(t, http.StatusUnauthorized, validateOnce(t, mux, ip, fmt.Sprintf("after-preflight-%d", i)),
			"failure %d after preflights must answer 401: preflights must not use the budget", i)
	}
}
