// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package secretrequest

// website_login_listing_j1_test.go — J TESTS 1, the K6 listing half of
// FR-024 (browser-agent-parity spec): "list_secrets shows site, label and
// user name, so the agent can choose. The screens take them from the fields
// `site`, `label` and `username`, never from the display lines." The row
// shape is the SecretNameEntry contract: site and label "set in every
// state, also for a replaced (superseded) login"; the website_login
// recipient lines are exactly three, in this order; for website_login,
// `selected` is the login that is typed now and `superseded` is one that a
// newer login replaced. Expected values come from the spec and the
// contract, never from the listing code.

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
)

// j1ListingSite is the spec's own example website; j1ListingPassword is a
// value no row may ever carry (FR-041).
const (
	j1ListingSite     = "https://shop.example"
	j1ListingPassword = "j1-listing-password-Qq2m-would-leak"
	// The listing display names a REAL agent and a REAL workspace: the
	// contract's line is "Agent: <agent name>, workspace <workspace name>",
	// and without a workspace record name the existing display rule writes
	// the ID with a capital first letter.
	j1ListingAgentID = "mia"
	j1ListingWsID    = "ws-sales"
)

type j1ListingEnv struct {
	cfg  *config.Config
	home string
}

// j1ListingCommit commits one website login version through the real card
// commit the submit path uses, bound to Mia in the Sales workspace.
func j1ListingCommit(t *testing.T, store *credentials.Store, requestID, baseName, label string) {
	t.Helper()
	_, err := store.CommitCard(requestID, "j1-session", []credentials.CardValue{{
		BaseName: baseName,
		Recipient: credentials.CardRecipient{
			Kind:        credentials.KindWebsiteLogin,
			AgentID:     j1ListingAgentID,
			WorkspaceID: j1ListingWsID,
			Site:        j1ListingSite,
			Label:       label,
			Field:       "password",
		},
		Value: j1ListingPassword,
	}}, time.Now())
	require.NoError(t, err, "fixture: commit the website login")
}

// j1ListingNewEnv builds the real display world: the agent Mia is
// registered in the configuration and the workspace record "Sales" exists
// under the home, exactly what the display lines resolve against.
func j1ListingNewEnv(t *testing.T) j1ListingEnv {
	t.Helper()
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, "workspaces"), 0o700))
	record := []byte(`{"name":"Sales","description":"J1 listing fixture"}`)
	require.NoError(t, os.WriteFile(filepath.Join(home, "workspaces", j1ListingWsID+".json"), record, 0o600))
	cfg := &config.Config{Agents: config.AgentsConfig{List: []config.AgentConfig{{
		ID: j1ListingAgentID, Name: "Mia", Type: config.AgentTypeCustom,
	}}}}
	return j1ListingEnv{cfg: cfg, home: home}
}

func (e j1ListingEnv) rows(t *testing.T, store *credentials.Store) []gen.SecretNameEntry {
	t.Helper()
	inventory, err := store.CardInventory()
	require.NoError(t, err)
	return NameEntries(e.cfg, e.home, inventory)
}

// j1ListingStore is the real encrypted store, unlocked with a fixed test
// key; the listing reads it through the same CardInventory the tools read.
func j1ListingStore(t *testing.T) *credentials.Store {
	t.Helper()
	store := credentials.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x6b}, 32)))
	t.Cleanup(store.Close)
	return store
}

func jsonMarshalRows(t *testing.T, rows []gen.SecretNameEntry) string {
	t.Helper()
	raw, err := json.Marshal(rows)
	require.NoError(t, err)
	return string(raw)
}

// TestWebsiteLogin_Listing_RowsCarrySiteAndLabel — FR-024 list_secrets
// fields. RED today: NameEntry fills site/label for no kind, so a stored
// website login lists without the fields the spec's screens read, and the
// display lines fall to the unbound default instead of the contract's
// three website_login lines.
func TestWebsiteLogin_Listing_RowsCarrySiteAndLabel(t *testing.T) {
	env := j1ListingNewEnv(t)
	store := j1ListingStore(t)
	j1ListingCommit(t, store, "j1-req-1", "j1_login", "Main account")

	rows := env.rows(t, store)
	require.Len(t, rows, 1, "one committed login is one listing row")
	row := rows[0]
	require.Equal(t, gen.SecretNameEntryKindWebsiteLogin, row.Kind)
	require.NotNil(t, row.Site, "the contract sets site on every website_login row")
	require.Equal(t, j1ListingSite, *row.Site)
	require.NotNil(t, row.Label, "the contract sets label on every website_login row")
	require.Equal(t, "Main account", *row.Label)
	require.Equal(t, []string{
		"Site: " + j1ListingSite,
		"Agent: Mia, workspace Sales",
		"Name: Main account",
	}, row.Recipient.Lines, "the contract fixes the website_login display lines, in this order")
}

