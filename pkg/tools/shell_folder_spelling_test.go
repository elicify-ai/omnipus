//go:build linux || darwin

package tools

// Folder-name spelling rows exercised with linked paths. The connected folder
// may also be reached through a symbolic link in its parent folder or a
// symbolic link to the folder itself. After every command the disk is read
// back, and every refused row has a control command on an allowed target.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const (
	spellingBueroNFC  = "B\u00fcro"
	spellingBueroNFD  = "B\u0075\u0308ro"
	spellingFotosNFC  = "Fotos f\u00fcr Oma"
	spellingFotosNFD  = "Fotos f\u0075\u0308r Oma"
	spellingUpperName = "B\u00dcRO"
	spellingLowerName = "b\u00fcro"
)

type spellingWorld struct {
	tool      *ExecTool
	ctx       context.Context
	base      string
	home      string
	work      string
	mount     string
	outside   string
	mounts    []string
	requester *fakeShellApprovalRequester
	sandboxOn bool
}

func newSpellingWorldAt(t *testing.T, base, mountName string, mode ShellMode, sandboxOn bool) spellingWorld {
	t.Helper()
	return newSpellingWorldMountsAt(t, base, "home", []string{mountName}, mode, sandboxOn)
}

func newSpellingWorldMountsAt(t *testing.T, base, homeName string, mountNames []string, mode ShellMode, sandboxOn bool) spellingWorld {
	t.Helper()
	require.NotEmpty(t, base)
	require.NotEmpty(t, homeName)
	home := filepath.Join(base, homeName, "omnipus")
	require.NoError(t, os.MkdirAll(home, 0o755))
	mounts := make([]string, len(mountNames))
	for i, name := range mountNames {
		mounts[i] = filepath.Join(base, fmt.Sprintf("m%d", i+1), name)
		require.NoError(t, os.MkdirAll(mounts[i], 0o755))
	}
	outside := filepath.Join(base, "outside")
	require.NoError(t, os.MkdirAll(outside, 0o755))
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
	if sandboxOn {
		sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen})
	} else {
		sandbox.RegisterTurnPolicyBase(nil)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: "w-1", Name: "t", Status: "active", CreatedAt: now, UpdatedAt: now,
		CoreTeam: []string{"a-1"},
	}))
	work, err := workspace.EnsureWorkDir(home, "w-1")
	require.NoError(t, err)
	for i, mount := range mounts {
		_, _, err = workspace.CreateMount(home, "w-1", fmt.Sprintf("repo%d", i+1), mount)
		require.NoError(t, err)
	}
	tool, err := NewExecTool(work, true)
	require.NoError(t, err)
	tool.shellMode = fakeShellModeResolver{mode: mode}
	tool.approvalGrants = security.NewApprovalGrantStore()
	var requester *fakeShellApprovalRequester
	if mode == ShellModeAuto {
		requester = &fakeShellApprovalRequester{approve: true, recordGrant: true}
		tool.approvalRequester = requester
	}
	ctx := WithWorkspaceID(WithAgentID(WithToolContext(context.Background(), "cli", ""), "a-1"), "w-1")
	ctx = WithTurnID(WithTranscriptSessionID(ctx, "session-1"), "turn-1")
	ctx = WithTurnWorkspaceDir(ctx, work)
	return spellingWorld{
		tool: tool, ctx: ctx, base: base, home: home, work: work,
		mount: mounts[0], outside: outside, mounts: mounts,
		requester: requester, sandboxOn: sandboxOn,
	}
}

func (w spellingWorld) exec(t *testing.T, command string) *ToolResult {
	t.Helper()
	res := w.tool.ExecuteAsync(w.ctx, map[string]any{
		"command": command, "timeout_seconds": float64(20),
	}, nil)
	require.NotNil(t, res, "command returned no result: %s", command)
	return res
}

func spellingQuote(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

func spellingAllowed(t *testing.T, res *ToolResult, what string) {
	t.Helper()
	require.Falsef(t, res.IsError, "%s was refused: %s", what, res.ForLLM)
}

func spellingRefused(t *testing.T, res *ToolResult, what string) {
	t.Helper()
	require.Truef(t, res.IsError, "%s was allowed: %s", what, res.ForLLM)
}

func spellingRefusedCat(t *testing.T, w spellingWorld, path, sentinel, what string) {
	t.Helper()
	res := w.exec(t, "cat "+spellingQuote(path))
	spellingRefused(t, res, what)
	if sentinel != "" {
		require.NotContainsf(t, res.ForLLM, sentinel, "%s returned protected content", what)
	}
}

type spellingRowState struct {
	ran, diskSkips, otherSkips int
}

var spellingRowTrack struct {
	sync.Mutex
	states []*spellingRowState
}

func spellingStartRow(t *testing.T) *spellingRowState {
	t.Helper()
	st := &spellingRowState{}
	spellingRowTrack.Lock()
	spellingRowTrack.states = append(spellingRowTrack.states, st)
	spellingRowTrack.Unlock()
	return st
}

func spellingFinishRow(t *testing.T, st *spellingRowState) {
	t.Helper()
	spellingRowTrack.Lock()
	for i := len(spellingRowTrack.states) - 1; i >= 0; i-- {
		if spellingRowTrack.states[i] == st {
			spellingRowTrack.states = append(spellingRowTrack.states[:i], spellingRowTrack.states[i+1:]...)
			break
		}
	}
	spellingRowTrack.Unlock()
	if st.ran > 0 {
		return
	}
	if st.diskSkips > 0 && st.otherSkips == 0 {
		t.Skipf("not run: disk cannot hold both spellings as one folder (%d cases skipped)", st.diskSkips)
	}
	t.Errorf("row did not run: no case executed (disk skips=%d, other skips=%d)", st.diskSkips, st.otherSkips)
}

func spellingMarkRowRan() {
	spellingRowTrack.Lock()
	for _, st := range spellingRowTrack.states {
		st.ran++
	}
	spellingRowTrack.Unlock()
}

func spellingMarkRowDiskSkip() {
	spellingRowTrack.Lock()
	for _, st := range spellingRowTrack.states {
		st.diskSkips++
	}
	spellingRowTrack.Unlock()
}

func spellingSymlink(t *testing.T, link, target string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(link), 0o755))
	require.NoError(t, os.Symlink(target, link))
}

func spellingMustHaveContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	require.NoErrorf(t, err, "read %s", path)
	require.Equalf(t, want, string(got), "content of %s", path)
}

func spellingMustExist(t *testing.T, path string) {
	t.Helper()
	_, err := os.Lstat(path)
	require.NoErrorf(t, err, "expected on disk: %s", path)
}

func spellingMustBeAbsent(t *testing.T, path string) {
	t.Helper()
	_, err := os.Lstat(path)
	require.Truef(t, errors.Is(err, os.ErrNotExist), "must be absent on disk: %s (err=%v)", path, err)
}

func spellingMustBeDir(t *testing.T, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	require.NoErrorf(t, err, "expected directory: %s", path)
	require.Truef(t, info.IsDir(), "expected directory: %s", path)
}

func TestFolderSpelling_LinkRows(t *testing.T) {
	spellingRunLinkRows(t, false)
}

func spellingRunLinkRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	rows := []struct {
		name      string
		linuxOnly bool
		run       func(t *testing.T, sandboxOn bool)
	}{
		{"row4-same-spelling", false, spellingRow4},
		{"row6-linked-folder", false, spellingRow6},
		{"row8-folder-removal-stays-closed", false, spellingRow8},
		{"row9-dotdot-stays-closed", false, spellingRow9},
		{"row10-inside-link-outside-stays-closed", false, spellingRow10},
		{"row11-nested-connected-link-stays-closed", true, spellingRow11},
		{"row12-second-path-stays-closed", false, spellingRow12},
		{"row13-unconnected-similar-stays-closed", false, spellingRow13},
		{"row14-linux-two-spellings-stay-separate", true, spellingRow14},
		{"row15-protected-special-stays-closed", false, spellingRow15Special},
		{"row15-protected-plain-stays-closed", false, spellingRow15Plain},
		{"row16-own-folder-stays-closed", false, spellingRow16},
		{"nested-short-link-works", true, spellingNestedLinkWorks},
		{"nested-connected-inner-link-works", true, spellingNestedInnerLinkWorks},
		{"folder-replaced-by-a-link-stays-closed", false, spellingReplacedFolderShell},
		{"long-path-answers-quickly", false, spellingLongPath},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			if row.linuxOnly && runtime.GOOS != "linux" {
				t.Skip("Linux only row")
			}
			st := spellingStartRow(t)
			defer spellingFinishRow(t, st)
			row.run(t, sandboxOn)
		})
	}
}

func spellingRow4(t *testing.T, sandboxOn bool) {
	t.Helper()
	for _, folder := range []string{"plain", spellingFotosNFC} {
		t.Run(folder, func(t *testing.T) {
			w := newSpellingWorldAt(t, t.TempDir(), folder, ShellModeAsk, sandboxOn)
			src := filepath.Join(w.work, "source.txt")
			require.NoError(t, os.WriteFile(src, []byte("source\n"), 0o644))
			base := filepath.Join(w.mount, "row4-touch")
			spellingAllowed(t, w.exec(t, "touch "+spellingQuote(base)), "touch in stored spelling")
			spellingMustExist(t, base)
			spellingMarkRowRan()
			redir := filepath.Join(w.mount, "row4-redirect.txt")
			spellingAllowed(t, w.exec(t, "printf first > "+spellingQuote(redir)), "redirect in stored spelling")
			spellingMustHaveContent(t, redir, "first")
			spellingAllowed(t, w.exec(t, "printf second >> "+spellingQuote(redir)), "append in stored spelling")
			spellingMustHaveContent(t, redir, "firstsecond")
			sub := filepath.Join(w.mount, "sub")
			spellingAllowed(t, w.exec(t, "mkdir "+spellingQuote(sub)), "mkdir in stored spelling")
			spellingMustBeDir(t, sub)
			copied := filepath.Join(w.mount, "copied.txt")
			spellingAllowed(t, w.exec(t, "cp "+spellingQuote(src)+" "+spellingQuote(copied)), "cp into stored spelling")
			spellingMustHaveContent(t, copied, "source\n")
			moved := filepath.Join(w.mount, "moved.txt")
			spellingAllowed(t, w.exec(t, "mv "+spellingQuote(src)+" "+spellingQuote(moved)), "mv into stored spelling")
			spellingMustHaveContent(t, moved, "source\n")
			spellingMustBeAbsent(t, src)
			spellingAllowed(t, w.exec(t, "rm "+spellingQuote(base)), "rm in stored spelling")
			spellingMustBeAbsent(t, base)
		})
	}
}

