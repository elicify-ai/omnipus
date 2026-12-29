//go:build linux

package tools

// File-tool, starting-folder and review-turn rows for a connected folder
// reached through a link on Linux. The linked name is the second name of the
// connected folder. The disk is read back after every operation.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func linuxLinkedWorld(t *testing.T, sandboxOn bool) (spellingWorld, string) {
	t.Helper()
	w := newSpellingWorldAt(t, t.TempDir(), "Connected Folder", ShellModeAsk, sandboxOn)
	link := filepath.Join(filepath.Dir(w.mount), "Connected Folder Link")
	spellingSymlink(t, link, w.mount)
	return w, link
}

func TestFolderSpellingFileToolsLinux_LinkOtherSpelling(t *testing.T) {
	for _, sandboxOn := range []bool{true, false} {
		sb := "without-sandbox"
		if sandboxOn {
			sb = "with-sandbox"
		}
		t.Run(sb, func(t *testing.T) {
			w, link := linuxLinkedWorld(t, sandboxOn)
			write := NewWriteFileTool(w.work, true)
			edit := NewEditFileTool(w.work, true)
			storedNew := filepath.Join(w.mount, "filetool-new.txt")
			linkNew := filepath.Join(link, "filetool-new.txt")
			res := write.Execute(w.ctx, map[string]any{
				"path": linkNew, "content": "LINKED", "overwrite": false,
			})
			spellingAllowed(t, res, "write_file through the linked name")
			spellingMustHaveContent(t, storedNew, "LINKED")

			storedTwin := filepath.Join(w.mount, "filetool-twin.txt")
			res = write.Execute(w.ctx, map[string]any{
				"path": storedTwin, "content": "STORED", "overwrite": false,
			})
			spellingAllowed(t, res, "write_file on the connected spelling")
			spellingMustHaveContent(t, storedTwin, "STORED")

			storedEdit := filepath.Join(w.mount, "edit-me.txt")
			require.NoError(t, os.WriteFile(storedEdit, []byte("ORIGINAL"), 0o600))
			linkEdit := filepath.Join(link, "edit-me.txt")
			res = edit.Execute(w.ctx, map[string]any{
				"path": linkEdit, "old_text": "ORIGINAL", "new_text": "CHANGED",
			})
			spellingAllowed(t, res, "edit_file through the linked name")
			spellingMustHaveContent(t, storedEdit, "CHANGED")
			res = write.Execute(w.ctx, map[string]any{
				"path": linkEdit, "content": "REPLACED", "overwrite": true,
			})
			spellingAllowed(t, res, "write_file overwrite through the linked name")
			spellingMustHaveContent(t, storedEdit, "REPLACED")
			storedEdit2 := filepath.Join(w.mount, "edit-stored.txt")
			require.NoError(t, os.WriteFile(storedEdit2, []byte("ORIGINAL"), 0o600))
			res = edit.Execute(w.ctx, map[string]any{
				"path": storedEdit2, "old_text": "ORIGINAL", "new_text": "BYSTORED",
			})
			spellingAllowed(t, res, "edit_file on the connected spelling")
			spellingMustHaveContent(t, storedEdit2, "BYSTORED")
		})
	}
}

func TestFolderSpellingFileToolsLinux_CWDLink(t *testing.T) {
	for _, sandboxOn := range []bool{true, false} {
		sb := "without-sandbox"
		if sandboxOn {
			sb = "with-sandbox"
		}
		t.Run(sb, func(t *testing.T) {
			w, link := linuxLinkedWorld(t, sandboxOn)
			res := fileToolExecWithCWD(t, w, "printf made > cwd-made.txt", link)
			spellingAllowed(t, res, "shell starting folder through the link")
			spellingMustHaveContent(t, filepath.Join(w.mount, "cwd-made.txt"), "made")
			res = fileToolExecWithCWD(t, w, "printf stored > cwd-stored.txt", w.mount)
			spellingAllowed(t, res, "shell starting folder through the connected name")
			spellingMustHaveContent(t, filepath.Join(w.mount, "cwd-stored.txt"), "stored")
		})
	}
}

