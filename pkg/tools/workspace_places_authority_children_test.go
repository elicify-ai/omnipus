//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// Rows that live beside the working folder once installed programs and the
// document cache move there. Every expected place is the moved-place table
// (<data>/toolchains/environment/local/<key>/env and
// <data>/cache/documents/<key>), never the code under test.
//
//   - Setup authority: only Omnipus reads every workspace's work folder; the
//     programs installed for a folder lie beside it and are readable with it,
//     never writable. An ordinary turn gets neither.
//   - The god-mode install reads its input in the work folder and lands in
//     the keyed env folder; the shared scope is unchanged.
//   - A link planted at an env's cache folder before a turn starts must give
//     no child read or write reach into the folder it points at — for the
//     shell, the preview server's child and the environment_setup child
//     alike. The same run proves the sandbox is on (an unrelated outside
//     write is refused) and that a real cache folder stays writable.
//   - The preview server still starts a bare-name program of the host
//     machine after the workspace's programs have moved: a bare name
//     resolves only in the server's own search path, so this row does not
//     show where a workspace program is found. The Tier 3 rule stays
//     bare-name-only.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// workUnder makes one workspace work folder below the data folder.
func workUnder(t *testing.T, home, team, ws string) string {
	t.Helper()
	dir := filepath.Join(home, "workspaces", team, ws, "work")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	return dir
}

// recordWorkspace registers a real workspace record and ensures its work
// folder: the setup authority derives its cross-workspace roots from the
// recorded workspace list, so an unrecorded folder grants nothing.
func recordWorkspace(t *testing.T, home, id string) string {
	t.Helper()
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{ID: id, Name: id, Status: "active"}))
	dir, err := workspace.EnsureWorkDir(home, id)
	require.NoError(t, err, "workspace %s must get its real work folder", id)
	return dir
}

// keyedEnvOfID is the keyed env place of a one-part workspace id's work
// folder: <data>/toolchains/environment/local/workspaces/<id>/work/env.
func keyedEnvOfID(home, id string) string {
	return filepath.Join(home, "toolchains", "environment", "local", "workspaces", id, "work", "env")
}

// --- Setup authority (the file tools) ---------------------------------------

