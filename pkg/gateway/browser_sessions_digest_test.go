package gateway

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// Browser-cookie verification uses a digest, not a password-strength hash.
// Passwords retain bcrypt; ending and expiry retain immediate refusal.
func TestBrowserSessions_CookieUsesDigestWithoutBcrypt(t *testing.T) {
	srv := laneCStartGateway(t, t.TempDir())
	browser := laneCLogin(t, srv)
	id, secret, ok := strings.Cut(browser.session, ".")
	require.True(t, ok, "a sign-in cookie has an id and a secret")
	require.Len(t, secret, 43, "the random browser secret is 43 base64url characters")
	changed := "A" + secret[1:]
	if secret[0] == 'A' {
		changed = "B" + secret[1:]
	}

	for _, tc := range []struct {
		name   string
		cookie string
		status int
	}{
		{"right_secret", browser.session, http.StatusOK},
		{"wrong_secret_same_id", id + "." + changed, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var comparisons atomic.Int64
			restore := config.SetCompareHashAndPasswordForTest(func(hash, password []byte) error {
				comparisons.Add(1)
				return bcrypt.CompareHashAndPassword(hash, password)
			})
			t.Cleanup(restore)
			res := laneCRawBrowserGet(t, srv, tc.cookie, "/api/v1/auth/browser-sessions")
			defer res.Body.Close()
			require.Equal(t, tc.status, res.StatusCode, "the secret, not just the id, determines access")
			require.Equal(t, int64(0), comparisons.Load(), "browser-cookie verification must perform zero bcrypt comparisons")
		})
	}
}

func TestBrowserSessions_StoredSecretDigest(t *testing.T) {
	home := t.TempDir()
	srv := laneCStartGateway(t, home)
	browser := laneCLogin(t, srv)
	id, secret, ok := strings.Cut(browser.session, ".")
	require.True(t, ok, "the issued cookie has an id and a secret")
	entries := browserSessionEntriesOnDisk(t, home, laneCUsername)
	require.Len(t, entries, 1, "one sign-in stores exactly one entry")
	require.Equal(t, id, entries[0]["id"], "the entry is addressed by the cookie id")
	digest := sha256.Sum256([]byte(secret))
	stored, ok := entries[0]["hash"].(string)
	require.True(t, ok, "the stored digest is a hex string")
	assert.Equal(t, hex.EncodeToString(digest[:]), stored, "the stored hash must equal SHA-256 of the secret part only")
	assert.Len(t, stored, 64, "a SHA-256 digest has exactly 64 hex characters")
	raw, err := os.ReadFile(filepath.Join(home, laneCSessionsFile))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), secret, "the random secret must never be stored")
	assert.NotContains(t, string(raw), browser.session, "the usable cookie must never be stored")
}

