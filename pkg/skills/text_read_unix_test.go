//go:build unix

package skills

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

func checkTextRead(t *testing.T, path, outside, content string, limit int, kind string, check func() bool) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	switch kind {
	case "ordinary":
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	case "directory":
		dir := filepath.Dir(filepath.Dir(path))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		require.NoError(t, os.Rename(dir, outside))
		require.NoError(t, os.Symlink(outside, dir))
	case "link":
		require.NoError(t, os.WriteFile(outside, []byte(content), 0o600))
		require.NoError(t, os.Symlink(outside, path))
	case "oversized":
		content += strings.Repeat("a", limit+1-len(content))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	case "fifo":
		require.NoError(t, unix.Mkfifo(path, 0o600))
	}
	done := make(chan bool, 1)
	go func() { done <- check() }()
	select {
	case ok := <-done:
		require.True(t, ok)
	case <-time.After(2 * time.Second):
		t.Fatal("read blocked")
	}
}

func TestTextReadSkill(t *testing.T) {
	for _, shelf := range []string{"workspace", "global", "builtin"} {
		for _, kind := range []string{"ordinary", "link", "directory", "oversized", "fifo"} {
			t.Run(shelf+"/"+kind, func(t *testing.T) {
				parent := t.TempDir()
				root := filepath.Join(parent, "root")
				dir := filepath.Join(root, "skills")
				loader := NewSkillsLoader(root, "", "")
				switch shelf {
				case "global":
					loader = NewSkillsLoader("", dir, "")
				case "builtin":
					loader = NewSkillsLoader("", "", dir)
				}
				path := filepath.Join(dir, "leaf", "SKILL.md")
				checkTextRead(t, path, filepath.Join(parent, "outside"), "blue", MaxSkillMarkdownBytes, kind, func() bool {
					body, ok := loader.LoadSkill("leaf")
					resolved, served := LoadSkillFile(ResolvedSkill{Path: path})
					_, err := loader.getSkillMetadataChecked(path)
					if kind == "directory" && shelf == "workspace" {
						return !ok && served && errors.Is(err, fspolicy.ErrRefused)
					}
					if kind == "ordinary" || kind == "directory" {
						return ok && served && body == "blue" && resolved == body && err == nil
					}
					if kind == "link" || kind == "fifo" {
						var unresolved *instructionUnresolvedError
						return !ok && !served && errors.As(err, &unresolved)
					}
					return !ok && !served && errors.Is(err, fspolicy.ErrConfinedTooLarge)
				})
			})
		}
	}
}

func TestMenuLinks(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "skills")
	for _, name := range []string{"leaf", "reed"} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, name), 0o700))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "leaf", "note"), []byte("blue"), 0o600))
	require.NoError(t, os.Symlink("note", filepath.Join(dir, "leaf", "SKILL.md")))
	require.NoError(t, os.Symlink("../leaf/note", filepath.Join(dir, "reed", "SKILL.md")))
	loader := NewSkillsLoader(root, "", "")
	_, err := loader.getSkillMetadataChecked(filepath.Join(dir, "reed", "SKILL.md"))
	var unresolved *instructionUnresolvedError
	require.ErrorAs(t, err, &unresolved)
	list := loader.ListSkills()
	require.Len(t, list, 1)
	require.Equal(t, "leaf", list[0].ID)
	require.Equal(t, "blue", list[0].Description)
}

func TestWorkspaceShelfSharedListing(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "skills")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "leaf"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "leaf", "SKILL.md"), []byte("blue"), 0o600))
	loader := NewSkillsLoader(root, "", "")
	shared := NewSharedReads()
	list := loader.ListSkillsShared(shared)
	require.Len(t, list, 1)

	outside := filepath.Join(t.TempDir(), "outside")
	require.NoError(t, os.Rename(dir, outside))
	require.NoError(t, os.Symlink(outside, dir))
	require.Equal(t, list, loader.ListSkillsShared(shared))
	require.Empty(t, loader.ListSkills())
}

func TestShelfEntries(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "leaf"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "leaf", "SKILL.md"), []byte("blue"), 0o600))
	require.NoError(t, os.Symlink("leaf", filepath.Join(dir, "reed")))
	list := NewSkillsLoader("", dir, "").ListSkills()
	require.Len(t, list, 1)
	require.Equal(t, "leaf", list[0].ID)
}

func TestSkillLoad(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "skills", "leaf", "SKILL.md")
	require.NoError(t, os.MkdirAll(path, 0o700))
	global := t.TempDir()
	writeSkillFile(t, global, "leaf", "blue")
	loader := NewSkillsLoader(root, global, "")
	logPath := filepath.Join(t.TempDir(), "log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	body, ok := loader.LoadSkill("leaf")
	logger.DisableFileLogging()
	log, logErr := os.ReadFile(logPath)
	require.NoError(t, logErr)
	require.Equal(t, 1, strings.Count(string(log), path))
	require.Contains(t, string(log), "not a regular file")
	require.True(t, ok)
	require.Equal(t, "# leaf\n", body)
}

func TestInstructionRead(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "SKILL.md")
	require.NoError(t, os.WriteFile(path, []byte(strings.Repeat("a", MaxSkillMarkdownBytes+1)), 0o600))
	data, err := readActivationInstruction(root, instructionRef{rel: "SKILL.md"})
	require.Nil(t, data)
	require.ErrorIs(t, err, ErrSkillInstructionLimit)
	require.NotContains(t, err.Error(), path)
	data, err = readBoundedInstruction("instruction", path, "SKILL.md")
	require.Nil(t, data)
	require.ErrorIs(t, err, fspolicy.ErrConfinedTooLarge)
	require.ErrorIs(t, err, fspolicy.ErrRefused)
	require.NotErrorIs(t, err, os.ErrNotExist)
	require.NotContains(t, err.Error(), path)
}

func TestActivationInstructionLimitMessage(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "leaf")
	path := filepath.Join(dir, "docs", "note.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, make([]byte, MaxSkillMarkdownBytes+2), 0o600))
	ref := instructionRef{rel: "docs/note.md"}
	_, err := readActivationInstruction(dir, ref)
	require.EqualError(t, err, "SKILL_INSTRUCTION_LIMIT: skill 'leaf' was not loaded: the instruction file 'docs/note.md' exceeds the limit of 262,144 bytes (262145 bytes)")
	_, err = readBoundedInstruction("instruction", path, ref.rel)
	var limit *instructionLimitError
	require.ErrorAs(t, err, &limit)
	require.ErrorIs(t, err, fspolicy.ErrConfinedTooLarge)
	require.ErrorIs(t, err, fspolicy.ErrRefused)
}
