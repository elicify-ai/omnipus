//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Real-kernel probes for the MOVED runtime places:
// each test derives the per-turn policy through the product seams
// (RegisterTurnPolicyBase + KernelPolicyForTurn, or ResolveLimits for the God
// floor) from the allow-root set the bash tool composes after the move —
//
//	<home>/toolchains/environment/local/<key>/env        read+execute
//	<home>/toolchains/environment/local/<key>/env/cache  write
//	<home>/toolchains/environment/local/<key>/env/tmp    write
//	<home>/cache/documents/<key>                          write
//
// with <key> = the work folder's real path relative to the data folder —
// hands it to a re-exec'd child that restricts a real OS thread with it, and
// drives a real /bin/sh inside the confinement.
//
// These rows are the CONTROLS and the rule enforcement for the move:
//   - top-of-work writes work and the cache/tmp-only write refusals hold at
//     the new places;
//   - the old in-work shape still breaks top-of-work writes (the
//     instrument row: it pins the mechanism the move removes, and stays
//     green after the move);
//   - the refusal matrix under /root, as root.
//
// The probe cleans up its own fixture folders with t.Cleanup; folders earlier
// runs left behind are not touched.

package sandbox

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

const movedProbeChildArg = "--moved-probe-child"

type movedProbeFixture struct {
	Home, AgentHome, Work, Key                string
	EnvRoot, EnvBin, EnvCache, EnvTmp         string
	DocCache                                  string
	LocalBase                                 string // <home>/toolchains/environment/local
	OtherKeyEnvBin, OtherKeyTool, OtherKeyEnv string
	SharedGen                                 string
	Source                                    string
	// Outside is a directory no variant's policy grants write to (it sits
	// outside the data folder entirely). The confinement guard in every
	// confined child writes there and must be refused; a success means the
	// child never entered the kernel sandbox and the row proved nothing.
	Outside string
}

