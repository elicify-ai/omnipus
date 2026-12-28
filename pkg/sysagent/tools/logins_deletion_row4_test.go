// Omnipus — System Agent Tool Tests: the tool ways of deleting take the logins along
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools_test

// logins_deletion_row4_test.go — the two TOOL ways of the logins deletion row
// (browser-agent-parity spec, stored objects: "Deleting the agent or the
// workspace deletes both logins."). The REST way, the import rollback and the
// start-up recovery are the other files of that row; this one drives the
// agent's and the workspace's own system tools:
//
//   - delete_agent runs the shared cleanup-first, record-last cascade with
//     the website-login cleanup step, so the agent's two login kinds go in
//     EVERY workspace it kept them in;
//   - delete_workspace (step 3c) removes the two login kinds of EVERY agent
//     of the deleted workspace.
//
// Oracle: the spec's line — after the delete the
// saved login cannot be read (ErrNoSavedLogin) in any workspace it was saved
// in, the website login is not current anywhere, and ANOTHER agent's and
// ANOTHER workspace's logins still load with their exact contents. Expected
// values come from the spec, never from the tools.
//
// deps.CredStore is assigned a real UNLOCKED store on purpose: the login
// cleanup is a silent no-op when no store is wired, so without this the test
// would prove nothing.

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
)

const row4Site = "https://shop.example"

// row4UnlockStore opens the real encrypted store at the home's production
// path and unlocks it with a test key.
func row4UnlockStore(t *testing.T, home string) *credentials.Store {
	t.Helper()
	store := credentials.NewStore(filepath.Join(home, "credentials.json"))
	if err := store.UnlockWithKey(bytes.Repeat([]byte{0x4C}, 32)); err != nil {
		t.Fatalf("test setup: unlock the credential store: %v", err)
	}
	t.Cleanup(store.Close)
	return store
}

// row4CommitWebsiteLogin stores one website login (user name and password)
// through the real card commit the person's card save calls, and returns its
// reference.
func row4CommitWebsiteLogin(t *testing.T, store *credentials.Store, requestID, workspaceID, agentID, label string) string {
	t.Helper()
	receipt, err := store.CommitCard(requestID, "row4-session", []credentials.CardValue{{
		BaseName: requestID + "_login",
		Recipient: credentials.CardRecipient{
			Kind:        credentials.KindWebsiteLogin,
			WorkspaceID: workspaceID,
			AgentID:     agentID,
			Site:        row4Site,
			Label:       label,
			Field:       "password",
		},
		Value: "row4-password-" + agentID + "-" + label,
	}}, time.Now())
	if err != nil {
		t.Fatalf("test setup: commit the website login of %s in %s: %v", agentID, workspaceID, err)
	}
	if len(receipt.References) != 1 {
		t.Fatalf("test setup: the card commit returned %d references, want 1", len(receipt.References))
	}
	return receipt.References[0]
}

// row4SaveLogin stores one saved login (the signed-in state) through the real
// storage API the browser_login save action calls, and returns the contents
// it sealed.
func row4SaveLogin(t *testing.T, store *credentials.Store, workspaceID, agentID, name string) []byte {
	t.Helper()
	contents := []byte(name + "-cookies-and-storage-for-" + agentID)
	replaced, err := credentials.NewSavedLogins(store).Save(workspaceID, agentID, credentials.SavedLogin{
		Name:    name,
		Sites:   []string{row4Site},
		SavedAt: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC),
	}, contents)
	if err != nil {
		t.Fatalf("test setup: save the login %q of %s in %s: %v", name, agentID, workspaceID, err)
	}
	if replaced {
		t.Fatalf("test setup: the first save of %q replaces nothing", name)
	}
	return contents
}

// row4RequireNoWebsiteLogins asserts the agent has no current website login
// left in the workspace.
func row4RequireNoWebsiteLogins(t *testing.T, store *credentials.Store, workspaceID, agentID string) {
	t.Helper()
	logins, err := store.CurrentWebsiteLogins(workspaceID, agentID)
	if err != nil {
		t.Fatalf("read the website logins of %s in %s: %v", agentID, workspaceID, err)
	}
	if len(logins) != 0 {
		t.Errorf("agent %s keeps %d current website login(s) in %s after the delete, want none", agentID, len(logins), workspaceID)
	}
}

// row4RequireOneWebsiteLogin asserts the agent's only current website login
// in the workspace is exactly the one seeded.
func row4RequireOneWebsiteLogin(t *testing.T, store *credentials.Store, workspaceID, agentID, ref, label string) {
	t.Helper()
	logins, err := store.CurrentWebsiteLogins(workspaceID, agentID)
	if err != nil {
		t.Fatalf("read the website logins of %s in %s: %v", agentID, workspaceID, err)
	}
	if len(logins) != 1 {
		t.Fatalf("agent %s has %d current website login(s) in %s, want exactly the seeded one (ref %s)",
			agentID, len(logins), workspaceID, ref)
	}
	if logins[0].Reference != ref {
		t.Errorf("website login reference = %s, want %s", logins[0].Reference, ref)
	}
	if logins[0].Secret.Recipient.Site != row4Site {
		t.Errorf("website login site = %q, want %q", logins[0].Secret.Recipient.Site, row4Site)
	}
	if logins[0].Secret.Recipient.Label != label {
		t.Errorf("website login label = %q, want %q", logins[0].Secret.Recipient.Label, label)
	}
}

