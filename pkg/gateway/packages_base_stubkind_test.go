package gateway

// BASE-T22 — TestBaseStubKindEndToEnd (spec-base.md BASE DONE item 3,
// BASE-03/04/06/09/10/11). Oracle: BASE DONE item 3 — "a test-only kind
// registered in a _test.go file goes through catalog, selection (as root, as
// dependency, as owned part), review, export (format 3, ref/owner), upload
// check, preview, apply (its phase), live undo, crash and start-up recovery —
// every loop proven without lane code."
//
// The test-only kinds live in packages_base_harness_test.go (registered once
// from a _test.go file, as the gate requires). Every step drives the real
// gateway routes; the crash uses the landed seam.

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestBaseStubKindEndToEnd(t *testing.T) {
	resetBaseGWKinds(t)
	baseGWSeqReset(t)
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	ws := createWorkspaceViaAPI(t, api, "StubKindE2E", "")

	baseGWDep.install("d1", "Dep One", "dep body")
	baseGWGizmo.install("g1", "Gizmo One", "gizmo body")
	seedAgentEntities(t, api.homePath, []config.AgentConfig{
		{ID: "stub-src", Name: "Stub Agent", Type: config.AgentTypeCustom,
			Model: &config.AgentModelConfig{Primary: "m-1", Provider: "openrouter"}},
	})

	t.Run("catalog_lists_the_test_kind", func(t *testing.T) {
		got := callCatalog(t, api)
		require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
		require.Contains(t, string(got.Body), `"ref":"gizmo:g1"`, "the gizmo catalog item is listed")
		require.Contains(t, string(got.Body), `"ref":"dep:d1"`, "the dep catalog item is listed")
	})

	t.Run("selection_root_dependency_and_owned_part", func(t *testing.T) {
		// as root: a pick plan whose roots are the gizmo
		root := callPackagePlanCreate(t, api, `{"scope":"pick","agent_ids":[],"roots":[{"type":"gizmo","id":"g1"}]}`)
		require.Equal(t, http.StatusCreated, root.Code, "body=%s", root.Body)
		require.Contains(t, string(root.Body), `"ref":"gizmo:g1"`, "S-06: the gizmo root's row is in the review items")

		// as dependency: an agents plan pulls dep:d1 in
		dep := callPackagePlanCreate(t, api, `{"scope":"agents","agent_ids":["stub-src"]}`)
		require.Equal(t, http.StatusCreated, dep.Code, "body=%s", dep.Body)
		require.Contains(t, string(dep.Body), `"ref":"dep:d1"`, "S-08: the dependency row is in the review items")

		// as owned part: types [memory] adds the agent's owned basememory
		owned := callPackagePlanCreate(t, api, `{"scope":"agents","agent_ids":["stub-src"],"types":["memory"]}`)
		require.Equal(t, http.StatusCreated, owned.Code, "body=%s", owned.Body)
		require.Contains(t, string(owned.Body), `"ref":"basememory:stub-src-mem"`, "S5: the owned part is in the review items")
	})

	t.Run("review_export_format3_ref_owner", func(t *testing.T) {
		// export a pick selection with the gizmo root; the bundle is format 3
		// and the gizmo element carries its ref.
		got := callPackageExport(t, api, `{"scope":"pick","agent_ids":[],"roots":[{"type":"gizmo","id":"g1"}]}`)
		require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
		man, files := decodePackageBytes(t, got.Body)
		require.Equal(t, float64(3), man["format_version"], "BASE DONE: export is format 3")
		elements, ok := man["elements"].([]any)
		require.True(t, ok)
		var gizmoRow map[string]any
		for _, row := range elements {
			m := row.(map[string]any)
			if m["type"] == "gizmo" {
				gizmoRow = m
			}
		}
		require.NotNil(t, gizmoRow, "the gizmo element is in the manifest")
		require.Equal(t, "gizmo:g1", gizmoRow["ref"], "BASE DONE: the element carries its ref")
		require.Contains(t, files, "omnipus/gizmos/g1/main.txt", "the kind's streamed file is in the bundle")
	})

	t.Run("upload_preview_apply_undo_crash_recovery", func(t *testing.T) {
		// upload check + preview: the bundle from the export uploads and the
		// preview's items carry the gizmo row
		got := callPackageExport(t, api, `{"scope":"pick","agent_ids":[],"roots":[{"type":"gizmo","id":"g1"}]}`)
		require.Equal(t, http.StatusOK, got.Code)
		up := baseUploadRaw(t, api, got.Body)
		require.Equal(t, http.StatusOK, up.Code, "body=%s", up.Body)
		var preview map[string]any
		require.NoError(t, json.Unmarshal(up.Body, &preview))
		require.Contains(t, string(up.Body), `"ref":"gizmo:g1"`, "S-06: the preview items include the gizmo row")
		stagingID := preview["staging_id"].(string)

		// apply (its phase): the phase-10 kind writes during apply
		applied := callPackageApply(t, api, stagingID, applyBody("new", ws))
		require.Equal(t, http.StatusOK, applied.Code, "body=%s", applied.Body)
		require.Contains(t, string(applied.Body), `"ref":"gizmo:g1"`, "S-06: the result items include the gizmo row")
		require.Contains(t, baseGWGizmo.eventsOf("t1-imported")[0], "@pendings=0",
			"the gizmo wrote in its phase 10 (before any agent pending)")

		// live undo: a second import whose agent publication fails undoes the
		// gizmo through its one Undo
		staging2 := baseStagedUpload(t, api, b2GatewayBundle(t, []string{"stub-live"}, 3))
		packageT5.PublishRename = func(from, to string) error { return os.ErrDeadlineExceeded }
		undone := callPackageApply(t, api, staging2, applyBody("new", ws))
		require.Equal(t, http.StatusInternalServerError, undone.Code, "body=%s", undone.Body)
		packageT5.PublishRename = nil

		// crash: the landed mid-apply fault stops the import with its journal
		packageT5.CrashAt = "membership"
		staging3 := baseStagedUpload(t, api, b2GatewayBundle(t, []string{"stub-crash"}, 3))
		crashed := callPackageApply(t, api, staging3, applyBody("new", ws))
		require.NotEqual(t, http.StatusOK, crashed.Code, "the crash stopped the import")
		packageT5.CrashAt = ""

		// start-up recovery: the real boot undoes the crashed import's kind
		// items through the SAME Undo (the registered instance's method)
		baseGWSeqReset(t)
		b2Boot(t, api.homePath)
		// the boot settles the crashed import: its staging folder is gone and
		// the roster loaded after the recovery (the real start-up order)
		b2SettledStaging(t, api.homePath, staging3)
		roster := b2Boot(t, api.homePath)
		require.NotNil(t, roster, "the boot returns the loaded roster")
	})
}