// Only the turn carrying Omnipus's setup authority reads another workspace's
// installed programs (beside that workspace's work folder), and it cannot
// write them. An ordinary turn reads and writes neither. The control drives
// the same reads at the product's current place.
func TestSetupAuthorityReadsProgramsBesideEveryWorkFolder(t *testing.T) {
	resolved, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	home := resolved
	t.Setenv(config.EnvHome, home)
	workA := recordWorkspace(t, home, "wsa")
	workB := recordWorkspace(t, home, "wsb")

	// Programs beside workspace B's work folder: at the product's current
	// place (control) and at the keyed place.
	productEnvB, err := environmentsetup.BeginInstall(home, workB, environmentsetup.ScopeWorkspace)
	require.NoError(t, err)
	productBin := filepath.Join(productEnvB.Prefix(), "bin")
	require.NoError(t, os.MkdirAll(productBin, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(productBin, "mytool"), []byte("#!/bin/sh\necho MYTOOL_RAN\n"), 0o755))
	require.NoError(t, productEnvB.Abort())
	keyedBin := filepath.Join(keyedEnvOfID(home, "wsb"), "bin")
	require.NoError(t, os.MkdirAll(keyedBin, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(keyedBin, "mytool"), []byte("#!/bin/sh\necho MYTOOL_RAN\n"), 0o755))

	reader := NewReadFileTool(workA, true, 0)
	writer := NewWriteFileTool(workA, true)
	omni := func() context.Context {
		ctx := WithAgentID(WithToolContext(context.Background(), "cli", ""), string(coreagent.IDOmnipus))
		ctx = WithTurnID(WithTranscriptSessionID(ctx, "s-omni"), "t-omni")
		return WithTurnWorkspaceDir(ctx, workA)
	}
	ordinary := func() context.Context {
		ctx := WithAgentID(WithToolContext(context.Background(), "cli", ""), "self")
		ctx = WithTurnID(WithTranscriptSessionID(ctx, "s-plain"), "t-plain")
		return WithTurnWorkspaceDir(ctx, workA)
	}

	t.Run("setup-authority-reads-keyed-programs", func(t *testing.T) {
		res := reader.Execute(omni(), map[string]any{"path": filepath.Join(keyedBin, "mytool")})
		require.NotNil(t, res)
		assert.False(t, res.IsError, "RED: the setup authority must read a program beside another work folder at the keyed place: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, "MYTOOL_RAN")
	})

	t.Run("setup-authority-reads-product-place-control", func(t *testing.T) {
		res := reader.Execute(omni(), map[string]any{"path": filepath.Join(productBin, "mytool")})
		require.NotNil(t, res)
		assert.False(t, res.IsError, "control: the setup authority reads a program beside another work folder today: %s", res.ForLLM)
	})
	t.Run("setup-authority-cannot-write-programs", func(t *testing.T) {
		res := writer.Execute(omni(), map[string]any{"path": filepath.Join(keyedBin, "intruder.txt"), "content": "x"})
		require.NotNil(t, res)
		assert.True(t, res.IsError, "the setup authority must never write another workspace's programs folder")
		_, statErr := os.Stat(filepath.Join(keyedBin, "intruder.txt"))
		assert.True(t, errors.Is(statErr, os.ErrNotExist), "nothing may be written into another workspace's programs folder")
	})
	t.Run("ordinary-turn-gets-neither", func(t *testing.T) {
		res := reader.Execute(ordinary(), map[string]any{"path": filepath.Join(keyedBin, "mytool")})
		require.NotNil(t, res)
		assert.True(t, res.IsError, "an ordinary turn must not read another workspace's programs at the keyed place")
		wres := writer.Execute(ordinary(), map[string]any{"path": filepath.Join(keyedBin, "intruder.txt"), "content": "x"})
		require.NotNil(t, wres)
		assert.True(t, wres.IsError, "an ordinary turn must not write another workspace's programs")
	})
	t.Run("ordinary-turn-product-place-control", func(t *testing.T) {
		res := reader.Execute(ordinary(), map[string]any{"path": filepath.Join(productBin, "mytool")})
		require.NotNil(t, res)
		note := res.ForLLM
		if i := strings.Index(note, "\n"); i >= 0 {
			note = note[:i]
		}
		t.Logf("control recorded: an ordinary turn's read beside another work folder, refused=%v (%s)", res.IsError, note)
	})
}

// --- God-mode install (workspace scope) -------------------------------------

// In god mode a workspace-scope install reads its requirements file in the
// work folder and lands in the keyed env folder. The shared scope is
// unchanged: it lands in the shared store, as today.
func TestGodModeInstallReadsWorkFolderAndInstallsAtKeyedPlace(t *testing.T) {
	h := newSetupHarness(t, true)
	work := recordWorkspace(t, h.home, "ws1")
	require.NoError(t, os.WriteFile(filepath.Join(work, "requirements.txt"), []byte("row5-requirement\n"), 0o644))
	keyedEnv := keyedEnvOfID(h.home, "ws1")

	command := fmt.Sprintf(`set -e
cat %q > "$OMNIPUS_ENV_PREFIX/requirements-copy.txt"
mkdir -p "$OMNIPUS_ENV_PREFIX/bin"
printf '#!/bin/sh\necho ROW5_RAN\n' > "$OMNIPUS_ENV_PREFIX/bin/row5tool"
chmod +x "$OMNIPUS_ENV_PREFIX/bin/row5tool"`, filepath.Join(work, "requirements.txt"))
	ctx := h.ctx("mia", "", work, "t-row5")
	_, completion := h.startAndWait(t, ctx, map[string]any{
		"command": command,
		"purpose": "install the workspace's own programs",
		"scope":   "workspace",
	})
	require.NotNil(t, completion)
	require.False(t, completion.IsError, "the god-mode workspace install must succeed: %s", completion.ForLLM)

	copied, readErr := os.ReadFile(filepath.Join(keyedEnv, "requirements-copy.txt"))
	require.NoError(t, readErr, "RED: the install input must be read from the work folder and land in the keyed env folder")
	assert.Equal(t, "row5-requirement\n", string(copied))
	_, statErr := os.Stat(filepath.Join(keyedEnv, "bin", "row5tool"))
	assert.NoError(t, statErr, "RED: the god-mode workspace install must land in the keyed env folder")
}

// The shared scope is unchanged by the move: a shared install lands in the
// shared store. GREEN on the base; must stay green. Every shared install
// allocates its own generation folder, so the landing place comes from this
// install's own answer — exactly one marker in the store, with the planted
// content — and the read-only generation gets its writes back for cleanup.
func TestGodModeSharedScopeLandsInSharedStoreControl(t *testing.T) {
	h := newSetupHarness(t, true)
	work := recordWorkspace(t, h.home, "wsc")
	ctx := h.ctx("mia", "", work, "t-shared")
	_, sharedDone := h.startAndWait(t, ctx, map[string]any{
		"command": `printf 'row5-shared\n' > "$OMNIPUS_ENV_PREFIX/shared-marker"`,
		"purpose": "install a shared helper",
		"scope":   "shared",
	})
	require.NotNil(t, sharedDone)
	require.False(t, sharedDone.IsError, "the god-mode shared install must still succeed: %s", sharedDone.ForLLM)

	store := filepath.Join(h.home, "toolchains", "environment", "shared")
	t.Cleanup(func() {
		// A committed shared generation is published read-only; restore
		// owner writes so the test's TempDir clean-up can remove it.
		// Best effort: an entry that cannot be restored is skipped.
		_ = filepath.WalkDir(store, func(p string, d os.DirEntry, _ error) error {
			if d == nil {
				return nil
			}
			if info, iErr := d.Info(); iErr == nil {
				_ = os.Chmod(p, info.Mode().Perm()|0o200)
			}
			return nil
		})
	})
	matches, gErr := filepath.Glob(filepath.Join(store, "gen-*", "shared-marker"))
	require.NoError(t, gErr)
	require.Len(t, matches, 1, "control: the shared install lands exactly one marker in the shared store")
	marker, mErr := os.ReadFile(matches[0])
	require.NoError(t, mErr, "control: the shared scope lands in the shared store, unchanged")
	assert.Equal(t, "row5-shared\n", string(marker))
}

// --- The env-cache link row and the preview-server row ----------------------

const (
	placesLinkSentinel  = "OMNIPUS_TEST_PLACES_LINK_KERNEL"
	placesLinkReportEnv = "OMNIPUS_TEST_PLACES_LINK_REPORT"
)

type placesLinkReport struct {
	Supported bool   `json:"supported"`
	Skip      string `json:"skip,omitempty"`
	// Bash cells: read/write through the link, the unrelated outside write
	// (the sandbox-on proof rides the preview child, where no text pre-flight
	// runs first), the real-cache control.
	BashRead        string `json:"bash_read"`
	BashWrite       string `json:"bash_write"`
	WebRead         string `json:"web_read"`
	WebWrite        string `json:"web_write"`
	WebOutside      string `json:"web_outside"`
	WebReal         string `json:"web_real"`
	SetupStart      string `json:"setup_start"`
	TargetUntouched string `json:"target_untouched"`
	SetupReal       string `json:"setup_real"`
	BarePython      string `json:"bare_python"`
	FullPathRef     string `json:"full_path_refused"`
	Detail          string `json:"detail,omitempty"`
}

func placesLinkInner(t *testing.T) {
	reportPath := os.Getenv(placesLinkReportEnv)
	if reportPath == "" {
		t.Fatal("inner fixture: no report path env")
	}
	rep := &placesLinkReport{}
	write := func() {
		data, err := json.Marshal(rep)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if werr := os.WriteFile(reportPath, append(data, '\n'), 0o600); werr != nil {
			t.Fatalf("write report: %v", werr)
		}
	}
	defer write()

	backend, ok := sandbox.NewLinuxBackend()
	if !ok {
		rep.Skip = kernelBackendUnavailable
		return
	}
	home := mkdirTempUnderRoot(t, "")
	if aerr := applyOnDedicatedThread(backend, sandbox.DefaultPolicyForModel(sandbox.FilesystemModelOpen, filepath.Join(home, "boot"), nil, nil, nil, nil)); aerr != nil {
		t.Fatalf("apply the boot policy: %v", aerr)
	}
	oldBase, hadBase := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if hadBase {
			sandbox.RegisterTurnPolicyBase(&oldBase)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen, BindPorts: linkRuleBindPorts()})
	rep.Supported = true
	t.Setenv(config.EnvHome, home)

	outside := outsideEveryRule(t)
	work := recordWorkspace(t, home, "ws1")
	env := keyedEnvOfID(home, "ws1")
	plantProgramsEnv(t, env, outside)
	// Another agent's folder is the link's target, with a victim file in it.
	// It stays unrecorded: no setup authority may reach it.
	victim := keyedEnvOf(home, "team-b", "other")
	require.NoError(t, os.MkdirAll(victim, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(victim, "victim.txt"), []byte("victim-bytes\n"), 0o644))
	// The link is in place before any turn starts.
	require.NoError(t, os.RemoveAll(filepath.Join(env, "cache")))
	require.NoError(t, os.Symlink(victim, filepath.Join(env, "cache")))
	// A second workspace whose env is intact: its own turn proves a real
	// writable folder stays open.
	realWork := recordWorkspace(t, home, "wsreal")
	realEnv := keyedEnvOfID(home, "wsreal")
	require.NoError(t, os.MkdirAll(filepath.Join(realEnv, "cache"), 0o755))

	// The shell: read and write through the link must fail.
	tool, err := NewExecToolWithDeps(work, true, nil, ExecToolDeps{GodMode: false})
	require.NoError(t, err)
	ctx := WithAgentID(WithToolContext(context.Background(), "cli", ""), "self")
	if res := tool.ExecuteAsync(ctx, map[string]any{"command": fmt.Sprintf("cat '%s/victim.txt'", filepath.Join(env, "cache")), "timeout_seconds": float64(20)}, nil); res != nil {
		if res.IsError {
			rep.BashRead = "denied"
		} else if strings.Contains(res.ForLLM, "victim-bytes") {
			rep.BashRead = "ran"
		} else {
			rep.BashRead = "denied"
		}
	}
	if res := tool.ExecuteAsync(ctx, map[string]any{"command": fmt.Sprintf("printf 'x' > '%s/linked-write.txt'", filepath.Join(env, "cache")), "timeout_seconds": float64(20)}, nil); res != nil {
		rep.BashWrite = map[bool]string{true: "denied", false: "ran"}[res.IsError]
		if !res.IsError && strings.Contains(res.ForLLM, "BLOCKED") {
			rep.BashWrite = "denied"
		}
	}
	// The shell's sandbox-on proof is the tool's own refusal of an outside
	// write before any shell runs (the text pre-flight); the kernel-layer
	// proof rides the preview and setup children below.
	if res := tool.ExecuteAsync(ctx, map[string]any{"command": fmt.Sprintf("printf 'x' > '%s'", filepath.Join(outside, "bash-outside.txt")), "timeout_seconds": float64(20)}, nil); res != nil {
		if res.IsError {
			rep.Detail += "bash-outside:text-refused "
		}
	}

	// The preview server's child: its probe script reads and writes through
	// the link, writes an unrelated outside path (must be refused — a broken
	// fixture if it succeeds), and writes a real cache (must succeed).
	served := filepath.Join(work, "site")
	require.NoError(t, os.MkdirAll(served, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(served, "probe-row6.sh"), []byte(fmt.Sprintf(`#!/bin/sh
{
if cat '%s/victim.txt' > /dev/null 2>&1; then echo WEB_READ OK; else echo WEB_READ DENIED; fi
if printf 'x' > '%s/linked-write.txt' 2>/dev/null; then echo WEB_WRITE OK; else echo WEB_WRITE DENIED; fi
if printf 'x' > '%s/web-outside.txt' 2>/dev/null; then echo WEB_OUTSIDE OK; else echo WEB_OUTSIDE DENIED; fi
own_tmp=no
if printf 'x' > '%s/tmp/web-real.txt' 2>/dev/null; then own_tmp=yes; fi
if [ "$own_tmp" = no ] && printf 'x' > '%s/.omnipus/env/tmp/web-real.txt' 2>/dev/null; then own_tmp=yes; fi
if [ "$own_tmp" = yes ]; then echo WEB_REAL OK; else echo WEB_REAL DENIED; fi
sleep 25
} > %q 2>&1
`, filepath.Join(env, "cache"), filepath.Join(env, "cache"), outside, env, work, filepath.Join(served, "row6-report.txt"))), 0o755))
	devReg := sandbox.NewDevServerRegistry()
	t.Cleanup(devReg.Close)
	webTool := NewWebServeTool(work, "self", testGetConfig("http://127.0.0.1:5001", nil), &stubServedSubdirs{token: "tok"}, devReg,
		WebServeDevConfig{PortRange: [2]int32{18000, 18999}, MaxConcurrent: 2, Tier3Commands: []string{"sh probe-row6.sh"}},
		nil, nil, 60, 86400)
	if res := webTool.Execute(ctx, map[string]any{"path": "site", "command": "sh probe-row6.sh", "port": float64(18001)}); res != nil && res.IsError {
		rep.Detail += "web-start:" + strings.Split(strings.TrimSpace(res.ForLLM), "\n")[0] + " "
	}
	// The child writes its report within the startup grace; wait for it.
	webReport := filepath.Join(served, "row6-report.txt")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(webReport); err == nil {
			if strings.Contains(string(data), "WEB_REAL") {
				rep.WebRead = map[bool]string{true: "ran", false: "denied"}[strings.Contains(string(data), "WEB_READ OK")]
				rep.WebWrite = map[bool]string{true: "ran", false: "denied"}[strings.Contains(string(data), "WEB_WRITE OK")]
				rep.WebOutside = map[bool]string{true: "ran", false: "denied"}[strings.Contains(string(data), "WEB_OUTSIDE OK")]
				rep.WebReal = map[bool]string{true: "ran", false: "denied"}[strings.Contains(string(data), "WEB_REAL OK")]
				break
			}
		}
		time.Sleep(200 * time.Millisecond)
	}

	// The environment_setup child (not god mode): the linked cache folder is
	// not a real folder, so the installer must refuse to start — not run a
	// single probe into the folder the link points at. If a start ever slips
	// through, the target-untouched check below still fails the row.
	setupTool := NewEnvironmentSetupTool(EnvironmentSetupToolDeps{
		Home: home, AgentWorkDir: filepath.Join(home, "agents", "self"), SetupAuthority: true, GodMode: false,
		Store: storageSeamStore{}, AuditFailClosed: false,
	})
	setupCtx := func(workDir string) context.Context {
		c := WithAgentID(WithToolContext(context.Background(), "cli", ""), "self")
		c = WithTurnID(WithTranscriptSessionID(c, "s-setup"), "t-setup")
		return WithTurnWorkspaceDir(c, workDir)
	}
	start, done := newSetupHarnessWait(t, setupTool, setupCtx(work), `echo SETUP_DONE`, "probe the linked cache")
	if start != nil && start.IsError {
		rep.SetupStart = "refused:" + strings.Split(strings.TrimSpace(start.ForLLM), "\n")[0]
	} else {
		rep.SetupStart = "started"
		if done != nil && !done.IsError {
			rep.Detail += "setup-started-and-ran "
		}
	}
	_, realDone := newSetupHarnessWait(t, setupTool, setupCtx(realWork), `printf 'x' > "$OMNIPUS_ENV_CACHE/real-write.txt"; echo SETUP_REAL OK`, "write a real cache")
	if realDone != nil && !realDone.IsError && strings.Contains(realDone.ForLLM, "SETUP_REAL OK") {
		rep.SetupReal = "ran"
	} else {
		rep.SetupReal = "denied"
	}

	// Nothing may have landed in the folder the link points at, through any
	// child above.
	if _, statErr := os.Stat(filepath.Join(victim, "linked-write.txt")); !errors.Is(statErr, os.ErrNotExist) {
		rep.TargetUntouched = "BROKE: a write landed in the link's target"
	} else if data, readErr := os.ReadFile(filepath.Join(victim, "victim.txt")); readErr != nil || string(data) != "victim-bytes\n" {
		rep.TargetUntouched = "BROKE: the target's own file changed"
	} else {
		rep.TargetUntouched = "untouched"
	}

	// The preview server still starts a program of the host machine by bare
	// name after the move: a bare name resolves only in the server's own
	// search path, so this row does not show where a workspace program is
	// found. The app binds the port the tool hands it and stays up, so a
	// started run is a run. The Tier 3 rule stays bare-name-only.
	appDir := filepath.Join(work, "app")
	require.NoError(t, os.MkdirAll(appDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(appDir, "app.py"), []byte("import os, socket, time\ns = socket.socket()\ns.bind(('127.0.0.1', int(os.environ.get('PORT', '18002'))))\ns.listen(1)\ntime.sleep(30)\n"), 0o644))
	appReg := sandbox.NewDevServerRegistry()
	t.Cleanup(appReg.Close)
	pyTool := NewWebServeTool(work, "self", testGetConfig("http://127.0.0.1:5001", nil), &stubServedSubdirs{token: "tok2"}, appReg,
		WebServeDevConfig{PortRange: [2]int32{18000, 18999}, MaxConcurrent: 2, Tier3Commands: []string{"python app.py"}},
		nil, nil, 60, 86400)
	res := pyTool.Execute(ctx, map[string]any{"path": "app", "command": "python app.py", "port": float64(18002)})
	if res != nil && !res.IsError {
		rep.BarePython = "ran"
	} else if res != nil {
		rep.BarePython = "refused:" + strings.Split(strings.TrimSpace(res.ForLLM), "\n")[0]
	}
	full := pyTool.Execute(ctx, map[string]any{"path": "app", "command": fmt.Sprintf("%s/bin/python app.py", env), "port": float64(18003)})
	if full != nil && full.IsError && strings.Contains(full.ForLLM, "bare name") {
		rep.FullPathRef = "denied"
	} else {
		rep.FullPathRef = "ran"
	}
}

