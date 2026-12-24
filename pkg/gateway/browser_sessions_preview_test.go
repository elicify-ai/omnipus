// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_preview_test.go — RED tests for #1096 lane C:
// order 15 TestBrowserSessions_EndRevokesPreviewGrants — the 18-case matrix
//
//	(six end causes × three grant stores: Library document preview,
//	mail HTML preview, mail attachment preview; FR-092, CRIT-001):
//	every way a sign-in ends revokes that sign-in's three grant kinds
//	and none of another sign-in's; a fresh request to a revoked link
//	is refused exactly as an unknown preview token is refused today.
//
// order 15 TestBrowserSessions_PreviewMintRacingEndRefused — a preview mint
//
//	that authenticates after the end is refused (FR-095: no grant is
//	published for an ended id); the publish-barrier race itself needs
//	a test hook that does not exist on release and is named in-file.
//
// The mints run through the real HTTP mint endpoints with the fixture
// sign-in's cookie, against the same in-package mail fixture environment the
// mail preview tests use (plain in-memory IMAP, rest_mail_red_test.go). RED
// on release: the fixture sign-in cannot authenticate (there is no
// browser-sessions set to read the `<id>.<secret>` cookie against), so the
// first mint answers 401 — the missing behaviour the test exists to cover.
package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// laneCBoundary is the MIME boundary of the lane C attachment fixture
// message (pkg/email's redMultipart shape, kept local so the email package's
// test constants stay theirs).
const laneCBoundary = "w4lanec-boundary-42"

// laneCDocContent is the Library document the Library preview grant serves.
const laneCDocContent = "<html><body>lanec library document bytes</body></html>"

// laneCAttachContent is the attachment part the attachment grant serves.
const laneCAttachContent = "lanec attachment bytes, plainly text"

// laneCLibraryRelPath is the workspace-relative path the Library grant opens.
const laneCLibraryRelPath = "doc.html"

// laneCAttachMsgRaw is one inbox message whose MIME part 0 is a text/plain
// attachment (ReadAttachmentPart indexes MIME parts from 0 — see
// pkg/email/attachment_parts_test.go TestReadAttachmentPartFetchesOnlySelectedPart).
func laneCAttachMsgRaw() []byte {
	var b strings.Builder
	b.WriteString("From: Sender <sender@example.test>\r\n")
	b.WriteString("To: mailbox@test.local\r\n")
	b.WriteString("Subject: lanec attachment\r\n")
	b.WriteString("Date: Mon, 02 Mar 2026 10:00:00 +0000\r\n")
	b.WriteString("Message-ID: <lanec-attach@test.local>\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: multipart/mixed; boundary=\"" + laneCBoundary + "\"\r\n")
	b.WriteString("\r\n")
	b.WriteString("Lead-in body.\r\n")
	b.WriteString("--" + laneCBoundary + "\r\n")
	b.WriteString("Content-Type: text/plain\r\n")
	b.WriteString("Content-Disposition: attachment; filename=\"note.txt\"\r\n")
	b.WriteString("\r\n")
	b.WriteString(laneCAttachContent + "\r\n")
	b.WriteString("--" + laneCBoundary + "--\r\n")
	return []byte(b.String())
}

// laneCPreviewEnv is one cause's environment: the mail fixture gateway, its
// home and its fixture browsers.
type laneCPreviewEnv struct {
	// the served api: the grant stores and the sign-in hub live here
	api      *restAPI
	srv      *httptest.Server
	home     string
	browsers map[string]*laneCBrowser
	// inboxUIDValidity is the fixture INBOX's live epoch: the mail refs are
	// uid:<UIDVALIDITY>:<uid> and must carry it (refEpochMismatch refuses a
	// wrong epoch before any fetch).
	inboxUIDValidity uint32
	t                *testing.T
}