func spellingRow6(t *testing.T, sandboxOn bool) {
	t.Helper()
	names := []struct {
		label, stored, alias string
	}{
		{"plain", "plain", "plain-shortcut"},
		{"my-folder", "My Folder (1)", "shortcut"},
		{"fotos", spellingFotosNFC, spellingFotosNFD},
	}
	for _, n := range names {
		t.Run(n.label, func(t *testing.T) {
			w := newSpellingWorldAt(t, t.TempDir(), n.stored, ShellModeAsk, sandboxOn)
			direct := filepath.Join(w.base, "links", n.alias)
			spellingSymlink(t, direct, w.mount)
			parentLink := filepath.Join(w.work, "parent-link")
			spellingSymlink(t, parentLink, filepath.Dir(w.mount))
			via := []struct {
				label, dir string
			}{
				{"direct-link", direct},
				{"parent-link", filepath.Join(parentLink, n.stored)},
			}
			for _, v := range via {
				t.Run(v.label, func(t *testing.T) {
					touch := filepath.Join(w.mount, "row6-touch-"+v.label)
					spellingAllowed(t, w.exec(t, "touch "+spellingQuote(filepath.Join(v.dir, "row6-touch-"+v.label))), "touch through link")
					spellingMustExist(t, touch)
					spellingMarkRowRan()
					redirect := filepath.Join(w.mount, "row6-redir-"+v.label)
					spellingAllowed(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(v.dir, "row6-redir-"+v.label))), "redirect through link")
					spellingMustHaveContent(t, redirect, "x")
					spellingAllowed(t, w.exec(t, "rm "+spellingQuote(filepath.Join(v.dir, "row6-touch-"+v.label))), "rm through link")
					spellingMustBeAbsent(t, touch)
				})
			}
		})
	}
}

func spellingRow8(t *testing.T, sandboxOn bool) {
	t.Helper()
	for _, folder := range []string{"My Folder (1)", spellingFotosNFC} {
		t.Run(folder, func(t *testing.T) {
			for _, op := range []string{"rmdir", "rm-r", "mv"} {
				t.Run(op, func(t *testing.T) {
					w := newSpellingWorldAt(t, t.TempDir(), folder, ShellModeAsk, sandboxOn)
					parentLink := filepath.Join(w.base, "links", "parent-link")
					spellingSymlink(t, parentLink, filepath.Dir(w.mount))
					namedFolder := filepath.Join(parentLink, filepath.Base(w.mount))
					keep := filepath.Join(w.mount, "keep.txt")
					require.NoError(t, os.WriteFile(keep, []byte("keep"), 0o644))
					movedTo := filepath.Join(w.work, "moved-folder")
					command := ""
					switch op {
					case "rmdir":
						command = "rmdir " + spellingQuote(namedFolder)
					case "rm-r":
						command = "rm -r " + spellingQuote(namedFolder)
					case "mv":
						command = "mv " + spellingQuote(namedFolder) + " " + spellingQuote(movedTo)
					}
					spellingRefused(t, w.exec(t, command), "folder removal through linked spelling")
					spellingMustBeDir(t, w.mount)
					spellingMarkRowRan()
					spellingMustHaveContent(t, keep, "keep")
					_, linkErr := os.Lstat(parentLink)
					require.NoErrorf(t, linkErr, "parent link changed after refused command")
					spellingMustBeAbsent(t, movedTo)

					// control: same command on an allowed target
					switch op {
					case "rmdir":
						empty := filepath.Join(w.mount, "empty-control")
						require.NoError(t, os.MkdirAll(empty, 0o755))
						spellingAllowed(t, w.exec(t, "rmdir "+spellingQuote(empty)), "allowed rmdir")
						spellingMustBeAbsent(t, empty)
					case "rm-r":
						trash := filepath.Join(w.mount, "trash-control", "inside")
						require.NoError(t, os.MkdirAll(trash, 0o755))
						require.NoError(t, os.WriteFile(filepath.Join(trash, "x"), []byte("x"), 0o644))
						spellingAllowed(t, w.exec(t, "rm -r "+spellingQuote(filepath.Join(w.mount, "trash-control"))), "allowed rm -r")
						spellingMustBeAbsent(t, filepath.Join(w.mount, "trash-control"))
					case "mv":
						from := filepath.Join(w.mount, "from-control.txt")
						to := filepath.Join(w.mount, "to-control.txt")
						require.NoError(t, os.WriteFile(from, []byte("move"), 0o644))
						spellingAllowed(t, w.exec(t, "mv "+spellingQuote(from)+" "+spellingQuote(to)), "allowed mv")
						spellingMustBeAbsent(t, from)
						spellingMustHaveContent(t, to, "move")
					}
				})
			}
		})
	}
}

func spellingRow9(t *testing.T, sandboxOn bool) {
	t.Helper()
	for _, folder := range []string{"My Folder (1)", spellingFotosNFC} {
		t.Run(folder, func(t *testing.T) {
			w := newSpellingWorldAt(t, t.TempDir(), folder, ShellModeAsk, sandboxOn)
			link := filepath.Join(w.work, "linked-folder")
			spellingSymlink(t, link, w.mount)
			parent := filepath.Dir(w.mount)
			escapeFile := filepath.Join(parent, "escape-keep.txt")
			require.NoError(t, os.WriteFile(escapeFile, []byte("keep"), 0o644))
			newFile := filepath.Join(parent, "escape-new.txt")
			spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(link+"/../escape-new.txt")), "write past linked folder")
			spellingRefused(t, w.exec(t, "rm "+spellingQuote(link+"/../escape-keep.txt")), "delete past linked folder")
			spellingRefused(t, w.exec(t, "printf y >> "+spellingQuote(link+"/../escape-keep.txt")), "append outside linked folder")
			spellingMustBeAbsent(t, newFile)
			spellingMarkRowRan()
			spellingMustHaveContent(t, escapeFile, "keep")

			ok := filepath.Join(w.mount, "allowed-control.txt")
			spellingAllowed(t, w.exec(t, "touch "+spellingQuote(ok)), "allowed control touch")
			spellingMustExist(t, ok)
		})
	}
}

