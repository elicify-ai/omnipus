// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, #1519 lane C) — order 15:
// TestBrowserSessions_EndRevokesPreviewGrants. Every way a sign-in ends
// revokes the preview grants that sign-in minted, in all three grant stores
// (Library tokens, mail HTML tokens, mail attachment tokens); a preview mint
// racing the end is refused (FR-092, FR-095 item 6).
//
// RED author: qa-lead. Oracles: the scenario outline "Every way a sign-in
// ends revokes its preview links" (a fresh request to each of B's links is
// refused exactly as an unknown preview token is refused today; A's Library
// preview still serves; the password-change row inverts the positive
// control), the scenario "A preview mint racing the end is refused", FR-092,
// FR-095. Expected outcomes come from the scenarios, never from the code.

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// bsMintLibraryPreview mints one Library file preview for jar's sign-in and
// returns the token. The workspace is created through the real route and the
// document written into its real work tree first.
func bsMintLibraryPreview(t *testing.T, f *bsFixture, jar *bsJar, wsID, name string) string {
	t.Helper()
	doc := filepath.Join(workspace.WorkDir(f.home, wsID), name+".html")
	require.NoError(t, os.MkdirAll(filepath.Dir(doc), 0o755))
	require.NoError(t, os.WriteFile(doc, []byte("<html><body>"+name+"</body></html>"), 0o644))

	rec := f.do(http.MethodPost, "/api/v1/library/preview-token", jar,
		`{"workspace_id":"`+wsID+`","path":"`+name+`.html","scope":"file"}`, nil, true)
	require.Equalf(t, http.StatusOK, rec.Code, "minting a Library preview must succeed (got %d: %s)",
		rec.Code, rec.Body.String())
	body := bsDecodeJSON(t, rec)
	token, _ := body["token"].(string)
	require.Len(t, token, 43, "the token is 43 base64url characters (FR-003h)")
	return token
}

// bsLibraryServeStatus requests a Library preview token through the serving
// prefix and returns the status code.
func bsLibraryServeStatus(f *bsFixture, token string) int {
	f.t.Helper()
	rec := f.do(http.MethodGet, "/library-preview/"+token, nil, "", nil, false)
	return rec.Code
}

