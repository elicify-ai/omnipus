// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browser

// parity_s024_move_and_replace_j8_test.go — S-024.6, both forced cases:
// "the page moves on between check and filling; the login is replaced after
// the fill of both fields has begun (two, forced)" — type `fields` with
// user name and password — "Nothing typed on the new page; both fields are
// from the old version."
//
// The seam for both cases is LoginAccess.LoginUse of the test resolver: the fill calls it
// after the site check and the choose (the version to type is already
// fixed) and before the filling. The page's side is served by a recorder
// page: it writes every input it receives into #got, so "nothing typed" and
// "the old version's values" are the page's own words, not the tool's.
//
// Oracle: spec FR-024 row S-024.6 and FR-041 (no audit entry carries a
// value). The audit half: exactly one
// browser_password_filled entry per delivered fill, none when the password
// was never delivered.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	j8OldUser     = "j8-old-user"
	j8OldPassword = "j8-old-pass-Qk7-OLDSECRET"
	j8NewUser     = "j8-new-user"
	j8NewPassword = "j8-new-pass-Rm3-NEWSECRET"
)

// j8RecorderPage: a sign-in form whose page records every input it
// receives. Only the change event is recorded — the fill dispatches input
// and change for one value, and the record must hold one entry per field.
const j8RecorderPage = `<!doctype html><html><body>
<input id="user" type="text">
<input id="pw" type="password">
<div id="got"></div>
<script>
window.__got = [];
function j8rec(id) {
  var el = document.getElementById(id);
  if (!el) { return; }
  el.addEventListener('change', function () {
    window.__got.push(id + '=' + el.value);
    var box = document.getElementById('got');
    if (box) { box.textContent = window.__got.join('|'); }
  });
}
j8rec('user');
j8rec('pw');
</script>
</body></html>`

// j8FillServer serves the recorder page for every path. A second server is
// another website, as the move case needs.
func j8FillServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(j8RecorderPage))
	}))
	t.Cleanup(server.Close)
	return server
}

// j8ReadGot reads the page's own record on the open tab.
func j8ReadGot(t *testing.T, reg *tools.ToolRegistry) string {
	t.Helper()
	res := parityExec(t, reg, "browser_get_text", map[string]any{"selector": "#got"})
	require.False(t, res.IsError, "reading the page's own record must work; got: %s", res.ForLLM)
	text, _ := decodeJSON(t, res.ForLLM)["text"].(string)
	return text
}

// j8CommitLogin commits one website-login version under baseName.
func j8CommitLogin(t *testing.T, store *credentials.Store, req, baseName string,
	recipient credentials.CardRecipient, user, password string) {
	t.Helper()
	_, err := store.CommitCard(req, req+"-session", []credentials.CardValue{{
		BaseName: baseName, Recipient: recipient, Value: password, Username: user,
	}}, time.Now())
	require.NoError(t, err, "fixture: commit the login version for %s", recipient.Site)
}

// j8MovingResolver moves the tab inside LoginUse — the page moves on
// between the site check and the filling (the row's first given).
type j8MovingResolver struct {
	*fixedResolver
	store         *credentials.Store
	moveTo        string
	loginUseCalls atomic.Int32
	navErr        error
}

func (r *j8MovingResolver) LoginStore() (*credentials.Store, bool, error) { return r.store, true, nil }
func (r *j8MovingResolver) MayAskForLogin(context.Context) bool           { return true }

func (r *j8MovingResolver) LoginUse(ctx context.Context, reference string) tools.LoginUse {
	r.loginUseCalls.Add(1)
	scope, failure := resolveTurnScope(ctx, r, nil, "browser_type")
	if failure != nil || scope.mgr == nil {
		r.navErr = fmt.Errorf("fixture: resolveTurnScope failed: %v", failure)
		return tools.LoginUsable
	}
	tabCtx, err := scope.mgr.Session(scope.sid)
	if err != nil {
		r.navErr = err
		return tools.LoginUsable
	}
	r.navErr = runTab(tabCtx, tabStep(chromedp.Navigate(r.moveTo)))
	return tools.LoginUsable
}

