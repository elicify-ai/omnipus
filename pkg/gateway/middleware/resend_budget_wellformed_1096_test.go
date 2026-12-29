// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// resend_budget_wellformed_1096_test.go — FR-086's verification budget, the
// well-formed half (R5 audit finding 2; CA addendum 21 Dec 22:38Z). The kept
// row in planted_cookie_resend_test.go pins the budget with a MALFORMED value
// the store's id-shape prefilter may refuse before any compare, so its
// LessOrEqual(1) cannot prove the dedup. This row repeats one WELL-FORMED
// "<id>.<wrong-secret>" value (FR-077: the id is only a lookup key and the
// secret is the proof) fifty times and asserts exactly one comparison —
// the dedup, not the prefilter, is what bounds the work. The old row keeps
// its own form; only this row asserts Equal(1).
package middleware

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlantedCookieResend_WellFormedDuplicateComparedOnce(t *testing.T) {
	store, n := newCountedResendStore(t)
	cookie, _ := mintResendSignIn(t, store, "alice")

	// A well-formed cookie value with a WRONG secret: the id passes the
	// store's id-shape prefilter (it is the minted entry's real id), so the
	// value reaches the comparison; the secret is not the minted one, so the
	// comparison fails (FR-077: the secret is the proof).
	id, secret, found := strings.Cut(cookie, ".")
	require.True(t, found, "fixture precondition: the minted cookie is <id>.<secret>")
	require.NotEmpty(t, id, "fixture precondition: the minted cookie carries an id")
	changed := "A" + secret[1:]
	if secret[0] == 'A' {
		changed = "B" + secret[1:]
	}
	wrong := id + "." + changed

	n.Store(0)
	resp := guardResponse(t, store, strings.TrimSuffix(strings.Repeat("omnipus-session="+wrong+"; ", 50), "; "))

	require.Equal(t, int64(1), n.Load(),
		"50 copies of one well-formed value cost exactly one comparison, not 50 — the dedup bounds the work (FR-086)")
	require.Empty(t, resentSessionCookies(t, resp),
		"the repeated value carries a wrong secret: nothing authenticates, nothing is re-sent (FR-086)")
}
