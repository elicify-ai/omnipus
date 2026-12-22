package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

const skillOnlySourceID = "skill-only-notes"
const skillOnlyRef = "skill:" + skillOnlySourceID
const skillOnlyInstructions = "---\nname: skill-only-notes\ndescription: Keeps notes for a skill-only package.\n---\n# Imported skill-only notes\n"

// CA ruling 230 option A, base I36/DBASE-3: zero agents is legal when a
// supported item travels. Statuses and row semantics are the PackageImport*
// contracts; the fixture's input bytes, not a handler result, are the oracle.
func TestPackageImportSkillOnly(t *testing.T) {
	t.Run("upload_skill_only_gives_201_with_preview", func(t *testing.T) {
		f := newB8GatewayFixture(t, false)
		before := b8ChainCatalogIDs(t, f.api.homePath)
		root := filepath.Join(f.api.homePath, "skills", skillOnlySourceID)
		require.NoDirExists(t, root, "instrument: the skill is not already installed")

		got := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import", "application/octet-stream", skillOnlyPackage(t, false))
		require.Equal(t, http.StatusCreated, got.Code, "CA230: a supported skill needs no agent; body=%s", got.Body)
		var preview gen.PackageImportPreview
		require.NoError(t, json.Unmarshal(got.Body, &preview))
		skillOnlyRequirePreview(t, preview)
		require.NoDirExists(t, root, "upload previews the skill without installing it")
		require.ElementsMatch(t, before, b8ChainCatalogIDs(t, f.api.homePath), "preview creates no agent")
	})

	t.Run("upload_unreadable_is_coded_4xx", func(t *testing.T) {
		valid := skillOnlyPackage(t, false)
		// Cut inside the compressed archive, not merely after a complete frame.
		truncated := valid[:len(valid)/2]
		cases := []struct {
			name string
			body []byte
			code string
		}{
			{"garbage_bytes", []byte("not an omnpkg archive\n"), "not_a_package"},
			{"truncated_archive", truncated, "not_a_package"},
			{"manifest_without_items", b8ExtendedBundle(t, nil, nil), "no_supported_element"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				f := newB8GatewayFixture(t, false)
				got := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import", "application/octet-stream", tc.body)
				// uploadPackage's refusal contract is stronger than merely "not 500".
				er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, tc.code)
				require.NotNil(t, er.Code, "a client refusal includes its machine-readable code")
			})
		}
	})

	t.Run("apply_skill_only_installs_skill", func(t *testing.T) {
		f := newB8GatewayFixture(t, false)
		before := b8ChainCatalogIDs(t, f.api.homePath)
		require.NoDirExists(t, filepath.Join(f.api.homePath, "skills", skillOnlySourceID))
		preview := skillOnlyUploadForLifecycle(t, f)
		skillOnlyApply(t, f, preview)
		skillOnlyRequireInstalled(t, f)
		require.ElementsMatch(t, before, b8ChainCatalogIDs(t, f.api.homePath), "a skill-only apply creates no agent record")
		t.Log("real apply route installed the exact skill bytes and created no agent")
	})

	t.Run("undo_skill_only_removes_skill", func(t *testing.T) {
		f := newB8GatewayFixture(t, false)
		before := b8ChainCatalogIDs(t, f.api.homePath)
		preview := skillOnlyUploadForLifecycle(t, f)
		skillOnlyApply(t, f, preview)
		skillOnlyRequireInstalled(t, f) // Absence after Undo is meaningful only after a real install.

		got := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", "application/json", nil)
		require.Equal(t, http.StatusOK, got.Code, "real skill-only undo; body=%s", got.Body)
		var undone gen.PackageImportUndoResult
		require.NoError(t, json.Unmarshal(got.Body, &undone))
		require.Equal(t, f.id, undone.StagingId)
		skillOnlyRequireRows(t, &undone.RemovedItems, gen.PackageItemRowActionRemoved)
		require.Empty(t, undone.KeptItems, "the untouched skill is removed, not silently kept")
		require.NoDirExists(t, filepath.Join(f.api.homePath, "skills", skillOnlySourceID), "Undo removes the skill it installed")
		require.ElementsMatch(t, before, b8ChainCatalogIDs(t, f.api.homePath), "Undo neither creates nor removes unrelated agents")

		listed := b8SessionCall(t, f.chain, f.first, http.MethodGet, "/api/v1/packages/imports", "application/json", nil)
		require.Equal(t, http.StatusOK, listed.Code, "read back the real import record; body=%s", listed.Body)
		var imports gen.PackageImportList
		require.NoError(t, json.Unmarshal(listed.Body, &imports))
		var own []gen.PackageImportSummary
		for _, row := range imports.Imports {
			if row.Id == f.id {
				own = append(own, row)
			}
		}
		require.Len(t, own, 1, "the exact import remains discoverable after Undo")
		require.Equal(t, gen.PackageImportSummaryStateUndone, own[0].State)
		require.Equal(t, map[string]int{"skill": 1}, own[0].Counts, "the undone record has no agent count")
		t.Log("real undo route removed the installed skill; import record reads undone")
	})

	t.Run("control_skill_plus_agent_still_201", func(t *testing.T) {
		f := newB8GatewayFixture(t, false)
		before := b8ChainCatalogIDs(t, f.api.homePath)
		got := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import", "application/octet-stream", skillOnlyPackage(t, true))
		require.Equal(t, http.StatusCreated, got.Code, "same skill with one agent is the positive route control; body=%s", got.Body)
		var preview gen.PackageImportPreview
		require.NoError(t, json.Unmarshal(got.Body, &preview))
		require.NotEmpty(t, preview.StagingId)
		require.Len(t, preview.WillAdd, 1)
		require.Equal(t, specSourceID, preview.WillAdd[0].SourceId)
		require.Equal(t, "Skill-only control agent", preview.WillAdd[0].SourceName)
		// The positive upload control is 201 plus its agent preview. Check
		// the full kind rows through the real replan, not a missing optional
		// field on this agent-bearing upload (lead scope correction).
		f.id = preview.StagingId
		replanned := b8Preview(t, b8Replan(t, f, f.first, "new", nil))
		require.NotNil(t, replanned.Items)
		refs := make([]string, 0, len(*replanned.Items))
		for _, row := range *replanned.Items {
			refs = append(refs, row.Ref)
		}
		require.Equal(t, []string{"agent:" + specSourceID, skillOnlyRef}, refs, "replan lists exactly both input items, agents first")
		require.NoDirExists(t, filepath.Join(f.api.homePath, "skills", skillOnlySourceID), "the control is still only a preview")
		require.ElementsMatch(t, before, b8ChainCatalogIDs(t, f.api.homePath), "the control upload creates no agent")
	})
}

