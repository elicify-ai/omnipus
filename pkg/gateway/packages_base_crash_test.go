package gateway

// BASE-T07b (gateway half) — write-ahead crash points (spec-base.md r3
// BASE-09b, S8 W1/W4/W6, DBASE-3 rows 9–13, grill GB-02). Oracles:
//
//	W1  the prepare writes the version-2 journal with EVERY item `planned`
//	    (Identity, Fingerprint, Target included) and syncs it before the
//	    first side effect — a crash at the first apply step leaves a journal
//	    that already names every item, and no kind write has run;
//	W4  after each side effect the item is checkpointed with its
//	    WrittenFingerprint, so a crash later in the apply leaves durable
//	    per-item evidence on disk;
//	K5  a crashed import's journal is recovered at the next boot: not
//	    everything present → the whole import is undone, the staging
//	    settles, one audit entry says rolled_back.
//
// The landed seam's step names are used: "E1" is the first apply step
// (directly after the journal write), "E4" runs after the writes and before
// the join, "rename" crashes inside the join helper's lock hold with the
// agent published and the journal still started. BE1's base loop adds the
// kind-phase steps; these tests bind to the landed names and fail loudly
// (never skip) where the base behaviour is still missing — that failure IS
// the RED state of this lane.

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// baseCrashFixture drives one import of a kinds bundle to a crash point and
// returns the api, the staging id and the workspace name.
func baseCrashFixture(t *testing.T) (api *restAPI, staging, workspace string) {
	t.Helper()
	resetBaseGWKinds(t)
	baseGWSeqReset(t)
	api = packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	workspace = createWorkspaceViaAPI(t, api, "BaseCrash", "")
	raw := baseGWV3WithKinds(t, []string{"b2-source-00"}, []string{"Base Agent"}, []string{"gizmo:t1", "gizmo:t2"})
	staging = baseStagedUpload(t, api, raw)
	return api, staging, workspace
}

// baseJournalDoc reads the staging folder's journal as raw JSON.
func baseJournalDoc(t *testing.T, homePath, staging string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(b2JournalPath(homePath, staging))
	require.NoError(t, err, "the journal is on disk")
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc), "the journal is valid JSON")
	return doc
}

func TestBaseCrashAtFirstStepWritesTheJournalBeforeAnySideEffect(t *testing.T) {
	// W1: the journal names every item planned BEFORE the first side effect.
	api, staging, ws := baseCrashFixture(t)
	packageT5.CrashAt = "E1"
	crashed := callPackageApply(t, api, staging, applyBody("new", ws))
	require.NotEqual(t, http.StatusOK, crashed.Code, "the crash stopped the import")
	packageT5.CrashAt = ""

	require.Empty(t, baseUndoEvents(), "a crash before the first side effect ran no undo")

	doc := baseJournalDoc(t, api.homePath, staging)
	require.Equal(t, "started", doc["state"], "the crashed apply's journal is still started")
	items, ok := doc["items"].([]any)
	require.True(t, ok, "W1: the journal carries the items array (version 2)")
	require.Len(t, items, 3, "W1: every item of the bundle is in the journal (agent, gizmo:t1, gizmo:t2)")
	states := map[string]any{}
	for _, row := range items {
		m, _ := row.(map[string]any)
		ref, _ := m["ref"].(string)
		states[ref] = m["state"]
		require.Contains(t, m, "fingerprint", "W1: the planned item carries its pre-minted fingerprint")
	}
	for _, ref := range []string{"gizmo:t1", "gizmo:t2"} {
		require.Equal(t, "planned", states[ref], "W1: %s is planned before the first side effect", ref)
	}
	require.Empty(t, baseGWKindWrites(), "W1: no kind write ran before the crash point")

	// K5: the next boot recovers the crashed import — nothing was written,
	// so the rollback completes quietly and the staging settles.
	audit := b2RecordAudit(t)
	b2Boot(t, api.homePath)
	b2SettledStaging(t, api.homePath, staging)
	b2WantRecoveryAudit(t, *audit, staging, "rolled_back")
	require.NoFileExists(t, b2JournalPath(api.homePath, staging),
		"the finished recovery deletes the journal")
}

func TestBaseCrashAfterWritesLeavesCheckpointedItemsAndBootRollsBack(t *testing.T) {
	// W4: a crash after the writes leaves every side effect's durable
	// evidence — item written/published with its WrittenFingerprint on disk —
	// and K5 rolls the whole import back at the next boot.
	api, staging, ws := baseCrashFixture(t)
	packageT5.CrashAt = "E4"
	crashed := callPackageApply(t, api, staging, applyBody("new", ws))
	require.NotEqual(t, http.StatusOK, crashed.Code, "the crash stopped the import")
	packageT5.CrashAt = ""

	doc := baseJournalDoc(t, api.homePath, staging)
	items, _ := doc["items"].([]any)
	require.NotEmpty(t, items, "W4: the journal carries the items")
	for _, row := range items {
		m, _ := row.(map[string]any)
		ref, _ := m["ref"].(string)
		if ref == "" {
			continue
		}
		state, _ := m["state"].(string)
		require.Contains(t, []string{"written", "published", "planned"}, state,
			"W4: %s sits at a checkpointed state (planned = its side effect has not run)", ref)
		if state == "written" {
			require.NotEmpty(t, m["written_fingerprint"],
				"W4: %s was checkpointed with its WrittenFingerprint", ref)
		}
	}

	// K5: the next boot undoes everything the import wrote (U1 automatic),
	// including every kind item, and settles the staging.
	audit := b2RecordAudit(t)
	b2Boot(t, api.homePath)
	b2SettledStaging(t, api.homePath, staging)
	b2WantRecoveryAudit(t, *audit, staging, "rolled_back")
	require.NoFileExists(t, b2JournalPath(api.homePath, staging))
	require.Empty(t, workspaceTeam(t, api.homePath, ws), "K5: the workspace team is as before the import")
	// The kind items the crash left written are undone at boot.
	require.Contains(t, baseUndoEvents(), "undo:gizmo:t2", "K5: the written kind item is undone at boot")
	require.Contains(t, baseUndoEvents(), "undo:gizmo:t1", "K5: every written item is undone at boot")
}

func TestBaseCrashInsideJoinHelperBootRollsBackThePublishedAgent(t *testing.T) {
	// The "rename" crash: the last agent was published, the journal is still
	// started (the commit point is the journal flip) → K5 keeps nothing: the
	// boot rolls the import back, the published agent is unpublished and
	// discarded, the workspace is untouched.
	api, staging, ws := baseCrashFixture(t)
	packageT5.CrashAt = "rename"
	crashed := callPackageApply(t, api, staging, applyBody("new", ws))
	require.NotEqual(t, http.StatusOK, crashed.Code, "the crash stopped the import")
	packageT5.CrashAt = ""
	require.FileExists(t, b2JournalPath(api.homePath, staging),
		"the commit point never passed: the journal is still on disk")

	audit := b2RecordAudit(t)
	b2Boot(t, api.homePath)
	b2SettledStaging(t, api.homePath, staging)
	b2WantRecoveryAudit(t, *audit, staging, "rolled_back")
	require.Empty(t, workspaceTeam(t, api.homePath, ws), "K5: the team is as before the import")
	require.NoFileExists(t, b2JournalPath(api.homePath, staging))
}

// baseGWKindWrites returns the write events of the fake gateway kinds.
func baseGWKindWrites() []string {
	var out []string
	for _, e := range baseGWSeqEvents() {
		if len(e) > 6 && e[:6] == "write:" {
			out = append(out, e)
		}
	}
	return out
}
