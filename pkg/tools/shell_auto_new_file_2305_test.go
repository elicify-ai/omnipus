//go:build linux

package tools

import (
	"bufio"
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const shellAutoNewFileText2305 = "New files can't be created in this folder. Connect the folder to the workspace first; then it works."

func TestShellAuto_NewFileOutside(t *testing.T) {
	shellAutoRunModes2305(t, []string{"unlocked", "locked"}, func(t *testing.T, locked bool) {
		t.Run("creation shapes", func(t *testing.T) { shellAutoCreationShapes2305(t, locked, false) })
		if locked {
			t.Run("creation shapes in a task", func(t *testing.T) { shellAutoCreationShapes2305(t, true, true) })
			t.Run("directory allowance expires", shellAutoDirectoryAllowance2305)
			t.Run("file allowance does not cover siblings", shellAutoOnlyFileAllowance2305)
			t.Run("open shared memory without an allowance", shellAutoShmCreate2305)
		} else {
			t.Run("folder allowance does not answer a delete", shellAutoUnlockedFolderAllowance2305)
		}
	})
}

func shellAutoCreationShapes2305(t *testing.T, locked, task bool) {
	w := shellAutoWorld2305(t, locked)
	if task {
		w.ctx = WithRunningTaskID(w.ctx, "creation-test-task")
	}
	for _, shape := range []string{"file", "directory then file", "file then write to it again"} {
		t.Run(shape, func(t *testing.T) {
			outside := t.TempDir()
			file := filepath.Join(outside, "new.txt")
			cmd := "printf final > " + cdelQuote(file)
			switch shape {
			case "directory then file":
				folder := filepath.Join(outside, "new-dir")
				file = filepath.Join(folder, "new.txt")
				cmd = "mkdir -p " + cdelQuote(folder) + " && printf final > " + cdelQuote(file)
			case "file then write to it again":
				cmd = "printf first > " + cdelQuote(file) + " && printf final > " + cdelQuote(file)
			}
			marker := filepath.Join(w.work, "started-"+filepath.Base(outside)+"-"+strings.NewReplacer(" ", "-").Replace(shape))
			cmd = "printf started > " + cdelQuote(marker) + "; " + cmd
			res := shellAutoCall2305(t, w, cmd, 0, nil)
			if locked {
				shellAutoStopped2305(t, res, shellAutoNewFileText2305)
				require.Equal(t, shellAutoNewFileText2305, res.ForLLM)
				cdelRequireEntriesEmpty(t, outside)
				cdelRequireAbsent(t, marker)
				_, _, err := workspace.CreateMount(w.home, w.wsID, "connect-"+strings.ReplaceAll(shape, " ", "-"), outside)
				require.NoError(t, err)
				res = shellAutoCall2305(t, w, cmd, 0, nil)
			}
			shellAutoRan2305(t, res)
			shellAutoContent2305(t, marker, "started")
			shellAutoContent2305(t, file, "final")
		})
	}
}

func shellAutoDirectoryAllowance2305(t *testing.T) {
	w := shellAutoWorld2305(t, true)
	root := t.TempDir()
	expire := shellAutoTimedGrant2305(t, w, root)
	file := filepath.Join(root, "file.txt")
	folder := filepath.Join(root, "folder")
	child := filepath.Join(folder, "file.txt")
	shellAutoRan2305(t, shellAutoCall2305(t, w, "printf one > "+cdelQuote(file), 0, nil))
	shellAutoContent2305(t, file, "one")
	shellAutoRan2305(t, shellAutoCall2305(t, w, "mkdir -p "+cdelQuote(folder)+" && printf two > "+cdelQuote(child), 0, nil))
	shellAutoContent2305(t, child, "two")
	expire()
	later := filepath.Join(root, "after-expiry.txt")
	shellAutoStopped2305(t, shellAutoCall2305(t, w, "printf later > "+cdelQuote(later), 0, nil), shellAutoNewFileText2305)
	cdelRequireAbsent(t, later)
	shellAutoContent2305(t, file, "one")
	shellAutoContent2305(t, child, "two")
}

func shellAutoOnlyFileAllowance2305(t *testing.T) {
	w := shellAutoWorld2305(t, true)
	root := t.TempDir()
	file, sibling := filepath.Join(root, "approved.txt"), filepath.Join(root, "new.txt")
	shellAutoWrite2305(t, file, "before")
	shellAutoTimedGrant2305(t, w, file)
	shellAutoStopped2305(t, shellAutoCall2305(t, w, "printf no > "+cdelQuote(sibling), 0, nil), shellAutoNewFileText2305)
	cdelRequireAbsent(t, sibling)
	shellAutoContent2305(t, file, "before")
	shellAutoRan2305(t, shellAutoCall2305(t, w, "printf after > "+cdelQuote(file), 0, nil))
	shellAutoContent2305(t, file, "after")
}

func shellAutoShmCreate2305(t *testing.T) {
	w := shellAutoWorld2305(t, true)
	path := shellAutoShmFile2305(t)
	reserve := shellAutoShmFile2305(t)
	require.NoError(t, os.Rename(path, reserve), "reserve a unique name for the not-yet-existing file")
	cdelRequireAbsent(t, path)
	require.Empty(t, w.tool.approvalGrants.AllPathGrants())
	shellAutoRan2305(t, shellAutoCall2305(t, w, "printf created > "+cdelQuote(path), 0, nil))
	shellAutoContent2305(t, path, "created")
}

func shellAutoUnlockedFolderAllowance2305(t *testing.T) {
	w := shellAutoWorld2305(t, false)
	root := t.TempDir()
	file := filepath.Join(root, "person.txt")
	shellAutoWrite2305(t, file, shellAutoPersonContent2305)
	shellAutoTimedGrant2305(t, w, root)
	w.requester.approve = false
	shellAutoStopped2305(t, shellAutoCall2305(t, w, "rm "+cdelQuote(file), 1, nil), "was not approved")
	shellAutoContent2305(t, file, shellAutoPersonContent2305)
}

func TestLock_MissingPathIsLoggedOnce(t *testing.T) {
	shellAutoRunModes2305(t, []string{"locked"}, func(t *testing.T, _ bool) {
		w := shellAutoWorld2305(t, true)
		root := t.TempDir()
		gone := filepath.Join(root, "allowed-folder")
		require.NoError(t, os.Mkdir(gone, 0o700))
		expire := shellAutoTimedGrant2305(t, w, gone)
		require.NoError(t, os.Rename(gone, filepath.Join(root, "moved-away")))
		cdelRequireAbsent(t, gone)

		var logs bytes.Buffer
		old := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
		t.Cleanup(func() { slog.SetDefault(old) })
		for _, count := range []int{1, 0} {
			logs.Reset()
			result := shellAutoCall2305(t, w, "echo hi", 0, nil)
			shellAutoRan2305(t, result)
			require.Equal(t, "hi", strings.TrimSpace(result.ForLLM))
			reasons := shellAutoMissingPathLog2305(t, logs.Bytes(), gone)
			require.Len(t, reasons, count, "missing allowance path must be logged once per command, not once per rule")
			if count == 1 {
				require.Contains(t, reasons[0], "does not exist")
				expire()
			}
		}
	})
}

func shellAutoMissingPathLog2305(t *testing.T, data []byte, target string) []string {
	t.Helper()
	lines := bufio.NewScanner(bytes.NewReader(data))
	var reasons []string
	for lines.Scan() {
		var record struct {
			Path   string `json:"path"`
			Reason string `json:"reason"`
		}
		require.NoError(t, json.Unmarshal(lines.Bytes(), &record))
		if record.Path == target {
			reasons = append(reasons, record.Reason)
		}
	}
	require.NoError(t, lines.Err())
	return reasons
}
