package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// b2DelegationPath is the path of workspace ws's delegation record.
func b2DelegationPath(t *testing.T, home, ws string) string {
	t.Helper()
	path, err := workspace.DelegationStorePath(home, ws)
	require.NoError(t, err)
	return path
}

// b2MakeIncomplete rewrites workspace ws's delegation record by a direct write
// so that the strict reader (DB2-29) cannot read it completely, and returns the
// bytes it wrote. Every element the record already holds stays (the import's own
// self-rows included); the kind "malformed" replaces the whole file by text that
// is not JSON. id is the agent an invalid element names.
func b2MakeIncomplete(t *testing.T, home, ws, kind, id string) string {
	t.Helper()
	path := b2DelegationPath(t, home, ws)
	if kind == "malformed" {
		b2ForeignFile(t, path, "{")
		return "{"
	}
	var doc map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(fileBytes(t, path), &doc), "fixture: the record was readable")
	var rows []json.RawMessage
	require.NoError(t, json.Unmarshal(doc["delegation"], &rows), "fixture: the record lists its elements")
	require.NotEmpty(t, rows, "fixture: the record holds at least one element")
	var first workspace.DelegationEdge
	require.NoError(t, json.Unmarshal(rows[0], &first))
	extra := ""
	switch kind {
	case "invalid_element":
		extra = fmt.Sprintf(`{"from_agent":%q,"to_agent":"","modes":["direct"],"depth":3}`, id)
	case "duplicate_pair":
		extra = fmt.Sprintf(`{"from_agent":%q,"to_agent":%q,"modes":["task"],"depth":3}`, first.FromAgent, first.ToAgent)
	case "unknown_field":
		extra = `{"from_agent":"foreign-p","to_agent":"foreign-q","modes":["direct"],"depth":5,"future_permission":"preserve"}`
	default:
		require.Failf(t, "unknown kind of incompleteness", "%s", kind)
	}
	rows = append(rows, json.RawMessage(extra))
	var err error
	doc["delegation"], err = json.Marshal(rows)
	require.NoError(t, err)
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, raw, 0o600))
	return string(raw)
}

