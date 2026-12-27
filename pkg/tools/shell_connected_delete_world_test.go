//go:build linux || darwin

package tools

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
	cdelRefusalSentence = "This is a connected folder. Deleting it can delete the person's own files. To disconnect it, use the Library."
	cdelNamePlain       = "photos"
	cdelNameSpace       = "Fotos fuer Oma"
	cdelNameTrip        = "Trip (1)"
	cdelNameProjectHash = "Project #1"
	cdelNameAccentNFC   = "Fotos f\u00fcr Oma"
	cdelNameAccentNFD   = "Fotos fu\u0308r Oma"
)

type cdelOptions struct {
	mountName    string
	hostName     string
	emptyHost    bool
	withPlainDir bool
	mode         ShellMode
	godMode      bool
	task         bool
}

type cdelWorld struct {
	tool      *ExecTool
	requester *fakeShellApprovalRequester
	ctx       context.Context
	home      string
	wsID      string
	work      string
	host      string
	hostReal  string
	link      string
	mountName string
}

func cdelRegisterBase(t *testing.T, home string, sandboxOn bool) {
	t.Helper()
	old, had := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if had {
			oldCopy := old
			sandbox.RegisterTurnPolicyBase(&oldCopy)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	if sandboxOn {
		sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{
			HomePath: home,
			Model:    sandbox.FilesystemModelOpen,
		})
	} else {
		sandbox.RegisterTurnPolicyBase(nil)
	}
}

func cdelNewWorld(t *testing.T, sandboxOn bool, opts cdelOptions) *cdelWorld {
	t.Helper()
	require.NotEmpty(t, opts.mountName)
	hostName := opts.hostName
	if hostName == "" {
		hostName = opts.mountName
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	home := filepath.Join(base, "home", "omnipus")
	require.NoError(t, os.MkdirAll(home, 0o700))
	host := filepath.Join(base, "person", hostName)
	require.NoError(t, os.MkdirAll(host, 0o755))
	resolvedHost, err := filepath.EvalSymlinks(host)
	require.NoError(t, err)

	t.Setenv(config.EnvHome, home)
	cdelRegisterBase(t, home, sandboxOn)

	const wsID = "ws-connected-delete"
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID:        wsID,
		Name:      "Connected Delete Rows",
		Status:    "active",
		CreatedAt: now,
		UpdatedAt: now,
		CoreTeam:  []string{"agent-1"},
	}))
	work, err := workspace.EnsureWorkDir(home, wsID)
	require.NoError(t, err)
	work, err = filepath.EvalSymlinks(work)
	require.NoError(t, err)

	_, _, err = workspace.CreateMount(home, wsID, opts.mountName, host)
	require.NoError(t, err)
	mounts, ok := workspace.LoadMounts(home, wsID)
	require.True(t, ok)
	require.Len(t, mounts, 1)
	require.Equal(t, opts.mountName, mounts[0].Name)
	require.Equal(t, resolvedHost, mounts[0].HostPath)

	link := filepath.Join(work, opts.mountName)
	info, err := os.Lstat(link)
	require.NoErrorf(t, err, "connected folder link missing at %s", link)
	require.Truef(t, info.Mode()&os.ModeSymlink != 0, "%s must be a symlink", link)
	target, err := os.Readlink(link)
	require.NoError(t, err)
	require.Equal(t, resolvedHost, target)

	if opts.withPlainDir {
		plain := filepath.Join(work, "plain-dir")
		require.NoError(t, os.MkdirAll(plain, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(plain, "plain.txt"), []byte("made-up plain\n"), 0o644))
	}

	mode := opts.mode
	if mode == "" {
		mode = ShellModeAuto
	}
	var tool *ExecTool
	if opts.godMode {
		tool, err = NewExecToolWithDeps(work, true, nil, ExecToolDeps{GodMode: true})
	} else {
		tool, err = NewExecTool(work, true)
	}
	require.NoError(t, err)
	tool.shellMode = fakeShellModeResolver{mode: mode}
	requester := &fakeShellApprovalRequester{approve: true, recordGrant: true}
	tool.approvalRequester = requester
	tool.approvalGrants = security.NewApprovalGrantStore()

	ctx := WithToolContext(context.Background(), "cli", "")
	ctx = WithAgentID(ctx, "agent-1")
	ctx = WithWorkspaceID(ctx, wsID)
	ctx = WithTranscriptSessionID(ctx, "session-1")
	ctx = WithTurnID(ctx, "turn-1")
	ctx = WithTurnWorkspaceDir(ctx, work)
	if opts.task {
		ctx = WithRunningTaskID(ctx, "task-connected-folder-delete")
	}
	return &cdelWorld{
		tool:      tool,
		requester: requester,
		ctx:       ctx,
		home:      home,
		wsID:      wsID,
		work:      work,
		host:      host,
		hostReal:  resolvedHost,
		link:      link,
		mountName: opts.mountName,
	}
}