// TestWebsiteLogin_Listing_ReplaceMakesTheOldOneSuperseded — FR-024: "The
// new login replaces the old one"; contract state semantics for
// website_login. RED today: a website login never has configuration
// consumers, so the superseded state can never fire and both versions list
// as plain stored rows.
func TestWebsiteLogin_Listing_ReplaceMakesTheOldOneSuperseded(t *testing.T) {
	env := j1ListingNewEnv(t)
	store := j1ListingStore(t)
	j1ListingCommit(t, store, "j1-req-1", "j1_login", "Main account")
	j1ListingCommit(t, store, "j1-req-2", "j1_login", "Main account")

	rows := env.rows(t, store)
	require.Len(t, rows, 2, "the replaced version stays listed as superseded, the new one as selected")
	states := map[int64]gen.SecretNameEntryState{}
	for _, row := range rows {
		states[row.Version] = row.State
	}
	require.Len(t, states, 2, "the two versions must list as two rows")
	require.Equal(t, gen.SecretNameEntryStateSelected, states[2], "the newest login is the one typed now")
	require.Equal(t, gen.SecretNameEntryStateSuperseded, states[1], "a login a newer login replaced is superseded, never still usable")
}

// TestWebsiteLogin_Listing_ReplacedRowKeepsSiteAndLabel — contract: site
// and label are "set in every state, also for a replaced (superseded)
// login", so a person can still tell the replaced login apart.
func TestWebsiteLogin_Listing_ReplacedRowKeepsSiteAndLabel(t *testing.T) {
	env := j1ListingNewEnv(t)
	store := j1ListingStore(t)
	j1ListingCommit(t, store, "j1-req-1", "j1_login", "Main account")
	j1ListingCommit(t, store, "j1-req-2", "j1_login", "Main account")

	rows := env.rows(t, store)
	for _, row := range rows {
		require.NotNil(t, row.Site, "version %d", row.Version)
		require.Equal(t, j1ListingSite, *row.Site, "version %d", row.Version)
		require.NotNil(t, row.Label, "version %d", row.Version)
		require.Equal(t, "Main account", *row.Label, "version %d", row.Version)
	}
}

// TestWebsiteLogin_Listing_TwoLabelsForOneSite_Coexist — FR-024:
// request_secret takes `login_label` "if there are several", so two labels
// for one site are two logins; replacing one leaves the other alone.
func TestWebsiteLogin_Listing_TwoLabelsForOneSite_Coexist(t *testing.T) {
	env := j1ListingNewEnv(t)
	store := j1ListingStore(t)
	j1ListingCommit(t, store, "j1-req-1", "j1_login_main", "Main account")
	j1ListingCommit(t, store, "j1-req-2", "j1_login_work", "Work account")
	j1ListingCommit(t, store, "j1-req-3", "j1_login_main", "Main account")

	rows := env.rows(t, store)
	require.Len(t, rows, 3, "three versions over two labels list as three rows")
	labels := map[string]bool{}
	for _, row := range rows {
		require.NotNil(t, row.Label)
		labels[*row.Label] = true
	}
	require.True(t, labels["Main account"] && labels["Work account"], "both labels stay listed")
	for _, row := range rows {
		if row.Label != nil && *row.Label == "Work account" {
			require.NotEqual(t, gen.SecretNameEntryStateSuperseded, row.State,
				"replacing one label must never supersede the other label's login")
		}
	}
}

// TestWebsiteLogin_Listing_RowNeverCarriesThePassword — FR-041: no tool
// result, chat line, log or audit entry carries the password; the listing
// row is value-free (K6). Pinned so a row-shape change cannot start
// carrying the value.
func TestWebsiteLogin_Listing_RowNeverCarriesThePassword(t *testing.T) {
	env := j1ListingNewEnv(t)
	store := j1ListingStore(t)
	j1ListingCommit(t, store, "j1-req-1", "j1_login", "Main account")

	rows := env.rows(t, store)
	// Positive control first: the row must be THERE, or
	// the not-contains below passes vacuously on an empty listing.
	require.Len(t, rows, 1, "positive control: the committed login lists as one row")
	raw := jsonMarshalRows(t, rows)
	require.NotContains(t, raw, j1ListingPassword)
}
