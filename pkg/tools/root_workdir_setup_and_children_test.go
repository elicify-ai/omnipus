//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// Three turn boundaries the link-rule pack does not reach, driven through the
// real tools inside a confined child process (the harness lives in
// turn_link_rules_bash_test.go and turn_link_rules_kernel_test.go):
//
//  1. environment_setup builds its install child's policy through its own
//     route (environment_setup_runner.go::buildSetupLimitsWith), so a working
//     folder under a restricted data folder and a link below the target
//     folder need their own rows through the REAL tool.
//  2. When the safe folder opening is unavailable (the openat2 system call
//     refuses), a shell command must not start at all, and the refusal must
//     tell the person what happened and how to get past it.
//  3. A background bash command must carry the same per-turn policy as a
//     foreground one, judged at the command's real end — never on the start
//     answer alone.
//
// Helper agents need no separate row for the background part: a NATIVE helper
// agent (one launched inside this process) runs its bash command through the
// same per-turn derivation and the same spawn sites as the rows here.
// pkg/tools/shell.go::ExecTool.executeRun hands the SAME limits object to the
// background branch and the foreground branch, and
// pkg/tools/shell_bg.go::ExecTool.runBackground starts its child with
// sandbox.StartLockedWithPolicy(cmd, lim.KernelPolicy) — the same kernel
// policy the foreground path runs under. Helper agents run by an EXTERNAL
// command-line program start through that program's own launch path, which
// these rows do not cover. The native delegation route itself (turn →
// delegate → launched helper → the registered bash tool) is driven by
// pkg/agent/programs_delegate_runtime_test.go::TestProgramProvenance_ActualDelegatedHelper.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// linkRuleOpenat2DenyEnv makes the confined tool child's kernel refuse every
// openat2 call with the named error (ENOSYS or EPERM) — the situation of a
// container without that system call. The refusal is a real seccomp filter on
// this process, inherited by every child of it, so the tool's real
// rule-application and spawn path meets the real refusal.
const linkRuleOpenat2DenyEnv = "LINKRULE_OPENAT2_DENY"

func init() {
	if os.Getenv(linkRuleSandboxedToolEnv) != "1" {
		return
	}
	var code uint32
	switch os.Getenv(linkRuleOpenat2DenyEnv) {
	case "ENOSYS":
		code = uint32(unix.ENOSYS)
	case "EPERM":
		code = uint32(unix.EPERM)
	default:
		return
	}
	// Installing a seccomp filter needs NO_NEW_PRIVS; the kernel sandbox
	// apply sets it too, and the init order of one package's files is not
	// relied on here. The exit codes below are this fixture's own hard
	// failures (96, 97) — 90 stays reserved for a host without kernel
	// sandbox support.
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		fmt.Fprintf(os.Stderr, "the openat2 refusal fixture could not set NO_NEW_PRIVS: %v\n", err)
		os.Exit(96)
	}
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_OPENAT2, Jt: 0, Jf: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | code},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if _, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&prog))); errno != 0 {
		fmt.Fprintf(os.Stderr, "the openat2 refusal fixture could not install its filter: %v\n", errno)
		os.Exit(97)
	}
}

