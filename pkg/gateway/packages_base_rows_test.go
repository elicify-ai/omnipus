package gateway

// BASE-T11 — `items` everywhere for agents (spec-base.md BASE-11, scenario
// BASE-S-17). Oracles: Part 2's PackageItemRow members and BASE-11's list
// (kind: agent, kind_label "Agents", agent_kind, bytes, files, secret_names,
// open_target: agent, new_id, workspace_id, final_name, renamed; landed
// elements, will_add, created, removed_with_work unchanged). Action words are
// the screen's table (Part 3) — the wire carries `action`, never a word.

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// baseUploadRaw uploads a bundle and returns the raw preview answer.
func baseUploadRaw(t *testing.T, api *restAPI, raw []byte) packageHTTP {
	t.Helper()
	return callPackageImport(t, api, raw)
}

func TestBaseAgentRowsInItemsEverywhere(t *testing.T) {
	resetBaseGWKinds(t)
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	ws := createWorkspaceViaAPI(t, api, "BaseRows", "")

	// Review: plan.items holds both agent rows in B2 order, and elements
	// stays as B2 wrote it.
	planBody := `{"scope":"agents","agent_ids":["` + specSourceID + `","b2-source-01"]}`
	got := callPackagePlanCreate(t, api, planBody)
	require.Equal(t, http.StatusCreated, got.Code, "plan created; body=%s", got.Body)
	var plan map[string]any
	require.NoError(t, json.Unmarshal(got.Body, &plan))
	items := baseGWDecodeItems(t, plan, "items")
	require.Len(t, items, 2, "S-17: plan.items holds both agent rows")
	require.Equal(t, "agent", items[0]["kind"], "BASE-11: every row is kind agent")
	require.Equal(t, "Agents", items[0]["kind_label"], "BASE-11: kind_label is server-written")
	require.Equal(t, "export", items[0]["action"], "BASE-11: review rows carry action export")
	require.Greater(t, items[0]["bytes"], float64(0), "BASE-11: the agent row carries bytes")
	require.NotEmpty(t, items[0]["files"], "BASE-11: the agent row carries its files")
	_, hasElements := plan["elements"]
	require.True(t, hasElements, "BASE-11: landed elements stays in the plan answer")

	// Import: preview.items and result.items for a two-agent bundle.
	raw := baseGWV3WithKinds(t, []string{"b2-source-00", "b2-source-01"}, []string{"Base Agent", "Second Agent"}, nil)
	up := baseUploadRaw(t, api, raw)
	require.Equal(t, http.StatusOK, up.Code, "upload accepted; body=%s", up.Body)
	var preview map[string]any
	require.NoError(t, json.Unmarshal(up.Body, &preview))
	prevItems := baseGWDecodeItems(t, preview, "items")
	require.Len(t, prevItems, 2, "S-17: preview.items holds both agent rows")
	for _, row := range prevItems {
		require.Equal(t, "agent", row["kind"])
		require.Equal(t, "add", row["action"], "BASE-11: preview rows carry action add")
		require.NotEmpty(t, row["proposed_name"], "BASE-11: preview rows carry the provisional name")
	}
	_, hasWillAdd := preview["will_add"]
	require.True(t, hasWillAdd, "BASE-11: landed will_add stays in the preview answer")
	stagingID, ok := preview["staging_id"].(string)
	require.True(t, ok, "the preview names the staging id")

	applied := callPackageApply(t, api, stagingID, applyBody("new", ws))
	require.Equal(t, http.StatusOK, applied.Code, "body=%s", applied.Body)
	var result map[string]any
	require.NoError(t, json.Unmarshal(applied.Body, &result))
	resItems := baseGWDecodeItems(t, result, "items")
	require.Len(t, resItems, 2, "S-17: result.items holds both agent rows")
	_, hasCreated := result["created"]
	require.True(t, hasCreated, "BASE-11: landed created stays in the result answer")
	for _, row := range resItems {
		require.Equal(t, "agent", row["kind"])
		require.Equal(t, "add", row["action"], "BASE-11: result rows carry action add")
		require.NotEmpty(t, row["new_id"], "BASE-11: the result row carries new_id")
		require.Equal(t, ws, row["workspace_id"], "BASE-11: the result row carries workspace_id")
		require.NotEmpty(t, row["final_name"], "BASE-11: the result row carries final_name")
		require.Equal(t, false, row["renamed"], "BASE-11: no clash, so renamed is false")
		require.Equal(t, "agent", row["open_target"], "BASE-11: open_target sends Open to the agent")
	}
	require.Contains(t, applied.Body, []byte(`"secret_names"`),
		"BASE-11: the agent rows carry their secret_names member")
}