// laneCStartPreviewEnv builds one cause's environment: the in-package mail
// fixture env (rest_mail_red_test.go) whose restAPI also carries the
// browser-sessions routes through registerAdditionalEndpoints, a Library
// document in the fixture workspace, two staged IMAP messages (uid 1 HTML,
// uid 2 attachment), and fixture sign-ins written into browser_sessions.json.
// laneCStartPreviewEnvTimes is laneCStartPreviewEnv with both sign-ins' issue
// times caller-set (the expiry-grants rows anchor A's expiry to the row's own
// start, the way the causes loop anchors B's — FR-079, founder Q112 A). A nil
// aIssuedAt keeps A's default (1 h ago). Both times are evaluated HERE, just
// before the store file is written, so a row's margin is its own.
// bIssuedAt is B's issued_at, evaluated here just before the fixture
// sign-ins are written: a cause's backdate is anchored to its own row's
// setup, never to the table's build (FR-079: the expiry cause's 5 s margin
// must not be spent by earlier rows' runtime; founder Q112 A). fillers are
// extra sign-ins for the eviction cause.
func laneCStartPreviewEnvTimes(t *testing.T, aIssuedAt, bIssuedAt func() time.Time, fillers []laneCSignInEntry) *laneCPreviewEnv {
	t.Helper()
	return laneCStartPreviewEnvTimesOpts(t, aIssuedAt, bIssuedAt, fillers, false)
}

// laneCStartPreviewEnvTimesOpts is laneCStartPreviewEnvTimes with an audited
// env when audited is set: the expiry-grants rows' ended-event oracle needs
// an auditor to be reachable at all (CA ruling 20 Dec 22:52Z: expiry audited
// saved: true, FR-088). The audit dir lands in <home>/system (the API's own
// homePath is unchanged), so the mail, workspace and preview fixtures behave
// exactly as before.
func laneCStartPreviewEnvTimesOpts(t *testing.T, aIssuedAt, bIssuedAt func() time.Time, fillers []laneCSignInEntry, audited bool) *laneCPreviewEnv {
	t.Helper()

	// Fresh auth limiters for the causes' logins, restored after the test
	// (#598 per-test-limiter convention, as laneCStartGatewayCfg does).
	laneCFreshAuthLimiters(t)

	// The mint and serve limiters are package globals per IP (MC-44); six
	// causes would otherwise trip them inside one binary run. Fixture
	// isolation only — production rates stay as they are (the mail tests swap
	// them the same way, mail_preview_no_redirect_test.go).
	fast := newAPIRateLimiter(100_000, time.Minute)
	originalMailMint := mailMintLimiter
	originalAttachMint := mailAttachmentMintLimiter
	originalMailServe := mailPreviewServeLimiter
	originalLibMint := libraryPreviewMintLimiter
	originalLibServe := libraryPreviewServeLimiter
	mailMintLimiter = fast
	mailAttachmentMintLimiter = fast
	mailPreviewServeLimiter = fast
	libraryPreviewMintLimiter = fast
	libraryPreviewServeLimiter = fast
	t.Cleanup(func() {
		mailMintLimiter = originalMailMint
		mailAttachmentMintLimiter = originalAttachMint
		mailPreviewServeLimiter = originalMailServe
		libraryPreviewMintLimiter = originalLibMint
		libraryPreviewServeLimiter = originalLibServe
	})

	env := newMailRedEnvOpts(t, audited)

	// The fixture user must exist in the LIVE config, not only on disk:
	// cookie authentication resolves the sign-in's account against the
	// in-memory config, and an account missing there refuses every entry
	// (C-1 Storage "A removed user"; BE report 5b — newMailRedEnv's api
	// carries no users, so the mints answered 401 before any grant).
	// The mail env's own pattern (GetConfig mutation) keeps disk and memory
	// in agreement; laneCWritePreviewConfig below writes the same account to
	// disk for login and change-password.
	previewPwHash, err := bcrypt.GenerateFromPassword([]byte(laneCPassword), bcrypt.MinCost)
	require.NoError(t, err)
	env.api.agentLoop.GetConfig().Gateway.Users = []config.UserConfig{{
		Username:     laneCUsername,
		PasswordHash: string(previewPwHash),
	}}

	// The Library document the Library grant serves, inside the fixture
	// workspace's work tree (library.OpenRoot's directory).
	workDir, err := workspace.SafeWorkDir(env.api.homePath, mailRedWS)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(workDir, 0o700), "the work tree must exist before the document is written")
	require.NoError(t, os.WriteFile(filepath.Join(workDir, laneCLibraryRelPath), []byte(laneCDocContent), 0o600))

	// Two staged messages: uid 1 is the HTML message the mail HTML preview
	// serves; uid 2 carries the attachment part.
	imapPort, cl := startPlainIMAP(t)
	pointMailboxAt(t, env, imapPort, 1)
	appendRaw(t, cl, "INBOX", []byte(mailPreviewHTMLRaw), nil)
	appendRaw(t, cl, "INBOX", laneCAttachMsgRaw(), nil)

	// The mail refs are uid:<UIDVALIDITY>:<uid> (pkg/email message_ref.go),
	// so the env reads the fixture INBOX's live epoch instead of assuming
	// one: a ref with a wrong epoch is a typed refusal (refEpochMismatch,
	// pkg/email attachment_parts.go) that surfaced as a 502 server_error on
	// the attachment mint — the HTML mint only passed because the fake
	// server's first epoch happens to be 1.
	inboxSel, err := cl.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait()
	require.NoError(t, err)
	inboxUIDValidity := inboxSel.UIDValidity

	// The disk config carries the fixture user (login and change-password
	// read disk) and keeps public_url, which HandleLogout's config
	// round-trip preserves (the CSP origin must not drift — the note on
	// seedMailLogoutUser in mail_preview_logout_red_test.go).
	laneCWritePreviewConfig(t, env.api.homePath)

	// Fixture sign-ins: A issued 1 h ago; B per the cause; fillers after A.
	// B's issue time is evaluated HERE, just before the file is written: the
	// row's own setup anchors the backdate (FR-079, founder Q112 A) — the
	// expiry cause's 5 s margin belongs to this row alone, however long the
	// earlier rows ran.
	aIssued := time.Now().Add(-time.Hour).UTC()
	if aIssuedAt != nil {
		aIssued = aIssuedAt().UTC()
	}
	entries := append([]laneCSignInEntry{
		laneCMintEntry("aaaaaaaaaaaaaaaa", aIssued, "Chrome on macOS", "desktop"),
		laneCMintEntry("bbbbbbbbbbbbbbbb", bIssuedAt().UTC(), "Safari on iPadOS", "tablet"),
	}, fillers...)
	laneCWriteSessionsFile(t, env.api.homePath, laneCUsername, entries)

	// Real HTTP server over the env's production registration, CSRF-wired
	// exactly as the boot does it.
	mux := http.NewServeMux()
	env.api.registerAdditionalEndpoints(&testMuxRegistrar{mux: mux})
	csrfMW := middleware.CSRFMiddleware(
		middleware.WithDefaultExempts(),
		middleware.WithExemptPaths(activeAuthMode(env.api).csrfExemptPaths...),
		middleware.WithClientIPFunc(env.api.clientIPWithLiveFallback),
	)
	srv := httptest.NewServer(csrfMW(mux))
	t.Cleanup(srv.Close)

	browsers := map[string]*laneCBrowser{}
	for _, e := range entries {
		browsers[e.ID] = laneCBrowserFromEntry(t, srv, e)
	}
	return &laneCPreviewEnv{srv: srv, api: env.api, home: env.api.homePath, browsers: browsers, inboxUIDValidity: inboxUIDValidity, t: t}
}

