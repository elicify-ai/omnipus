// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_bypass_lazy_test.go — tests for #1096: the cost of the
// browser sign-in lookup under gateway.dev_mode_bypass. The requirement:
// only preview links and the sign-in list need the sign-in; every other
// request pays nothing — the lookup is lazy (once, on first use, only when
// preview minting or the caller's sign-in reads it).
//
//	TestBrowserSessions_BypassOrdinaryRequestPaysNoCompare — T1:
//	developer mode, a LIVE sign-in cookie, an ordinary authenticated GET
//	(/api/v1/config — not the preview mint, not the sign-in list): ZERO
//	bcrypt compares, and the answer is still 200.
//	TestBrowserSessions_BypassMintPaysNoBcryptCompare — T2: the same
//	setup, the preview-mint POST driven through the REAL route (the
//	httptest server's full middleware chain — bypass resolution, CSRF —
//	never a handler call, so a second lookup hidden in a context re-wrap
//	is counted): ZERO bcrypt compares, and the minted grant is keyed to
//	that sign-in — the link serves before the sign-in ends and is refused
//	after it (the same checks the bypass matrix makes in
//	browser_sessions_bypass_mint_test.go).
//
// The count uses pkg/config's own seam (SetCompareHashAndPasswordForTest)
// wrapped around the real compare and restored with t.Cleanup. The swap is
// not safe concurrently with other tests — no t.Parallel here.
package gateway

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
)

// TestBrowserSessions_BypassOrdinaryRequestPaysNoCompare — T1: an ordinary
// authenticated request under developer mode pays no hash compare.
func TestBrowserSessions_BypassOrdinaryRequestPaysNoCompare(t *testing.T) {
	home := t.TempDir()
	laneCBypassMintFixture(t, home)
	// One LIVE browser sign-in seeded into browser_sessions.json; its cookie
	// rides every request below (the bypass matrix's fixture).
	_, entry := laneCSeedStoreUser(t, home, laneCUsername)

	_, srv := laneCBypassMintGateway(t, home)
	b := laneCBrowserFromEntry(t, srv, entry)

	compares := 0
	restore := config.SetCompareHashAndPasswordForTest(func(hashed, pw []byte) error {
		compares++
		return bcrypt.CompareHashAndPassword(hashed, pw)
	})
	t.Cleanup(restore)

	// An ordinary authenticated GET: /api/v1/config — not the preview mint,
	// not the sign-in list. It must answer 200 AND pay zero compares.
	res := b.do(http.MethodGet, "/api/v1/config", nil, false)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusOK,
		"the ordinary authenticated request must still answer 200 under dev bypass "+
			"(paying nothing must not cost the answer)")
	require.EqualValues(t, 0, compares,
		"an ordinary request with a cookie must pay ZERO bcrypt compares under dev bypass "+
			"(only preview links and the sign-in list need the sign-in); counted %d", compares)
}

// TestBrowserSessions_BypassMintPaysNoBcryptCompare — T2: the mint pays
// zero bcrypt compares and its grant is keyed to the sign-in.
func TestBrowserSessions_BypassMintPaysNoBcryptCompare(t *testing.T) {
	home := t.TempDir()
	laneCBypassMintFixture(t, home)
	_, entry := laneCSeedStoreUser(t, home, laneCUsername)

	api, srv := laneCBypassMintGateway(t, home)
	b := laneCBrowserFromEntry(t, srv, entry)

	compares := 0
	restore := config.SetCompareHashAndPasswordForTest(func(hashed, pw []byte) error {
		compares++
		return bcrypt.CompareHashAndPassword(hashed, pw)
	})
	t.Cleanup(restore)

	wrongEntry := entry
	wrongEntry.Secret = laneCWrongSecret(entry.Secret)
	wrong := laneCBrowserFromEntry(t, srv, wrongEntry)
	refused := wrong.do(http.MethodPost, "/api/v1/library/preview-token", laneCBypassMintBodyWire(), true)
	defer refused.Body.Close()
	laneCRequireStatus(t, refused, http.StatusUnauthorized, "a correct id with a wrong secret must not mint a preview token")
	require.NotContains(t, laneCDecode(t, refused), "token", "a wrong secret grants no preview token")
	require.EqualValues(t, 0, compares, "a wrong browser secret must be refused without bcrypt")

	// The mint through the REAL route: the full middleware chain resolves the
	// bypass identity and the CSRF pair; the count therefore sees every
	// lookup the request performs, wherever it hides.
	res := b.do(http.MethodPost, "/api/v1/library/preview-token", laneCBypassMintBodyWire(), true)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusCreated,
		"a LIVE browser sign-in's cookie must mint a preview token under dev_mode_bypass (FR-092)")
	minted := laneCDecode(t, res)
	mintedURL, _ := minted["url"].(string)
	require.NotEmpty(t, mintedURL, "the 201 mint must return the preview url (the mint's response shape)")
	require.EqualValues(t, 0, compares,
		"the mint request must perform zero bcrypt comparisons; counted %d", compares)

	// The grant is keyed to that sign-in (FR-092): the link serves before the
	// end and is refused after it. These are the bypass matrix's own checks,
	// re-run here so the cost claim and the keying claim travel together.
	resServed := laneCBypassMintGetURL(t, srv, mintedURL)
	defer resServed.Body.Close()
	laneCRequireStatus(t, resServed, http.StatusOK,
		"the minted preview URL must serve the granted bytes while the sign-in is live (FR-092 positive control)")
	require.Contains(t, laneCReadBody(t, resServed), laneCBypassMintBody,
		"the served body must carry the granted document bytes")

	store := api.signInStore()
	require.NotNil(t, store, "the sign-in store must be live after registration")
	var endErr error
	require.NoError(t, store.Do("sign-out", "logout", func(tx *browsersession.Tx) error {
		_, endErr = tx.End(laneCUsername, []string{entry.ID}, browsersession.CauseSignOut)
		return nil
	}), "the fixture end must persist through the store")
	require.NoError(t, endErr, "ending the fixture sign-in must succeed")

	resRevoked := laneCBypassMintGetURL(t, srv, mintedURL)
	defer resRevoked.Body.Close()
	laneCRequireStatus(t, resRevoked, http.StatusNotFound,
		"the minted preview URL must answer the unknown-token refusal after the sign-in ends (spec :527)")
	require.NotContains(t, laneCReadBody(t, resRevoked), laneCBypassMintBody,
		"the refusal must not carry the granted document bytes")
}