// TestBrowserSessions_EndRevokesPreviewGrants drives the scenario outline per
// cause. B mints a Library preview (the one store the httptest fixture can
// drive end to end); A mints its own as the positive control; the cause ends
// B; B's token is then refused exactly as an unknown token is refused, and
// A's still serves.
func TestBrowserSessions_EndRevokesPreviewGrants(t *testing.T) {
	newWorkspace := func(t *testing.T, f *bsFixture, jar *bsJar, name string) string {
		t.Helper()
		rec := f.do(http.MethodPost, "/api/v1/workspaces", jar, `{"name":"`+name+`"}`, nil, true)
		require.Equalf(t, http.StatusOK, rec.Code, "creating the workspace must succeed (got %d: %s)",
			rec.Code, rec.Body.String())
		body := bsDecodeJSON(t, rec)
		id, _ := body["id"].(string)
		require.NotEmpty(t, id, "the created workspace carries its id")
		return id
	}

	// unknownStatus is the calibration: how the serving prefix refuses a
	// token that was never minted. Revocation must answer exactly this.
	unknownStatus := func(t *testing.T, f *bsFixture) int {
		t.Helper()
		st := bsLibraryServeStatus(f, "calibration-unknown-token-43chars-aaaaaaaaaaaaaaaaaaaaa")
		require.NotEqual(t, http.StatusOK, st, "instrument: an unknown token is not served")
		return st
	}

	causes := []struct {
		name string
		fire func(t *testing.T, f *bsFixture, a, b *bsJar, wsID string)
		// invertControl: the password change ends EVERY sign-in, so A's
		// preview is refused too (the scenario's stated exception).
		invertControl bool
	}{
		{
			name: "End from browser A",
			fire: func(t *testing.T, f *bsFixture, a, b *bsJar, wsID string) {
				require.Equal(t, http.StatusNoContent,
					f.do(http.MethodDelete, bsEndPath(bsSessionID(b.Session)), a, "", nil, true).Code)
			},
		},
		{
			name: "Sign out other browsers from A",
			fire: func(t *testing.T, f *bsFixture, a, b *bsJar, wsID string) {
				require.Equal(t, http.StatusOK,
					f.do(http.MethodPost, bsOthersPath, a, "", nil, true).Code)
			},
		},
		{
			name: "Sign out on B",
			fire: func(t *testing.T, f *bsFixture, a, b *bsJar, wsID string) {
				require.Equal(t, http.StatusNoContent,
					f.do(http.MethodPost, "/api/v1/auth/logout", b, "", nil, true).Code)
			},
		},
		{
			name:          "password change on A",
			invertControl: true,
			fire: func(t *testing.T, f *bsFixture, a, b *bsJar, wsID string) {
				t.Cleanup(config.SetEdition(config.EditionCore)) // local mode, pinned
				require.Equal(t, http.StatusOK,
					f.do(http.MethodPost, "/api/v1/auth/change-password", a,
						`{"current_password":"`+bsPassword+`","new_password":"BS-NewPassw0rd-2"}`, nil, true).Code)
			},
		},
		{
			name: "eviction by an 11th sign-in",
			fire: func(t *testing.T, f *bsFixture, a, b *bsJar, wsID string) {
				// B signed in first and minted first, so after eight fillers
				// and an 11th sign-in B is the sign-in used longest ago.
				for i := 0; i < 8; i++ {
					rec := f.tryLogin(bsUsername, bsPassword, "evict-filler/1.0")
					require.Equal(t, http.StatusOK, rec.Code)
				}
				eleventh := f.login("")
				bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, eleventh, "", nil, false),
					"the 11th sign-in is live")
			},
		},
	}

	for _, cause := range causes {
		t.Run(cause.name, func(t *testing.T) {
			f := newBSFixture(t)
			b := f.login(bsChromeUA)
			a := f.login(bsSafariUA)
			wsID := newWorkspace(t, f, a, "Preview Workspace")

			bToken := bsMintLibraryPreview(t, f, b, wsID, "b-doc")
			aToken := bsMintLibraryPreview(t, f, a, wsID, "a-doc")
			require.Equal(t, http.StatusOK, bsLibraryServeStatus(f, bToken),
				"instrument: B's preview serves before the end")
			require.Equal(t, http.StatusOK, bsLibraryServeStatus(f, aToken),
				"instrument: A's preview serves before the end")
			unknown := unknownStatus(t, f)

			cause.fire(t, f, a, b, wsID)

			require.Equal(t, unknown, bsLibraryServeStatus(f, bToken),
				"B's preview link is refused exactly as an unknown preview token is refused today")
			if cause.invertControl {
				require.Equal(t, unknown, bsLibraryServeStatus(f, aToken),
					"the password change ends every sign-in: A's preview is refused too (the inverted control)")
			} else {
				require.Equal(t, http.StatusOK, bsLibraryServeStatus(f, aToken),
					"A's Library preview still serves (positive control)")
			}
		})
	}

	// Expiry needs the sign-in to reach issued_at + 24 h while its socketless
	// grants stay live — only a controlled clock reaches that instant. The
	// expiry check closes sockets at least once a second; grant revocation at
	// expiry rides the same moment. BLOCKED, never skipped: required by the
	// scenario outline's expiry cause / D-5.
	t.Run("expiry at 24 h", func(t *testing.T) {
		t.Fatal("BLOCKED: controlled-clock seam for the sign-in store not implemented — " +
			"required by the expiry cause of 'Every way a sign-in ends revokes its preview links' (order 15)")
	})

	// The mail stores cannot be minted in this fixture: both mail mints
	// resolve a real mail integration for the agent/workspace pair
	// (mailPairClient), and no provider exists in an httptest fixture. The
	// rows stay loud until a mail test double exists. BLOCKED, never skipped.
	t.Run("mail HTML preview store", func(t *testing.T) {
		t.Fatal("BLOCKED: mail pair client test double not implemented — the mail HTML mint needs a resolved mail integration, " +
			"required by 'Every way a sign-in ends revokes its preview links' (three stores; order 15)")
	})
	t.Run("mail attachment preview store", func(t *testing.T) {
		t.Fatal("BLOCKED: mail pair client test double (plus a stored message) not implemented — the attachment mint reads a real message, " +
			"required by 'Every way a sign-in ends revokes its preview links' (three stores; order 15)")
	})

	// A preview mint racing the end: B's mint passed authentication and is
	// paused at a barrier before it publishes the grant; A ends B; the mint
	// resumes and must be refused with no grant published. Pausing inside the
	// handler needs the barrier seam. BLOCKED, never skipped: required by
	// FR-095 item 6 / order 15.
	t.Run("a preview mint racing the end is refused", func(t *testing.T) {
		t.Fatal("BLOCKED: grant-store barrier seam (pause a mint between authentication and publish) not implemented — " +
			"required by the scenario 'A preview mint racing the end is refused' (order 15)")
	})
}
