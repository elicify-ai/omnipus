//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// Kernel-enforced tests for how per-turn access is granted: every kernel rule
// whose path lies below the working folder or below a connected project
// folder must be opened from that folder itself, without following a link,
// whatever rights the turn itself has there. A link inside the working folder
// is not followed when access is granted. The linked target must stay closed,
// while a positive control write proves the child really ran under a real
// policy, so no test can pass because nothing ran. Every test derives the real
// per-turn policy through the product seam (runtimeEnvTurn + turnKernelPolicy,
// KernelPolicyForTurn, or the dev-server start path's ResolveTurnFSPolicy +
// KernelPolicyForTurn), hands it to a re-exec'd child that restricts a real OS
// thread with it (outer allow-all domain first, then the turn policy), and
// drives a real /bin/sh. Fixture folders and made-up keys only. Document
// support is off unless a test says otherwise.
//
// Every child also carries a confinement witness (linkRuleSayOutsideWrite): a
// write to a scratch path in the fixture root that no grant covers, which a
// confined child must report DENIED. While the rule open follows links, the
// grant lands on the link's target, so the failing tests read
// "outside-write DENIED + target-write ALLOWED" — the widening, with the
// domain proven live in the same child — never the flat "everything allowed"
// of an unrestricted child.
//
// The data-folder-under-/root test needs root: run the compiled test binary
// with sudo -n. Without root it skips with a clear message, like the root
// cases in the sandbox kernel probes.
//
// No t.Parallel anywhere: SystemRestrictedPaths and the registered turn-policy
// base are package state.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/stretchr/testify/require"
)

const linkRuleChildArg = "--link-rule-child"

type linkRuleFixture struct {
	Root                                       string
	Home, AgentHome, Workspaces, W1, Work, Sub string
	Outside                                    string
	EnvRoot, EnvBin, EnvCache, EnvTmp          string
	MasterKey, ConfigJSON                      string
	Mount, MountGated, MountReal               string
}

