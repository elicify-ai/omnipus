package gateway

// CA ruling B (20 Dec 2026, 11:35Z) — red tests for the preview-mint sign-in
// check (browser_signin_mint_guard.go::grantKeyLive, called under each grant
// store's own lock from preview_token.go::MintWithEntry and the mail mint
// stores). The ruled oracle: the check is a pure atomic read of the published
// sign-in snapshot — it must not load browser_sessions.json and must take no
// lock. A sign-in store whose snapshot is NOT loaded yet counts as NOT live:
// the mint is refused (deny-by-default, Hard Constraint 6), with the
// sign-in-ended 401 answer. Spec: FR-092, FR-095 (signed-in-browsers-spec.md,
// C-1 "Ending is ordered" item 6: the mint "checks the published set again
// under the ... grant store's own lock ... and is refused if the id is
// ended"); the published set is "the set the lock last published" (C-1,
// "Ending is ordered") — an immutable in-memory copy, never a file read.
//
// Rows 1-2 were the ruling-B RED on the pre-fix tree, where the mint check
// loaded the file first (browsersession/store.go::IsLive calls ensureLoaded):
// row 1 saw the id admitted out of the file and the unreadable-file row saw
// the load's read error logged. The builder's fix routes grantKeyLive through
// Store.IsLivePublished — one atomic read of the published snapshot — so rows
// 1-2 are expected GREEN now and stay as the regression pin: any change that
// makes the mint check load the file or admit an unloaded store turns them
// red again. Row 4 is the same ruling for the socket registration second
// check, which still loads the file on the current tree and is RED until the
// builder applies the same fix there.
//
// Each subtest builds its own fixture so the store's one-shot file load
// cannot be fired by an earlier subtest; the fixture constructor never
// touches the sign-in store (no hub call in the agent-loop test helper, no
// request flow), so the check under test is the store's first use.

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gateway/browsersession"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

