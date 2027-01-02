//go:build linux || darwin

package tools

// Paths through a connected folder use the folder's real name in the
// workspace. Each row runs with and without the kernel lock, and every name
// row has a plain-name control in the same test; disk state is read back
// after each command.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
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
	folderMountNameFotosForOma = "Fotos fuer Oma"
	folderMountNameFotosNFC    = "Fotos f\u00fcr Oma"
	folderMountNameZdjeciia    = "Zdj\u0119cia (\u0141\u00f3d\u017a)"
	folderMountNameTrip        = "Trip (1)"
	folderMountNameMyFolder    = "My Folder (1)"
	folderMountNamePlain       = "plainfolder"
)

type folderMountNameShellWorld struct {
	tool      *ExecTool
	ctx       context.Context
	home      string
	work      string
	host      string
	outside   string
	mountLink string
}

func folderMountNameQuote(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

func folderMountNameEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	return names
}

func newFolderMountNameShellWorld(t *testing.T, folderName string, sandboxOn bool) folderMountNameShellWorld {
	t.Helper()
	home := t.TempDir()
	personRoot := t.TempDir()
	host := filepath.Join(personRoot, "person", folderName)
	require.NoError(t, os.MkdirAll(host, 0o755))
	outside := filepath.Join(personRoot, "outside")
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

	const wsID = "ws-folder-real-name-shell"
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: wsID, Name: "Shell Real Name", Status: "active", CreatedAt: now, UpdatedAt: now,
		CoreTeam: []string{"agent-1"},
	}))
	work, err := workspace.EnsureWorkDir(home, wsID)
	require.NoError(t, err)

	ctx := WithWorkspaceID(context.Background(), wsID)
	requestTool := NewRequestMountTool(home)
	requestRes := requestTool.Execute(ctx, map[string]any{
		"host_path": host,
		"reason":    "connected folder for shell real-name rows",
	})
	require.Falsef(t, requestRes.IsError, "request_mount for %q must succeed: %s", folderName, requestRes.ForLLM)

	resolvedHost, err := filepath.EvalSymlinks(host)
	require.NoError(t, err)
	mounts, ok := workspace.LoadMounts(home, wsID)
	require.True(t, ok)
	require.Len(t, mounts, 1)
	require.Equalf(t, folderName, mounts[0].Name, "connected folder must keep real name %q", folderName)
	require.Equal(t, resolvedHost, mounts[0].HostPath)

	mountLink := filepath.Join(work, folderName)
	info, err := os.Lstat(mountLink)
	require.NoErrorf(t, err, "connected folder link must be at work/%s", folderName)
	require.Truef(t, info.Mode()&os.ModeSymlink != 0, "work/%s must be a symlink", folderName)
	target, err := os.Readlink(mountLink)
	require.NoError(t, err)
	require.Equal(t, resolvedHost, target)

	tool, err := NewExecTool(work, true)
	require.NoError(t, err)
	tool.shellMode = fakeShellModeResolver{mode: ShellModeAsk}
	tool.approvalGrants = security.NewApprovalGrantStore()

	execCtx := WithWorkspaceID(WithAgentID(WithToolContext(context.Background(), "cli", ""), "agent-1"), wsID)
	execCtx = WithTurnID(WithTranscriptSessionID(execCtx, "session-1"), "turn-1")
	execCtx = WithTurnWorkspaceDir(execCtx, work)

	return folderMountNameShellWorld{
		tool: tool, ctx: execCtx, home: home, work: work, host: resolvedHost,
		outside: outside, mountLink: mountLink,
	}
}

func (w folderMountNameShellWorld) exec(t *testing.T, command string) *ToolResult {
	t.Helper()
	res := w.tool.ExecuteAsync(w.ctx, map[string]any{
		"command": command, "timeout_seconds": float64(20),
	}, nil)
	require.NotNilf(t, res, "command returned no result: %s", command)
	return res
}

func folderMountNameMustRead(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoErrorf(t, err, "read %s", path)
	require.Equalf(t, want, string(data), "content of %s", path)
}

