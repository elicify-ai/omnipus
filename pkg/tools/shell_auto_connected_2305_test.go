//go:build linux

package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/workspace"
)

func TestShellAuto_DeletesInConnectedFolder(t *testing.T) {
	shellAutoRunModes2305(t, []string{"unlocked", "locked"}, func(t *testing.T, locked bool) {
		t.Run("connected contents", func(t *testing.T) { shellAutoConnectedContents2305(t, locked) })
		t.Run("links to a file outside", func(t *testing.T) { shellAutoConnectedLinks2305(t, locked) })
		if locked {
			t.Run("next to protected data", shellAutoBesideData2305)
		}
	})
}

func shellAutoConnectedContents2305(t *testing.T, locked bool) {
	w := shellAutoWorld2305(t, locked)
	control := filepath.Join(filepath.Dir(w.host), "keep.txt")
	shellAutoWrite2305(t, control, shellAutoPersonContent2305)
	for _, row := range []struct {
		name, command, target string
		folder                bool
		cwd                   string
	}{
		{"absolute file", "rm " + cdelQuote(filepath.Join(w.host, "absolute.txt")), "absolute.txt", false, ""},
		{"cwd in folder", "rm -rf inner", "inner", true, w.host},
		{"cd into folder", "cd photos && rmdir empty", "empty", true, ""},
		{"via workspace name", "unlink photos/unlink.txt", "unlink.txt", false, ""},
		{"shred and remove", "shred -u " + cdelQuote(filepath.Join(w.host, "shred.txt")), "shred.txt", false, ""},
		{"find delete", "find " + cdelQuote(filepath.Join(w.host, "find-root")) + " -delete", "find-root", true, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			path := filepath.Join(w.host, row.target)
			if row.folder {
				require.NoError(t, os.Mkdir(path, 0o700))
				if row.target != "empty" {
					shellAutoWrite2305(t, filepath.Join(path, "child.txt"), shellAutoPersonContent2305)
				}
			} else {
				shellAutoWrite2305(t, path, shellAutoPersonContent2305)
			}
			var extra map[string]any
			if row.cwd != "" {
				extra = map[string]any{"cwd": row.cwd}
			}
			shellAutoRan2305(t, shellAutoCall2305(t, w, row.command, 0, extra))
			cdelRequireAbsent(t, path)
			shellAutoContent2305(t, control, shellAutoPersonContent2305)
			cdelAssertConnection(t, w)
		})
	}
	shellAutoWrite2305(t, filepath.Join(w.host, "last.txt"), shellAutoPersonContent2305)
	shellAutoWrite2305(t, filepath.Join(w.host, "last-subfolder", "child.txt"), shellAutoPersonContent2305)
	shellAutoRan2305(t, shellAutoCall2305(t, w, "rm -rf "+cdelQuote(w.host)+"/*", 0, nil))
	cdelRequireEntriesEmpty(t, w.host)
	shellAutoContent2305(t, control, shellAutoPersonContent2305)
	cdelAssertConnection(t, w)
}

func shellAutoConnectedLinks2305(t *testing.T, locked bool) {
	w := shellAutoWorld2305(t, locked)
	target := filepath.Join(t.TempDir(), "outside.txt")
	shellAutoWrite2305(t, target, shellAutoPersonContent2305)
	for _, dir := range []string{w.work, w.host} {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			link := filepath.Join(dir, "link-to-person-file")
			require.NoError(t, os.Symlink(target, link))
			cmd := "rm " + cdelQuote(link)
			w.requester.approve = false
			shellAutoStopped2305(t, shellAutoCall2305(t, w, cmd, 1, nil), "was not approved")
			got, err := os.Readlink(link)
			require.NoError(t, err)
			require.Equal(t, target, got)
			shellAutoContent2305(t, target, shellAutoPersonContent2305)

			w.requester.approve = true
			shellAutoRan2305(t, shellAutoCall2305(t, w, cmd, 1, nil))
			cdelRequireAbsent(t, link)
			shellAutoContent2305(t, target, shellAutoPersonContent2305)

			require.NoError(t, os.Symlink(target, link))
			shellAutoRan2305(t, shellAutoCall2305(t, w, "unlink "+cdelQuote(link), 0, nil))
			cdelRequireAbsent(t, link)
			shellAutoContent2305(t, target, shellAutoPersonContent2305)
		})
	}
}