func TestPreviewMintGrantKeyLive_UnloadedStore(t *testing.T) {
	const user = "mintguard"
	const password = "Pass1111"

	// row 1: an unloaded store refuses a browser key whose id IS on disk.
	// grantKeyLive("browser:<id>") must answer from the published snapshot
	// alone; the snapshot of a store that has never been used is empty, so
	// the answer is false no matter what browser_sessions.json holds.
	t.Run("row1_an_unloaded_store_refuses_a_browser_key_whose_id_is_on_disk", func(t *testing.T) {
		api, home := newTestRestAPIWithUser(t, user, password)
		_, entry := laneCSeedStoreUser(t, home, user)
		key := browserGrantKeyPrefix + entry.ID

		require.False(t, api.grantKeyLive(key),
			"CA ruling B: grantKeyLive on a store whose published snapshot is not loaded must refuse the browser key (deny-by-default, Hard Constraint 6) — it must not load browser_sessions.json to find the id (FR-095 item 6: the check reads the published set under the grant store's own lock)")
	})

	// row 1 (mechanism): the check never reads the sign-in file. The file is
	// made unreadable before the store's first use; a load attempt would log
	// the store's read error ("the sign-in file could not be read"), so no
	// such log proves no read was attempted.
	t.Run("row1_the_check_never_reads_the_sign_in_file", func(t *testing.T) {
		api, home := newTestRestAPIWithUser(t, user, password)
		_, entry := laneCSeedStoreUser(t, home, user)
		path := filepath.Join(home, laneCSessionsFile)
		require.NoError(t, os.Chmod(path, 0o000), "the seeded sign-in file must become unreadable for this row")

		var logs bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelError})))
		t.Cleanup(func() { slog.SetDefault(prev) })

		require.False(t, api.grantKeyLive(browserGrantKeyPrefix+entry.ID),
			"the ruled answer on an unloaded store is false (deny-by-default, Hard Constraint 6)")
		require.NotContains(t, logs.String(), "the sign-in file could not be read",
			"CA ruling B: the check must not load the sign-in file — a read attempt on the unreadable file would log the store's load error (FR-095 item 6: the check reads the published set, not the file)")
	})

	// row 2: a mint on an unloaded store answers 401 with the sign-in-ended
	// message and publishes no grant. The Library mint route is enough (one
	// route covers the shared admit check; the mail mint stores wire the same
	// grantKeyLive). The handler is driven directly with the sign-in identity
	// in the request context — the same shape the session resolution leaves
	// (the injectUser convention) — so the store's one-shot file load cannot
	// fire before the mint: the admit check must decide on the published
	// snapshot alone.
	t.Run("row2_a_mint_on_an_unloaded_store_answers_401_sign_in_ended_and_publishes_no_grant", func(t *testing.T) {
		api, home := newTestRestAPIWithUser(t, user, password)
		_, entry := laneCSeedStoreUser(t, home, user)
		routes := newLibraryPreviewRoutes(api)

		const wsID = "mintguardws"
		require.NoError(t, os.MkdirAll(filepath.Join(home, "workspaces"), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(home, "workspaces", wsID+".json"), []byte(`{}`), 0o600),
			"the fixture workspace metadata must exist for the mint request")
		// The minted path must exist on the work tree, or the handler's own
		// read check (library.OpenRoot StatFile) answers 404 before the admit
		// check ever runs — the row's red would not be the admitted mint.
		workDir, err := workspace.SafeWorkDir(home, wsID)
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(workDir, 0o700),
			"the work tree directory must exist before the document is written")
		require.NoError(t, os.WriteFile(filepath.Join(workDir, "doc.txt"), []byte("mint guard probe"), 0o600),
			"the minted document must exist so the handler reaches MintWithEntry's admit check")

		req := httptest.NewRequest(http.MethodPost, "/api/v1/library/preview-token",
			strings.NewReader(`{"workspace_id":"`+wsID+`","scope":"file","path":"doc.txt"}`))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(middleware.WithBrowserSignIn(req.Context(), &browsersession.Entry{ID: entry.ID}))
		w := httptest.NewRecorder()

		routes.handleMintPreviewToken(w, req)

		require.Equal(t, http.StatusUnauthorized, w.Code,
			"CA ruling B: a mint whose sign-in store is not loaded must be refused with the sign-in-ended 401 (FR-095 item 6, deny-by-default Hard Constraint 6); the loaded-file answer (a 2xx mint) is the defect this row pins")
		require.Contains(t, w.Body.String(), grantSignInEndedMessage,
			"the 401 text must be the sign-in-ended message")
		require.Equal(t, 0, routes.tokens.LiveCountForSession(browserGrantKeyPrefix+entry.ID),
			"no grant may be published for the refused mint (FR-092: the grant is keyed by the sign-in id; nothing may exist for an id the check refuses)")
	})

	// row 3 (guard row): a non-browser key stays admitted without consulting
	// the sign-in store — bearer and legacy keys never act as a browser
	// sign-in (FR-081), so the unloaded-store refusal must never reach them.
	t.Run("row3_a_non_browser_key_stays_admitted", func(t *testing.T) {
		api, _ := newTestRestAPIWithUser(t, user, password)

		require.True(t, api.grantKeyLive("b:"+digestCredential("bearer-secret")),
			"a bearer-derived key is not a browser key: the guard admits it without consulting the sign-in store (FR-081: a bearer request never acts as a browser sign-in)")
		require.True(t, api.grantKeyLive("legacy:oauth-token"),
			"a legacy key is not a browser key: the guard admits it the same way")
	})

	// row 4 (CA ruling 20 Dec 2026, 12:24Z, Q1 A): the socket registration's
	// second check (browser_signins.go::registerSocket, run under the socket
	// registry's own lock) is ruled the same pure atomic read of the
	// published sign-in snapshot as the mint check — it must not load
	// browser_sessions.json, and an unloaded store counts as NOT live: the
	// registration is refused (deny-by-default, Hard Constraint 6).
	// RED on the current tree: registerSocket still calls Store.IsLive
	// (the file-loading read; IsLivePublished is the ruled atomic one), so
	// the registration below attempts the load and logs the store's read
	// error. Same one-shot-load fixture discipline as row 1's mechanism row:
	// the file is made unreadable before the store's first use, and a load
	// attempt would log the read error, so no such log proves no read was
	// attempted (FR-095 item 6: the check reads the published set, not the
	// file).
	t.Run("row4_the_socket_registration_refuses_an_unloaded_store_without_reading_the_sign_in_file", func(t *testing.T) {
		api, home := newTestRestAPIWithUser(t, user, password)
		_, entry := laneCSeedStoreUser(t, home, user)
		path := filepath.Join(home, laneCSessionsFile)
		require.NoError(t, os.Chmod(path, 0o000), "the seeded sign-in file must become unreadable for this row")

		var logs bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelError})))
		t.Cleanup(func() { slog.SetDefault(prev) })

		// Package-internal access (a _test.go file in the same package): the
		// hub is created here, so the registration's check is the store's
		// first use and the one-shot load cannot have fired earlier.
		hub := api.signIns()
		socket, admitted := hub.registerSocket("/api/v1/ws", entry.ID)
		if socket != nil {
			defer hub.unregisterSocket(entry.ID, socket)
		}

		require.False(t, admitted,
			"CA ruling 20 Dec 2026, 12:24Z (Q1 A): the socket registration's second check must be a pure atomic read of the published snapshot — a store whose snapshot is not loaded counts as NOT live and the registration is refused (deny-by-default, Hard Constraint 6; FR-095 item 6)")
		require.Nil(t, socket, "a refused registration returns no socket")
		require.NotContains(t, logs.String(), "the sign-in file could not be read",
			"CA ruling 20 Dec 2026, 12:24Z (Q1 A): the registration check must not load the sign-in file — a read attempt on the unreadable file would log the store's load error (FR-095 item 6: the check reads the published set, not the file)")
	})

	// The seed's issued_at is one hour old (the fixture helper's shape), so
	// the on-disk sign-in is inside its 24-hour lifetime: on the ruled tree
	// the refusal above is the unloaded snapshot's answer, never an expiry
	// answer (FR-079). Pinned here so a helper change cannot turn the rows'
	// reason into an expiry refusal silently.
	t.Run("row0_the_seeded_sign_in_is_live_on_disk_within_its_lifetime", func(t *testing.T) {
		_, home := newTestRestAPIWithUser(t, user, password)
		_, entry := laneCSeedStoreUser(t, home, user)

		require.Less(t, time.Since(entry.IssuedAt), 24*time.Hour,
			"the seeded sign-in must sit inside its 24-hour lifetime (FR-079) so the rows above refuse for the unloaded snapshot, not for expiry")
	})
}
