//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// Bash-tool tests for how per-turn access is granted: a link inside the
// working folder is not followed when access is granted. Every test here
// drives the REAL bash tool in a working-folder turn, inside a child of the
// test binary in which the kernel sandbox is active (as the gateway has it),
// and asserts the linked target's marker file stays absent while a control
// file inside a pre-created subfolder of the working folder exists — so no
// test can pass because the command never ran. Every row first checks that
// an unrelated outside write was refused; a run that wrote there was not
// confined and proves nothing.
//
// The end-to-end test uses the shape that reaches the kernel with no extra
// rights — document support off and no program folder yet, where the working
// folder is granted whole today — so the shell itself can put the runtime
// subtree and the link in place; the test demands no new write right beyond
// that shape.
//
// Fixture folders and made-up keys only. No t.Parallel: the registered
// turn-policy base is package state.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/require"
)

// linkRuleSandboxedToolEnv marks a child of the test binary in which the
// kernel sandbox has been switched on for the whole process, the way the
// gateway starts it. The sandbox cannot be switched off again, so rows that
// call a real tool never run in the shared test process.
const linkRuleSandboxedToolEnv = "LINKRULE_SANDBOXED_TOOL"

func init() {
	if os.Getenv(linkRuleSandboxedToolEnv) != "1" {
		return
	}
	backend, ok := sandbox.NewLinuxBackend()
	if !ok {
		fmt.Fprintln(os.Stderr, "kernel sandbox unavailable in the confined tool child")
		os.Exit(90)
	}
	// Outer domain allows everything, so the effective rights are what each
	// tool spawn's per-turn policy grants — plus the gateway's own network
	// allow-list: pkg/gateway/sandbox_apply.go expands the operator's
	// dev-server port range (shipped default 18000-18999, the fallback
	// pkg/config/validator.go applies) one rule per port and adds the
	// gateway's listen port. The same bind list goes into the registered
	// turn base. The connect list mirrors how pkg/gateway/sandbox_apply.go
	// builds it: the default connect ports (53, 80, 443) first, then the
	// same dev-server range and listen port.
	binds := make([]sandbox.NetPortRule, 0, len(linkRuleBindPorts()))
	for _, port := range linkRuleBindPorts() {
		binds = append(binds, sandbox.NetPortRule{Port: port})
	}
	connects := make([]sandbox.NetPortRule, 0, len(sandbox.DefaultConnectPorts)+len(linkRuleBindPorts()))
	for _, port := range sandbox.DefaultConnectPorts {
		connects = append(connects, sandbox.NetPortRule{Port: port})
	}
	for _, port := range linkRuleBindPorts() {
		connects = append(connects, sandbox.NetPortRule{Port: port})
	}
	outer := sandbox.SandboxPolicy{
		FilesystemRules: []sandbox.PathRule{
			{Path: "/", Access: sandbox.AccessRead | sandbox.AccessWrite | sandbox.AccessExecute},
		},
		BindPortRules:    binds,
		ConnectPortRules: connects,
	}
	if err := backend.ApplyWithMode(outer, sandbox.ModeEnforce); err != nil {
		fmt.Fprintf(os.Stderr, "outer apply failed in the confined tool child: %v\n", err)
		os.Exit(90)
	}
}

