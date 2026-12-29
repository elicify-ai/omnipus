// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// website_logins_undo_row4_test.go — the two UNDO ways of the logins
// deletion row (browser-agent-parity spec, stored objects: "Deleting the
// agent or the workspace deletes both logins."). The undo of an import
// removes the agent or the workspace the import added — that removal is a
// deletion, so both login kinds go with it:
//
//   - the agent undo runs the landed delete cascade with the website-login
//     cleanup step (undoAgent → removeAgentGuarded → WebsiteLoginCleanup);
//   - the workspace undo runs the workspace delete stages in place under the
//     person-undo guard (packageWorkspaceAccess.DeleteWorkspace), whose
//     browser stage removes the workspace's logins from the store.
//
// Oracle: the spec's line — after the undo the
// saved login cannot be read (ErrNoSavedLogin) in any workspace it was saved
// in, the website login is not current anywhere, and ANOTHER agent's and
// ANOTHER workspace's logins still load with their exact contents. Expected
// values come from the spec, never from the handlers.
//
// The logins a deletion or an undo
// removed are gone for good — there is no restore, and no row is wanted. The
// earlier open question (whether a re-apply of the same import brings them
// back) is closed: no new code, no new test. This file pins the spec's line
// only: the undo deletes both logins.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/entity"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

const row4UndoSite = "https://shop.example"

// row4UndoStore opens the real encrypted store at the home's production path
// and unlocks it with a test key.
func row4UndoStore(t *testing.T, home string) *credentials.Store {
	t.Helper()
	store := credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x4C}, 32)), "fixture: unlock the credential store")
	t.Cleanup(store.Close)
	return store
}

// row4CommitWebsiteLogin stores one website login through the real card
// commit the person's card save calls, and returns its reference.
func row4CommitWebsiteLogin(t *testing.T, store *credentials.Store, requestID, workspaceID, agentID, label string) string {
	t.Helper()
	receipt, err := store.CommitCard(requestID, "row4-session", []credentials.CardValue{{
		BaseName: requestID + "_login",
		Recipient: credentials.CardRecipient{
			Kind:        credentials.KindWebsiteLogin,
			WorkspaceID: workspaceID,
			AgentID:     agentID,
			Site:        row4UndoSite,
			Label:       label,
			Field:       "password",
		},
		Value: "row4-password-" + agentID + "-" + label,
	}}, time.Now())
	require.NoError(t, err, "fixture: commit the website login of %s in %s", agentID, workspaceID)
	require.Len(t, receipt.References, 1, "fixture: one reference per committed card value")
	return receipt.References[0]
}

// row4SaveLogin stores one saved login through the real storage API the
// browser_login save action calls, and returns the contents it sealed.
func row4SaveLogin(t *testing.T, store *credentials.Store, workspaceID, agentID, name string) []byte {
	t.Helper()
	contents := []byte(name + "-cookies-and-storage-for-" + agentID)
	replaced, err := credentials.NewSavedLogins(store).Save(workspaceID, agentID, credentials.SavedLogin{
		Name:    name,
		Sites:   []string{row4UndoSite},
		SavedAt: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC),
	}, contents)
	require.NoError(t, err, "fixture: save the login %q of %s in %s", name, agentID, workspaceID)
	require.False(t, replaced, "fixture: the first save of %q replaces nothing", name)
	return contents
}

// row4RequireNoWebsiteLogins asserts the agent has no current website login
// left in the workspace.
func row4RequireNoWebsiteLogins(t *testing.T, store *credentials.Store, workspaceID, agentID string) {
	t.Helper()
	logins, err := store.CurrentWebsiteLogins(workspaceID, agentID)
	require.NoError(t, err, "read the website logins of %s in %s", agentID, workspaceID)
	require.Empty(t, logins, "agent %s keeps current website logins in %s after the delete: %v", agentID, workspaceID, logins)
}

// row4RequireOneWebsiteLogin asserts the agent's only current website login
// in the workspace is exactly the one seeded.
func row4RequireOneWebsiteLogin(t *testing.T, store *credentials.Store, workspaceID, agentID, ref, label string) {
	t.Helper()
	logins, err := store.CurrentWebsiteLogins(workspaceID, agentID)
	require.NoError(t, err, "read the website logins of %s in %s", agentID, workspaceID)
	require.Len(t, logins, 1, "agent %s must have exactly the seeded website login (ref %s) in %s", agentID, ref, workspaceID)
	require.Equal(t, ref, logins[0].Reference, "the kept website login is the seeded one")
	require.Equal(t, row4UndoSite, logins[0].Secret.Recipient.Site, "the kept website login keeps its site")
	require.Equal(t, label, logins[0].Secret.Recipient.Label, "the kept website login keeps its label")
}

