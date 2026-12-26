// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_login_removal_realrows_2229_test.go — issue #2229 follow-up: the
// removal rows plant the kind of token row a REAL pre-update install holds.
// The release sign-in wrote rows WITH an id (rest_auth.go appendUserToken on
// the release code: token "omnipus_<8hex>_<64hex>", entry {id, hash,
// created_at} whose hash is bcrypt over the secret body only —
// config.TokenSecret). The earlier removal rows each planted a single legacy
// row with an empty id, so a removal that reached only no-id rows (or only
// the first row) would have passed while real old tokens kept working. This
// row plants TWO id-shaped release rows and one legacy row for the signing-in
// user, plus one id-shaped row for a second user as the scoping control.
//
// Oracles come from issue #2229 and its follow-up answer (the sign-in with
// the password removes the user's whole tokens list; token_hash and the CLI
// token stay), never from the current handler output. Harness mechanics
// follow rest_login_removal_2229_test.go: planted rows made live through the
// production-shaped /reload path.
package gateway

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// releaseShapeToken2229RR builds a bearer token in the RELEASE sign-in shape —
// "omnipus_<8hex>_<64hex>": 4 random id bytes, 32 random secret bytes, exactly
// the release generateUserToken — and its row hash: bcrypt over
// config.TokenSecret(raw), the secret body only (SEC-1), at bcrypt.MinCost for
// fixture speed (verification accepts any cost; the planted rows in the other
// #2229 files use the same cost). Returns the raw token, its embedded id and
// the row hash.
func releaseShapeToken2229RR(t *testing.T) (raw, id, hash string) {
	t.Helper()
	idBytes := make([]byte, 4)
	_, err := rand.Read(idBytes)
	require.NoError(t, err)
	body := make([]byte, 32)
	_, err = rand.Read(body)
	require.NoError(t, err)
	raw = "omnipus_" + hex.EncodeToString(idBytes) + "_" + hex.EncodeToString(body)
	id = config.TokenIDFromRaw(raw)
	require.NotEmpty(t, id, "fixture: the built token must carry an embedded id (the release shape)")
	h, err := bcrypt.GenerateFromPassword([]byte(config.TokenSecret(raw)), bcrypt.MinCost)
	require.NoError(t, err)
	return raw, id, string(h)
}

// appendTokenRow2229RR appends one token row {id, hash, created_at} to
// <username>'s tokens in config.json on disk. A non-empty id plants the
// RELEASE sign-in row shape; an empty id plants the legacy no-id shape.
func appendTokenRow2229RR(t *testing.T, gw *testutil.TestGateway, username, id, hash, createdAt string) {
	t.Helper()
	m := readConfigJSON2229F2(t, gw)
	gwRaw, haveGateway := m["gateway"]
	require.True(t, haveGateway, "config.json must carry a gateway section to plant a token row into")
	gwMap, ok := gwRaw.(map[string]any)
	require.True(t, ok, "config.json gateway must decode as an object to plant a token row into")
	usersRaw, haveUsers := gwMap["users"]
	require.True(t, haveUsers, "config.json gateway.users must exist to plant a token row into")
	users, ok := usersRaw.([]any)
	require.True(t, ok, "config.json gateway.users must decode as an array to plant a token row into")
	planted := false
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := um["username"].(string); name == username {
			toks, _ := um["tokens"].([]any)
			um["tokens"] = append(toks, map[string]any{
				"id":         id,
				"hash":       hash,
				"created_at": createdAt,
			})
			planted = true
			break
		}
	}
	require.True(t, planted, "user %q must exist in config.json to plant a token row", username)
	writeConfigJSON2229F2(t, gw, m)
}

// plantBearerUserWithReleaseRow2229RR appends a bearer-only second user whose
// token set holds exactly ONE id-shaped release row — the account shape
// plantUserRow2229F2 uses (no password hash: the account authenticates by
// bearer and never signs in), with the row a release-era install would hold.
func plantBearerUserWithReleaseRow2229RR(t *testing.T, gw *testutil.TestGateway, username, id, hash string) {
	t.Helper()
	m := readConfigJSON2229F2(t, gw)
	gwRaw, haveGateway := m["gateway"]
	require.True(t, haveGateway, "config.json must carry a gateway section to plant a user row into")
	gwMap, ok := gwRaw.(map[string]any)
	require.True(t, ok, "config.json gateway must decode as an object to plant a user row into")
	users, _ := gwMap["users"].([]any)
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := um["username"].(string); name == username {
			t.Fatalf("user %q must not exist before the plant", username)
		}
	}
	gwMap["users"] = append(users, map[string]any{
		"username": username,
		"tokens": []any{map[string]any{
			"id":         id,
			"hash":       hash,
			"created_at": "2019-06-01T00:00:00Z",
		}},
	})
	writeConfigJSON2229F2(t, gw, m)
}