func skillOnlyPackage(t *testing.T, withAgent bool) []byte {
	t.Helper()
	skill := b8BundleElement{
		Element: omnpkg.ManifestElement{Type: "skill", SourceID: skillOnlySourceID, Name: skillOnlySourceID},
		Files: map[string][]byte{
			"omnipus/skills/" + skillOnlySourceID + "/SKILL.md": []byte(skillOnlyInstructions),
		},
	}
	if withAgent {
		return b8ExtendedBundle(t, []string{specSourceID}, []string{"Skill-only control agent"}, skill)
	}
	return b8ExtendedBundle(t, nil, nil, skill)
}

func skillOnlyRequireRows(t *testing.T, rows *[]gen.PackageItemRow, action gen.PackageItemRowAction) {
	t.Helper()
	require.NotNil(t, rows, "every kind is represented in the contract's item list")
	require.Len(t, *rows, 1, "exactly the one input skill, no agent or fabricated item")
	row := (*rows)[0]
	require.Equal(t, skillOnlyRef, row.Ref)
	require.Equal(t, "skill", row.Kind)
	require.Equal(t, skillOnlySourceID, row.SourceId)
	require.Equal(t, skillOnlySourceID, row.Name)
	require.Equal(t, action, row.Action)
}

func skillOnlyRequirePreview(t *testing.T, preview gen.PackageImportPreview) {
	t.Helper()
	require.NotEmpty(t, preview.StagingId)
	skillOnlyRequireRows(t, preview.Items, gen.PackageItemRowActionAdd)
	require.Empty(t, preview.WillAdd, "the legacy will_add list contains agents only")
	if len(preview.SkippedElements) != 0 {
		// Keep the row RED, but allow the brief's downstream Apply/Undo
		// observations even when this independent preview assertion fails.
		t.Errorf("a registered skill is not skipped for lacking an agent: expected zero skipped rows, got %d (%+v)", len(preview.SkippedElements), preview.SkippedElements)
	}
	require.NotNil(t, preview.NeedsTargetWorkspace)
	require.False(t, *preview.NeedsTargetWorkspace, "a skill without agents does not need an agent's destination workspace")
}

