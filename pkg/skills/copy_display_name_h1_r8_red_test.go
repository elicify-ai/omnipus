//go:build goolm && stdjson

package skills_test

// R8 RED tests — V-7 server part (Mac hands-on 2dc3042ad, fix round R8,
// CA ruling db5edd6): a copy of a skill whose label comes from the Markdown
// H1 (no metadata.display_name) still shows the original's title, because
// round 6 rewrote only an EXISTING metadata.display_name line and left the
// H1-labelled sources untouched. The loader labels a skill by
// display_name, else the H1 (pkg/skills/loader.go::parseSkillMetadata sets
// DisplayName: title), so the copy keeps showing "Notes Helper".
//
// Oracle: CA ruling V-7 A — "The copy gets display_name set to its own name
// (its slug); the instructions text (H1) is not touched." Pinned as the
// observable result (the copy shows its own name), not the mechanism:
// the copied skill loads with its own slug as the label, the H1 bytes are
// never touched, and the source keeps its title. The CA ruling also moves
// the byte-exact copy pins of the round-6 tests to "unchanged except name
// and the label" — those EXISTING test files are not edited here; they are
// listed in the round-8 test report for the first test author's green round.
//
// RED today: renameInstruction copies an H1-labelled source byte-for-byte
// except the frontmatter name, so the copy's label stays the source's H1.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/skills"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// r8H1Skill is a valid SKILL.md whose label comes from the H1 only: no
// metadata.display_name line anywhere in the frontmatter.
const r8H1Skill = "---\nname: notes-helper\ndescription: A valid test skill with a sufficiently descriptive summary line.\n---\n\n# Notes Helper\n\nThis skill does a thing.\n"

// r8H1LabelledCopy copies an H1-labelled skill through the real change
// pipeline and returns the copy's SKILL.md bytes.
func r8H1LabelledCopy(t *testing.T) (root, copiedPath string) {
	t.Helper()
	root = filepath.Join(t.TempDir(), "skills")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes-helper"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes-helper", "SKILL.md"), []byte(r8H1Skill), 0o600))
	_, err := skills.ApplyChange(root, skills.ChangeRequest{
		Kind:   skills.KindCreate,
		Slug:   "notes-helper",
		To:     "notes-helper-copy",
		Expect: skills.Expectation{Absent: true},
	})
	require.NoError(t, err, "the copy is created through the real pipeline")
	return root, filepath.Join(root, "notes-helper-copy", "SKILL.md")
}

// r8LoadedLabel loads the skills shelf the way the product does and returns
// the display label of one skill id.
func r8LoadedLabel(t *testing.T, root, id string) string {
	t.Helper()
	loader := skills.NewSkillsLoader(filepath.Join(root, "workspace"), root, "")
	var got string
	for _, info := range loader.ListSkills() {
		if info.ID == id {
			got = info.Name
		}
	}
	require.NotEmpty(t, got, "the skill %s must load from the shelf", id)
	return got
}

// TestCopyOfH1LabelledSkill_ShowsItsOwnName is the V-7 server pin.
func TestCopyOfH1LabelledSkill_ShowsItsOwnName(t *testing.T) {
	root, copiedPath := r8H1LabelledCopy(t)

	// The observable result (CA ruling): the copy shows its own name.
	assert.Equal(t, "notes-helper-copy", r8LoadedLabel(t, root, "notes-helper-copy"),
		"V-7, CA ruling: the copy gets display_name set to its own slug, so the copy shows its own name, never the source's H1 title")

	// The instructions text is not touched: the H1 stays byte-for-byte.
	copied, err := os.ReadFile(copiedPath)
	require.NoError(t, err)
	assert.Contains(t, string(copied), "\n# Notes Helper\n",
		"V-7, CA ruling: the instructions text (H1) is not touched")
	assert.Contains(t, string(copied), "This skill does a thing.",
		"the copy's instructions are otherwise unchanged")

	// The source keeps its H1 label, and its bytes are untouched by the copy.
	assert.Equal(t, "Notes Helper", r8LoadedLabel(t, root, "notes-helper"),
		"the source's own label is unchanged by copying it")
	source, err := os.ReadFile(filepath.Join(root, "notes-helper", "SKILL.md"))
	require.NoError(t, err)
	assert.Equal(t, r8H1Skill, string(source), "copying leaves the source byte-for-byte")
	assert.False(t, strings.Contains(string(source), "display_name"),
		"the source never gains a display_name line by being copied")
}

// TestCopyOfH1LabelledSkill_MetadataSourceControl pins the boundary the CA
// ruling leaves to round 6's own behaviour: a source WITH metadata.display_name
// keeps showing its own rewritten label (the copy's slug), and never the
// source's label — the already-fixed half of V-7 stays fixed.
func TestCopyOfH1LabelledSkill_MetadataSourceControl(t *testing.T) {
	root := filepath.Join(t.TempDir(), "skills")
	// `report-helper` is not a built-in slug: a copy of a built-in is refused
	// as a shipped-version mismatch (SAVE_CHECK_FAILED), which is not this
	// test's subject.
	source := "---\nname: report-helper\ndescription: A valid test skill with a sufficiently descriptive summary line.\nmetadata:\n  display_name: Report Helper\n---\n\n# Report Helper\n\nBody.\n"
	require.NoError(t, os.MkdirAll(filepath.Join(root, "report-helper"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "report-helper", "SKILL.md"), []byte(source), 0o600))
	_, err := skills.ApplyChange(root, skills.ChangeRequest{
		Kind:   skills.KindCreate,
		Slug:   "report-helper",
		To:     "report-personal",
		Expect: skills.Expectation{Absent: true},
	})
	require.NoError(t, err)
	assert.Equal(t, "report-personal", r8LoadedLabel(t, root, "report-personal"),
		"a copy of a display_name-labelled source shows its own slug (round 6, 3ca91d08e)")
}