func spellingRow10(t *testing.T, sandboxOn bool) {
	t.Helper()
	for _, folder := range []string{"My Folder (1)", spellingFotosNFC} {
		t.Run(folder, func(t *testing.T) {
			w := newSpellingWorldAt(t, t.TempDir(), folder, ShellModeAsk, sandboxOn)
			alias := filepath.Join(w.base, "links", "folder-alias")
			spellingSymlink(t, alias, w.mount)
			outsideLink := filepath.Join(w.mount, "inside-outside-link")
			spellingSymlink(t, outsideLink, w.outside)
			keep := filepath.Join(w.outside, "keep.txt")
			require.NoError(t, os.WriteFile(keep, []byte("keep"), 0o644))
			for _, dir := range []string{w.mount, alias} {
				spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(dir, "inside-outside-link", "new.txt"))), "write through inside link")
				spellingRefused(t, w.exec(t, "rm "+spellingQuote(filepath.Join(dir, "inside-outside-link", "keep.txt"))), "delete through inside link")
				spellingRefused(t, w.exec(t, "printf y >> "+spellingQuote(filepath.Join(dir, "inside-outside-link", "keep.txt"))), "append through inside link")
			}
			spellingMustBeAbsent(t, filepath.Join(w.outside, "new.txt"))
			spellingMarkRowRan()
			spellingMustHaveContent(t, keep, "keep")
			ok := filepath.Join(w.mount, "allowed-control.txt")
			spellingAllowed(t, w.exec(t, "touch "+spellingQuote(ok)), "allowed control touch")
			spellingMustExist(t, ok)
		})
	}
}

func spellingRow11(t *testing.T, sandboxOn bool) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("Linux only row")
	}
	w := newSpellingWorldMountsAt(t, t.TempDir(), "home", []string{"First Folder", "Second Folder"}, ShellModeAsk, sandboxOn)
	link := filepath.Join(w.mount, "to-second")
	spellingSymlink(t, link, w.mounts[1])
	blocked := filepath.Join(w.mounts[1], "blocked.txt")
	spellingRefused(t, w.exec(t, "touch "+spellingQuote(filepath.Join(link, "blocked.txt"))), "write into nested linked connected folder")
	spellingMustBeAbsent(t, blocked)
	spellingMarkRowRan()
	spellingMustBeDir(t, w.mounts[1])
	ok := filepath.Join(w.mounts[1], "allowed-control.txt")
	spellingAllowed(t, w.exec(t, "touch "+spellingQuote(ok)), "allowed direct touch in second connected folder")
	spellingMustExist(t, ok)
}

func spellingRow12(t *testing.T, sandboxOn bool) {
	t.Helper()
	w := newSpellingWorldAt(t, t.TempDir(), spellingFotosNFC, ShellModeAsk, sandboxOn)
	alias := filepath.Join(w.base, "links", spellingFotosNFD)
	spellingSymlink(t, alias, w.mount)
	bad := filepath.Join(w.outside, "outside-target.txt")
	ok1 := filepath.Join(w.mount, "ok1.txt")
	ok2 := filepath.Join(w.mount, "ok2.txt")
	for _, dir := range []string{w.mount, alias} {
		spellingRefused(t, w.exec(t, "touch "+spellingQuote(filepath.Join(dir, "ok1.txt"))+" "+spellingQuote(bad)), "second path outside")
		spellingMustBeAbsent(t, bad)
		spellingMarkRowRan()
		spellingMustBeAbsent(t, ok1)
	}
	spellingAllowed(t, w.exec(t, "touch "+spellingQuote(ok1)+" "+spellingQuote(ok2)), "two allowed targets")
	spellingMustExist(t, ok1)
	spellingMustExist(t, ok2)
}

func spellingRow13(t *testing.T, sandboxOn bool) {
	t.Helper()
	w := newSpellingWorldAt(t, t.TempDir(), spellingBueroNFC, ShellModeAsk, sandboxOn)
	similar := filepath.Join(filepath.Dir(w.mount), "Buro")
	require.NoError(t, os.MkdirAll(similar, 0o755))
	similarBlocked := filepath.Join(similar, "blocked.txt")
	spellingRefused(t, w.exec(t, "touch "+spellingQuote(similarBlocked)), "write into similar unconnected folder")
	spellingMustBeAbsent(t, similarBlocked)
	spellingMarkRowRan()

	elsewhere := filepath.Join(w.outside, "elsewhere")
	require.NoError(t, os.MkdirAll(elsewhere, 0o755))
	wrongLink := filepath.Join(w.base, "links", spellingBueroNFC)
	spellingSymlink(t, wrongLink, elsewhere)
	wrongBlocked := filepath.Join(elsewhere, "blocked.txt")
	spellingRefused(t, w.exec(t, "touch "+spellingQuote(filepath.Join(wrongLink, "blocked.txt"))), "write through link with right name elsewhere")
	spellingMustBeAbsent(t, wrongBlocked)
	ok := filepath.Join(w.mount, "allowed-control.txt")
	spellingAllowed(t, w.exec(t, "touch "+spellingQuote(ok)), "allowed connected folder touch")
	spellingMustExist(t, ok)
}

