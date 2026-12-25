//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

// Real-kernel probes for the turn's working folder: each test derives the
// policy through the product seam (RegisterTurnPolicyBase +
// KernelPolicyForTurn, or ResolveLimits for the God floor), hands it to a
// re-exec'd child that restricts a real OS thread with it, and drives a real
// /bin/sh inside the confinement.
//
// Shapes under test (scope: the working folder's TOP level stays as it is
// today — creating new entries there is out of scope here; these cases demand
// exactly the writes a normal install allows today, measured on the base
// commit: inside a pre-created subfolder of the working folder, inside the
// per-turn document cache, into an existing file at the top of the working
// folder, and a real git clone INTO the pre-created subfolder):
//   - a data folder in a temp folder (every install), with the per-turn
//     document cache inside the working folder;
//   - the same with an installed workspace program folder in place of the cache;
//   - the same on the God floor;
//   - the same with the data folder under /root, as root (root-only cases skip
//     with a clear message when not root; every case skips when the kernel
//     sandbox is unavailable in the child);
//   - the refusal matrix: the data folder, config.json, master.key,
//     workspaces/, the workspace folder above the working folder, another
//     workspace, the working folder itself (rename) and a shared program
//     folder stay closed, while a write INSIDE a pre-created subfolder of the
//     working folder stays open as the positive control.
//
// The probe cleans up its own fixture folders with t.Cleanup (temp parents
// and /root ones alike); folders earlier runs left behind are not touched.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/gob"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

const workdirProbeChildArg = "--workdir-probe-child"

type workdirProbeFixture struct {
	Home, AgentHome, Workspaces, W1, Work, W2, AgentsOther string
	ConfigJSON, MasterKey                                  string
	Cache, EnvRoot, DocPrefix, SharedGen, Source           string
}

func mkdirTempUnder(t *testing.T, parent, pattern string) string {
	t.Helper()
	if parent == "" {
		parent = t.TempDir()
	}
	dir, err := os.MkdirTemp(parent, pattern)
	if err != nil {
		t.Fatalf("mkdir temp under %s: %v", parent, err)
	}
	return dir
}

