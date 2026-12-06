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

// B8T-30 / D8-18 / D-B3-5. A real skill installed through the real kind
// supplies the store-returned fingerprint and generation. Actions and states
// below are explicit crash inputs; these do not claim a Replace Write ran.
func TestB8SkillPresent_ActionAndFinalMarker(t *testing.T) {
	cases := []struct {
		name, action, state                        string
		edit, wrongRevision, wrongGeneration, want bool
	}{
		{"add_written", "add", "written", false, false, false, true},
		{"add_published", "add", "published", false, false, false, true},
		{"add_applying", "add", "applying", false, false, false, false},
		{"replace_written", "replace", "written", false, false, false, true},
		{"replace_published", "replace", "published", false, false, false, true},
		{"replace_planned", "replace", "planned", false, false, false, false},
		{"replace_applying", "replace", "applying", false, false, false, false},
		{"replace_refused", "replace", "refused", false, false, false, false},
		{"replace_undone", "replace", "undone", false, false, false, false},
		{"replace_fingerprint_differs", "replace", "written", false, true, false, false},
		{"replace_generation_differs", "replace", "written", false, false, true, false},
		{"replace_later_content_differs", "replace", "written", true, false, false, false},
		{"merge_unchanged", "merge", "unchanged", false, false, false, true},
		{"merge_unchanged_after_edit", "merge", "unchanged", true, false, false, true},
		{"merge_applying_not_complete", "merge", "applying", false, false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newFakeHost(t)
			b := newSkillBundle()
			b.add("b8-notes", map[string]string{"original.md": "imported note\n"})
			written, err := writeOneSkill(t, h, b)
			require.NoError(t, err)
			require.NotEmpty(t, written.Identity, "instrument: actual generation published")
			raw, err := os.ReadFile(filepath.Join(skillsDir(h), "b8-notes", "original.md"))
			require.NoError(t, err)
			require.Equal(t, "imported note\n", string(raw))
			it := *written
			it.Action, it.State = tc.action, tc.state
			if tc.edit {
				require.NoError(t, os.WriteFile(filepath.Join(skillsDir(h), "b8-notes", "later.md"), []byte("later person's note\n"), 0o600))
			}
			if tc.wrongRevision {
				it.WrittenFingerprint = "not-the-returned-fingerprint"
			}
			if tc.wrongGeneration {
				it.Identity = skills.NewImportGeneration()
			}
			present, err := skillKindUnderTest(t).Present(context.Background(), h, it)
			require.NoError(t, err)
			require.Equal(t, tc.want, present, "D8-18: action, returned fingerprint and final marker, not generic folder existence")
		})
	}
}
