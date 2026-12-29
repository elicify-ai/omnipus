// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package credentials

// website_login_storage_j1_test.go — J TESTS 1, the store half of FR-024
// (browser-agent-parity spec). A website login lives in the existing
// encrypted store next to the other card secrets (spec storage table,
// "Website login" row): the recipient records whose login it is (kind,
// agent, workspace, site, label) and the versions a new login replaces.
// Expected values come from the spec and the SecretNameEntry contract,
// never from the store code. The K6 listing rows built FROM this store are
// asserted in pkg/secretrequest's own J1 file (this package cannot import
// secretrequest — it is imported the other way round).
//
// The card path (request_secret with website + login_label) is not built
// yet; these tests drive the real CommitCard the card submit uses, so the
// store half reds/greens on its own. The user name has no carrier in
// CommitCard yet, so every value here is the
// password half only.

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// j1Site is the spec's own example website ("https://shop.example" — the
// exact-site-match paragraph). j1PasswordValue is a value no listing may
// ever carry (FR-041).
const (
	j1Site          = "https://shop.example"
	j1PasswordValue = "j1-site-password-7Kd9-would-leak"
)

// j1CommitCard commits one website login version through the real card
// commit the submit path uses. Field "password" is today's single-value
// shape; the user name carrier does not exist yet.
func j1CommitCard(t *testing.T, store *Store, requestID, baseName, agentID, wsID, label string) CardReceipt {
	t.Helper()
	receipt, err := store.CommitCard(requestID, "j1-session", []CardValue{{
		BaseName: baseName,
		Recipient: CardRecipient{
			Kind:        KindWebsiteLogin,
			AgentID:     agentID,
			WorkspaceID: wsID,
			Site:        j1Site,
			Label:       label,
			Field:       "password",
		},
		Value: j1PasswordValue,
	}}, time.Now())
	require.NoError(t, err, "fixture: commit the website login")
	require.NotEmpty(t, receipt.References, "fixture: the commit must publish its versioned references")
	return receipt
}

func j1UnlockStore(t *testing.T) *Store {
	t.Helper()
	store := NewStore(t.TempDir() + "/credentials.json")
	require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x6a}, 32)))
	t.Cleanup(store.Close)
	return store
}

// TestWebsiteLogin_Storage_VersionsVersionedRefsAndRecipientBinding — the
// store half of "one per site, label, agent and workspace; a new one
// replaces the old": the same card base commits as versioned references
// (<base>.v1, <base>.v2 — the shape approvals and remove_secret name), and
// each version carries its recipient binding (kind website_login with
// agent, workspace, site, label) as value-free metadata.
func TestWebsiteLogin_Storage_VersionsVersionedRefsAndRecipientBinding(t *testing.T) {
	store := j1UnlockStore(t)
	first := j1CommitCard(t, store, "j1-req-1", "j1_login", "agent-a", "ws-j1", "Main account")
	require.Equal(t, []string{"j1_login.v1"}, first.References,
		"the first version's reference is the versioned name the card receipt publishes")

	second := j1CommitCard(t, store, "j1-req-2", "j1_login", "agent-a", "ws-j1", "Main account")
	require.Equal(t, []string{"j1_login.v2"}, second.References,
		"a new login replaces the old one as the next version, never over it")

	inventory, err := store.CardInventory()
	require.NoError(t, err)
	require.Len(t, inventory, 2, "both versions stay in the inventory; the listing tells them apart")
	boundKinds, boundSites, boundLabels := 0, 0, 0
	for _, entry := range inventory {
		require.Equal(t, KindWebsiteLogin, entry.Secret.Recipient.Kind)
		require.Equal(t, "agent-a", entry.Secret.Recipient.AgentID)
		require.Equal(t, "ws-j1", entry.Secret.Recipient.WorkspaceID)
		if entry.Secret.Recipient.Site == j1Site {
			boundSites++
		}
		if entry.Secret.Recipient.Label == "Main account" {
			boundLabels++
		}
		if entry.Secret.Recipient.Kind == KindWebsiteLogin {
			boundKinds++
		}
	}
	require.Equal(t, 2, boundSites, "every version records the site it is typed on")
	require.Equal(t, 2, boundLabels, "every version records the label it is named by")
	require.Equal(t, 2, boundKinds)
}

// TestWebsiteLogin_Storage_TwoLabelsForOneSite_AreTwoBaseNames — FR-024:
// request_secret takes `login_label` "if there are several" logins for one
// website, so two labels are two separate logins; replacing one must leave
// the other's versions untouched.
func TestWebsiteLogin_Storage_TwoLabelsForOneSite_AreTwoBaseNames(t *testing.T) {
	store := j1UnlockStore(t)
	j1CommitCard(t, store, "j1-req-1", "j1_login_main", "agent-a", "ws-j1", "Main account")
	j1CommitCard(t, store, "j1-req-2", "j1_login_work", "agent-a", "ws-j1", "Work account")
	j1CommitCard(t, store, "j1-req-3", "j1_login_main", "agent-a", "ws-j1", "Main account")

	inventory, err := store.CardInventory()
	require.NoError(t, err)
	labels := map[string]int{}
	for _, entry := range inventory {
		require.Equal(t, KindWebsiteLogin, entry.Secret.Recipient.Kind)
		labels[entry.Secret.Recipient.Label]++
	}
	require.Equal(t, map[string]int{"Main account": 2, "Work account": 1},
		labels, "replacing Main account versions only Main account; Work account is untouched")
}

// TestWebsiteLogin_Storage_ValueFreeMetadata — FR-041: Omnipus must not
// itself put the password of a website login into a tool result, the chat,
// a log or an audit entry; the store's metadata surfaces (K6 name list,
// card inventory) are value-free by construction. Pinned here so a listing
// change cannot start carrying the value.
func TestWebsiteLogin_Storage_ValueFreeMetadata(t *testing.T) {
	store := j1UnlockStore(t)
	j1CommitCard(t, store, "j1-req-1", "j1_login", "agent-a", "ws-j1", "Main account")

	names, err := store.List()
	require.NoError(t, err)
	require.Len(t, names, 1, "positive control: the committed login is stored under exactly one name")
	require.NotContains(t, strings.Join(names, "\n"), j1PasswordValue, "the name list never carries the value")

	inventory, err := store.CardInventory()
	require.NoError(t, err)
	require.Len(t, inventory, 1, "positive control: the inventory lists the committed version")
	inventoryJSON, err := json.Marshal(inventory) //nolint:musttag // The names of the fields don't matter: the test looks for the value in all of them.
	require.NoError(t, err)
	require.NotContains(t, string(inventoryJSON), j1PasswordValue, "the card inventory is value-free metadata")
}