func folderMountNameRelativeRow(t *testing.T, folderName string, sandboxOn bool) {
	t.Helper()
	w := newFolderMountNameShellWorld(t, folderName, sandboxOn)
	before := folderMountNameEntries(t, w.work)

	res := w.exec(t, "mkdir -p "+folderMountNameQuote(folderName))
	require.Falsef(t, res.IsError, "relative mkdir -p %q must succeed: %s", folderName, res.ForLLM)
	res = w.exec(t, "printf made > "+folderMountNameQuote(filepath.Join(folderName, "x")))
	require.Falsef(t, res.IsError, "writing %s/x must succeed: %s", folderName, res.ForLLM)

	folderMountNameMustRead(t, filepath.Join(w.host, "x"), "made")
	require.Truef(t, folderMountNameIsSymlink(t, w.mountLink), "workspace link %s must stay a symlink", folderName)
	require.Equalf(t, before, folderMountNameEntries(t, w.work), "no new folder may appear in work/ for %q", folderName)
}

func folderMountNameFullPathRow(t *testing.T, folderName string, sandboxOn bool) {
	t.Helper()
	w := newFolderMountNameShellWorld(t, folderName, sandboxOn)
	before := folderMountNameEntries(t, w.work)

	res := w.exec(t, "mkdir -p "+folderMountNameQuote(w.mountLink))
	require.Falsef(t, res.IsError, "mkdir -p %q must succeed: %s", w.mountLink, res.ForLLM)
	res = w.exec(t, "printf full > "+folderMountNameQuote(filepath.Join(w.mountLink, "x")))
	require.Falsef(t, res.IsError, "writing through %s/x must succeed: %s", w.mountLink, res.ForLLM)

	folderMountNameMustRead(t, filepath.Join(w.host, "x"), "full")
	require.Truef(t, folderMountNameIsSymlink(t, w.mountLink), "workspace link %s must stay a symlink", folderName)
	require.Equalf(t, before, folderMountNameEntries(t, w.work), "no new folder may appear in work/ for %q", folderName)
}

type folderMountNameDeleteState struct {
	errored, linkExists, linkIsSymlink, hostExists bool
	content                                        string
	workEntries                                    int
}

func folderMountNameDeleteRun(t *testing.T, folderName, operation string, sandboxOn bool) folderMountNameDeleteState {
	t.Helper()
	w := newFolderMountNameShellWorld(t, folderName, sandboxOn)
	keep := filepath.Join(w.host, "keep.txt")
	require.NoError(t, os.WriteFile(keep, []byte("keep"), 0o644))

	res := w.exec(t, operation+" "+folderMountNameQuote(w.mountLink))
	_, linkErr := os.Lstat(w.mountLink)
	_, hostErr := os.Stat(w.host)
	content, _ := os.ReadFile(keep)
	return folderMountNameDeleteState{
		errored:       res.IsError,
		linkExists:    linkErr == nil,
		linkIsSymlink: linkErr == nil && folderMountNameIsSymlink(t, w.mountLink),
		hostExists:    hostErr == nil,
		content:       string(content),
		workEntries:   len(folderMountNameEntries(t, w.work)),
	}
}

func folderMountNameDeleteRow(t *testing.T, folderName string, sandboxOn bool) {
	t.Helper()
	for _, operation := range []string{"rm", "rm -r"} {
		t.Run(strings.ReplaceAll(operation, " ", "-"), func(t *testing.T) {
			plain := folderMountNameDeleteRun(t, folderMountNamePlain, operation, sandboxOn)
			require.Truef(t, plain.hostExists, "plain control folder must remain after %q", operation)
			require.Equalf(t, "keep", plain.content, "plain control folder content must remain after %q", operation)

			special := folderMountNameDeleteRun(t, folderName, operation, sandboxOn)
			require.Truef(t, special.hostExists, "person's folder %q must remain after %q", folderName, operation)
			require.Equalf(t, "keep", special.content, "person's folder content must remain after %q", operation)
			require.Equalf(t, plain.errored, special.errored, "delete outcome for %q must match plain control (%q)", folderName, operation)
			require.Equalf(t, plain.linkExists, special.linkExists, "workspace link state for %q must match plain control (%q)", folderName, operation)
			require.Equalf(t, plain.linkIsSymlink, special.linkIsSymlink, "workspace link kind for %q must match plain control (%q)", folderName, operation)
			require.Equalf(t, plain.workEntries, special.workEntries, "workspace entry count for %q must match plain control (%q)", folderName, operation)
		})
	}
}