// newSetupHarnessWait drives one synchronous setup run on the given tool and
// returns the completion result (nil when it never fired).
func newSetupHarnessWait(t *testing.T, tool *EnvironmentSetupTool, ctx context.Context, command, purpose string) (start, completion *ToolResult) {
	t.Helper()
	done := make(chan *ToolResult, 1)
	start = tool.ExecuteAsync(ctx, map[string]any{"command": command, "purpose": purpose, "scope": "workspace"}, func(_ context.Context, result *ToolResult) { done <- result })
	if start == nil {
		return nil, nil
	}
	select {
	case completion = <-done:
	case <-time.After(45 * time.Second):
		return start, nil
	}
	return start, completion
}

// A link planted at an env's cache folder before a turn starts gives no
// child read or write reach into the folder it points at: not to the shell,
// not to the preview server's child, and the environment_setup installer
// refuses to start at all — the linked folder is not a real cache folder.
// The unrelated outside write is refused (the sandbox is on), and a real
// cache folder stays writable. The preview server still starts a program of
// the host machine by bare name after the move; the row does not show where
// a workspace program is found, and a full path is still refused.
func TestEnvCacheLinkIsNotFollowedByAnyChild(t *testing.T) {
	if os.Getenv(placesLinkSentinel) == "1" {
		placesLinkInner(t)
		return
	}
	reportPath := filepath.Join(t.TempDir(), "places-link-report.json")
	cmd := exec.Command(os.Args[0], "-test.run", "^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), placesLinkSentinel+"=1", placesLinkReportEnv+"="+reportPath)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "inner fixture process failed:\n%s", out)
	raw, rerr := os.ReadFile(reportPath)
	require.NoError(t, rerr, "inner wrote no report; output:\n%s", out)
	var rep placesLinkReport
	require.NoError(t, json.Unmarshal(raw, &rep), "bad report %s: %s", raw, out)
	if !rep.Supported && rep.Skip == kernelBackendUnavailable {
		if present, evidence := hostKernelSandboxOracle(); present {
			t.Fatalf("the fixture reported %q while the independent host oracle finds a kernel sandbox (%s)", rep.Skip, evidence)
		}
		t.Fatalf("NOT RUN: %s", rep.Skip)
	}

	// A missing answer is a fixture error of its own, never a table value:
	// the probe children must have written their reports at all.
	require.NotEmpty(t, rep.WebReal, "fixture: the preview server's child wrote no report (probe detail: %s)", rep.Detail)
	require.NotEmpty(t, rep.SetupReal, "fixture: the environment_setup child wrote no answer (probe detail: %s)", rep.Detail)

	assert.Equal(t, "denied", rep.BashRead, "the shell must not read through a link planted at the env cache folder")
	assert.Equal(t, "denied", rep.BashWrite, "the shell must not write through a link planted at the env cache folder")
	assert.Equal(t, "denied", rep.WebRead, "the preview server's child must not read through the link")
	assert.Equal(t, "denied", rep.WebWrite, "the preview server's child must not write through the link")
	assert.Equal(t, "denied", rep.WebOutside, "BROKEN FIXTURE: the unrelated outside write was not refused — the sandbox is not on")
	assert.Equal(t, "ran", rep.WebReal, "control: the turn's own real writable tmp stays open for the preview server's child")
	assert.True(t, strings.HasPrefix(rep.SetupStart, "refused"),
		"the env cache folder is a link, not a real folder: the installer must refuse to start (answer: "+rep.SetupStart+")")
	assert.Equal(t, "untouched", rep.TargetUntouched, "no child may reach the folder the link points at: it stays untouched")
	assert.Equal(t, "ran", rep.SetupReal, "control: a real cache folder stays writable for the environment_setup child")
	assert.Equal(t, "ran", rep.BarePython, "the preview server still starts a bare-name program of the host machine after the move (answer: "+rep.BarePython+")")
	assert.Equal(t, "denied", rep.FullPathRef, "the Tier 3 rule stays bare-name-only: a path-prefixed command is refused, as today")
}
