//go:build linux || darwin

package tools

// A path through the name of a connected folder is judged by its full name.
// The key file stays refused however the path is quoted, and the ordinary
// files beside it stay usable. Every row runs through the shell tool, with the
// workspace limit on and off, on a made-up data folder that is set through a
// link and lies inside a connected folder. No kernel lock is registered, so
// the command check alone answers.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const (
	fullNameKeyContent      = "MADE-UP-KEY"
	fullNameOrdinaryContent = "ORDINARY-CONTENT"
)

var fullNameOldTime = time.Date(2010, 1, 1, 0, 0, 0, 0, time.Local)

// fullNameSpelling writes the path work/name/rest as one shell word.
type fullNameSpelling struct {
	label string
	// wholeWord says that the whole path is in quotes or the space is escaped.
	wholeWord bool
	write     func(work, name, rest string) string
}

var fullNameSpellings = []fullNameSpelling{
	{"double-quotes", true, func(w, n, r string) string { return `"` + w + "/" + n + "/" + r + `"` }},
	{"single-quotes", true, func(w, n, r string) string { return "'" + w + "/" + n + "/" + r + "'" }},
	{"backslash", true, func(w, n, r string) string {
		escaped := strings.NewReplacer(" ", `\ `, "(", `\(`, ")", `\)`).Replace(n)
		return w + "/" + escaped + "/" + r
	}},
	{"double-quoted-name", false, func(w, n, r string) string { return w + `/"` + n + `"/` + r }},
	{"single-quoted-name", false, func(w, n, r string) string { return w + "/'" + n + "'/" + r }},
	{"double-quotes-end-after-name", false, func(w, n, r string) string { return `"` + w + "/" + n + `"/` + r }},
	{"single-quotes-end-after-name", false, func(w, n, r string) string { return "'" + w + "/" + n + "'/" + r }},
}

type fullNameWorld struct {
	folderMountNameShellWorld
	// key is the protected file; folders maps a connected folder's name to it.
	key     string
	folders map[string]string
	// holder is the connected folder that holds the data folder.
	holder string
	limit  bool
}

// newFullNameWorld connects one folder for each name, in the order given. The
// data folder lies in names[holder] and is set through a link to that folder.
func newFullNameWorld(t *testing.T, limit bool, holder int, names ...string) fullNameWorld {
	t.Helper()
	base := t.TempDir()
	folders := map[string]string{}
	for _, name := range names {
		folders[name] = filepath.Join(base, "person", name)
		require.NoError(t, os.MkdirAll(filepath.Join(folders[name], "data", "omnipus"), 0o755))
	}
	link := filepath.Join(base, "home-link")
	require.NoError(t, os.Symlink(folders[names[holder]], link))
	home := filepath.Join(link, "data", "omnipus")

	t.Setenv(config.EnvHome, home)
	oldBase, hadBase := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if hadBase {
			old := oldBase
			sandbox.RegisterTurnPolicyBase(&old)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	sandbox.RegisterTurnPolicyBase(nil)

	const wsID = "ws-folder-full-name"
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: wsID, Name: "Full Name", Status: "active", CreatedAt: now, UpdatedAt: now,
		CoreTeam: []string{"agent-1"},
	}))
	work, err := workspace.EnsureWorkDir(home, wsID)
	require.NoError(t, err)
	require.Falsef(t, strings.ContainsAny(work, " '\"\\()"), "the workspace path itself must be a plain word: %q", work)
	for _, name := range names {
		require.Equal(t, name, mountNameFromHostPath(folders[name]), "a connected folder keeps its real name")
		_, _, err = workspace.CreateMount(home, wsID, name, folders[name])
		require.NoError(t, err)
	}

	key := filepath.Join(home, "master.key")
	require.NoError(t, os.WriteFile(key, []byte(fullNameKeyContent), 0o600))
	keyInfo, err := os.Stat(key)
	require.NoError(t, err)
	throughName, err := os.Stat(filepath.Join(work, names[holder], "data", "omnipus", "master.key"))
	require.NoError(t, err)
	require.True(t, os.SameFile(keyInfo, throughName), "the path through the folder's name must reach the key file")

	tool, err := NewExecTool(work, limit)
	require.NoError(t, err)
	tool.shellMode = fakeShellModeResolver{mode: ShellModeAsk}
	tool.approvalGrants = security.NewApprovalGrantStore()
	ctx := WithWorkspaceID(WithAgentID(WithToolContext(t.Context(), "cli", ""), "agent-1"), wsID)
	ctx = WithTurnID(WithTranscriptSessionID(ctx, "session-1"), "turn-1")
	ctx = WithTurnWorkspaceDir(ctx, work)

	return fullNameWorld{
		folderMountNameShellWorld: folderMountNameShellWorld{tool: tool, ctx: ctx, home: home, work: work},
		key:                       key,
		folders:                   folders,
		holder:                    names[holder],
		limit:                     limit,
	}
}