// row4RequireSavedLoginGone asserts the saved login is unlisted and cannot be
// read any more — the spec's deletion contract, read through the same API
// that saved it.
func row4RequireSavedLoginGone(t *testing.T, store *credentials.Store, workspaceID, agentID, name string) {
	t.Helper()
	logins := credentials.NewSavedLogins(store)
	remaining, err := logins.List(workspaceID, agentID)
	require.NoError(t, err, "list the saved logins of %s in %s", agentID, workspaceID)
	require.Empty(t, remaining, "agent %s keeps saved logins in %s after the delete: %v", agentID, workspaceID, remaining)
	_, _, err = logins.Read(workspaceID, agentID, name)
	require.ErrorIs(t, err, credentials.ErrNoSavedLogin, "the deleted saved login %q of %s in %s is gone", name, agentID, workspaceID)
}

// row4RequireSavedLoginKept asserts the saved login still loads with its
// exact name, site and contents.
func row4RequireSavedLoginKept(t *testing.T, store *credentials.Store, workspaceID, agentID, name, contents string) {
	t.Helper()
	got, gotContents, err := credentials.NewSavedLogins(store).Read(workspaceID, agentID, name)
	require.NoError(t, err, "the kept saved login %q of %s in %s must still load", name, agentID, workspaceID)
	require.Equal(t, name, got.Name, "the kept saved login keeps its name")
	require.Equal(t, []string{row4UndoSite}, got.Sites, "the kept saved login keeps its site")
	require.Equal(t, contents, string(gotContents), "the kept saved login keeps its contents byte for byte")
}

// TestLoginsDeletion_AgentUndo_TakesBothLoginsFromEveryWorkspace — undoing an
// import removes the agent it added, and that removal is a deletion: the
// agent's website login and saved login go from every workspace it kept them
// in, while another agent's logins in the destination workspace stay. The
// real apply, undo decision and answer drive the row; the logins are store
// rows, never undo parts, so they ride exactly the login cleanup step.
func TestLoginsDeletion_AgentUndo_TakesBothLoginsFromEveryWorkspace(t *testing.T) {
	x := ca197PrepareUndo(t)
	// Production wires ONE store everywhere and the undo's login cleanup
	// reads the API's own store, so the fixture's unwired store is replaced
	// with a real unlocked one before the undo runs.
	store := row4UndoStore(t, x.f.api.homePath)
	x.f.api.credStore = store

	wsMain, agent := x.f.ws, x.id
	const wsOther = "row4-undo-ws-other"
	refMain := row4CommitWebsiteLogin(t, store, "row4-undo-main", wsMain, agent, "Main account")
	refOther := row4CommitWebsiteLogin(t, store, "row4-undo-other", wsOther, agent, "Main account")
	mainContents := row4SaveLogin(t, store, wsMain, agent, "Portal")
	otherContents := row4SaveLogin(t, store, wsOther, agent, "Portal")
	keptRef := row4CommitWebsiteLogin(t, store, "row4-undo-kept", wsMain, "row4-agent-b", "B account")
	keptContents := row4SaveLogin(t, store, wsMain, "row4-agent-b", "B portal")

	// Positive control first: both kinds read back before
	// the undo, or the gone-checks below pass vacuously.
	row4RequireOneWebsiteLogin(t, store, wsMain, agent, refMain, "Main account")
	row4RequireOneWebsiteLogin(t, store, wsOther, agent, refOther, "Main account")
	row4RequireSavedLoginKept(t, store, wsMain, agent, "Portal", string(mainContents))
	row4RequireSavedLoginKept(t, store, wsOther, agent, "Portal", string(otherContents))

	// The real person undo's tail: the act pass removes every decided agent
	// (the production handler runs act and then answer).
	x.u.act()
	w := httptest.NewRecorder()
	x.u.answer(w)
	require.Equal(t, http.StatusOK, w.Code, "the undo must answer; body=%s", w.Body.String())
	var undone gen.PackageImportUndoResult
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &undone))
	require.Len(t, undone.RemovedItems, 1, "exactly the bundled agent is removed: %v", undone.RemovedItems)
	require.Equal(t, "agent:"+specSourceID, undone.RemovedItems[0].Ref, "the removed row is the bundled agent")
	require.NotNil(t, undone.RemovedItems[0].NewId, "the removed row names the agent it removed")
	require.Equal(t, agent, *undone.RemovedItems[0].NewId)
	// The undo really removed the agent's record: reading it back answers
	// exactly the record's not-found error — never any other error, which
	// would hide a real fault (a broken store, a lock left behind).
	_, readErr := agentstore.New(x.f.api.homePath).ReadRaw(agent)
	require.ErrorIs(t, readErr, entity.ErrNotFound,
		"the removed agent's record reads as not found; got: %v", readErr)

	// The removed agent's logins are gone in every workspace they were kept
	// in (ErrNoSavedLogin in every workspace).
	row4RequireNoWebsiteLogins(t, store, wsMain, agent)
	row4RequireNoWebsiteLogins(t, store, wsOther, agent)
	row4RequireSavedLoginGone(t, store, wsMain, agent, "Portal")
	row4RequireSavedLoginGone(t, store, wsOther, agent, "Portal")

	// Another agent's logins in the destination workspace stay and still load.
	row4RequireOneWebsiteLogin(t, store, wsMain, "row4-agent-b", keptRef, "B account")
	row4RequireSavedLoginKept(t, store, wsMain, "row4-agent-b", "B portal", string(keptContents))
}