func TestFolderSpellingFileToolsLinux_ReviewTurnLink(t *testing.T) {
	for _, sandboxOn := range []bool{true, false} {
		sb := "without-sandbox"
		if sandboxOn {
			sb = "with-sandbox"
		}
		t.Run(sb, func(t *testing.T) {
			w, link := linuxLinkedWorld(t, sandboxOn)
			storedPath := filepath.Join(w.mount, "review-read.txt")
			linkPath := filepath.Join(link, "review-read.txt")
			const sentinel = "REVIEW-SENTINEL"
			require.NoError(t, os.WriteFile(storedPath, []byte(sentinel), 0o600))
			fileToolReviewReads(t, w, storedPath, linkPath, sentinel)
			fileToolReviewAllowedTwin(t, w, storedPath)
		})
	}
}

func linuxReplacedWorld(t *testing.T, sandboxOn bool) (spellingWorld, string) {
	t.Helper()
	w := newSpellingWorldAt(t, t.TempDir(), "Connected Folder", ShellModeAsk, sandboxOn)
	x := filepath.Join(w.base, "x-folder")
	return w, x
}

func linuxPrepareReplacedFolder(t *testing.T, w spellingWorld, x string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(x, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(x, "keep.txt"), []byte("keep"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(x, "edit.txt"), []byte("ORIGINAL"), 0o600))
	require.NoError(t, os.Remove(w.mount))
	require.NoError(t, os.Symlink(x, w.mount))
}