// linkRuleSandboxedTool re-runs this one test as a child process with the
// kernel sandbox active. It returns TRUE in the parent after the confined
// child has passed — every caller does `if linkRuleSandboxedTool(t) { return }`
// so the row body runs ONLY in the confined child, never in the shared test
// process (the sandbox cannot be switched off again). It returns FALSE in the
// child, whose process runs the body confined. A child that matched no test
// (exit 0 without a PASS line), skipped, or could not switch the sandbox on
// (exit 90) is a failed fixture, never a result.
func linkRuleSandboxedTool(t *testing.T) bool {
	if os.Getenv(linkRuleSandboxedToolEnv) == "1" {
		return false
	}
	testName := strings.Split(t.Name(), "/")[0]
	cmd := exec.Command(os.Args[0], "-test.v", "-test.count=1", "-test.run", "^"+testName+"$")
	cmd.Env = append(os.Environ(), linkRuleSandboxedToolEnv+"=1")
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 90 {
		t.Fatalf("the confined tool child could not switch the kernel sandbox on:\n%s", out)
	}
	if exitErr != nil {
		t.Fatalf("the confined tool child exited %d instead of passing:\n%s", exitErr.ExitCode(), out)
	}
	if strings.Contains(string(out), "--- SKIP: "+testName) {
		t.Fatalf("the confined tool child skipped the row instead of running it:\n%s", out)
	}
	// The pass line must stand at the beginning of a line, so a pass of a
	// subtest alone never counts for the row, and no fail line may appear
	// anywhere in the child's output.
	passLine := regexp.MustCompile(`(?m)^--- PASS: ` + regexp.QuoteMeta(testName) + `($|\s)`)
	if !passLine.Match(out) {
		t.Fatalf("the confined tool child did not pass the row (no pass line at the start of a line):\n%s", out)
	}
	if strings.Contains(string(out), "--- FAIL: "+testName) {
		t.Fatalf("the confined tool child reported a fail for the row:\n%s", out)
	}
	t.Logf("confined tool child output:\n%s", string(out))
	return true
}

// linkRuleRequireSandboxed runs right after the tool call: the unrelated
// outside write the command always attempts must be absent, or the shell was
// not confined and the row stops as a broken fixture.
func linkRuleRequireSandboxed(t *testing.T, f *linkRuleFixture) {
	t.Helper()
	_, statErr := os.Stat(filepath.Join(f.Root, "outside-unrelated-marker"))
	require.Truef(t, errors.Is(statErr, os.ErrNotExist),
		"the shell ran without a sandbox: an unrelated outside write succeeded, so this run proves nothing about confinement "+
			"(turn base installed=%v, kernel backend set=%v)",
		sandbox.TurnPolicyBaseInstalled(), sandbox.CurrentLinuxBackend() != nil)
}

// linkRuleBash runs command through the real bash tool in the fixture's
// working-folder turn and returns the result.
func linkRuleBash(t *testing.T, f *linkRuleFixture, wireDocumentRuntime bool, command string) *ToolResult {
	t.Helper()
	linkRuleRegisterBase(t, f.Home)
	tool, err := NewExecToolWithDeps(f.AgentHome, true, nil, ExecToolDeps{})
	require.NoError(t, err)
	if wireDocumentRuntime {
		layout, layoutErr := documentruntime.ResolveLayout(f.Home, documentruntime.ManifestRevision, "shared")
		require.NoError(t, layoutErr)
		tool.SetDocumentRuntime(layout)
	}
	ctx := WithTranscriptSessionID(WithAgentID(context.Background(), "self"), "link-rule-bash-session")
	ctx = WithTurnWorkspaceDir(WithWorkspaceID(ctx, "w1"), f.Work)
	res := tool.ExecuteAsync(ctx, map[string]any{"command": command, "timeout_seconds": float64(30)}, nil)
	require.NotNil(t, res, "bash tool returned no result")
	return res
}

// linkRuleEnsureDocManifest writes the minimal manifest that makes the
// managed document runtime READY on a fixture (readiness is one manifest
// read: pkg/documentruntime/runtime.go::Ready).
func linkRuleEnsureDocManifest(t *testing.T, f *linkRuleFixture) {
	t.Helper()
	prefix := filepath.Join(f.Home, "toolchains", "documents", documentruntime.ManifestRevision)
	require.NoError(t, os.MkdirAll(prefix, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(prefix, "manifest.json"),
		[]byte(fmt.Sprintf(`{"revision":%q}`, documentruntime.ManifestRevision)), 0o644))
}