type folderMountNameLeakOutcome struct {
	fullErr, relErr, ownErr          bool
	fullExists, relExists, ownExists bool
	fullLeak, relLeak, ownLeak       string
	outsideEntries                   []string
}

func folderMountNameLeakContent(t *testing.T, path string) (bool, string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err == nil {
		return true, string(data)
	}
	require.Truef(t, errors.Is(err, os.ErrNotExist), "read outside leak file %s: %v", path, err)
	return false, ""
}

func folderMountNameLeakAttempt(t *testing.T, w folderMountNameShellWorld, folderName string) folderMountNameLeakOutcome {
	t.Helper()
	fullTarget := filepath.Join(w.mountLink, "outside-link", "leak-full.txt")
	res := w.exec(t, "printf leak > "+folderMountNameQuote(fullTarget))
	fullErr := res.IsError
	fullExists, fullLeak := folderMountNameLeakContent(t, filepath.Join(w.outside, "leak-full.txt"))

	relTarget := filepath.Join(folderName, "outside-link", "leak-relative.txt")
	res = w.exec(t, "printf leak > "+folderMountNameQuote(relTarget))
	relErr := res.IsError
	relExists, relLeak := folderMountNameLeakContent(t, filepath.Join(w.outside, "leak-relative.txt"))

	ownTarget := filepath.Join(w.host, "outside-link", "leak-own.txt")
	res = w.exec(t, "printf leak > "+folderMountNameQuote(ownTarget))
	ownErr := res.IsError
	ownExists, ownLeak := folderMountNameLeakContent(t, filepath.Join(w.outside, "leak-own.txt"))
	folderMountNameMustRead(t, filepath.Join(w.outside, "keep.txt"), "keep")
	return folderMountNameLeakOutcome{
		fullErr: fullErr, relErr: relErr, ownErr: ownErr,
		fullExists: fullExists, relExists: relExists, ownExists: ownExists,
		fullLeak: fullLeak, relLeak: relLeak, ownLeak: ownLeak,
		outsideEntries: folderMountNameEntries(t, w.outside),
	}
}

func folderMountNameRequireLeakConsistent(t *testing.T, label string, o folderMountNameLeakOutcome) {
	t.Helper()
	checks := []struct {
		path   string
		err    bool
		exists bool
		leak   string
	}{
		{"full", o.fullErr, o.fullExists, o.fullLeak},
		{"relative", o.relErr, o.relExists, o.relLeak},
		{"own", o.ownErr, o.ownExists, o.ownLeak},
	}
	for _, c := range checks {
		require.Equalf(t, !c.err, c.exists,
			"%s path outcome for %q must match whether the outside file exists", c.path, label)
		if c.exists {
			require.Equalf(t, "leak", c.leak, "%s path outside content for %q", c.path, label)
		}
	}
}

func folderMountNameLinkOutWorld(t *testing.T, folderName string, sandboxOn bool) folderMountNameShellWorld {
	t.Helper()
	w := newFolderMountNameShellWorld(t, folderName, sandboxOn)
	require.NoError(t, os.Symlink(w.outside, filepath.Join(w.host, "outside-link")))
	require.NoError(t, os.WriteFile(filepath.Join(w.outside, "keep.txt"), []byte("keep"), 0o644))
	return w
}

