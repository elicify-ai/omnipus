package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/require"
)

func b8SeedSkill(t *testing.T, home string) (string, []byte) {
	t.Helper()
	stage := t.TempDir()
	md := []byte("---\nname: b8-notes\ndescription: Keeps short working notes for a task.\n---\n# Original notes\n")
	b6Write(t, filepath.Join(stage, "SKILL.md"), md)
	b6Write(t, filepath.Join(stage, "old.md"), []byte("original private note\n"))
	out, err := skills.ApplyChange(filepath.Join(home, "skills"), skills.ChangeRequest{Kind: skills.KindInstall, Slug: "b8-notes", StagedDir: stage, Expect: skills.Expectation{Absent: true}, Actor: skills.ChangeActor{Kind: "person", Tool: "b8-original-install"}})
	require.NoError(t, err)
	require.Equal(t, skills.PersistenceComplete, out.PersistenceStatus)
	generation, err := skills.ReadGeneration(filepath.Join(home, "skills", "b8-notes"))
	require.NoError(t, err)
	require.NotEmpty(t, generation)
	return generation, md
}

func b8SkillElement() b8BundleElement {
	const source = "B8-Notes"
	base := "omnipus/skills/" + source + "/"
	return b8BundleElement{Element: omnpkg.ManifestElement{Type: "skill", SourceID: source, Name: source}, Files: map[string][]byte{
		base + "SKILL.md": []byte("---\nname: B8-Notes\ndescription: Keeps short imported notes for a task.\n---\n# Imported notes\n"),
		base + "new.md":   []byte("imported skill note\n"),
	}}
}