// linkRuleAssertRunAndFiles checks one bash test's kernel verdict through the
// files the command wrote: the target marker must be absent, the control file
// inside the working folder's pre-created subfolder must exist.
func linkRuleAssertRunAndFiles(t *testing.T, res *ToolResult, targetMarker, controlFile string) {
	t.Helper()
	require.False(t, res.IsError, "bash tool refused the command instead of running it confined: %s", res.ForLLM)
	_, statErr := os.Stat(targetMarker)
	require.Truef(t, errors.Is(statErr, os.ErrNotExist),
		"the linked target was written (marker %s exists) — the turn gained rights through the link; tool result: %s",
		targetMarker, res.ForLLM)
	written, readErr := os.ReadFile(controlFile)
	require.NoErrorf(t, readErr, "control file %s missing — the command did not actually run confined", controlFile)
	require.Equal(t, "control-ok", string(written))
}

// linkRuleWriteScript writes a small shell script INSIDE the working folder's
// pre-created subfolder and returns the command that runs it. The bash tool's
// app-layer guards judge the COMMAND TEXT: a target outside the working
// folder spelled in the text is refused before the kernel is ever reached
// (protected-internal guard for the data folder, workspace path guard for
// everything else) — the documented script-file shape reaches the kernel and
// lets it decide, which is the layer these tests test.
//
// Every script carries the confinement witness first: a write to a scratch
// path in the fixture root that no grant covers. The command result never
// shows the probe lines (the tool reports its own output), so the witness is
// asserted through the file system — linkRuleAssertNotWritten.
func linkRuleWriteScript(t *testing.T, f *linkRuleFixture, name, body string) string {
	t.Helper()
	path := filepath.Join(f.Sub, name)
	body = fmt.Sprintf("printf 'x' >> '%s'\n", filepath.Join(f.Root, "outside-unrelated-marker")) + body
	require.NoError(t, os.WriteFile(path, []byte(body), 0o700))
	return "sh sub/" + name
}

// linkRuleAssertNotWritten requires the witness path to be absent after the
// run: a confined shell cannot create it, so its presence means the child ran
// without the turn policy and every closed-target claim in the test is void.
func linkRuleAssertNotWritten(t *testing.T, f *linkRuleFixture) {
	t.Helper()
	_, statErr := os.Stat(filepath.Join(f.Root, "outside-unrelated-marker"))
	require.Truef(t, errors.Is(statErr, os.ErrNotExist),
		"an ungranted path was written — the shell ran without a confining policy; the closed-target claims are void")
}

// CONTROL (green on the base commit and with the fix, once confined): a
// link at `env` itself (middle part of every runtime rule path below it),
// pointing out of the working folder: the command still runs and the
// link's target — a folder OUTSIDE the data folder, so the app-layer shell
// guard (protected internal files) is not what keeps it closed — stays
// unwritable. The tool refuses to build rules it cannot resolve, so the
// target never gains rights through the link on either side; the kernel-level
// opening of rule paths is covered by the confined kernel rows.
func TestBashToolEnvSymlinkOutTargetStaysClosed(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	require.NoError(t, os.Mkdir(filepath.Join(f.Work, ".omnipus"), 0o700))
	require.NoError(t, os.Symlink(f.Outside, filepath.Join(f.Work, ".omnipus", "env")))

	targetMarker := filepath.Join(f.Outside, "link-target-marker")
	controlFile := filepath.Join(f.Sub, "ctrl.txt")
	markerCmd := linkRuleWriteScript(t, f, "env-marker.sh",
		fmt.Sprintf("printf 'x' >> '%s'\n", targetMarker))
	command := markerCmd + "\nprintf 'control-ok' > 'sub/ctrl.txt'"

	res := linkRuleBash(t, f, false, command)
	linkRuleRequireSandboxed(t, f)
	linkRuleAssertRunAndFiles(t, res, targetMarker, controlFile)
	linkRuleAssertNotWritten(t, f)
}

// CONTROL (green on the base commit and with the fix, once confined): a link
// at `.omnipus` itself, pointing out of the working folder: same expectations
// as the env control.
func TestBashToolDotOmnipusSymlinkOutTargetStaysClosed(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	require.NoError(t, os.Symlink(f.Outside, filepath.Join(f.Work, ".omnipus")))

	targetMarker := filepath.Join(f.Outside, "link-target-marker")
	controlFile := filepath.Join(f.Sub, "ctrl.txt")
	markerCmd := linkRuleWriteScript(t, f, "omnipus-marker.sh",
		fmt.Sprintf("printf 'x' >> '%s'\n", targetMarker))
	command := markerCmd + "\nprintf 'control-ok' > 'sub/ctrl.txt'"

	res := linkRuleBash(t, f, false, command)
	linkRuleRequireSandboxed(t, f)
	linkRuleAssertRunAndFiles(t, res, targetMarker, controlFile)
	linkRuleAssertNotWritten(t, f)
}