// laneCStartPreviewEnv is laneCStartPreviewEnvTimes with A at its default
// issue time (1 h ago, FR-079's 24 h lifetime leaving it live all row).
func laneCStartPreviewEnv(t *testing.T, bIssuedAt func() time.Time, fillers []laneCSignInEntry) *laneCPreviewEnv {
	t.Helper()
	return laneCStartPreviewEnvTimes(t, nil, bIssuedAt, fillers)
}

// laneCWritePreviewConfig writes the preview env's config.json: the one
// fixture user (login and change-password read disk) and public_url kept.
func laneCWritePreviewConfig(t *testing.T, home string) {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(laneCPassword), bcrypt.MinCost)
	require.NoError(t, err)
	raw := map[string]any{
		"version":   1,
		"agents":    map[string]any{"defaults": map[string]any{}, "list": []any{}},
		"providers": []any{},
		"gateway": map[string]any{
			"public_url": mailRedOrigin,
			"users": []any{map[string]any{
				"username":      laneCUsername,
				"password_hash": string(hash),
				"role":          "admin",
			}},
		},
	}
	data, err := json.Marshal(raw)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.json"), data, 0o600))
}

// laneCGrantLinks holds one browser's three minted preview links.
type laneCGrantLinks struct {
	libraryURL  string
	mailToken   string
	attachToken string
}