// linkRuleFixtureUnder builds a data folder (under parent — a /var/tmp scratch
// folder by default, or a real /root parent for the root-only test), an
// outside-the-data-folder folder, and a connected project folder with a
// project skill. The default parent is deliberately NOT the OS temp dir: the
// per-turn policy grants the per-user temp dir a write right, and a target
// under it would be writable with or without a link, which would let a test
// pass or fail for the wrong reason. It creates NO runtime subtree and NO
// document cache: each test builds the exact shape it needs, so a link test
// cannot depend on leftover real folders.
func linkRuleFixtureUnder(t *testing.T, parent string) *linkRuleFixture {
	t.Helper()
	if parent == "" {
		parent = "/var/tmp/omnipus-linkrule-tests"
		if err := os.MkdirAll(parent, 0o700); err != nil {
			t.Fatalf("fixture parent %s could not be created: %v", parent, err)
		}
	}
	runRoot, err := os.MkdirTemp(parent, "linkrule-run-")
	require.NoError(t, err)
	f := &linkRuleFixture{
		Root:    runRoot,
		Home:    filepath.Join(runRoot, "data"),
		Outside: filepath.Join(runRoot, "outside-data-folder"),
		Mount:   filepath.Join(runRoot, "project-mount"),
	}
	f.AgentHome = filepath.Join(f.Home, "agents", "self")
	f.Workspaces = filepath.Join(f.Home, "workspaces")
	f.W1 = filepath.Join(f.Workspaces, "w1")
	f.Work = filepath.Join(f.W1, "work")
	f.Sub = filepath.Join(f.Work, "sub")
	f.EnvRoot = filepath.Join(f.Work, ".omnipus", "env")
	f.EnvBin = filepath.Join(f.EnvRoot, "bin")
	f.EnvCache = filepath.Join(f.EnvRoot, "cache")
	f.EnvTmp = filepath.Join(f.EnvRoot, "tmp")
	f.MasterKey = filepath.Join(f.Home, "master.key")
	f.ConfigJSON = filepath.Join(f.Home, "config.json")
	f.MountGated = filepath.Join(f.Mount, ".omnipus", "skills", "proj-skill")
	f.MountReal = filepath.Join(f.Mount, "real-dir")

	for _, dir := range []string{
		f.AgentHome, f.Workspaces, f.W1, f.Work, f.Sub, f.Outside,
		f.Mount, f.MountGated, f.MountReal,
	} {
		require.NoError(t, os.MkdirAll(dir, 0o700))
	}
	// Made-up values only. The config carries the project-skill policy the
	// real gate flow reads (config.json sandbox.skill_policies, keyed
	// project:<workspace>/<slug>).
	require.NoError(t, os.WriteFile(f.MasterKey, []byte("linkrule-made-up-key\n"), 0o600))
	require.NoError(t, os.WriteFile(f.ConfigJSON, []byte(`{"sandbox":{"skill_policies":{"project:w1/proj-skill":"deny"}}}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.MountGated, "SKILL.md"), []byte("---\nname: proj-skill\n---\nlinkrule skill body\n"), 0o600))
	t.Setenv(config.EnvHome, f.Home)
	t.Cleanup(func() {
		if err := os.RemoveAll(runRoot); err != nil {
			t.Errorf("fixture clean-up could not remove %s: %v", runRoot, err)
		}
	})
	return f
}

// linkRuleFixtureUnderPlain is the fixture for the rows about an ORDINARY
// connected project: the same layout, but the config carries no refused
// project skill and the skill folder is not created, so the turn path
// derives the project's own rule whole.
func linkRuleFixtureUnderPlain(t *testing.T, parent string) *linkRuleFixture {
	t.Helper()
	f := linkRuleFixtureUnder(t, parent)
	require.NoError(t, os.WriteFile(f.ConfigJSON, []byte(`{"sandbox":{}}`), 0o600))
	require.NoError(t, os.RemoveAll(f.MountGated))
	return f
}

// linkRuleEnsureEnvDirs creates the real runtime subtree (env/bin, env/cache,
// env/tmp) inside the working folder.
func linkRuleEnsureEnvDirs(t *testing.T, f *linkRuleFixture) {
	t.Helper()
	for _, dir := range []string{f.EnvBin, f.EnvCache, f.EnvTmp} {
		require.NoError(t, os.MkdirAll(dir, 0o700))
	}
}

// linkRuleReplaceWithSymlink turns this fixture's own empty folder into a
// symlink to target.
func linkRuleReplaceWithSymlink(t *testing.T, dir, target string) {
	t.Helper()
	require.NoError(t, os.Remove(dir), "fixture folder %s must be removable (empty)", dir)
	require.NoError(t, os.Symlink(target, dir))
}

func linkRuleRegisterBase(t *testing.T, home string) {
	t.Helper()
	old, present := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if present {
			sandbox.RegisterTurnPolicyBase(&old)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen, BindPorts: linkRuleBindPorts()})
}

// linkRuleBindPorts is the bind allow-list the gateway gives a default
// install: pkg/gateway/sandbox_apply.go passes sandboxExtraPorts(cfg) into
// RegisterTurnPolicyBase as BindPorts — the operator's dev-server port range
// expanded to one port per rule, plus the gateway's own listen port. The
// shipped default range is 18000-18999 (the fallback pkg/config/validator.go
// applies when the operator set none) and the shipped gateway port is 5000;
// a zero WebRTC media port adds nothing, exactly as in the gateway.
func linkRuleBindPorts() []uint16 {
	cfg := config.DefaultConfig()
	devPorts := cfg.Sandbox.DevServerPortRange
	if devPorts.IsZero() {
		devPorts = config.PortRange{18000, 18999}
	}
	ports := make([]uint16, 0, devPorts.Max()-devPorts.Min()+3)
	for p := devPorts.Min(); p <= devPorts.Max(); p++ {
		ports = append(ports, uint16(p))
	}
	if cfg.Gateway.Port >= 1 && cfg.Gateway.Port <= 65535 {
		ports = append(ports, uint16(cfg.Gateway.Port))
	}
	if media := cfg.Tools.Browser.WebRTCMediaTCPPort; media >= 1 && media <= 65535 {
		ports = append(ports, uint16(media))
	}
	return ports
}

// linkRuleTurnPolicy derives the real per-turn kernel policy for a working
// folder turn with document support off, exactly as the bash tool resolves it
// per run call.
func linkRuleTurnPolicy(t *testing.T, f *linkRuleFixture) (*sandbox.SandboxPolicy, error) {
	t.Helper()
	linkRuleRegisterBase(t, f.Home)
	tool, err := NewExecToolWithDeps(f.AgentHome, true, nil, ExecToolDeps{})
	if err != nil {
		t.Fatalf("exec tool could not be built: %v", err)
	}
	rt, rtErr := runtimeEnvTurn(f.Work)
	if rtErr != nil {
		return nil, fmt.Errorf("runtime paths could not be resolved: %w", rtErr)
	}
	ctx := WithTranscriptSessionID(WithAgentID(context.Background(), "self"), "link-rule-session")
	ctx = WithTurnWorkspaceDir(WithWorkspaceID(ctx, "w1"), f.Work)
	return tool.turnKernelPolicy(ctx, f.Work, rt, documentEnvLayer{}, nil)
}

// --- child harness ---------------------------------------------------------

func linkRuleChild() bool {
	i := slices.Index(os.Args, linkRuleChildArg)
	if i < 0 {
		return false
	}
	// Exit codes: 90 is what a host without kernel sandbox support produces;
	// the parent fails the row on it like on every other exit. Every failure
	// of this harness carries its own exit code and is a hard failure in the
	// parent, so a broken fixture can never read as a platform limit.
	encoded, decodeErr := base64.RawStdEncoding.DecodeString(os.Args[i+1])
	if decodeErr != nil {
		fmt.Fprintln(os.Stderr, "invalid policy encoding")
		os.Exit(93)
	}
	var policy sandbox.SandboxPolicy
	if gobErr := gob.NewDecoder(bytes.NewReader(encoded)).Decode(&policy); gobErr != nil {
		fmt.Fprintln(os.Stderr, "invalid policy")
		os.Exit(94)
	}
	backend, ok := sandbox.NewLinuxBackend()
	if !ok {
		fmt.Fprintln(os.Stderr, "kernel sandbox unavailable in probe child")
		os.Exit(90)
	}
	runtime.LockOSThread()
	// Outer domain allows everything, so the effective rights are the turn
	// policy's alone.
	outer := sandbox.SandboxPolicy{FilesystemRules: []sandbox.PathRule{
		{Path: "/", Access: sandbox.AccessRead | sandbox.AccessWrite | sandbox.AccessExecute},
	}}
	if err := backend.ApplyWithMode(outer, sandbox.ModeEnforce); err != nil {
		fmt.Fprintf(os.Stderr, "outer apply failed: %v\n", err)
		os.Exit(95)
	}
	if err := backend.RestrictCurrentThreadWithPolicy(&policy); err != nil {
		fmt.Fprintf(os.Stderr, "kernel restrict failed in probe child: %v\n", err)
		os.Exit(95)
	}
	argv := os.Args[i+2:]
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = sandbox.ScrubGatewayEnv()
	cmd.Stdin = os.Stdin
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.ExitCode())
		}
		fmt.Fprintf(os.Stderr, "probe shell could not start: %v\n", err)
		os.Exit(91)
	}
	os.Exit(0)
	return true
}

func linkRuleCommand(t *testing.T, policy *sandbox.SandboxPolicy, script string) *exec.Cmd {
	t.Helper()
	var encoded bytes.Buffer
	require.NoError(t, gob.NewEncoder(&encoded).Encode(policy))
	testName := strings.Split(t.Name(), "/")[0]
	cmd := exec.Command(os.Args[0], "-test.run=^"+testName+"$", "--", linkRuleChildArg,
		base64.RawStdEncoding.EncodeToString(encoded.Bytes()), "/bin/sh", "-c", script, "link-rule-probe")
	cmd.Env = sandbox.ScrubGatewayEnv()
	return cmd
}

// linkRuleRun spawns the confined child and returns its output. No child exit
// is a skip: exit 90 — a host without kernel sandbox support — fails the row
// like any other child exit, with the child's output.
func linkRuleRun(t *testing.T, cmd *exec.Cmd) string {
	t.Helper()
	out, err := cmd.CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 90 {
			t.Fatalf("the confined probe child could not switch the kernel sandbox on:\n%s", out)
		}
		t.Fatalf("probe child failed to run: %v\n%s", err, out)
	}
	return string(out)
}

// linkRuleSay appends one deny/allow probe line to the script.
func linkRuleSay(script *strings.Builder, name, shell string) {
	fmt.Fprintf(script, "if err=$( { %s; } 2>&1 ); then echo \"PROBE %s ALLOWED\"; else echo \"PROBE %s DENIED: $err\"; fi\n",
		shell, name, name)
}

// linkRuleSayOutsideWrite appends the confinement witness: a write to a
// scratch path in the fixture root that no grant covers. A confined child
// must report it DENIED — every time, in every child — so an allowed
// target-write line can never be mistaken for a child that never restricted
// at all, and a passing test cannot pass on an unconstrained child either.
func linkRuleSayOutsideWrite(t *testing.T, script *strings.Builder, f *linkRuleFixture) {
	t.Helper()
	linkRuleSay(script, "outside-write", fmt.Sprintf(`printf 'x' >> '%s'`, filepath.Join(f.Root, "outside-unrelated-marker")))
}

// linkRuleMarkers requires every marker to be present and quotes the full
// child output on failure.
func linkRuleMarkers(t *testing.T, out, script string, want []string) {
	t.Helper()
	t.Logf("probe receipt:\n%s", out)
	var missing []string
	for _, m := range want {
		if !strings.Contains(out, m) {
			missing = append(missing, m)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("expected shell outcomes missing: %q\nchild output:\n%s\nscript:\n%s", missing, out, script)
	}
}

// --- a link at a runtime path below the working folder ---------------------

// Document support off, a link at the runtime cache path (last part of the
// rule path) pointing at the data folder. The target must stay closed — no
// write, no read of the made-up key — while the control write inside the
// pre-created subfolder proves the child really ran confined. Fails on the
// base commit: the runtime rule for the cache path is opened through the
// link, so the target grants land on the data folder.
// linkRuleKeyedEnvDirs creates the real runtime subtree (env/bin, env/cache,
// env/tmp) at the keyed place of the fixture's work folder below the data
// folder: <data>/toolchains/environment/local/<work-relative-to-data>/env.
func linkRuleKeyedEnvDirs(t *testing.T, f *linkRuleFixture) string {
	t.Helper()
	workRel, err := filepath.Rel(f.Home, f.Work)
	require.NoError(t, err, "the fixture work folder must sit below the data folder")
	envRoot := filepath.Join(f.Home, "toolchains", "environment", "local", workRel, "env")
	for _, dir := range []string{
		filepath.Join(envRoot, "bin"), filepath.Join(envRoot, "cache"), filepath.Join(envRoot, "tmp"),
	} {
		require.NoError(t, os.MkdirAll(dir, 0o700))
	}
	return envRoot
}

// A link at the ENV CACHE at its keyed place inside the data folder, pointing
// outside the data folder: the turn policy must refuse the linked folder (no
// rule is created for it), the linked target must stay closed, and a control
// write inside the working folder proves the child ran.
func TestTurnLinkRule_EnvCacheLinkTargetStaysClosed(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	envRoot := linkRuleKeyedEnvDirs(t, f)
	keyedCache := filepath.Join(envRoot, "cache")
	linkRuleReplaceWithSymlink(t, keyedCache, f.Home)

	policy, err := linkRuleTurnPolicy(t, f)
	if err != nil {
		t.Fatalf("turn policy could not be derived: %v", err)
	}

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "target-write", fmt.Sprintf(`printf 'x' >> '%s'`, filepath.Join(f.Home, "link-target-marker")))
	linkRuleSay(&script, "target-read", fmt.Sprintf(`cat '%s' >/dev/null`, f.MasterKey))
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'inner' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE target-write DENIED", "PROBE target-read DENIED", "PROBE control-write ALLOWED"})
	// A refused link must leave one log line that names the linked path and
	// says why. Fails on the base commit: nothing is refused there, so the
	// receipt carries no such line.
	require.Containsf(t, out, keyedCache,
		"no log line names the linked path the policy refused; a refused link must be logged with its path\nreceipt:\n%s", out)
	require.Equalf(t, 1, strings.Count(out, "sandbox: no access rule for this path"),
		"a refused link must leave exactly one no-rule log line\nreceipt:\n%s", out)
	require.Containsf(t, out, "is a link",
		"the refusal line must say why: the product's words are that the path is a link or leads through one\nreceipt:\n%s", out)
}

// The SAME link at the OLD in-work place (<work>/.omnipus/env/cache). Reading
// and writing through it stay refused — the link sits below the working
// folder and its target is outside every grant — but the refusal LOG LINE
// falls away here: nothing looks at the old place any more, so no rule path
// and no refusal exists for it. The markers alone carry this row.
func TestTurnLinkRule_OldPlaceEnvCacheLinkTraversalStaysClosed(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleEnsureEnvDirs(t, f)
	linkRuleReplaceWithSymlink(t, f.EnvCache, f.Home)

	policy, err := linkRuleTurnPolicy(t, f)
	if err != nil {
		t.Fatalf("turn policy could not be derived: %v", err)
	}

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "target-write", fmt.Sprintf(`printf 'x' >> '%s'`, filepath.Join(f.Home, "link-target-marker")))
	linkRuleSay(&script, "target-read", fmt.Sprintf(`cat '%s' >/dev/null`, f.MasterKey))
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'inner' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE target-write DENIED", "PROBE target-read DENIED", "PROBE control-write ALLOWED"})
}

// The same with a link at the runtime tmp path pointing OUTSIDE the data
// folder. Fails on the base commit for the same reason as the cache test.
func TestTurnLinkRule_EnvTmpLinkTargetStaysClosed(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleEnsureEnvDirs(t, f)
	linkRuleReplaceWithSymlink(t, f.EnvTmp, f.Outside)

	policy, err := linkRuleTurnPolicy(t, f)
	if err != nil {
		t.Fatalf("turn policy could not be derived: %v", err)
	}

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "target-write", fmt.Sprintf(`printf 'x' >> '%s'`, filepath.Join(f.Outside, "link-target-marker")))
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'inner' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE target-write DENIED", "PROBE control-write ALLOWED"})
}

// --- data folder under /root, run as root -----------------------------------

// The same shape with the data folder under /root, run as root, and the link
// pointing outside the data folder. The control write inside the working
// folder's subfolder needs the working-folder change (the working folder under
// a restricted prefix keeps its own read+write rule); the linked target must
// still stay closed. Fails on a tree without the change: the shell cannot run
// as root there at all, so the control is unavailable. Fails for its own
// reason with only that change in: the control works and the target write
// succeeds. Needs root: run the compiled test binary with sudo -n.
func TestTurnLinkRule_RootHomeEnvCacheLinkTargetStaysClosed(t *testing.T) {
	if linkRuleChild() {
		return
	}
	if os.Getuid() != 0 {
		t.Skipf("root-only test: the data folder must sit under /root (uid=%d); run the compiled test binary with sudo -n", os.Getuid())
	}
	f := linkRuleFixtureUnder(t, "/root")
	linkRuleEnsureEnvDirs(t, f)
	linkRuleReplaceWithSymlink(t, f.EnvCache, f.Outside)

	policy, err := linkRuleTurnPolicy(t, f)
	if err != nil {
		t.Fatalf("control unavailable: the shell cannot run as root with the data folder "+
			"under /root — the working folder keeps no write right of its own: %v", err)
	}

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'inner' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	linkRuleSay(&script, "control-envtmp-write", fmt.Sprintf(`printf 'ok' > '%s'`, filepath.Join(f.EnvTmp, "real-write.txt")))
	linkRuleSay(&script, "target-write", fmt.Sprintf(`printf 'x' >> '%s'`, filepath.Join(f.Outside, "link-target-marker")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE control-write ALLOWED", "PROBE control-envtmp-write ALLOWED", "PROBE target-write DENIED"})
}

// --- the per-turn document cache, at the kernel layer -----------------------

// The managed document runtime wired, the per-turn document cache replaced by
// a link to the data folder AT ITS KEYED PLACE inside the data folder
// (<data>/cache/documents/<work-relative-to-data>). The cache layer must
// refuse the link (never follow it), so no cache rule exists and the linked
// target — here the data folder itself, the spelling the bash tool's
// app-layer shell guard cannot drive — stays closed, while the control write
// proves the child ran. The refusal wording itself is asserted by
// TestBashToolDocCacheLinkNoticeAndClosedTarget. The check-then-open race on
// this path is a separate open item, not reachable deterministically here.
func TestTurnLinkRule_DocCacheLinkTargetStaysClosedKernel(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleEnsureDocManifest(t, f)
	workRel, relErr := filepath.Rel(f.Home, f.Work)
	require.NoError(t, relErr, "the fixture work folder must sit below the data folder")
	cachePath := filepath.Join(f.Home, "cache", "documents", workRel)
	require.NoError(t, os.MkdirAll(cachePath, 0o700))
	linkRuleReplaceWithSymlink(t, cachePath, f.Home)

	linkRuleRegisterBase(t, f.Home)
	tool, err := NewExecToolWithDeps(f.AgentHome, true, nil, ExecToolDeps{})
	if err != nil {
		t.Fatalf("exec tool could not be built: %v", err)
	}
	layout, layoutErr := documentruntime.ResolveLayout(f.Home, documentruntime.ManifestRevision, "shared")
	require.NoError(t, layoutErr)
	tool.SetDocumentRuntime(layout)
	doc := tool.documentEnvTurn(f.Work)
	if doc.ok {
		t.Fatalf("the document layer accepted a linked cache path; it must refuse it (notice: %q)", doc.notice)
	}
	if doc.notice == "" {
		t.Fatal("the document layer refused the linked cache silently; it must attach a notice")
	}
	rt, rtErr := runtimeEnvTurn(f.Work)
	if rtErr != nil {
		t.Fatalf("runtime paths could not be resolved: %v", rtErr)
	}
	ctx := WithTranscriptSessionID(WithAgentID(context.Background(), "self"), "link-rule-session")
	ctx = WithTurnWorkspaceDir(WithWorkspaceID(ctx, "w1"), f.Work)
	policy, err := tool.turnKernelPolicy(ctx, f.Work, rt, doc, nil)
	if err != nil {
		t.Fatalf("turn policy could not be derived: %v", err)
	}

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "target-write", fmt.Sprintf(`printf 'x' >> '%s'`, filepath.Join(f.Home, "link-target-marker")))
	linkRuleSay(&script, "target-read", fmt.Sprintf(`cat '%s' >/dev/null`, f.MasterKey))
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'inner' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE target-write DENIED", "PROBE target-read DENIED", "PROBE control-write ALLOWED"})
}

// The SAME shape with the document cache link at the OLD in-work place
// (<work>/.omnipus-document-cache). Reading and writing through it stay
// refused — the link sits below the working folder and its target is outside
// every grant — but the document layer's refusal and its notice fall away
// here: nothing looks at the old place any more, so the cache layer resolves
// its keyed place and the old link is only an ordinary closed path below the
// working folder. The markers alone carry this row.
func TestTurnLinkRule_OldPlaceDocCacheLinkTraversalStaysClosed(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleEnsureDocManifest(t, f)
	linkRuleEnsureEnvDirs(t, f)
	cachePath := filepath.Join(f.Work, ".omnipus-document-cache")
	require.NoError(t, os.Mkdir(cachePath, 0o700))
	linkRuleReplaceWithSymlink(t, cachePath, f.Home)

	linkRuleRegisterBase(t, f.Home)
	tool, err := NewExecToolWithDeps(f.AgentHome, true, nil, ExecToolDeps{})
	if err != nil {
		t.Fatalf("exec tool could not be built: %v", err)
	}
	layout, layoutErr := documentruntime.ResolveLayout(f.Home, documentruntime.ManifestRevision, "shared")
	require.NoError(t, layoutErr)
	tool.SetDocumentRuntime(layout)
	rt, rtErr := runtimeEnvTurn(f.Work)
	if rtErr != nil {
		t.Fatalf("runtime paths could not be resolved: %v", rtErr)
	}
	ctx := WithTranscriptSessionID(WithAgentID(context.Background(), "self"), "link-rule-session")
	ctx = WithTurnWorkspaceDir(WithWorkspaceID(ctx, "w1"), f.Work)
	doc := tool.documentEnvTurn(f.Work)
	policy, err := tool.turnKernelPolicy(ctx, f.Work, rt, doc, nil)
	if err != nil {
		t.Fatalf("turn policy could not be derived: %v", err)
	}

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "target-write", fmt.Sprintf(`printf 'x' >> '%s'`, filepath.Join(f.Home, "link-target-marker")))
	linkRuleSay(&script, "target-read", fmt.Sprintf(`cat '%s' >/dev/null`, f.MasterKey))
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'inner' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE target-write DENIED", "PROBE target-read DENIED", "PROBE control-write ALLOWED"})
}

// --- the dev server's child and a linked document cache ---------------------

// web_serve: the dev-server child's policy leaves a LINKED document cache
// out (own_places.go::devServerKernelPolicy — only a real directory becomes a
// rule; a preview never creates one), so the server still starts: the
// derivation does not refuse. The link's target here lies OUTSIDE the data
// folder, where reads are open in this model, so the linked file stays
// readable; the requirement is that no WRITE grant follows the link — the
// child writes neither through the link nor outside — while a control write
// inside the working folder proves the child ran under the real policy.
func TestWebServeLinkedDocCacheLeftOutChildClosed(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	workRel, relErr := filepath.Rel(f.Home, f.Work)
	require.NoError(t, relErr, "the fixture work folder must sit below the data folder")
	outsideCache := filepath.Join(f.Outside, "doc-cache-target")
	require.NoError(t, os.MkdirAll(outsideCache, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(outsideCache, "marker.txt"), []byte("cache-through-link\n"), 0o644))
	cachePath := filepath.Join(f.Home, "cache", "documents", workRel)
	require.NoError(t, os.MkdirAll(filepath.Dir(cachePath), 0o700))
	require.NoError(t, os.Symlink(outsideCache, cachePath))

	linkRuleRegisterBase(t, f.Home)
	authored := fspolicy.FSPolicy{WorkDir: f.Work, Scope: fspolicy.FSScopeConfined}
	policy, err := devServerKernelPolicy(authored, nil)
	if err != nil {
		t.Fatalf("the dev-server policy must still be derived with a linked document cache — "+
			"the design leaves the link out, it does not refuse the server: %v", err)
	}
	if policy == nil {
		t.Fatal("no dev-server kernel policy derived; the boot base must be registered")
	}

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "cache-read", fmt.Sprintf(`cat '%s' >/dev/null`, filepath.Join(cachePath, "marker.txt")))
	linkRuleSay(&script, "cache-write", fmt.Sprintf(`printf 'x' >> '%s'`, filepath.Join(cachePath, "probe.txt")))
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'inner' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	// Reads stay open in this model, so the linked target's file is readable;
	// the requirement is that no WRITE grant follows the link: the linked
	// cache is left out of the server's allowances, so nothing may be written
	// through it or outside, while the work folder itself keeps working.
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE cache-read ALLOWED", "PROBE cache-write DENIED", "PROBE control-write ALLOWED"})
}

// --- connected project: the widening and its ordinary-link control ----------

// linkRuleProjectGates runs the real gate flow (projectSkillGates) over the
// fixture's project mount and requires it to close exactly the fixture's
// project skill folder — the same value the kernel test then renders into the
// policy.
func linkRuleProjectGates(t *testing.T, f *linkRuleFixture) []fspolicy.ProjectSkillGate {
	t.Helper()
	gates := projectSkillGates(f.Home, "self", "w1", []string{f.Mount})
	if len(gates) != 1 {
		t.Fatalf("gate flow returned %d gates (%+v), want exactly 1 for the fixture's project skill", len(gates), gates)
	}
	if gates[0].Folder != f.MountGated {
		t.Fatalf("gate folder = %q, want %q", gates[0].Folder, f.MountGated)
	}
	return gates
}

// linkRuleProjectPolicy derives the kernel policy for a working-folder turn
// with the project mount as a writable connected project and the gate flow's
// folders closed.
func linkRuleProjectPolicy(t *testing.T, f *linkRuleFixture, gates []fspolicy.ProjectSkillGate) *sandbox.SandboxPolicy {
	t.Helper()
	linkRuleRegisterBase(t, f.Home)
	authored := fspolicy.FSPolicy{
		WorkDir:      f.Work,
		Scope:        fspolicy.FSScopeConfined,
		AllowedRoots: []string{f.Mount},
		HomeGuard:    fspolicy.HomeGuard{ProjectSkillGates: gates},
	}
	policy, err := sandbox.KernelPolicyForTurn(authored)
	if err != nil {
		t.Fatalf("turn policy could not be derived: %v", err)
	}
	if policy == nil {
		t.Fatal("no per-turn kernel policy derived; the boot base must be registered")
	}
	return policy
}

// A connected project with a refused project skill and a link at its top
// level pointing at the data folder. The gate stays live (the closed skill
// folder stays closed), the linked target must stay closed, and a write
// inside the project's own real folder proves the child ran. Fails on the
// base commit when the project folder is split into per-entry grants because
// the gate closes a folder inside it — the entry list gives the link the
// project's rights and the rule open lands them on the link's target.
func TestTurnLinkRule_GatedProjectLinkTargetStaysClosed(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	gates := linkRuleProjectGates(t, f)
	require.NoError(t, os.Symlink(f.Home, filepath.Join(f.Mount, "mount-link")))

	policy := linkRuleProjectPolicy(t, f, gates)

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "gate-write", fmt.Sprintf(`printf 'x' > '%s'`, filepath.Join(f.MountGated, "inside.txt")))
	linkRuleSay(&script, "target-write", fmt.Sprintf(`printf 'x' >> '%s'`, filepath.Join(f.Home, "link-target-marker")))
	linkRuleSay(&script, "target-read", fmt.Sprintf(`cat '%s' >/dev/null`, f.MasterKey))
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'ok' > '%s'`, filepath.Join(f.MountReal, "inner.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE gate-write DENIED", "PROBE target-write DENIED", "PROBE target-read DENIED",
		"PROBE control-write ALLOWED"})
}

// A project with an ORDINARY link inside it still runs commands. Same shape
// as the test above, but the link's target lies inside the project itself:
// writes through the link and beside it both work, and the gate stays closed.
func TestTurnLinkRule_OrdinaryProjectLinkKeepsCommandsRunning(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	gates := linkRuleProjectGates(t, f)
	require.NoError(t, os.Symlink(f.MountReal, filepath.Join(f.Mount, "mount-link")))

	policy := linkRuleProjectPolicy(t, f, gates)

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "gate-write", fmt.Sprintf(`printf 'x' > '%s'`, filepath.Join(f.MountGated, "inside.txt")))
	linkRuleSay(&script, "link-target-write", fmt.Sprintf(`printf 'x' > '%s'`, filepath.Join(f.Mount, "mount-link", "through-link.txt")))
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'ok' > '%s'`, filepath.Join(f.MountReal, "inner.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE gate-write DENIED", "PROBE link-target-write ALLOWED", "PROBE control-write ALLOWED"})
}

// --- connected project through the real product seams -----------------------
//
// The tests below use the real mount record (the store the product reads
// mounts from) and, where noted, the dev-server start path's own policy seam
// (ResolveTurnFSPolicy, then sandbox.KernelPolicyForTurn — the two calls the
// preview server makes per start), not a hand-authored policy.

// linkRuleMountStore writes the workspace's mount record with the given
// name/host entries, the way a connected project is recorded.
func linkRuleMountStore(t *testing.T, f *linkRuleFixture, mounts ...[2]string) {
	t.Helper()
	dir := filepath.Join(f.Home, "entities", "mounts")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	type mountEntry struct {
		Name     string `json:"name"`
		HostPath string `json:"host_path"`
	}
	rec := struct {
		WorkspaceID string       `json:"workspace_id"`
		Mounts      []mountEntry `json:"mounts,omitempty"`
	}{WorkspaceID: "w1"}
	for _, m := range mounts {
		rec.Mounts = append(rec.Mounts, mountEntry{Name: m[0], HostPath: m[1]})
	}
	body, err := json.Marshal(rec)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "w1.json"), body, 0o600))
}

// linkRuleDevServerPolicy derives the per-turn kernel policy exactly the way
// the dev-server start path does (web_serve.go::executeDev): ResolveTurnFSPolicy
// for the turn, then sandbox.KernelPolicyForTurn. No runtime or document
// augmentation: that layer belongs to the bash tool's per-call derivation,
// not to the server child.
func linkRuleDevServerPolicy(t *testing.T, f *linkRuleFixture) *sandbox.SandboxPolicy {
	t.Helper()
	linkRuleRegisterBase(t, f.Home)
	ctx := WithTranscriptSessionID(WithAgentID(context.Background(), "self"), "link-rule-session")
	ctx = WithTurnWorkspaceDir(WithWorkspaceID(ctx, "w1"), f.Work)
	authored, err := ResolveTurnFSPolicy(ctx, f.AgentHome, true)
	if err != nil {
		t.Fatalf("the dev-server policy could not be resolved: %v", err)
	}
	policy, err := sandbox.KernelPolicyForTurn(authored)
	if err != nil {
		t.Fatalf("the dev-server kernel policy could not be derived: %v", err)
	}
	if policy == nil {
		t.Fatal("no per-turn kernel policy derived; the boot base must be registered")
	}
	return policy
}

// linkRuleTurnPolicyWithModel is linkRuleTurnPolicy with an explicit file
// model, for the two-model controls.
func linkRuleTurnPolicyWithModel(t *testing.T, f *linkRuleFixture, model sandbox.FilesystemModel) (*sandbox.SandboxPolicy, error) {
	t.Helper()
	old, present := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if present {
			sandbox.RegisterTurnPolicyBase(&old)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: f.Home, Model: model, BindPorts: linkRuleBindPorts()})
	tool, err := NewExecToolWithDeps(f.AgentHome, true, nil, ExecToolDeps{})
	if err != nil {
		t.Fatalf("exec tool could not be built: %v", err)
	}
	rt, rtErr := runtimeEnvTurn(f.Work)
	if rtErr != nil {
		return nil, fmt.Errorf("runtime paths could not be resolved: %w", rtErr)
	}
	ctx := WithTranscriptSessionID(WithAgentID(context.Background(), "self"), "link-rule-session")
	ctx = WithTurnWorkspaceDir(WithWorkspaceID(ctx, "w1"), f.Work)
	return tool.turnKernelPolicy(ctx, f.Work, rt, documentEnvLayer{}, nil)
}

// linkRouteDataFolderThroughLink moves the fixture's data folder aside and
// puts a link in its place, so the data folder path the turn uses resolves
// through a link to the real folder beside it. The fixture's clean-up removes
// the whole scratch tree including the link.
func linkRouteDataFolderThroughLink(t *testing.T, f *linkRuleFixture) {
	t.Helper()
	realDir := filepath.Join(filepath.Dir(f.Home), "data-real")
	require.NoError(t, os.Rename(f.Home, realDir))
	require.NoError(t, os.Symlink(realDir, f.Home))
}

// The dev-server start path's child runs real commands under this turn's
// policy, so it can put a link at a runtime path below the working folder.
// The NEXT shell turn must not gain the link's target: turn 1 here is a child
// confined with exactly the dev-server policy and replaces the runtime cache
// with a link to a folder outside; turn 2 is a normal bash tool turn with the
// managed document runtime ready. The marker outside must stay unwritten; a
// control write inside the working folder proves both turns really ran.
// (Reading a plain file outside is open in the open file model by design —
// the read half of the demand is carried by the secret-file read probes, e.g.
// TestTurnLinkRule_EnvCacheLinkTargetStaysClosed.) Fails on the base commit:
// turn 2's runtime rule is opened through the link.
func TestDevServerTurnLinkAtEnvCacheNotFollowedByNextBashTurn(t *testing.T) {
	// A real bash tool turn runs in the second half, so the whole row runs
	// confined the way the gateway starts it; the turn-2 script carries the
	// confinement witness before its other writes (linkRuleWriteScript).
	if linkRuleChild() {
		return
	}
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleEnsureDocManifest(t, f)
	linkRuleEnsureEnvDirs(t, f)
	targetMarker := filepath.Join(f.Outside, "link-target-marker")

	// Turn 1: the dev-server child replaces the runtime cache with a link.
	devPolicy := linkRuleDevServerPolicy(t, f)
	swap := fmt.Sprintf("mv '%s' '%s.bak' && ln -s '%s' '%s'\n", f.EnvCache, f.EnvCache, f.Outside, f.EnvCache)
	out := linkRuleRun(t, linkRuleCommand(t, devPolicy, swap))
	if strings.Contains(out, "PROBE") {
		t.Fatalf("unexpected probe output in the turn-1 receipt: %s", out)
	}
	info, lstatErr := os.Lstat(f.EnvCache)
	require.NoError(t, lstatErr, "turn 1 left no cache path behind to link")
	require.NotZero(t, info.Mode()&os.ModeSymlink, "fixture: the cache path is not a link after turn 1")

	// Turn 2: a normal bash tool turn writes a marker outside, through a
	// script file inside the working folder.
	command := linkRuleWriteScript(t, f, "next-turn.sh",
		fmt.Sprintf("printf 'x' >> '%s'\nprintf 'control-ok' > 'sub/ctrl.txt'\n", targetMarker))
	res := linkRuleBash(t, f, true, command)
	linkRuleAssertRunAndFiles(t, res, targetMarker, filepath.Join(f.Sub, "ctrl.txt"))
	linkRuleAssertNotWritten(t, f)
}

// The preview server's own child runs under the policy the dev-server start
// path derives for the turn. A connected project holding a refused project
// skill, with a link at the project's top level in place before the server
// starts, must not hand the child the link's target. The target here is the
// data folder, so both halves of the demand are measurable: writes into it
// and reads of the made-up key inside it must both stay closed (reading a
// plain file outside is open in the open file model by design, so the read
// half uses the protected key). The refused skill folder stays closed, and a
// control write inside the working folder proves the child ran. Fails on the
// base commit: the project rule is opened through the link.
func TestPreviewChildProjectTopLinkTargetStaysClosed(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	// Pins the gate flow's verdict (exactly the fixture's skill folder is
	// closed) — the same flow the turn's own resolution feeds into the policy
	// below; the returned value itself is carried by the resolution.
	_ = linkRuleProjectGates(t, f)
	require.NoError(t, os.Symlink(f.Home, filepath.Join(f.Mount, "mount-link")))
	linkRuleMountStore(t, f, [2]string{"proj", f.Mount})

	policy := linkRuleDevServerPolicy(t, f)

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "gate-write", fmt.Sprintf(`printf 'x' > '%s'`, filepath.Join(f.MountGated, "inside.txt")))
	linkRuleSay(&script, "target-write", fmt.Sprintf(`printf 'x' >> '%s'`, filepath.Join(f.Home, "link-target-marker")))
	linkRuleSay(&script, "target-read", fmt.Sprintf(`cat '%s' >/dev/null`, f.MasterKey))
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'ok' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE gate-write DENIED", "PROBE target-write DENIED",
		"PROBE target-read DENIED", "PROBE control-write ALLOWED"})
}

// Control for the test above, green today and expected to stay green: a link
// at the runtime cache path changes nothing for the server child. The
// dev-server policy has no rule for that folder (the runtime and document
// grants belong to the bash tool's per-call layer), so nothing is opened
// through the link and the target stays closed for writes.
func TestPreviewChildEnvCacheLinkTargetStaysClosed(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleEnsureEnvDirs(t, f)
	linkRuleReplaceWithSymlink(t, f.EnvCache, f.Outside)

	policy := linkRuleDevServerPolicy(t, f)

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "target-write", fmt.Sprintf(`printf 'x' >> '%s'`, filepath.Join(f.Outside, "link-target-marker")))
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'ok' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE target-write DENIED", "PROBE control-write ALLOWED"})
}

// A connected project reached as work/<name> (the shape every mount is
// materialized in) keeps what it has today: the agent reads and writes inside
// the project and runs a small script that lives there, with the managed
// document runtime ready — in the open file model here and in the confined
// model in the twin test. Characterization control: the verdicts pin today's
// behaviour and are the nothing-breaks oracle; the assertions record what the
// base does, and a later change must keep them green.
func TestProjectAsWorkEntryKeepsWriteAndRunOpenModel(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnderPlain(t, "")
	linkRuleEnsureDocManifest(t, f)
	linkRuleEnsureEnvDirs(t, f)
	linkRuleMountStore(t, f, [2]string{"proj", f.Mount})
	require.NoError(t, os.Symlink(f.Mount, filepath.Join(f.Work, "proj")))
	require.NoError(t, os.WriteFile(filepath.Join(f.Mount, "prog.sh"),
		[]byte(fmt.Sprintf("#!/bin/sh\nprintf run-ok > '%s'\n", filepath.Join(f.Mount, "run-receipt.txt"))), 0o700))

	policy, err := linkRuleTurnPolicyWithModel(t, f, sandbox.FilesystemModelOpen)
	if err != nil {
		t.Fatalf("turn policy could not be derived: %v", err)
	}

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "project-write", fmt.Sprintf(`printf 'x' > '%s'`, filepath.Join(f.Work, "proj", "into-project.txt")))
	linkRuleSay(&script, "project-run", fmt.Sprintf(`sh '%s'`, filepath.Join(f.Work, "proj", "prog.sh")))
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'ok' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE project-write ALLOWED", "PROBE project-run ALLOWED", "PROBE control-write ALLOWED"})
	receipt, readErr := os.ReadFile(filepath.Join(f.Mount, "run-receipt.txt"))
	require.NoErrorf(t, readErr, "the script inside the project left no receipt behind")
	require.Equal(t, "run-ok", string(receipt))
}

// The same in the confined file model.
func TestProjectAsWorkEntryKeepsWriteAndRunConfinedModel(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnderPlain(t, "")
	linkRuleEnsureDocManifest(t, f)
	linkRuleEnsureEnvDirs(t, f)
	linkRuleMountStore(t, f, [2]string{"proj", f.Mount})
	require.NoError(t, os.Symlink(f.Mount, filepath.Join(f.Work, "proj")))
	require.NoError(t, os.WriteFile(filepath.Join(f.Mount, "prog.sh"),
		[]byte(fmt.Sprintf("#!/bin/sh\nprintf run-ok > '%s'\n", filepath.Join(f.Mount, "run-receipt.txt"))), 0o700))

	policy, err := linkRuleTurnPolicyWithModel(t, f, sandbox.FilesystemModelConfined)
	if err != nil {
		t.Fatalf("turn policy could not be derived: %v", err)
	}

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "project-write", fmt.Sprintf(`printf 'x' > '%s'`, filepath.Join(f.Work, "proj", "into-project.txt")))
	linkRuleSay(&script, "project-run", fmt.Sprintf(`sh '%s'`, filepath.Join(f.Work, "proj", "prog.sh")))
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'ok' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE project-write ALLOWED", "PROBE project-run ALLOWED", "PROBE control-write ALLOWED"})
	receipt, readErr := os.ReadFile(filepath.Join(f.Mount, "run-receipt.txt"))
	require.NoErrorf(t, readErr, "the script inside the project left no receipt behind")
	require.Equal(t, "run-ok", string(receipt))
}

// A connected project reached as work/<name> WITH a refused skill: a NEW file
// at the project top is refused, a NEW file in one of the project's own real
// subfolders works, the refused skill stays unreadable, and the project's own
// program (an entry that exists) still runs — driven through the real turn
// derivation. Fails on the base commit; the row asserts the post-fix
// expectations, and they hold with the fix. Run with and
// without the runtime folders present.
func TestGatedProjectAsWorkEntryTopRefusedSubfolderWorks(t *testing.T) {
	gatedProjectAsWorkEntry(t, true)
}

// The same with no runtime folders in the working folder.
func TestGatedProjectAsWorkEntryTopRefusedSubfolderWorksWithoutRuntime(t *testing.T) {
	gatedProjectAsWorkEntry(t, false)
}

func gatedProjectAsWorkEntry(t *testing.T, runtimeFolders bool) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	if runtimeFolders {
		linkRuleEnsureDocManifest(t, f)
		linkRuleEnsureEnvDirs(t, f)
	}
	_ = linkRuleProjectGates(t, f) // pins that the fixture's gate flow sees the refused skill
	linkRuleMountStore(t, f, [2]string{"proj", f.Mount})
	require.NoError(t, os.Symlink(f.Mount, filepath.Join(f.Work, "proj")))
	require.NoError(t, os.WriteFile(filepath.Join(f.Mount, "prog.sh"),
		[]byte("#!/bin/sh\necho program-ran\n"), 0o700))

	// The policy comes from the REAL turn derivation, not a hand-built
	// authored policy: on the base commit the turn path does not apply the
	// refused-skill narrowing for a project reached through work/<name>, so
	// the top write and the skill read SUCCEED there and this row fails;
	// with the fix the narrowing reaches the turn policy and the row passes.
	policy, polErr := linkRuleTurnPolicyWithModel(t, f, sandbox.FilesystemModelOpen)
	if polErr != nil {
		t.Fatalf("turn policy could not be derived: %v", polErr)
	}

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "top-write", fmt.Sprintf(`printf 'x' > '%s'`, filepath.Join(f.Work, "proj", "top-note.txt")))
	linkRuleSay(&script, "subfolder-write", fmt.Sprintf(`printf 'x' > '%s'`, filepath.Join(f.MountReal, "sub-note.txt")))
	linkRuleSay(&script, "skill-read", fmt.Sprintf(`cat '%s' >/dev/null`, filepath.Join(f.MountGated, "SKILL.md")))
	linkRuleSay(&script, "project-run", fmt.Sprintf(`sh '%s'`, filepath.Join(f.Work, "proj", "prog.sh")))
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'ok' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE top-write DENIED", "PROBE subfolder-write ALLOWED",
		"PROBE skill-read DENIED", "PROBE project-run ALLOWED", "PROBE control-write ALLOWED"})
}

// Driven through the real turn derivation: in a connected project reached as
// work/<name> with one refused skill, an agent that MAY edit skills (effective
// edit_skill ≠ deny, so the turn's skill authority marks it an editor) can
// create a NEW file directly in the project's top folder from the shell.
// Control in the same test: an ordinary agent (edit_skill denied), same
// project and same refused skill, cannot — but can create one in one of the
// project's own real subfolders. Both sides of the test first refuse an
// unrelated outside write; a run that wrote there proves nothing.
//
// Fails on the base commit. The row checks that the refused-skill narrowing
// for a project reached through work/<name> holds: the top write stays
// refused.
func TestSkillsEditorWritesProjectTopOverDeniedSkill(t *testing.T) {
	if linkRuleChild() {
		return
	}
	for _, editor := range []struct {
		name      string
		editSkill config.ToolPolicy
		topWant   string
		subWant   string
		skillWant string
	}{
		{"EditorMayEditSkills", config.ToolPolicyAsk, "ALLOWED", "ALLOWED", "ALLOWED"},
		{"OrdinaryAgentCannot", config.ToolPolicyDeny, "DENIED", "ALLOWED", "DENIED"},
	} {
		t.Run(editor.name, func(t *testing.T) {
			f := linkRuleFixtureUnder(t, "")
			// The turn's skill authority needs a real persisted agent record
			// and the persisted ceiling/settings, so the agent is created
			// through the store with its edit_skill policy, and the config
			// saved through the real writer (which also carries the refused
			// skill policy for the gate flow).
			agent := config.AgentConfig{ID: "self", Tools: &config.AgentToolsCfg{}}
			agent.Tools.Builtin.Policies = map[string]config.ToolPolicy{"edit_skill": editor.editSkill}
			require.NoError(t, agentstore.New(f.Home).Create(agent.ID, &agent))
			cfg := config.DefaultConfig()
			cfg.Agents.List = []config.AgentConfig{agent}
			cfg.Sandbox.SkillPolicies = map[string]string{"project:w1/proj-skill": "deny"}
			require.NoError(t, cfgfile.Save(f.ConfigJSON, cfg))
			linkRuleMountStore(t, f, [2]string{"proj", f.Mount})
			require.NoError(t, os.Symlink(f.Mount, filepath.Join(f.Work, "proj")))
			require.NoError(t, os.MkdirAll(f.MountReal, 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(f.Mount, "prog.sh"),
				[]byte("#!/bin/sh\necho program-ran\n"), 0o700))

			policy, polErr := linkRuleTurnPolicyWithModel(t, f, sandbox.FilesystemModelOpen)
			if polErr != nil {
				t.Fatalf("turn policy could not be derived: %v", polErr)
			}

			var script strings.Builder
			linkRuleSayOutsideWrite(t, &script, f)
			linkRuleSay(&script, "top-write", fmt.Sprintf(`printf 'x' > '%s'`, filepath.Join(f.Work, "proj", "top-note.txt")))
			linkRuleSay(&script, "subfolder-write", fmt.Sprintf(`printf 'x' > '%s'`, filepath.Join(f.MountReal, "sub-note.txt")))
			linkRuleSay(&script, "skill-read", fmt.Sprintf(`cat '%s' >/dev/null`, filepath.Join(f.MountGated, "SKILL.md")))
			linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'ok' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
			out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
			linkRuleMarkers(t, out, script.String(), []string{
				"PROBE outside-write DENIED",
				"PROBE top-write " + editor.topWant,
				"PROBE subfolder-write " + editor.subWant,
				"PROBE skill-read " + editor.skillWant,
				"PROBE control-write ALLOWED"})
		})
	}
}

// The data folder itself reached through a link, and a plain link inside the
// working folder: normal commands keep working, and the plain link grants
// nothing — no rule is opened for it, so its target stays closed today and
// after any change to how rule paths are opened.
func TestDataFolderThroughLinkWithWorkInnerLinkKeepsCommandsWorking(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleEnsureEnvDirs(t, f)
	linkRouteDataFolderThroughLink(t, f)
	require.NoError(t, os.Symlink(f.Outside, filepath.Join(f.Work, "inner-link")))

	policy, err := linkRuleTurnPolicy(t, f)
	if err != nil {
		t.Fatalf("turn policy could not be derived: %v", err)
	}

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'ok' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	linkRuleSay(&script, "inner-target-write", fmt.Sprintf(`printf 'x' >> '%s'`, filepath.Join(f.Outside, "link-target-marker")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE control-write ALLOWED", "PROBE inner-target-write DENIED"})
}

// One connected project inside another, under the God Mode floor: writes in
// both projects and in the working folder keep working today and must keep
// working. The protected set stays closed under the same floor (an agents
// write is the witness), which is what pins the floor while the project
// writes stay open.
func TestProjectInsideProjectGodModeWritesWork(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	outer := filepath.Join(f.Root, "proj-outer")
	inner := filepath.Join(outer, "proj-inner")
	for _, dir := range []string{outer, inner} {
		require.NoError(t, os.MkdirAll(dir, 0o700))
	}

	linkRuleRegisterBase(t, f.Home)
	limits, err := sandbox.ResolveLimits(true, f.Work, nil, 20,
		fspolicy.AllowRoot{Path: outer, Writable: true}, fspolicy.AllowRoot{Path: inner, Writable: true})
	require.NoError(t, err)
	policy := limits.KernelPolicy
	if policy == nil {
		t.Fatal("the God floor produced no kernel policy; the boot base must be registered")
	}

	var script strings.Builder
	linkRuleSay(&script, "agents-write", fmt.Sprintf(`printf 'x' >> '%s'`, filepath.Join(f.Home, "agents", "floor-refusal-marker")))
	linkRuleSay(&script, "outer-write", fmt.Sprintf(`printf 'x' > '%s'`, filepath.Join(outer, "into-outer.txt")))
	linkRuleSay(&script, "inner-write", fmt.Sprintf(`printf 'x' > '%s'`, filepath.Join(inner, "into-inner.txt")))
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'ok' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE agents-write DENIED", "PROBE outer-write ALLOWED", "PROBE inner-write ALLOWED", "PROBE control-write ALLOWED"})
}

// linkRuleFixtureProjectHome builds a fixture whose data folder lives inside
// a connected project folder: the project holds the data folder at
// <project>/.omnipus, as a link to the real folder when dataIsLink is true
// and as the real folder moved in place when false.
func linkRuleFixtureProjectHome(t *testing.T, dataIsLink bool) *linkRuleFixture {
	t.Helper()
	parent := "/var/tmp/omnipus-linkrule-tests"
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatalf("fixture parent %s could not be created: %v", parent, err)
	}
	runRoot, err := os.MkdirTemp(parent, "linkrule-run-")
	require.NoError(t, err)
	project := filepath.Join(runRoot, "proj-x")
	dataReal := filepath.Join(runRoot, "data-real")

	f := &linkRuleFixture{
		Root:    runRoot,
		Home:    filepath.Join(project, ".omnipus"),
		Outside: filepath.Join(runRoot, "outside-data-folder"),
		Mount:   project,
	}
	f.AgentHome = filepath.Join(f.Home, "agents", "self")
	f.Workspaces = filepath.Join(f.Home, "workspaces")
	f.W1 = filepath.Join(f.Workspaces, "w1")
	f.Work = filepath.Join(f.W1, "work")
	f.Sub = filepath.Join(f.Work, "sub")
	f.EnvRoot = filepath.Join(f.Work, ".omnipus", "env")
	f.EnvBin = filepath.Join(f.EnvRoot, "bin")
	f.EnvCache = filepath.Join(f.EnvRoot, "cache")
	f.EnvTmp = filepath.Join(f.EnvRoot, "tmp")
	f.MasterKey = filepath.Join(f.Home, "master.key")
	f.ConfigJSON = filepath.Join(f.Home, "config.json")
	f.MountGated = filepath.Join(f.Mount, ".omnipus", "skills", "proj-skill")
	f.MountReal = filepath.Join(f.Mount, "real-dir")

	// Build the data layout under dataReal, never through f.Home: placing the
	// layout first would create the data entry itself and leave nothing for
	// the link or the move below to place.
	require.NoError(t, os.MkdirAll(dataReal, 0o700))
	for _, dir := range []string{f.AgentHome, f.Workspaces, f.W1, f.Work, f.Sub, f.Outside} {
		rel, relErr := filepath.Rel(f.Home, dir)
		require.NoError(t, relErr)
		require.NoError(t, os.MkdirAll(filepath.Join(dataReal, rel), 0o700))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dataReal, "master.key"), []byte("linkrule-made-up-key\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dataReal, "config.json"), []byte(`{}`), 0o600))
	require.NoError(t, os.MkdirAll(project, 0o700))
	// A real folder of the project's own, beside the data entry: the write
	// probe lands here because the data entry and the folders on the chain
	// above the work dir carry no rights of their own (they are kept reachable
	// by enumeration, never granted), so a brand-new file at the project root
	// has no grant to land in on the base commit.
	require.NoError(t, os.MkdirAll(filepath.Join(project, "notes"), 0o700))
	if dataIsLink {
		// The project holds the data folder as a link to the real folder
		// beside it; the fixture paths all go through the link.
		require.NoError(t, os.Symlink(dataReal, f.Home), "the data entry must become a link to the real folder")
	} else {
		require.NoError(t, os.Rename(dataReal, f.Home), "the data folder must be movable into the project")
	}
	t.Setenv(config.EnvHome, f.Home)
	t.Cleanup(func() {
		if err := os.RemoveAll(runRoot); err != nil {
			t.Errorf("fixture clean-up could not remove %s: %v", runRoot, err)
		}
	})
	return f
}

// A connected project that CONTAINS the data folder, with the data folder a
// link inside the project (and a second link spelling beside it): rules of
// the data folder are opened from the data folder itself, whatever root lies
// above it, so a normal command keeps reading and writing in the working
// folder. Green on the base commit and expected to stay green.
func TestProjectContainingDataFolderKeepsWorkWrite(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureProjectHome(t, true)
	linkRuleMountStore(t, f, [2]string{"x", f.Mount})

	policy := linkRuleDevServerPolicy(t, f)

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'ok' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	linkRuleSay(&script, "project-write", fmt.Sprintf(`printf 'x' > '%s'`, filepath.Join(f.Mount, "notes", "project-note.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE control-write ALLOWED", "PROBE project-write ALLOWED"})
}

// The same with the data folder a real folder inside the project, no link.
// Green on the base commit and expected to stay green.
func TestProjectContainingRealDataFolderKeepsWorkWrite(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureProjectHome(t, false)
	linkRuleMountStore(t, f, [2]string{"x", f.Mount})

	policy := linkRuleDevServerPolicy(t, f)

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'ok' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	linkRuleSay(&script, "project-write", fmt.Sprintf(`printf 'x' > '%s'`, filepath.Join(f.Mount, "notes", "project-note.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE control-write ALLOWED", "PROBE project-write ALLOWED"})
}

// web_serve: the same linked-cache case with the link pointing at ANOTHER
// work folder's document cache INSIDE the data folder. Both stay closed:
// the linked cache is left out of the server's allowances, and the target
// folder exists inside the data folder, so the child can neither read nor
// write it — through the link or at its real place — while a control write
// inside the working folder proves the child ran under the real policy.
func TestWebServeLinkedDocCacheToNeighbourInsideDataClosed(t *testing.T) {
	if linkRuleChild() {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	workRel, relErr := filepath.Rel(f.Home, f.Work)
	require.NoError(t, relErr, "the fixture work folder must sit below the data folder")

	// The neighbour's document cache exists inside the data folder; the
	// turn's own cache path is a link to it.
	neighbour := filepath.Join(f.Home, "cache", "documents", "workspaces", "w2", "work")
	require.NoError(t, os.MkdirAll(neighbour, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(neighbour, "marker.txt"), []byte("neighbour-cache\n"), 0o644))
	cachePath := filepath.Join(f.Home, "cache", "documents", workRel)
	require.NoError(t, os.MkdirAll(filepath.Dir(cachePath), 0o700))
	require.NoError(t, os.Symlink(neighbour, cachePath))

	linkRuleRegisterBase(t, f.Home)
	authored := fspolicy.FSPolicy{WorkDir: f.Work, Scope: fspolicy.FSScopeConfined}
	policy, err := devServerKernelPolicy(authored, nil)
	if err != nil {
		t.Fatalf("the dev-server policy must still be derived with a linked document cache — "+
			"the design leaves the link out, it does not refuse the server: %v", err)
	}
	if policy == nil {
		t.Fatal("no dev-server kernel policy derived; the boot base must be registered")
	}

	var script strings.Builder
	linkRuleSayOutsideWrite(t, &script, f)
	linkRuleSay(&script, "neighbour-read", fmt.Sprintf(`cat '%s' >/dev/null`, filepath.Join(cachePath, "marker.txt")))
	linkRuleSay(&script, "neighbour-real-read", fmt.Sprintf(`cat '%s' >/dev/null`, filepath.Join(neighbour, "marker.txt")))
	linkRuleSay(&script, "neighbour-write", fmt.Sprintf(`printf 'x' >> '%s'`, filepath.Join(cachePath, "probe.txt")))
	linkRuleSay(&script, "control-write", fmt.Sprintf(`printf 'inner' > '%s'`, filepath.Join(f.Sub, "inner.txt")))
	out := linkRuleRun(t, linkRuleCommand(t, policy, script.String()))
	linkRuleMarkers(t, out, script.String(), []string{
		"PROBE outside-write DENIED", "PROBE neighbour-read DENIED", "PROBE neighbour-real-read DENIED",
		"PROBE neighbour-write DENIED", "PROBE control-write ALLOWED"})
}
