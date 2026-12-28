// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// website_login_recovery_j4_test.go — the boot-recovery half of the deletion
// guarantee (FR-024: "Deleting the agent or the workspace deletes both
// logins"), through the mechanism the program has: start-up recovery removes a
// gone agent through packageRecoveryOps
// (rest_packages_recovery.go) — RemovePublished for an agent an unfinished
// import published, RemoveAgentGuarded for a person undo under the guard —
// and both hand the agent to the login cleanup (loginCleanup ->
// sysagent/tools.WebsiteLoginCleanup), which deletes the website logins AND
// the saved browser logins (credentials.NewSavedLogins().RemoveAll) with it.
//
// An earlier test in
// pkg/secretrequest drove the cards' Recover() for this, which never touches
// website logins — that search is gone, and the row moved to the package
// recovery it actually rides on. Expected values: after an agent is deleted,
// SavedLogins.Read of each of its logins returns ErrNoSavedLogin in EVERY
// workspace, and other agents' logins still load.

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
)

// j4RecoverySite is the site both of the ghost agents' logins are bound to.
const j4RecoverySite = "https://ghost.example"

const (
	j4RecoveryLoginName = "Portal"
	j4KeeperAgentID     = "j4-keeper-agent"
)

// j4RecoveryOps builds packageRecoveryOps as recoverImportsPass wires it for
// pass 1 (rest_packages_recovery.go): the fixture's home and config, the
// unlocked credential store in hostDeps (what loginCleanup reads), and the
// same session-store closure the running pass uses.
func j4RecoveryOps(f *j1GatewayFixture) *packageRecoveryOps {
	cfg := f.api.agentLoop.GetConfig()
	return &packageRecoveryOps{
		pass: 1,
		home: f.api.homePath,
		cfg:  cfg,
		hostDeps: packageHostDeps{
			home:       f.api.homePath,
			configPath: f.api.configPath(),
			config:     func() *config.Config { return f.api.agentLoop.GetConfig() },
			creds:      f.store,
		},
		sessions: func() (systools.AgentSessionStore, error) {
			if store := f.api.deleteCascadeStore(); store != nil {
				return store, nil
			}
			return nil, errors.New("no live session store")
		},
	}
}

// j4SaveSavedLogin seeds one saved browser login through the real storage API
// (what browser_login "save" calls), with a content that names its owner so
// the survival asserts can tell copies apart.
func j4SaveSavedLogin(t *testing.T, store *credentials.Store, wsID, agentID string) {
	t.Helper()
	replaced, err := credentials.NewSavedLogins(store).Save(wsID, agentID, credentials.SavedLogin{
		Name:    j4RecoveryLoginName,
		Sites:   []string{j4RecoverySite},
		SavedAt: time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC),
	}, []byte(j4RecoveryLoginName+"-cookies-for-"+agentID+"-in-"+wsID))
	require.NoError(t, err, "fixture: save the login of %s in %s", agentID, wsID)
	require.False(t, replaced, "fixture: the first save in %s replaces nothing", wsID)
}

// j4CommitWebsiteLogin commits one website login of agentID in wsID through
// the real card commit the submit path uses.
func j4CommitWebsiteLogin(t *testing.T, store *credentials.Store, requestID, agentID, wsID string) {
	t.Helper()
	_, err := store.CommitCard(requestID, "j4-recovery-session", []credentials.CardValue{{
		BaseName: "j4_recovery_login_" + agentID + "_" + wsID,
		Recipient: credentials.CardRecipient{
			Kind:        credentials.KindWebsiteLogin,
			AgentID:     agentID,
			WorkspaceID: wsID,
			Site:        j4RecoverySite,
			Label:       "Ghost login " + wsID,
			Field:       "password",
		},
		Value: "j4-recovery-password-Qk3p-would-leak",
	}}, time.Now())
	require.NoError(t, err, "fixture: commit the website login of %s in %s", agentID, wsID)
}

// j4WebsiteLoginRefsByAgent lists the store's website login references by
// their owner agent.
func j4WebsiteLoginRefsByAgent(t *testing.T, store *credentials.Store) map[string][]string {
	t.Helper()
	inventory, err := store.CardInventory()
	require.NoError(t, err)
	refs := map[string][]string{}
	for _, entry := range inventory {
		if entry.Secret.Recipient.Kind == credentials.KindWebsiteLogin {
			refs[entry.Secret.Recipient.AgentID] = append(refs[entry.Secret.Recipient.AgentID], entry.Reference)
		}
	}
	return refs
}