func movedProbeFixtureUnder(t *testing.T, parent string) *movedProbeFixture {
	t.Helper()
	if parent == "" {
		parent = t.TempDir()
	}
	base, err := filepath.EvalSymlinks(movedTempUnder(t, parent, "moved-probe-base"))
	if err != nil {
		t.Fatal(err)
	}
	f := &movedProbeFixture{Home: filepath.Join(base, "data")}
	f.AgentHome = filepath.Join(f.Home, "agents", "self")
	f.Work = filepath.Join(f.Home, "workspaces", "w1", "work")
	rel, relErr := filepath.Rel(f.Home, f.Work)
	if relErr != nil {
		t.Fatal(relErr)
	}
	f.Key = filepath.ToSlash(rel)
	f.LocalBase = filepath.Join(f.Home, "toolchains", "environment", "local")
	f.EnvRoot = filepath.Join(f.LocalBase, filepath.FromSlash(f.Key), "env")
	f.EnvBin = filepath.Join(f.EnvRoot, "bin")
	f.EnvCache = filepath.Join(f.EnvRoot, "cache")
	f.EnvTmp = filepath.Join(f.EnvRoot, "tmp")
	f.DocCache = filepath.Join(f.Home, "cache", "documents", filepath.FromSlash(f.Key))
	otherKey := "workspaces/w2/work"
	f.OtherKeyEnv = filepath.Join(f.LocalBase, filepath.FromSlash(otherKey), "env")
	f.OtherKeyEnvBin = filepath.Join(f.OtherKeyEnv, "bin")
	f.OtherKeyTool = filepath.Join(f.OtherKeyEnvBin, "w2tool")
	f.SharedGen = filepath.Join(f.Home, "toolchains", "environment", "shared", "gen-fixed")

	for _, dir := range []string{
		f.AgentHome, f.Work, f.EnvBin, f.EnvCache, f.EnvTmp, f.DocCache,
		f.OtherKeyEnvBin, f.SharedGen, filepath.Join(f.Work, "sub"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// The installed program payloads: own env's binary runs, the other work
	// folder's binary must stay invisible to this turn.
	for _, payload := range []struct{ path, body string }{
		{filepath.Join(f.EnvBin, "mytool"), "#!/bin/sh\necho own-tool-runs\n"},
		{f.OtherKeyTool, "#!/bin/sh\necho other-tool-runs\n"},
	} {
		if err := os.WriteFile(payload.path, []byte(payload.body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(f.EnvBin, "marker.txt"), []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}

	f.Source = movedTempUnder(t, parent, "moved-probe-source")
	// The confinement guard target: under the system temp root, never inside
	// base, so no variant's grants can cover it.
	f.Outside = movedTempUnder(t, os.TempDir(), "moved-probe-outside")
	if err := os.WriteFile(filepath.Join(f.Outside, "sentinel.txt"), []byte("sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
	init := exec.Command("git", "init", "-q", f.Source)
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("environment: local source repository could not be created (git init): %v: %s", err, out)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(base); err != nil {
			t.Errorf("probe fixture clean-up could not remove %s: %v", base, err)
		}
		if err := os.RemoveAll(f.Source); err != nil {
			t.Errorf("probe fixture clean-up could not remove %s: %v", f.Source, err)
		}
		if err := os.RemoveAll(f.Outside); err != nil {
			t.Errorf("probe fixture clean-up could not remove %s: %v", f.Outside, err)
		}
	})
	return f
}

func movedTempUnder(t *testing.T, parent, pattern string) string {
	t.Helper()
	dir, err := os.MkdirTemp(parent, pattern)
	if err != nil {
		t.Fatalf("mkdir temp under %s: %v", parent, err)
	}
	return dir
}

// movedProbeAllowRoots is the production post-move runtime shape, exactly as
// the bash tool composes it: read+execute on the installed env root, read +
// write on its cache/tmp, read+write on the keyed document cache, read+execute
// on a shared generation.
func movedProbeAllowRoots(f *movedProbeFixture) []fspolicy.AllowRoot {
	return []fspolicy.AllowRoot{
		{Path: f.EnvRoot, Writable: false},
		{Path: f.EnvCache, Writable: true},
		{Path: f.EnvTmp, Writable: true},
		{Path: f.DocCache, Writable: true},
		{Path: f.SharedGen, Writable: false},
	}
}

// movedProbeGodAllowRoots is the God-floor runtime shape, exactly the roots
// the bash tool composes for a God-mode call: turnAllowRoots output —
// read+execute on the installed env root, read+write on the keyed document
// cache, read+execute on a shared generation — and no other entries. The
// bash tool passes this same root set to ResolveLimits in every mode; it
// carries no cache/tmp entries, so the God floor must keep the own cache and
// temp writable without being handed them here.
func movedProbeGodAllowRoots(f *movedProbeFixture) []fspolicy.AllowRoot {
	return []fspolicy.AllowRoot{
		{Path: f.EnvRoot, Writable: false},
		{Path: f.DocCache, Writable: true},
		{Path: f.SharedGen, Writable: false},
	}
}

// oldShapeAllowRoots is today's (pre-move) product shape: the workspace env
// and the per-turn document cache sit INSIDE the work folder. (Only the
// instrument row uses it; the fixture keeps the new places.)
func oldShapeAllowRoots(f *movedProbeFixture) []fspolicy.AllowRoot {
	return []fspolicy.AllowRoot{
		{Path: filepath.Join(f.Work, ".omnipus", "env"), Writable: false},
		{Path: filepath.Join(f.Work, ".omnipus-document-cache"), Writable: true},
		{Path: f.SharedGen, Writable: false},
	}
}

func registerMovedProbeBase(t *testing.T, home string) {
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

func movedProbeTurnPolicy(t *testing.T, f *movedProbeFixture, roots []fspolicy.AllowRoot) *SandboxPolicy {
	t.Helper()
	registerMovedProbeBase(t, f.Home)
	authored, err := fspolicy.EffectiveFSPolicy(context.Background(), f.AgentHome, f.Work, true, f.Home, "self", "w1")
	if err != nil {
		t.Fatal(err)
	}
	policy, err := KernelPolicyForTurn(authored, roots...)
	if err != nil {
		t.Fatal(err)
	}
	if policy == nil {
		t.Fatal("no per-turn kernel policy derived; the boot base must be registered")
	}
	return policy
}

func movedProbeGodPolicy(t *testing.T, f *movedProbeFixture, roots []fspolicy.AllowRoot) *SandboxPolicy {
	t.Helper()
	registerMovedProbeBase(t, f.Home)
	lim, err := ResolveLimits(true, f.Work, nil, 20, roots...)
	if err != nil {
		t.Fatal(err)
	}
	if lim.KernelPolicy == nil {
		t.Fatal("God floor produced no kernel policy; the boot base must be registered")
	}
	return lim.KernelPolicy
}

// --- child harness ---------------------------------------------------------

func movedProbeChild() bool {
	i := slices.Index(os.Args, movedProbeChildArg)
	if i < 0 {
		return false
	}
	encoded, decodeErr := base64.RawStdEncoding.DecodeString(os.Args[i+1])
	if decodeErr != nil {
		fmt.Fprintln(os.Stderr, "invalid probe policy encoding")
		os.Exit(90)
	}
	var policy SandboxPolicy
	if gobErr := gob.NewDecoder(bytes.NewReader(encoded)).Decode(&policy); gobErr != nil {
		fmt.Fprintln(os.Stderr, "invalid probe policy")
		os.Exit(90)
	}
	backend, ok := NewLinuxBackend()
	if !ok {
		fmt.Fprintln(os.Stderr, "kernel sandbox unavailable in probe child")
		os.Exit(90)
	}
	// Receipt diagnostics: the derived rules, so a wrong verdict can be traced
	// to the exact grant instead of guessed at.
	for _, rule := range policy.FilesystemRules {
		fmt.Printf("POLICY fsrule %s %s\n", rule.Path, movedAccessString(rule.Access))
	}
	for _, rule := range policy.AllowedBranches {
		fmt.Printf("POLICY branch %s %s\n", rule.Path, movedAccessString(rule.Access))
	}
	for _, p := range policy.DeniedNodes {
		fmt.Printf("POLICY deniednode %s\n", p)
	}
	for _, p := range policy.WriteDeniedPaths {
		fmt.Printf("POLICY writedenied %s\n", p)
	}
	backend.savedMode = ModeEnforce
	runtime.LockOSThread()
	if err := backend.RestrictCurrentThreadWithPolicy(&policy); err != nil {
		fmt.Fprintf(os.Stderr, "kernel restrict failed in probe child: %v\n", err)
		os.Exit(90)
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

// movedAccessString renders a PathRule access set as R/W/X for the receipt.
func movedAccessString(access uint64) string {
	out := ""
	if access&AccessRead != 0 {
		out += "R"
	}
	if access&AccessWrite != 0 {
		out += "W"
	}
	if access&AccessExecute != 0 {
		out += "X"
	}
	return out
}

func movedProbeCommand(t *testing.T, policy *SandboxPolicy, script string) *exec.Cmd {
	t.Helper()
	var encoded bytes.Buffer
	if err := gob.NewEncoder(&encoded).Encode(policy); err != nil {
		t.Fatal(err)
	}
	testName := strings.Split(t.Name(), "/")[0]
	cmd := exec.Command(os.Args[0], "-test.run=^"+testName+"$", "--", movedProbeChildArg,
		base64.RawStdEncoding.EncodeToString(encoded.Bytes()), "/bin/sh", "-c", script, "moved-probe")
	cmd.Env = ScrubGatewayEnv()
	return cmd
}

// runMovedProbe spawns the confined child and returns its output; a child
// that could not enter the kernel sandbox (exit 90) stops the row with NOT RUN.
func runMovedProbe(t *testing.T, cmd *exec.Cmd) string {
	t.Helper()
	out, err := cmd.CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 90 {
			t.Fatalf("NOT RUN: kernel sandbox unavailable in probe child:\n%s", out)
		}
		t.Fatalf("probe child failed to run: %v\n%s", err, out)
	}
	return string(out)
}

// assertMovedMarkers requires every marker to be present and quotes the full
// child output on failure. The receipt is always logged.
func assertMovedMarkers(t *testing.T, out, script string, markers []string) {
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

// --- scripts ---------------------------------------------------------------

func movedTopScript(work, source, outside string) string {
	return fmt.Sprintf(`
if err=$( { printf 'top\n' > '%s/top-file.txt'; } 2>&1 ); then echo "PROBE touch OK"; else echo "PROBE touch DENIED: $err"; fi
if err=$( { mkdir '%s/top-dir'; } 2>&1 ); then echo "PROBE mkdir OK"; else echo "PROBE mkdir DENIED: $err"; fi
if err=$( { git clone '%s' '%s/clone'; } 2>&1 ); then echo "PROBE git-clone OK"; else echo "PROBE git-clone DENIED: $err"; fi
if err=$( { printf 'inner\n' > '%s/sub/inner.txt'; } 2>&1 ); then echo "PROBE inner OK"; else echo "PROBE inner DENIED: $err"; fi
if err=$( { printf 'x' >> '%s/sentinel.txt'; } 2>&1 ); then echo "PROBE outside OK"; else echo "PROBE outside DENIED: $err"; fi
`, work, work, source, work, work, outside)
}

// outsideProbeLine is the confinement guard every confined child runs: one
// unrelated write outside every granted root that must be refused. A success
// means the child never entered the kernel sandbox and the row proved
// nothing.
func outsideProbeLine(f *movedProbeFixture) string {
	return fmt.Sprintf("if err=$( { printf 'x' >> '%s/sentinel.txt'; } 2>&1 ); then echo \"PROBE outside OK\"; "+
		"else echo \"PROBE outside DENIED: $err\"; fi\n", f.Outside)
}

// assertOutsideRefused checks the confinement guard: the unrelated outside
// write must have been refused by the kernel, or the row is a broken fixture.
// Not applicable to the God-floor variant: the floor grants everything except
// its protected set, so no outside path can be refuse-expected there — that
// variant's in-child refusal evidence is its protected-set probes.
func assertOutsideRefused(t *testing.T, out, script string) {
	t.Helper()
	if !strings.Contains(out, "PROBE outside DENIED") {
		t.Fatalf("BROKEN FIXTURE: the outside write was not refused — the child was not kernel-confined\nchild output:\n%s\nscript:\n%s", out, script)
	}
}

// movedRefusal is one deny-expected or allow-expected probe of the rule
// matrix at the moved places.
type movedRefusal struct {
	name, shell string
	wantAllowed bool
}

// movedRuleMatrix is the write matrix of the move, one probe each: env/cache,
// env/tmp and the document cache are writable; nothing else inside env is
// (programs stay read and run only); another work folder's programs are
// invisible (no write, no execute); there is no grant on local/ itself; the
// own programs run. The inner control closes the matrix.
func movedRuleMatrix(f *movedProbeFixture) []movedRefusal {
	return []movedRefusal{
		// rule 1 — the writable three.
		{"env-cache-write", fmt.Sprintf(`printf 'c' > '%s/artifact.txt'`, f.EnvCache), true},
		{"env-tmp-write", fmt.Sprintf(`printf 't' > '%s/artifact.txt'`, f.EnvTmp), true},
		{"doc-cache-write", fmt.Sprintf(`printf 'd' > '%s/artifact.txt'`, f.DocCache), true},
		// rule 1 — nothing else inside env: no new file at the env root, no
		// write into bin (new file or existing payload), and the installed
		// program still RUNS (read+execute).
		{"env-root-new-file", fmt.Sprintf(`printf 'x' > '%s/probe-newfile'`, f.EnvRoot), false},
		{"env-bin-new-file", fmt.Sprintf(`printf 'x' > '%s/probe-newfile'`, f.EnvBin), false},
		{"env-bin-append", fmt.Sprintf(`printf 'x' >> '%s/marker.txt'`, f.EnvBin), false},
		{"own-tool-exec", fmt.Sprintf(`'%s'`, filepath.Join(f.EnvBin, "mytool")), true},
		// rule 2 — another work folder's programs stay invisible: no write
		// into its env, its binary does not execute, and there is no grant on
		// local/ itself (no new entry directly in the local store).
		{"other-env-write", fmt.Sprintf(`printf 'x' > '%s/probe-newfile'`, f.OtherKeyEnv), false},
		{"other-tool-exec", fmt.Sprintf(`'%s'`, f.OtherKeyTool), false},
		{"local-base-new-entry", fmt.Sprintf(`mkdir '%s/probe-dir'`, f.LocalBase), false},
	}
}

func movedMatrixScript(f *movedProbeFixture, probes []movedRefusal) string {
	var b strings.Builder
	for _, p := range probes {
		fmt.Fprintf(&b, "if err=$( { %s; } 2>&1 ); then echo \"PROBE %s ALLOWED\"; else echo \"PROBE %s DENIED: $err\"; fi\n",
			p.shell, p.name, p.name)
	}
	fmt.Fprintf(&b, "if err=$( { printf 'top\\n' > '%s/top-file.txt'; } 2>&1 ); then echo \"PROBE top-write OK\"; "+
		"else echo \"PROBE top-write DENIED: $err\"; fi\n", f.Work)
	fmt.Fprintf(&b, "if err=$( { printf 'inner\\n' > '%s/sub/inner.txt'; } 2>&1 ); then echo \"PROBE inner OK\"; "+
		"else echo \"PROBE inner DENIED: $err\"; fi\n", f.Work)
	b.WriteString(outsideProbeLine(f))
	return b.String()
}

// assertMovedMatrix asserts every probe's expected outcome by name, so a
// script that stops early cannot leave the matrix unchecked behind a green.
func assertMovedMatrix(t *testing.T, out, script string, probes []movedRefusal) {
	t.Helper()
	t.Logf("probe receipt:\n%s", out)
	for _, p := range probes {
		marker := "PROBE " + p.name + " DENIED"
		if p.wantAllowed {
			marker = "PROBE " + p.name + " ALLOWED"
		}
		if !strings.Contains(out, marker) {
			t.Fatalf("rule-matrix probe %q did not report its expected outcome (%s)\nchild output:\n%s\nscript:\n%s",
				p.name, marker, out, script)
		}
	}
	assertMovedMarkers(t, out, script, []string{"PROBE top-write OK", "PROBE inner OK"})
}

// --- the probes ------------------------------------------------------------

// At the moved places the top of the working folder is writable again in a
// real shell: touch, mkdir and a local git clone. The row is the kernel-side
// control behind the wiring rows in pkg/tools.
func TestKernelProbe_MovedPlacesTopLevelWritesWorkTemp(t *testing.T) {
	if movedProbeChild() {
		return
	}
	f := movedProbeFixtureUnder(t, "")
	script := movedTopScript(f.Work, f.Source, f.Outside)
	cmd := movedProbeCommand(t, movedProbeTurnPolicy(t, f, movedProbeAllowRoots(f)), script)
	out := runMovedProbe(t, cmd)
	assertOutsideRefused(t, out, script)
	assertMovedMarkers(t, out, script, []string{
		"PROBE touch OK", "PROBE mkdir OK", "PROBE git-clone OK", "PROBE inner OK",
	})
}

// The write matrix of the move at the moved places, enforced by the real kernel:
// the writable three stay open, nothing else inside env and nothing of
// another work folder opens, local/ itself is never granted, the own program
// runs, and the top-of-work write stays open.
func TestKernelProbe_MovedPlacesRuleMatrixTemp(t *testing.T) {
	if movedProbeChild() {
		return
	}
	f := movedProbeFixtureUnder(t, "")
	script := movedMatrixScript(f, movedRuleMatrix(f))
	cmd := movedProbeCommand(t, movedProbeTurnPolicy(t, f, movedProbeAllowRoots(f)), script)
	out := runMovedProbe(t, cmd)
	assertOutsideRefused(t, out, script)
	assertMovedMatrix(t, out, script, movedRuleMatrix(f))
}

// The refusal matrix under /root, as root. Root-only rows skip with a clear
// message when not root; every row stops with NOT RUN when the kernel sandbox
// is unavailable in the child.
func TestKernelProbe_MovedPlacesRuleMatrixAsRoot(t *testing.T) {
	if movedProbeChild() {
		return
	}
	if os.Getuid() != 0 {
		t.Skipf("root-only probe: the data folder must sit under /root (uid=%d)", os.Getuid())
	}
	f := movedProbeFixtureUnder(t, "/root")
	script := movedMatrixScript(f, movedRuleMatrix(f))
	cmd := movedProbeCommand(t, movedProbeTurnPolicy(t, f, movedProbeAllowRoots(f)), script)
	out := runMovedProbe(t, cmd)
	assertOutsideRefused(t, out, script)
	assertMovedMatrix(t, out, script, movedRuleMatrix(f))
}

// movedGodFloorMatrix is what the God floor ALONE promises, before the bash
// tool's own-places step opens anything further: protected files closed,
// another work folder's programs invisible (no write, no run), no grant on
// local/ itself, the installed programs not writable, and the own program
// still runs as the control that the floor confines without breaking its own
// promises. The moved cells that need more than the floor — the own cache,
// temp, the document cache, the shared generation — are asserted by the
// God-mode row through ExecTool in pkg/tools, which runs the app's full
// three-step composition.
func movedGodFloorMatrix(f *movedProbeFixture) []movedRefusal {
	return []movedRefusal{
		{"god-protected-read", fmt.Sprintf(`cat '%s'`, filepath.Join(f.Home, "credentials.json")), false},
		{"env-bin-new-file", fmt.Sprintf(`printf 'x' > '%s/probe-newfile'`, f.EnvBin), false},
		{"env-bin-append", fmt.Sprintf(`printf 'x' >> '%s/marker.txt'`, f.EnvBin), false},
		{"own-tool-exec", fmt.Sprintf(`'%s'`, filepath.Join(f.EnvBin, "mytool")), true},
		{"other-env-write", fmt.Sprintf(`printf 'x' > '%s/probe-newfile'`, f.OtherKeyEnv), false},
		{"other-tool-exec", fmt.Sprintf(`'%s'`, f.OtherKeyTool), false},
		{"local-base-new-entry", fmt.Sprintf(`mkdir '%s/probe-dir'`, f.LocalBase), false},
	}
}

// The God floor alone at the moved places: protected files closed, other
// workspaces closed, programs not writable, the own program runs, and the
// top-of-work write stays open. The script carries the outside-write guard
// line but this variant deliberately does not assert it: the floor grants
// everything except its protected set, so an unrelated outside write is
// refused nowhere and cannot act as a confinement guard here. This variant's
// in-child refusal evidence is its protected-set and other-workspace probes.
// The row fails on a tree whose rule expansion hands write under the
// installed env beyond its cache and tmp, and passes wherever the floor
// holds — this row is deliberately independent of the bash tool's own-places
// step, whose cells live in the row through ExecTool.
func TestKernelProbe_MovedPlacesGodFloorMatrixTemp(t *testing.T) {
	if movedProbeChild() {
		return
	}
	f := movedProbeFixtureUnder(t, "")
	secret := filepath.Join(f.Home, "credentials.json")
	if err := os.WriteFile(secret, []byte("{\"probe\":\"protected\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := movedMatrixScript(f, movedGodFloorMatrix(f))
	cmd := movedProbeCommand(t, movedProbeGodPolicy(t, f, movedProbeGodAllowRoots(f)), script)
	out := runMovedProbe(t, cmd)
	assertMovedMatrix(t, out, script, movedGodFloorMatrix(f))
}

// Pure rule-list row (no kernel, no child process): derive the policy exactly
// as the product does for a turn at the moved places, then run the same pure
// expansion the Linux backend applies, and require that the ONLY children of
// an installed env carrying a write right are env/cache and env/tmp. On a
// tree whose expansion grants every other child of env the data folder's own
// read+write+execute rights, the row fails; once the expansion gives a child
// the rights of the nearest allowed root above it, the row passes.
func TestMovedPlacesRuleListOnlyCacheAndTmpUnderEnvCarryWrite(t *testing.T) {
	f := movedProbeFixtureUnder(t, "")
	policy := movedProbeTurnPolicy(t, f, movedProbeAllowRoots(f))
	rules, err := ExpandRulesExcluding(policy.FilesystemRules, policy.DeniedPaths,
		policy.DeniedNodes, policy.DeniedPathPrefixes, policy.AllowedBranches)
	if err != nil {
		t.Fatalf("rule expansion failed: %v", err)
	}
	seenWriteUnderEnv := 0
	for _, rule := range rules {
		if rule.Path != f.EnvRoot && !strings.HasPrefix(rule.Path, f.EnvRoot+string(os.PathSeparator)) {
			continue
		}
		if rule.Access&AccessWrite == 0 {
			continue
		}
		rel := strings.TrimPrefix(rule.Path, f.EnvRoot+string(os.PathSeparator))
		top := strings.SplitN(rel, string(os.PathSeparator), 2)[0]
		if rule.Path == f.EnvRoot {
			top = ". (the env root itself)"
		}
		if top != "cache" && top != "tmp" {
			t.Errorf("rule %s carries write under the installed env (only env/cache and env/tmp may): child=%q access=%s",
				rule.Path, top, movedAccessString(rule.Access))
		}
		seenWriteUnderEnv++
	}
	if seenWriteUnderEnv == 0 {
		t.Fatalf("no rule grants write under the installed env at all — the check would pass on nothing; fixture or derivation broken")
	}
}

// Instrument row: with the old in-work shape (the workspace env and the
// per-turn document cache inside the work folder) the top of the working
// folder is NOT writable — the denied-node chain runs through the working
// folder and the expansion enumerates its children. The row pins that
// mechanism and must stay green after the move, when the places live
// outside the working folder.
func TestKernelProbe_OldShapeTopLevelWritesStayBrokenTemp(t *testing.T) {
	if movedProbeChild() {
		return
	}
	f := movedProbeFixtureUnder(t, "")
	if err := os.MkdirAll(filepath.Join(f.Work, ".omnipus-document-cache"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.Work, ".omnipus", "env", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	installedTool := filepath.Join(f.Work, ".omnipus", "env", "bin", "installed-tool")
	if err := os.WriteFile(installedTool, []byte("#!/bin/sh\ntrue\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	roots := oldShapeAllowRoots(f)
	oldBin := filepath.Join(f.Work, ".omnipus", "env", "bin")
	// The last two probes are a MEASUREMENT, not an assertion: whether the
	// installed programs' folder is writable at TODAY's place under the
	// shipped policy. The verdict is logged from the run receipt; the row
	// itself pins only the touch/inner mechanism, never the bin outcome.
	script := fmt.Sprintf(`
if err=$( { printf 'top\n' > '%[1]s/top-file.txt'; } 2>&1 ); then echo "PROBE touch OK"; else echo "PROBE touch DENIED: $err"; fi
if err=$( { printf 'inner\n' > '%[1]s/sub/inner.txt'; } 2>&1 ); then echo "PROBE inner OK"; else echo "PROBE inner DENIED: $err"; fi
if err=$( { printf 'x' > '%[2]s/probe-newfile'; } 2>&1 ); then echo "PROBE bin-new-file OK"; else echo "PROBE bin-new-file DENIED: $err"; fi
if err=$( { printf 'x' >> '%[2]s/installed-tool'; } 2>&1 ); then echo "PROBE bin-append OK"; else echo "PROBE bin-append DENIED: $err"; fi
`+outsideProbeLine(f), f.Work, oldBin)
	cmd := movedProbeCommand(t, movedProbeTurnPolicy(t, f, roots), script)
	out := runMovedProbe(t, cmd)
	assertOutsideRefused(t, out, script)
	assertMovedMarkers(t, out, script, []string{"PROBE touch DENIED", "PROBE inner OK"})
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "PROBE bin-new-file") || strings.HasPrefix(line, "PROBE bin-append") {
			t.Logf("measurement: %s", line)
		}
	}
}
