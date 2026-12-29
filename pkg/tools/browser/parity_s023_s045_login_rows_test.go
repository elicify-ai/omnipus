// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browser

// parity_s023_s045_login_rows_test.go — the acceptance rows of FR-023 and
// FR-045 that no other test carries:
//
//   - S-023.5 — agent B cannot load or even list agent A's saved login:
//     M-61, and nothing in B's list (a saved login belongs to one agent in
//     one workspace).
//   - S-024.14 — the encrypted store is locked: M-57, nothing typed.
//   - S-051.19 — a helper of the task types no login even when approved:
//     M-76, word for word, nothing typed (the gate decision itself is
//     pkg/tools/task_logins_test.go).
//   - S-045.1 — the audit kinds of saving, loading and deleting a login
//     (browser_login_saved / _loaded / _deleted), each with the site and the
//     login's name, never a value; the filling kind
//     (browser_password_filled) is
//     TestParity_S024_PasswordFilledAudit_CountsDeliveredFills.
//
// Everything runs on the real Chrome the parity fixture finds (fail, never
// skip) against the tiny pages of the S-024 file. Expected values are the
// spec's exact M-texts and audit kinds.

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// j5CountEvents counts the entries of one event kind in the harness's file.
func j5CountEvents(t *testing.T, h *auditHarness, event string) int {
	t.Helper()
	count := 0
	for _, entry := range h.entries(t) {
		if entry["event"] == event {
			count++
		}
	}
	return count
}

// j5UnlockStore opens the row's store with a fixed key.
func j5UnlockStore(t *testing.T) *credentials.Store {
	t.Helper()
	store := credentials.NewStore(t.TempDir() + "/credentials.json")
	key := make([]byte, 32)
	for i := range key {
		key[i] = 0x72
	}
	require.NoError(t, store.UnlockWithKey(key))
	t.Cleanup(store.Close)
	return store
}

// j5SaveLoginNamed seeds a SAVED LOGIN (the browser_login storage: cookies
// and local storage) for agentID under an explicit name.
func j5SaveLoginNamed(t *testing.T, store *credentials.Store, agentID, name string) {
	t.Helper()
	replaced, err := credentials.NewSavedLogins(store).Save(testWorkspaceID, agentID, credentials.SavedLogin{
		Name:    name,
		Sites:   []string{"https://shop.example"},
		SavedAt: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC),
	}, []byte(name+"-saved-state"))
	require.NoError(t, err, "fixture: save the login %q", name)
	require.False(t, replaced, "fixture: the first save of %q replaces nothing", name)
}

// j5ExecAsAgent runs a tool the way an agent's call arrives, stamped with
// that agent's id.
func j5ExecAsAgent(t *testing.T, reg *tools.ToolRegistry, agentID, name string, args map[string]any) *tools.ToolResult {
	t.Helper()
	ctx := tools.WithAgentID(parityAgentCtx(context.Background(), paritySessionKey, parityOwner, parityTurnID), agentID)
	return reg.ExecuteWithContext(ctx, name, args, "", "", nil)
}

// j5LoginRegistry registers the browser tools against a resolver whose store
// and per-call answers the rows set, and returns the registry and the audit
// harness wired into browser_login and browser_type.
func j5LoginRegistry(t *testing.T, store *credentials.Store, use tools.LoginUse, mayAsk bool) (*tools.ToolRegistry, *auditHarness) {
	t.Helper()
	// The spec's test setup serves the main site on localhost (spec "the
	// page server": main site localhost, second site 127.0.0.1), so the
	// address rules of this registry allow both spellings of the loopback —
	// the operator's own AllowInternal mechanism, not a weaker check.
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost"})
	registry := tools.NewToolRegistry()
	registerToolsForTestAs(t, registry, parityCfg(t), ssrf,
		func(mgr *BrowserManager) ManagerResolver {
			return &j5LoginResolver{fixedResolver: newFixedResolver(mgr), store: store, use: use, mayAsk: mayAsk}
		})
	audits := newAuditHarness(t)
	for _, name := range []string{"browser_login", "browser_type"} {
		settable, ok := mustGetTool(t, registry, name).(auditLoggerSettable)
		require.True(t, ok, "%s takes an audit logger", name)
		settable.SetAuditLogger(audits.log)
	}
	return registry, audits
}

