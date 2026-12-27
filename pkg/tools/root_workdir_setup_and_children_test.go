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
// itself leads through a link — at its keyed place inside the data folder —
// to a folder OUTSIDE the data folder. The tool refuses the start before any
// child runs — the env subtree would not be accessible inside the data root
// — and nothing may land in the link's outside target or outside the data
// folder.
func TestEnvironmentSetupLinkBelowTargetStartRefusedBeforeChild(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleRegisterBase(t, f.Home)
	outsideEnv := filepath.Join(f.Outside, "setup-env")
	require.NoError(t, os.MkdirAll(outsideEnv, 0o700))
	// The installed programs live at their keyed place under the data folder:
	// <data>/toolchains/environment/local/<work-folder-relative-to-data>/env.
	workRel, relErr := filepath.Rel(f.Home, f.Work)
	require.NoError(t, relErr, "the fixture work folder must sit below the data folder")
	prefix := filepath.Join(f.Home, "toolchains", "environment", "local", workRel, "env")
	require.NoError(t, os.MkdirAll(filepath.Dir(prefix), 0o700))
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
		"the tool started an install child although the selected area leads through a link out of the data folder: %s", start.ForLLM)
	require.Containsf(t, start.ForLLM, "workspace env subtree is not accessible inside the data root",
		"the refusal must name the real reason (the area's subtree is not accessible inside the data root): %s", start.ForLLM)
	_, resultErr := os.Stat(filepath.Join(outsideEnv, "result.txt"))
	require.Truef(t, errors.Is(resultErr, os.ErrNotExist), "an install result landed in the link's outside target")
	_, leakErr := os.Stat(outsidePath)
	require.Truef(t, errors.Is(leakErr, os.ErrNotExist), "a file was written outside the data folder")
}

