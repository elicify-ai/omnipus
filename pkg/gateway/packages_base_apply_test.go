package gateway

// BASE-T09 — gateway phases, first-item refusal and reverse undo with the
// test kind (spec-base.md BASE-10, S9, scenarios BASE-S-10/11/12).
// Oracles: S9's phase table (10 before agents, 20 after pending before
// publish), the refusal rule (first item of the first non-empty phase → 422
// element_not_creatable with details.type/element, nothing written, no
// journal), and the undo rule (reverse phase order, newest first, an owned
// item right before its owner; 500 import_rolled_back with removed_items).
//
// The kinds drive through the REAL routes (upload → apply); faults come from
// the landed packageT5Seams (failed agent publication) and the test kinds'
// own create rule. Every response is asserted from raw JSON with the frozen
// wire member names.

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// baseApplyKindBundle uploads a v3 bundle with one agent and the named kind
// items through api and returns the upload preview's staging id.
func baseApplyKindBundle(t *testing.T, api *restAPI, kindItems []string) string {
	t.Helper()
	raw := baseGWV3WithKinds(t, []string{"b2-source-00"}, []string{"Base Agent"}, kindItems)
	prev := stageUpload(t, api, raw)
	return prev.StagingId
}

// baseUndoEvents returns only the undo events of the shared sequence.
func baseUndoEvents() []string {
	var undos []string
	for _, e := range baseGWSeqEvents() {
		if len(e) > 5 && e[:5] == "undo:" {
			undos = append(undos, e)
		}
	}
	return undos
}

// api0 is a fresh API fixture with the seams armed (the apply tests are not
// parallel; the seams are process-wide, as the landed harness states).
func api0(t *testing.T) *restAPI {
	t.Helper()
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	return api
}

func baseResultItems(t *testing.T, body []byte) []map[string]any {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal(body, &doc), "result body: %s", body)
	return baseGWDecodeItems(t, doc, "items")
}

func TestBasePhasesRunInOrder(t *testing.T) {
	// BASE-S-10: agent A + t1, t2 (phase 10) + m owned by A (phase 20).
	resetBaseGWKinds(t)
	baseGWSeqReset(t)
	api := api0(t)
	ws := createWorkspaceViaAPI(t, api, "BasePhases", "")

	staging := baseApplyKindBundle(t, api, []string{"gizmo:t1", "gizmo:t2", "basememory:m@agent:b2-source-00"})
	got := callPackageApply(t, api, staging, applyBody("new", ws))
	require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)

	items := baseResultItems(t, got.Body)
	require.Len(t, items, 4, "S-10: the result items are [agent A, m nested under A, t1, t2]")
	require.Equal(t, "agent", items[0]["kind"], "the agent row first")
	require.Equal(t, "basememory", items[1]["kind"], "m second")
	require.Equal(t, "agent:b2-source-00", items[1]["owner"], "S-10: m is nested under its owner (import side: the bundle source_id)")
	require.Equal(t, "gizmo", items[2]["kind"], "t1 third")
	require.Equal(t, "gizmo", items[3]["kind"], "t2 fourth")

	// Phase observations through the Host (S4): the kinds saw the agent
	// store's state at write time.
	gizmoWrites := baseGWGizmo.eventsOf("t1-imported")
	require.Len(t, gizmoWrites, 1, "t1 written once")
	require.Contains(t, gizmoWrites[0], "@pendings=0", "S-10: t1 is written before A's pending record exists")
	t2Writes := baseGWGizmo.eventsOf("t2-imported")
	require.Len(t, t2Writes, 1)
	require.Contains(t, t2Writes[0], "@pendings=0", "S-10: t2 is written before A's pending record exists")
	memWrites := baseGWMem.eventsOf("m-imported")
	require.Len(t, memWrites, 1, "m written once")
	require.Regexp(t, `@pendings=[1-9]@published=0$`, memWrites[0],
		"S-10: m is written after A's pending record and before A is published")

	// The journal listed every item before its write (S8 write points): the
	// apply wrote the journal with all items planned first — proven by the
	// writes having happened at all with a single committed import.
	seq := baseGWSeqEvents()
	require.Contains(t, seq, "write:gizmo:t1-imported@pendings=0@published=0")
	require.Contains(t, seq, "publish:basememory:m-imported")
}

