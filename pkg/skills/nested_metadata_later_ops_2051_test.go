package skills

// #2051, Chief Architect ruling addendum 7 Dec 2026 08:09Z (#cross-team
// message 1579408840712265829), item 1 = A, quoted from the lead's relay:
//   "Restore and delete_file follow the install rule. File-write rule D2-5
//    stays as ruled. The "strings only" check applies ONLY when the
//    operation itself writes new metadata into SKILL.md. A restore, a
//    delete_file, or a write to any other file never refuses a skill for
//    metadata that install already accepted."
//
// The skill is placed on disk directly (the shape install publishes), so each
// test exercises only the operation under test: on the code before the
// addendum every one of the first three is refused with "metadata values must
// be strings (metadata.openclaw is not)".

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nestedSkillOnDisk writes skills/<slug>/SKILL.md with nested metadata and a
// helper file, and returns the skill folder.
func nestedSkillOnDisk(t *testing.T, root, body string) string {
	t.Helper()
	dir := filepath.Join(root, "sheets-writer")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	md := "---\nname: sheets-writer\ndescription: Use when the user wants to append rows to a configured sheet.\n" +
		nestedOpenclawMetadata + "\n---\n\n" + body + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(md), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "helper.md"), []byte("helper\n"), 0o644))
	return dir
}

func personActor2051(tool string) ChangeActor { return ChangeActor{Kind: "person", Tool: tool} }

// delete_file of a helper is not refused for nested metadata.
func TestDeleteFile2051_NestedMetadataSkill(t *testing.T) {
	root := t.TempDir()
	dir := nestedSkillOnDisk(t, root, "Body.")

	_, err := ApplyChange(root, ChangeRequest{
		Kind: KindDeleteFile, Slug: "sheets-writer", Path: "helper.md",
		Expect: Expectation{Revision: readLiveRevision(t, dir)},
		Actor:  personActor2051("rest-delete-file"),
	})
	require.NoError(t, err, "delete_file must not refuse a skill for nested metadata (addendum item 1 = A)")
	_, statErr := os.Stat(filepath.Join(dir, "helper.md"))
	assert.True(t, errors.Is(statErr, os.ErrNotExist), "the helper is deleted")
}

// A write to a file other than SKILL.md is not refused for nested metadata.
func TestWriteOtherFile2051_NestedMetadataSkill(t *testing.T) {
	root := t.TempDir()
	dir := nestedSkillOnDisk(t, root, "Body.")

	_, err := ApplyChange(root, ChangeRequest{
		Kind: KindEdit, Slug: "sheets-writer", Path: "helper.md",
		Content: []byte("helper, edited\n"),
		Expect:  Expectation{Revision: readLiveRevision(t, dir)},
		Actor:   ChangeActor{Kind: "agent", AgentID: "a", Tool: "write_file"},
	})
	require.NoError(t, err, "a write to another file must not refuse a skill for nested metadata (addendum item 1 = A)")
	got, readErr := os.ReadFile(filepath.Join(dir, "helper.md"))
	require.NoError(t, readErr)
	assert.Equal(t, "helper, edited\n", string(got))
}

// A version of a skill with nested metadata can be restored.
func TestRestore2051_NestedMetadataVersion(t *testing.T) {
	root := t.TempDir()
	dir := nestedSkillOnDisk(t, root, "Version one.")

	// The first change records the live folder as its baseline version
	// (spec r15 §7.1 step 1); an unknown version id is refused after that.
	_, err := ApplyChange(root, ChangeRequest{
		Kind: KindRestore, Slug: "sheets-writer", Version: "999999",
		Expect: Expectation{Revision: readLiveRevision(t, dir)},
		Actor:  personActor2051("rest-restore"),
	})
	require.Error(t, err, "fixture: an unknown version is refused")
	ids := manifestIDs(t, SkillHistoryRoot(root), "sheets-writer")
	require.Len(t, ids, 1, "fixture: the baseline of version one is recorded")
	baseline := ids[0]

	// An outside edit changes the body (still nested metadata).
	nestedSkillOnDisk(t, root, "Version two.")

	_, err = ApplyChange(root, ChangeRequest{
		Kind: KindRestore, Slug: "sheets-writer", Version: baseline,
		Expect: Expectation{Revision: readLiveRevision(t, dir)},
		Actor:  personActor2051("rest-restore"),
	})
	require.NoError(t, err, "a version with nested metadata must be restorable (addendum item 1 = A)")
	got, readErr := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	require.NoError(t, readErr)
	assert.Contains(t, string(got), "Version one.", "the restored SKILL.md is version one")
	assert.Contains(t, string(got), `"openclaw"`)
}

// A SKILL.md write still keeps the strings-only rule (D2-5 as ruled), on a
// skill that already holds nested metadata too.
func TestWriteSkillMD2051_NonStringStillRefused(t *testing.T) {
	for _, tc := range []struct{ name, meta, key string }{
		{"nested object", nestedOpenclawMetadata, "openclaw"},
		{"number", "metadata:\n  category: 1", "category"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dir := nestedSkillOnDisk(t, root, "Body.")
			md := "---\nname: sheets-writer\ndescription: Use when the user wants to append rows to a configured sheet.\n" +
				tc.meta + "\n---\n\nEdited body.\n"
			_, err := ApplyChange(root, ChangeRequest{
				Kind: KindEdit, Slug: "sheets-writer", Path: "SKILL.md",
				Content: []byte(md),
				Expect:  Expectation{Revision: readLiveRevision(t, dir)},
				Actor:   ChangeActor{Kind: "agent", AgentID: "a", Tool: "write_file"},
			})
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrSaveCheckFailed), "want SAVE_CHECK_FAILED, got %v", err)
			assert.Contains(t, err.Error(), "metadata values must be strings (metadata."+tc.key+" is not)")
			got, readErr := os.ReadFile(filepath.Join(dir, "SKILL.md"))
			require.NoError(t, readErr)
			assert.Contains(t, string(got), "\nBody.\n", "SKILL.md is unchanged")
		})
	}
}
