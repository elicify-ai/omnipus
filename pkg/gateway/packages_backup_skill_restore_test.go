package gateway

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FR-5: count omitted skills, not the agents that refer to them.
func TestBackupCountsSharedExcludedSkillOnce(t *testing.T) {
	source := newExportMemoryServer(t)
	const slug = "umber-index-study"
	const otherID = "889f9a15-f098-47c4-8aac-7e33ec281eef"
	ids := []string{specSourceID, otherID}
	for i, name := range []string{"Index Reader", "Index Writer"} {
		seedListedAgent(t, source.api, config.AgentConfig{
			ID: ids[i], Name: name, Type: config.AgentTypeCustom, Skills: []string{slug},
		})
	}
	reviewWriteFile(t, filepath.Join(source.api.homePath, "skills", slug, "SKILL.md"),
		"---\nname: "+slug+"\ndescription: Read the index.\n---\nIndex workflow.\n")
	pick := gen.PackageExportPlanRequest{Scope: "pick", AgentIds: ids}
	require.Contains(t, reviewRefs(source.review(t, pick)), "skill:"+slug, "the shared skill is eligible before exclusion")
	pick.Exclude = &[]gen.PackageElementRef{{Type: "skill", Id: slug}}
	held := memoryBackupHeldReview(t, source, source.review(t, pick))
	requireMemoryBackupOmission(t, held, "skill:"+slug, slug, true)
	archive := source.download(t, held)
	_, files := builtInInspectDownload(t, archive)
	for _, id := range ids {
		var record map[string]any
		require.NoError(t, json.Unmarshal(files[agentRecordPath(id)], &record), "both agent records must travel")
		require.Equal(t, []any{slug}, record["skills"], "both retained agents refer to the same skill")
	}
	requireBackupSkillOmissionNotes(t, archive)
}

func requireBackupSkillOmissionNotes(t *testing.T, archive []byte) {
	t.Helper()
	manifest, _ := decodePackageBytes(t, archive)
	rows, ok := manifest["left_out"].([]any)
	require.True(t, ok, "the manifest records the omission")
	skillRows := make([]map[string]any, 0, len(rows))
	for _, raw := range rows {
		row, ok := raw.(map[string]any)
		require.True(t, ok, "an omission is a JSON object")
		if row["type"] == "skill" {
			skillRows = append(skillRows, row)
		}
	}
	const one = "1 item is not in this file."
	// The selection omission and the agent-setting note have different reasons.
	require.ElementsMatch(t, []map[string]any{
		{"type": "skill", "reason": "excluded_by_user", "message": one},
		{"type": "skill", "reason": "type_not_exportable", "message": one},
	}, skillRows, "each skill note counts the one omitted skill, without any identifying fields")
}