// b2RecordedSelfRows lists, per item, the seeded_self_row the operation record
// holds, as compact JSON (the text "null" when the item recorded none).
func b2RecordedSelfRows(t *testing.T, home string) []string {
	t.Helper()
	var doc struct {
		Items []struct {
			SeededSelfRow json.RawMessage `json:"seeded_self_row"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(fileBytes(t, b2OperationPath(home, b2ApplyID)), &doc))
	rows := make([]string, 0, len(doc.Items))
	for _, item := range doc.Items {
		var compact bytes.Buffer
		require.NoError(t, json.Compact(&compact, item.SeededSelfRow), "every item records its seeded_self_row")
		rows = append(rows, compact.String())
	}
	return rows
}

// b2RowsMinus returns rows without one occurrence of each element of drop.
func b2RowsMinus(rows []string, drop ...string) []string {
	out := append([]string{}, rows...)
	for _, d := range drop {
		for i, row := range out {
			if row == d {
				out = append(out[:i], out[i+1:]...)
				break
			}
		}
	}
	return out
}

// b2SelfRowPresent reports whether the delegation record at path holds the
// (id, id) element; ok is false when the file cannot be read or parsed. It never
// fails the test, so a fault callback can call it.
func b2SelfRowPresent(path, id string) (present, ok bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, false
	}
	var doc struct {
		Delegation []workspace.DelegationEdge `json:"delegation"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return false, false
	}
	for _, edge := range doc.Delegation {
		if edge.FromAgent == id && edge.ToAgent == id {
			return true, true
		}
	}
	return false, true
}

// B2-S-077 (a) control, with the publication-time half of B2-S-075 and the
// success half of B2-S-137: a 2-agent import into a workspace with a valid
// foreign graph adds each agent's recorded self-row byte for byte and leaves the
// foreign element untouched. (The refusals of the incomplete graphs are
// TestPackagesB2DelegationTwoAgentPrepare.)
func TestPackagesB2ImportKeepsForeignRowsAndRecordsSelfRows(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	ws := createWorkspaceViaAPI(t, api, "B2 graph", "")
	b2DelegationRecord(t, api.homePath, ws, "valid")
	foreign := b2DelegationRows(t, api.homePath, ws)
	require.Len(t, foreign, 1, "fixture: one foreign element")
	staging := b2Preview(t, api, "Agent 1", "Agent 2").StagingId
	got := callPackageApply(t, api, staging, b2ApplyIDBody(t, ws))
	require.Equal(t, http.StatusOK, got.Code, "the valid-graph control imports both agents; body=%s", got.Body)
	recorded := b2RecordedSelfRows(t, api.homePath)
	require.Len(t, recorded, 2)
	for _, row := range recorded {
		require.NotEqual(t, "null", row, "no agent is excluded, so each item records its self-row")
	}
	require.ElementsMatch(t, append(append([]string{}, foreign...), recorded...), b2DelegationRows(t, api.homePath, ws),
		"each stored self-row equals the recorded seeded_self_row byte for byte; the foreign element is untouched")
	doc := b2ReadOperation(t, api.homePath, b2ApplyID)
	team := workspaceTeam(t, api.homePath, ws)
	require.Contains(t, team, b2DocItemID(t, doc, 0))
	require.Contains(t, team, b2DocItemID(t, doc, 1))
}

// B2-S-077 (b) and the inventory variant of B2-S-076 (RED for R5-MAJ-003): the
// record becomes incomplete after agent 1 is published and before agent 2's
// join, and stays so. The pause is agent 1's PublishRename seam (inside its join
// hold, after its self-row is stored); agent 2's join then reads the incomplete
// graph and refuses. The undo's inventory cannot read W completely, so agent 1 is
// not_checked and (revision 7) removed with its work, while W's record stays
// byte-identical to the incomplete bytes the test wrote.
func TestPackagesB2IncompleteGraphAfterFirstPublication(t *testing.T) {
	for _, kind := range []string{"invalid_element", "duplicate_pair", "unknown_field", "malformed"} {
		t.Run(kind, func(t *testing.T) {
			var written string
			var audit *[]b2AuditEntry
			r := b2RunUndo(t, b2UndoOpts{count: 2, hookAt: 1,
				prepare: func(t *testing.T, r *b2UndoRun) {
					audit = b2RecordAudit(t)
					b2DelegationRecord(t, r.api.homePath, r.ws, "valid")
				},
				hook: func(t *testing.T, r *b2UndoRun, _ []string) {
					written = b2MakeIncomplete(t, r.api.homePath, r.ws, kind, r.current())
				}})
			id, _ := b2RequireRemovedWithWork(t, r, audit, "not_checked")
			require.Equal(t, written, string(fileBytes(t, b2DelegationPath(t, r.api.homePath, r.ws))),
				"W's delegation record is byte-identical to the bytes the test wrote: no path rewrote it")
			wire := r.wire(t)
			require.Contains(t, b2LeftInPlace(wire, id), "delegation_not_edited")
			require.Empty(t, b2Remaining(wire, id), "no still_present item")
			second := r.ids(t)[1]
			require.NotContains(t, workspaceTeam(t, r.api.homePath, r.ws), second, "agent 2 never joined the incomplete workspace")
			undo := r.undo(t)
			require.Equal(t, "step_failed", undo["reason_code"])
			message, _ := undo["reason_message"].(string)
			require.Contains(t, message, "Agent 2", "the reason names the agent that could not be added")
		})
	}
}

// B2-S-077 (c): agent 2's publish fails after its join, so its compensation
// runs, while the test, paused before the rename, adds foreign edges naming
// agent 2. The compensation removes only agent 2's recorded self-row and team
// entry; agent 1 is unused on a complete graph and is removed; every other
// element, the added edges included, is byte-identical.
func TestPackagesB2CompensationKeepsEdgesNamingTheFailedAgent(t *testing.T) {
	var atFailure []string
	r := b2RunUndo(t, b2UndoOpts{count: 2, failAt: 2,
		prepare: func(t *testing.T, r *b2UndoRun) { b2DelegationRecord(t, r.api.homePath, r.ws, "valid") },
		hook: func(t *testing.T, r *b2UndoRun, _ []string) {
			failing := r.current()
			b2AddEdge(t, r.api.homePath, r.ws, b2Edge("foreign-x", failing))
			b2AddEdge(t, r.api.homePath, r.ws, b2Edge(failing, "foreign-y"))
			atFailure = b2DelegationRows(t, r.api.homePath, r.ws)
		}})
	requirePackageStatus(t, r.got, http.StatusInternalServerError, "import_rolled_back")
	doc := r.doc(t)
	require.Equal(t, "undone", doc["state"])
	require.Equal(t, []string{"removed", "not_added"}, b2Outcomes(t, doc), "agent 1 was unused on a complete graph")
	b2RequireNoRemovedWork(t, r.undo(t))
	for _, id := range r.ids(t) {
		b2RequireOnNoTeam(t, r.api.homePath, id)
	}
	require.Len(t, atFailure, 5, "fixture: the foreign element, both self-rows and the two added edges")
	recorded := b2RecordedSelfRows(t, r.api.homePath)
	require.Equal(t, b2RowsMinus(atFailure, recorded...), b2DelegationRows(t, r.api.homePath, r.ws),
		"only the two recorded self-rows are removed; every other element, the added edges included, is unchanged")
}
