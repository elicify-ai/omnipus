// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools

// website_login_remove_j1_test.go — J TESTS 1, the removal half of FR-024
// (browser-agent-parity spec, field table): "Website login: site, label —
// delete: the person asks Omnipus (remove_secret), as for the other card
// secrets." remove_secret is Omnipus-only, takes the full versioned
// reference list_secrets reports, and "removing one version leaves other
// versions of the same base name untouched" (its own description). The
// login is committed through the real card commit; the removal runs the
// real RemoveSecretTool.

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
)

const (
	j1RemoveSite     = "https://shop.example"
	j1RemovePassword = "j1-remove-password-Rr4t-would-leak"
)

func j1RemoveCommit(t *testing.T, store *credentials.Store, requestID, baseName, label string) string {
	t.Helper()
	receipt, err := store.CommitCard(requestID, "j1-session", []credentials.CardValue{{
		BaseName: baseName,
		Recipient: credentials.CardRecipient{
			Kind:        credentials.KindWebsiteLogin,
			AgentID:     "agent-a",
			WorkspaceID: "ws-j1",
			Site:        j1RemoveSite,
			Label:       label,
			Field:       "password",
		},
		Value: j1RemovePassword,
	}}, time.Now())
	require.NoError(t, err, "fixture: commit the website login")
	require.NotEmpty(t, receipt.References)
	return receipt.References[0]
}

func j1RemoveWebsiteLoginNames(t *testing.T, store *credentials.Store) []string {
	t.Helper()
	inventory, err := store.CardInventory()
	require.NoError(t, err)
	names := []string{}
	for _, entry := range inventory {
		if entry.Secret.Recipient.Kind == credentials.KindWebsiteLogin {
			names = append(names, entry.Reference)
		}
	}
	return names
}

// TestRemoveSecret_RemovesTheWebsiteLogin — the field table's delete path:
// after Omnipus removes the login (with the person's approval on the tool),
// the login is gone from the store: no version of it lists anywhere, and
// the value with it.
func TestRemoveSecret_RemovesTheWebsiteLogin(t *testing.T) {
	store := credentials.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x6d}, 32)))
	t.Cleanup(store.Close)
	ref := j1RemoveCommit(t, store, "j1-req-1", "j1_login", "Main account")
	tool := NewRemoveSecretTool(&Deps{CredStore: store, GetCfg: func() *config.Config { return &config.Config{} }})
	// Positive control first: the login is THERE before
	// the removal, or the empty result below passes vacuously.
	require.Equal(t, []string{ref}, j1RemoveWebsiteLoginNames(t, store), "fixture positive control: the committed login is in the store")

	res := tool.Execute(context.Background(), map[string]any{"reference_name": ref})
	require.False(t, res.IsError, "the removal must answer: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, j1RemovePassword, "FR-041: the removal result never carries the value")
	require.Empty(t, j1RemoveWebsiteLoginNames(t, store), "the removed login is gone: no version lists anywhere")
	names, err := store.List()
	require.NoError(t, err)
	require.NotContains(t, names, ref, "the versioned reference is gone from the name list")
}

// TestRemoveSecret_WebsiteLogin_OlderSupersededVersionOnly — the tool's own
// rule: "removing one version leaves other versions of the same base name
// untouched". A person removing the superseded v1 (because the list shows
// it as no longer valid) must leave the selected v2 working.
func TestRemoveSecret_WebsiteLogin_OlderSupersededVersionOnly(t *testing.T) {
	store := credentials.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x6e}, 32)))
	t.Cleanup(store.Close)
	j1RemoveCommit(t, store, "j1-req-1", "j1_login", "Main account") // v1, replaced
	second := j1RemoveCommit(t, store, "j1-req-2", "j1_login", "Main account")
	require.Equal(t, "j1_login.v2", second, "fixture: the second commit is the selected v2")
	tool := NewRemoveSecretTool(&Deps{CredStore: store, GetCfg: func() *config.Config { return &config.Config{} }})
	// Positive control first: both versions are in the
	// store before the removal of v1 (order-independent: the inventory's
	// sort order is its own, not part of this case).
	require.ElementsMatch(t, []string{"j1_login.v1", "j1_login.v2"}, j1RemoveWebsiteLoginNames(t, store),
		"fixture positive control: both versions are in the store")

	res := tool.Execute(context.Background(), map[string]any{"reference_name": "j1_login.v1"})
	require.False(t, res.IsError, "removing the superseded version must answer: %s", res.ForLLM)
	require.Equal(t, []string{"j1_login.v2"}, j1RemoveWebsiteLoginNames(t, store),
		"only the removed version is gone; the selected login stays")
	value, err := store.Get(second)
	require.NoError(t, err, "the selected login must still resolve after its older version was removed")
	require.Equal(t, j1RemovePassword, value, "the selected login's value is untouched")
}