func TestBrowserSessions_BcryptStoreRequiresNewSignIn(t *testing.T) {
	home := t.TempDir()
	secret := strings.Repeat("o", 43)
	oldHash, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.MinCost)
	require.NoError(t, err)
	old := laneCSignInEntry{
		ID: "oldsignin0000001", Hash: string(oldHash), Secret: secret,
		IssuedAt: time.Now().UTC().Add(-time.Hour), Label: "Chrome on macOS", DeviceKind: "desktop",
	}
	// Keep this old-format fixture independent of the current-format mint helper.
	laneCWriteSessionsFile(t, home, laneCUsername, []laneCSignInEntry{old})
	capture := laneCCaptureLogs(t)
	api, srv := laneCStartGatewayWithTokensAPI(t, home, 0)
	for range 2 {
		res := laneCRawBrowserGet(t, srv, laneCCookieValue(old), "/api/v1/auth/browser-sessions")
		assert.Equal(t, http.StatusUnauthorized, res.StatusCode, "an old bcrypt browser cookie must be refused")
		res.Body.Close()
	}
	assert.Empty(t, api.signInStore().LiveFor(laneCUsername), "an old-format file must load as an empty set")
	assert.Nil(t, api.signInStore().Get(old.ID), "no old entry may survive the rejected file")
	records := capture.errorsContaining("every browser must sign in again")
	assert.Len(t, records, 1, "loading the invalid old-format file logs exactly once, not once per request")
	for _, record := range records {
		assert.Equal(t, map[string]string{
			"path": filepath.Join(home, laneCSessionsFile), "error_kind": "invalid_shape",
		}, record.attrs, "the error identifies only the file and error kind")
	}

	fresh := laneCLogin(t, srv)
	res := laneCRawBrowserGet(t, srv, fresh.session, "/api/v1/auth/browser-sessions")
	defer res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode, "a new sign-in must work after rejecting the old file")
	freshID, freshSecret, ok := strings.Cut(fresh.session, ".")
	require.True(t, ok)
	assert.Equal(t, []string{freshID}, laneCSessionIDs(t, home, laneCUsername), "the next write stores only the fresh sign-in")
	oldAgain := laneCRawBrowserGet(t, srv, laneCCookieValue(old), "/api/v1/auth/browser-sessions")
	defer oldAgain.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, oldAgain.StatusCode, "a fresh sign-in must never revive the old cookie")
	assert.Len(t, capture.errorsContaining("every browser must sign in again"), 1, "fresh sign-in and later requests do not repeat the load error")
	for _, value := range []string{secret, string(oldHash), laneCCookieValue(old), freshSecret, fresh.session} {
		assert.NotContains(t, capture.renderAll(), value, "logs must contain no stored hash or usable secret")
	}
}

func TestBrowserSessions_DamagedStoredDigestRefusesCookie(t *testing.T) {
	// C-1 Storage and FR-100: invalid hash shape invalidates the whole file.
	// FR-077: even a well-formed digest does not authorize a nonmatching or empty secret.
	const hexDigestLength = 2 * sha256.Size
	secret := strings.Repeat("A", 43) // unpadded base64url encoding of 32 bytes
	digest := sha256.Sum256([]byte(secret))
	validHash := hex.EncodeToString(digest[:])
	for _, tc := range []struct {
		name, hash  string
		invalidFile bool
	}{
		{"empty", "", true},
		{"one_hex_character_short", validHash[:hexDigestLength-1], true},
		{"one_byte_longer", validHash + "0", true},
		{"right_length_not_hex", validHash[:hexDigestLength-1] + "g", true},
		{"all_zeros", strings.Repeat("0", hexDigestLength), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			issuedAt := time.Now().UTC().Add(-time.Hour)
			target := laneCSignInEntry{
				ID: "damage0000000001", Hash: tc.hash, Secret: secret,
				IssuedAt: issuedAt, Label: "Chrome on macOS", DeviceKind: "desktop",
			}
			// A valid row first catches a loader that keeps the valid prefix of an invalid file.
			valid := laneCMintEntry("valid00000000001", issuedAt, "Firefox on Linux", "desktop")
			laneCWriteSessionsFile(t, home, laneCUsername, []laneCSignInEntry{valid, target})
			api, srv := laneCStartGatewayWithTokensAPI(t, home, 0)

			signinRequireReplayStatus(t, srv, laneCCookieValue(target), http.StatusUnauthorized, "the seeded digest must not authorize this secret")
			signinRequireReplayStatus(t, srv, target.ID+".", http.StatusUnauthorized, "the seeded id must not authorize an empty secret")
			if tc.invalidFile {
				store := api.signInStore()
				require.Empty(t, store.LiveFor(laneCUsername), "an invalid hash makes the whole loaded set empty")
				require.Nil(t, store.Get(target.ID), "the invalid entry must not survive")
				require.Nil(t, store.Get(valid.ID), "the otherwise valid entry must not survive an invalid file")
			}

			fresh := laneCLogin(t, srv)
			signinRequireReplayStatus(t, srv, fresh.session, http.StatusOK, "a fresh sign-in must still work")
		})
	}
}