// A failed HTTP upload always marks the calling test RED. The explicit
// lower-layer continuation is allowed by the lead brief so the real Apply
// and Undo can still be checked before the preview blocker is fixed. It is
// NOT an alternate successful upload, a fake journal or an error suppression.
func skillOnlyUploadForLifecycle(t *testing.T, f *b8GatewayFixture) gen.PackageImportPreview {
	t.Helper()
	bundle := skillOnlyPackage(t, false)
	got := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import", "application/octet-stream", bundle)
	if got.Code == http.StatusCreated {
		var preview gen.PackageImportPreview
		require.NoError(t, json.Unmarshal(got.Body, &preview))
		skillOnlyRequirePreview(t, preview)
		f.id = preview.StagingId
	} else {
		t.Errorf("CA230: skill-only upload must return %d before the lifecycle, got %d; body=%s", http.StatusCreated, got.Code, got.Body)
		t.Log("LIMIT: upload refused; continuing via the real registry and omnpkg.StageUpload, not a successful HTTP preview")
		reg := f.api.packageRegistry()
		id, err := reg.Reserve()
		require.NoError(t, err)
		dir, err := reg.Dir(id)
		require.NoError(t, err)
		staged, err := omnpkg.StageUpload(packageCtx(t), bytes.NewReader(bundle), dir, omnpkg.StageOptions{
			ContentLength: int64(len(bundle)), Ledger: f.api.packageLedger(),
		})
		require.NoError(t, err, "real lower-layer staging accepts the skill-only archive")
		require.Len(t, staged.Manifest.Elements, 1)
		require.Equal(t, "skill", staged.Manifest.Elements[0].Type)
		require.NoError(t, reg.MarkReady(id))
		f.id = id
	}
	preview := b8Preview(t, b8Replan(t, f, f.first, "new", nil))
	skillOnlyRequirePreview(t, preview)
	require.NotNil(t, preview.PlanDigest, "the real replan supplies the apply digest")
	require.NotEmpty(t, *preview.PlanDigest)
	return preview
}

func skillOnlyApply(t *testing.T, f *b8GatewayFixture, preview gen.PackageImportPreview) {
	t.Helper()
	got := b8Apply(t, f, f.first, "new", preview.PlanDigest, nil)
	require.Equal(t, http.StatusOK, got.Code, "real skill-only apply; body=%s", got.Body)
	var result gen.PackageImportResult
	require.NoError(t, json.Unmarshal(got.Body, &result))
	require.Equal(t, "new", string(result.Mode))
	require.Empty(t, result.Created, "created is agent-only, so a skill-only import creates none")
	skillOnlyRequireRows(t, result.Items, gen.PackageItemRowActionAdd)
	for _, warning := range result.Warnings {
		require.NotEqual(t, "reload_failed", warning.Code, "skill-only apply must not report an agent reload failure: %s", warning.Message)
	}
}

func skillOnlyRequireInstalled(t *testing.T, f *b8GatewayFixture) {
	t.Helper()
	path := filepath.Join(f.api.homePath, "skills", skillOnlySourceID, "SKILL.md")
	require.FileExists(t, path, "the real skills pipeline published the skill")
	require.Equal(t, skillOnlyInstructions, string(fileBytes(t, path)), "installed instructions equal the independently supplied bytes")
}
