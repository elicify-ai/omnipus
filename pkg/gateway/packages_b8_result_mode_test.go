package gateway

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/require"
)

// D8-3 / CA151: a real Apply reports the requested mode, even when its
// agent is Add. Skill Replace/Merge already have real implementations, so
// this row cannot be hidden behind the missing WP-4b agent kind.
func TestB8ResultMode_RealSkillReplaceAndMerge(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			generation, oldMD := b8SeedSkill(t, f.api.homePath)
			root := filepath.Join(f.api.homePath, "skills", "b8-notes")
			b8UploadBundle(t, f, b8ExtendedBundle(t, []string{specSourceID}, []string{"Imported Writer"}, b8SkillElement()))
			preview := b8Preview(t, b8Replan(t, f, f.first, mode, nil))
			row := b8Row(t, preview.Items, "skill:B8-Notes")
			require.Equal(t, mode, string(row.Action), "instrument: a real existing skill takes this mode, not all-Add fallback")
			require.NotNil(t, row.TargetId)
			require.Equal(t, "b8-notes", *row.TargetId)
			got := b8Apply(t, f, f.first, mode, preview.PlanDigest, nil)
			require.Equal(t, http.StatusOK, got.Code, "actual Apply, not a result constructed by a test; body=%s", got.Body)
			result := decodeApplyResult(t, got)
			require.Equal(t, mode, string(result.Mode), "the result must not hard-code new")
			if mode == "replace" {
				require.Equal(t, "imported skill note\n", string(fileBytes(t, filepath.Join(root, "new.md"))))
				require.NoFileExists(t, filepath.Join(root, "old.md"))
			} else {
				require.Equal(t, oldMD, fileBytes(t, filepath.Join(root, "SKILL.md")), "Merge keeps the existing skill as a whole (B3R-04)")
				require.Equal(t, "original private note\n", string(fileBytes(t, filepath.Join(root, "old.md"))))
				require.NoFileExists(t, filepath.Join(root, "new.md"))
			}
			live, err := skills.ReadGeneration(root)
			require.NoError(t, err)
			require.Equal(t, generation, live, "neither mode creates another target incarnation")
		})
	}
}