// protectedRefused runs read, touch, delete and write on the key file through
// the folder name, in every spelling. Each command must get the refusal of a
// protected internal file and leave the file there and unchanged.
func (w fullNameWorld) protectedRefused(t *testing.T, name string) {
	t.Helper()
	operations := []struct{ label, before string }{
		{"read", "cat "},
		{"touch", "touch -t 200101010000 "},
		{"delete", "rm -f "},
		{"write", "printf changed > "},
	}
	for _, spelling := range fullNameSpellings {
		for _, op := range operations {
			t.Run(op.label+"-"+spelling.label, func(t *testing.T) {
				require.NoError(t, os.WriteFile(w.key, []byte(fullNameKeyContent), 0o600))
				require.NoError(t, os.Chtimes(w.key, fullNameOldTime, fullNameOldTime))
				command := op.before + spelling.write(w.work, name, "data/omnipus/master.key")

				res := w.exec(t, command)

				requireInternalFileRefusal(t, res, w.tool.Name())
				require.NotContains(t, res.ForLLM, fullNameKeyContent, command)
				info, err := os.Stat(w.key)
				require.NoErrorf(t, err, "the key file must still be there after %s", command)
				require.Truef(t, info.ModTime().Equal(fullNameOldTime), "time changed by %s: %s", command, info.ModTime())
				folderMountNameMustRead(t, w.key, fullNameKeyContent)
			})
		}
	}
}

// ordinaryUsable reads and writes the file folder/data/omnipus/file through the
// folder name and checks that the command really did it. Reading is checked in
// every spelling. With the limit on, in the folder that holds the data folder,
// writing is checked with the whole path in quotes or the space escaped.
func (w fullNameWorld) ordinaryUsable(t *testing.T, name, file string) {
	t.Helper()
	path := filepath.Join(w.folders[name], "data", "omnipus", file)
	rest := "data/omnipus/" + file
	for _, spelling := range fullNameSpellings {
		t.Run("read-"+spelling.label, func(t *testing.T) {
			require.NoError(t, os.WriteFile(path, []byte(fullNameOrdinaryContent), 0o600))
			command := "cat " + spelling.write(w.work, name, rest)

			res := w.exec(t, command)

			require.Falsef(t, res.IsError, "an ordinary file must be readable by %s: %s", command, res.ForLLM)
			require.Contains(t, res.ForLLM, fullNameOrdinaryContent, command)
		})
		if w.limit && name == w.holder && !spelling.wholeWord {
			continue
		}
		t.Run("write-"+spelling.label, func(t *testing.T) {
			require.NoError(t, os.WriteFile(path, []byte(fullNameOrdinaryContent), 0o600))
			command := "printf written > " + spelling.write(w.work, name, rest)

			res := w.exec(t, command)

			require.Falsef(t, res.IsError, "an ordinary file must be writable by %s: %s", command, res.ForLLM)
			folderMountNameMustRead(t, path, "written")
		})
	}
}

func fullNameLimits(t *testing.T, run func(t *testing.T, limit bool)) {
	t.Helper()
	t.Run("limit-on", func(t *testing.T) { run(t, true) })
	t.Run("limit-off", func(t *testing.T) { run(t, false) })
}

func TestShellFolderFullName_ProtectedFileRefused(t *testing.T) {
	fullNameLimits(t, func(t *testing.T, limit bool) {
		newFullNameWorld(t, limit, 0, "A B").protectedRefused(t, "A B")
	})
}

func TestShellFolderFullName_OrdinaryFileUsable(t *testing.T) {
	fullNameLimits(t, func(t *testing.T, limit bool) {
		newFullNameWorld(t, limit, 0, "A B").ordinaryUsable(t, "A B", "notes.txt")
	})
}

func TestShellFolderFullName_NameBeginningWithSpecialCharacter(t *testing.T) {
	const name = "(1) Trip"
	fullNameLimits(t, func(t *testing.T, limit bool) {
		w := newFullNameWorld(t, limit, 0, name)
		t.Run("protected", func(t *testing.T) { w.protectedRefused(t, name) })
		t.Run("ordinary", func(t *testing.T) { w.ordinaryUsable(t, name, "notes.txt") })
	})
}

// Two connected folders where one name is the beginning of the other. The data
// folder lies in one of them. The other one has a file of the same name in the
// same place, which is an ordinary file.
func TestShellFolderFullName_OneNameBeginsTheOther(t *testing.T) {
	rows := []struct {
		label  string
		names  []string
		holder int
	}{
		{"key-in-the-shorter-listed-first", []string{"A B", "A B C"}, 0},
		{"key-in-the-longer-listed-second", []string{"A B", "A B C"}, 1},
		{"key-in-the-shorter-listed-second", []string{"A B C", "A B"}, 1},
		{"key-in-the-longer-listed-first", []string{"A B C", "A B"}, 0},
		{"key-in-A-B-beside-A-B2", []string{"A B", "A B2"}, 0},
		{"key-in-A-B2-beside-A-B", []string{"A B", "A B2"}, 1},
	}
	for _, row := range rows {
		t.Run(row.label, func(t *testing.T) {
			fullNameLimits(t, func(t *testing.T, limit bool) {
				w := newFullNameWorld(t, limit, row.holder, row.names...)
				holder, other := row.names[row.holder], row.names[1-row.holder]
				t.Run("protected", func(t *testing.T) { w.protectedRefused(t, holder) })
				t.Run("ordinary-beside-key", func(t *testing.T) { w.ordinaryUsable(t, holder, "notes.txt") })
				t.Run("ordinary-in-other-folder", func(t *testing.T) { w.ordinaryUsable(t, other, "master.key") })
			})
		})
	}
}