func TestBrowserSessions_EndRefusesNextRequest(t *testing.T) {
	for _, action := range []string{"sign_out", "end", "sign_out_others", "password_change", "expiry"} {
		t.Run(action, func(t *testing.T) {
			api, srv := laneCStartGatewayWithTokensAPI(t, t.TempDir(), 0)
			issued := time.Now().UTC().Truncate(time.Second)
			clock := signinTestClock(t, api, issued)
			target := laneCLogin(t, srv)
			clock.Store(issued.Add(time.Second).UnixNano())
			other := laneCLogin(t, srv)
			id, _, ok := strings.Cut(target.session, ".")
			require.True(t, ok)
			signinRequireReplayStatus(t, srv, target.session, http.StatusOK, "prime the target's successful authentication")

			switch action {
			case "sign_out":
				res := target.do(http.MethodPost, "/api/v1/auth/logout", nil, true)
				defer res.Body.Close()
				laneCRequireStatus(t, res, http.StatusNoContent, "sign-out must succeed")
			case "end":
				res := other.do(http.MethodDelete, "/api/v1/auth/browser-sessions/"+id, nil, true)
				defer res.Body.Close()
				laneCRequireStatus(t, res, http.StatusNoContent, "End must succeed")
			case "sign_out_others":
				res := other.do(http.MethodPost, "/api/v1/auth/browser-sessions/sign-out-others", nil, true)
				defer res.Body.Close()
				laneCRequireStatus(t, res, http.StatusOK, "Sign out others must succeed")
				require.Equal(t, float64(1), laneCDecode(t, res)["ended"], "only the target browser is ended")
			case "password_change":
				res := other.do(http.MethodPost, "/api/v1/auth/change-password", map[string]any{
					"current_password": laneCPassword, "new_password": "NewPass456!",
				}, true)
				defer res.Body.Close()
				laneCRequireStatus(t, res, http.StatusOK, "password change must succeed")
			case "expiry":
				clock.Store(issued.Add(24*time.Hour - time.Nanosecond).UnixNano())
				signinRequireReplayStatus(t, srv, target.session, http.StatusOK, "one nanosecond before expiry is still valid")
				clock.Store(issued.Add(24 * time.Hour).UnixNano())
			}

			// Replay the saved cookie: a cleared jar cannot prove server revocation.
			// This is the first request after the action or the expiry boundary.
			signinRequireReplayStatus(t, srv, target.session, http.StatusUnauthorized, action+" must refuse the very next request")
			if action == "expiry" {
				clock.Store(issued.Add(24*time.Hour + time.Nanosecond).UnixNano())
				signinRequireReplayStatus(t, srv, target.session, http.StatusUnauthorized, "one nanosecond after expiry remains refused")
			}
			wantOther := http.StatusOK
			if action == "password_change" {
				wantOther = http.StatusUnauthorized
			}
			signinRequireReplayStatus(t, srv, other.session, wantOther, "only a password change ends the other browser too")
		})
	}
}