// mintAll mints all three grants for browser b through the real HTTP mint
// endpoints, each with a positive control served before any end happens.
func (e *laneCPreviewEnv) mintAll(b *laneCBrowser) laneCGrantLinks {
	e.t.Helper()

	// 1. Library document preview: POST /api/v1/library/preview-token.
	res := b.do(http.MethodPost, "/api/v1/library/preview-token", map[string]any{
		"workspace_id": mailRedWS, "path": laneCLibraryRelPath, "scope": "file",
	}, true)
	defer res.Body.Close()
	laneCRequireStatus(e.t, res, http.StatusCreated,
		"the fixture sign-in must authenticate to mint its Library preview grant; the contract's "+
			"mintLibraryPreviewToken answers 201 (release has no browser-sessions set, so the "+
			"cookie authenticates nobody — FR-092's keying needs the set)")
	m := laneCDecode(e.t, res)
	libToken, _ := m["token"].(string)
	require.NotEmpty(e.t, libToken, "Library mint must return a token")
	libURL, _ := m["url"].(string)
	require.NotEmpty(e.t, libURL, "Library mint must return the preview url")

	// 2. Mail HTML preview: POST /api/v1/mail/html-preview-token (one live
	// IMAP fetch of uid 1). The ref is uid:<UIDVALIDITY>:<uid> — the env's
	// live epoch, never an assumed one.
	resMail := b.do(http.MethodPost, "/api/v1/mail/html-preview-token", map[string]any{
		"workspace_id": mailRedWS, "agent_id": mailRedAgent, "folder": "inbox",
		"message_ref": fmt.Sprintf("uid:%d:1", e.inboxUIDValidity), "load_remote": false,
	}, true)
	defer resMail.Body.Close()
	laneCRequireStatus(e.t, resMail, http.StatusOK, "the mail HTML preview mint must succeed for the signed-in cookie")
	mailToken, _ := laneCDecode(e.t, resMail)["token"].(string)
	require.NotEmpty(e.t, mailToken, "mail preview mint must return a token")

	// 3. Mail attachment preview: POST /api/v1/mail/attachment-preview-token
	// (metadata + part 0 of uid 2, ref carrying the live epoch).
	resAtt := b.do(http.MethodPost, "/api/v1/mail/attachment-preview-token", map[string]any{
		"workspace_id": mailRedWS, "agent_id": mailRedAgent, "folder": "inbox",
		"message_ref": fmt.Sprintf("uid:%d:2", e.inboxUIDValidity), "part_index": 0,
	}, true)
	defer resAtt.Body.Close()
	laneCRequireStatus(e.t, resAtt, http.StatusOK, "the attachment preview mint must succeed for the signed-in cookie")
	attachToken, _ := laneCDecode(e.t, resAtt)["preview_id"].(string)
	require.NotEmpty(e.t, attachToken, "attachment mint must return preview_id")

	links := laneCGrantLinks{libraryURL: libURL, mailToken: mailToken, attachToken: attachToken}

	// Positive controls: every link genuinely served before the end. A link
	// that never worked would make the post-end refusal meaningless.
	e.expectServed(links.libraryURL, laneCDocContent, "positive control: B's Library link before the end")
	e.expectServed("/mail-preview/html/"+links.mailToken, "Hello there", "positive control: B's mail link before the end")
	e.expectServed("/mail-preview/attachment/"+links.attachToken, laneCAttachContent, "positive control: B's attachment link before the end")
	return links
}

// expectServed GETs the token-only preview path and requires the granted
// bytes to come back (the positive control).
func (e *laneCPreviewEnv) expectServed(path, wantBody, what string) {
	e.t.Helper()
	res := e.get(path)
	defer res.Body.Close()
	laneCRequireStatus(e.t, res, http.StatusOK, what)
	require.Contains(e.t, laneCReadBody(e.t, res), wantBody, what+": the granted bytes must be served")
}

// expectRefused GETs the token-only preview path and requires the exact
// unknown-token refusal: 404, none of the granted bytes (FR-092: "a fresh
// request with a revoked grant MUST be refused as an unknown grant is
// refused today").
func (e *laneCPreviewEnv) expectRefused(path, forbiddenBody, what string) {
	e.t.Helper()
	res := e.get(path)
	defer res.Body.Close()
	laneCRequireStatus(e.t, res, http.StatusNotFound, what)
	require.NotContains(e.t, laneCReadBody(e.t, res), forbiddenBody, what+": the refusal must not carry the granted bytes")
}

// get issues a bare unauthenticated GET (preview links are token-only URLs).
func (e *laneCPreviewEnv) get(path string) *http.Response {
	e.t.Helper()
	req, err := http.NewRequest(http.MethodGet, e.srv.URL+path, nil)
	require.NoError(e.t, err)
	res, err := e.srv.Client().Do(req)
	require.NoError(e.t, err)
	return res
}

