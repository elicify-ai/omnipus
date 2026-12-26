// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// The undo of an import that added a workspace names the kind of what
// survived. The workspace's installed-programs folder lives beside the work
// folders (<data>/toolchains/environment/local/workspaces/<id>): when only
// that folder cannot be removed, the undo outcome names the surviving
// programs-or-document-cache kind — never the whole workspace. When the
// workspace folder itself cannot be removed, the undo still names the
// workspace (control).
//
// Rows drive the real apply and the real undo routes; the unremovable
// folder is planted and its write right taken, so the failure needs a
// non-root user.

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// b8WorkspaceAddTarget reads the applied import's journal and returns the
// created workspace's real id from its workspace add item.
func b8WorkspaceAddTarget(t *testing.T, f *b8GatewayFixture) string {
	t.Helper()
	journal, err := omnpkg.ReadJournal(filepath.Dir(b2JournalPath(f.api.homePath, f.id)))
	require.NoError(t, err)
	for _, it := range journal.Items {
		if it.Kind == omnpkg.ElementTypeWorkspace && it.Action == "add" && it.Target != "" {
			return it.Target
		}
	}
	t.Fatal("control: the applied import carries no workspace add item")
	return ""
}

// undoOutcomeLeftovers reads the undo outcome's leftovers from either the
// success body (PackageImportUndoResult.leftovers) or the failure envelope
// (ErrorResponse.details.leftovers).
func undoOutcomeLeftovers(t *testing.T, undone packageHTTP) []string {
	t.Helper()
	if undone.Code == http.StatusOK {
		var answer gen.PackageImportUndoResult
		require.NoError(t, json.Unmarshal(undone.Body, &answer))
		if answer.Leftovers == nil {
			return nil
		}
		return *answer.Leftovers
	}
	er := decodePackageErr(t, undone.Body)
	return packageDetailStrings(er, "leftovers")
}

// requireNoWorkspaceBlame asserts the row's "no workspace:<id>" half: no
// leftover entry blames the whole workspace.
func requireNoWorkspaceBlame(t *testing.T, leftovers []string) {
	t.Helper()
	for _, entry := range leftovers {
		require.NotContains(t, entry, "workspace:",
			"the undo must not blame the whole workspace when only its programs folder survived")
	}
}

// placesWorkdirNames lists the direct subfolders of dir (an empty set when
// it does not exist yet).
func placesWorkdirNames(t *testing.T, dir string) map[string]bool {
	t.Helper()
	names := map[string]bool{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return names
		}
		t.Fatalf("list %s: %v", dir, err)
	}
	for _, e := range entries {
		if e.IsDir() {
			names[e.Name()] = true
		}
	}
	return names
}

// placesWorkspacesSnapshot lists the workspace folders under
// <data>/workspaces before an apply runs, so the row can tell which
// workspace the import added.
func placesWorkspacesSnapshot(t *testing.T, home string) map[string]bool {
	t.Helper()
	return placesWorkdirNames(t, filepath.Join(home, "workspaces"))
}

// plantAppearedWorkdirPlaces takes every workspace that appeared under
// <data>/workspaces since the snapshot and makes its installed-programs
// folder (the one beside the work folders) unremovable: a file inside, its
// write right taken. The import installs no programs itself, so the folder
// is created here, as an installed workspace's would be. It returns the
// folders it made unremovable.
func plantAppearedWorkdirPlaces(t *testing.T, home string, before map[string]bool) []string {
	t.Helper()
	var planted []string
	for name := range placesWorkdirNames(t, filepath.Join(home, "workspaces")) {
		if before[name] {
			continue
		}
		planted = append(planted, plantUnremovablePlaces(home, filepath.Join("workspaces", name)))
	}
	return planted
}