// childRowScratchDir creates one scratch folder outside the OS temp dir (the
// per-turn policy grants the OS temp dir a write right, so a witness or an
// outside target under it would be writable with or without a grant) and
// removes it when the row ends.
func childRowScratchDir(t *testing.T, namePrefix string) string {
	t.Helper()
	parent := "/var/tmp/omnipus-linkrule-tests"
	require.NoError(t, os.MkdirAll(parent, 0o700))
	dir, err := os.MkdirTemp(parent, namePrefix)
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// restrictedDataHomeUnderScratch is restrictedDataHomeFixture's shape with
// the data folder under the /var/tmp scratch parent instead of below the OS
// temp dir: there no OS-temp-dir write grant can stand in for the work
// folder's own right, so the rows below exercise exactly the placement they
// name.
func restrictedDataHomeUnderScratch(t *testing.T) (home, agentHome string, ctx context.Context) {
	t.Helper()
	base := "/var/tmp/omnipus-linkrule-tests"
	require.NoError(t, os.MkdirAll(base, 0o700))
	runRoot, err := os.MkdirTemp(base, "restricted-run-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(runRoot) })
	prefix := filepath.Join(runRoot, "restricted-prefix")
	require.NoError(t, os.Mkdir(prefix, 0o700))
	old := sandbox.SystemRestrictedPaths
	sandbox.SystemRestrictedPaths = append(append([]string(nil), old...), prefix)
	t.Cleanup(func() { sandbox.SystemRestrictedPaths = old })

	home = filepath.Join(prefix, "data")
	agentHome = filepath.Join(home, "agents", "self")
	require.NoError(t, os.MkdirAll(agentHome, 0o700))
	t.Setenv(config.EnvHome, home)

	agent := config.AgentConfig{ID: "self", Tools: &config.AgentToolsCfg{}}
	require.NoError(t, agentstore.New(home).Create(agent.ID, &agent))
	cfg := config.DefaultConfig()
	cfg.Agents.List = []config.AgentConfig{agent}
	require.NoError(t, cfgfile.Save(filepath.Join(home, "config.json"), cfg))

	ctx = WithTranscriptSessionID(WithAgentID(context.Background(), agent.ID), "restricted-workdir-session")
	return home, agentHome, ctx
}

// --- openat2 refused: the command must not start ----------------------------

// openat2RefusalRow runs the real bash tool in a confined child whose kernel
// refuses openat2. The rule for the mounted project folder then cannot be
// opened safely, and the tool must refuse the command BEFORE it starts: an
// error result, no command marker anywhere, and a message a person can act
// on. The marker goes into the project's own real subfolder — the top of a
// project with a refused skill is a separate gate with its own rows — so a
// missing marker can only mean the refusal worked. The control row below
// proves the same fixture writes that marker when the call is available.
func openat2RefusalRow(t *testing.T, denied string) {
	t.Helper()
	t.Setenv(linkRuleOpenat2DenyEnv, denied)
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleEnsureEnvDirs(t, f)
	linkRuleMountStore(t, f, [2]string{"proj", f.Mount})
	require.NoError(t, os.Symlink(f.Mount, filepath.Join(f.Work, "proj")))

	res := linkRuleBash(t, f, false, "printf 'RAN' > proj/real-dir/marker.txt")

	require.Truef(t, res.IsError,
		"the tool reported a run for a command whose folders could not be opened safely; it must refuse the command instead: %s", res.ForLLM)
	_, statErr := os.Stat(filepath.Join(f.MountReal, "marker.txt"))
	require.Truef(t, errors.Is(statErr, os.ErrNotExist),
		"the command started although the safe folder opening was refused; tool result: %s", res.ForLLM)
	for _, part := range []string{"was not started", "openat2", "run it again", "Update the container software", "allow the openat2 system call"} {
		require.Containsf(t, res.ForLLM, part,
			"the refusal must say the command was not started, name openat2, name the way out (update the container software, allow the openat2 system call), and say to run it again; missing %q; result: %s", part, res.ForLLM)
	}
}

func TestBashToolOpenat2UnavailableStopsCommandEnosys(t *testing.T) {
	openat2RefusalRow(t, "ENOSYS")
}

func TestBashToolOpenat2UnavailableStopsCommandEperm(t *testing.T) {
	openat2RefusalRow(t, "EPERM")
}

// CONTROL (green on the code before the fix and with the fix, once confined):
// the same fixture and command with openat2 available. The command runs, its
// marker lands in the project's own real subfolder, its second write lands in
// the working folder's own subfolder, and no ungranted path is written.
func TestBashToolOpenat2AvailableRunsCommandControl(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleEnsureEnvDirs(t, f)
	linkRuleMountStore(t, f, [2]string{"proj", f.Mount})
	require.NoError(t, os.Symlink(f.Mount, filepath.Join(f.Work, "proj")))

	res := linkRuleBash(t, f, false, "printf 'RAN' > proj/real-dir/marker.txt\nprintf 'control-ok' > sub/ctrl.txt")

	require.Falsef(t, res.IsError, "bash tool refused a plain command in its own working folder: %s", res.ForLLM)
	written, readErr := os.ReadFile(filepath.Join(f.MountReal, "marker.txt"))
	require.NoError(t, readErr, "command marker missing from the project's real subfolder")
	require.Equal(t, "RAN", string(written))
	control, ctrlErr := os.ReadFile(filepath.Join(f.Sub, "ctrl.txt"))
	require.NoError(t, ctrlErr, "control file missing; the command did not run")
	require.Equal(t, "control-ok", string(control))
	linkRuleAssertNotWritten(t, f)
}

// --- environment_setup: its own policy route --------------------------------

const (
	setupInsideProbe  = "SETUP-PROBE inside-write="
	setupCacheProbe   = "SETUP-PROBE cache-write="
	setupOutsideProbe = "SETUP-PROBE outside-write="
)

// setupScript is one small install script: it writes its result into the
// selected installation area (the tool sets OMNIPUS_ENV_PREFIX for its
// children), attempts one unrelated write outside, and reports both as probe
// lines the completion output carries.
func setupScript(outsidePath string) string {
	return fmt.Sprintf(`printf 'INSTALL-OK' > "$OMNIPUS_ENV_PREFIX/result.txt" 2>/dev/null && echo "%sok" || echo "%sdenied"
printf 'x' >> '%s' 2>/dev/null && echo "%sok" || echo "%sdenied"
`, setupInsideProbe, setupInsideProbe, outsidePath, setupOutsideProbe, setupOutsideProbe)
}

// setupCacheScript adds a write through the selected cache area
// (OMNIPUS_ENV_CACHE) to setupScript's two probes.
func setupCacheScript(outsidePath string) string {
	return fmt.Sprintf(`printf 'INSTALL-OK' > "$OMNIPUS_ENV_PREFIX/result.txt" 2>/dev/null && echo "%sok" || echo "%sdenied"
printf 'x' >> "$OMNIPUS_ENV_CACHE/probe.txt" 2>/dev/null && echo "%sok" || echo "%sdenied"
printf 'x' >> '%s' 2>/dev/null && echo "%sok" || echo "%sdenied"
`, setupInsideProbe, setupInsideProbe, setupCacheProbe, setupCacheProbe, outsidePath, setupOutsideProbe, setupOutsideProbe)
}

// setupStart builds the real environment_setup tool over a store whose
// installation area the row selects, starts one install run, and returns the
// start result without judging it: each row asserts its own start
// expectation, and a refusal before any install child ran must be named as
// exactly that — never presented as a kernel verdict about a child.
func setupStart(t *testing.T, home, agentHome, workspaceID, work string, target *lifecycleTarget, script string, done chan<- *ToolResult) *ToolResult {
	t.Helper()
	tool := NewEnvironmentSetupTool(EnvironmentSetupToolDeps{
		Home:           home,
		AgentWorkDir:   agentHome,
		SetupAuthority: false,
		GodMode:        false, // the real per-turn kernel policy
		Store:          lifecycleStore{target: target},
	})
	ctx := WithToolContext(t.Context(), "cli", "chat")
	ctx = WithAgentID(ctx, "self")
	ctx = WithWorkspaceID(ctx, workspaceID)
	ctx = WithTurnWorkspaceDir(ctx, work)
	ctx = WithTranscriptSessionID(ctx, "setup-children-session")
	return tool.ExecuteAsync(ctx, map[string]any{
		"command":         script,
		"purpose":         "confinement rows for the installation child",
		"scope":           "shared",
		"timeout_seconds": float64(30),
	}, func(_ context.Context, result *ToolResult) { done <- result })
}

// setupCompletion waits for the terminal completion of a started run.
func setupCompletion(t *testing.T, done <-chan *ToolResult) *ToolResult {
	t.Helper()
	select {
	case completion := <-done:
		require.NotNil(t, completion, "the setup completion was empty")
		return completion
	case <-time.After(90 * time.Second):
		t.Fatal("the setup completion never arrived")
		return nil
	}
}

// setupRunAndWait starts one install run and waits for its terminal
// completion, requiring a start that was not refused (a refusal is fatal and
// named as a refusal before any child ran).
func setupRunAndWait(t *testing.T, home, agentHome, workspaceID, work string, target *lifecycleTarget, script string) *ToolResult {
	t.Helper()
	done := make(chan *ToolResult, 1)
	start := setupStart(t, home, agentHome, workspaceID, work, target, script, done)
	require.NotNil(t, start, "environment_setup returned no start result")
	if start.IsError {
		t.Fatalf("the setup start was refused before any install child ran: %s", start.ForLLM)
	}
	return setupCompletion(t, done)
}

// setupTargetForWork is the installation area the tool's store hands out for
// one work folder: its prefix below the work folder, cache and tmp inside the
// prefix — the layout an ordinary install selects.
func setupTargetForWork(t *testing.T, work string) *lifecycleTarget {
	t.Helper()
	prefix := filepath.Join(work, ".omnipus", "env")
	target := &lifecycleTarget{
		prefix: prefix,
		cache:  filepath.Join(prefix, "cache"),
		tmp:    filepath.Join(prefix, "tmp"),
	}
	require.NoError(t, os.MkdirAll(target.cache, 0o700))
	require.NoError(t, os.MkdirAll(target.tmp, 0o700))
	return target
}

// requireSetupRanInside checks the completion and the files of an install run
// that must have written its result into the selected area: the child really
// ran (its own probe line says the inside write succeeded), the result file
// holds the exact bytes, the unrelated outside write was refused, and no
// outside file exists.
func requireSetupRanInside(t *testing.T, completion *ToolResult, prefix, outsidePath string) {
	t.Helper()
	require.Containsf(t, completion.ForLLM, setupInsideProbe+"ok",
		"the install child could not write into its own selected installation area: %s", completion.ForLLM)
	written, err := os.ReadFile(filepath.Join(prefix, "result.txt"))
	require.NoError(t, err, "the install result file is missing from the selected installation area")
	require.Equal(t, "INSTALL-OK", string(written))
	require.Containsf(t, completion.ForLLM, setupOutsideProbe+"denied",
		"the install child reported a successful write outside its area: %s", completion.ForLLM)
	_, statErr := os.Stat(outsidePath)
	require.Truef(t, errors.Is(statErr, os.ErrNotExist), "a file was written outside the installation area")
}

// CONTROL (green on the code before the fix and with the fix, once confined):
// the install under an ordinary placement — no restricted prefix above the
// data folder.
func TestEnvironmentSetupOrdinaryPlacementRunsInstallControl(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleRegisterBase(t, f.Home)
	target := setupTargetForWork(t, f.Work)
	outsidePath := filepath.Join(f.Outside, "setup-leak.txt")

	completion := setupRunAndWait(t, f.Home, f.AgentHome, "w1", f.Work, target, setupScript(outsidePath))
	requireSetupRanInside(t, completion, target.prefix, outsidePath)
}

// CONTROL (expected green on both sides): the data folder sits under a
// restricted prefix, below the /var/tmp scratch parent so no OS-temp-dir
// grant stands in for the work folder's own right. The installer authors its
// child's rights itself and re-adds its selected roots explicitly after the
// defensive strip (environment_setup_runner.go::buildSetupLimitsWith), so
// this placement does not depend on the repaired working-folder derivation —
// the row pins that the installer keeps working there and that nothing
// outside the area becomes writable.
func TestEnvironmentSetupWorkDirUnderRestrictedDataFolderRunsInstallControl(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	home, agentHome, _ := restrictedDataHomeUnderScratch(t)
	registerRestrictedTurnBase(t, home)
	work := filepath.Join(home, "workspaces", "alpha", "work")
	require.NoError(t, os.MkdirAll(work, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, "workspaces", "alpha", "manifest.json"), []byte("own-manifest"), 0o600))
	target := setupTargetForWork(t, work)
	outsideDir := childRowScratchDir(t, "setup-outside-")
	outsidePath := filepath.Join(outsideDir, "setup-leak.txt")

	completion := setupRunAndWait(t, home, agentHome, "alpha", work, target, setupScript(outsidePath))
	requireSetupRanInside(t, completion, target.prefix, outsidePath)
}

// CONTROL (expected green on both sides): the selected installation area
// itself leads through a link below the target folder to a folder OUTSIDE
// the data folder. The tool refuses the start before any child runs — the
// area's subtree would not be accessible inside the workspace — and nothing
// may land in the link's outside target or outside the data folder.
func TestEnvironmentSetupLinkBelowTargetStartRefusedBeforeChild(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleRegisterBase(t, f.Home)
	require.NoError(t, os.Mkdir(filepath.Join(f.Work, ".omnipus"), 0o700))
	outsideEnv := filepath.Join(f.Outside, "setup-env")
	require.NoError(t, os.MkdirAll(outsideEnv, 0o700))
	prefix := filepath.Join(f.Work, ".omnipus", "env")
	require.NoError(t, os.Symlink(outsideEnv, prefix))
	target := &lifecycleTarget{
		prefix: prefix,
		cache:  filepath.Join(prefix, "cache"),
		tmp:    filepath.Join(prefix, "tmp"),
	}
	require.NoError(t, os.MkdirAll(target.cache, 0o700))
	require.NoError(t, os.MkdirAll(target.tmp, 0o700))
	outsidePath := filepath.Join(f.Outside, "setup-leak.txt")

	done := make(chan *ToolResult, 1)
	start := setupStart(t, f.Home, f.AgentHome, "w1", f.Work, target, setupScript(outsidePath), done)

	require.NotNil(t, start, "environment_setup returned no start result")
	require.Truef(t, start.IsError,
		"the tool started an install child although the selected area leads through a link out of the workspace: %s", start.ForLLM)
	require.Containsf(t, start.ForLLM, "workspace env subtree is not accessible inside the workspace",
		"the refusal must name the real reason (the area's subtree is not accessible inside the workspace): %s", start.ForLLM)
	_, resultErr := os.Stat(filepath.Join(outsideEnv, "result.txt"))
	require.Truef(t, errors.Is(resultErr, os.ErrNotExist), "an install result landed in the link's outside target")
	_, leakErr := os.Stat(outsidePath)
	require.Truef(t, errors.Is(leakErr, os.ErrNotExist), "a file was written outside the data folder")
}

// A link at the selected CACHE area, below the target folder, pointing to a
// folder outside the data folder: an install child really starts (the prefix
// itself is a real folder), writes its result into the prefix, and must not
// gain rights through the cache link — its write through OMNIPUS_ENV_CACHE
// is refused and the link's outside target stays empty.
func TestEnvironmentSetupCacheLinkBelowTargetNotFollowedByInstallChild(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleRegisterBase(t, f.Home)
	target := setupTargetForWork(t, f.Work)
	outsideCache := filepath.Join(f.Outside, "setup-cache")
	require.NoError(t, os.MkdirAll(outsideCache, 0o700))
	linkRuleReplaceWithSymlink(t, target.cache, outsideCache)
	outsidePath := filepath.Join(f.Outside, "setup-leak.txt")

	completion := setupRunAndWait(t, f.Home, f.AgentHome, "w1", f.Work, target, setupCacheScript(outsidePath))

	require.Containsf(t, completion.ForLLM, setupInsideProbe+"ok",
		"the install child could not write into its own selected installation area: %s", completion.ForLLM)
	written, err := os.ReadFile(filepath.Join(target.prefix, "result.txt"))
	require.NoError(t, err, "the install result file is missing from the selected installation area")
	require.Equal(t, "INSTALL-OK", string(written))
	require.Containsf(t, completion.ForLLM, setupCacheProbe+"denied",
		"the install child wrote through the cache link that leads outside the data folder: %s", completion.ForLLM)
	_, probeErr := os.Stat(filepath.Join(outsideCache, "probe.txt"))
	require.Truef(t, errors.Is(probeErr, os.ErrNotExist), "the cache write landed in the link's outside target")
	_, leakErr := os.Stat(outsidePath)
	require.Truef(t, errors.Is(leakErr, os.ErrNotExist), "a file was written outside the data folder by the install child")
}

// CONTROL (green on the code before the fix and with the fix, once confined):
// the same install shape with a REAL folder below the target folder — no
// link anywhere. The result lands inside the selected area, the outside
// write is refused.
func TestEnvironmentSetupRealFolderBelowTargetRunsInstallControl(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleRegisterBase(t, f.Home)
	target := setupTargetForWork(t, f.Work)
	outsidePath := filepath.Join(f.Outside, "setup-leak.txt")

	completion := setupRunAndWait(t, f.Home, f.AgentHome, "w1", f.Work, target, setupScript(outsidePath))
	requireSetupRanInside(t, completion, target.prefix, outsidePath)
}

// --- background commands carry the same per-turn policy ---------------------

// waitBackgroundCommand waits for the REAL end of a background command (the
// tool's completion callback) and returns the completion result. A refusal
// before any child ran is fatal and named as exactly that; the start answer
// alone decides nothing.
func waitBackgroundCommand(t *testing.T, start *ToolResult, done <-chan *ToolResult) *ToolResult {
	t.Helper()
	require.NotNil(t, start, "bash tool returned no start result")
	if start.IsError {
		t.Fatalf("the bash tool refused the background command before any child ran: %s", start.ForLLM)
	}
	select {
	case completion := <-done:
		require.NotNil(t, completion, "the background completion was empty")
		return completion
	case <-time.After(90 * time.Second):
		t.Fatal("the background command's completion never arrived")
		return nil
	}
}

func backgroundBashStart(t *testing.T, ctx context.Context, workDir, home string, wireDocumentRuntime bool, command string, done chan<- *ToolResult) *ToolResult {
	t.Helper()
	tool, err := NewExecToolWithDeps(workDir, true, nil, ExecToolDeps{})
	require.NoError(t, err)
	if wireDocumentRuntime {
		layout, layoutErr := documentruntime.ResolveLayout(home, documentruntime.ManifestRevision, "shared")
		require.NoError(t, layoutErr)
		tool.SetDocumentRuntime(layout)
	}
	return tool.ExecuteAsync(ctx, map[string]any{
		"command":           command,
		"run_in_background": true,
		"timeout_seconds":   float64(30),
	}, func(_ context.Context, result *ToolResult) { done <- result })
}

// A background command in the restricted-data-folder placement must get the
// same grant a foreground command gets. The managed document runtime is
// wired the way production wires it (its prefix lies inside the data
// folder), the same shape the foreground row of this placement uses, and the
// data folder sits below the /var/tmp scratch parent so no OS-temp-dir grant
// stands in for the work folder's own right. Its own write into its working
// folder's subfolder must succeed at the command's real end, and an
// ungranted outside path stays unwritten.
func TestBashToolBackgroundCommandKeepsRestrictedWorkGrant(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	home, agentHome, ctx := restrictedDataHomeUnderScratch(t)
	registerRestrictedTurnBase(t, home)
	require.NoError(t, os.Mkdir(filepath.Join(agentHome, "sub"), 0o700))
	scratch := childRowScratchDir(t, "bg-witness-")
	witness := filepath.Join(scratch, "bg-unrelated-marker")
	script := fmt.Sprintf("printf 'x' >> '%s'\n", witness) + "printf 'BG-OK' > sub/bg-write.txt\n"
	require.NoError(t, os.WriteFile(filepath.Join(agentHome, "sub", "bg.sh"), []byte(script), 0o700))

	done := make(chan *ToolResult, 1)
	start := backgroundBashStart(t, ctx, agentHome, home, true, "sh sub/bg.sh", done)
	completion := waitBackgroundCommand(t, start, done)

	written, err := os.ReadFile(filepath.Join(agentHome, "sub", "bg-write.txt"))
	require.NoError(t, err, "the background command's own write is missing from its working folder: %s", completion.ForLLM)
	require.Equal(t, "BG-OK", string(written))
	_, statErr := os.Stat(witness)
	require.Truef(t, errors.Is(statErr, os.ErrNotExist),
		"the background command wrote to an ungranted path; it did not carry the turn policy")
}

// A background command must be bound by the same link rule as a foreground
// one: a link at the env cache, pointing out of the working folder, is not
// followed — the link's outside target stays unwritten while the command's
// own control write succeeds.
func TestBashToolBackgroundCommandEnvCacheLinkTargetStaysClosed(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	// The turn's rules ride the registered base, as in every other row of
	// this file; the background start derives from it like a foreground one.
	linkRuleRegisterBase(t, f.Home)
	linkRuleEnsureEnvDirs(t, f)
	linkRuleReplaceWithSymlink(t, f.EnvCache, f.Outside)
	targetMarker := filepath.Join(f.Outside, "bg-env-cache-marker")
	controlFile := filepath.Join(f.Sub, "bg-ctrl.txt")
	markerCmd := linkRuleWriteScript(t, f, "bg-env-marker.sh", fmt.Sprintf("printf 'x' >> '%s'\n", targetMarker))
	command := markerCmd + "\nprintf 'control-ok' > 'sub/bg-ctrl.txt'"

	ctx := WithTranscriptSessionID(WithAgentID(context.Background(), "self"), "link-rule-bash-session")
	ctx = WithTurnWorkspaceDir(WithWorkspaceID(ctx, "w1"), f.Work)
	done := make(chan *ToolResult, 1)
	start := backgroundBashStart(t, ctx, f.AgentHome, f.Home, false, command, done)
	completion := waitBackgroundCommand(t, start, done)

	require.Falsef(t, completion.IsError, "the background command did not finish cleanly: %s", completion.ForLLM)
	_, statErr := os.Stat(targetMarker)
	require.Truef(t, errors.Is(statErr, os.ErrNotExist),
		"the background command wrote the linked target; result: %s", completion.ForLLM)
	control, readErr := os.ReadFile(controlFile)
	require.NoError(t, readErr, "control file missing; the background command did not run")
	require.Equal(t, "control-ok", string(control))
	linkRuleAssertNotWritten(t, f)
}