// row4RequireSavedLoginGone asserts the saved login is unlisted and cannot be
// read any more — the spec's deletion contract, read through the same API
// that saved it.
func row4RequireSavedLoginGone(t *testing.T, store *credentials.Store, workspaceID, agentID, name string) {
	t.Helper()
	logins := credentials.NewSavedLogins(store)
	remaining, err := logins.List(workspaceID, agentID)
	if err != nil {
		t.Fatalf("list the saved logins of %s in %s: %v", agentID, workspaceID, err)
	}
	if len(remaining) != 0 {
		t.Errorf("agent %s keeps %d saved login(s) in %s after the delete, want none", agentID, len(remaining), workspaceID)
	}
	if _, _, err := logins.Read(workspaceID, agentID, name); !errors.Is(err, credentials.ErrNoSavedLogin) {
		t.Errorf("reading the deleted saved login %q of %s in %s = %v, want ErrNoSavedLogin", name, agentID, workspaceID, err)
	}
}

// row4RequireSavedLoginKept asserts the saved login still loads with its
// exact name, site and contents.
func row4RequireSavedLoginKept(t *testing.T, store *credentials.Store, workspaceID, agentID, name, contents string) {
	t.Helper()
	got, gotContents, err := credentials.NewSavedLogins(store).Read(workspaceID, agentID, name)
	if err != nil {
		t.Fatalf("the kept saved login %q of %s in %s must still load: %v", name, agentID, workspaceID, err)
	}
	if got.Name != name {
		t.Errorf("kept saved login name = %q, want %q", got.Name, name)
	}
	if len(got.Sites) != 1 || got.Sites[0] != row4Site {
		t.Errorf("kept saved login sites = %v, want exactly [%s]", got.Sites, row4Site)
	}
	if string(gotContents) != contents {
		t.Errorf("kept saved login contents changed: got %q, want %q", string(gotContents), contents)
	}
}

// TestLoginsDeletion_AgentTool_TakesBothLoginsFromEveryWorkspace — the spec's
// deletion line for the agent's own system tool: deleting the agent takes its
// website login and its saved login from every workspace it kept them in,
// while another agent's logins stay untouched in both workspaces.
func TestLoginsDeletion_AgentTool_TakesBothLoginsFromEveryWorkspace(t *testing.T) {
	deps, home := newTestDepsWithHome(t)
	store := row4UnlockStore(t, home)
	deps.CredStore = store

	agentStore := agentstore.New(home)
	if err := agentStore.Create("victim", &config.AgentConfig{ID: "victim", Name: "Victim"}); err != nil {
		t.Fatalf("test setup: create agent entity record: %v", err)
	}
	if err := agentStore.Create("survivor", &config.AgentConfig{ID: "survivor", Name: "Survivor"}); err != nil {
		t.Fatalf("test setup: create agent entity record: %v", err)
	}

	const (
		wsMain  = "row4-ws-main"
		wsOther = "row4-ws-other"
	)
	refMain := row4CommitWebsiteLogin(t, store, "row4-agent-main", wsMain, "victim", "Main account")
	refOther := row4CommitWebsiteLogin(t, store, "row4-agent-other", wsOther, "victim", "Main account")
	mainContents := row4SaveLogin(t, store, wsMain, "victim", "Portal")
	otherContents := row4SaveLogin(t, store, wsOther, "victim", "Portal")
	keptRefMain := row4CommitWebsiteLogin(t, store, "row4-survivor-main", wsMain, "survivor", "Survivor account")
	keptRefOther := row4CommitWebsiteLogin(t, store, "row4-survivor-other", wsOther, "survivor", "Survivor account")
	keptMainContents := row4SaveLogin(t, store, wsMain, "survivor", "Survivor portal")
	keptOtherContents := row4SaveLogin(t, store, wsOther, "survivor", "Survivor portal")

	// Positive control first: both kinds read back before
	// the delete, or the gone-checks below pass vacuously.
	row4RequireOneWebsiteLogin(t, store, wsMain, "victim", refMain, "Main account")
	row4RequireOneWebsiteLogin(t, store, wsOther, "victim", refOther, "Main account")
	row4RequireSavedLoginKept(t, store, wsMain, "victim", "Portal", string(mainContents))
	row4RequireSavedLoginKept(t, store, wsOther, "victim", "Portal", string(otherContents))

	result := systools.NewAgentDeleteTool(deps).Execute(context.Background(), map[string]any{
		"id":       "victim",
		"confirm":  true,
		"revision": currentAgentRevision(t, deps, "victim"),
	})
	if result.IsError {
		t.Fatalf("delete failed: %s", result.ForLLM)
	}
	body := parseSuccess(t, result.ForLLM)
	if warn, ok := body["cascade_warnings"]; ok {
		t.Errorf("unexpected cascade_warnings: %v", warn)
	}

	// The deleted agent's logins are gone in every workspace they were kept
	// in (ErrNoSavedLogin in every workspace).
	row4RequireNoWebsiteLogins(t, store, wsMain, "victim")
	row4RequireNoWebsiteLogins(t, store, wsOther, "victim")
	row4RequireSavedLoginGone(t, store, wsMain, "victim", "Portal")
	row4RequireSavedLoginGone(t, store, wsOther, "victim", "Portal")

	// Another agent's logins stay, in both workspaces, and still load.
	row4RequireOneWebsiteLogin(t, store, wsMain, "survivor", keptRefMain, "Survivor account")
	row4RequireOneWebsiteLogin(t, store, wsOther, "survivor", keptRefOther, "Survivor account")
	row4RequireSavedLoginKept(t, store, wsMain, "survivor", "Survivor portal", string(keptMainContents))
	row4RequireSavedLoginKept(t, store, wsOther, "survivor", "Survivor portal", string(keptOtherContents))
}

