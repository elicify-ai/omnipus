package omnpkg_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/require"
)

// B3R-02 / B3-S-R11: preview never stamps an outside-created skill. Replace
// becomes a copy; Merge owns nothing and remains complete while unstamped.
func TestB8SkillPlan_UnstampedReplaceAndMerge(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			h := newFakeHost(t)
			writeSkill(t, h.HomeDir, "notes", map[string]string{"old.md": "outside original\n"})
			root := filepath.Join(skillsDir(h), "notes")
			before, err := os.ReadFile(filepath.Join(root, "SKILL.md"))
			require.NoError(t, err)
			require.NoFileExists(t, filepath.Join(root, ".omnipus-identity"), "fixture: created outside the pipeline, truly unstamped")
			h.RunCtx.Mode = mode
			incoming := newSkillBundle()
			incoming.add("notes", map[string]string{"new.md": "incoming note\n"})
			plan, err := planSkills(t, h, incoming)
			require.NoError(t, err)
			require.Len(t, plan.Items, 1)
			require.Len(t, plan.Rows, 1)
			item := plan.Items[0]
			if mode == "replace" {
				require.Equal(t, "add", item.Action)
				require.Equal(t, "notes-imported", item.Target)
				require.Contains(t, plan.Rows[0].Details, "This skill has no identity record here yet, so it can't be replaced. It is added as a copy.")
			} else {
				require.Equal(t, "merge", item.Action)
				require.Equal(t, "notes", item.Target)
				require.Empty(t, item.Identity)
				require.NoError(t, skillKindUnderTest(t).Write(context.Background(), h, &item, incoming.p))
				require.Equal(t, omnpkg.ItemStateUnchanged, item.State)
				require.Empty(t, item.Before)
				present, presentErr := skillKindUnderTest(t).Present(context.Background(), h, item)
				require.NoError(t, presentErr)
				require.True(t, present, "Merge completion needs existence, never a new stamp")
			}
			require.NoFileExists(t, filepath.Join(root, ".omnipus-identity"), "neither Plan nor skill Merge mints an identity")
			after, err := os.ReadFile(filepath.Join(root, "SKILL.md"))
			require.NoError(t, err)
			require.Equal(t, before, after)
			body, err := os.ReadFile(filepath.Join(root, "old.md"))
			require.NoError(t, err)
			require.Equal(t, "outside original\n", string(body))
			require.NoFileExists(t, filepath.Join(root, "new.md"))
		})
	}
}

// DB3-5(f) / CA147 Q3: on a case-sensitive filesystem case twins need a
// choice. Both valid picks, Add as new, and a non-candidate are independent
// equivalence classes. No case is silently dropped on a refusal.
func TestB8SkillPlan_CaseTwinChoices(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		for _, choice := range []string{"no_pick", "notes", "Notes", "add", "missing"} {
			t.Run(mode+"_"+choice, func(t *testing.T) {
				h := newFakeHost(t)
				generations := map[string]string{}
				for _, slug := range []string{"notes", "Notes"} {
					writeSkill(t, h.HomeDir, slug, map[string]string{"old.md": "original " + slug + "\n"})
					generation, err := skills.EnsureGeneration(filepath.Join(skillsDir(h), slug))
					require.NoError(t, err)
					generations[slug] = generation
				}
				h.RunCtx.Mode = mode
				if choice != "no_pick" {
					decision := omnpkg.Decision{Ref: "skill:notes", Action: mode, TargetID: choice}
					if choice == "add" {
						decision.Action, decision.TargetID = "add", ""
					}
					h.RunCtx.Decisions = map[string]omnpkg.Decision{"skill:notes": decision}
				}
				incoming := newSkillBundle()
				incoming.add("notes", map[string]string{"new.md": "incoming note\n"})
				plan, err := planSkills(t, h, incoming)
				switch choice {
				case "no_pick", "missing":
					var pe *omnpkg.PackageError
					require.ErrorAs(t, err, &pe)
					if choice == "no_pick" {
						require.Equal(t, "target_ambiguous", pe.Code)
					} else {
						require.Equal(t, "target_not_allowed", pe.Code)
						require.Equal(t, "not_a_candidate", pe.Detail["reason"])
					}
				default:
					require.NoError(t, err)
					require.Len(t, plan.Items, 1)
					wantAction, wantTarget := mode, choice
					if choice == "add" {
						wantAction, wantTarget = "add", "notes-imported"
					}
					require.Equal(t, wantAction, plan.Items[0].Action)
					require.Equal(t, wantTarget, plan.Items[0].Target, "preserve the exact chosen target case")
					require.Equal(t, wantTarget, plan.Renames.Skills["notes"])
				}
				for _, slug := range []string{"notes", "Notes"} {
					body, err := os.ReadFile(filepath.Join(skillsDir(h), slug, "old.md"))
					require.NoError(t, err)
					require.Equal(t, "original "+slug+"\n", string(body), "Plan and refusals write neither twin")
					generation, err := skills.ReadGeneration(filepath.Join(skillsDir(h), slug))
					require.NoError(t, err)
					require.Equal(t, generations[slug], generation)
				}
			})
		}
	}
}