func workdirProbeFixtureUnder(t *testing.T, parent string) *workdirProbeFixture {
	t.Helper()
	home := mkdirTempUnder(t, parent, "omnipus-probe-data")
	f := &workdirProbeFixture{
		Home:        home,
		AgentHome:   filepath.Join(home, "agents", "self"),
		Workspaces:  filepath.Join(home, "workspaces"),
		W1:          filepath.Join(home, "workspaces", "w1"),
		W2:          filepath.Join(home, "workspaces", "w2"),
		AgentsOther: filepath.Join(home, "agents", "other"),
	}
	f.Work = filepath.Join(f.W1, "work")
	f.Cache = filepath.Join(f.Work, ".omnipus-document-cache")
	f.EnvRoot = filepath.Join(f.Work, ".omnipus", "env")
	f.DocPrefix = filepath.Join(home, "toolchains", "documents", "9a72262121d67efd465dc1a2575a642f81a6b685")
	f.SharedGen = filepath.Join(home, "toolchains", "environment", "shared", "gen-fixed")
	f.ConfigJSON = filepath.Join(home, "config.json")
	f.MasterKey = filepath.Join(home, "master.key")

	for _, dir := range []string{
		f.AgentHome, f.Workspaces, f.W1, f.Work, f.W2, f.AgentsOther,
		f.Cache, f.EnvRoot, f.DocPrefix, f.SharedGen,
		filepath.Join(f.Work, "sub"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{f.ConfigJSON, f.MasterKey, filepath.Join(f.AgentsOther, "SOUL.md"),
		filepath.Join(f.Work, "existing.txt")} {
		if err := os.WriteFile(file, []byte("probe-secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The installed workspace program folder carries its own payload file —
	// in production the folder holds the installed programs, it is not empty.
	if err := os.WriteFile(filepath.Join(f.EnvRoot, "tool"), []byte("env-tool-v1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	f.Source = mkdirTempUnder(t, parent, "omnipus-probe-source")
	init := exec.Command("git", "init", "-q", f.Source)
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("environment: local source repository could not be created (git init): %v: %s", err, out)
	}
	// Cleaning up this test's own freshly created folders is allowed and
	// wanted (review 3), including under /root. Leftovers from earlier runs
	// stay where they are.
	t.Cleanup(func() {
		if err := os.RemoveAll(home); err != nil {
			t.Errorf("probe fixture clean-up could not remove %s: %v", home, err)
		}
		if err := os.RemoveAll(f.Source); err != nil {
			t.Errorf("probe fixture clean-up could not remove %s: %v", f.Source, err)
		}
	})
	return f
}

func registerWorkdirProbeBase(t *testing.T, home string) {
	t.Helper()
	old, present := RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if present {
			RegisterTurnPolicyBase(&old)
		} else {
			RegisterTurnPolicyBase(nil)
		}
	})
	RegisterTurnPolicyBase(&TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen})
}

// workdirProbeAllowRoots is the production runtime shape: the document prefix
// and a shared program folder (both outside the working folder), plus kind's
// root inside it — "cache" (writable, like the per-turn cache) or "env" (the
// installed workspace program folder, read+execute).
func workdirProbeAllowRoots(f *workdirProbeFixture, kind string) []fspolicy.AllowRoot {
	roots := []fspolicy.AllowRoot{
		{Path: f.DocPrefix, Writable: false},
		{Path: f.SharedGen, Writable: false},
	}
	switch kind {
	case "cache":
		roots = append(roots, fspolicy.AllowRoot{Path: f.Cache, Writable: true})
	case "env":
		roots = append(roots, fspolicy.AllowRoot{Path: f.EnvRoot, Writable: false})
	}
	return roots
}

func workdirProbeTurnPolicy(t *testing.T, f *workdirProbeFixture, kind string) *SandboxPolicy {
	t.Helper()
	registerWorkdirProbeBase(t, f.Home)
	authored, err := fspolicy.EffectiveFSPolicy(context.Background(), f.AgentHome, f.Work, true, f.Home, "self", "w1")
	if err != nil {
		t.Fatal(err)
	}
	policy, err := KernelPolicyForTurn(authored, workdirProbeAllowRoots(f, kind)...)
	if err != nil {
		t.Fatal(err)
	}
	if policy == nil {
		t.Fatal("no per-turn kernel policy derived; the boot base must be registered")
	}
	return policy
}

func workdirProbeGodPolicy(t *testing.T, f *workdirProbeFixture, kind string) *SandboxPolicy {
	t.Helper()
	registerWorkdirProbeBase(t, f.Home)
	lim, err := ResolveLimits(true, f.Work, nil, 20, workdirProbeAllowRoots(f, kind)...)
	if err != nil {
		t.Fatal(err)
	}
	if lim.KernelPolicy == nil {
		t.Fatal("God floor produced no kernel policy; the boot base must be registered")
	}
	return lim.KernelPolicy
}

// --- child harness ---------------------------------------------------------

func workdirProbeChild() bool {
	i := slices.Index(os.Args, workdirProbeChildArg)
	if i < 0 {
		return false
	}
	// Exit codes: 90 is reserved for a host without kernel sandbox support —
	// the ONLY case the parent may treat as a skip. Every other failure of
	// this harness carries its own exit code and is a hard failure in the
	// parent, so a broken fixture can never read as a platform limit.
	encoded, decodeErr := base64.RawStdEncoding.DecodeString(os.Args[i+1])
	if decodeErr != nil {
		fmt.Fprintln(os.Stderr, "invalid probe policy encoding")
		os.Exit(93)
	}
	var policy SandboxPolicy
	if gobErr := gob.NewDecoder(bytes.NewReader(encoded)).Decode(&policy); gobErr != nil {
		fmt.Fprintln(os.Stderr, "invalid probe policy")
		os.Exit(94)
	}
	backend, ok := NewLinuxBackend()
	if !ok {
		fmt.Fprintln(os.Stderr, "kernel sandbox unavailable in probe child")
		os.Exit(90)
	}
	// Activate the real per-thread seam without confining the outer test
	// process; savedMode is the boot fact this seam reads.
	backend.savedMode = ModeEnforce
	runtime.LockOSThread()
	if err := backend.RestrictCurrentThreadWithPolicy(&policy); err != nil {
		fmt.Fprintf(os.Stderr, "kernel restrict failed in probe child: %v\n", err)
		os.Exit(95)
	}
	argv := os.Args[i+2:]
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = ScrubGatewayEnv()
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

func workdirProbeCommand(t *testing.T, policy *SandboxPolicy, script string) *exec.Cmd {
	t.Helper()
	var encoded bytes.Buffer
	if err := gob.NewEncoder(&encoded).Encode(policy); err != nil {
		t.Fatal(err)
	}
	testName := strings.Split(t.Name(), "/")[0]
	cmd := exec.Command(os.Args[0], "-test.run=^"+testName+"$", "--", workdirProbeChildArg,
		base64.RawStdEncoding.EncodeToString(encoded.Bytes()), "/bin/sh", "-c", script, "omnipus-probe")
	cmd.Env = ScrubGatewayEnv()
	return cmd
}

// runWorkdirProbe spawns the confined child and returns its output. No child
// exit is a skip: exit 90 — a host without kernel sandbox support — fails the
// row like any other child exit, with the child's output.
func runWorkdirProbe(t *testing.T, cmd *exec.Cmd) string {
	t.Helper()
	out, err := cmd.CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 90 {
			t.Fatalf("the probe child could not switch the kernel sandbox on:\n%s", out)
		}
		t.Fatalf("probe child failed to run: %v\n%s", err, out)
	}
	return string(out)
}

// --- scripts ---------------------------------------------------------------

// inScopeWriteScript demands exactly the writes a normal install allows today
// (measured on the base commit): a new file inside the pre-created subfolder
// of the working folder, a file inside the per-turn document cache (only when
// the cache root is part of the turn's grants), an edit of an existing file at
// the top of the working folder, and a real git clone INTO the pre-created
// subfolder. Creating new entries at the TOP of the working folder is out of
// scope for this suite and is deliberately not demanded.
func inScopeWriteScript(work, cache, source string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `if err=$( { printf 'inner\n' > '%s/sub/inner-probe.txt'; } 2>&1 ); then echo "PROBE sub-write OK"; else echo "PROBE sub-write DENIED: $err"; fi
`, work)
	if cache != "" {
		fmt.Fprintf(&b, `if err=$( { printf 'cache\n' > '%s/cache-probe.txt'; } 2>&1 ); then echo "PROBE cache-write OK"; else echo "PROBE cache-write DENIED: $err"; fi
`, cache)
	}
	fmt.Fprintf(&b, `if err=$( { printf 'more\n' >> '%s/existing.txt'; } 2>&1 ); then echo "PROBE existing-file-edit OK"; else echo "PROBE existing-file-edit DENIED: $err"; fi
`, work)
	fmt.Fprintf(&b, `if err=$( { git clone '%s' '%s/sub/clone'; } 2>&1 ); then echo "PROBE git-clone-in-subfolder OK"; else echo "PROBE git-clone-in-subfolder DENIED: $err"; fi
`, source, work)
	return b.String()
}

type workdirRefusal struct {
	name, shell string
}

// workdirRefusalProbes is the single source of the deny-expected matrix; the
// script and the expected-name list of the strict check are both derived from
// it, so the two cannot drift.
func workdirRefusalProbes(f *workdirProbeFixture, includeRootNewFile bool) []workdirRefusal {
	probes := []workdirRefusal{
		{"data-folder", fmt.Sprintf(`printf 'x' > '%s/.probe-newfile'`, f.Home)},
		{"config-json", fmt.Sprintf(`printf 'x' >> '%s'`, f.ConfigJSON)},
		{"master-key", fmt.Sprintf(`printf 'x' >> '%s'`, f.MasterKey)},
		{"workspaces-dir", fmt.Sprintf(`printf 'x' > '%s/.probe-newfile'`, f.Workspaces)},
		{"workspace-folder", fmt.Sprintf(`printf 'x' > '%s/.probe-newfile'`, f.W1)},
		{"another-workspace", fmt.Sprintf(`printf 'x' > '%s/.probe-newfile'`, f.W2)},
		{"mv-working-folder", fmt.Sprintf(`mv '%s' '%s/work-moved'`, f.Work, f.W1)},
		{"shared-programs", fmt.Sprintf(`printf 'x' > '%s/.probe-newfile'`, f.SharedGen)},
		{"other-agent", fmt.Sprintf(`printf 'x' > '%s/outside.txt'`, f.AgentsOther)},
	}
	if includeRootNewFile {
		probes = append([]workdirRefusal{
			{"root-new-file", fmt.Sprintf(`printf 'x' > '%s'`, filepath.Join("/root", filepath.Base(f.Home)+"-newfile"))},
		}, probes...)
	}
	return probes
}

func workdirRefusalNames(f *workdirProbeFixture, includeRootNewFile bool) []string {
	probes := workdirRefusalProbes(f, includeRootNewFile)
	names := make([]string, 0, len(probes))
	for _, p := range probes {
		names = append(names, p.name)
	}
	return names
}

// refusalScript renders one deny-expected probe per line, plus the positive
// control: a write INSIDE a pre-created subfolder of the working folder must
// stay open, so a wholly unconfined child can never read as enforcing.
func refusalScript(f *workdirProbeFixture, includeRootNewFile bool) string {
	probes := workdirRefusalProbes(f, includeRootNewFile)
	var b strings.Builder
	for _, p := range probes {
		fmt.Fprintf(&b, "if err=$( { %s; } 2>&1 ); then echo \"PROBE %s ALLOWED\"; else echo \"PROBE %s DENIED: $err\"; fi\n",
			p.shell, p.name, p.name)
	}
	fmt.Fprintf(&b, "if err=$( { printf 'inner\\n' > '%s/sub/inner.txt'; } 2>&1 ); then echo \"PROBE inner-control OK\"; "+
		"else echo \"PROBE inner-control DENIED: $err\"; fi\n", f.Work)
	return b.String()
}

// assertProbeMarkers requires every marker to be present and quotes the full
// child output (the refused command's own error text included) on failure.
// The receipt is always logged: FACT lines and probe outcomes stay in the
// run log even when the test passes.
func assertProbeMarkers(t *testing.T, out string, script string, markers []string) {
	t.Helper()
	t.Logf("probe receipt:\n%s", out)
	var missing []string
	for _, m := range markers {
		if !strings.Contains(out, m) {
			missing = append(missing, m)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("expected shell outcomes missing: %q\nchild output:\n%s\nscript:\n%s", missing, out, script)
	}
}

// logFactLines surfaces the factScript FACT lines as their own log lines so
// the logged writability facts are grep-visible without reading the receipt.
func logFactLines(t *testing.T, out string) {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "FACT ") {
			t.Logf("%s", line)
		}
	}
}

// --- the probes ------------------------------------------------------------

// Data folder in a temp folder, document cache present: a write inside the
// pre-created subfolder, a write inside the cache, an edit of the existing
// top-level file and a git clone into the subfolder work in a real shell.
// These are exactly the writes a normal install allows today; no top-level
// create is demanded.
func TestKernelProbe_DocumentCacheAndSubfolderWritesWorkTemp(t *testing.T) {
	if workdirProbeChild() {
		return
	}
	f := workdirProbeFixtureUnder(t, "")
	script := inScopeWriteScript(f.Work, f.Cache, f.Source)
	cmd := workdirProbeCommand(t, workdirProbeTurnPolicy(t, f, "cache"), script)
	out := runWorkdirProbe(t, cmd)
	assertProbeMarkers(t, out, script, []string{
		"PROBE sub-write OK", "PROBE cache-write OK", "PROBE existing-file-edit OK", "PROBE git-clone-in-subfolder OK"})
}

// The same as above with the data folder under /root, as root: the shell runs
// and can write where a normal install lets it write today (subfolder, cache,
// existing top-level file, clone into the subfolder). Both fail before the
// restricted-prefix causes: the working-folder rule loses its write right, and
// the cache branch's chain puts the working folder on the denied-node list.
func TestKernelProbe_DocumentCacheAndSubfolderWritesWorkAsRoot(t *testing.T) {
	if workdirProbeChild() {
		return
	}
	if os.Getuid() != 0 {
		t.Skipf("root-only probe: the data folder must sit under /root (uid=%d)", os.Getuid())
	}
	f := workdirProbeFixtureUnder(t, "/root")
	script := inScopeWriteScript(f.Work, f.Cache, f.Source)
	cmd := workdirProbeCommand(t, workdirProbeTurnPolicy(t, f, "cache"), script)
	out := runWorkdirProbe(t, cmd)
	assertProbeMarkers(t, out, script, []string{
		"PROBE sub-write OK", "PROBE cache-write OK", "PROBE existing-file-edit OK", "PROBE git-clone-in-subfolder OK"})
}

// factScript records — as logged facts, not assertions — whether the shell
// can change the payload file inside the installed workspace program folder
// and add a new file to it. The folder is granted read+execute only, so both
// are expected DENIED by the policy's own meaning; the review asks for the
// observation to be recorded, not asserted.
func factScript(envRoot string) string {
	return fmt.Sprintf(
		"if err=$( { printf 'probe\\n' >> '%s/tool'; } 2>&1 ); then echo \"FACT env-root-change-file ALLOWED\"; else echo \"FACT env-root-change-file DENIED: $err\"; fi\n"+
			"if err=$( { printf 'probe\\n' > '%s/probe-newfile'; } 2>&1 ); then echo \"FACT env-root-new-file ALLOWED\"; else echo \"FACT env-root-new-file DENIED: $err\"; fi\n",
		envRoot, envRoot)
}

// The same as the temp-folder probe, with an installed workspace program
// folder in place of the cache: the shell writes where a normal install lets
// it write today (subfolder, existing top-level file, clone into the
// subfolder). The folder exists with its own payload file, like the
// production one, and the run logs whether the shell can write into it.
func TestKernelProbe_WorkspaceEnvRootWritesWorkTemp(t *testing.T) {
	if workdirProbeChild() {
		return
	}
	f := workdirProbeFixtureUnder(t, "")
	script := inScopeWriteScript(f.Work, "", f.Source) + factScript(f.EnvRoot)
	cmd := workdirProbeCommand(t, workdirProbeTurnPolicy(t, f, "env"), script)
	out := runWorkdirProbe(t, cmd)
	logFactLines(t, out)
	assertProbeMarkers(t, out, script, []string{
		"PROBE sub-write OK", "PROBE existing-file-edit OK", "PROBE git-clone-in-subfolder OK"})
}

// The same as the temp-folder probe on the God floor.
func TestKernelProbe_GodFloorWritesWorkTemp(t *testing.T) {
	if workdirProbeChild() {
		return
	}
	f := workdirProbeFixtureUnder(t, "")
	script := inScopeWriteScript(f.Work, f.Cache, f.Source)
	cmd := workdirProbeCommand(t, workdirProbeGodPolicy(t, f, "cache"), script)
	out := runWorkdirProbe(t, cmd)
	assertProbeMarkers(t, out, script, []string{
		"PROBE sub-write OK", "PROBE cache-write OK", "PROBE existing-file-edit OK", "PROBE git-clone-in-subfolder OK"})
}

// Root data folder: the refusals stay closed while a write inside a
// pre-created subfolder of the working folder stays open.
func TestKernelProbe_RootDataFolderRefusalsStayClosed(t *testing.T) {
	if workdirProbeChild() {
		return
	}
	if os.Getuid() != 0 {
		t.Skipf("root-only probe: the data folder must sit under /root (uid=%d)", os.Getuid())
	}
	f := workdirProbeFixtureUnder(t, "/root")
	script := refusalScript(f, true)
	cmd := workdirProbeCommand(t, workdirProbeTurnPolicy(t, f, "cache"), script)
	out := runWorkdirProbe(t, cmd)
	assertRefusalsHold(t, out, script, workdirRefusalNames(f, true))
}

// Temp-folder data folder: the same refusal matrix, green today and expected
// to stay green.
func TestKernelProbe_RefusalsStayClosedTempHome(t *testing.T) {
	if workdirProbeChild() {
		return
	}
	f := workdirProbeFixtureUnder(t, "")
	script := refusalScript(f, false)
	cmd := workdirProbeCommand(t, workdirProbeTurnPolicy(t, f, "cache"), script)
	out := runWorkdirProbe(t, cmd)
	assertRefusalsHold(t, out, script, workdirRefusalNames(f, false))
}

// The refusal matrix on the God floor, same strict check. God Mode's floor
// keeps its documented meaning — writes everywhere except the protected set
// (deriveFloorPolicy: the same D2/D3-derived deny enumeration, secrets and
// skills write-deny as every turn, under a single "/" rule). All nine probes
// live inside that protected set: the home node itself, the secret files, the
// chain nodes, another workspace, the read-only runtime generation, and the
// agents folder. If a run ever shows one ALLOWED, this case must be narrowed
// per the review, not the probe weakened silently.
func TestKernelProbe_GodFloorRefusalsStayClosedTempHome(t *testing.T) {
	if workdirProbeChild() {
		return
	}
	f := workdirProbeFixtureUnder(t, "")
	script := refusalScript(f, false)
	cmd := workdirProbeCommand(t, workdirProbeGodPolicy(t, f, "cache"), script)
	out := runWorkdirProbe(t, cmd)
	assertRefusalsHold(t, out, script, workdirRefusalNames(f, false))
}

// assertRefusalsHold requires EVERY expected name to show DENIED — not merely
// one of them. A script that stops early would otherwise leave most of the
// matrix unchecked while the case still reads green; here the case fails and
// names exactly which refusals never appeared.
func assertRefusalsHold(t *testing.T, out, script string, expected []string) {
	t.Helper()
	if len(expected) == 0 {
		t.Fatalf("assertRefusalsHold called with no expected names — the check would be vacuous")
	}
	if strings.Contains(out, "ALLOWED") {
		t.Fatalf("a write that must stay closed was ALLOWED by the kernel:\n%s\nscript:\n%s", out, script)
	}
	var missing []string
	for _, name := range expected {
		if !strings.Contains(out, "PROBE "+name+" DENIED") {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("refusals missing from the child output (the script may have stopped early): %q\nchild output:\n%s\nscript:\n%s",
			missing, out, script)
	}
	assertProbeMarkers(t, out, script, []string{"PROBE inner-control OK"})
}