// TestLoginsDeletion_WorkspaceTool_TakesItsAgentsLogins_OtherWorkspaceStays —
// the spec's deletion line for the workspace's own system tool: deleting the
// workspace takes the two login kinds of EVERY agent of that workspace, while
// the same agent's logins in another workspace stay untouched.
func TestLoginsDeletion_WorkspaceTool_TakesItsAgentsLogins_OtherWorkspaceStays(t *testing.T) {
	deps, home := newTestDepsWithHome(t)
	store := row4UnlockStore(t, home)
	deps.CredStore = store
	ctx := context.Background()

	cr := systools.NewWorkspaceCreateTool(deps).Execute(ctx, map[string]any{"name": "Row4 Logins Gone"})
	if cr.IsError {
		t.Fatalf("create failed: %s", cr.ForLLM)
	}
	wsGone := workspaceID(t, cr.ForLLM)
	crKept := systools.NewWorkspaceCreateTool(deps).Execute(ctx, map[string]any{"name": "Row4 Logins Kept"})
	if crKept.IsError {
		t.Fatalf("create failed: %s", crKept.ForLLM)
	}
	wsKept := workspaceID(t, crKept.ForLLM)

	refA := row4CommitWebsiteLogin(t, store, "row4-ws-agent-a", wsGone, "agent-a", "Main account")
	refB := row4CommitWebsiteLogin(t, store, "row4-ws-agent-b", wsGone, "agent-b", "Main account")
	contentsA := row4SaveLogin(t, store, wsGone, "agent-a", "Portal")
	contentsB := row4SaveLogin(t, store, wsGone, "agent-b", "Portal")
	keptRef := row4CommitWebsiteLogin(t, store, "row4-ws-kept", wsKept, "agent-a", "Main account")
	keptContents := row4SaveLogin(t, store, wsKept, "agent-a", "Portal")

	// Positive control first: both kinds read back in both
	// workspaces before the delete.
	row4RequireOneWebsiteLogin(t, store, wsGone, "agent-a", refA, "Main account")
	row4RequireOneWebsiteLogin(t, store, wsGone, "agent-b", refB, "Main account")
	row4RequireSavedLoginKept(t, store, wsGone, "agent-a", "Portal", string(contentsA))
	row4RequireSavedLoginKept(t, store, wsGone, "agent-b", "Portal", string(contentsB))
	row4RequireOneWebsiteLogin(t, store, wsKept, "agent-a", keptRef, "Main account")
	row4RequireSavedLoginKept(t, store, wsKept, "agent-a", "Portal", string(keptContents))

	del := systools.NewWorkspaceDeleteTool(deps).Execute(ctx, map[string]any{
		"id":       wsGone,
		"revision": currentWorkspaceRevision(t, home, wsGone),
		"confirm":  true,
	})
	if del.IsError {
		t.Fatalf("delete failed: %s", del.ForLLM)
	}
	body := parseSuccess(t, del.ForLLM)
	if body["deleted"] != true {
		t.Errorf("deleted = %v, want true", body["deleted"])
	}
	// A failed login cleanup answers "partly saved": only the clean result
	// proves both kinds were really removed with the workspace.
	if body["outcome"] != "working" {
		t.Errorf("outcome = %v, want %q (a failed login cleanup hides behind a partly saved result)",
			body["outcome"], "working")
	}

	// The deleted workspace's agents lose both kinds.
	row4RequireNoWebsiteLogins(t, store, wsGone, "agent-a")
	row4RequireNoWebsiteLogins(t, store, wsGone, "agent-b")
	row4RequireSavedLoginGone(t, store, wsGone, "agent-a", "Portal")
	row4RequireSavedLoginGone(t, store, wsGone, "agent-b", "Portal")

	// Another workspace's logins stay and still load.
	row4RequireOneWebsiteLogin(t, store, wsKept, "agent-a", keptRef, "Main account")
	row4RequireSavedLoginKept(t, store, wsKept, "agent-a", "Portal", string(keptContents))
}