// plantPasswordUserRow2229RR appends a PASSWORD-backed user with NO token
// rows yet — password_hash = bcrypt(password) at test cost, passed in already
// hashed — the account shape the second-position scoping row needs: unlike
// plantBearerUserWithReleaseRow2229RR's bearer-only row (an account that
// never signs in), this account signs in, which is what fires the removal
// under test on THEIR rows. Release-shape rows are appended afterwards with
// appendTokenRow2229RR.
func plantPasswordUserRow2229RR(t *testing.T, gw *testutil.TestGateway, username, passwordHash string) {
	t.Helper()
	m := readConfigJSON2229F2(t, gw)
	gwRaw, haveGateway := m["gateway"]
	require.True(t, haveGateway, "config.json must carry a gateway section to plant a user row into")
	gwMap, ok := gwRaw.(map[string]any)
	require.True(t, ok, "config.json gateway must decode as an object to plant a user row into")
	users, _ := gwMap["users"].([]any)
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := um["username"].(string); name == username {
			t.Fatalf("user %q must not exist before the plant", username)
		}
	}
	gwMap["users"] = append(users, map[string]any{
		"username":      username,
		"password_hash": passwordHash,
	})
	writeConfigJSON2229F2(t, gw, m)
}

// tokenRowWithIDAndHash2229RR reports whether <username>'s tokens on disk
// contain an entry with exactly <id> AND exactly <hash> — the positive
// control for a planted RELEASE-shape row (hash alone would also match a
// no-id row, which is exactly the state this file exists to distinguish).
func tokenRowWithIDAndHash2229RR(t *testing.T, gw *testutil.TestGateway, username, id, hash string) bool {
	t.Helper()
	m := readConfigJSON2229F2(t, gw)
	gwMap, ok := m["gateway"].(map[string]any)
	if !ok {
		return false
	}
	users, ok := gwMap["users"].([]any)
	if !ok {
		return false
	}
	for _, u := range users {
		um, ok := u.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := um["username"].(string); name != username {
			continue
		}
		toks, _ := um["tokens"].([]any)
		for _, tok := range toks {
			tm, ok := tok.(map[string]any)
			if !ok {
				continue
			}
			tid, _ := tm["id"].(string)
			th, _ := tm["hash"].(string)
			if tid == id && th == hash {
				return true
			}
		}
		return false
	}
	return false
}

