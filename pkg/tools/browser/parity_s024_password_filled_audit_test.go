// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browser

// parity_s024_password_filled_audit_test.go — the rule "exactly one browser_password_filled entry
// for each filling the page received, also when it empties the field or
// never answers; none for a wrong site, a locked field or a non-text
// field."
//
// The oracle is that row. A fill the page RECEIVED is one the field's
// element got the value through — whether the page keeps it (filled),
// empties it again (empty), or never answers. A wrong site, a locked field
// and a non-text field are refused before anything is delivered, so they
// write no entry.
//
// The shared page set has no emptier, no-answer, locked or non-text field
// page, so this row serves its own tiny pages on 127.0.0.1 (the SSRF
// allowlist admits that host) with the field behaviours, and drives the
// real browser_type against them. The never-answers case needs a page
// whose main thread never returns from the fill script — no such page
// exists yet; that half is open.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// j4PasswordValue is the stored password; the audit entries must never
// carry it (FR-041), so the row can sweep every entry for it.
const j4PasswordValue = "j4-marker-password-Tt8z-would-leak"

// j4LoginResolver is the parity resolver with a real credential store and a
// run that may use logins — the LoginAccess the login tools need, without
// the agent loop.
type j4LoginResolver struct {
	*fixedResolver
	store *credentials.Store
}

func (r *j4LoginResolver) LoginStore() (*credentials.Store, bool, error) {
	return r.store, true, nil
}

func (r *j4LoginResolver) LoginUse(context.Context, string) tools.LoginUse {
	return tools.LoginUsable
}

func (r *j4LoginResolver) MayAskForLogin(context.Context) bool { return true }

