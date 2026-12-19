package skills

// #2051 round 4, V4b-1 (diagnosis DIAGNOSIS-round4.md). Oracle: the Chief
// Architect ruling of 6 Dec 2026 08:58Z, call 2 option A, quoted:
//   "Install and copy: metadata must be a map; `display_name` and `category`
//    must be strings when present; any other value is allowed. File write
//    keeps today's rule (test D2-5 unchanged)."
// and skills spec r15 §7.2: the File write / create row lists "metadata values
// are strings"; the Install, copy (staged folder) row lists only "resulting
// SKILL.md valid".
//
// The fixture frontmatter is the shape of the public ClawHub package
// sheets-writer 1.0.8 (a one-line JSON object under an "openclaw" key), with
// the emoji value replaced by plain text.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const nestedOpenclawMetadata = `metadata: {"openclaw":{"homepage":"https://porteden.com","requires":{"bins":["porteden"]},"primaryEnv":"PE_API_KEY","envVars":[{"name":"PE_API_KEY","required":false}],"install":[{"id":"brew","kind":"brew","bins":["porteden"]}]}}`

func stageSkillMD(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644))
	return dir
}

func sheetsWriterMD(metadataLine string) string {
	return "---\nname: sheets-writer\ndescription: Use when the user wants to append rows to a configured sheet.\nversion: 1.0.8\n" +
		metadataLine + "\n---\n\n# sheets-writer\n\nBody.\n"
}

func installStaged(root, slug, staged string) error {
	_, err := ApplyChange(root, ChangeRequest{
		Kind: KindInstall, Slug: slug, StagedDir: staged,
		Expect: Expectation{Absent: true},
		Actor:  ChangeActor{Kind: "person", Tool: "rest-install"},
	})
	return err
}

// Install of a package whose metadata holds a nested object is accepted
// (call 2: "any other value is allowed"). Fails before the fix: the install
// was refused SAVE_CHECK_FAILED "metadata values must be strings
// (metadata.openclaw is not)".
func TestInstall2051_NestedMetadataAccepted(t *testing.T) {
	root := t.TempDir()
	staged := stageSkillMD(t, sheetsWriterMD(nestedOpenclawMetadata))

	err := installStaged(root, "sheets-writer", staged)
	require.NoError(t, err, "install of a package with nested metadata must be accepted (ruling call 2)")
	got, readErr := os.ReadFile(filepath.Join(root, "sheets-writer", "SKILL.md"))
	require.NoError(t, readErr, "the installed skill is published")
	assert.Contains(t, string(got), `"openclaw"`, "the published SKILL.md is the staged one, nested metadata kept")
}

// Install with display_name or category present but not a string is refused
// (call 2: "display_name and category must be strings when present").
func TestInstall2051_ReadKeysMustBeStrings(t *testing.T) {
	for _, tc := range []struct{ name, line, key string }{
		{"category number", "metadata:\n  category: 1", "category"},
		{"category map", "metadata:\n  category:\n    a: b", "category"},
		{"display_name list", "metadata:\n  display_name: [a, b]", "display_name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			staged := stageSkillMD(t, sheetsWriterMD(tc.line))
			err := installStaged(root, "sheets-writer", staged)
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrSaveCheckFailed), "want SAVE_CHECK_FAILED, got %v", err)
			assert.Contains(t, err.Error(), "metadata."+tc.key, "the reason names the key")
			_, statErr := os.Stat(filepath.Join(root, "sheets-writer"))
			assert.True(t, errors.Is(statErr, os.ErrNotExist), "nothing is published")
		})
	}
}

// Install with metadata that is not a map is refused (call 2: "metadata must
// be a map").
func TestInstall2051_MetadataMustBeAMap(t *testing.T) {
	root := t.TempDir()
	staged := stageSkillMD(t, sheetsWriterMD("metadata: just text"))
	err := installStaged(root, "sheets-writer", staged)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrSaveCheckFailed), "want SAVE_CHECK_FAILED, got %v", err)
	assert.Contains(t, err.Error(), "metadata must be a map")
}

// Copy is the same §7.2 row as install: a skill installed with nested
// metadata can be copied. Fails before the fix: the install itself was
// refused, and the copy's staged check applied the strings rule.
func TestCopy2051_NestedMetadataAccepted(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, installStaged(root, "sheets-writer", stageSkillMD(t, sheetsWriterMD(nestedOpenclawMetadata))))

	_, err := ApplyChange(root, ChangeRequest{
		Kind: KindCreate, Slug: "sheets-writer", To: "sheets-copy",
		Expect: Expectation{Absent: true},
		Actor:  ChangeActor{Kind: "person", Tool: "rest-copy"},
	})
	require.NoError(t, err, "copy of a skill with nested metadata must be accepted (ruling call 2: install and copy)")
	_, statErr := os.Stat(filepath.Join(root, "sheets-copy", "SKILL.md"))
	require.NoError(t, statErr, "the copy is published")
}

// File write keeps today's rule (ruling call 2, test D2-5 unchanged): writing
// a SKILL.md whose metadata holds a nested object is still refused.
func TestWrite2051_NestedMetadataStillRefused(t *testing.T) {
	root := t.TempDir()
	_, err := ApplyChange(root, ChangeRequest{
		Kind: KindCreate, Slug: "sheets-writer",
		Content: []byte(sheetsWriterMD(nestedOpenclawMetadata)),
		Expect:  Expectation{Absent: true},
		Actor:   ChangeActor{Kind: "agent", AgentID: "a", Tool: "write_file"},
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrSaveCheckFailed), "want SAVE_CHECK_FAILED, got %v", err)
	assert.Contains(t, err.Error(), "metadata values must be strings (metadata.openclaw is not)")
}
