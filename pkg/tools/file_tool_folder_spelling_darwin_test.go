//go:build darwin

package tools

// File-tool and shell-starting-folder rows with the other spelling of a
// connected folder name on macOS. The file tools accept the other spelling,
// and each command's disk effect is checked afterwards.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFolderSpellingFileToolsDarwin_OtherSpelling(t *testing.T) {
	st := spellingStartRow(t)
	for _, names := range []struct {
		label, nfc, nfd string
	}{
		{"buero", spellingBueroNFC, spellingBueroNFD},
		{"fotos", spellingFotosNFC, spellingFotosNFD},
	} {
		t.Run(names.label, func(t *testing.T) {
			darwinLoopForNames(t, names.nfc, names.nfd, func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
				w := darwinWorld(t, base, d, sandboxOn)
				cmdMount := filepath.Join(filepath.Dir(w.mount), d.command)
				write := NewWriteFileTool(w.work, true)
				edit := NewEditFileTool(w.work, true)

				storedNew := filepath.Join(w.mount, "filetool-new.txt")
				otherNew := filepath.Join(cmdMount, "filetool-new.txt")
				res := write.Execute(w.ctx, map[string]any{
					"path": otherNew, "content": "OTHER", "overwrite": false,
				})
				spellingAllowed(t, res, "write_file on the other spelling")
				spellingMustHaveContent(t, storedNew, "OTHER")
				spellingMarkRowRan()

				storedTwin := filepath.Join(w.mount, "filetool-twin.txt")
				res = write.Execute(w.ctx, map[string]any{
					"path": storedTwin, "content": "STORED", "overwrite": false,
				})
				spellingAllowed(t, res, "write_file on the stored spelling")
				spellingMustHaveContent(t, storedTwin, "STORED")

				storedEdit := filepath.Join(w.mount, "edit-me.txt")
				require.NoError(t, os.WriteFile(storedEdit, []byte("ORIGINAL"), 0o600))
				otherEdit := filepath.Join(cmdMount, "edit-me.txt")
				res = edit.Execute(w.ctx, map[string]any{
					"path": otherEdit, "old_text": "ORIGINAL", "new_text": "CHANGED",
				})
				spellingAllowed(t, res, "edit_file on the other spelling")
				spellingMustHaveContent(t, storedEdit, "CHANGED")
				res = write.Execute(w.ctx, map[string]any{
					"path": otherEdit, "content": "REPLACED", "overwrite": true,
				})
				spellingAllowed(t, res, "write_file overwrite on the other spelling")
				spellingMustHaveContent(t, storedEdit, "REPLACED")

				storedEdit2 := filepath.Join(w.mount, "edit-stored.txt")
				require.NoError(t, os.WriteFile(storedEdit2, []byte("ORIGINAL"), 0o600))
				res = edit.Execute(w.ctx, map[string]any{
					"path": storedEdit2, "old_text": "ORIGINAL", "new_text": "BYSTORED",
				})
				spellingAllowed(t, res, "edit_file on the stored spelling")
				spellingMustHaveContent(t, storedEdit2, "BYSTORED")
			})
		})
	}
	spellingFinishRow(t, st)
}

func TestFolderSpellingFileToolsDarwin_CWDOtherSpelling(t *testing.T) {
	st := spellingStartRow(t)
	darwinLoopForNames(t, spellingFotosNFC, spellingFotosNFD, func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
		w := darwinWorld(t, base, d, sandboxOn)
		cmdMount := filepath.Join(filepath.Dir(w.mount), d.command)
		res := fileToolExecWithCWD(t, w, "printf made > cwd-made.txt", cmdMount)
		spellingAllowed(t, res, "shell starting folder in the other spelling")
		spellingMustHaveContent(t, filepath.Join(w.mount, "cwd-made.txt"), "made")
		spellingMarkRowRan()

		storedTwin := w.mount
		res = fileToolExecWithCWD(t, w, "printf stored > cwd-stored.txt", storedTwin)
		spellingAllowed(t, res, "shell starting folder in the stored spelling")
		spellingMustHaveContent(t, filepath.Join(w.mount, "cwd-stored.txt"), "stored")
	})
	spellingFinishRow(t, st)
}

func TestFolderSpellingFileToolsDarwin_ReviewTurnOtherSpelling(t *testing.T) {
	st := spellingStartRow(t)
	darwinLoopForNames(t, spellingFotosNFC, spellingFotosNFD, func(t *testing.T, base string, sandboxOn bool, d darwinSpelling) {
		w := darwinWorld(t, base, d, sandboxOn)
		cmdMount := filepath.Join(filepath.Dir(w.mount), d.command)
		storedPath := filepath.Join(w.mount, "review-read.txt")
		otherPath := filepath.Join(cmdMount, "review-read.txt")
		const sentinel = "REVIEW-SENTINEL"
		require.NoError(t, os.WriteFile(storedPath, []byte(sentinel), 0o600))
		fileToolReviewReads(t, w, storedPath, otherPath, sentinel)
		spellingMarkRowRan()
		fileToolReviewAllowedTwin(t, w, storedPath)
	})
	spellingFinishRow(t, st)
}