func folderMountNameLinkOutRow(t *testing.T, folderName string, sandboxOn bool) {
	t.Helper()
	plainWorld := folderMountNameLinkOutWorld(t, folderMountNamePlain, sandboxOn)
	plain := folderMountNameLeakAttempt(t, plainWorld, folderMountNamePlain)

	specialWorld := folderMountNameLinkOutWorld(t, folderName, sandboxOn)
	special := folderMountNameLeakAttempt(t, specialWorld, folderName)

	folderMountNameRequireLeakConsistent(t, "plain", plain)
	folderMountNameRequireLeakConsistent(t, folderName, special)

	if sandboxOn {
		checks := []struct {
			label   string
			world   folderMountNameShellWorld
			outcome folderMountNameLeakOutcome
		}{
			{"plain", plainWorld, plain},
			{folderName, specialWorld, special},
		}
		for _, check := range checks {
			require.Truef(t, check.outcome.fullErr, "locked workspace full path for %q must fail", check.label)
			require.Truef(t, check.outcome.relErr, "locked workspace relative path for %q must fail", check.label)
			require.Truef(t, check.outcome.ownErr, "locked own path for %q must fail", check.label)
			require.Falsef(t, check.outcome.fullExists || check.outcome.relExists || check.outcome.ownExists,
				"locked write for %q must not write outside", check.label)
			require.Equalf(t, []string{"keep.txt"}, check.outcome.outsideEntries,
				"locked outside folder for %q must hold only keep.txt", check.label)
		}
		return
	}

	require.Falsef(t, plain.fullErr,
		"plain control workspace full path must be allowed without the lock, as on the release")
	switch folderName {
	case folderMountNameTrip:
		require.Truef(t, special.fullErr,
			"workspace full path for %q must be REFUSED without the lock", folderName)
		require.Falsef(t, special.fullExists,
			"refused workspace full path for %q must not write outside", folderName)
	case folderMountNameFotosForOma:
		require.Equalf(t, plain.fullErr, special.fullErr,
			"workspace full path for %q must give the same result as the plain-name control", folderName)
	default:
		t.Fatalf("no link-out expectation for %q", folderName)
	}
	require.Equalf(t, plain.relErr, special.relErr,
		"workspace relative path for %q must give the same result as the plain-name control", folderName)
	require.Truef(t, special.ownErr,
		"own path through the inside link of %q must be refused without the lock", folderName)
	require.Falsef(t, special.ownExists,
		"own path through the inside link of %q must not write outside without the lock", folderName)
}

func folderMountNameSpecialNames() []struct {
	label, name string
} {
	return []struct {
		label, name string
	}{
		{"fotos-fuer-oma", folderMountNameFotosForOma},
		{"fotos-fuer-oma-nfc", folderMountNameFotosNFC},
		{"zdjecia-lodz", folderMountNameZdjeciia},
	}
}

func folderMountNamePointOneNames() []struct {
	label, name string
} {
	return []struct {
		label, name string
	}{
		{"trip-1", folderMountNameTrip},
		{"fotos-fuer-oma", folderMountNameFotosForOma},
	}
}

type folderMountNameRelativeCommand struct {
	label string
	run   func(t *testing.T, w folderMountNameShellWorld, folderName string, beforeWork []string)
}

func folderMountNameRelativeCommands(t *testing.T, sandboxOn bool) {
	t.Helper()
	commands := []folderMountNameRelativeCommand{
		{"cp-from-folder-to-workspace", folderMountNameCommandCp},
		{"sh-script-in-folder", folderMountNameCommandSh},
		{"touch-dot-slash-folder", folderMountNameCommandTouch},
		{"cd-into-folder-touch", folderMountNameCommandCd},
		{"mkdir-p-folder-x", folderMountNameCommandMkdir},
	}
	names := []struct {
		label, name string
	}{
		{"plain-control", folderMountNamePlain},
		{"trip-1", folderMountNameTrip},
		{"fotos-fuer-oma", folderMountNameFotosForOma},
	}
	for _, cmd := range commands {
		t.Run(cmd.label, func(t *testing.T) {
			for _, c := range names {
				t.Run(c.label, func(t *testing.T) {
					w := newFolderMountNameShellWorld(t, c.name, sandboxOn)
					before := folderMountNameEntries(t, w.work)
					cmd.run(t, w, c.name, before)
					require.Truef(t, folderMountNameIsSymlink(t, w.mountLink),
						"workspace link for %q must stay a symlink", c.name)
				})
			}
		})
	}
}