// FR-5: the retained skill name can bind only to a skill on the destination.
func TestBackupRestoresExcludedSkillFromDestination(t *testing.T) {
	const slug, agentName = "saffron-ledger-study", "Ledger Writer"
	source := newExportMemoryServer(t)
	seedListedAgent(t, source.api, config.AgentConfig{
		ID: specSourceID, Name: agentName, Type: config.AgentTypeCustom, Skills: []string{slug},
	})
	reviewWriteFile(t, filepath.Join(source.api.homePath, "skills", slug, "SKILL.md"),
		"---\nname: "+slug+"\ndescription: Read the source ledger.\n---\nSource ledger workflow.\n")
	pick := gen.PackageExportPlanRequest{Scope: "pick", AgentIds: []string{specSourceID}}
	require.Contains(t, reviewRefs(source.review(t, pick)), "skill:"+slug, "the skill would travel before it is unticked")
	pick.Exclude = &[]gen.PackageElementRef{{Type: "skill", Id: slug}}
	archive := source.download(t, memoryBackupHeldReview(t, source, source.review(t, pick)))
	manifest, _ := builtInInspectDownload(t, archive)
	for _, el := range manifest.Elements {
		require.NotEqual(t, "skill", el.Type, "the file must not supply a skill for either destination")
	}

	for _, tc := range []struct {
		name, mode string
		installed  bool
		warning    string
	}{
		{name: "new_binds_local_skill", mode: "new", installed: true, warning: "skill_bound_local"},
		{name: "new_names_missing_skill", mode: "new", warning: "skill_dropped"},
		{name: "replace_names_missing_skill", mode: "replace", warning: "skill_dropped"},
		{name: "merge_names_missing_skill", mode: "merge", warning: "skill_dropped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OMNIPUS_HOME", t.TempDir()) // keep destination bootstrap off the source installation
			dest, ws := emptyExportMemoryDestination(t, source)
			const targetID = "87af82e3-1a73-461b-8272-82707d66580b"
			if tc.mode != "new" {
				seedListedAgent(t, dest.api, config.AgentConfig{
					ID: targetID, Name: agentName, Type: config.AgentTypeCustom,
				})
			}
			skillDir := filepath.Join(dest.api.homePath, "skills", slug)
			skillFile := filepath.Join(skillDir, "SKILL.md")
			const local = "---\nname: " + slug + "\ndescription: Read the local ledger.\n---\nDestination ledger workflow.\n"
			var generation string
			if tc.installed {
				reviewWriteFile(t, skillFile, local)
				var err error
				generation, err = skills.EnsureGeneration(skillDir)
				require.NoError(t, err)
				require.NotEmpty(t, generation, "the local fixture has a durable identity before import")
			}
			_, installed := dest.api.installedSkillIDs()[slug]
			require.Equal(t, tc.installed, installed, "the destination must start with the intended skill inventory")

			upload := builtInUpload(t, dest, archive)
			plan := builtInReplan(t, dest, upload.StagingId, tc.mode)
			if tc.mode != "new" {
				row := b8Row(t, plan.Items, "agent:"+specSourceID)
				require.Equal(t, tc.mode, string(row.Action), "the preview must not fall back to Add as new")
				require.NotNil(t, row.TargetId)
				require.Equal(t, targetID, *row.TargetId)
			}
			if !tc.installed {
				var dropped int
				for _, w := range plan.Warnings {
					if w.Code != "skill_dropped" {
						continue
					}
					dropped++
					if assert.NotNil(t, w.Items, "the preview identifies the affected skill") {
						assert.Equal(t, []string{slug}, *w.Items, "the preview names the missing skill before apply")
					}
				}
				assert.Equal(t, 1, dropped, "the %s preview reports one missing-skill warning", tc.mode)
			}
			result := builtInApply(t, dest, plan, tc.mode, &ws)
			id := targetID
			if tc.mode == "new" {
				id = importedExportMemoryAgent(t, result, agentName)
			} else {
				require.Empty(t, result.Created, "the import updated the existing agent instead of adding another")
				row := b8Row(t, result.Items, "agent:"+specSourceID)
				require.Equal(t, tc.mode, string(row.Action), "the result reports the applied action")
				require.NotNil(t, row.TargetId)
				require.Equal(t, targetID, *row.TargetId)
			}
			stored, err := agentstore.New(dest.api.homePath).Get(id)
			require.NoError(t, err)
			if tc.installed {
				require.Equal(t, []string{slug}, stored.Skills)
				require.Equal(t, map[string]string{slug: generation}, stored.SkillGrants, "the agent is bound to the pre-existing local skill")
				require.Equal(t, local, string(fileBytes(t, skillFile)), "import does not overwrite the local skill")
			} else {
				require.Empty(t, stored.Skills, "the restored agent has no dangling skill reference")
				require.Empty(t, stored.SkillGrants, "nothing was available to bind")
				require.NoFileExists(t, skillFile, "the excluded skill is not installed from the backup")
			}

			skillWarnings := make([]string, 0, len(result.Warnings))
			for _, w := range result.Warnings {
				if w.Code != "skill_bound_local" && w.Code != "skill_dropped" {
					continue
				}
				skillWarnings = append(skillWarnings, w.Code)
				require.NotNil(t, w.Items, "the result identifies the affected skill")
				require.Equal(t, []string{slug}, *w.Items)
				if w.Code == "skill_dropped" {
					require.Contains(t, w.Message, "not installed here", "the result explains why the skill is missing")
				}
			}
			require.Equal(t, []string{tc.warning}, skillWarnings)
		})
	}
}

