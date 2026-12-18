package gateway

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/require"
)

// CA153 / B8T-33: upload really calls registry Sweep while a skill scratch
// directory is live. Only the existing secret-provider process edge signals
// the interleaving; the pipeline, upload route, registry and sweep stay real.
func TestB8SkillSweep_UploadDuringApplyAndUndoKeepsLiveScratch(t *testing.T) {
	for _, operation := range []string{"apply", "undo"} {
		t.Run(operation, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			generation, oldMD := b8SeedSkill(t, f.api.homePath)
			root := filepath.Join(f.api.homePath, "skills", "b8-notes")
			b8UploadBundle(t, f, b8ExtendedBundle(t, []string{specSourceID}, []string{"Imported Writer"}, b8SkillElement()))
			p := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
			require.Equal(t, "replace", string(b8Row(t, p.Items, "skill:B8-Notes").Action))
			importID := f.id
			prior := skills.SecretValuesProvider
			t.Cleanup(func() { skills.SecretValuesProvider = prior })
			triggered := false
			arm := func() {
				skills.SecretValuesProvider = func() ([]credentials.NamedValue, error) {
					if !triggered {
						var scratch string
						scanErr := filepath.WalkDir(filepath.Join(f.api.homePath, "backups", ".staging"), func(path string, d fs.DirEntry, walkErr error) error {
							if walkErr != nil {
								return walkErr
							}
							if d.IsDir() && (strings.HasPrefix(d.Name(), "skill-import-") || strings.HasPrefix(d.Name(), "skill-before-") || strings.HasPrefix(d.Name(), "scratch-")) {
								scratch = path
								return filepath.SkipDir
							}
							return nil
						})
						require.NoError(t, scanErr)
						if scratch != "" {
							triggered = true
							require.DirExists(t, scratch, "instrument: an actual live skill scratch exists before the competing upload")
							orphan := filepath.Join(f.api.homePath, "backups", ".staging", "b8-synthetic-sweep-control")
							require.NoError(t, os.MkdirAll(orphan, 0o700))
							upload := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import", "application/octet-stream", b8ExtendedBundle(t, []string{specSourceID}, []string{"Competing Upload"}))
							require.Equal(t, http.StatusCreated, upload.Code, "real concurrent upload succeeds; body=%s", upload.Body)
							require.NoDirExists(t, orphan, "instrument: actual upload Sweep removed an unregistered synthetic orphan")
							require.DirExists(t, scratch, "CA153: Sweep must not delete scratch of the active skill "+operation)
						}
					}
					if prior != nil {
						return prior()
					}
					return nil, nil
				}
			}
			if operation == "apply" {
				arm()
			}
			applied := b8Apply(t, f, f.first, "replace", p.PlanDigest, nil)
			require.Equal(t, http.StatusOK, applied.Code, "real Replace must survive competing upload; body=%s", applied.Body)
			require.Equal(t, "imported skill note\n", string(fileBytes(t, filepath.Join(root, "new.md"))))
			if operation == "undo" {
				arm()
				undone := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import/"+importID+"/undo", "application/json", nil)
				require.Equal(t, http.StatusOK, undone.Code, "real Undo must survive competing upload; body=%s", undone.Body)
				require.Equal(t, oldMD, fileBytes(t, filepath.Join(root, "SKILL.md")))
				require.Equal(t, "original private note\n", string(fileBytes(t, filepath.Join(root, "old.md"))))
				require.NoFileExists(t, filepath.Join(root, "new.md"))
			}
			require.True(t, triggered, "the named operation must reach an observable real scratch boundary; no empty-interleaving pass")
			liveGeneration, err := skills.ReadGeneration(root)
			require.NoError(t, err)
			require.Equal(t, generation, liveGeneration)
		})
	}
}