func TestBrowserSessions_PasswordLoginStillUsesBcrypt(t *testing.T) {
	home := t.TempDir()
	api, srv := laneCStartGatewayWithTokensAPI(t, home, 0)
	initial := loadDiskUsers(t, home)
	require.Len(t, initial, 1)
	initialHash, ok := initial[0]["password_hash"].(string)
	require.True(t, ok)
	_, err := bcrypt.Cost([]byte(initialHash))
	require.NoError(t, err, "the account starts with a known bcrypt password hash")

	wrong := signinPasswordRequest(t, srv, "wrong-password")
	defer wrong.Body.Close()
	require.Equal(t, http.StatusUnauthorized, wrong.StatusCode, "a wrong password against the bcrypt hash is refused")
	require.NotContains(t, parseResponseCookies(wrong), laneCSessionCookie, "a wrong password grants no browser cookie")
	require.Zero(t, api.signInStore().LiveCount(laneCUsername), "a wrong password creates no sign-in")
	browser := laneCLogin(t, srv)
	signinRequireReplayStatus(t, srv, browser.session, http.StatusOK, "the correct bcrypt password grants a usable sign-in")

	const newPassword = "NewPass456!"
	changed := browser.do(http.MethodPost, "/api/v1/auth/change-password", map[string]any{
		"current_password": laneCPassword, "new_password": newPassword,
	}, true)
	defer changed.Body.Close()
	laneCRequireStatus(t, changed, http.StatusOK, "password change must succeed over HTTP")
	users := loadDiskUsers(t, home)
	require.Len(t, users, 1)
	hash, ok := users[0]["password_hash"].(string)
	require.True(t, ok, "the changed password is persisted as an encoded hash")
	cost, err := bcrypt.Cost([]byte(hash))
	require.NoError(t, err, "a changed password must remain a valid bcrypt hash")
	require.GreaterOrEqual(t, cost, bcrypt.DefaultCost, "password hashing must retain the bcrypt cost floor")
	digest := sha256.Sum256([]byte(newPassword))
	require.NotEqual(t, hex.EncodeToString(digest[:]), hash, "the browser-secret fast hash must not be used for passwords")
	require.NoError(t, bcrypt.CompareHashAndPassword([]byte(hash), []byte(newPassword)), "the new password verifies against the stored bcrypt hash")
	require.ErrorIs(t, bcrypt.CompareHashAndPassword([]byte(hash), []byte(laneCPassword)), bcrypt.ErrMismatchedHashAndPassword, "the old password no longer verifies")

	old := signinPasswordRequest(t, srv, laneCPassword)
	defer old.Body.Close()
	require.Equal(t, http.StatusUnauthorized, old.StatusCode, "the old password cannot sign in after a password change")
	require.NotContains(t, parseResponseCookies(old), laneCSessionCookie, "the old password grants no new cookie")
	fresh := signinPasswordRequest(t, srv, newPassword)
	defer fresh.Body.Close()
	require.Equal(t, http.StatusOK, fresh.StatusCode, "the new bcrypt password can sign in")
	cookie, ok := parseResponseCookies(fresh)[laneCSessionCookie]
	require.True(t, ok, "the new password issues a browser cookie")
	signinRequireReplayStatus(t, srv, cookie.Value, http.StatusOK, "the new password's cookie must authenticate")
}

func signinTestClock(t *testing.T, api *restAPI, now time.Time) *atomic.Int64 {
	t.Helper()
	var clock atomic.Int64
	clock.Store(now.UnixNano())
	hub := api.signIns()
	require.NotNil(t, hub)
	// The store already reads this clock through Hooks.Now.
	hub.now = func() time.Time { return time.Unix(0, clock.Load()).UTC() }
	t.Cleanup(func() {
		hub.timerMu.Lock()
		defer hub.timerMu.Unlock()
		if hub.timer != nil {
			hub.timer.Stop()
		}
	})
	return &clock
}

func signinRequireReplayStatus(t *testing.T, srv *httptest.Server, cookie string, want int, message string) {
	t.Helper()
	res := laneCRawBrowserGet(t, srv, cookie, "/api/v1/auth/browser-sessions")
	defer res.Body.Close()
	laneCRequireStatus(t, res, want, message)
}

func signinPasswordRequest(t *testing.T, srv *httptest.Server, password string) *http.Response {
	t.Helper()
	body, err := json.Marshal(map[string]string{"username": laneCUsername, "password": password})
	require.NoError(t, err)
	res, err := srv.Client().Post(srv.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	return res
}

func parseResponseCookies(res *http.Response) map[string]*http.Cookie {
	cookies := map[string]*http.Cookie{}
	for _, cookie := range res.Cookies() {
		cookies[cookie.Name] = cookie
	}
	return cookies
}