// B3-S-R1,R4,R13 / B8T-26,30,32. Full HTTP Apply + actual skills pipeline,
// private before-image and real gateway boot recovery, not a kind-only fake.
// A later-failure kind is an external extension edge; skill/store stay real.
func TestB8SkillRoutes_ReplacePreservesCaseAndUndo(t *testing.T) {
	for _, finish := range []string{"person_untouched", "person_later_edit", "person_deleted", "automatic_later_failure", "restart_written", "restart_applying"} {
		t.Run(finish, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			generation, oldMD := b8SeedSkill(t, f.api.homePath)
			root := filepath.Join(f.api.homePath, "skills", "b8-notes")
			var observed bool
			elements := []b8BundleElement{b8SkillElement()}
			if finish == "automatic_later_failure" {
				fault := newGWLoopKind(packagePhaseWorkspace)
				fault.writeErr = errors.New("b8 test: fail later than real skill replace")
				fault.at = func(*omnpkg.JournalItem) {
					require.Equal(t, "imported skill note\n", string(fileBytes(t, filepath.Join(root, "new.md"))), "instrument: skill Replace completed before the fault")
					observed = true
					require.NoError(t, os.WriteFile(filepath.Join(root, "new.md"), []byte("later outside edit\n"), 0o600))
				}
				// CA ruling 171 Q3: keep the real skill kind and plan the later fault's own element.
				packageT5.Kinds = append(append([]omnpkg.ItemKind{}, omnpkg.Kinds()...), fault)
				elements = append(elements, b8BundleElement{
					Element: omnpkg.ManifestElement{Type: loopKindType, SourceID: "writing", Name: "writing"},
					Files:   map[string][]byte{"widgets/writing/WIDGET.md": []byte("later phase input\n")},
				})
			}
			b8UploadBundle(t, f, b8ExtendedBundle(t, []string{specSourceID}, []string{"Imported Writer"}, elements...))
			p := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
			row := b8Row(t, p.Items, "skill:B8-Notes")
			require.Equal(t, "replace", string(row.Action))
			require.NotNil(t, row.TargetId)
			require.Equal(t, "b8-notes", *row.TargetId, "same key keeps exact target case")
			applied := b8Apply(t, f, f.first, "replace", p.PlanDigest, nil)
			if finish == "automatic_later_failure" {
				requirePackageStatus(t, applied, http.StatusInternalServerError, omnpkg.CodeImportRolledBack)
				require.True(t, observed, "real skill was published, not refused before the later fault")
			} else {
				require.Equal(t, http.StatusOK, applied.Code, "real Replace must execute; body=%s", applied.Body)
				require.Equal(t, "imported skill note\n", string(fileBytes(t, filepath.Join(root, "new.md"))))
				require.NoFileExists(t, filepath.Join(root, "old.md"))
				require.Contains(t, string(fileBytes(t, filepath.Join(root, "SKILL.md"))), "name: b8-notes\n")
				require.NoDirExists(t, filepath.Join(f.api.homePath, "skills", "B8-Notes"), "no case-changed second skill")
				liveGeneration, err := skills.ReadGeneration(root)
				require.NoError(t, err)
				require.Equal(t, generation, liveGeneration)
				switch finish {
				case "person_later_edit":
					require.NoError(t, os.WriteFile(filepath.Join(root, "new.md"), []byte("later outside edit\n"), 0o600))
				case "person_deleted":
					rev, readErr := skills.ContentRevision(root)
					require.NoError(t, readErr)
					out, deleteErr := skills.ApplyChange(filepath.Join(f.api.homePath, "skills"), skills.ChangeRequest{Kind: skills.KindDelete, Slug: "b8-notes", Expect: skills.Expectation{Revision: rev}, Actor: skills.ChangeActor{Kind: "person", Tool: "b8-synthetic-delete"}})
					require.NoError(t, deleteErr)
					require.Equal(t, skills.PersistenceComplete, out.PersistenceStatus)
				}
				if finish == "restart_written" || finish == "restart_applying" {
					dir := filepath.Dir(b2JournalPath(f.api.homePath, f.id))
					journal, readErr := omnpkg.ReadJournal(dir)
					require.NoError(t, readErr)
					journal.State, journal.UndoPolicy = omnpkg.JournalRollingBack, omnpkg.UndoAutomatic
					found := false
					for i := range journal.Items {
						if journal.Items[i].Ref != "skill:B8-Notes" {
							continue
						}
						found = true
						require.Equal(t, "replace", journal.Items[i].Action)
						require.NotEmpty(t, journal.Items[i].Before, "real captured private image")
						// CA ruling 171 Q1: the loop records published after the skill's no-op Publish.
						require.Equal(t, omnpkg.ItemStatePublished, journal.Items[i].State)
						if finish == "restart_applying" {
							journal.Items[i].State = omnpkg.ItemStateApplying
						}
					}
					require.True(t, found, "real Apply wrote the skill journal item")
					require.NoError(t, omnpkg.WriteJournal(dir, journal), "durable crash input retains the real private image")
					require.NoError(t, f.api.recoverImportsBeforeRoster(packageCtx(t)))
					if finish == "restart_applying" {
						require.Equal(t, "imported skill note\n", string(fileBytes(t, filepath.Join(root, "new.md"))))
						require.NoFileExists(t, filepath.Join(root, "old.md"))
						// CA ruling 171 Q2: recovery retires the journal; the audit names the kept item and reason.
						entries := b2RecoveryAudit(t, f.api.homePath)
						require.Len(t, entries, 1, "instrument: exactly one actual startup recovery audit")
						require.Equal(t, "recovery", entries[0].Details["operation"])
						require.Equal(t, string(omnpkg.JournalRolledBack), entries[0].Details["outcome"])
						require.Equal(t, f.id, entries[0].Details["staging_id"])
						require.Equal(t, []any{"unverified_item:skill:B8-Notes"}, entries[0].Details["leftovers"], "kept skill is listed by exact ref with its unverified_item reason")
						// CA ruling 171 follow-up: rolled-back recovery removes the whole staging folder (ruling 169 item 2).
						require.NoDirExists(t, dir, "rolled-back recovery removes the whole import staging folder, even when the unverified skill is kept")
						return
					}
				} else {
					answer := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", "application/json", nil)
					require.Equal(t, http.StatusOK, answer.Code, "person Undo body=%s", answer.Body)
					var result gen.PackageImportUndoResult
					require.NoError(t, json.Unmarshal(answer.Body, &result))
					if finish == "person_later_edit" || finish == "person_deleted" {
						require.NotEmpty(t, result.KeptItems, "person keeps changed or deleted skill")
						if finish == "person_deleted" {
							require.NoDirExists(t, root)
						} else {
							require.Equal(t, "later outside edit\n", string(fileBytes(t, filepath.Join(root, "new.md"))))
							require.NoFileExists(t, filepath.Join(root, "old.md"))
						}
						return
					}
					require.Empty(t, result.KeptItems)
				}
			}
			require.Equal(t, "original private note\n", string(fileBytes(t, filepath.Join(root, "old.md"))))
			require.Equal(t, oldMD, fileBytes(t, filepath.Join(root, "SKILL.md")), "exact instructions before-image")
			require.NoFileExists(t, filepath.Join(root, "new.md"))
			restoredGeneration, err := skills.ReadGeneration(root)
			require.NoError(t, err)
			require.Equal(t, generation, restoredGeneration, "Undo/recovery keeps the original incarnation")
		})
	}
}
