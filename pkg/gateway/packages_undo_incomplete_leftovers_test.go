package gateway

// #1094 CA133: incomplete answers retain both repair targets and benign
// unverified names (CA78/80/123). The routes, work-files Undo, ImportLoop and
// collector stay real. GREEN and mutation proof are deferred to separate CHECK.

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Two unverified files plus one failed-removal entry give three leftovers.
// The 49/50/51 cap boundaries remain covered by the unchanged add-on rows.
const undoIncompleteUnverifiedFiles = 2

func undoIncompleteControl(t *testing.T, automatic bool) {
	t.Helper()
	s, paths := undoAddonUnverified(t, automatic, undoIncompleteUnverifiedFiles)
	var doc map[string]any
	if automatic {
		got := undoAddonHTTP(t, s.f, http.MethodPost, "/api/v1/packages/import/"+s.f.id+"/apply", b2ApplyBody(t, s.f.ws))
		requirePackageStatus(t, got, http.StatusInternalServerError, "import_rolled_back")
		var ok bool
		doc, ok = b2JSON(t, got.Body)["details"].(map[string]any)
		require.True(t, ok, "control: automatic complete answer has PackageImportUndoneDetails")
	} else {
		got := s.f.send(t, s.f.id, s.f.headers())
		undoAddonVerifiedAgentRemoved(t, s, undoRouteResult(t, s.f, got))
		doc = b2JSON(t, got.Body)
		j := s.f.journal(t)
		require.Equal(t, omnpkg.JournalRolledBack, j.State, "CA78: unverified files alone do not make person Undo incomplete")
		require.Equal(t, omnpkg.UndoPerson, j.UndoPolicy, "control: actual person policy")
	}
	undoAddonLeftovers(t, doc, s.ref, paths)
	undoAddonStraysRemain(t, s, paths)
	t.Logf("CA133 control: automatic=%t; same two unverified files without the repair blocker are NOT incomplete", automatic)
}

// Before checking the response, prove that the real inverse ran and collected
// the names, while the verified control disappeared and both strays survived.
func undoIncompleteCollected(t *testing.T, s undoAddonUnverifiedSetup, paths []string, policy string) {
	t.Helper()
	j := s.f.journal(t)
	require.Equal(t, omnpkg.JournalRollbackIncomplete, j.State, "instrument: real incomplete journal")
	require.Equal(t, policy, j.UndoPolicy, "instrument: correct real Undo policy")
	require.Len(t, j.Items, 1, "instrument: only the real work-files item was planned")
	it := j.Items[0]
	require.Equal(t, omnpkg.ElementTypeWorkFiles, it.Kind, "instrument: registered work-files inverse")
	require.Equal(t, omnpkg.ItemStateUndone, it.State, "CA78: benign unverified files did not fail the kind Undo")
	want := make([]string, 0, len(paths))
	for _, path := range paths {
		want = append(want, strings.TrimPrefix(path, "work/"))
	}
	require.Equal(t, want, it.Unverified, "instrument: real collector persisted every unproven file on its item")
	undoAddonStraysRemain(t, s, paths)
}

func undoIncompleteLeftovers(t *testing.T, got packageHTTP, s undoAddonUnverifiedSetup, paths []string, repair string) {
	t.Helper()
	details, ok := b2JSON(t, got.Body)["details"].(map[string]any)
	require.True(t, ok, "contract: incomplete answer uses PackageImportUndoneDetails")
	require.Equal(t, s.f.id, details["staging_id"], "contract: incomplete details names this import")
	left, ok := details["leftovers"].([]any)
	require.True(t, ok, "CA133: incomplete leftovers is an array, not absent or null")
	require.NotEmpty(t, left, "CA133: the actual failed-removal entry is present")
	assert.Equal(t, repair, left[0], "CA133: the repair target is FIRST, before benign unverified entries")
	want := make([]any, 0, len(paths))
	for _, path := range paths {
		// CA78/123, independently of production's entry builder: owner ref
		// plus the room-relative path, not work_files:<owner>/work/<path>.
		want = append(want, "unverified_addition:"+s.ref+"/"+path)
	}
	assert.ElementsMatch(t, want, left[1:], "CA133: incomplete leftovers include every exact unverified name, with no extras or duplicates")
	assert.Len(t, left, 1+len(paths), "CA133: incomplete leftovers list includes repair and unverified entries")
	assert.Equal(t, float64(1+len(paths)), details["leftover_count"], "CA133: leftover_count includes repair and unverified entries")
	require.NotContains(t, string(got.Body), s.f.api.homePath, "CA78/80: no absolute host path on the wire")
}