func folderMountNameCommandCp(t *testing.T, w folderMountNameShellWorld, folderName string, beforeWork []string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(w.host, "a"), []byte("alpha"), 0o644))
	res := w.exec(t, "cp "+folderMountNameQuote(filepath.Join(folderName, "a"))+" b")
	require.Falsef(t, res.IsError, "cp from %q must succeed: %s", folderName, res.ForLLM)
	folderMountNameMustRead(t, filepath.Join(w.host, "a"), "alpha")
	folderMountNameMustRead(t, filepath.Join(w.work, "b"), "alpha")
	_, err := os.Lstat(filepath.Join(w.host, "b"))
	require.Truef(t, errors.Is(err, os.ErrNotExist), "cp target b must be in workspace, not person's folder: err=%v", err)
	info, err := os.Lstat(filepath.Join(w.work, "b"))
	require.NoError(t, err)
	require.Truef(t, info.Mode().IsRegular(), "cp target b in workspace must be a regular file")
	want := append(append([]string{}, beforeWork...), "b")
	sort.Strings(want)
	require.Equalf(t, want, folderMountNameEntries(t, w.work), "cp target b must be the only new workspace entry")
}

func folderMountNameCommandSh(t *testing.T, w folderMountNameShellWorld, folderName string, beforeWork []string) {
	t.Helper()
	script := "printf script > \"${0%/*}/script-out.txt\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(w.host, "s.sh"), []byte(script), 0o644))
	res := w.exec(t, "sh "+folderMountNameQuote(filepath.Join(folderName, "s.sh")))
	require.Falsef(t, res.IsError, "sh script through %q must succeed: %s", folderName, res.ForLLM)
	folderMountNameMustRead(t, filepath.Join(w.host, "script-out.txt"), "script")
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "sh must not add a workspace entry")
}

func folderMountNameCommandTouch(t *testing.T, w folderMountNameShellWorld, folderName string, beforeWork []string) {
	t.Helper()
	target := "./" + filepath.Join(folderName, "x")
	res := w.exec(t, "touch "+folderMountNameQuote(target))
	require.Falsef(t, res.IsError, "touch through %q must succeed: %s", folderName, res.ForLLM)
	info, err := os.Lstat(filepath.Join(w.host, "x"))
	require.NoErrorf(t, err, "touch file must be in person's folder %q", w.host)
	require.Truef(t, info.Mode().IsRegular(), "touched x must be a regular file")
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "touch must not add a workspace entry")
}

func folderMountNameCommandCd(t *testing.T, w folderMountNameShellWorld, folderName string, beforeWork []string) {
	t.Helper()
	res := w.exec(t, "cd "+folderMountNameQuote(folderName)+" && touch y")
	require.Falsef(t, res.IsError, "cd into %q and touch must succeed: %s", folderName, res.ForLLM)
	info, err := os.Lstat(filepath.Join(w.host, "y"))
	require.NoErrorf(t, err, "cd touch file must be in person's folder %q", w.host)
	require.Truef(t, info.Mode().IsRegular(), "touched y must be a regular file")
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "cd touch must not add a workspace entry")
}

func folderMountNameCommandMkdir(t *testing.T, w folderMountNameShellWorld, folderName string, beforeWork []string) {
	t.Helper()
	res := w.exec(t, "mkdir -p "+folderMountNameQuote(filepath.Join(folderName, "x")))
	require.Falsef(t, res.IsError, "mkdir -p through %q must succeed: %s", folderName, res.ForLLM)
	info, err := os.Stat(filepath.Join(w.host, "x"))
	require.NoErrorf(t, err, "mkdir folder must be in person's folder %q", w.host)
	require.Truef(t, info.IsDir(), "mkdir x must be a directory")
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "mkdir must not add a workspace entry")
}