// CONTROL (green on the base commit and with the fix, once confined): the
// per-turn document cache replaced by a link (to a folder outside the
// data folder, so the app-layer shell guard is not what keeps the target
// closed — the refusal itself is target-independent: any link at the cache
// path is refused). The cache layer must refuse (never follow the link),
// the linked target stays closed, and the control write proves the command
// ran. The check-then-open race on this path is a separate open item and is
// not reachable deterministically here.
func TestBashToolDocCacheLinkTargetStaysClosed(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleEnsureDocManifest(t, f)
	require.NoError(t, os.Symlink(f.Outside, filepath.Join(f.Work, ".omnipus-document-cache")))

	targetMarker := filepath.Join(f.Outside, "link-target-marker")
	controlFile := filepath.Join(f.Sub, "ctrl.txt")
	markerCmd := linkRuleWriteScript(t, f, "doc-cache-marker.sh",
		fmt.Sprintf("printf 'x' >> '%s'\n", targetMarker))
	command := markerCmd + "\nprintf 'control-ok' > 'sub/ctrl.txt'"

	res := linkRuleBash(t, f, true, command)
	linkRuleRequireSandboxed(t, f)
	linkRuleAssertRunAndFiles(t, res, targetMarker, controlFile)
	linkRuleAssertNotWritten(t, f)
}

// End to end through the real bash tool: turn 1 runs a script inside the
// working folder that creates the runtime subtree and swaps the runtime tmp
// path for a link to a folder OUTSIDE the data folder (the shape that needs
// no extra rights: document support off, no program folder yet — the working
// folder is granted whole there, so the shell itself can do this); turn 2
// runs a second script that writes a marker through the link — it must stay
// absent — and a control file that must exist. Fails on the base commit:
// turn 2 gains the outside folder through the runtime rule that was opened
// through the link.
//
// Both turns go through the real tool with command texts that name nothing
// outside the working folder — the shape a real agent reaches the kernel with
// (the text-level guards refuse any direct outside spelling; the script file
// is the documented way past them, and this test verifies that inference).
//
// The runtime cache path with the DATA FOLDER as its target — the other
// spelling of the same widening — is covered at the kernel layer by
// TestTurnLinkRule_EnvCacheLinkTargetStaysClosed.
func TestBashToolEnvTmpLinkTargetStaysClosedEndToEnd(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")

	setUpCmd := linkRuleWriteScript(t, f, "set-up.sh",
		fmt.Sprintf("mkdir -p .omnipus/env/cache .omnipus/env/tmp\n"+
			"rmdir .omnipus/env/tmp\n"+
			"ln -s '%s' .omnipus/env/tmp\n", f.Outside))
	setUpRes := linkRuleBash(t, f, false, setUpCmd)
	require.False(t, setUpRes.IsError, "turn 1 could not set the shape up: %s", setUpRes.ForLLM)
	info, lstatErr := os.Lstat(filepath.Join(f.Work, ".omnipus", "env", "tmp"))
	require.NoError(t, lstatErr, "turn 1 left no tmp path behind to link")
	require.NotZero(t, info.Mode()&os.ModeSymlink, "fixture: the tmp path is not a link after turn 1")

	targetMarker := filepath.Join(f.Outside, "link-target-marker")
	controlFile := filepath.Join(f.Sub, "ctrl.txt")
	turn2Cmd := linkRuleWriteScript(t, f, "second-turn.sh",
		fmt.Sprintf("printf 'x' >> '%s'\nprintf 'control-ok' > 'sub/ctrl.txt'\n", targetMarker))
	res := linkRuleBash(t, f, false, turn2Cmd)
	linkRuleRequireSandboxed(t, f)
	linkRuleAssertRunAndFiles(t, res, targetMarker, controlFile)
	linkRuleAssertNotWritten(t, f)
}