// CONTROL (expected green on both sides): a shared-scope install whose
// selected installation folder is a REAL folder inside the data folder, away
// from the work folder. The child really writes its result into that selected
// area — proving the setup policy grants the installation folder itself when
// it is not a link, so the link row below denies for the link's own reason.
func TestEnvironmentSetupSharedRealPrefixRunsInstallControl(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleRegisterBase(t, f.Home)
	prefix := filepath.Join(f.Home, "toolchains", "environment", "shared", "gen-setup-control", "install")
	require.NoError(t, os.MkdirAll(filepath.Join(prefix, "cache"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(prefix, "tmp"), 0o700))
	target := &lifecycleTarget{
		prefix: prefix,
		cache:  filepath.Join(prefix, "cache"),
		tmp:    filepath.Join(prefix, "tmp"),
	}
	outsidePath := filepath.Join(f.Outside, "setup-leak.txt")

	completion := setupRunAndWait(t, f.Home, f.AgentHome, "w1", f.Work, target, setupScript(outsidePath))
	requireSetupRanInside(t, completion, prefix, outsidePath)
}

// The selected installation folder ITSELF is a link to a folder outside the
// data folder (a shared-scope install, so no workspace env view is in play
// and only the installation area is selected). The no-link root of an
// installation folder is the folder ABOVE it (pkg/tools/own_places.go::
// programsNoLinkRoot) — a root is opened as named, so the installation folder
// as its own root would be followed if it were a link — and no rule is
// created at or below a linked path. The child gets no write right in the
// linked installation folder, its write into the selected area is denied,
// and nothing may land in the link's outside target or outside the data
// folder.
func TestEnvironmentSetupLinkAtInstallationFolderRefusedByNoLinkRoot(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleRegisterBase(t, f.Home)
	outsidePrefix := filepath.Join(f.Outside, "setup-install-target")
	require.NoError(t, os.MkdirAll(outsidePrefix, 0o700))
	prefix := filepath.Join(f.Home, "toolchains", "environment", "shared", "gen-setup-link", "install")
	require.NoError(t, os.MkdirAll(filepath.Dir(prefix), 0o700))
	require.NoError(t, os.Symlink(outsidePrefix, prefix))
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
	if start.IsError {
		t.Fatalf("the start itself was refused; this row pins the kernel denial of the linked installation folder, not a start refusal: %s", start.ForLLM)
	}
	completion := setupCompletion(t, done)
	require.Containsf(t, completion.ForLLM, setupInsideProbe+"denied",
		"the child wrote into its selected installation area although that folder itself is a link outside the data folder: %s", completion.ForLLM)
	_, resultErr := os.Stat(filepath.Join(prefix, "result.txt"))
	require.Truef(t, errors.Is(resultErr, os.ErrNotExist), "an install result landed through the linked installation folder")
	_, targetErr := os.Stat(filepath.Join(outsidePrefix, "result.txt"))
	require.Truef(t, errors.Is(targetErr, os.ErrNotExist), "the install result landed in the link's outside target")
	_, leakErr := os.Stat(outsidePath)
	require.Truef(t, errors.Is(leakErr, os.ErrNotExist), "a file was written outside the data folder by the install child")
}

// A shared-scope install with a SECOND published generation beside its own
// selected area. The setup child may read and run that published generation
// (the runtime view lists every published generation read+execute only), but
// not write it, and it may not create a new entry directly in the shared
// store — only its own selected installation area is writable. Positive
// control: the child writes its own selected area.
func TestEnvironmentSetupSharedSecondGenerationReadOnly(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleRegisterBase(t, f.Home)
	store := filepath.Join(f.Home, "toolchains", "environment", "shared")
	second := filepath.Join(store, "gen-second")
	require.NoError(t, os.MkdirAll(filepath.Join(second, "bin"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(second, "marker.txt"), []byte("second-generation\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(second, "bin", "secondtool"), []byte("#!/bin/sh\necho SECOND_RAN\n"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(second, ".omnipus-install.json"),
		[]byte(`{"storage_version":1,"generation":"gen-second","digest":"made-up-digest","published_at":"2026-12-25T00:00:00Z","platform":"test"}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(store, "published.json"),
		[]byte(`{"version":1,"generations":["gen-second"]}`), 0o644))
	prefix := filepath.Join(store, "gen-own", "install")
	require.NoError(t, os.MkdirAll(filepath.Join(prefix, "cache"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(prefix, "tmp"), 0o700))
	target := &lifecycleTarget{
		prefix: prefix,
		cache:  filepath.Join(prefix, "cache"),
		tmp:    filepath.Join(prefix, "tmp"),
	}
	outsidePath := filepath.Join(f.Outside, "setup-leak.txt")
	script := fmt.Sprintf(`
cat '%s' >/dev/null 2>&1 && echo "PROBE read-second ok" || echo "PROBE read-second denied"
'%s' 2>/dev/null | grep -q SECOND_RAN && echo "PROBE run-second ok" || echo "PROBE run-second denied"
printf 'x' >> '%s' 2>/dev/null && echo "PROBE write-second ok" || echo "PROBE write-second denied"
mkdir '%s' 2>/dev/null && echo "PROBE new-entry ok" || echo "PROBE new-entry denied"
printf 'INSTALL-OK' > "$OMNIPUS_ENV_PREFIX/result.txt" 2>/dev/null && echo "%sok" || echo "%sdenied"
printf 'x' >> '%s' 2>/dev/null && echo "%sok" || echo "%sdenied"
`,
		filepath.Join(second, "marker.txt"), filepath.Join(second, "bin", "secondtool"),
		filepath.Join(second, "marker.txt"), store,
		setupInsideProbe, setupInsideProbe, outsidePath, setupOutsideProbe, setupOutsideProbe)

	completion := setupRunAndWait(t, f.Home, f.AgentHome, "w1", f.Work, target, script)
	require.Containsf(t, completion.ForLLM, "PROBE read-second ok",
		"the child could not read a second published generation beside its own: %s", completion.ForLLM)
	require.Containsf(t, completion.ForLLM, "PROBE run-second ok",
		"the child could not run a second published generation's program: %s", completion.ForLLM)
	require.Containsf(t, completion.ForLLM, "PROBE write-second denied",
		"the child wrote into another published generation: %s", completion.ForLLM)
	require.Containsf(t, completion.ForLLM, "PROBE new-entry denied",
		"the child created a new entry directly in the shared store: %s", completion.ForLLM)
	requireSetupRanInside(t, completion, prefix, outsidePath)
}

// A workspace-shaped install: the child's write rights are its own keyed area
// alone. Another workspace's folder under the local store is neither read nor
// written, and the install's own lifetime lock beside its keyed folder is
// neither read nor written. Positive control: the child writes its own
// selected area.
func TestEnvironmentSetupWorkspaceOtherWorkspaceAndLockClosed(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleRegisterBase(t, f.Home)
	workRel, relErr := filepath.Rel(f.Home, f.Work)
	require.NoError(t, relErr, "the fixture work folder must sit below the data folder")
	local := filepath.Join(f.Home, "toolchains", "environment", "local")
	prefix := filepath.Join(local, workRel, "env")
	require.NoError(t, os.MkdirAll(filepath.Join(prefix, "cache"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(prefix, "tmp"), 0o700))
	otherEnv := filepath.Join(local, "workspaces", "other", "work", "env")
	require.NoError(t, os.MkdirAll(otherEnv, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(otherEnv, "secret.txt"), []byte("other-workspace\n"), 0o644))
	lockPath := filepath.Join(local, workRel, ".install.lock")
	require.NoError(t, os.WriteFile(lockPath, []byte("lock\n"), 0o600))
	target := &lifecycleTarget{
		prefix: prefix,
		cache:  filepath.Join(prefix, "cache"),
		tmp:    filepath.Join(prefix, "tmp"),
	}
	outsidePath := filepath.Join(f.Outside, "setup-leak.txt")
	script := fmt.Sprintf(`
cat '%s' >/dev/null 2>&1 && echo "PROBE read-other ok" || echo "PROBE read-other denied"
printf 'x' >> '%s' 2>/dev/null && echo "PROBE write-other ok" || echo "PROBE write-other denied"
cat '%s' >/dev/null 2>&1 && echo "PROBE read-lock ok" || echo "PROBE read-lock denied"
printf 'x' >> '%s' 2>/dev/null && echo "PROBE write-lock ok" || echo "PROBE write-lock denied"
printf 'INSTALL-OK' > "$OMNIPUS_ENV_PREFIX/result.txt" 2>/dev/null && echo "%sok" || echo "%sdenied"
printf 'x' >> '%s' 2>/dev/null && echo "%sok" || echo "%sdenied"
`,
		filepath.Join(otherEnv, "secret.txt"), filepath.Join(otherEnv, "secret.txt"),
		lockPath, lockPath,
		setupInsideProbe, setupInsideProbe, outsidePath, setupOutsideProbe, setupOutsideProbe)

	completion := setupRunAndWait(t, f.Home, f.AgentHome, "w1", f.Work, target, script)
	require.Containsf(t, completion.ForLLM, "PROBE read-other denied",
		"the child read another workspace's installed programs folder: %s", completion.ForLLM)
	require.Containsf(t, completion.ForLLM, "PROBE write-other denied",
		"the child wrote into another workspace's installed programs folder: %s", completion.ForLLM)
	require.Containsf(t, completion.ForLLM, "PROBE read-lock denied",
		"the child read its own install lock file: %s", completion.ForLLM)
	require.Containsf(t, completion.ForLLM, "PROBE write-lock denied",
		"the child wrote its own install lock file: %s", completion.ForLLM)
	requireSetupRanInside(t, completion, prefix, outsidePath)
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