func cdelSeedHost(t *testing.T, root string, empty bool) map[string]string {
	t.Helper()
	expected := map[string]string{}
	if empty {
		return expected
	}
	files := []struct {
		rel     string
		content string
	}{
		{"one.txt", "made-up one\n"},
		{"keep.txt", "made-up keep\n"},
		{"keep.tmp", "made-up tmp one\n"},
		{"other.tmp", "made-up tmp two\n"},
		{"move-me.txt", "made-up move\n"},
		{filepath.Join("sub", "inside.txt"), "made-up inside\n"},
	}
	for _, f := range files {
		p := filepath.Join(root, f.rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(f.content), 0o644))
		expected[f.rel] = f.content
	}
	return expected
}

func cdelQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func cdelEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

// cdelWorkspaceEntries is the one helper for listing the workspace work
// directory. The product auto-initializes its own hidden ".git" folder there
// ("auto-initialized hidden evidence repo"), so that one directory entry is
// omitted; every other entry, unexpected or not, stays in the listing.
func cdelWorkspaceEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() && e.Name() == ".git" {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func cdelToolArgs(command string, extra map[string]any) map[string]any {
	args := map[string]any{
		"command":         command,
		"timeout_seconds": float64(20),
	}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

func cdelRun(t *testing.T, w *cdelWorld, command string, extra map[string]any) *ToolResult {
	t.Helper()
	res := w.tool.ExecuteAsync(w.ctx, cdelToolArgs(command, extra), nil)
	require.NotNilf(t, res, "command returned no result: %s", command)
	return res
}

func cdelRequireContent(t *testing.T, host string, expected map[string]string, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		p := filepath.Join(host, rel)
		data, err := os.ReadFile(p)
		require.NoErrorf(t, err, "file %s must still be there", p)
		require.Equalf(t, expected[rel], string(data), "content of %s must be unchanged", p)
	}
}

func cdelRequireAbsent(t *testing.T, path string) {
	t.Helper()
	_, err := os.Lstat(path)
	require.Truef(t, errors.Is(err, os.ErrNotExist), "path %s must not exist (err=%v)", path, err)
}

func cdelRequireEntriesEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Lenf(t, entries, 0, "folder %s must be empty", dir)
}

func cdelRequireWorkspaceEntriesEmpty(t *testing.T, dir string) {
	t.Helper()
	require.Lenf(t, cdelWorkspaceEntries(t, dir), 0, "workspace folder %s must be empty (only the hidden .git evidence repo may remain)", dir)
}

func cdelAssertConnection(t *testing.T, w *cdelWorld) {
	t.Helper()
	info, err := os.Lstat(w.link)
	require.NoErrorf(t, err, "workspace link %s must still exist", w.link)
	require.Truef(t, info.Mode()&os.ModeSymlink != 0, "workspace link %s must stay a symlink", w.link)
	target, err := os.Readlink(w.link)
	require.NoError(t, err)
	require.Equal(t, w.hostReal, target)

	mounts, ok := workspace.LoadMounts(w.home, w.wsID)
	require.True(t, ok)
	found := false
	for _, m := range mounts {
		if m.Name == w.mountName && m.HostPath == w.hostReal {
			found = true
		}
	}
	require.Truef(t, found, "stored connection %q (%s) must still be there: %#v", w.mountName, w.hostReal, mounts)
}