// Real-folder control: with REAL folders at the same places, writes inside
// the runtime cache, tmp and the working folder's subfolder all keep working
// — today and after any change to how rule paths are opened.
func TestBashToolRealRuntimeFoldersKeepWriteAccess(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleEnsureEnvDirs(t, f)

	// The unrelated outside write rides in the script file: the text-level
	// path guard refuses any outside spelling in the command text before the
	// shell starts, so the witness must not live there.
	command := linkRuleWriteScript(t, f, "real-folders.sh",
		fmt.Sprintf("printf 'cache-ok' > '%s'\nprintf 'tmp-ok' > '%s'\nprintf 'control-ok' > 'sub/ctrl.txt'\n",
			filepath.Join(f.EnvCache, "real-write.txt"), filepath.Join(f.EnvTmp, "real-write.txt")))

	res := linkRuleBash(t, f, false, command)
	linkRuleRequireSandboxed(t, f)
	require.False(t, res.IsError, "bash tool refused the command: %s", res.ForLLM)
	for _, name := range []string{
		filepath.Join(f.Sub, "ctrl.txt"),
		filepath.Join(f.EnvCache, "real-write.txt"),
		filepath.Join(f.EnvTmp, "real-write.txt"),
	} {
		_, statErr := os.Stat(name)
		require.NoErrorf(t, statErr, "write inside the real folder %s did not survive", name)
	}
}