func TestPackageUndoIncompleteLeftovers_PersonRepairFirstAndFullCount(t *testing.T) {
	undoIncompleteControl(t, false)
	s, paths := undoAddonUnverified(t, false, undoIncompleteUnverifiedFiles)
	id := s.f.ids[0]
	// Reuse the real B2 incomplete-cascade mechanism: a nonempty directory
	// at the carry-forward file path cannot be removed as a file. No Undo mock.
	pairDir := b2SummaryPath(s.f.api.homePath, s.f.ws, id)
	blocker := filepath.Join(pairDir, "blocked.md")
	b2ForeignFile(t, blocker, "CA133 person repair blocker\n")
	got := s.f.send(t, s.f.id, s.f.headers())
	er := requirePackageStatus(t, got, http.StatusInternalServerError, "import_rollback_incomplete")
	require.Equal(t, "remove", packageDetail(er, "failed_step"), "contract: actual agent removal failed")
	require.Equal(t, id, packageDetail(er, "agent_id"), "contract: failed removal names the imported agent")
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(s.f.api.homePath), id+".json"), "instrument: failed cascade truly retained the agent record")
	require.Equal(t, "CA133 person repair blocker\n", string(fileBytes(t, blocker)), "instrument: real nonempty-directory blocker remains")
	undoIncompleteCollected(t, s, paths, omnpkg.UndoPerson)
	// Existing B2A-19 incomplete-cascade oracle names this retained record
	// agent_record; CA133 adds the exact unverified names AFTER that repair.
	undoIncompleteLeftovers(t, got, s, paths, "agent_record")
}

func TestPackageUndoIncompleteLeftovers_AutomaticRepairFirstAndFullCount(t *testing.T) {
	undoIncompleteControl(t, true)
	s, paths := undoAddonUnverified(t, true, undoIncompleteUnverifiedFiles)
	// Reuse D7-14's partial C1 fault: save the actual join self-row, then
	// refuse its removal at the filesystem boundary. The rollback stays real.
	saves := 0
	packageT5.SaveDelegation = func(home, wsID string, edges []workspace.DelegationEdge) error {
		require.Equal(t, s.f.api.homePath, home, "instrument: fault is scoped to this real home")
		require.Equal(t, s.f.ws, wsID, "instrument: fault is scoped to this real workspace")
		saves++
		if saves == 2 {
			return errors.New("CANARY_CA133_DELEGATION_UNDO_SAVE")
		}
		return workspace.SaveDelegation(home, wsID, edges)
	}
	got := undoAddonHTTP(t, s.f, http.MethodPost, "/api/v1/packages/import/"+s.f.id+"/apply", b2ApplyBody(t, s.f.ws))
	er := requirePackageStatus(t, got, http.StatusInternalServerError, "import_rollback_incomplete")
	require.Equal(t, 2, saves, "instrument: real join save, then exactly one failed C1 save")
	require.Equal(t, "C1", packageDetail(er, "failed_step"), "contract: delegation removal failed at C1")
	ids := s.f.journal(t).IDs()
	require.Len(t, ids, 1, "instrument: this failed apply attempted one actual agent")
	require.Equal(t, ids[0], packageDetail(er, "agent_id"), "contract: failed C1 names this apply's agent")
	b2RequireSelfRow(t, s.f.api.homePath, s.f.ws, ids[0])
	undoIncompleteCollected(t, s, paths, omnpkg.UndoAutomatic)
	require.NotContains(t, string(got.Body), "CANARY_CA133_DELEGATION_UNDO_SAVE", "contract: fault values stay private")
	undoIncompleteLeftovers(t, got, s, paths, "delegation_edges")
}
