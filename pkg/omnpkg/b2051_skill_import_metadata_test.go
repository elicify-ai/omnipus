package omnpkg_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
)

// Ruling 190 (2026-12-03-ca-1094-b3-b5-rulings.md): package import carries
// outside-authored metadata using the staged rule. Nested values are allowed;
// display_name and category must still be strings. Only the name line changes
// when the import allocates a different slug (B3-S-07).
func b2051ImportMetadataInstruction(displayName, category string) string {
	return fmt.Sprintf(`---
name: metadata-notes
description: Keeps imported working notes for a task.
metadata:
  display_name: %s
  category: %s
  openclaw: {emoji: "x", requires: {bins: [git]}} # preserve this nested map
---
# Imported notes

Keep this body and the frontmatter formatting unchanged.
`, displayName, category)
}

func TestB2051SkillImportNestedMetadata(t *testing.T) {
	const slug = "metadata-notes"
	instruction := b2051ImportMetadataInstruction(`"Imported Notes"`, `"research"`)
	for _, tc := range []struct {
		name         string
		taken        bool
		checkRestore bool
	}{
		{name: "fresh_import"},
		{name: "rename_on_import", taken: true},
		{name: "restore_check", checkRestore: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFakeHost(t)
			const incumbent = "---\nname: metadata-notes\ndescription: Keeps the person's existing local notes.\n---\n# Local notes\n"
			if tc.taken {
				writeSkill(t, h.HomeDir, slug, map[string]string{"SKILL.md": incumbent})
			}
			b := newSkillBundle()
			b.add(slug, map[string]string{"SKILL.md": instruction})

			kp, err := planSkills(t, h, b)
			require.NoError(t, err, "ruling 190: nested metadata must not cause a Plan refusal")
			require.Len(t, kp.Items, 1, "Plan must include the bundled skill")
			require.Len(t, kp.Rows, 1, "Plan must include the skill's review row")
			it := &kp.Items[0]
			require.Equal(t, "skill:"+slug, it.Ref)
			require.Equal(t, omnpkg.ItemActionAdd, it.Action)
			require.Equal(t, omnpkg.ItemStatePlanned, it.State)
			if tc.taken {
				require.NotEqual(t, slug, it.Target, "the incumbent slug must not be overwritten")
			} else {
				require.Equal(t, slug, it.Target, "an available slug must not be renamed")
			}
			require.Equal(t, map[string]string{slug: it.Target}, kp.Renames.Skills)
			require.Equal(t, tc.taken, kp.Rows[0].Renamed)

			require.NoError(t, skillKindUnderTest(t).Write(context.Background(), h, it, b.p),
				"ruling 190: Write must install the skill with nested metadata")
			require.Equal(t, omnpkg.ItemStateWritten, it.State, "Write must complete, not silently refuse")
			installed := filepath.Join(skillsDir(h), it.Target, "SKILL.md")
			got, err := os.ReadFile(installed)
			require.NoError(t, err, "the imported instruction must exist at the planned target")
			// The allocation itself is covered by B3's allocator tests. Here the
			// oracle is the name-only transform: every other byte must survive.
			want := strings.Replace(instruction, "\nname: "+slug+"\n", "\nname: "+it.Target+"\n", 1)
			require.Equal(t, []byte(want), got, "import may change only the name line, never metadata or body bytes")

			if tc.taken {
				local, err := os.ReadFile(filepath.Join(skillsDir(h), slug, "SKILL.md"))
				require.NoError(t, err)
				require.Equal(t, []byte(incumbent), local, "rename-on-import must leave the incumbent unchanged")
			}
			if tc.checkRestore {
				require.NoError(t, skills.CanRestore(skillsDir(h), it.Target),
					"ruling 190: an installed skill with nested metadata must be restorable")
				after, err := os.ReadFile(installed)
				require.NoError(t, err)
				require.Equal(t, got, after, "the restore preflight must not rewrite the installed metadata")
			}
		})
	}
}

