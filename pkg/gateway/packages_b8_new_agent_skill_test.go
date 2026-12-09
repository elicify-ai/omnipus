package gateway

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/require"
)

// B3S-16 / base S7 / CA179: a brand-new agent uses the bundled skill's
// allocated slug, not a person's same-named local skill and not a dropped ref.
func TestB8NewAgent_BindsBundledSkillAfterAllocation(t *testing.T) {
	for _, collision := range []bool{false, true} {
		name := "new_skill_bound_without_warning"
		if collision {
			name = "renamed_skill_bound_once_without_dropping"
		}
		t.Run(name, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			addConfiguredProvider(t, f.api, "openrouter") // fixture only, no network call
			var originalGeneration string
			var originalMD []byte
			if collision {
				originalGeneration, originalMD = b8SeedSkill(t, f.api.homePath)
			}
			const slug = "b8-notes"
			const base = "omnipus/skills/" + slug + "/"
			incoming := b8BundleElement{Element: omnpkg.ManifestElement{Type: "skill", SourceID: slug, Name: slug}, Files: map[string][]byte{
				base + "SKILL.md": []byte("---\nname: b8-notes\ndescription: Keeps bundled working notes.\n---\n# Bundled notes\n"),
				base + "new.md":   []byte("bundled skill payload\n"),
			}}
			record := mainRecord(specSourceID, "Bundled Skill Writer", "Uses the bundled notes")
			record["skills"] = []string{slug}
			b8UploadBundle(t, f, b8AgentRecordBundle(t, record, incoming))
			preview := b8Preview(t, b8Replan(t, f, f.first, "new", nil))
			wantSlug := slug
			wantWarnings := []string{}
			if collision {
				wantSlug = "b8-notes-imported" // D3-8 first collision suffix
				wantWarnings = []string{"skill_renamed"}
			}
			skillRow := b8Row(t, preview.Items, "skill:"+slug)
			require.Equal(t, "add", string(skillRow.Action))
			require.NotNil(t, skillRow.ProposedName)
			require.Equal(t, wantSlug, *skillRow.ProposedName)
			require.Equal(t, wantWarnings, previewWarningCodes(preview), "B3S-16: one rename warning or none; never skill_dropped")
			got := b8Apply(t, f, f.first, "new", nil, nil)
			require.Equal(t, http.StatusOK, got.Code, "actual new-agent import; body=%s", got.Body)
			result := decodeApplyResult(t, got)
			require.Equal(t, wantWarnings, resultWarningCodes(result), "B3S-16: no duplicate rename warning and no dropped bundled skill")
			require.Len(t, result.Created, 1)
			id := result.Created[0].NewId
			require.NotEqual(t, specSourceID, id, "brand-new agent gets its own local ID")
			created, err := agentstore.New(f.api.homePath).Get(id)
			require.NoError(t, err)
			require.Equal(t, []string{wantSlug}, created.Skills, "only the newly imported bundled skill is bound")
			root := filepath.Join(f.api.homePath, "skills", wantSlug)
			require.Equal(t, "bundled skill payload\n", string(fileBytes(t, filepath.Join(root, "new.md"))))
			generation, err := skills.ReadGeneration(root)
			require.NoError(t, err)
			require.NotEmpty(t, generation)
			require.Equal(t, map[string]string{wantSlug: generation}, created.SkillGrants, "grant belongs to the actual imported incarnation")
			if collision {
				original := filepath.Join(f.api.homePath, "skills", slug)
				require.Equal(t, originalMD, fileBytes(t, filepath.Join(original, "SKILL.md")))
				require.Equal(t, "original private note\n", string(fileBytes(t, filepath.Join(original, "old.md"))))
				require.NoFileExists(t, filepath.Join(original, "new.md"))
				retained, err := skills.ReadGeneration(original)
				require.NoError(t, err)
				require.Equal(t, originalGeneration, retained)
				require.NotEqual(t, originalGeneration, generation, "never grant the person's pre-existing incarnation")
			}
		})
	}
}