// TestLoginRemovesRealShapeTokenRows_2229F2 — the removal must reach the rows
// REAL pre-update installs hold. Two id-shaped release rows plus one legacy
// no-id row are planted for the signing-in user (an install that signed in
// twice on a pre-#2229 release, plus an older legacy row); the release-shape
// row is planted FIRST, so a removal that drops only the first row leaves
// id-shaped rows behind. A second user holds one id-shaped row. Issue #2229
// follow-up: the sign-in with the password removes the user's whole tokens
// list — so after the sign-in all three rows are gone from the saved config
// AND all three raw tokens get 401 on a protected route, while the second
// user's row stays and still authenticates.
func TestLoginRemovesRealShapeTokenRows_2229F2(t *testing.T) {
	gw := start2229F2Gateway(t)
	onboardAdmin2229(t, gw)

	// Row A: release shape (with id), planted FIRST.
	rawA, idA, hashA := releaseShapeToken2229RR(t)
	appendTokenRow2229RR(t, gw, "admin", idA, hashA, "2019-01-01T00:00:00Z")
	// Row B: release shape (with id).
	rawB, idB, hashB := releaseShapeToken2229RR(t)
	appendTokenRow2229RR(t, gw, "admin", idB, hashB, "2019-03-01T00:00:00Z")
	// Row C: legacy no-id shape (the shape the earlier removal rows planted).
	rawC, hashC := legacyRawToken2229(t)
	appendTokenRow2229RR(t, gw, "admin", "", hashC, "2019-06-01T00:00:00Z")
	// Control user: one id-shaped release row.
	rawS, idS, hashS := releaseShapeToken2229RR(t)
	plantBearerUserWithReleaseRow2229RR(t, gw, "seconduser", idS, hashS)
	reloadAfterPlant2229F2(t, gw, rawA, rawB, rawC, rawS)

	// Positive controls, BEFORE any sign-in: each planted row is on disk with
	// its exact id+hash...
	require.True(t, tokenRowWithIDAndHash2229RR(t, gw, "admin", idA, hashA),
		"positive control: planted release-shape row A (with id) must be on disk before the sign-in")
	require.True(t, tokenRowWithIDAndHash2229RR(t, gw, "admin", idB, hashB),
		"positive control: planted release-shape row B (with id) must be on disk before the sign-in")
	require.True(t, tokenRowWithHash2229(t, gw, "admin", hashC),
		"positive control: planted legacy row C (no id) must be on disk before the sign-in")
	require.True(t, tokenRowWithIDAndHash2229RR(t, gw, "seconduser", idS, hashS),
		"positive control: the second user's release-shape row (with id) must be on disk before the sign-in")

	// ...and each raw token authenticates on the protected route.
	for _, tc := range []struct{ name, raw string }{
		{"release-shape row A", rawA},
		{"release-shape row B", rawB},
		{"legacy row C", rawC},
		{"the second user's release-shape row", rawS},
	} {
		resp := bearerAgentsGet2229F2(t, gw, tc.raw)
		defer resp.Body.Close() // lint bodyclose: idempotent; the helper also closes via t.Cleanup
		require.Equal(t, http.StatusOK, resp.StatusCode,
			"positive control: %s must authenticate before any sign-in", tc.name)
	}
	unauth := unauthenticatedAgentsGet2229(t, gw)
	defer unauth.Body.Close() // lint bodyclose: idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusUnauthorized, unauth.StatusCode,
		"issue #2229 setup: the protected route must refuse an unauthenticated request (auth enforced)")

	// THE SIGN-IN UNDER TEST: the browser sign-in with the correct password.
	loginAdmin2229(t, gw)

	// ORACLE 1 — issue #2229 follow-up: the sign-in removes the user's whole
	// tokens list. No planted row may survive — the empty set also fails a
	// partial removal.
	remaining := tokenRowHashes2229(t, gw, "admin")
	require.Empty(t, remaining,
		"issue #2229: the sign-in with the password must remove ALL of the user's token rows — "+
			"including rows in the release shape (with an id); rows still on disk: %v", remaining)

	// ORACLE 2 — the removal is real: every removed row's raw token gets 401
	// on the protected route.
	for _, tc := range []struct{ name, raw string }{
		{"release-shape row A", rawA},
		{"release-shape row B", rawB},
		{"legacy row C", rawC},
	} {
		resp := bearerAgentsGet2229F2(t, gw, tc.raw)
		defer resp.Body.Close() // lint bodyclose: idempotent; the helper also closes via t.Cleanup
		require.Equal(t, http.StatusUnauthorized, resp.StatusCode,
			"issue #2229: %s must get 401 once the sign-in removed its row", tc.name)
	}

	// SCOPING CONTROL — the removal is scoped to the signing-in user: the
	// second user's release-shape row stays on disk and still authenticates.
	require.True(t, tokenRowWithIDAndHash2229RR(t, gw, "seconduser", idS, hashS),
		"issue #2229: the sign-in must remove only the signing-in user's token rows — "+
			"the second user's release-shape row (with an id) must stay on disk")
	after := bearerAgentsGet2229F2(t, gw, rawS)
	defer after.Body.Close() // lint bodyclose: idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusOK, after.StatusCode,
		"issue #2229: the second user's release-shape token must still authenticate after another user's sign-in")
}