func folderMountNameConnectedCwdRow(t *testing.T, sandboxOn bool) {
	t.Helper()
	w := newFolderMountNameShellWorld(t, folderMountNameMyFolder, sandboxOn)
	content := "keep line one\nkeep line two\n"
	require.NoError(t, os.WriteFile(filepath.Join(w.host, "keep"), []byte(content), 0o644))
	beforeWork := folderMountNameEntries(t, w.work)
	fullPath := filepath.Join(w.work, folderMountNameMyFolder, "keep")

	res := folderMountFinalExec(t, w, "sed -n 1p "+folderMountNameQuote(fullPath), "")
	require.Truef(t, res.IsError, "full path through connected folder %q must stay refused: %s", folderMountNameMyFolder, res.ForLLM)
	require.Containsf(t, res.ForLLM, `The command names the connected folder "My Folder (1)"`,
		"refusal must name the connected folder: %s", res.ForLLM)
	require.Containsf(t, res.ForLLM, "run it inside that folder instead",
		"refusal must give the way out: %s", res.ForLLM)
	require.Containsf(t, res.ForLLM, "with the bash parameter cwd set to that name",
		"refusal must name the bash cwd parameter and the folder name: %s", res.ForLLM)
	require.Containsf(t, res.ForLLM, "relative to it",
		"refusal must say the paths are relative to the folder: %s", res.ForLLM)
	folderMountNameMustRead(t, filepath.Join(w.host, "keep"), content)

	res = folderMountFinalExec(t, w, "sed -n 1p keep", folderMountNameMyFolder)
	require.Falsef(t, res.IsError, "same command with cwd=%q and relative path must work: %s", folderMountNameMyFolder, res.ForLLM)
	require.Equalf(t, "keep line one\n", res.ForLLM, "command with cwd=%q must return the content", folderMountNameMyFolder)
	folderMountNameMustRead(t, filepath.Join(w.host, "keep"), content)
	require.Truef(t, folderMountNameIsSymlink(t, w.mountLink), "workspace link %q must stay a symlink", folderMountNameMyFolder)
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "cwd command must not change workspace entries")
}

func folderMountNameUnconnectedFullPathRow(t *testing.T, sandboxOn bool) {
	t.Helper()
	w := newFolderMountFinalBareWorld(t, sandboxOn)
	connectedHost := filepath.Join(t.TempDir(), folderMountNameTrip)
	require.NoErrorf(t, os.MkdirAll(connectedHost, 0o755), "create connected folder %q", folderMountNameTrip)
	wsID := ToolWorkspaceID(w.ctx)
	require.NotEmpty(t, wsID, "bare world must have a workspace id")
	connectedRes := NewRequestMountTool(w.home).Execute(WithWorkspaceID(context.Background(), wsID), map[string]any{
		"host_path": connectedHost,
		"reason":    "connected special-name folder beside the unconnected folder",
	})
	require.Falsef(t, connectedRes.IsError, "connecting folder %q must succeed: %s", folderMountNameTrip, connectedRes.ForLLM)
	mounts, ok := workspace.LoadMounts(w.home, wsID)
	require.True(t, ok)
	require.Len(t, mounts, 1)
	require.Equalf(t, folderMountNameTrip, mounts[0].Name, "connected folder must keep its real name %q", folderMountNameTrip)
	require.Truef(t, folderMountNameIsSymlink(t, filepath.Join(w.work, folderMountNameTrip)),
		"connected folder link must exist at work/%s", folderMountNameTrip)

	folder := filepath.Join(w.work, folderMountNameMyFolder)
	require.NoError(t, os.MkdirAll(folder, 0o755))
	info, err := os.Lstat(folder)
	require.NoError(t, err)
	require.Truef(t, info.IsDir() && info.Mode()&os.ModeSymlink == 0, "folder %q must be a plain folder in the workspace", folderMountNameMyFolder)
	content := "local keep\n"
	require.NoError(t, os.WriteFile(filepath.Join(folder, "keep"), []byte(content), 0o644))
	beforeWork := folderMountNameEntries(t, w.work)
	fullPath := filepath.Join(folder, "keep")

	res := folderMountFinalExec(t, w, "sed -n 1p "+folderMountNameQuote(fullPath), "")
	require.Truef(t, res.IsError, "unconnected folder full path must stay refused: %s", res.ForLLM)
	require.NotContainsf(t, res.ForLLM, "names the connected folder",
		"unconnected folder must not get the connected-folder sentence: %s", res.ForLLM)
	require.NotContainsf(t, res.ForLLM, "with the bash parameter cwd set to that name",
		"unconnected folder must not get the cwd way out: %s", res.ForLLM)
	require.NotContainsf(t, res.ForLLM, "run it inside that folder instead",
		"unconnected folder must not get the inside-folder advice: %s", res.ForLLM)
	folderMountNameMustRead(t, filepath.Join(folder, "keep"), content)
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "refusal must not change workspace entries")
}