// TestLoginsDeletion_WorkspaceUndo_TakesItsAgentsLogins_OtherWorkspaceStays —
// the undo of a workspace import removes the workspace through the production
// DeleteWorkspace under the person-undo guard, and that removal is a
// deletion: the two login kinds of EVERY agent of the workspace go, while
// another workspace's logins stay untouched. The guard is the real one — the
// production footprint collector approves, and the marks persist into a real
// staging journal, exactly as a person undo's do.
func TestLoginsDeletion_WorkspaceUndo_TakesItsAgentsLogins_OtherWorkspaceStays(t *testing.T) {
	f := newB6DeleteFixture(t, 1)
	store := f.api.credStore
	wsGone, wsKept := f.id, f.other

	refMia := row4CommitWebsiteLogin(t, store, "row4-wsundo-mia", wsGone, "mia", "Main account")
	refJim := row4CommitWebsiteLogin(t, store, "row4-wsundo-jim", wsGone, "jim", "Main account")
	miaContents := row4SaveLogin(t, store, wsGone, "mia", "Portal")
	jimContents := row4SaveLogin(t, store, wsGone, "jim", "Portal")
	keptRef := row4CommitWebsiteLogin(t, store, "row4-wsundo-kept", wsKept, "mia", "Main account")
	keptContents := row4SaveLogin(t, store, wsKept, "mia", "Portal")

	// Positive control first: both kinds read back in both
	// workspaces before the undo.
	row4RequireOneWebsiteLogin(t, store, wsGone, "mia", refMia, "Main account")
	row4RequireOneWebsiteLogin(t, store, wsGone, "jim", refJim, "Main account")
	row4RequireSavedLoginKept(t, store, wsGone, "mia", "Portal", string(miaContents))
	row4RequireSavedLoginKept(t, store, wsGone, "jim", "Portal", string(jimContents))
	row4RequireOneWebsiteLogin(t, store, wsKept, "mia", keptRef, "Main account")
	row4RequireSavedLoginKept(t, store, wsKept, "mia", "Portal", string(keptContents))

	// The real person-undo guard: the production footprint collector approves
	// the whole delete footprint, and the marks are written into a real
	// staging journal, as a person undo's are (U2a, U2h).
	approved := b6ApprovedWorkspaceParts(t, f)
	journalDir := filepath.Join(f.api.homePath, "packages-staging", "row4-workspace-undo")
	journal := omnpkg.JournalFile{
		State:      omnpkg.JournalCommitted,
		UndoPolicy: omnpkg.UndoPerson,
		Items: []omnpkg.JournalItem{{Ref: "workspace:" + wsGone, Kind: "workspace",
			Target: wsGone, Identity: wsGone, Action: omnpkg.ItemActionAdd, State: omnpkg.ItemStateWritten}},
	}
	require.NoError(t, omnpkg.WriteJournal(journalDir, journal), "fixture: write the staging journal")
	stored, err := omnpkg.ReadJournal(journalDir)
	require.NoError(t, err, "fixture: read the staging journal back")
	loop := omnpkg.NewImportLoop(nil, nil, nil, stored.Items, nil)
	loop.SetUndoMarks(stored.UndoMarks, func(marks omnpkg.UndoMarks) error {
		next := stored
		next.State, next.UndoMarks = omnpkg.JournalRollingBack, marks
		return omnpkg.WriteJournal(journalDir, next)
	})
	guard := loop.Guard(approved)

	// The exact call the workspace undo kind makes.
	out, err := f.api.newPackageHost("alice", nil).Workspaces().DeleteWorkspace(context.Background(), wsGone, f.combinedRev, f.manifest, guard)
	require.NoError(t, err, "the undo's workspace delete must run: the spec deletes the workspace's logins with it")
	require.False(t, out.NotFound, "the undo's delete really removed the workspace record")

	// The deleted workspace's agents lose both kinds.
	row4RequireNoWebsiteLogins(t, store, wsGone, "mia")
	row4RequireNoWebsiteLogins(t, store, wsGone, "jim")
	row4RequireSavedLoginGone(t, store, wsGone, "mia", "Portal")
	row4RequireSavedLoginGone(t, store, wsGone, "jim", "Portal")

	// Another workspace's logins stay and still load.
	row4RequireOneWebsiteLogin(t, store, wsKept, "mia", keptRef, "Main account")
	row4RequireSavedLoginKept(t, store, wsKept, "mia", "Portal", string(keptContents))
}