// TestLoginRemovesOnlySecondPositionSignersReleaseRows_2229RR — the scoping
// row for the rows real pre-update installs hold: the signing-in account is
// a real password-backed account in SECOND position of gateway.users holding
// two release-shape rows (both with ids), while the FIRST account also holds
// one release-shape row. The second-position account signs in with its
// password — only ITS rows are removed (gone from disk, both raw tokens 401);
// the first account's release-shape row stays on disk and still
// authenticates. Fails on a removal that targets the FIRST account instead
// of the signing-in one — the row above signs in as the first position, so
// it cannot see that break.
func TestLoginRemovesOnlySecondPositionSignersReleaseRows_2229RR(t *testing.T) {
	gw := start2229F2Gateway(t)
	onboardAdmin2229(t, gw)

	// FIRST account (admin, position 0): one release-shape row that must
	// survive the other account's sign-in.
	firstRaw, firstID, firstHash := releaseShapeToken2229RR(t)
	appendTokenRow2229RR(t, gw, "admin", firstID, firstHash, "2019-01-01T00:00:00Z")
	// SECOND position: the password-backed signing-in account with TWO
	// release-shape rows (both with ids).
	pwHash, err := bcrypt.GenerateFromPassword([]byte("second-pass-123"), bcrypt.MinCost)
	require.NoError(t, err)
	plantPasswordUserRow2229RR(t, gw, "secondsigner", string(pwHash))
	sRaw1, sID1, sHash1 := releaseShapeToken2229RR(t)
	appendTokenRow2229RR(t, gw, "secondsigner", sID1, sHash1, "2019-02-01T00:00:00Z")
	sRaw2, sID2, sHash2 := releaseShapeToken2229RR(t)
	appendTokenRow2229RR(t, gw, "secondsigner", sID2, sHash2, "2019-04-01T00:00:00Z")
	reloadAfterPlant2229F2(t, gw, firstRaw, sRaw1, sRaw2)

	// Positive controls: all three rows on disk with their exact id+hash, all
	// three raws authenticate, the protected route refuses an unauthenticated
	// request.
	require.True(t, tokenRowWithIDAndHash2229RR(t, gw, "admin", firstID, firstHash),
		"positive control: the first account's release-shape row must be on disk before any sign-in")
	require.True(t, tokenRowWithIDAndHash2229RR(t, gw, "secondsigner", sID1, sHash1),
		"positive control: the second-position account's first release-shape row must be on disk before any sign-in")
	require.True(t, tokenRowWithIDAndHash2229RR(t, gw, "secondsigner", sID2, sHash2),
		"positive control: the second-position account's second release-shape row must be on disk before any sign-in")
	for _, tc := range []struct{ name, raw string }{
		{"the first account's release-shape token", firstRaw},
		{"the second-position account's first release-shape token", sRaw1},
		{"the second-position account's second release-shape token", sRaw2},
	} {
		resp := bearerAgentsGet2229F2(t, gw, tc.raw)
		defer resp.Body.Close() // lint bodyclose: idempotent; the helper also closes via t.Cleanup
		require.Equal(t, http.StatusOK, resp.StatusCode,
			"positive control: %s must authenticate before any sign-in", tc.name)
	}
	unauth := unauthenticatedAgentsGet2229(t, gw)
	defer unauth.Body.Close() // lint bodyclose: idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusUnauthorized, unauth.StatusCode,
		"issue #2229 setup: the protected route must refuse an unauthenticated request (auth enforced)")

	// THE SIGN-IN UNDER TEST: the SECOND-position account signs in.
	loginUser2229F2(t, gw, "secondsigner", "second-pass-123")

	// ORACLE: the signing-in account's rows are removed...
	require.Empty(t, tokenRowHashes2229(t, gw, "secondsigner"),
		"issue #2229: the sign-in must remove the SIGNING-IN account's token rows — "+
			"both release-shape rows of the second-position account must be gone after its own sign-in; "+
			"rows still on disk: %v", tokenRowHashes2229(t, gw, "secondsigner"))
	require.False(t, tokenRowWithIDAndHash2229RR(t, gw, "secondsigner", sID1, sHash1),
		"issue #2229: the second-position account's first release-shape row must be gone after its own sign-in")
	require.False(t, tokenRowWithIDAndHash2229RR(t, gw, "secondsigner", sID2, sHash2),
		"issue #2229: the second-position account's second release-shape row must be gone after its own sign-in")
	for _, tc := range []struct{ name, raw string }{
		{"the second-position account's first release-shape token", sRaw1},
		{"the second-position account's second release-shape token", sRaw2},
	} {
		resp := bearerAgentsGet2229F2(t, gw, tc.raw)
		defer resp.Body.Close() // lint bodyclose: idempotent; the helper also closes via t.Cleanup
		require.Equal(t, http.StatusUnauthorized, resp.StatusCode,
			"issue #2229: %s must get 401 once its own sign-in removed its row", tc.name)
	}

	// SCOPING CONTROL: ...and ONLY the signing-in account's rows — the first
	// account's release-shape row stays on disk and still works.
	require.True(t, tokenRowWithIDAndHash2229RR(t, gw, "admin", firstID, firstHash),
		"issue #2229: a sign-in must remove only the signing-in account's token rows — "+
			"the first account's release-shape row (with an id) must stay on disk")
	firstAfter := bearerAgentsGet2229F2(t, gw, firstRaw)
	defer firstAfter.Body.Close() // lint bodyclose: idempotent; the helper also closes via t.Cleanup
	require.Equal(t, http.StatusOK, firstAfter.StatusCode,
		"issue #2229: the first account's release-shape token must still authenticate after another account's sign-in")
}