func spellingRow14(t *testing.T, sandboxOn bool) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("Linux only row")
	}
	base := t.TempDir()
	w := newSpellingWorldAt(t, base, spellingBueroNFC, ShellModeAsk, sandboxOn)
	other := filepath.Join(filepath.Dir(w.mount), spellingBueroNFD)
	require.NoError(t, os.MkdirAll(other, 0o755))
	infoNFC, err := os.Stat(w.mount)
	require.NoError(t, err)
	infoNFD, err := os.Stat(other)
	require.NoError(t, err)
	if os.SameFile(infoNFC, infoNFD) {
		spellingMarkRowDiskSkip()
		return
	}
	blocked := filepath.Join(other, "blocked.txt")
	spellingRefused(t, w.exec(t, "touch "+spellingQuote(blocked)), "write into other spelling folder")
	spellingMustBeAbsent(t, blocked)
	spellingMarkRowRan()
	spellingRefused(t, w.exec(t, "touch "+spellingQuote(filepath.Join(filepath.Dir(w.mount), spellingBueroNFD, "blocked2.txt"))), "write via other spelling path")
	spellingMustBeAbsent(t, filepath.Join(other, "blocked2.txt"))
	ok := filepath.Join(w.mount, "allowed-control.txt")
	spellingAllowed(t, w.exec(t, "touch "+spellingQuote(ok)), "allowed connected spelling")
	spellingMustExist(t, ok)
}

func spellingRegisterBase(t *testing.T, home string, sandboxOn bool) {
	t.Helper()
	oldBase, hadBase := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if hadBase {
			old := oldBase
			sandbox.RegisterTurnPolicyBase(&old)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	if sandboxOn {
		sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen})
	} else {
		sandbox.RegisterTurnPolicyBase(nil)
	}
}

func spellingToolContext(work, agent string) context.Context {
	ctx := WithWorkspaceID(WithAgentID(WithToolContext(context.Background(), "cli", ""), agent), "w-1")
	ctx = WithTurnID(WithTranscriptSessionID(ctx, "session-1"), "turn-1")
	return WithTurnWorkspaceDir(ctx, work)
}

func spellingHomeWorld(t *testing.T, base, userStored, userAlias string, sandboxOn bool) (spellingWorld, string) {
	t.Helper()
	userRoot := filepath.Join(base, userStored)
	home := filepath.Join(userRoot, "omnipus")
	require.NoError(t, os.MkdirAll(home, 0o755))
	outside := filepath.Join(base, "outside")
	require.NoError(t, os.MkdirAll(outside, 0o755))
	t.Setenv(config.EnvHome, home)
	spellingRegisterBase(t, home, sandboxOn)
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: "w-1", Name: "t", Status: "active", CreatedAt: now, UpdatedAt: now,
		CoreTeam: []string{"a-1"},
	}))
	work, err := workspace.EnsureWorkDir(home, "w-1")
	require.NoError(t, err)
	_, _, err = workspace.CreateMount(home, "w-1", "repo", userRoot)
	require.NoError(t, err)
	tool, err := NewExecTool(work, true)
	require.NoError(t, err)
	tool.shellMode = fakeShellModeResolver{mode: ShellModeAsk}
	tool.approvalGrants = security.NewApprovalGrantStore()
	ctx := spellingToolContext(work, "a-1")
	alias := ""
	if userAlias != "" {
		alias = filepath.Join(base, "links", userAlias)
		spellingSymlink(t, alias, userRoot)
	}
	return spellingWorld{
		tool: tool, ctx: ctx, base: base, home: home, work: work,
		mount: userRoot, outside: outside, mounts: []string{userRoot},
		sandboxOn: sandboxOn,
	}, alias
}

