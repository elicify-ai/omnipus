//go:build unix

package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

func TestProjectSkillFile(t *testing.T) {
	const body = "blue meadow"
	const content = "---\nname: demo\ndescription: green hill\n---\n" + body
	for _, kind := range []string{"ordinary", "relative", "local", "home", "hard link", "oversized", "directory"} {
		t.Run(kind, func(t *testing.T) {
			parent := resolvedMountDir(t)
			root := filepath.Join(parent, "project")
			home := filepath.Join(parent, "home")
			if kind == "home" {
				home = filepath.Join(root, "home")
			}
			t.Setenv("OMNIPUS_HOME", home)
			path := filepath.Join(root, ".claude", "skills", "demo", "SKILL.md")
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
			require.NoError(t, os.MkdirAll(home, 0o700))
			require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
			mounts := []ProjectMount{{Name: "project", Root: root, Home: home}}
			shelf, _ := MergeProjectSkills(mounts)
			resolved, ok, _ := ResolveSkillName(nil, nil, shelf, "demo")
			require.True(t, ok)
			shared := NewSharedReads()
			shared.keepBody(path, []byte("cached"))
			cached, ok := shared.LoadSkillFile(ResolvedSkill{Path: path, Shelf: ShelfRegistry})
			require.True(t, ok)
			require.Equal(t, "cached", cached)

			switch kind {
			case "local":
				require.NoError(t, os.Rename(path, filepath.Join(filepath.Dir(path), "note")))
				require.NoError(t, os.Symlink("note", path))
			case "relative":
				require.NoError(t, os.Rename(path, filepath.Join(root, "note")))
				require.NoError(t, os.Symlink("../../../note", path))
			case "home":
				require.NoError(t, os.Rename(path, filepath.Join(home, "note")))
				require.NoError(t, os.Symlink("../../../home/note", path))
			case "hard link":
				require.NoError(t, os.Rename(path, filepath.Join(parent, "note")))
				require.NoError(t, os.Link(filepath.Join(parent, "note"), path))
			case "directory":
				require.NoError(t, os.Remove(path))
				require.NoError(t, os.Mkdir(path, 0o700))
			case "oversized":
				require.NoError(t, os.WriteFile(path, []byte(content+strings.Repeat("a", MaxSkillMarkdownBytes)), 0o600))
			}

			listed, _, err := MergeProjectSkillsChecked(mounts)
			got, loaded := LoadSkillFile(resolved)
			sharedBody, sharedOK := shared.LoadSkillFile(resolved)
			require.Equal(t, loaded, sharedOK)
			require.Equal(t, got, sharedBody)
			if kind == "ordinary" || kind == "local" || kind == "hard link" {
				require.NoError(t, err)
				require.Contains(t, listed, "demo")
				assert.True(t, loaded)
				assert.Equal(t, body, strings.TrimSpace(got))
				return
			}
			require.ErrorIs(t, err, fspolicy.ErrRefused)
			assert.Empty(t, listed)
			assert.False(t, loaded)
			assert.Empty(t, got)
		})
	}
}

func TestProjectSkillFileMissingBoundary(t *testing.T) {
	root := resolvedMountDir(t)
	path := filepath.Join(root, "SKILL.md")
	require.NoError(t, os.WriteFile(path, []byte("blue meadow"), 0o600))
	for _, skill := range []ResolvedSkill{
		{Shelf: ShelfProject, Path: path, home: filepath.Join(root, "home")},
		{Shelf: ShelfProject, Path: path, mountRoot: root},
	} {
		body, ok := LoadSkillFile(skill)
		assert.False(t, ok)
		assert.Empty(t, body)
	}
}

func TestProjectSkillFileBoundedRead(t *testing.T) {
	root := resolvedMountDir(t)
	path := filepath.Join(root, ".claude", "skills", "demo", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	const header = "---\nname: demo\ndescription: green hill\n---\n"
	body := strings.Repeat("a", MaxSkillMarkdownBytes-len(header))
	require.NoError(t, os.WriteFile(path, []byte(header+body), 0o600))
	mounts := []ProjectMount{{Name: "project", Root: root, Home: filepath.Join(root, "home")}}
	require.NoError(t, os.MkdirAll(mounts[0].Home, 0o700))
	shelf, _, err := MergeProjectSkillsChecked(mounts)
	require.NoError(t, err)
	require.Contains(t, shelf, "demo")
	skill := shelf["demo"].Resolved()
	got, ok := LoadSkillFile(skill)
	require.True(t, ok)
	require.Equal(t, body, got)

	oldOpen, oldConsumed := CaptureOpenProbe, CaptureConsumedProbe
	t.Cleanup(func() { CaptureOpenProbe, CaptureConsumedProbe = oldOpen, oldConsumed })
	var opened []string
	var consumed []int64
	CaptureOpenProbe = func(op, p string) {
		if p == path {
			opened = append(opened, op)
		}
	}
	CaptureConsumedProbe = func(p string, n int64) {
		if p == path {
			consumed = append(consumed, n)
		}
	}
	require.NoError(t, os.WriteFile(path, []byte(header+body+"b"), 0o600))
	listed, _, err := MergeProjectSkillsChecked(mounts)
	require.ErrorIs(t, err, fspolicy.ErrConfinedTooLarge)
	require.Empty(t, listed)
	got, ok = LoadSkillFile(skill)
	require.False(t, ok)
	require.Empty(t, got)
	require.Equal(t, []string{"metadata", "instruction"}, opened)
	require.Equal(t, []int64{MaxSkillMarkdownBytes + 1, MaxSkillMarkdownBytes + 1}, consumed)
}
