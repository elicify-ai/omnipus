// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Rows for a failed import or undo naming what really survived. When an
// installed-programs or document-cache folder of the import cannot be
// removed, the leftovers list must name exactly that kind
// ("installed_programs_or_document_cache") and must not name the pending
// record, the agent folder or the workspace folder, which did NOT survive.
// On the state before the change, the lists name the wrong things, so the
// red rows below fail on their leftovers assertions, not on missing
// symbols. Expected values come from the fixing decision, not from any
// implementation.
//
// Removal failure is injected the way the neighbouring rows do it: a folder
// that holds a file and has its write right taken (0500), so only a
// non-root user sees the failure. The agent id is only known during the
// run, so the programs folder is created inside the DiscardPending seam,
// which runs after the pending record was written and receives the id.

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// placesLeftoverName is the leftover kind the decision fixes: one name for
// an installed-programs folder or a document-cache folder that survived.
const placesLeftoverName = "installed_programs_or_document_cache"

// packageDetailStrings reads an array-valued detail from an error body.
func packageDetailStrings(er generated.ErrorResponse, key string) []string {
	if er.Details == nil {
		return nil
	}
	v, ok := (*er.Details)[key]
	if !ok || v == nil {
		return nil
	}
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// packageDetailNumber reads a number-valued detail from an error body.
func packageDetailNumber(er generated.ErrorResponse, key string) (float64, bool) {
	if er.Details == nil {
		return 0, false
	}
	v, ok := (*er.Details)[key]
	if !ok || v == nil {
		return 0, false
	}
	n, ok := v.(float64)
	return n, ok
}

// plantUnremovablePlaces creates the installed-programs folder of one agent
// or workspace key with a file inside and takes its write right, so the
// removal fails for a non-root user. It returns the folder it created.
func plantUnremovablePlaces(home, key string) string {
	dir := filepath.Join(home, "toolchains", "environment", "local", key)
	_ = os.MkdirAll(filepath.Join(dir, "env", "bin"), 0o750)
	_ = os.WriteFile(filepath.Join(dir, "env", "bin", "tool"), []byte("#!/bin/sh\n"), 0o755)
	_ = os.Chmod(dir, 0o500)
	return dir
}

// TestPackagesApply_RollbackNamesSurvivingPlaces is S-F1 row 4: an import
// that fails before the commit point, after the pending agent was made,
// whose programs folder cannot be removed, names exactly the surviving kind
// in the rollback answer. Before the change this fails: the body names the
// pending record and the agent folder instead.
func TestPackagesApply_RollbackNamesSurvivingPlaces(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	api := packageAPI(t)
	usePackageSeams(t)
	ws := createWorkspaceViaAPI(t, api, "Research", "notes")
	// The planted folder keeps its reduced write right until the row ends:
	// the right comes back in t.Cleanup, so the row's own clean-up can
	// remove the temporary folder even when an assertion fails earlier.
	var planted []string
	packageT5.CrashAt = "membership"
	packageT5.DiscardPending = func(id string) error {
		planted = append(planted, plantUnremovablePlaces(api.homePath, filepath.Join("agents", id)))
		return agentstore.New(api.homePath).DiscardPending(id)
	}
	t.Cleanup(func() {
		for _, dir := range planted {
			_ = os.Chmod(dir, 0o750)
		}
	})

	prev := stageUpload(t, api, validMainPackage(t))
	got := callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
	er := requirePackageStatus(t, got, http.StatusInternalServerError, omnpkg.CodeImportRollbackIncomplete)

	require.Equal(t, "C2", packageDetail(er, "failed_step"), "the failed step is the discard")
	leftovers := packageDetailStrings(er, "leftovers")
	require.Equal(t, []string{placesLeftoverName}, leftovers,
		"the body must name exactly the surviving programs-or-cache kind; the pending record "+
			"and the agent folder did NOT survive")
	count, ok := packageDetailNumber(er, "leftover_count")
	require.True(t, ok, "the body must carry a numeric leftover_count, got %#v",
		(*er.Details)["leftover_count"])
	require.Equal(t, float64(1), count, "exactly one leftover kind survived")

	raw, err := json.Marshal(er)
	require.NoError(t, err)
	require.NotContains(t, string(raw), api.homePath,
		"the body for a person must not carry a path of the data folder")
}

// TestPackagesApply_RollbackSecondAgentNamesSurvivingPlaces is S-F1 row 5:
// an import with TWO agents fails before the commit point, so the undo runs
// both agent branches. The crash seam fires once before any join and
// attributes the failure to the first bundle agent, so the SECOND bundle
// agent is the one that takes the plain discard; the first agent's discard
// runs inside its compensation. The undo walks the agents in reverse
// manifest order, so the order is fixed by the row: the second agent's
// discard runs first and the answer names it as where the undo stopped, the
// attributed agent's discard runs second. Each discard whose programs
// folder cannot be removed names exactly the surviving programs-or-cache
// kind, once per agent — neither branch may name the pending record or the
// agent folder, which both removed. Before the change the answer names the
// wrong things, so this fails.
func TestPackagesApply_RollbackSecondAgentNamesSurvivingPlaces(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	api := packageAPI(t)
	usePackageSeams(t)
	ws := createWorkspaceViaAPI(t, api, "Research", "notes")
	// The planted folder keeps its reduced write right until the row ends:
	// the right comes back in t.Cleanup, so the row's own clean-up can
	// remove the temporary folder even when an assertion fails earlier.
	var planted []string
	var discards []string
	packageT5.CrashAt = "membership"
	packageT5.DiscardPending = func(id string) error {
		planted = append(planted, plantUnremovablePlaces(api.homePath, filepath.Join("agents", id)))
		discards = append(discards, id)
		return agentstore.New(api.homePath).DiscardPending(id)
	}
	t.Cleanup(func() {
		for _, dir := range planted {
			_ = os.Chmod(dir, 0o750)
		}
	})
	bundle := b8ExtendedBundle(t, []string{specSourceID, "second-agent-source"}, []string{"Writer", "Second"})
	prev := stageUpload(t, api, bundle)
	got := callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
	er := requirePackageStatus(t, got, http.StatusInternalServerError, omnpkg.CodeImportRollbackIncomplete)

	leftovers := packageDetailStrings(er, "leftovers")
	require.Equal(t, []string{placesLeftoverName, placesLeftoverName}, leftovers,
		"each of the two agent undo branches must name exactly the surviving programs-or-cache "+
			"kind, once per agent: neither the plain discard nor the compensation may name the "+
			"pending record or the agent folder, which both removed")
	count, ok := packageDetailNumber(er, "leftover_count")
	require.True(t, ok, "the body must carry a numeric leftover_count, got %#v",
		(*er.Details)["leftover_count"])
	require.Equal(t, float64(2), count, "one surviving kind per agent, and the import had two agents")
	require.Equal(t, "C2", packageDetail(er, "failed_step"), "both branches stop at the discard step")
	require.Len(t, discards, 2,
		"both agents' discards ran: the not-published branch's and the compensation's")
	require.NotEqual(t, discards[0], discards[1],
		"the two discards belong to the two different agents of the bundle")
	require.Equal(t, discards[0], packageDetail(er, "agent_id"),
		"where the undo stopped is the FIRST discard: the second bundle agent's plain discard, "+
			"which the reverse undo order runs before the attributed agent's compensation")
}

// TestPackagesRecoveryAuditNamesSurvivingPlaces is S-F1 row 6: start-up
// recovery of an unfinished import whose programs folder cannot be removed
// records the audit entry with the surviving kind and its count; once the
// write right is given back, the next recovery settles the import. Before
// the change the audit entry carries no such leftovers, so the row fails.
func TestPackagesRecoveryAuditNamesSurvivingPlaces(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	api := packageAPI(t)
	usePackageSeams(t)
	ws := createWorkspaceViaAPI(t, api, "Research", "notes")
	// As in the rollback row: the planted folder's write right comes back in
	// t.Cleanup, so the row's own clean-up survives an earlier failure.
	var planted []string
	packageT5.CrashAt = "membership"
	packageT5.DiscardPending = func(id string) error {
		planted = append(planted, plantUnremovablePlaces(api.homePath, filepath.Join("agents", id)))
		return agentstore.New(api.homePath).DiscardPending(id)
	}
	t.Cleanup(func() {
		for _, dir := range planted {
			_ = os.Chmod(dir, 0o750)
		}
	})
	prev := stageUpload(t, api, validMainPackage(t))
	got := callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
	requirePackageStatus(t, got, http.StatusInternalServerError, omnpkg.CodeImportRollbackIncomplete)

	// Start-up recovery runs against the fault the import left behind.
	var auditEntries []map[string]any
	packageT5 = packageT5Seams{}
	packageT5.AuditWrite = func(kind string, fields map[string]string) error {
		entry := map[string]any{"kind": kind}
		for k, v := range fields {
			entry[k] = v
		}
		auditEntries = append(auditEntries, entry)
		return nil
	}
	require.NoError(t, api.recoverImportsBeforeRoster(packageCtx(t)))

	var incomplete map[string]any
	for _, entry := range auditEntries {
		if entry["outcome"] == string(omnpkg.JournalRollbackIncomplete) {
			incomplete = entry
		}
	}
	require.NotNil(t, incomplete, "recovery must record the rollback_incomplete audit entry")
	// The audit seam hands the fields as text, so the leftovers arrive as one
	// encoded list and the count as the text of its number: the entry must
	// name the surviving kind and none of the kinds that did NOT survive.
	leftovers, _ := incomplete["leftovers"].(string)
	require.NotEmpty(t, leftovers, "the audit entry must carry the surviving leftovers")
	require.Contains(t, leftovers, placesLeftoverName,
		"the audit entry must name the surviving programs-or-cache kind")
	require.NotContains(t, leftovers, omnpkg.LeftoverPendingRecord,
		"the pending record did NOT survive; the audit entry must not name it")
	require.NotContains(t, leftovers, omnpkg.LeftoverAgentFolder,
		"the agent folder did NOT survive; the audit entry must not name it")
	require.Equal(t, "1", incomplete["leftover_count"], "exactly one leftover kind survived")

	// The write right comes back; the next recovery settles the import.
	for _, dir := range planted {
		require.NoError(t, os.Chmod(dir, 0o700))
	}
	packageT5 = packageT5Seams{}
	require.NoError(t, api.recoverImportsBeforeRoster(packageCtx(t)))
	// Settled means settled on the disk, where start-up recovery works: the
	// staging's journal reads as settled, or its staging folder is gone.
	// The in-memory register of this same process proves nothing about a
	// real restart.
	journalPath := filepath.Join(api.homePath, "backups", ".staging", prev.StagingId)
	if j, jerr := omnpkg.ReadJournal(journalPath); jerr == nil {
		require.NotEqual(t, omnpkg.JournalRollingBack, j.State,
			"the import's journal on disk must be settled after the recovery ran, state %q", j.State)
		require.NotEqual(t, omnpkg.JournalRollbackIncomplete, j.State,
			"the import's journal on disk must be settled after the recovery ran, state %q", j.State)
	} else {
		require.True(t, errors.Is(jerr, os.ErrNotExist),
			"the staging journal must be settled on disk or gone, read error: %v", jerr)
	}
}

// TestPackagesRollbackPlainDiscardKeepsOldLeftovers is the S-F1 row 7
// control: a discard that fails for the old reason (the seam returns a plain
// error) keeps the old leftovers. This row must pass before AND after the
// change; a red here means the old reason lost its naming.
func TestPackagesRollbackPlainDiscardKeepsOldLeftovers(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	ws := createWorkspaceViaAPI(t, api, "Research", "notes")
	packageT5.CrashAt = "membership"
	packageT5.DiscardPending = func(string) error { return errors.New("pending remains") }

	prev := stageUpload(t, api, validMainPackage(t))
	got := callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
	er := requirePackageStatus(t, got, http.StatusInternalServerError, omnpkg.CodeImportRollbackIncomplete)

	require.Equal(t, "C2", packageDetail(er, "failed_step"))
	leftovers := packageDetailStrings(er, "leftovers")
	require.Equal(t, []string{omnpkg.LeftoverPendingRecord, omnpkg.LeftoverAgentFolder}, leftovers,
		"the control: a plain discard failure keeps the pending-record and agent-folder leftovers")
}