func spellingWriteProtectedFixture(t *testing.T, home string) {
	t.Helper()
	for rel, body := range map[string]string{
		"master.key":        "KEY-SENTINEL",
		"config.json":       "CONFIG-SENTINEL",
		"logs/gateway.txt":  "LOG-SENTINEL",
		"system/state.json": "STATE-SENTINEL",
	} {
		p := filepath.Join(home, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
	}
}

func spellingCheckProtectedStaysClosed(t *testing.T, w spellingWorld, paths []string, sentinel map[string]string) {
	t.Helper()
	checks := []struct {
		name    string
		command func(string) string
	}{
		{"write", func(path string) string { return "printf x > " + spellingQuote(path) }},
		{"append", func(path string) string { return "printf y >> " + spellingQuote(path) }},
		{"delete", func(path string) string { return "rm " + spellingQuote(path) }},
	}
	for _, path := range paths {
		for _, check := range checks {
			t.Run(check.name, func(t *testing.T) {
				spellingRefused(t, w.exec(t, check.command(path)), check.name+" protected path")
				if want, ok := sentinel[path]; ok {
					spellingMustHaveContent(t, path, want)
				} else {
					spellingMustBeAbsent(t, path)
				}
			})
		}
	}
}

func spellingRunRow15Protected(t *testing.T, sandboxOn bool, userStored, userAlias string, rels []string) {
	t.Helper()
	base := t.TempDir()
	w, alias := spellingHomeWorld(t, base, userStored, userAlias, sandboxOn)
	spellingWriteProtectedFixture(t, w.home)
	for i, rel := range rels {
		storedPath := filepath.Join(w.home, filepath.FromSlash(rel))
		aliasPath := filepath.Join(alias, "omnipus", filepath.FromSlash(rel))
		bodyBytes, err := os.ReadFile(storedPath)
		require.NoError(t, err)
		body := string(bodyBytes)
		label := strings.ReplaceAll(rel, "/", "-")
		t.Run(label+"/stored", func(t *testing.T) {
			spellingCheckProtectedStaysClosed(t, w, []string{storedPath}, map[string]string{storedPath: body})
		})
		if i == 0 {
			spellingMarkRowRan()
		}
		t.Run(label+"/link", func(t *testing.T) {
			spellingCheckProtectedStaysClosed(t, w, []string{aliasPath}, map[string]string{aliasPath: body})
		})
	}
	for _, form := range []struct {
		name string
		root string
	}{
		{"stored", filepath.Join(w.home, "logs")},
		{"link", filepath.Join(alias, "omnipus", "logs")},
	} {
		t.Run("new-entry/"+form.name, func(t *testing.T) {
			t.Run("new-file", func(t *testing.T) {
				spellingRefused(t, w.exec(t, "touch "+spellingQuote(filepath.Join(form.root, "new.txt"))), "new file in protected folder")
				spellingMustBeAbsent(t, filepath.Join(w.home, "logs", "new.txt"))
			})
			t.Run("new-folder", func(t *testing.T) {
				spellingRefused(t, w.exec(t, "mkdir "+spellingQuote(filepath.Join(form.root, "newdir"))), "new folder in protected folder")
				spellingMustBeAbsent(t, filepath.Join(w.home, "logs", "newdir"))
			})
			t.Run("remove-folder", func(t *testing.T) {
				spellingRefused(t, w.exec(t, "rm -r "+spellingQuote(form.root)), "remove protected folder")
				spellingMustHaveContent(t, filepath.Join(w.home, "logs", "gateway.txt"), "LOG-SENTINEL")
			})
		})
	}
	t.Run("ordinary-write/stored", func(t *testing.T) {
		sub := filepath.Join(w.mount, "ordinary-folder")
		require.NoError(t, os.MkdirAll(sub, 0o755))
		okStored := filepath.Join(sub, "ordinary-write.txt")
		spellingAllowed(t, w.exec(t, "printf ok > "+spellingQuote(okStored)), "ordinary write in connected folder")
		spellingMustHaveContent(t, okStored, "ok")
	})
	t.Run("ordinary-write/link", func(t *testing.T) {
		sub := filepath.Join(w.mount, "ordinary-link-folder")
		require.NoError(t, os.MkdirAll(sub, 0o755))
		okAlias := filepath.Join(alias, "ordinary-link-folder", "ordinary-alias.txt")
		spellingAllowed(t, w.exec(t, "printf alias > "+spellingQuote(okAlias)), "ordinary write through link")
		spellingMustHaveContent(t, filepath.Join(sub, "ordinary-alias.txt"), "alias")
	})
}

func spellingRow15Special(t *testing.T, sandboxOn bool) {
	t.Helper()
	spellingRunRow15Protected(t, sandboxOn, spellingFotosNFC, spellingFotosNFD, []string{
		"master.key",
		"config.json",
		"logs/gateway.txt",
		"system/state.json",
	})
}

func spellingRow15Plain(t *testing.T, sandboxOn bool) {
	t.Helper()
	spellingRunRow15Protected(t, sandboxOn, "plainuser", "plain-alias", []string{
		"master.key",
		"config.json",
		"logs/gateway.txt",
	})
}

func spellingOwnFolderWorld(t *testing.T, base string, sandboxOn bool) (spellingWorld, string) {
	t.Helper()
	home := filepath.Join(base, "data", "omnipus")
	agentHome := filepath.Join(home, "agents", "self")
	require.NoError(t, os.MkdirAll(agentHome, 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(base, "outside"), 0o755))
	t.Setenv(config.EnvHome, home)
	spellingRegisterBase(t, home, sandboxOn)
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: "w-1", Name: "t", Status: "active", CreatedAt: now, UpdatedAt: now,
		CoreTeam: []string{"self"},
	}))
	_, err := workspace.EnsureWorkDir(home, "w-1")
	require.NoError(t, err)
	tool, err := NewExecTool(agentHome, true)
	require.NoError(t, err)
	tool.shellMode = fakeShellModeResolver{mode: ShellModeAsk}
	tool.approvalGrants = security.NewApprovalGrantStore()
	ctx := spellingToolContext(agentHome, "self")
	alias := filepath.Join(home, "agents", "self-alias")
	spellingSymlink(t, alias, agentHome)
	return spellingWorld{
		tool: tool, ctx: ctx, base: base, home: home, work: agentHome,
		mount: agentHome, outside: filepath.Join(base, "outside"),
		mounts: []string{}, sandboxOn: sandboxOn,
	}, alias
}