// j5LoginResolver is the j4LoginResolver with per-row LoginUse and may-ask
// answers.
type j5LoginResolver struct {
	*fixedResolver
	store  *credentials.Store
	use    tools.LoginUse
	mayAsk bool
}

func (r *j5LoginResolver) LoginStore() (*credentials.Store, bool, error) {
	return r.store, true, nil
}

func (r *j5LoginResolver) LoginUse(context.Context, string) tools.LoginUse { return r.use }

func (r *j5LoginResolver) MayAskForLogin(context.Context) bool { return r.mayAsk }

// TestParity_S023_5_AgentB_CannotLoadOrList_AgentsLogin — M-61: "there is no
// saved login named "<name>" for you here." — and B's list does not contain
// A's login.
func TestParity_S023_5_AgentB_CannotLoadOrList_AgentsLogin(t *testing.T) {
	store := j5UnlockStore(t)
	registry, _ := j5LoginRegistry(t, store, tools.LoginUsable, true)
	j5SaveLoginNamed(t, store, "agent-a", "shop")

	// Positive control: agent A's login reads back under its name.
	got, _, err := credentials.NewSavedLogins(store).Read(testWorkspaceID, "agent-a", "shop")
	require.NoError(t, err, "positive control: agent A's login is in the store")
	require.Equal(t, "shop", got.Name)

	// Agent B loads by that name: M-61, word for word.
	res := j5ExecAsAgent(t, registry, "agent-b", "browser_login",
		map[string]any{"action": "load", "name": "shop"})
	require.NotNil(t, res)
	require.True(t, res.IsError, "agent B cannot load agent A's login")
	require.Contains(t, refusalOf(t, res), "there is no saved login named \"shop\" for you here.", "M-61, word for word")

	// And B's list does not contain it.
	res = j5ExecAsAgent(t, registry, "agent-b", "browser_login", map[string]any{"action": "list"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the list answers; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "shop", "B's list never carries A's login")
}

// j5LockedResolver is the resolver of an install whose encrypted store is
// locked: LoginStore reports credentials.ErrStoreLocked, the way
// pkg/agent's agentLoopBrowserResolver does through CardSecretStore.
type j5LockedResolver struct {
	*fixedResolver
}

func (r *j5LockedResolver) LoginStore() (*credentials.Store, bool, error) {
	return nil, false, credentials.ErrStoreLocked
}

func (r *j5LockedResolver) LoginUse(context.Context, string) tools.LoginUse {
	return tools.LoginUsable
}

func (r *j5LockedResolver) MayAskForLogin(context.Context) bool { return true }

// TestParity_S024_14_LockedStore_M57 — M-57 with the locked word, and
// nothing typed.
func TestParity_S024_14_LockedStore_M57(t *testing.T) {
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1"})
	registry := tools.NewToolRegistry()
	registerToolsForTestAs(t, registry, parityCfg(t), ssrf,
		func(mgr *BrowserManager) ManagerResolver {
			return &j5LockedResolver{fixedResolver: newFixedResolver(mgr)}
		})

	home := j4FieldServer(t)
	parityNavigate(t, registry, home.URL+"/x")
	res := parityExec(t, registry, "browser_type", map[string]any{
		"selector": "#pw", "saved_login": "password", "login_label": "Main account",
	})
	require.NotNil(t, res)
	require.True(t, res.IsError, "the locked store refuses")
	require.Contains(t, refusalOf(t, res),
		"the store for saved logins is not available (locked). Nothing was typed.", "M-57, word for word")
}

// TestParity_S051_19_Helper_TypesNoLogin_M76 — M-76 word for word; nothing
// typed. The gate decision (LoginNotForHelper) is pkg/tools'
// TestLoginUseForRun_Gate; this row carries the tool's refusal text.
func TestParity_S051_19_Helper_TypesNoLogin_M76(t *testing.T) {
	store := j5UnlockStore(t)
	registry, auditCap := j5LoginRegistry(t, store, tools.LoginNotForHelper, true)
	home := j4FieldServer(t)
	// The login belongs to the open page's site: M-76 is the helper gate,
	// and the site check (M-41) must pass before it can fire.
	site, err := credentials.WebsiteOf(home.URL)
	require.NoError(t, err)
	receipt, commitErr := store.CommitCard("j5-m76-req", "j5-m76-session", []credentials.CardValue{{
		BaseName: "j5_m76_login",
		Recipient: credentials.CardRecipient{
			Kind: credentials.KindWebsiteLogin, AgentID: "", WorkspaceID: testWorkspaceID,
			Site: site, Label: "Main account", Field: "password",
		},
		Value:    "j5-approved-pw-Pp4q",
		Username: "j5-user",
	}}, time.Now())
	require.NoError(t, commitErr, "fixture: commit the approved login")
	require.NotEmpty(t, receipt.References)

	parityNavigate(t, registry, home.URL+"/x")
	res := parityExec(t, registry, "browser_type", map[string]any{
		"selector": "#pw", "saved_login": "password", "login_label": "Main account",
	})
	require.NotNil(t, res)
	require.True(t, res.IsError, "the helper is refused")
	require.Contains(t, refusalOf(t, res),
		"the login \"Main account\" for "+site+" can only be used by the task's own agent, not by a helper, so nothing was typed. "+
			"Report this to the agent that started you; it can sign in itself.", "M-76, word for word")
	require.Equal(t, 0, j5CountEvents(t, auditCap, audit.EventBrowserPasswordFilled),
		"nothing was typed: no password-filled entry")
}

// TestParity_S045_1_LoginAuditKinds — saving, loading and deleting a login
// write browser_login_saved / _loaded / _deleted with the site and the
// login's name, and never a value.
func TestParity_S045_1_LoginAuditKinds(t *testing.T) {
	store := j5UnlockStore(t)
	registry, auditCap := j5LoginRegistry(t, store, tools.LoginUsable, true)

	home := j4FieldServer(t)
	site, siteErr := credentials.WebsiteOf(home.URL)
	require.NoError(t, siteErr)

	// save: the browser_login action save on the page's site, called by a
	// named agent (the storage belongs to one agent in one workspace).
	parityNavigate(t, registry, home.URL+"/x")
	res := j5ExecAsAgent(t, registry, "agent-a", "browser_login", map[string]any{"action": "save", "name": "shop"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "save succeeds; got: %s", res.ForLLM)
	require.Equal(t, 1, j5CountEvents(t, auditCap, audit.EventBrowserLoginSaved),
		"exactly one browser_login_saved entry")

	// load: the saved state is put back.
	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login", map[string]any{"action": "load", "name": "shop"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "load succeeds; got: %s", res.ForLLM)
	require.Equal(t, 1, j5CountEvents(t, auditCap, audit.EventBrowserLoginLoaded),
		"exactly one browser_login_loaded entry")

	// delete: the stored copy is removed.
	res = j5ExecAsAgent(t, registry, "agent-a", "browser_login", map[string]any{"action": "delete", "name": "shop"})
	require.NotNil(t, res, "delete answers")
	require.Equal(t, 1, j5CountEvents(t, auditCap, audit.EventBrowserLoginDeleted),
		"exactly one browser_login_deleted entry")

	// Every entry of the three kinds names the site and the name, and no
	// entry carries a value (FR-041/FR-045).
	for _, event := range []string{audit.EventBrowserLoginSaved, audit.EventBrowserLoginLoaded, audit.EventBrowserLoginDeleted} {
		for _, entry := range auditCap.entries(t) {
			if entry["event"] != event {
				continue
			}
			details, _ := entry["details"].(map[string]any)
			require.Equal(t, site, details["site"], "%s names the site", event)
			require.Equal(t, "shop", details["name"], "%s names the login", event)
			require.NotContains(t, fmt.Sprintf("%v", entry), "shop-saved-state",
				"an audit entry never carries stored state: %v", entry)
		}
	}
}