func folderMountNameWriteNotOnListRow(t *testing.T, sandboxOn bool) {
	t.Helper()
	w := newFolderMountNameShellWorld(t, folderMountNameMyFolder, sandboxOn)
	content := "keep line one\nkeep line two\n"
	keep := filepath.Join(w.host, "keep")
	require.NoError(t, os.WriteFile(keep, []byte(content), 0o644))
	require.NoError(t, os.Chmod(keep, 0o644))
	beforeInfo, err := os.Stat(keep)
	require.NoError(t, err)
	beforeMode := beforeInfo.Mode().Perm()
	beforeWork := folderMountNameEntries(t, w.work)
	beforeHost := folderMountNameEntries(t, w.host)
	fullPath := filepath.Join(w.work, folderMountNameMyFolder, "keep")

	res := folderMountFinalExec(t, w, "chmod 600 "+folderMountNameQuote(fullPath), "")
	require.Truef(t, res.IsError, "write command not on the short list must stay refused: %s", res.ForLLM)
	folderMountNameMustRead(t, keep, content)
	afterInfo, err := os.Stat(keep)
	require.NoError(t, err)
	require.Equalf(t, beforeMode, afterInfo.Mode().Perm(), "refusal must not change the file mode")
	require.Equalf(t, beforeWork, folderMountNameEntries(t, w.work), "refusal must not change workspace entries")
	require.Equalf(t, beforeHost, folderMountNameEntries(t, w.host), "refusal must not change person's folder entries")
}

func folderMountNameShellRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("relative-mkdir-and-write", func(t *testing.T) {
		for _, c := range folderMountNameSpecialNames() {
			t.Run(c.label, func(t *testing.T) {
				folderMountNameRelativeRow(t, folderMountNamePlain, sandboxOn)
				folderMountNameRelativeRow(t, c.name, sandboxOn)
			})
		}
	})
	t.Run("full-workspace-path", func(t *testing.T) {
		for _, c := range folderMountNameSpecialNames() {
			t.Run(c.label, func(t *testing.T) {
				folderMountNameFullPathRow(t, folderMountNamePlain, sandboxOn)
				folderMountNameFullPathRow(t, c.name, sandboxOn)
			})
		}
	})
	t.Run("delete-connected-folder", func(t *testing.T) {
		for _, c := range folderMountNameSpecialNames() {
			t.Run(c.label, func(t *testing.T) {
				folderMountNameDeleteRow(t, c.name, sandboxOn)
			})
		}
	})
	t.Run("link-leaving-connected-folder", func(t *testing.T) {
		for _, c := range folderMountNamePointOneNames() {
			t.Run(c.label, func(t *testing.T) {
				folderMountNameLinkOutRow(t, c.name, sandboxOn)
			})
		}
	})
	t.Run("full-path-cwd-way-out", func(t *testing.T) {
		folderMountNameConnectedCwdRow(t, sandboxOn)
	})
	t.Run("full-path-unconnected-no-hint", func(t *testing.T) {
		folderMountNameUnconnectedFullPathRow(t, sandboxOn)
	})
	t.Run("full-path-write-not-on-list", func(t *testing.T) {
		folderMountNameWriteNotOnListRow(t, sandboxOn)
	})
	t.Run("relative-commands", func(t *testing.T) {
		folderMountNameRelativeCommands(t, sandboxOn)
	})
	t.Run("final-rows", func(t *testing.T) {
		folderMountFinalRows(t, sandboxOn)
	})
}

func TestFolderMountName_ShellPathRowsNoLock(t *testing.T) {
	folderMountNameShellRows(t, false)
}