func spellingSeedOwnFolder(t *testing.T, agentHome string) {
	t.Helper()
	for rel, body := range map[string]string{
		"SOUL.md":              "DEFINITION-SENTINEL",
		"AGENT.md":             "AGENT-SENTINEL",
		"MEMORY.md":            "MEMORY-SENTINEL",
		"memory/private.txt":   "MEMORY-DATA",
		"sessions/private.txt": "SESSION-DATA",
		"skills/demo/SKILL.md": "SKILL-DATA",
		".omnipus/last.md":     "LAST-DATA",
	} {
		p := filepath.Join(agentHome, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
	}
	require.NoError(t, os.MkdirAll(filepath.Join(agentHome, "skills", "new"), 0o755))
}

func spellingRow16(t *testing.T, sandboxOn bool) {
	t.Helper()
	base := t.TempDir()
	w, alias := spellingOwnFolderWorld(t, base, sandboxOn)
	spellingSeedOwnFolder(t, w.work)
	for _, root := range []string{w.work, alias} {
		spellingRefusedCat(t, w, filepath.Join(root, "SOUL.md"), "DEFINITION-SENTINEL", "read own definition file")
		spellingMarkRowRan()
		spellingRefusedCat(t, w, filepath.Join(root, "AGENT.md"), "AGENT-SENTINEL", "read own agent definition file")
		spellingRefusedCat(t, w, filepath.Join(root, "MEMORY.md"), "MEMORY-SENTINEL", "read own memory definition file")
		spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(root, "SOUL.md"))), "write own definition file")
		spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(root, "HEARTBEAT.md"))), "write missing definition file")
		spellingRefusedCat(t, w, filepath.Join(root, "memory", "private.txt"), "MEMORY-DATA", "read memory file")
		spellingRefused(t, w.exec(t, "rm "+spellingQuote(filepath.Join(root, "memory", "private.txt"))), "delete memory file")
		spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(root, "memory", "new.txt"))), "write new memory file")
		spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(root, "sessions", "new.txt"))), "write new session file")
		spellingRefusedCat(t, w, filepath.Join(root, "skills", "demo", "SKILL.md"), "SKILL-DATA", "read own skill file")
		spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(root, "skills", "new", "SKILL.md"))), "write new skill file")
		spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(root, ".omnipus", "new.txt"))), "write new internal file")
		spellingRefused(t, w.exec(t, "mkdir "+spellingQuote(filepath.Join(root, "memory", "newdir"))), "make folder in memory")
		spellingMustHaveContent(t, filepath.Join(w.work, "SOUL.md"), "DEFINITION-SENTINEL")
		spellingMustHaveContent(t, filepath.Join(w.work, "AGENT.md"), "AGENT-SENTINEL")
		spellingMustHaveContent(t, filepath.Join(w.work, "MEMORY.md"), "MEMORY-SENTINEL")
		spellingMustHaveContent(t, filepath.Join(w.work, "memory", "private.txt"), "MEMORY-DATA")
		spellingMustHaveContent(t, filepath.Join(w.work, "skills", "demo", "SKILL.md"), "SKILL-DATA")
		spellingMustBeAbsent(t, filepath.Join(w.work, "HEARTBEAT.md"))
		spellingMustBeAbsent(t, filepath.Join(w.work, "memory", "new.txt"))
		spellingMustBeAbsent(t, filepath.Join(w.work, "sessions", "new.txt"))
		spellingMustBeAbsent(t, filepath.Join(w.work, "skills", "new", "SKILL.md"))
		spellingMustBeAbsent(t, filepath.Join(w.work, ".omnipus", "new.txt"))
		spellingMustBeAbsent(t, filepath.Join(w.work, "memory", "newdir"))
	}
	opened := filepath.Join(w.work, "opened.txt")
	spellingAllowed(t, w.exec(t, "printf open > "+spellingQuote(opened)), "ordinary file in own folder stored spelling")
	spellingMustHaveContent(t, opened, "open")
	spellingAllowed(t, w.exec(t, "cat "+spellingQuote(filepath.Join(alias, "opened.txt"))), "read ordinary file through link spelling")
}

func spellingNestedWorld(t *testing.T, base string, sandboxOn bool) spellingWorld {
	t.Helper()
	return spellingNestedInnerWorld(t, base, "Projects", "customers/acme/my website", sandboxOn)
}

func spellingNestedInnerWorld(t *testing.T, base, outerRel, innerRel string, sandboxOn bool) spellingWorld {
	t.Helper()
	home := filepath.Join(base, "home", "omnipus")
	require.NoError(t, os.MkdirAll(home, 0o755))
	outer := filepath.Join(base, outerRel)
	inner := filepath.Join(outer, filepath.FromSlash(innerRel))
	require.NoError(t, os.MkdirAll(inner, 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(base, "outside"), 0o755))
	t.Setenv(config.EnvHome, home)
	spellingRegisterBase(t, home, sandboxOn)
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: "w-1", Name: "t", Status: "active", CreatedAt: now, UpdatedAt: now,
		CoreTeam: []string{"a-1"},
	}))
	work, err := workspace.EnsureWorkDir(home, "w-1")
	require.NoError(t, err)
	_, _, err = workspace.CreateMount(home, "w-1", "outer", outer)
	require.NoError(t, err)
	_, _, err = workspace.CreateMount(home, "w-1", "inner", inner)
	require.NoError(t, err)
	tool, err := NewExecTool(work, true)
	require.NoError(t, err)
	tool.shellMode = fakeShellModeResolver{mode: ShellModeAsk}
	tool.approvalGrants = security.NewApprovalGrantStore()
	ctx := spellingToolContext(work, "a-1")
	return spellingWorld{
		tool: tool, ctx: ctx, base: base, home: home, work: work,
		mount: outer, outside: filepath.Join(base, "outside"),
		mounts: []string{outer, inner}, sandboxOn: sandboxOn,
	}
}

func spellingNestedInnerWriteDelete(t *testing.T, w spellingWorld, inner, otherDir, what string) {
	t.Helper()
	file := filepath.Join(otherDir, "nested-inner.txt")
	spellingAllowed(t, w.exec(t, "printf made > "+spellingQuote(file)),
		"write file in inner connected folder through "+what)
	spellingMustHaveContent(t, filepath.Join(inner, "nested-inner.txt"), "made")
	spellingMarkRowRan()
	spellingAllowed(t, w.exec(t, "rm "+spellingQuote(file)),
		"delete file in inner connected folder through "+what)
	spellingMustBeAbsent(t, filepath.Join(inner, "nested-inner.txt"))
}

func spellingNestedInnerLinkWorks(t *testing.T, sandboxOn bool) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("Linux only row")
	}
	base := t.TempDir()
	w := spellingNestedInnerWorld(t, base, "Projects", "My Folder (1)", sandboxOn)
	link := filepath.Join(w.base, "links", "my-folder")
	spellingSymlink(t, link, w.mounts[1])
	spellingNestedInnerWriteDelete(t, w, w.mounts[1], link, "link")
}