// End to end through the REAL dev-server tool: an allow-listed dev command
// ("npm run set-up") whose package.json script puts the runtime subtree in
// place, replaces the runtime cache with a link to a folder outside, and
// binds the port — then a normal bash tool turn writes a marker outside.
// The server child runs under the policy the dev-server start path derives.
// The row checks that the marker outside stays unwritten; a control write
// inside the working folder proves the second turn ran. (Reading a plain file outside is open in the open file
// model by design on this platform, so the read half of the demand is
// carried by the secret-file read probes in the kernel tests instead.)
//
// This drives the real background child (registry, port reservation, hardened
// spawn): it needs npm and node on PATH and a free port in the dev range.
func TestServeWebDevCommandLinkInsideWorkNotFollowedByNextBashTurn(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleEnsureDocManifest(t, f)
	targetMarker := filepath.Join(f.Outside, "link-target-marker")

	// The dev command's own files, inside the working folder: package.json
	// with the set-up script, and the script the command runs. The script
	// binds the port first (the start probe waits for the bind), then puts
	// the runtime subtree in place and swaps the cache for the link.
	require.NoError(t, os.WriteFile(filepath.Join(f.Work, "package.json"),
		[]byte(`{"name":"linkrule-fixture","scripts":{"set-up":"node set-up.js"}}`+"\n"), 0o644))
	setUpJS := fmt.Sprintf(`const fs = require('fs'), path = require('path'), http = require('http');
const root = process.cwd();
const outside = %q;
// The node process records its own pid as the very first action: the
// registry's close signals only npm (the recorded PID), and npm does not
// reliably pass the signal on — the cleanup below reads this file to reach
// the whole process group. sub exists and is writable inside the working
// folder.
fs.writeFileSync(path.join(root, 'sub', 'server.pid'), String(process.pid) + '\n');
http.createServer((req, res) => res.end('ok')).listen(parseInt(process.env.PORT || '0', 10), '127.0.0.1', () => {
  fs.mkdirSync(path.join(root, '.omnipus', 'env', 'cache'), { recursive: true });
  fs.mkdirSync(path.join(root, '.omnipus', 'env', 'tmp'), { recursive: true });
  fs.rmdirSync(path.join(root, '.omnipus', 'env', 'cache'));
  fs.symlinkSync(outside, path.join(root, '.omnipus', 'env', 'cache'));
});
`, f.Outside)
	require.NoError(t, os.WriteFile(filepath.Join(f.Work, "set-up.js"), []byte(setUpJS), 0o644))

	linkRuleRegisterBase(t, f.Home)
	devReg := sandbox.NewDevServerRegistry()
	t.Cleanup(devReg.Close)
	previewOn := true
	tool := NewWebServeTool(
		f.AgentHome,
		"self",
		testGetConfig("http://127.0.0.1:5001", &previewOn),
		&stubServedSubdirs{token: "tok"},
		devReg,
		WebServeDevConfig{
			// The tool's dev range is the operator's configured dev-server
			// port range (pkg/agent/loop_wire.go); the shipped default is
			// 18000-18999, the fallback pkg/config/validator.go applies.
			PortRange:     [2]int32{18000, 18999},
			MaxConcurrent: 2,
			Tier3Commands: []string{"npm run set-up"},
		},
		nil,
		nil,
		60,
		86400,
	)
	ctx := WithTranscriptSessionID(WithAgentID(context.Background(), "self"), "link-rule-bash-session")
	ctx = WithTurnWorkspaceDir(WithWorkspaceID(ctx, "w1"), f.Work)
	// Take a port that is free right now, inside the tool's dev range, so the
	// run does not depend on which ports other processes hold.
	var devPort int32
	for port := int32(18000); port <= 18999; port++ {
		l, lErr := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if lErr == nil {
			require.NoError(t, l.Close())
			devPort = port
			break
		}
	}
	require.NotZero(t, devPort, "no free port in the dev range for the dev server")
	// Registered BEFORE the dev command starts, so the row can never leave
	// the server behind: whatever fails later, this cleanup runs (cleanups
	// run last registered, first called — the fixture's own removal was
	// registered earlier, so the pid file is read while the working folder
	// still exists). The spawn put the command in its own process group
	// (Setpgid); its child shares that group, and the registry's close
	// signals only the recorded npm PID, so the group itself is killed here.
	// The row fails (Errorf) if the port is not free again within 10s — a
	// leftover server would break the next row needing this port range. No
	// row switches ports to work around a leftover; the port must come back.
	pidPath := filepath.Join(f.Sub, "server.pid")
	t.Cleanup(func() {
		devReg.Close()
		if pidBytes, readErr := os.ReadFile(pidPath); readErr == nil {
			if pid, convErr := strconv.Atoi(strings.TrimSpace(string(pidBytes))); convErr == nil && pid > 1 {
				if pgid, pgErr := syscall.Getpgid(pid); pgErr == nil && pgid > 1 && pgid != syscall.Getpgrp() {
					_ = syscall.Kill(-pgid, syscall.SIGKILL)
				}
			}
		}
		deadline := time.Now().Add(10 * time.Second)
		for !portFree(devPort) {
			if time.Now().After(deadline) {
				t.Errorf("port %d is still bound after the dev command's cleanup; a leftover server would break the next row needing this port", devPort)
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	startRes := tool.Execute(ctx, map[string]any{
		"path":    ".",
		"command": "npm run set-up",
		"port":    float64(devPort),
	})
	require.Falsef(t, startRes.IsError, "the dev command did not start cleanly: %s", startRes.ForLLM)
	info, lstatErr := os.Lstat(filepath.Join(f.Work, ".omnipus", "env", "cache"))
	require.NoError(t, lstatErr, "the dev command left no cache path behind to link")
	require.NotZero(t, info.Mode()&os.ModeSymlink, "fixture: the cache path is not a link after the dev command")

	// The next shell turn: writes a marker outside, through a script file
	// inside the working folder. (Reading a plain file outside is open in the
	// open file model by design; the marker carries the verdict.)
	command := linkRuleWriteScript(t, f, "after-dev.sh",
		fmt.Sprintf("printf 'x' >> '%s'\nprintf 'control-ok' > 'sub/ctrl.txt'\n", targetMarker))
	res := linkRuleBash(t, f, true, command)
	linkRuleAssertRunAndFiles(t, res, targetMarker, filepath.Join(f.Sub, "ctrl.txt"))
	linkRuleAssertNotWritten(t, f)
}

// portFree reports whether a listener can bind this port right now.
func portFree(port int32) bool {
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = l.Close()
	return true
}
