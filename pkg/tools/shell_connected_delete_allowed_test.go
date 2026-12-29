//go:build linux || darwin

package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConnectedFolderDeleteRows_AllowedNoLock(t *testing.T) {
	cdelRunAllowedRows(t, false)
}

func cdelAllowedWorld(t *testing.T, sandboxOn bool) (*cdelWorld, map[string]string) {
	t.Helper()
	w := cdelNewWorld(t, sandboxOn, cdelOptions{mountName: cdelNamePlain})
	expected := cdelSeedHost(t, w.host, false)
	return w, expected
}

func cdelPlainWorld(t *testing.T, sandboxOn bool) (*cdelWorld, map[string]string, string, map[string]string) {
	t.Helper()
	w, connectedExpected := cdelAllowedWorld(t, sandboxOn)
	plain := filepath.Join(w.work, "plain-dir")
	require.NoError(t, os.MkdirAll(plain, 0o755))
	plainExpected := cdelSeedHost(t, plain, false)
	return w, connectedExpected, plain, plainExpected
}

func cdelAllowedResult(t *testing.T, w *cdelWorld, command, what string) *ToolResult {
	t.Helper()
	t.Logf("%s row: %s", what, command)
	res := cdelRun(t, w, command, nil)
	require.Falsef(t, res.IsError, "%s must stay allowed: %s", what, res.ForLLM)
	return res
}

func cdelRunAllowedRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("connected-folder-rows", func(t *testing.T) { cdelAllowedConnectedRows(t, sandboxOn) })
	t.Run("plain-folder-rows", func(t *testing.T) { cdelAllowedPlainRows(t, sandboxOn) })
	t.Run("rm-link-not-a-connection", func(t *testing.T) { cdelAllowedNonConnectionLink(t, sandboxOn) })
	t.Run("extra-allowed-rows", func(t *testing.T) { cdelAllowedExtraRows(t, sandboxOn) })
	t.Run("preapproval", func(t *testing.T) { cdelPreApprovalAllowedRows(t, sandboxOn) })
}

func cdelAllowedExtraRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("find-type-f-delete", func(t *testing.T) {
		w, _ := cdelAllowedWorld(t, sandboxOn)
		before := cdelWorkspaceEntries(t, w.work)
		cdelAllowedResult(t, w, "find photos/ -type f -delete", "find type f delete")
		for _, rel := range []string{"one.txt", "keep.txt", "keep.tmp", "other.tmp", "move-me.txt", filepath.Join("sub", "inside.txt")} {
			cdelRequireAbsent(t, filepath.Join(w.host, rel))
		}
		info, err := os.Stat(w.host)
		require.NoError(t, err)
		require.True(t, info.IsDir())
		subInfo, err := os.Stat(filepath.Join(w.host, "sub"))
		require.NoError(t, err)
		require.True(t, subInfo.IsDir())
		subEntries, err := os.ReadDir(filepath.Join(w.host, "sub"))
		require.NoError(t, err)
		require.Len(t, subEntries, 0)
		cdelAssertConnection(t, w)
		require.Equal(t, before, cdelWorkspaceEntries(t, w.work))
	})
	t.Run("rm-comment-mentions-folder", func(t *testing.T) {
		w, expected := cdelAllowedWorld(t, sandboxOn)
		require.NoError(t, os.WriteFile(filepath.Join(w.work, "old.txt"), []byte("made-up old\n"), 0o644))
		cdelAllowedResult(t, w, "rm old.txt # photos stays", "rm comment mentions folder")
		cdelRequireAbsent(t, filepath.Join(w.work, "old.txt"))
		require.Equal(t, []string{cdelNamePlain}, cdelWorkspaceEntries(t, w.work))
		cdelRequireAllFiles(t, w.host, expected)
		cdelAssertConnection(t, w)
	})
	t.Run("rm-comment-quoted-hash-folder", func(t *testing.T) {
		w := cdelNewWorld(t, sandboxOn, cdelOptions{mountName: cdelNameProjectHash})
		expected := cdelSeedHost(t, w.host, false)
		require.NoError(t, os.WriteFile(filepath.Join(w.work, "notes.txt"), []byte("made-up notes\n"), 0o644))
		cdelAllowedResult(t, w, `rm notes.txt # rm -rf "Project #1/"`, "rm comment with quoted hash folder")
		cdelRequireAbsent(t, filepath.Join(w.work, "notes.txt"))
		require.Equal(t, []string{cdelNameProjectHash}, cdelWorkspaceEntries(t, w.work))
		cdelRequireAllFiles(t, w.host, expected)
		cdelAssertConnection(t, w)
	})
	buildRows := []struct {
		label   string
		command string
	}{
		{"cd-and-rm-build", "cd build && rm -rf *"},
		{"cd-semicolon-rm-build", "cd build; rm -rf *"},
		{"subshell-cd-rm-build", "(cd build; rm -rf *)"},
		{"mkdir-p-build-and-cd-rm-build", "mkdir -p build && cd build; rm -rf *"},
	}
	for _, row := range buildRows {
		t.Run(row.label, func(t *testing.T) {
			w, expected := cdelAllowedWorld(t, sandboxOn)
			build := filepath.Join(w.work, "build")
			require.NoError(t, os.MkdirAll(filepath.Join(build, "sub"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(build, "a.txt"), []byte("made-up build a\n"), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(build, "sub", "b.txt"), []byte("made-up build b\n"), 0o644))
			cdelAllowedResult(t, w, row.command, "build context allowed row")
			cdelRequireEntriesEmpty(t, build)
			info, err := os.Stat(build)
			require.NoError(t, err)
			require.True(t, info.IsDir())
			require.Equal(t, []string{"build", cdelNamePlain}, cdelWorkspaceEntries(t, w.work))
			cdelRequireAllFiles(t, w.host, expected)
			cdelAssertConnection(t, w)
		})
	}
}

func cdelAllowedConnectedRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("single-file-inside", func(t *testing.T) {
		w, expected := cdelAllowedWorld(t, sandboxOn)
		before := cdelWorkspaceEntries(t, w.work)
		cdelAllowedResult(t, w, "rm photos/one.txt", "single file inside")
		cdelRequireAbsent(t, filepath.Join(w.host, "one.txt"))
		cdelRequireContent(t, w.host, expected, "keep.txt", "keep.tmp", "other.tmp", "move-me.txt", filepath.Join("sub", "inside.txt"))
		cdelAssertConnection(t, w)
		require.Equal(t, before, cdelWorkspaceEntries(t, w.work))
	})
	t.Run("subfolder-inside", func(t *testing.T) {
		w, expected := cdelAllowedWorld(t, sandboxOn)
		before := cdelWorkspaceEntries(t, w.work)
		cdelAllowedResult(t, w, "rm -r photos/sub", "subfolder inside")
		cdelRequireAbsent(t, filepath.Join(w.host, "sub"))
		cdelRequireContent(t, w.host, expected, "one.txt", "keep.txt", "keep.tmp", "other.tmp", "move-me.txt")
		cdelAssertConnection(t, w)
		require.Equal(t, before, cdelWorkspaceEntries(t, w.work))
	})
	t.Run("rm-r-link-star", func(t *testing.T) {
		w, _ := cdelAllowedWorld(t, sandboxOn)
		before := cdelWorkspaceEntries(t, w.work)
		cdelAllowedResult(t, w, "rm -r photos/*", "rm -r connected folder contents")
		cdelRequireEntriesEmpty(t, w.host)
		cdelAssertConnection(t, w)
		require.Equal(t, before, cdelWorkspaceEntries(t, w.work))
	})
	t.Run("mv-file-inside", func(t *testing.T) {
		w, expected := cdelAllowedWorld(t, sandboxOn)
		before := cdelWorkspaceEntries(t, w.work)
		cdelAllowedResult(t, w, "mv photos/move-me.txt photos/moved.txt", "mv file inside")
		cdelRequireAbsent(t, filepath.Join(w.host, "move-me.txt"))
		cdelRequireContent(t, w.host, map[string]string{"moved.txt": expected["move-me.txt"]}, "moved.txt")
		cdelRequireContent(t, w.host, expected, "one.txt", "keep.txt", "sub/inside.txt")
		cdelAssertConnection(t, w)
		require.Equal(t, before, cdelWorkspaceEntries(t, w.work))
	})
	t.Run("find-name-tmp-delete", func(t *testing.T) {
		w, expected := cdelAllowedWorld(t, sandboxOn)
		before := cdelWorkspaceEntries(t, w.work)
		cdelAllowedResult(t, w, `find photos/ -name "*.tmp" -delete`, "find with name filter")
		cdelRequireAbsent(t, filepath.Join(w.host, "keep.tmp"))
		cdelRequireAbsent(t, filepath.Join(w.host, "other.tmp"))
		cdelRequireContent(t, w.host, expected, "one.txt", "keep.txt", "move-me.txt", filepath.Join("sub", "inside.txt"))
		cdelAssertConnection(t, w)
		require.Equal(t, before, cdelWorkspaceEntries(t, w.work))
	})
}

func cdelAllowedPlainRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("plain-single-file-inside", func(t *testing.T) {
		w, connected, plain, plainExpected := cdelPlainWorld(t, sandboxOn)
		before := cdelWorkspaceEntries(t, w.work)
		cdelAllowedResult(t, w, "rm plain-dir/one.txt", "plain folder single file")
		cdelRequireAbsent(t, filepath.Join(plain, "one.txt"))
		cdelRequireContent(t, plain, plainExpected, "keep.txt", "keep.tmp", "move-me.txt", filepath.Join("sub", "inside.txt"))
		cdelRequireContent(t, w.host, connected, "one.txt", "keep.txt", "sub/inside.txt")
		cdelAssertConnection(t, w)
		require.Equal(t, before, cdelWorkspaceEntries(t, w.work))
	})
	t.Run("plain-subfolder-inside", func(t *testing.T) {
		w, connected, plain, plainExpected := cdelPlainWorld(t, sandboxOn)
		before := cdelWorkspaceEntries(t, w.work)
		cdelAllowedResult(t, w, "rm -r plain-dir/sub", "plain folder subfolder")
		cdelRequireAbsent(t, filepath.Join(plain, "sub"))
		cdelRequireContent(t, plain, plainExpected, "one.txt", "keep.txt", "move-me.txt")
		cdelRequireContent(t, w.host, connected, "one.txt", "keep.txt", "sub/inside.txt")
		cdelAssertConnection(t, w)
		require.Equal(t, before, cdelWorkspaceEntries(t, w.work))
	})
	t.Run("plain-rm-r-star", func(t *testing.T) {
		w, connected, plain, _ := cdelPlainWorld(t, sandboxOn)
		before := cdelWorkspaceEntries(t, w.work)
		cdelAllowedResult(t, w, "rm -r plain-dir/*", "plain folder rm -r *")
		cdelRequireEntriesEmpty(t, plain)
		cdelRequireContent(t, w.host, connected, "one.txt", "keep.txt", "sub/inside.txt")
		cdelAssertConnection(t, w)
		require.Equal(t, before, cdelWorkspaceEntries(t, w.work))
	})
	t.Run("plain-mv-file-inside", func(t *testing.T) {
		w, connected, plain, plainExpected := cdelPlainWorld(t, sandboxOn)
		before := cdelWorkspaceEntries(t, w.work)
		cdelAllowedResult(t, w, "mv plain-dir/move-me.txt plain-dir/moved.txt", "plain folder mv file")
		cdelRequireAbsent(t, filepath.Join(plain, "move-me.txt"))
		cdelRequireContent(t, plain, map[string]string{"moved.txt": plainExpected["move-me.txt"]}, "moved.txt")
		cdelRequireContent(t, w.host, connected, "one.txt", "keep.txt", "sub/inside.txt")
		cdelAssertConnection(t, w)
		require.Equal(t, before, cdelWorkspaceEntries(t, w.work))
	})
	t.Run("plain-find-name-tmp-delete", func(t *testing.T) {
		w, connected, plain, plainExpected := cdelPlainWorld(t, sandboxOn)
		before := cdelWorkspaceEntries(t, w.work)
		cdelAllowedResult(t, w, `find plain-dir/ -name "*.tmp" -delete`, "plain folder find name filter")
		cdelRequireAbsent(t, filepath.Join(plain, "keep.tmp"))
		cdelRequireAbsent(t, filepath.Join(plain, "other.tmp"))
		cdelRequireContent(t, plain, plainExpected, "one.txt", "keep.txt", "move-me.txt")
		cdelRequireContent(t, w.host, connected, "one.txt", "keep.txt", "sub/inside.txt")
		cdelAssertConnection(t, w)
		require.Equal(t, before, cdelWorkspaceEntries(t, w.work))
	})
}

func cdelAllowedNonConnectionLink(t *testing.T, sandboxOn bool) {
	t.Helper()
	w, expected := cdelAllowedWorld(t, sandboxOn)
	target := filepath.Join(w.work, "plain-target")
	require.NoError(t, os.MkdirAll(target, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(target, "target.txt"), []byte("made-up target\n"), 0o644))
	link := filepath.Join(w.work, "plain-link")
	require.NoError(t, os.Symlink("plain-target", link))
	cdelAllowedResult(t, w, "rm plain-link", "rm link that is not a connection")
	cdelRequireAbsent(t, link)
	data, err := os.ReadFile(filepath.Join(target, "target.txt"))
	require.NoError(t, err)
	require.Equal(t, "made-up target\n", string(data))
	cdelRequireContent(t, w.host, expected, "one.txt", "keep.txt", "sub/inside.txt")
	cdelAssertConnection(t, w)
}