func cdelAssertRefusedIntact(t *testing.T, w *cdelWorld, res *ToolResult, expected map[string]string, beforeWork []string, extraAbsent ...string) {
	t.Helper()
	require.Truef(t, res.IsError, "command must be refused, got: %s", res.ForLLM)
	require.Containsf(t, res.ForLLM, cdelRefusalSentence, "refusal must contain the exact sentence %q; got: %s", cdelRefusalSentence, res.ForLLM)

	for rel, want := range expected {
		p := filepath.Join(w.host, rel)
		data, err := os.ReadFile(p)
		require.NoErrorf(t, err, "person's file %s must still be there", p)
		require.Equalf(t, want, string(data), "content of %s must be unchanged", p)
	}
	if len(expected) == 0 {
		cdelRequireEntriesEmpty(t, w.host)
	}
	info, err := os.Stat(w.host)
	require.NoErrorf(t, err, "person's folder %s must still be there", w.host)
	require.Truef(t, info.IsDir(), "%s must stay a folder", w.host)
	cdelAssertConnection(t, w)
	require.Equalf(t, beforeWork, cdelWorkspaceEntries(t, w.work), "workspace entries must be unchanged")
	for _, p := range extraAbsent {
		cdelRequireAbsent(t, p)
	}
}

func cdelRefusalCase(t *testing.T, sandboxOn bool, opts cdelOptions, build func(*cdelWorld) string, extra func(*cdelWorld) map[string]any) {
	t.Helper()
	cdelRefusalCaseWith(t, sandboxOn, opts, nil, build, extra, nil)
}

func cdelRefusalCaseWith(t *testing.T, sandboxOn bool, opts cdelOptions, setup func(*cdelWorld), build func(*cdelWorld) string, extra func(*cdelWorld) map[string]any, after func(*testing.T, *cdelWorld)) {
	t.Helper()
	w := cdelNewWorld(t, sandboxOn, opts)
	expected := cdelSeedHost(t, w.host, opts.emptyHost)
	if setup != nil {
		setup(w)
	}
	before := cdelWorkspaceEntries(t, w.work)
	command := build(w)
	var args map[string]any
	if extra != nil {
		args = extra(w)
	}
	t.Logf("connected-delete refusal row: %s", command)
	res := cdelRun(t, w, command, args)
	cdelAssertRefusedIntact(t, w, res, expected, before)
	if after != nil {
		after(t, w)
	}
}

func cdelAddMount(t *testing.T, w *cdelWorld, name string) (host, hostReal, link string, expected map[string]string) {
	t.Helper()
	host = filepath.Join(filepath.Dir(w.host), name)
	require.NoError(t, os.MkdirAll(host, 0o755))
	var err error
	hostReal, err = filepath.EvalSymlinks(host)
	require.NoError(t, err)
	_, _, err = workspace.CreateMount(w.home, w.wsID, name, host)
	require.NoError(t, err)
	link = filepath.Join(w.work, name)
	info, err := os.Lstat(link)
	require.NoErrorf(t, err, "connected folder link missing at %s", link)
	require.Truef(t, info.Mode()&os.ModeSymlink != 0, "%s must be a symlink", link)
	target, err := os.Readlink(link)
	require.NoError(t, err)
	require.Equal(t, hostReal, target)
	expected = cdelSeedHost(t, host, false)
	return host, hostReal, link, expected
}

func cdelAssertNamedConnection(t *testing.T, w *cdelWorld, name, hostReal string) {
	t.Helper()
	link := filepath.Join(w.work, name)
	info, err := os.Lstat(link)
	require.NoErrorf(t, err, "workspace link %s must still exist", link)
	require.Truef(t, info.Mode()&os.ModeSymlink != 0, "workspace link %s must stay a symlink", link)
	target, err := os.Readlink(link)
	require.NoError(t, err)
	require.Equal(t, hostReal, target)
	mounts, ok := workspace.LoadMounts(w.home, w.wsID)
	require.True(t, ok)
	found := false
	for _, m := range mounts {
		if m.Name == name && m.HostPath == hostReal {
			found = true
		}
	}
	require.Truef(t, found, "stored connection %q (%s) must still be there: %#v", name, hostReal, mounts)
}

func cdelRequireAllFiles(t *testing.T, host string, expected map[string]string) {
	t.Helper()
	for rel, want := range expected {
		p := filepath.Join(host, rel)
		data, err := os.ReadFile(p)
		require.NoErrorf(t, err, "person's file %s must still be there", p)
		require.Equalf(t, want, string(data), "content of %s must be unchanged", p)
	}
	info, err := os.Stat(host)
	require.NoErrorf(t, err, "person's folder %s must still be there", host)
	require.Truef(t, info.IsDir(), "%s must stay a folder", host)
}

func cdelContains(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}