// j8ReplacingResolver commits the replacement inside LoginUse — the login
// is replaced while the fill is running (the row's second given). The seam
// position is the earliest a replacement can observably land, and it covers
// the whole window a mixing defect could read from: the new version is the
// store's current one before either field is typed, so any re-read of the
// current version between or within the fields puts the new password into
// the second field and turns the row red.
type j8ReplacingResolver struct {
	*fixedResolver
	store         *credentials.Store
	recipient     credentials.CardRecipient
	baseName      string
	replaceUser   string
	replaceValue  string
	loginUseCalls atomic.Int32
	commitErr     error
}

func (r *j8ReplacingResolver) LoginStore() (*credentials.Store, bool, error) {
	return r.store, true, nil
}

func (r *j8ReplacingResolver) MayAskForLogin(context.Context) bool { return true }

func (r *j8ReplacingResolver) LoginUse(ctx context.Context, reference string) tools.LoginUse {
	r.loginUseCalls.Add(1)
	_, r.commitErr = r.store.CommitCard("j8-replace-req-2", "j8-replace-session",
		[]credentials.CardValue{{
			BaseName: r.baseName, Recipient: r.recipient, Value: r.replaceValue, Username: r.replaceUser,
		}}, time.Now())
	return tools.LoginUsable
}

// j8TwoFieldFill types user name and password of the saved login, the row's
// "type fields with user name and password".
func j8TwoFieldFill(t *testing.T, reg *tools.ToolRegistry, pageURL string) *tools.ToolResult {
	t.Helper()
	parityNavigate(t, reg, pageURL)
	return parityExec(t, reg, "browser_type", map[string]any{
		"fields": []any{
			map[string]any{"selector": "#user", "saved_login": "username"},
			map[string]any{"selector": "#pw", "saved_login": "password"},
		},
		"login_label": "Main account",
	})
}