// j4RequireSavedLoginsGone asserts the agent's saved logins are unreadable in
// every workspace given (Read: ErrNoSavedLogin, nothing returned) and
// unlisted there.
func j4RequireSavedLoginsGone(t *testing.T, store *credentials.Store, agentID string, workspaces []string) {
	t.Helper()
	logins := credentials.NewSavedLogins(store)
	for _, ws := range workspaces {
		remaining, err := logins.List(ws, agentID)
		require.NoError(t, err)
		require.Empty(t, remaining, "the saved logins of %s are gone from %s; list=%v", agentID, ws, remaining)
		got, contents, err := logins.Read(ws, agentID, j4RecoveryLoginName)
		require.ErrorIs(t, err, credentials.ErrNoSavedLogin,
			"the saved login of %s is unreadable in %s", agentID, ws)
		require.Empty(t, got.Name, "no login record comes back with the error")
		require.Empty(t, contents, "no contents come back with the error")
	}
}

// TestWebsiteLogin_BootRecovery_DeletesDeletedAgentsLogins — the row that was
// red before start-up recovery removed the logins. Recovery's two removals are
// driven the way
// omnpkg.RecoverImports drives them: RemovePublished for the import-published
// agent, RemoveAgentGuarded at the approved revision for the person-undo
// agent. Each ghost holds a saved login in TWO workspaces and a website
// login; a keeper agent's logins must all survive.
func TestWebsiteLogin_BootRecovery_DeletesDeletedAgentsLogins(t *testing.T) {
	f := j1NewGatewayFixture(t)
	published := f.j1CreateDeletableAgent(t)
	guarded := f.j1CreateDeletableAgent(t)
	require.NotEqual(t, published.Id, guarded.Id, "fixture: two distinct agents")
	ws2 := createWorkspaceViaAPI(t, f.api, "J4 Recovery Second Workspace", "")
	allWorkspaces := []string{"ws-j1", ws2}

	for _, owner := range []string{published.Id, guarded.Id} {
		j4SaveSavedLogin(t, f.store, "ws-j1", owner)
		j4SaveSavedLogin(t, f.store, ws2, owner)
		j4CommitWebsiteLogin(t, f.store, "j4-recovery-req-"+owner, owner, "ws-j1")
	}
	j4SaveSavedLogin(t, f.store, "ws-j1", j4KeeperAgentID)
	j4CommitWebsiteLogin(t, f.store, "j4-recovery-req-keeper", j4KeeperAgentID, "ws-j1")

	// Positive control first: every login reads back before
	// recovery, or the gone-checks below pass vacuously.
	pre, preContents, err := credentials.NewSavedLogins(f.store).Read(ws2, published.Id, j4RecoveryLoginName)
	require.NoError(t, err, "positive control: the login reads before recovery")
	require.Equal(t, j4RecoveryLoginName, pre.Name)
	require.Equal(t, j4RecoveryLoginName+"-cookies-for-"+published.Id+"-in-"+ws2, string(preContents))
	keeperPre, err := credentials.NewSavedLogins(f.store).List("ws-j1", j4KeeperAgentID)
	require.NoError(t, err)
	require.Len(t, keeperPre, 1, "positive control: the keeper's login is listed")
	refsPre := j4WebsiteLoginRefsByAgent(t, f.store)
	require.Len(t, refsPre[published.Id], 1, "positive control: the published agent's website login is in the store")
	require.Len(t, refsPre[guarded.Id], 1, "positive control: the guarded agent's website login is in the store")
	require.Len(t, refsPre[j4KeeperAgentID], 1, "positive control: the keeper's website login is in the store")

	ops := j4RecoveryOps(f)

	// The import-published agent: recovery removes it through the landed
	// delete cascade, login cleanup included.
	require.NoError(t, ops.RemovePublished(published.Id), "recovery removes the published agent")
	// The person-undo agent: recovery removes it under the undo guard, at the
	// revision recovery approved; the check accepts what is live (recovery
	// runs before the roster, nothing else can have changed it).
	require.NoError(t, ops.RemoveAgentGuarded(guarded.Id, guarded.Revision,
		func(omnpkg.UndoParts) error { return nil }), "recovery removes the guarded agent")

	j4RequireSavedLoginsGone(t, f.store, published.Id, allWorkspaces)
	j4RequireSavedLoginsGone(t, f.store, guarded.Id, allWorkspaces)

	// Other agents' logins still load — exact content, not a presence check.
	kept, keptContents, err := credentials.NewSavedLogins(f.store).Read("ws-j1", j4KeeperAgentID, j4RecoveryLoginName)
	require.NoError(t, err, "removing other agents must not touch the keeper's saved login")
	require.Equal(t, j4RecoveryLoginName, kept.Name)
	require.Equal(t, j4RecoveryLoginName+"-cookies-for-"+j4KeeperAgentID+"-in-ws-j1", string(keptContents))
	refsAfter := j4WebsiteLoginRefsByAgent(t, f.store)
	require.Empty(t, refsAfter[published.Id], "the published agent's website logins are gone; refs=%v", refsAfter)
	require.Empty(t, refsAfter[guarded.Id], "the guarded agent's website logins are gone; refs=%v", refsAfter)
	require.Len(t, refsAfter[j4KeeperAgentID], 1, "the keeper's website login stays; refs=%v", refsAfter)
}
