package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
)

// C-1 Storage, "A removed user" (#2229, #2241): an unreadable account file
// cannot prove an account was removed. The callback must keep every account,
// and a subsequent store write must not prune any of its surviving entries.
func TestBrowserSessions_UserExistsUnreadableConfigKeepsEntries2229(t *testing.T) {
	for _, fault := range []string{"unreadable_path", "unparsable_json"} {
		t.Run(fault, func(t *testing.T) {
			home := t.TempDir()
			entriesByUser, byName := laneCPruneEntries(t)
			for user, entry := range byName {
				entry.IssuedAt = entry.IssuedAt.Truncate(time.Second)
				byName[user] = entry
				entriesByUser[user] = []laneCSignInEntry{entry}
			}
			ending := laneCMintEntry(laneCNewStoreID(t), time.Now().UTC().Add(-time.Hour), "Firefox on Linux", "desktop")
			entriesByUser[laneCPruneKeptUser] = append(entriesByUser[laneCPruneKeptUser], ending)
			_, api, _ := laneCPruneStartGateway(t, home, entriesByUser)
			hub := api.signIns()
			require.NotNil(t, hub, "the real gateway must expose its sign-in hub")
			for user, entry := range byName {
				require.True(t, hub.userExists(user), "the readable fixture must list %s", user)
				require.NotNil(t, hub.store.Get(entry.ID), "the fixture entry must exist before the fault")
			}
			require.False(t, hub.userExists("absent-account"), "a readable file must distinguish a genuinely absent account")

			configPath := filepath.Join(home, "config.json")
			if fault == "unreadable_path" {
				// A directory cannot be read as a file, including by a root test process.
				// Keep the original file under another name rather than deleting it.
				require.NoError(t, os.Rename(configPath, filepath.Join(home, "config.saved.json")))
				require.NoError(t, os.Mkdir(configPath, 0o700))
				_, err := os.ReadFile(configPath)
				var pathErr *os.PathError
				require.ErrorAs(t, err, &pathErr, "the fixture must cause a real file-read error")
				require.NotErrorIs(t, err, os.ErrNotExist, "the fixture is unreadable, not simply missing")
			} else {
				badJSON := []byte(`{"gateway":`)
				require.NoError(t, os.WriteFile(configPath, badJSON, 0o600))
				require.False(t, json.Valid(badJSON), "the parse-error fixture must really be invalid JSON")
			}

			for user := range byName {
				require.True(t, hub.userExists(user),
					"an unreadable or unparsable config must keep %s; it is not evidence that the account was removed", user)
			}
			// End only a third, explicitly selected entry. This forces a real
			// write and prune without needing a sign-in to read the broken config.
			require.NoError(t, hub.store.Do("sign-out", "logout", func(tx *browsersession.Tx) error {
				ended, err := tx.End(laneCPruneKeptUser, []string{ending.ID}, browsersession.CauseSignOut)
				require.Equal(t, []browsersession.Ended{{User: laneCPruneKeptUser, ID: ending.ID, Cause: browsersession.CauseSignOut}}, ended,
					"only the explicitly selected third entry may end")
				return err
			}), "the sign-in file write must succeed despite the unreadable account file")

			wantUsers := make(map[string]any, len(byName))
			for user, entry := range byName {
				require.True(t, hub.store.IsLivePublished(entry.ID), "no surviving entry of %s may be pruned from the published set", user)
				wantUsers[user] = []any{map[string]any{
					"id": entry.ID, "hash": entry.Hash,
					"issued_at": entry.IssuedAt.UTC().Format(time.RFC3339),
					"label":     entry.Label, "device_kind": entry.DeviceKind,
				}}
			}
			require.Nil(t, hub.store.Get(ending.ID), "the explicitly ended entry must still be removed")
			require.Equal(t, map[string]any{"version": float64(1), "users": wantUsers}, laneCReadSessionsFile(t, home),
				"the saved file must retain both complete surviving entries; unreadable config must prune nothing")
		})
	}
}

// #2229 x #2241: dev-mode logout with a live browser cookie must perform
// zero bcrypt comparisons for the whole request. Preview, mail-preview and
// attachment revocation must share the same request-local sign-in lookup.
func TestBrowserSessions_DevModeLogoutPaysNoBcryptCompare2229(t *testing.T) {
	home := t.TempDir()
	_, entry := laneCSeedStoreUser(t, home, laneCUsername)
	api, srv := laneCBypassMintGateway(t, home)
	browser := laneCBrowserFromEntry(t, srv, entry)
	require.NotNil(t, api.mailPreviewTokenStoreOf(), "production registration must wire mail-preview revocation")
	require.NotNil(t, api.mailAttachmentTokens.Load(), "production registration must wire attachment revocation")
	_, authResult := api.signInStore().Authenticate(laneCCookieValue(entry))
	require.Equal(t, browsersession.AuthOK, authResult, "the cookie must authenticate before comparisons are counted")
	wrong, wrongResult := api.signInStore().Authenticate(entry.ID + "." + laneCWrongSecret(entry.Secret))
	require.Nil(t, wrong, "a wrong secret must not resolve the known id")
	require.Equal(t, browsersession.AuthNone, wrongResult, "the secret is still verified even when bcrypt is not used")

	var compares atomic.Int64
	restore := config.SetCompareHashAndPasswordForTest(func(hashed, password []byte) error {
		compares.Add(1)
		return bcrypt.CompareHashAndPassword(hashed, password)
	})
	t.Cleanup(restore)

	res := browser.do(http.MethodPost, "/api/v1/auth/logout", nil, true)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusNoContent, "dev-mode logout must succeed through the complete HTTP middleware chain")
	require.Equal(t, int64(0), compares.Load(),
		"dev-mode logout with a valid browser cookie must perform zero bcrypt comparisons")
}