// Import review gives only the kinds of items left out, even for an older file
// that recorded their identities. The expected sentence is in the import guide.
func TestImportReviewWarnsAnonymouslyOnlyWhenBackupLeftItemsOut(t *testing.T) {
	const (
		code = "left_out_at_export"
		want = "Some things were left out when this file was made: agents and memory. If you need them, export again on the install the file came from."
		id   = "2469df8b-1e73-46c3-8a01-d8629f5d7480"
		name = "Sable Meridian Draft"
	)
	item := builtInOwnAgentElement(t, specSourceID, "Retained Review Writer")
	complete := builtInBundle(t, 3, item)
	manifest, _ := decodePackageBytes(t, complete)
	require.NotContains(t, manifest, "left_out", "the control file has no omitted items")
	manifest["left_out"] = []omnpkg.LeftOutItem{
		{Type: "agent_memory", Reason: "excluded_by_user", Message: "Some memory is not in this file."},
		{Type: "agent", Reason: "excluded_by_user", SourceID: id, Ref: "agent:" + id,
			Items: []string{name}, Message: "You chose not to include " + name + "."},
	}
	withOmissions := zstdTar(t, []tarPart{
		{name: omnpkg.ManifestEntry, body: b8JSON(t, manifest)},
		{name: agentRecordPath(specSourceID), body: item.Files[agentRecordPath(specSourceID)]},
		{name: agentSoulPath(specSourceID), body: item.Files[agentSoulPath(specSourceID)]},
	})
	for _, tc := range []struct {
		name    string
		archive []byte
		warn    bool
	}{
		{name: "omits_id_and_name", archive: withOmissions, warn: true},
		{name: "no_omissions_no_warning", archive: complete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dest := newExportMemoryServer(t)
			checkPreview := func(stage string, got packageHTTP, status int) gen.PackageImportPreview {
				t.Helper()
				require.Equal(t, status, got.Code, "%s; body=%s", stage, got.Body)
				var preview gen.PackageImportPreview
				require.NoError(t, json.Unmarshal(got.Body, &preview), stage)
				var raw map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(got.Body, &raw), stage)
				var rawWarnings []json.RawMessage
				require.NoError(t, json.Unmarshal(raw["warnings"], &rawWarnings), stage)
				require.Len(t, rawWarnings, len(preview.Warnings), stage)
				omissions := make([]json.RawMessage, 0, len(rawWarnings))
				for i, w := range preview.Warnings {
					if w.Code == code || strings.HasPrefix(w.Message, "Some things were left out when this file was made:") {
						omissions = append(omissions, rawWarnings[i])
					}
				}
				if tc.warn {
					require.Len(t, omissions, 1, "%s: one generic warning", stage)
					require.JSONEq(t, string(b8JSON(t, map[string]string{"code": code, "message": want})), string(omissions[0]),
						"%s: only the exact sentence and code, with no names, IDs, refs or item list", stage)
				} else {
					require.Empty(t, omissions, "%s: no omissions warning for the complete file", stage)
				}
				return preview
			}
			upload := checkPreview("upload", builtInPostUpload(t, dest, tc.archive), http.StatusCreated)
			require.NotEmpty(t, upload.StagingId)
			replan := dest.call(t, http.MethodPost, builtInImportRoute+"/"+upload.StagingId+"/preview", "application/json",
				b8JSON(t, gen.PackageImportPlanRequest{Mode: "new"}))
			require.Equal(t, upload.StagingId, checkPreview("replan", replan, http.StatusOK).StagingId)
		})
	}
}