// j4FieldServer serves ALL four field behaviours from ONE server, by path
// (the developer's correction): empty, locked and div must run on the same
// site the login is stored for — a second port is another website, and the
// right answer there is M-41, not the row-2 refusals. Any path not naming a
// behaviour serves the honest field.
func j4FieldServer(t *testing.T) *httptest.Server {
	t.Helper()
	okBody := `<input id="pw" type="password">`
	emptyBody := `<input id="pw" type="password">` +
		`<script>document.getElementById('pw').addEventListener('input', function (e) { e.target.value = ''; });</script>`
	lockedBody := `<input id="pw" type="password" readonly>`
	// A non-text element that is still visible and clickable: a bare div has
	// no rendered box, so the visible check would answer before the
	// field-kind check this row is about.
	divBody := `<div id="pw" style="width:120px;height:32px;"></div>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch {
		case strings.HasSuffix(r.URL.Path, "empty"):
			_, _ = w.Write([]byte("<!doctype html><html><body>" + emptyBody + "</body></html>"))
		case strings.HasSuffix(r.URL.Path, "locked"):
			_, _ = w.Write([]byte("<!doctype html><html><body>" + lockedBody + "</body></html>"))
		case strings.HasSuffix(r.URL.Path, "div"):
			_, _ = w.Write([]byte("<!doctype html><html><body>" + divBody + "</body></html>"))
		default:
			_, _ = w.Write([]byte("<!doctype html><html><body>" + okBody + "</body></html>"))
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// j4PasswordAuditEntries counts the browser_password_filled entries in the
// harness's audit file. The entries arrive as JSON, so every field is read
// as it arrives (map[string]any) — never as a Go []string or int.
func j4PasswordAuditEntries(t *testing.T, h *auditHarness) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, entry := range h.entries(t) {
		if entry["event"] == audit.EventBrowserPasswordFilled {
			out = append(out, entry)
		}
	}
	return out
}

// TestParity_S024_PasswordFilledAudit_CountsDeliveredFills — one entry per
// delivered fill; none for the refusals; every entry names site and label
// and never a value.
func TestParity_S024_PasswordFilledAudit_CountsDeliveredFills(t *testing.T) {
	store := credentials.NewStore(t.TempDir() + "/credentials.json")
	key := make([]byte, 32)
	for i := range key {
		key[i] = 0x71
	}
	require.NoError(t, store.UnlockWithKey(key))
	t.Cleanup(store.Close)

	home := j4FieldServer(t)
	site, err := credentials.WebsiteOf(home.URL)
	require.NoError(t, err, "fixture: the local page is a website")
	_, commitErr := store.CommitCard("j4-audit-req", "j4-audit-session", []credentials.CardValue{{
		BaseName: "j4_audit_login",
		Recipient: credentials.CardRecipient{
			Kind:        credentials.KindWebsiteLogin,
			AgentID:     "", // the parity call carries no agent id
			WorkspaceID: testWorkspaceID,
			Site:        site,
			Label:       "Main account",
			Field:       "password",
		},
		Value:    j4PasswordValue,
		Username: "j4-user",
	}}, time.Now())
	require.NoError(t, commitErr, "fixture: commit the login")

	ssrf := security.NewSSRFChecker([]string{"127.0.0.1"})
	registry := tools.NewToolRegistry()
	registerToolsForTestAs(t, registry, parityCfg(t), ssrf,
		func(mgr *BrowserManager) ManagerResolver {
			return &j4LoginResolver{fixedResolver: newFixedResolver(mgr), store: store}
		})
	auditCap := newAuditHarness(t)
	typeTool := mustGetTool(t, registry, "browser_type")
	settable, ok := typeTool.(auditLoggerSettable)
	require.True(t, ok, "browser_type takes an audit logger")
	settable.SetAuditLogger(auditCap.log)

	fillCall := func(t *testing.T, url string) *tools.ToolResult {
		t.Helper()
		parityNavigate(t, registry, url)
		return parityExec(t, registry, "browser_type", map[string]any{
			"selector":    "#pw",
			"saved_login": "password",
			"login_label": "Main account",
		})
	}
	j4Refusal := func(t *testing.T, res *tools.ToolResult, why string) string {
		t.Helper()
		require.NotNil(t, res, why)
		require.True(t, res.IsError, "%s must be refused; got success: %s", why, res.ForLLM)
		return refusalOf(t, res)
	}

	// 1. The page receives the fill and keeps it: exactly one entry.
	res := fillCall(t, home.URL+"/x")
	require.False(t, res.IsError, "the fill of the honest field must succeed; got: %s", res.ForLLM)
	require.Len(t, j4PasswordAuditEntries(t, auditCap), 1,
		"exactly one browser_password_filled entry for the delivered fill")
	first := j4PasswordAuditEntries(t, auditCap)[0]
	details, _ := first["details"].(map[string]any)
	require.Equal(t, site, details["site"], "the entry names the site")
	require.Equal(t, "Main account", details["label"], "the entry names the label")

	// 2. The page takes the value back: the fill was still delivered — one
	// MORE entry (RED today: the entry is written only when the field keeps
	// the value).
	res = fillCall(t, home.URL+"/empty")
	refusal := j4Refusal(t, res, "a page that empties the field refuses")
	require.Contains(t, refusal, "emptied the field again")
	require.Len(t, j4PasswordAuditEntries(t, auditCap), 2,
		"the page received the fill even though it emptied the field: one entry per delivered fill; got %d",
		len(j4PasswordAuditEntries(t, auditCap)))

	// 3. A locked field is refused before anything is delivered: no entry.
	res = fillCall(t, home.URL+"/locked")
	refusal = j4Refusal(t, res, "a locked field refuses")
	require.Contains(t, refusal, "can't be edited right now")
	require.Len(t, j4PasswordAuditEntries(t, auditCap), 2,
		"the locked field received nothing: no entry")

	// 4. A non-text field is refused before anything is delivered: no entry.
	res = fillCall(t, home.URL+"/div")
	refusal = j4Refusal(t, res, "a non-text field refuses")
	require.Contains(t, refusal, "not a text field")
	require.Len(t, j4PasswordAuditEntries(t, auditCap), 2,
		"the non-text field received nothing: no entry")

	// 5. A wrong site is refused before anything is delivered: no entry. The
	// stored login is for the first site; the second site's answer is M-41
	// and then the none-for-this-site message.
	elsewhere := j4FieldServer(t) // a second server is another website, as the case needs
	elsewhereSite, siteErr := credentials.WebsiteOf(elsewhere.URL)
	require.NoError(t, siteErr)
	res = fillCall(t, elsewhere.URL+"/x")
	refusal = j4Refusal(t, res, "a wrong site refuses")
	require.Contains(t, refusal, "Nothing was typed", "M-41, word for word")
	require.Contains(t, refusal, fmt.Sprintf("no login is saved for %s", elsewhereSite),
		"the none-for-this-site message names the open site")
	require.Len(t, j4PasswordAuditEntries(t, auditCap), 2,
		"the wrong site received nothing: no entry")

	// FR-041: no entry anywhere carries the password or the user name.
	for _, entry := range auditCap.entries(t) {
		blob := fmt.Sprintf("%v", entry)
		require.NotContains(t, blob, j4PasswordValue, "an audit entry never carries the password")
		require.NotContains(t, blob, "j4-user", "the user name is not the audit's business either")
	}
}