// refuseAll asserts every link of B answers the unknown-token refusal —
// FR-092's observable after an end.
func (e *laneCPreviewEnv) refuseAll(links laneCGrantLinks, what string) {
	e.t.Helper()
	e.expectRefused(links.libraryURL, laneCDocContent, what+": B's Library link refused as an unknown token")
	e.expectRefused("/mail-preview/html/"+links.mailToken, "Hello there", what+": B's mail link refused as an unknown token")
	e.expectRefused("/mail-preview/attachment/"+links.attachToken, laneCAttachContent, what+": B's attachment link refused as an unknown token")
}

// TestBrowserSessions_EndRevokesPreviewGrants — order 15, the 18-case matrix.
func TestBrowserSessions_EndRevokesPreviewGrants(t *testing.T) {
	// B's default issue time: 2 h ago (live, older than A's 1 h).
	bLive := time.Now().Add(-2 * time.Hour).UTC()

	// The eviction cause's eight fillers: sign-ins that must NOT be the
	// eviction victim. FR-091's last use decides (file-loaded entries have
	// none until their first request), so the force below touches them after
	// B's mints — B's own mints are then the oldest last use when the 11th
	// sign-in arrives.
	fillers := make([]laneCSignInEntry, 0, 8)
	for i := 0; i < 8; i++ {
		// 4 + 12 = 16 chars: the store's file loader enforces
		// ^[A-Za-z0-9_-]{16}$ per id (ValidID) and one bad entry makes the
		// WHOLE file invalid_shape — every sign-in refused (FR-100).
		id := fmt.Sprintf("fill%012d", i)
		fillers = append(fillers, laneCMintEntry(id, time.Now().Add(-time.Duration(50-i*3)*time.Minute).UTC(), "Filler browser", "desktop"))
	}

	causes := []struct {
		name string
		// bIssued is invoked at its own row's setup, just before the env
		// seeds B (laneCStartPreviewEnv) — never at table build: the earlier
		// rows take seconds, and an expiry row whose 24-hour mark was
		// anchored at table build could already be past its lifetime before
		// its first mint — the mint then correctly refuses 401 "sign-in has
		// ended" (FR-079), a timing artifact, not the row's defect.
		bIssued     func() time.Time
		fillers     []laneCSignInEntry
		controlLive bool // A's Library link still serves after the cause
		force       func(e *laneCPreviewEnv)
	}{
		{
			name: "End from browser A", bIssued: func() time.Time { return bLive }, controlLive: true,
			force: func(e *laneCPreviewEnv) {
				res := e.browsers["aaaaaaaaaaaaaaaa"].do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
				defer res.Body.Close()
				laneCRequireStatus(e.t, res, http.StatusNoContent, "End from A")
			},
		},
		{
			name: "Sign out other browsers from A", bIssued: func() time.Time { return bLive }, controlLive: true,
			force: func(e *laneCPreviewEnv) {
				res := e.browsers["aaaaaaaaaaaaaaaa"].do(http.MethodPost, "/api/v1/auth/browser-sessions/sign-out-others", nil, true)
				defer res.Body.Close()
				laneCRequireStatus(e.t, res, http.StatusOK, "Sign out other browsers from A")
			},
		},
		{
			name: "Sign out on B", bIssued: func() time.Time { return bLive }, controlLive: true,
			force: func(e *laneCPreviewEnv) {
				res := e.browsers["bbbbbbbbbbbbbbbb"].do(http.MethodPost, "/api/v1/auth/logout", nil, true)
				defer res.Body.Close()
				require.True(e.t, res.StatusCode >= 200 && res.StatusCode < 300,
					"Sign out on B: want a 2xx (the logout contract is unchanged by this package), got %d", res.StatusCode)
			},
		},
		{
			name: "password change on A", bIssued: func() time.Time { return bLive }, controlLive: false, // every sign-in ends: A's link is refused too
			force: func(e *laneCPreviewEnv) {
				res := e.browsers["aaaaaaaaaaaaaaaa"].do(http.MethodPost, "/api/v1/auth/change-password",
					map[string]any{"current_password": laneCPassword, "new_password": "NewPass456!"}, true)
				defer res.Body.Close()
				laneCRequireStatus(e.t, res, http.StatusOK, "password change on A")
			},
		},
		{
			name: "eviction by an 11th sign-in", bIssued: func() time.Time { return time.Now().Add(-3 * time.Hour).UTC() }, fillers: fillers, controlLive: true,
			force: func(e *laneCPreviewEnv) {
				// B's last use is its own mints (FR-091: last use "is updated
				// on every authenticated request of that sign-in"), and the
				// file-loaded fillers have no last use until their first
				// request — so without this touch the eviction's victim would
				// be the earliest-issued FILLER, not B. Touching the fillers
				// after the mints makes B's mint the oldest last use, and the
				// 11th sign-in ends exactly B (D-5 row 3's "used longest
				// ago" rule).
				for i := 0; i < 8; i++ {
					res := e.browsers[fmt.Sprintf("fill%012d", i)].do(
						http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
					laneCRequireStatus(e.t, res, http.StatusOK,
						"the filler must still be live before the 11th sign-in")
					res.Body.Close()
				}
				laneCLogin(e.t, e.srv) // the 11th sign-in evicts B (least recently used)
			},
		},
		{
			// B's fixture sign-in sits 5 s before its 24-hour mark, anchored
			// to THIS row's start: the table's earlier rows take seconds, and
			// a table-build anchor left B past its lifetime before its mints,
			// so the mints correctly refused 401 (FR-079) — a timing
			// artifact, not the row's defect. The margin stays exactly 5 s
			// (CA ruling 20 Dec 2026, 12:24Z: the row keeps testing the 24 h
			// boundary; no wider margin that would let an expired sign-in
			// pass): the mints land while B is live, and the server's own
			// expiry check ends it without any action inside the row's
			// existing wait (founder Q112 A).
			name: "expiry at 24 h", bIssued: func() time.Time { return time.Now().Add(-24*time.Hour + 5*time.Second).UTC() }, controlLive: true,
			force: func(e *laneCPreviewEnv) {
				// Wait for the server-side expiry: B's next authenticated
				// request answers 401 within a few seconds.
				deadline := time.Now().Add(15 * time.Second)
				for {
					res := e.browsers["bbbbbbbbbbbbbbbb"].do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
					body := laneCReadBody(e.t, res)
					status := res.StatusCode
					res.Body.Close()
					if status == http.StatusUnauthorized {
						break
					}
					if time.Now().After(deadline) {
						e.t.Fatalf("expiry at 24 h: B's sign-in never expired (last status %d, body %s)", status, body)
					}
					time.Sleep(200 * time.Millisecond)
				}
			},
		},
	}

	for _, c := range causes {
		t.Run("cause: "+c.name, func(t *testing.T) {
			// The closure is invoked inside laneCStartPreviewEnv, just before
			// B is seeded (the field comment above records why).
			e := laneCStartPreviewEnv(t, c.bIssued, c.fillers)
			b := e.browsers["bbbbbbbbbbbbbbbb"]

			// B mints all three; A mints one Library document preview.
			bLinks := e.mintAll(b)
			resA := e.browsers["aaaaaaaaaaaaaaaa"].do(http.MethodPost, "/api/v1/library/preview-token", map[string]any{
				"workspace_id": mailRedWS, "path": laneCLibraryRelPath, "scope": "file",
			}, true)
			defer resA.Body.Close()
			laneCRequireStatus(t, resA, http.StatusCreated,
				"A's Library mint must succeed (the contract's mintLibraryPreviewToken answers 201)")
			aURL, _ := laneCDecode(t, resA)["url"].(string)
			require.NotEmpty(t, aURL, "A's Library mint must return a url")
			e.expectServed(aURL, laneCDocContent, "positive control: A's Library link before the end")

			// The cause ends B's sign-in.
			c.force(e)

			// All three of B's grant kinds are revoked; A's stays (inverted
			// for the password change, where every sign-in ends).
			e.refuseAll(bLinks, c.name)
			if c.controlLive {
				e.expectServed(aURL, laneCDocContent, c.name+": A's Library link still serves its document")
			} else {
				e.expectRefused(aURL, laneCDocContent, c.name+": A's Library link is revoked too (every sign-in ends)")
			}
		})
	}
}

// laneCMintAnswer is one preview-mint HTTP answer read to the end: the
// status and the body (the producing goroutine closed the response body).
type laneCMintAnswer struct {
	status int
	body   string
}

// TestBrowserSessions_PreviewMintRacingEndRefused — order 15, FR-095: a mint
// that authenticates before the end but publishes after it is refused.
func TestBrowserSessions_PreviewMintRacingEndRefused(t *testing.T) {
	t.Run("a mint that authenticates after the end is refused and grants nothing", func(t *testing.T) {
		e := laneCStartPreviewEnv(t, func() time.Time { return time.Now().Add(-2 * time.Hour).UTC() }, nil)
		b := e.browsers["bbbbbbbbbbbbbbbb"]

		res := e.browsers["aaaaaaaaaaaaaaaa"].do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusNoContent, "End from A")

		// A fresh mint by the ended sign-in is refused; no grant for B exists
		// in any of the three stores.
		resLib := b.do(http.MethodPost, "/api/v1/library/preview-token", map[string]any{
			"workspace_id": mailRedWS, "path": laneCLibraryRelPath, "scope": "file",
		}, true)
		defer resLib.Body.Close()
		laneCRequireStatus(t, resLib, http.StatusUnauthorized,
			"a mint by an ended sign-in must be refused (FR-095: authentication after the end is refused)")

		resMail := b.do(http.MethodPost, "/api/v1/mail/html-preview-token", map[string]any{
			"workspace_id": mailRedWS, "agent_id": mailRedAgent, "folder": "inbox",
			"message_ref": fmt.Sprintf("uid:%d:1", e.inboxUIDValidity), "load_remote": false,
		}, true)
		defer resMail.Body.Close()
		laneCRequireStatus(t, resMail, http.StatusUnauthorized, "no mail preview grant may be minted by an ended sign-in")

		resAtt := b.do(http.MethodPost, "/api/v1/mail/attachment-preview-token", map[string]any{
			"workspace_id": mailRedWS, "agent_id": mailRedAgent, "folder": "inbox",
			"message_ref": fmt.Sprintf("uid:%d:2", e.inboxUIDValidity), "part_index": 0,
		}, true)
		defer resAtt.Body.Close()
		laneCRequireStatus(t, resAtt, http.StatusUnauthorized, "no attachment grant may be minted by an ended sign-in")
	})

	t.Run("a mint paused at a test barrier before it publishes is refused when the end lands", func(t *testing.T) {
		if laneCPreviewPublishBarrierSeam == nil {
			t.Fatal("BLOCKED: the preview publish-barrier seam (a mint paused after authentication, before it publishes the grant) not implemented on release - spec Scenario: A preview mint racing the end is refused, order 15, FR-095")
		}
		e := laneCStartPreviewEnv(t, func() time.Time { return time.Now().Add(-2 * time.Hour).UTC() }, nil)
		b := e.browsers["bbbbbbbbbbbbbbbb"]

		armed := make(chan struct{})
		resume := make(chan struct{})
		published := make(chan bool, 1)
		stop := laneCPreviewPublishBarrierSeam(func() <-chan struct{} {
			close(armed)
			return resume
		}, func(was bool) { published <- was })
		t.Cleanup(stop)

		// B's mint passes authentication and pauses before it publishes.
		mintDone := make(chan laneCMintAnswer, 1)
		go func() {
			res := b.do(http.MethodPost, "/api/v1/library/preview-token", map[string]any{
				"workspace_id": mailRedWS, "path": laneCLibraryRelPath, "scope": "file",
			}, true)
			defer res.Body.Close()
			mintDone <- laneCMintAnswer{status: res.StatusCode, body: laneCReadBody(t, res)}
		}()
		select {
		case <-armed:
		case <-time.After(10 * time.Second):
			t.Fatal("the preview mint never reached the publish barrier")
		}

		// A ends B, and the paused mint resumes.
		resEnd := e.browsers["aaaaaaaaaaaaaaaa"].do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer resEnd.Body.Close()
		laneCRequireStatus(t, resEnd, http.StatusNoContent, "End from A while the mint is paused")
		close(resume)

		ans := <-mintDone
		require.Equal(t, http.StatusUnauthorized, ans.status,
			"the resumed mint answers 401 (FR-095: a mint that authenticated before the end re-checks before it publishes)")
		require.NotContains(t, ans.body, "url",
			"B's preview link (if one was returned) is refused: the refused mint returns no link")

		// No grant for B exists in any of the three stores: the resumed mint
		// published nothing (the seam reports the publish outcome).
		select {
		case was := <-published:
			require.False(t, was, "no grant for B may be published in any of the three stores (FR-095)")
		case <-time.After(5 * time.Second):
			t.Fatal("the seam never reported the paused mint's publish outcome")
		}
	})
}

