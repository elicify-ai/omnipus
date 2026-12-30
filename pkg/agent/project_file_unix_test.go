//go:build unix

package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/skills"
)

func TestProjectSkillFileNestedHome(t *testing.T) {
	root := resolvedMountDir(t)
	home := filepath.Join(root, "home")
	t.Setenv("OMNIPUS_HOME", home)
	id := seedWorkspace(t, home, "")
	seedMountForInstructions(t, home, id, "project", root)
	path := filepath.Join(root, ".claude", "skills", "demo", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(path), "body.md"), []byte("---\nname: demo\ndescription: green hill\n---\nblue meadow"), 0o600))
	require.NoError(t, os.Symlink("body.md", path))
	require.Empty(t, resolveProjectShelfForWorkspace(id))

	shelf, _ := skills.MergeProjectSkills([]skills.ProjectMount{{Name: "project", Root: root, Home: t.TempDir()}})
	require.NotEmpty(t, shelf)
}

func resolvedMountDir(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	return root
}
