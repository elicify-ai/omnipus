// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// website_login_list_secrets_j1_test.go — J TESTS 1, the agent-visibility
// half of FR-024 (browser-agent-parity spec): "Belongs to one agent, one
// workspace and one website, and is typed only there" — and "list_secrets
// shows site, label and user name, so the agent can choose". The agent
// that asked for the card sees ITS login in its workspace; another agent
// in the same workspace does not; Omnipus sees every stored reference of
// every kind (the list_secrets description). Expected values come from the
// spec and the tool description, never from the filtering code.
//
// RED today: the K6 listing rows carry no owner for the website_login kind,
// so the owner's own row is filtered out — the agent that saved the login
// cannot see it, which is exactly the gap the spec's "so the agent can
// choose" closes.

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
)

const (
	j1ToolsSite     = "https://shop.example"
	j1ToolsPassword = "j1-tools-password-Zz8v-would-leak"
)

type j1ToolsFixture struct {
	store *credentials.Store
	tool  *ListSecretsTool
}

func j1NewToolsFixture(t *testing.T) *j1ToolsFixture {
	t.Helper()
	store := credentials.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x6c}, 32)))
	t.Cleanup(store.Close)
	receipt, err := store.CommitCard("j1-tools-req-1", "j1-session", []credentials.CardValue{{
		BaseName: "j1_tools_login",
		Recipient: credentials.CardRecipient{
			Kind:        credentials.KindWebsiteLogin,
			AgentID:     "agent-a",
			WorkspaceID: "ws-j1",
			Site:        j1ToolsSite,
			Label:       "Main account",
			Field:       "password",
		},
		Value: j1ToolsPassword,
	}}, time.Now())
	require.NoError(t, err, "fixture: commit agent-a's website login")
	t.Logf("fixture: seeded %s", receipt.References[0])
	deps := ListSecretsDeps{
		Store:  func() (*credentials.Store, bool, error) { return store, true, nil },
		Config: func() *config.Config { return &config.Config{} },
		Home:   func() string { return t.TempDir() },
		SeesAll: func(agentID string) bool {
			return agentID == "omnipus"
		},
		WorkspaceOf: func(sessionID string) (string, error) {
			// Every J1 session resolves to the one workspace the login
			// belongs to; the per-agent filter under test reads the agent,
			// not the workspace resolution.
			return "ws-j1", nil
		},
	}
	return &j1ToolsFixture{store: store, tool: NewListSecretsTool(deps)}
}

func (f *j1ToolsFixture) run(t *testing.T, agentID string) (rows []map[string]any, raw string) {
	t.Helper()
	ctx := WithTranscriptSessionID(WithAgentID(context.Background(), agentID), "sess-"+agentID)
	res := f.tool.Execute(ctx, map[string]any{})
	require.False(t, res.IsError, "list_secrets must answer: %s", res.ForLLM)
	raw = res.ForLLM
	var parsed struct {
		Secrets []map[string]any `json:"secrets"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &parsed), "raw=%s", raw)
	return parsed.Secrets, raw
}

// TestWebsiteLogin_ListSecrets_OwnerAgentSeesItsOwnLogin — FR-024: the
// login belongs to one agent; "list_secrets shows site, label and user
// name, so the agent can choose". RED today: the row carries no owner, so
// the owner's own listing filters it out and the agent sees nothing.
func TestWebsiteLogin_ListSecrets_OwnerAgentSeesItsOwnLogin(t *testing.T) {
	f := j1NewToolsFixture(t)
	rows, _ := f.run(t, "agent-a")
	require.Len(t, rows, 1, "the owning agent sees its own website login; rows=%v", rows)
	row := rows[0]
	require.Equal(t, "website_login", row["kind"])
	require.Equal(t, j1ToolsSite, row["site"], "the spec's field the screens read: site")
	require.Equal(t, "Main account", row["label"], "the spec's field the screens read: label")
	require.NotNil(t, row["owner"], "the contract's owner pair says whose login it is — the visibility filter reads it")
	owner, ownerOK := row["owner"].(map[string]any)
	require.True(t, ownerOK, "the owner row is an object with the owner pair")
	require.Equal(t, "agent-a", owner["agent_id"])
	require.Equal(t, "ws-j1", owner["workspace_id"])
}

// TestWebsiteLogin_ListSecrets_OtherAgentDoesNotSeeTheLogin — FR-024: the
// login belongs to one agent, one workspace and one website; a different
// agent in the same workspace lists none of it. Positive control FIRST: the SAME
// reader must see the row for Omnipus, or the
// empty result below passes vacuously on a broken listing.
func TestWebsiteLogin_ListSecrets_OtherAgentDoesNotSeeTheLogin(t *testing.T) {
	f := j1NewToolsFixture(t)
	seen, seenRaw := f.run(t, "omnipus")
	require.Len(t, seen, 1, "positive control: the same reader sees the login for Omnipus; raw=%s", seenRaw)

	rows, raw := f.run(t, "agent-b")
	require.Empty(t, rows, "another agent's website login is not listed; raw=%s", raw)
	require.NotContains(t, raw, j1ToolsSite)
}

// TestWebsiteLogin_ListSecrets_OmnipusSeesEveryReference — the tool's own
// description: "Omnipus sees every stored reference of every kind" — the
// website_login kind included. Seeing is not typing: FR-024 keeps the login
// bound to its owning agent even for Omnipus.
func TestWebsiteLogin_ListSecrets_OmnipusSeesEveryReference(t *testing.T) {
	f := j1NewToolsFixture(t)
	rows, _ := f.run(t, "omnipus")
	require.Len(t, rows, 1, "Omnipus sees the website login reference; rows=%v", rows)
	require.Equal(t, "Main account", rows[0]["label"])
}

// TestWebsiteLogin_ListSecrets_ResultNeverCarriesThePassword — FR-041:
// Omnipus must not itself put the password of a website login into a tool
// result. The whole tool result, byte-exact, never carries the value.
func TestWebsiteLogin_ListSecrets_ResultNeverCarriesThePassword(t *testing.T) {
	f := j1NewToolsFixture(t)
	_, raw := f.run(t, "omnipus")
	require.NotContains(t, raw, j1ToolsPassword)
}