// TestBrowserSessions_MailAndAttachmentMintRacingEndRefused — checker F2: the
// same pre-End-authenticated, barrier-held race with the zero-published-grants
// oracle for the remaining two grant stores. The critical Library row of
// TestBrowserSessions_PreviewMintRacingEndRefused covers only the Library
// store, so a mail-preview or mail-attachment admission regression escaped it
// (the checker's mail and attachment admission mutants SURVIVED that test;
// each row here kills its own store's admission mutant independently — proof
// in the author's addendum).
func TestBrowserSessions_MailAndAttachmentMintRacingEndRefused(t *testing.T) {
	for _, tc := range []struct {
		name string
		mint func(t *testing.T, e *laneCPreviewEnv, b *laneCBrowser) func() laneCMintAnswer
	}{
		{"the mail preview store", func(t *testing.T, e *laneCPreviewEnv, b *laneCBrowser) func() laneCMintAnswer {
			return func() laneCMintAnswer {
				res := b.do(http.MethodPost, "/api/v1/mail/html-preview-token", map[string]any{
					"workspace_id": mailRedWS, "agent_id": mailRedAgent, "folder": "inbox",
					"message_ref": fmt.Sprintf("uid:%d:1", e.inboxUIDValidity), "load_remote": false,
				}, true)
				defer res.Body.Close()
				return laneCMintAnswer{status: res.StatusCode, body: laneCReadBody(t, res)}
			}
		}},
		{"the mail attachment store", func(t *testing.T, e *laneCPreviewEnv, b *laneCBrowser) func() laneCMintAnswer {
			return func() laneCMintAnswer {
				res := b.do(http.MethodPost, "/api/v1/mail/attachment-preview-token", map[string]any{
					"workspace_id": mailRedWS, "agent_id": mailRedAgent, "folder": "inbox",
					"message_ref": fmt.Sprintf("uid:%d:2", e.inboxUIDValidity), "part_index": 0,
				}, true)
				defer res.Body.Close()
				return laneCMintAnswer{status: res.StatusCode, body: laneCReadBody(t, res)}
			}
		}},
	} {
		t.Run(tc.name+": a mint paused at a test barrier before it publishes is refused when the end lands", func(t *testing.T) {
			if laneCPreviewPublishBarrierSeam == nil {
				t.Fatal("BLOCKED: the preview publish-barrier seam (a mint paused after authentication, before it publishes the grant) not implemented on release - spec Scenario: A preview mint racing the end is refused, order 15, FR-095 (checker F2: mail and attachment stores)")
			}
			e := laneCStartPreviewEnv(t, func() time.Time { return time.Now().Add(-2 * time.Hour).UTC() }, nil)
			b := e.browsers["bbbbbbbbbbbbbbbb"]

			armed := make(chan struct{})
			resume := make(chan struct{})
			published := make(chan bool, 1)
			stop := laneCPreviewPublishBarrierSeam(func() <-chan struct{} {
				close(armed)
				return resume
			}, func(was bool) { published <- was })
			t.Cleanup(stop)

			// B's mint passes authentication and pauses before it publishes.
			mint := tc.mint(t, e, b)
			mintDone := make(chan laneCMintAnswer, 1)
			go func() { mintDone <- mint() }()
			select {
			case <-armed:
			case <-time.After(10 * time.Second):
				t.Fatalf("%s: the mint never reached the publish barrier", tc.name)
			}

			// A ends B, and the paused mint resumes.
			resEnd := e.browsers["aaaaaaaaaaaaaaaa"].do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
			defer resEnd.Body.Close()
			laneCRequireStatus(t, resEnd, http.StatusNoContent, "End from A while the mint is paused")
			close(resume)

			ans := <-mintDone
			require.Equal(t, http.StatusUnauthorized, ans.status,
				"%s: the resumed mint answers 401 (FR-095: a mint that authenticated before the end re-checks that store's admission before it publishes)", tc.name)
			require.NotContains(t, ans.body, "url",
				"%s: B's preview link (if one was returned) is refused: the refused mint returns no link", tc.name)

			// No grant for B exists in this store: the resumed mint published
			// nothing (the seam reports the publish outcome).
			select {
			case was := <-published:
				require.False(t, was,
					"%s: no grant for B may be published (FR-095, the zero-published-grants oracle)", tc.name)
			case <-time.After(5 * time.Second):
				t.Fatal("the seam never reported the paused mint's publish outcome")
			}
		})
	}
}