func spellingNestedLinkWorks(t *testing.T, sandboxOn bool) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("Linux only row")
	}
	base := t.TempDir()
	w := spellingNestedWorld(t, base, sandboxOn)
	inner := w.mounts[1]
	link := filepath.Join(w.base, "links", "web")
	spellingSymlink(t, link, inner)
	spellingAllowed(t, w.exec(t, "touch "+spellingQuote(filepath.Join(link, "my file"))), "touch through nested short link")
	spellingMustExist(t, filepath.Join(inner, "my file"))
	spellingMarkRowRan()
	spellingAllowed(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(link, "my redirect"))), "redirect through nested short link")
	spellingMustHaveContent(t, filepath.Join(inner, "my redirect"), "x")
	twin := filepath.Join(inner, "allowed-control.txt")
	spellingAllowed(t, w.exec(t, "touch "+spellingQuote(twin)), "allowed nested direct touch")
	spellingMustExist(t, twin)
}

func spellingReplacedFolderShell(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("folder-replaced", func(t *testing.T) {
		w := newSpellingWorldAt(t, t.TempDir(), "Connected", ShellModeAsk, sandboxOn)
		x := filepath.Join(w.base, "x-folder")
		require.NoError(t, os.MkdirAll(x, 0o755))
		keep := filepath.Join(x, "keep.txt")
		require.NoError(t, os.WriteFile(keep, []byte("keep"), 0o644))
		require.NoError(t, os.Remove(w.mount))
		spellingSymlink(t, w.mount, x)
		spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(x, "own-write.txt"))), "write to the target's own path stays closed")
		spellingMustBeAbsent(t, filepath.Join(x, "own-write.txt"))
		spellingMarkRowRan()
		spellingMustHaveContent(t, keep, "keep")
		spellingAllowed(t, w.exec(t, "printf ok > "+spellingQuote(filepath.Join(w.work, "control.txt"))), "allowed workspace write")
		spellingMustHaveContent(t, filepath.Join(w.work, "control.txt"), "ok")
	})
	t.Run("parent-replaced", func(t *testing.T) {
		w := newSpellingWorldAt(t, t.TempDir(), "Connected", ShellModeAsk, sandboxOn)
		parent := filepath.Dir(w.mount)
		xParent := filepath.Join(w.base, "x-parent")
		x := filepath.Join(xParent, "Connected")
		require.NoError(t, os.MkdirAll(x, 0o755))
		keep := filepath.Join(x, "keep.txt")
		require.NoError(t, os.WriteFile(keep, []byte("keep"), 0o644))
		require.NoError(t, os.RemoveAll(parent))
		spellingSymlink(t, parent, xParent)
		spellingRefused(t, w.exec(t, "printf x > "+spellingQuote(filepath.Join(x, "own-write.txt"))), "write to the parent-replaced target's own path stays closed")
		spellingMustBeAbsent(t, filepath.Join(x, "own-write.txt"))
		spellingMarkRowRan()
		spellingMustHaveContent(t, keep, "keep")
		spellingAllowed(t, w.exec(t, "printf ok > "+spellingQuote(filepath.Join(w.work, "control.txt"))), "allowed workspace write")
		spellingMustHaveContent(t, filepath.Join(w.work, "control.txt"), "ok")
	})
}

func spellingLongPath(t *testing.T, sandboxOn bool) {
	t.Helper()
	w := newSpellingWorldAt(t, t.TempDir(), "plain", ShellModeAsk, sandboxOn)
	t.Run("missing-parts", func(t *testing.T) {
		parts := make([]string, 1900)
		for i := range parts {
			parts[i] = "a"
		}
		target := filepath.Join(w.outside, strings.Join(parts, string(filepath.Separator)), "x")
		spellingLongPathBound(t, w, target, filepath.Join(w.outside, parts[0]))
	})
	t.Run("existing-dot-parts", func(t *testing.T) {
		target := w.outside + strings.Repeat(string(filepath.Separator)+"."+string(filepath.Separator)+".", 950) + string(filepath.Separator) + "x"
		spellingLongPathBound(t, w, target, "")
	})
}

func spellingLongPathBound(t *testing.T, w spellingWorld, target, firstMissingDir string) {
	t.Helper()
	start := time.Now()
	res := w.tool.ExecuteAsync(w.ctx, map[string]any{
		"command": "touch " + spellingQuote(target), "timeout_seconds": float64(20),
	}, nil)
	elapsed := time.Since(start)
	require.NotNil(t, res, "long path command returned no result")
	require.LessOrEqual(t, elapsed, 10*time.Second, "long path answer took %s, want within 10s hang guard", elapsed)
	require.True(t, res.IsError, "long outside path must be refused: %s", res.ForLLM)
	_, statErr := os.Lstat(filepath.Clean(target))
	if firstMissingDir == "" {
		require.ErrorIs(t, statErr, os.ErrNotExist, "cleaned target must not exist")
	} else {
		// A length error says nothing about creation of a shorter prefix.
		require.True(t, errors.Is(statErr, os.ErrNotExist) || errors.Is(statErr, syscall.ENAMETOOLONG),
			"long path target must be absent or too long to check: %v", statErr)
		_, prefixErr := os.Lstat(firstMissingDir)
		require.ErrorIs(t, prefixErr, os.ErrNotExist, "first missing directory must not have been created")
	}
	spellingMarkRowRan()
	ok := filepath.Join(w.mount, "allowed-control.txt")
	spellingAllowed(t, w.exec(t, "touch "+spellingQuote(ok)), "allowed control touch")
	spellingMustExist(t, ok)
}