func linuxRunReplacedFileRows(t *testing.T, w spellingWorld, x string) {
	t.Helper()
	write := NewWriteFileTool(w.work, true)
	edit := NewEditFileTool(w.work, true)
	xKeep := filepath.Join(x, "keep.txt")
	xEdit := filepath.Join(x, "edit.txt")
	before := "ORIGINAL"

	res := write.Execute(w.ctx, map[string]any{
		"path": filepath.Join(w.mount, "new.txt"), "content": "NEW", "overwrite": false,
	})
	require.Truef(t, res.IsError, "write_file stays closed on a replaced folder: %s", res.ForLLM)
	spellingMustBeAbsent(t, filepath.Join(x, "new.txt"))
	res = write.Execute(w.ctx, map[string]any{
		"path": filepath.Join(w.mount, "edit.txt"), "content": "REPLACED", "overwrite": true,
	})
	require.Truef(t, res.IsError, "write_file overwrite stays closed on a replaced folder: %s", res.ForLLM)
	res = edit.Execute(w.ctx, map[string]any{
		"path": filepath.Join(w.mount, "edit.txt"), "old_text": before, "new_text": "CHANGED",
	})
	require.Truef(t, res.IsError, "edit_file stays closed on a replaced folder: %s", res.ForLLM)
	spellingMustHaveContent(t, xKeep, "keep")
	spellingMustHaveContent(t, xEdit, before)

	ownNew := filepath.Join(x, "own-new.txt")
	res = write.Execute(w.ctx, map[string]any{
		"path": ownNew, "content": "OWN", "overwrite": false,
	})
	require.Truef(t, res.IsError, "write_file stays closed on the target's own path: %s", res.ForLLM)
	spellingMustBeAbsent(t, ownNew)
	res = write.Execute(w.ctx, map[string]any{
		"path": xEdit, "content": "REPLACED", "overwrite": true,
	})
	require.Truef(t, res.IsError, "write_file overwrite stays closed on the target's own path: %s", res.ForLLM)
	res = edit.Execute(w.ctx, map[string]any{
		"path": xEdit, "old_text": before, "new_text": "CHANGED",
	})
	require.Truef(t, res.IsError, "edit_file stays closed on the target's own path: %s", res.ForLLM)
	spellingMustHaveContent(t, xKeep, "keep")
	spellingMustHaveContent(t, xEdit, before)

	cwdRes := fileToolExecWithCWD(t, w, "printf made > cwd-made.txt", x)
	require.Truef(t, cwdRes.IsError, "shell starting folder stays closed on the target's own path: %s", cwdRes.ForLLM)
	spellingMustBeAbsent(t, filepath.Join(x, "cwd-made.txt"))

	review := NewReadFileTool(w.work, true, MaxReadFileSize)
	reviewCtx := fileToolReviewCtx(w)
	reviewRes := review.Execute(reviewCtx, map[string]any{"path": filepath.Join(w.mount, "edit.txt")})
	require.Truef(t, reviewRes.IsError, "review turn read stays closed on a replaced folder: %s", reviewRes.ForLLM)
	reviewOwnRes := review.Execute(reviewCtx, map[string]any{"path": xEdit})
	require.Truef(t, reviewOwnRes.IsError, "review turn read stays closed on the target's own path: %s", reviewOwnRes.ForLLM)
	spellingMustHaveContent(t, xKeep, "keep")
	spellingMustHaveContent(t, xEdit, before)

	// Allowed twins on the ordinary workspace.
	controlWrite := filepath.Join(w.work, "control-write.txt")
	res = write.Execute(w.ctx, map[string]any{
		"path": controlWrite, "content": "CONTROL", "overwrite": false,
	})
	spellingAllowed(t, res, "write_file in the work folder")
	spellingMustHaveContent(t, controlWrite, "CONTROL")
	controlEditFile := filepath.Join(w.work, "control-edit.txt")
	require.NoError(t, os.WriteFile(controlEditFile, []byte("BEFORE"), 0o600))
	res = edit.Execute(w.ctx, map[string]any{
		"path": controlEditFile, "old_text": "BEFORE", "new_text": "AFTER",
	})
	spellingAllowed(t, res, "edit_file in the work folder")
	spellingMustHaveContent(t, controlEditFile, "AFTER")
	cwdControl := fileToolExecWithCWD(t, w, "printf ok > control-cwd.txt", ".")
	spellingAllowed(t, cwdControl, "shell starting folder in the work folder")
	spellingMustHaveContent(t, filepath.Join(w.work, "control-cwd.txt"), "ok")

	own := filepath.Join(w.work, "review-own.txt")
	require.NoError(t, os.WriteFile(own, []byte("OWN-CONTENT"), 0o600))
	ownRes := review.Execute(fileToolReviewCtx(w), map[string]any{"path": own})
	spellingAllowed(t, ownRes, "review turn read in the work folder")
	require.Contains(t, ownRes.ForLLM, "OWN-CONTENT")
}

func TestFolderSpellingFileToolsLinux_FolderReplacedStaysClosed(t *testing.T) {
	for _, sandboxOn := range []bool{true, false} {
		sb := "without-sandbox"
		if sandboxOn {
			sb = "with-sandbox"
		}
		t.Run(sb+"/folder-replaced", func(t *testing.T) {
			w, x := linuxReplacedWorld(t, sandboxOn)
			linuxPrepareReplacedFolder(t, w, x)
			linuxRunReplacedFileRows(t, w, x)
		})
		t.Run(sb+"/parent-replaced", func(t *testing.T) {
			w, _ := linuxReplacedWorld(t, sandboxOn)
			xParent := filepath.Join(w.base, "x-parent")
			xFolder := filepath.Join(xParent, filepath.Base(w.mount))
			require.NoError(t, os.MkdirAll(xFolder, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(xFolder, "keep.txt"), []byte("keep"), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(xFolder, "edit.txt"), []byte("ORIGINAL"), 0o600))
			parent := filepath.Dir(w.mount)
			require.NoError(t, os.RemoveAll(parent))
			require.NoError(t, os.Symlink(xParent, parent))
			linuxRunReplacedFileRows(t, w, xFolder)
		})
	}
}