func TestB2051SkillImportNonStringMetadataRefused(t *testing.T) {
	const slug = "metadata-notes"
	for _, tc := range []struct {
		name        string
		displayName string
		category    string
	}{
		{name: "display_name_number", displayName: "42", category: `"research"`},
		{name: "category_map", displayName: `"Imported Notes"`, category: "{nested: research}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFakeHost(t)
			b := newSkillBundle()
			b.add(slug, map[string]string{"SKILL.md": b2051ImportMetadataInstruction(tc.displayName, tc.category)})

			kp, err := planSkills(t, h, b)
			require.Error(t, err, "ruling 190: reserved metadata fields must be strings")
			// Plan's reader wraps the content refusal in PackageError. It does
			// not expose the inner skills.PackageSkillError or its reason text.
			require.Equal(t, &omnpkg.PackageError{
				Code: omnpkg.CodeInvalidElement,
				Detail: map[string]string{
					"element_type": omnpkg.ElementTypeSkill,
					"element":      slug,
					"reason":       "invalid_skill",
					"file":         "omnipus/skills/" + slug + "/SKILL.md",
				},
			}, err, "the real import route must return the exact structured content refusal")
			require.Empty(t, kp.Items, "a refused Plan must not offer an item for Write")
			require.Empty(t, h.Checkpoints, "refusal must happen before any installation step")
			_, statErr := os.Stat(skillsDir(h))
			require.ErrorIs(t, statErr, os.ErrNotExist, "a refused import must not install a skill under any slug")
		})
	}
}

// CHECK F1: valid nested metadata must not be blamed for an oversize payload.
func TestB2051SkillImportNestedMetadataOversizeFileRefused(t *testing.T) {
	const slug = "metadata-notes"
	const oversizedFile = "big.bin"
	h := newFakeHost(t)
	b := newSkillBundle()
	b.add(slug, map[string]string{
		"SKILL.md":    b2051ImportMetadataInstruction(`"Imported Notes"`, `"research"`),
		oversizedFile: strings.Repeat("x", int(skills.MaxSkillFileBytes)+1),
	})

	kp, err := planSkills(t, h, b)
	require.Error(t, err, "the bundle must be refused at one byte above the per-file limit")
	require.Equal(t, &omnpkg.PackageError{
		Code: omnpkg.CodeInvalidElement,
		Detail: map[string]string{
			"element_type": omnpkg.ElementTypeSkill,
			"element":      slug,
			"reason":       "too_large",
			"file":         "omnipus/skills/" + slug + "/" + oversizedFile,
		},
	}, err, "the refusal must name the oversize payload, not the valid nested-metadata SKILL.md")
	require.Empty(t, kp.Items, "the refused bundle must not offer an installation step")
	require.Empty(t, h.Checkpoints, "refusal must precede any installation checkpoint")
	_, statErr := os.Stat(skillsDir(h))
	require.ErrorIs(t, statErr, os.ErrNotExist, "an oversize bundle must leave nothing installed under any slug")
}

// Ruling 214: null reserved metadata fields count as absent, as on install.
func TestB2051SkillImportNullMetadataAccepted(t *testing.T) {
	const slug = "metadata-notes"
	instruction := b2051ImportMetadataInstruction("null", "null")
	h := newFakeHost(t)
	b := newSkillBundle()
	b.add(slug, map[string]string{"SKILL.md": instruction})

	kp, err := planSkills(t, h, b)
	require.NoError(t, err, "ruling 214: null display_name and category must not refuse import")
	require.Len(t, kp.Items, 1, "the null-metadata skill must remain in the import plan")
	it := &kp.Items[0]
	require.Equal(t, "skill:"+slug, it.Ref)
	require.Equal(t, slug, it.Target)
	require.Equal(t, omnpkg.ItemActionAdd, it.Action)
	require.Equal(t, omnpkg.ItemStatePlanned, it.State)
	require.NoError(t, skillKindUnderTest(t).Write(context.Background(), h, it, b.p),
		"ruling 214: Write must install null reserved fields as it does absent fields")
	require.Equal(t, omnpkg.ItemStateWritten, it.State)
	got, err := os.ReadFile(filepath.Join(skillsDir(h), slug, "SKILL.md"))
	require.NoError(t, err)
	require.Equal(t, []byte(instruction), got, "import must preserve both null fields and the nested metadata bytes")
}