func shellAutoBesideData2305(t *testing.T) {
	w := shellAutoWorld2305(t, true)
	parent := filepath.Dir(w.home)
	_, _, err := workspace.CreateMount(w.home, w.wsID, "has-data-folder", parent)
	require.NoError(t, err, "connecting an ancestor of the data folder is permitted")
	own := filepath.Join(w.home, "credentials.json")
	shellAutoWrite2305(t, own, "made-up protected data")
	for _, row := range []struct {
		name, program, tail string
		isDir, empty        bool
	}{
		{"file", "rm", "", false, false},
		{"tree", "rm -rf", "", true, false},
		{"empty-folder", "rmdir", "", true, true},
		{"shred", "shred -u", "", false, false},
		{"find", "find", " -delete", true, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			path := filepath.Join(parent, row.name)
			marker := path
			if row.isDir {
				require.NoError(t, os.Mkdir(path, 0o700))
				marker = filepath.Join(path, "nested.txt")
			}
			if !row.empty {
				shellAutoWrite2305(t, marker, shellAutoPersonContent2305)
			}
			cmd := row.program + " " + cdelQuote(path) + row.tail
			res := shellAutoCall2305(t, w, cmd, 0, nil)
			shellAutoStopped2305(t, res, "Omnipus's data folder")
			require.Contains(t, res.ForLLM, "Connect a folder below it")
			if row.empty {
				cdelRequireEntriesEmpty(t, path)
			} else {
				shellAutoContent2305(t, marker, shellAutoPersonContent2305)
			}
			shellAutoContent2305(t, own, "made-up protected data")

			deeper := filepath.Join(parent, "deeper", row.name)
			if row.isDir {
				require.NoError(t, os.MkdirAll(deeper, 0o700))
				if !row.empty {
					shellAutoWrite2305(t, filepath.Join(deeper, "nested.txt"), shellAutoPersonContent2305)
				}
			} else {
				shellAutoWrite2305(t, deeper, shellAutoPersonContent2305)
			}
			shellAutoRan2305(t, shellAutoCall2305(t, w, row.program+" "+cdelQuote(deeper)+row.tail, 0, nil))
			cdelRequireAbsent(t, deeper)
			shellAutoContent2305(t, own, "made-up protected data")
		})
	}
}

func TestShellAuto_SeveralTargetsOneCard(t *testing.T) {
	shellAutoRunModes2305(t, []string{"unlocked"}, func(t *testing.T, _ bool) {
		// Ten names fit on the card; eleven is the first summarized case.
		for _, n := range []int{3, 9, 10, 11, 12} {
			t.Run(fmt.Sprintf("%d targets", n), func(t *testing.T) { shellAutoCheckTargetCard2305(t, n) })
		}
	})
}

func shellAutoCheckTargetCard2305(t *testing.T, n int) {
	w := shellAutoWorld2305(t, false)
	root := t.TempDir()
	paths := make([]string, 0, n)
		quoted := make([]string, 0, n)
	for i := range n {
		path := filepath.Join(root, fmt.Sprintf("group-%d", i%2), fmt.Sprintf("file-%02d.txt", i))
		shellAutoWrite2305(t, path, shellAutoPersonContent2305)
		paths = append(paths, path)
		quoted = append(quoted, cdelQuote(path))
	}
	control := filepath.Join(filepath.Dir(paths[0]), "not-named.txt")
	shellAutoWrite2305(t, control, shellAutoPersonContent2305)
	cmd := "rm " + strings.Join(quoted, " ")
	for _, yes := range []bool{false, true, true} {
		w.requester.approve = yes
		result := shellAutoCall2305(t, w, cmd, 1, nil)
		note, ok := w.requester.lastArg["note"].(string)
		require.True(t, ok, "delete card must have a note")
		if n <= 10 {
			lines := strings.Split(note, "\n")
			require.Len(t, lines, n+1, "one line per target and one heading: %s", note)
			require.Equal(t, paths, lines[1:], "card must name exactly the paths in this call")
		} else {
			require.Contains(t, note, fmt.Sprintf("%d files or folders", n))
			require.Contains(t, note, "All of them are in "+root)
			for _, path := range paths {
				require.NotContains(t, note, path, "large cards summarize rather than listing names")
			}
		}
		if yes {
			shellAutoRan2305(t, result)
			for _, path := range paths {
				cdelRequireAbsent(t, path)
				shellAutoWrite2305(t, path, shellAutoPersonContent2305)
			}
		} else {
			shellAutoStopped2305(t, result, "was not approved")
			for _, path := range paths {
				shellAutoContent2305(t, path, shellAutoPersonContent2305)
			}
		}
		shellAutoContent2305(t, control, shellAutoPersonContent2305)
		require.Empty(t, w.tool.approvalGrants.AllPathGrants(), "a destructive card must not leave a path allowance")
	}
	folder := filepath.Join(root, "only-this-tree")
	shellAutoWrite2305(t, filepath.Join(folder, "child.txt"), shellAutoPersonContent2305)
	shellAutoRan2305(t, shellAutoCall2305(t, w, "rm -rf "+cdelQuote(folder), 1, nil))
	require.Contains(t, w.requester.lastArg["note"], folder+" (with everything in it)")
	cdelRequireAbsent(t, folder)
	shellAutoContent2305(t, control, shellAutoPersonContent2305)
}