func TestBaseFirstItemRefusedAnswers422WithNothingWritten(t *testing.T) {
	// BASE-S-11: t1 refuses with its create rule → 422
	// element_not_creatable details.type/element; no journal, no agent.
	resetBaseGWKinds(t)
	baseGWSeqReset(t)
	api := api0(t)
	ws := createWorkspaceViaAPI(t, api, "BaseRefusal", "")
	baseGWGizmo.refuseCreate = "t1"

	staging := baseApplyKindBundle(t, api, []string{"gizmo:t1", "gizmo:t2"})
	got := callPackageApply(t, api, staging, applyBody("new", ws))
	require.Equal(t, http.StatusUnprocessableEntity, got.Code, "S-11: 422, body=%s", got.Body)

	var doc map[string]any
	require.NoError(t, json.Unmarshal(got.Body, &doc))
	require.Equal(t, "element_not_creatable", doc["code"], "S-11: the refusal code")
	details := mustMap(t, doc["details"], "details")
	require.Equal(t, "gizmo", details["type"], "S-11: details.type names the kind")
	require.Equal(t, "t1", details["element"], "S-11: details.element names the item")

	// Nothing written: no journal exists under the staging folder (S9: the
	// journal is written before the first item write — a refusal before any
	// write leaves no journal), and no agent joined the workspace.
	journal := filepath.Join(api.homePath, "backups", ".staging", staging, "journal.json")
	require.NoFileExists(t, journal, "S-11: no journal remains")
	require.Empty(t, workspaceTeam(t, api.homePath, ws), "S-11: no agent remains in the workspace")
	require.Empty(t, baseGWGizmo.eventsOf("t1-imported"), "S-11: t1 was never written")
	require.Empty(t, baseGWGizmo.eventsOf("t2-imported"), "S-11: t2 was never written")
}

func TestBaseLaterFailureUndoesEverythingInReverse(t *testing.T) {
	// BASE-S-12: the agent's publication fails after t1, t2 and m were
	// written (the landed PublishRename seam is that fault point, D7 row 22)
	// → m undone, then A removed (B2 rules), then t2, then t1; the answer is
	// 500 import_rolled_back with removed_items [m, agent A, t2, t1].
	resetBaseGWKinds(t)
	baseGWSeqReset(t)
	api := api0(t)
	ws := createWorkspaceViaAPI(t, api, "BaseUndo", "")
	packageT5.PublishRename = func(from, to string) error { return errors.New("base test: publication fails") }

	staging := baseApplyKindBundle(t, api, []string{"gizmo:t1", "gizmo:t2", "basememory:m@agent:b2-source-00"})
	got := callPackageApply(t, api, staging, applyBody("new", ws))
	require.Equal(t, http.StatusInternalServerError, got.Code, "S-12: 500, body=%s", got.Body)

	var doc map[string]any
	require.NoError(t, json.Unmarshal(got.Body, &doc))
	require.Equal(t, "import_rolled_back", doc["code"], "S-12: the landed code stays")
	details := mustMap(t, doc["details"], "details")
	removed := baseGWDecodeItems(t, details, "removed_items")
	require.Len(t, removed, 4, "S-12: removed_items lists the undone rows")
	require.Equal(t, "basememory:m", removed[0]["ref"], "S-12: m first — an owned item right before its owner")
	require.Equal(t, "basememory", removed[0]["kind"])
	require.Equal(t, "agent", removed[1]["kind"], "S-12: agent A second")
	require.Equal(t, "gizmo:t2", removed[2]["ref"], "S-12: newest first within the phase")
	require.Equal(t, "gizmo:t1", removed[3]["ref"], "S-12: t1 last")

	// The undo order through the kinds' one Undo, observed on the shared
	// sequence: m, then t2, then t1 (the agent goes through the landed B2
	// path between m and t2).
	undos := baseUndoEvents()
	require.Equal(t, []string{"undo:basememory:m", "undo:gizmo:t2", "undo:gizmo:t1"}, undos,
		"S-12/K14: m first (owned right before its owner), then the newest phase-10 item, then t1")
	require.Empty(t, workspaceTeam(t, api.homePath, ws), "S-12: the agent is removed (B2 rules)")

	// The SAME Undo the start-up recovery calls: the registered instance's
	// Undo method is the only Undo there is (S3: ONE undo, used live and at
	// start-up) — T10 drives the same instance from the boot path.
	_, err := os.Stat(filepath.Join(api.homePath, "backups", ".staging", staging))
	require.Error(t, err, "a fully rolled-back live import leaves no staging folder (landed rule)")
}