// TestPackagesAutoUndoNamesSurvivingWorkspacePlaces is the automatic undo
// row: an import that adds a workspace fails at the agent step after the
// workspace was written; its programs folder cannot be removed. The folder
// is made unremovable during the apply — in the discard seam, which runs
// after the workspace add and before the workspace undo. The rollback answer
// names the surviving programs-or-document-cache kind and no workspace
// entry. Before the change the workspace undo leaves the planted folder
// unnamed, so this fails.
func TestPackagesAutoUndoNamesSurvivingWorkspacePlaces(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	api := packageAPI(t)
	usePackageSeams(t)
	ws := createWorkspaceViaAPI(t, api, "Research", "notes")
	var planted []string
	before := placesWorkspacesSnapshot(t, api.homePath)
	packageT5.CrashAt = "membership"
	packageT5.DiscardPending = func(id string) error {
		planted = append(planted, plantAppearedWorkdirPlaces(t, api.homePath, before)...)
		return agentstore.New(api.homePath).DiscardPending(id)
	}
	t.Cleanup(func() {
		for _, dir := range planted {
			_ = os.Chmod(dir, 0o750)
		}
	})
	bundle := b8ExtendedBundle(t, []string{specSourceID}, []string{"Writer"},
		b8WorkspaceElement(t, "undo-auto-probe", "Undo Auto Probe", []string{}))
	prev := stageUpload(t, api, bundle)
	got := callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
	er := requirePackageStatus(t, got, http.StatusInternalServerError, omnpkg.CodeImportRollbackIncomplete)
	require.NotEmpty(t, planted,
		"fixture: the apply wrote no workspaces folder to make unremovable")

	leftovers := packageDetailStrings(er, "leftovers")
	require.Contains(t, leftovers, placesLeftoverName,
		"the rollback must name the surviving programs-or-document-cache kind of the added workspace")
	requireNoWorkspaceBlame(t, leftovers)
}

// TestPackagesPersonUndoNamesSurvivingWorkspacePlaces is the person row:
// the same import applies, then the person undoes it through the undo
// route while only the workspace's programs folder cannot be removed. The
// undo outcome names the surviving kind and no workspace entry. Before the
// change the undo reports success and names nothing, so this fails.
func TestPackagesPersonUndoNamesSurvivingWorkspacePlaces(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	f := newB8GatewayFixture(t, true)
	bundle := b8ExtendedBundle(t, []string{specSourceID}, []string{"Writer"},
		b8WorkspaceElement(t, "undo-place-probe", "Undo Place Probe", []string{}))
	b8UploadBundle(t, f, bundle)
	preview := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
	require.Equal(t, "add", string(b8Row(t, preview.Items, "workspace:undo-place-probe").Action),
		"control: the workspace is new to this install, so the import adds it")
	got := b8Apply(t, f, f.first, "replace", preview.PlanDigest, nil)
	require.Equal(t, http.StatusOK, got.Code, "the import applies; body=%s", got.Body)

	wsID := b8WorkspaceAddTarget(t, f)
	kept := plantUnremovablePlaces(f.api.homePath, filepath.Join("workspaces", wsID))
	t.Cleanup(func() { _ = os.Chmod(kept, 0o750) })

	undone := b8SessionCall(t, f.chain, f.first, http.MethodPost,
		"/api/v1/packages/import/"+f.id+"/undo", "application/json", nil)
	leftovers := undoOutcomeLeftovers(t, undone)
	require.Contains(t, leftovers, placesLeftoverName,
		"the undo outcome must name the surviving programs-or-document-cache kind; the workspace folder itself is gone")
	requireNoWorkspaceBlame(t, leftovers)
}

// TestPackagesPersonUndoNamesUnremovableWorkspaceFolder is the control: the
// workspace folder itself cannot be removed, so the undo names the
// workspace. This holds before and after the change and must keep holding.
func TestPackagesPersonUndoNamesUnremovableWorkspaceFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	f := newB8GatewayFixture(t, true)
	bundle := b8ExtendedBundle(t, []string{specSourceID}, []string{"Writer"},
		b8WorkspaceElement(t, "undo-folder-probe", "Undo Folder Probe", []string{}))
	b8UploadBundle(t, f, bundle)
	preview := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
	require.Equal(t, "add", string(b8Row(t, preview.Items, "workspace:undo-folder-probe").Action),
		"control: the workspace is new to this install, so the import adds it")
	got := b8Apply(t, f, f.first, "replace", preview.PlanDigest, nil)
	require.Equal(t, http.StatusOK, got.Code, "the import applies; body=%s", got.Body)

	wsID := b8WorkspaceAddTarget(t, f)
	wsDir := workspace.WorkspaceDir(f.api.homePath, wsID)
	// No file is added: the imported workspace folder already holds files,
	// and it is their removal that the taken write right blocks. A changed
	// workspace would be kept by the undo instead of removed.
	require.NoError(t, os.Chmod(wsDir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(wsDir, 0o750) })

	undone := b8SessionCall(t, f.chain, f.first, http.MethodPost,
		"/api/v1/packages/import/"+f.id+"/undo", "application/json", nil)
	leftovers := undoOutcomeLeftovers(t, undone)
	named := false
	for _, entry := range leftovers {
		if strings.Contains(entry, "workspace:") {
			named = true
		}
	}
	require.True(t, named, "control: the undo names the workspace when its folder cannot be removed; got %v (undo status %d, body %s)", leftovers, undone.Code, undone.Body)
}