func TestB2051SkillInstallMetadataParity(t *testing.T) {
	const slug = "metadata-notes"
	for _, tc := range []struct {
		name        string
		displayName string
		category    string
		refused     bool
	}{
		{name: "null_fields_accepted", displayName: "null", category: "null"},
		{name: "numeric_display_name_refused", displayName: "42", category: `"research"`, refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			instruction := b2051ImportMetadataInstruction(tc.displayName, tc.category)
			stagingHome := t.TempDir()
			writeSkill(t, stagingHome, slug, map[string]string{"SKILL.md": instruction})
			stagedDir := filepath.Join(stagingHome, "skills", slug)

			err := skills.CheckStagedInstall(slug, stagedDir)
			if tc.refused {
				require.Error(t, err, "install must refuse the same numeric display_name that import refuses")
				require.Equal(t, &skills.ChangeError{
					Code: skills.ErrSaveCheckFailed,
					Text: "the change to 'metadata-notes' was not saved: metadata.display_name must be a string",
				}, err, "the exported install preflight must return its exact refusal type, code and text")
				require.ErrorIs(t, err, skills.ErrSaveCheckFailed)
			} else {
				require.NoError(t, err, "ruling 214: install must accept null display_name and category as absent")
			}
			got, readErr := os.ReadFile(filepath.Join(stagedDir, "SKILL.md"))
			require.NoError(t, readErr)
			require.Equal(t, []byte(instruction), got, "install preflight must not normalize or rewrite staged metadata")
			entries, readErr := os.ReadDir(stagedDir)
			require.NoError(t, readErr)
			require.Len(t, entries, 1, "preflight must not publish files into the staged skill")
			require.Equal(t, "SKILL.md", entries[0].Name())
		})
	}
}

// CHECK F1: a file-count refusal applies to the whole skill, not SKILL.md.
func TestB2051SkillImportNestedMetadataWholeSkillRefusal(t *testing.T) {
	const slug = "metadata-notes"
	files := map[string]string{
		"SKILL.md": b2051ImportMetadataInstruction(`"Imported Notes"`, `"research"`),
	}
	for i := 0; i < skills.MaxSkillFiles; i++ {
		files[fmt.Sprintf("tiny-%04d.txt", i)] = "x"
	}
	require.Len(t, files, skills.MaxSkillFiles+1, "fixture: one file beyond the whole-skill count limit")
	for path, body := range files {
		limit := skills.MaxSkillFileBytes
		if path == "SKILL.md" {
			limit = int64(skills.MaxSkillMarkdownBytes)
		}
		require.Less(t, int64(len(body)), limit, "fixture: %s must not trigger an instruction or per-file size refusal", path)
	}
	h := newFakeHost(t)
	b := newSkillBundle()
	b.add(slug, files)

	kp, err := planSkills(t, h, b)
	require.Error(t, err, "the bundle must be refused above the whole-skill file-count limit")
	require.Equal(t, &omnpkg.PackageError{
		Code: omnpkg.CodeInvalidElement,
		Detail: map[string]string{
			"element_type": omnpkg.ElementTypeSkill,
			"element":      slug,
			"reason":       "invalid_skill",
		},
	}, err, "a whole-skill refusal must omit the file key, not blame valid nested-metadata SKILL.md")
	require.Empty(t, kp.Items, "the refused whole skill must not offer an installation step")
	require.Empty(t, h.Checkpoints, "file-count refusal must happen before any installation checkpoint")
	_, statErr := os.Stat(skillsDir(h))
	require.ErrorIs(t, statErr, os.ErrNotExist, "a file-count refusal must leave nothing installed under any slug")
}