// TestParity_S024_6_MoveBetweenCheckAndFill_NothingTyped — the page moves
// on between check and filling: nothing is typed on the new page, the
// second field is not tried, and no fill counts as delivered.
func TestParity_S024_6_MoveBetweenCheckAndFill_NothingTyped(t *testing.T) {
	store := j6UnlockStore(t)
	fillSite := j8FillServer(t)
	moveSite := j8FillServer(t) // a second server is another website
	site, siteErr := credentials.WebsiteOf(fillSite.URL)
	require.NoError(t, siteErr)
	j8CommitLogin(t, store, "j8-move-req", "j8_move_login", credentials.CardRecipient{
		Kind: credentials.KindWebsiteLogin, AgentID: "", WorkspaceID: testWorkspaceID,
		Site: site, Label: "Main account", Field: "password",
	}, j8OldUser, j8OldPassword)

	ssrf := security.NewSSRFChecker([]string{"127.0.0.1"})
	registry := tools.NewToolRegistry()
	var resolver *j8MovingResolver
	registerToolsForTestAs(t, registry, parityCfg(t), ssrf,
		func(mgr *BrowserManager) ManagerResolver {
			resolver = &j8MovingResolver{
				fixedResolver: newFixedResolver(mgr), store: store, moveTo: moveSite.URL + "/x",
			}
			return resolver
		})
	auditCap := newAuditHarness(t)
	settable, ok := mustGetTool(t, registry, "browser_type").(auditLoggerSettable)
	require.True(t, ok, "browser_type takes an audit logger")
	settable.SetAuditLogger(auditCap.log)

	res := j8TwoFieldFill(t, registry, fillSite.URL+"/form")

	// Fixture self-checks: the hook ran exactly once and its navigation
	// succeeded — a red below is the row's oracle, never a broken hook.
	require.Equal(t, int32(1), resolver.loginUseCalls.Load(),
		"one version is chosen per fill run: the seam fires once, between check and filling")
	require.NoError(t, resolver.navErr, "fixture: the forced navigation must succeed")

	require.True(t, res.IsError, "the fill ends in an error on the moved page; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "field 2", "the error lists the second field")
	require.Contains(t, res.ForLLM, "not tried",
		"the second field is not tried: the fill stops at the first failure")

	// S-024.6's own words: nothing typed on the new page. The page records
	// every input it receives into #got — empty means it received nothing.
	got := j8ReadGot(t, registry)
	require.Empty(t, got, "nothing may be typed on the page the tab moved to; the page recorded: %q", got)

	require.Equal(t, 0, j5CountEvents(t, auditCap, audit.EventBrowserPasswordFilled),
		"the password was never delivered: no browser_password_filled entry")
}

// TestParity_S024_6_LoginReplacedDuringFill_BothFieldsFromOldVersion — the
// login is replaced while the fill runs: both fields are from the old
// version, the fill never mixes, and the delivered fill is audited once.
func TestParity_S024_6_LoginReplacedDuringFill_BothFieldsFromOldVersion(t *testing.T) {
	store := j6UnlockStore(t)
	form := j8FillServer(t)
	site, siteErr := credentials.WebsiteOf(form.URL)
	require.NoError(t, siteErr)
	recipient := credentials.CardRecipient{
		Kind: credentials.KindWebsiteLogin, AgentID: "", WorkspaceID: testWorkspaceID,
		Site: site, Label: "Main account", Field: "password",
	}
	j8CommitLogin(t, store, "j8-replace-req-1", "j8_replace_login", recipient, j8OldUser, j8OldPassword)

	ssrf := security.NewSSRFChecker([]string{"127.0.0.1"})
	registry := tools.NewToolRegistry()
	var resolver *j8ReplacingResolver
	registerToolsForTestAs(t, registry, parityCfg(t), ssrf,
		func(mgr *BrowserManager) ManagerResolver {
			resolver = &j8ReplacingResolver{
				fixedResolver: newFixedResolver(mgr), store: store, recipient: recipient,
				baseName: "j8_replace_login", replaceUser: j8NewUser, replaceValue: j8NewPassword,
			}
			return resolver
		})
	auditCap := newAuditHarness(t)
	settable, ok := mustGetTool(t, registry, "browser_type").(auditLoggerSettable)
	require.True(t, ok, "browser_type takes an audit logger")
	settable.SetAuditLogger(auditCap.log)

	res := j8TwoFieldFill(t, registry, form.URL+"/form")

	// Fixture self-checks.
	require.Equal(t, int32(1), resolver.loginUseCalls.Load(),
		"one version is chosen per fill run: the seam fires once")
	require.NoError(t, resolver.commitErr, "fixture: the forced replacement must commit")

	require.False(t, res.IsError, "the fill itself succeeds; got: %s", res.ForLLM)
	fieldsList, fieldsOK := decodeJSON(t, res.ForLLM)["fields"].([]any)
	require.True(t, fieldsOK, "the result lists the fields; got: %s", res.ForLLM)
	require.Len(t, fieldsList, 2, "both fields were attempted")
	for i, f := range fieldsList {
		entry, entryOK := f.(map[string]any)
		require.True(t, entryOK, "field %d of the result is an object", i+1)
		require.Equal(t, "filled", entry["state"], "field %d was delivered", i+1)
	}

	// The row's own words: both fields are from the old version — the one
	// the site check chose, never a mix with the replacement.
	got := j8ReadGot(t, registry)
	require.Equal(t, "user="+j8OldUser+"|pw="+j8OldPassword, got,
		"both fields carry the old version's values, in fill order; the page recorded: %q", got)

	// The store's current version is the replacement; the old one is
	// superseded but still readable under its own reference — that is what
	// the fill typed from.
	all, invErr := store.CurrentWebsiteLogins(testWorkspaceID, "")
	require.NoError(t, invErr)
	require.Len(t, all, 1, "only the current version is in the inventory")
	require.Equal(t, "j8_replace_login.v2", all[0].Reference, "the replacement is the current version")
	require.Equal(t, j8NewUser, all[0].Secret.Username)
	old, getErr := store.Get("j8_replace_login.v1")
	require.NoError(t, getErr)
	require.Equal(t, j8OldPassword, old)

	// Exactly one delivered fill, naming the site and the label.
	entries := j4PasswordAuditEntries(t, auditCap)
	require.Len(t, entries, 1, "exactly one browser_password_filled entry for the delivered fill")
	details, detailsOK := entries[0]["details"].(map[string]any)
	require.True(t, detailsOK, "the audit entry carries its details object")
	require.Equal(t, site, details["site"], "the entry names the site")
	require.Equal(t, "Main account", details["label"], "the entry names the label")

	// FR-041: no audit entry carries a value, old or new.
	for _, entry := range auditCap.entries(t) {
		blob := fmt.Sprintf("%v", entry)
		require.NotContains(t, blob, j8OldPassword, "an audit entry never carries a password")
		require.NotContains(t, blob, j8NewPassword, "an audit entry never carries a password")
		require.NotContains(t, blob, j8OldUser, "the user name is not the audit's business either")
		require.NotContains(t, blob, j8NewUser, "the user name is not the audit's business either")
	}
}
