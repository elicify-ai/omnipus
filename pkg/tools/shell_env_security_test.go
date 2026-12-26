// shell_env_security_test.go — regression pins for the ADR-090 per-turn bash
// environment composition, written against runtime-final-review.md R1 (major,
// must-fix) and R4. R2/R3 disposition pins are added to this file together
// with the R2 signature change so every run compiles.
//
// Sentinel discipline: only obviously fake sentinel values are created; no
// real credential material is ever generated, and failure messages report key
// names and boolean checks, never a dump of the host environment.

package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// Fake sentinel credentials. KEY NAMES are chosen so the #155 child-env
// allowlist (allowedChildEnvKeys plus the LC_/XDG_/OMNIPUS_CHILD_ prefixes)
// denies both names.
const (
	sentinelKeyA = "OMNIPUS_REVIEW_SENTINEL_SECRET"
	sentinelValA = "sentinel-secret-value-not-real-A"
	sentinelKeyB = "SENTINEL_REVIEW_BEARER_TOKEN"
	sentinelValB = "sentinel-bearer-value-not-real-B"
)

// setHostSentinels plants the fake sentinel credentials in the TEST PROCESS
// environment — the environ a nil base would materialize on the leaky path.
func setHostSentinels(t *testing.T) {
	t.Helper()
	t.Setenv(sentinelKeyA, sentinelValA)
	t.Setenv(sentinelKeyB, sentinelValB)
}

// assertNoSentinelInEnv fails naming the leaked KEY only (never the value,
// never a dump of the environment).
func assertNoSentinelInEnv(t *testing.T, env []string) {
	t.Helper()
	for _, kv := range env {
		if strings.HasPrefix(kv, sentinelKeyA+"=") || strings.HasPrefix(kv, sentinelKeyB+"=") {
			t.Fatalf("host sentinel key leaked into the composed child env: %q", kv[:strings.IndexByte(kv, '=')])
		}
	}
}

// assertComposedEnvWithinScrubbedBaseline is the R1 contract: the composed
// environment may contain ONLY keys from the scrubbed child baseline
// (sandbox.ScrubGatewayEnv) plus the composed PATH entry itself.
func assertComposedEnvWithinScrubbedBaseline(t *testing.T, env []string) {
	t.Helper()
	scrubbedKeys := make(map[string]bool)
	for _, kv := range sandbox.ScrubGatewayEnv() {
		if eq := strings.IndexByte(kv, '='); eq > 0 {
			scrubbedKeys[kv[:eq]] = true
		}
	}
	for _, kv := range env {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			continue
		}
		key := kv[:eq]
		if key != "PATH" && !scrubbedKeys[key] {
			t.Fatalf("composed env carries host key %q outside the scrubbed child baseline (R1 leak)", key)
		}
	}
}

// assertPATHShape checks the layering contract on the composed PATH: the
// workspace bin segment first, the inherited host PATH as the tail.
func assertPATHShape(t *testing.T, env []string, wsBin string) {
	t.Helper()
	pathValue, ok := envValue(env, "PATH")
	if !ok {
		t.Fatalf("composed env must carry PATH")
	}
	sep := string(os.PathListSeparator)
	if !strings.HasPrefix(pathValue, wsBin+sep) {
		t.Fatalf("composed PATH must lead with the workspace bin %q, got first segment %q", wsBin, firstSegment(pathValue, sep))
	}
	if hostPATH := os.Getenv("PATH"); hostPATH != "" && !strings.HasSuffix(pathValue, hostPATH) {
		t.Fatalf("composed PATH must keep the host PATH tail intact after the composed segments")
	}
}

func firstSegment(pathValue, sep string) string {
	if idx := strings.Index(pathValue, sep); idx >= 0 {
		return pathValue[:idx]
	}
	return pathValue
}

// workspaceEnvFixture creates the work folder below the data home with a fake
// managed-python script at the moved env's conventional bin directory — the
// layout storage's RuntimeEnvPaths discovers — and returns both paths. The
// caller owns the data home and pins OMNIPUS_HOME to it.
func workspaceEnvFixture(t *testing.T, home string) (ws, wsBin string) {
	t.Helper()
	ws = filepath.Join(home, "workspaces", "ws1", "work")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	wsReal, err := filepath.EvalSymlinks(ws)
	if err != nil {
		t.Fatal(err)
	}
	ws = wsReal
	wsBin = movedEnvBin(home, "ws1")
	if err := os.MkdirAll(wsBin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFakeManagedPython(t, wsBin)
	return ws, wsBin
}

// TestComposeExecutionEnvNilBaseStaysWithinScrubbedBaseline is the direct R1
// assertion: with a nil baseline and a generic layer present, the composition
// must materialize the SCRUBBED gateway baseline — never the raw host
// environ. RED on the pre-fix source: full os.Environ() was materialized and
// the sentinels (denied by the #155 allowlist) were carried into the child
// env.
func TestComposeExecutionEnvNilBaseStaysWithinScrubbedBaseline(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	setHostSentinels(t)
	_, wsBin := workspaceEnvFixture(t, home)

	rt := environmentsetup.RuntimeEnv{BinDirs: []string{wsBin}}
	env := composeExecutionEnv(nil, documentEnvLayer{}, rt)

	if env == nil {
		t.Fatalf("composition over a generic layer must materialize the scrubbed baseline, not stay nil")
	}
	// Sentinel check first: its failure names the leaked sentinel key, giving
	// an unmistakable RED, before the broader baseline-membership check.
	assertNoSentinelInEnv(t, env)
	assertComposedEnvWithinScrubbedBaseline(t, env)
	assertPATHShape(t, env, wsBin)
}

// TestComposeExecutionEnvNilBaseNothingToComposeReturnsNil pins the retained
// pre-ADR-090 behavior: a nil baseline with nothing to compose stays nil
// (documented byte-identical contract, retained by mandate).
func TestComposeExecutionEnvNilBaseNothingToComposeReturnsNil(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	setHostSentinels(t)

	got := composeExecutionEnv(nil, documentEnvLayer{}, environmentsetup.RuntimeEnv{})
	if got != nil {
		t.Fatalf("nil base with nothing to compose must return nil, got %d entries", len(got))
	}
}

// TestComposeExecutionEnvBrokenDocLayerWithGenericLayerStaysScrubbed covers
// the review's "ordinary" R1 combination: the document layer is BROKEN
// (truthful notice, never injected) while a generic workspace layer composes
// — the exact pairing that used to materialize the raw host environ.
func TestComposeExecutionEnvBrokenDocLayerWithGenericLayerStaysScrubbed(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	setHostSentinels(t)
	_, wsBin := workspaceEnvFixture(t, home)

	doc := documentEnvLayer{notice: "document runtime is not ready: fake reason"}
	rt := environmentsetup.RuntimeEnv{BinDirs: []string{wsBin}}

	env := composeExecutionEnv(nil, doc, rt)
	assertNoSentinelInEnv(t, env)
	assertComposedEnvWithinScrubbedBaseline(t, env)
	assertPATHShape(t, env, wsBin)
	// The broken doc layer must not inject its managed prefix either.
	if pathValue, _ := envValue(env, "PATH"); strings.Contains(pathValue, "toolchains/documents") {
		t.Fatalf("broken doc layer must keep its prefix out of the composed PATH")
	}
}

// TestComposeExecutionEnvDocReadyChildEnvStaysFiltered pins the doc-ready
// composition over a nil base: documentruntime.ChildEnvironment's filtered
// environment (non-nil by construction) carries no host sentinel and no
// generic injection changed it.
func TestComposeExecutionEnvDocReadyChildEnvStaysFiltered(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	setHostSentinels(t)

	layout := provisionLayout(t, home, "mia")
	doc := documentEnvLayer{layout: layout, ok: true}
	env := composeExecutionEnv(nil, doc, environmentsetup.RuntimeEnv{})

	assertNoSentinelInEnv(t, env)
	if pathValue, _ := envValue(env, "PATH"); !strings.HasPrefix(pathValue, layout.Bin) {
		t.Fatalf("doc-ready PATH must lead with the managed bin %q", layout.Bin)
	}
}

// TestComposeExecutionEnvBackgroundBaselineStaysScrubbed pins the background
// (non-god) spawn path: the sandboxLimitsEnv baseline is already scrubbed and
// the composition over it keeps it that way while preserving the proxy and
// npm injections that baseline exists to carry.
func TestComposeExecutionEnvBackgroundBaselineStaysScrubbed(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	setHostSentinels(t)
	ws, wsBin := workspaceEnvFixture(t, home)

	lim := sandbox.Limits{EgressProxyAddr: "127.0.0.1:9", WorkspaceDir: ws}
	base := sandboxLimitsEnv(lim)
	env := composeExecutionEnv(base, documentEnvLayer{}, environmentsetup.RuntimeEnv{BinDirs: []string{wsBin}})

	assertNoSentinelInEnv(t, env)
	for _, want := range []string{"HTTP_PROXY=http://127.0.0.1:9", "npm_config_cache=" + ws + "/.npm-cache"} {
		found := false
		for _, kv := range env {
			if kv == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("background baseline injection %q missing after composition", want)
		}
	}
	if pathValue, _ := envValue(env, "PATH"); !strings.HasPrefix(pathValue, wsBin+string(os.PathListSeparator)) {
		t.Fatalf("background composed PATH must lead with the workspace bin")
	}
}

// TestComposeExecutionEnvGodBaselinePreservesOperatorEnv pins the retained
// god-mode semantics (R4): the operator environment survives the composition
// by design; only gateway credential material is stripped beforehand.
func TestComposeExecutionEnvGodBaselinePreservesOperatorEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	setHostSentinels(t)
	t.Setenv("SENTINEL_REVIEW_OPERATOR_PREF", "operator-pref-survives-god-mode")
	t.Setenv("OMNIPUS_MASTER_KEY", "fake-master-key-not-real")
	t.Setenv("OMNIPUS_KEY_FILE", "/tmp/fake-keyfile-sentinel")
	t.Setenv("OMNIPUS_BEARER_TOKEN", "fake-bearer-not-real")
	_, wsBin := workspaceEnvFixture(t, home)

	env := composeExecutionEnv(scrubbedEnv(os.Environ()), documentEnvLayer{}, environmentsetup.RuntimeEnv{BinDirs: []string{wsBin}})

	for _, kv := range env {
		switch {
		case strings.HasPrefix(kv, "OMNIPUS_MASTER_KEY="),
			strings.HasPrefix(kv, "OMNIPUS_KEY_FILE="),
			strings.HasPrefix(kv, "OMNIPUS_BEARER_TOKEN="):
			t.Fatalf("gateway credential key leaked on the god path: %q", kv[:strings.IndexByte(kv, '=')])
		}
	}
	foundOperatorKey := false
	for _, kv := range env {
		if kv == "SENTINEL_REVIEW_OPERATOR_PREF=operator-pref-survives-god-mode" {
			foundOperatorKey = true
			break
		}
	}
	if !foundOperatorKey {
		t.Fatalf("god mode must preserve the operator environment by design; operator sentinel key missing")
	}
	assertPATHShape(t, env, wsBin)
}

// --- real-child assertions (foreground + background) -------------------------

// TestBashForegroundChildEnvScrubbedWhenGenericLayerComposesWithoutDocLayer
// proves R1 through a REAL sandboxed foreground child: doc layer absent
// (documentRuntime nil), an installed env present at its moved place — the
// composition must not hand the child the host environ.
func TestBashForegroundChildEnvScrubbedWhenGenericLayerComposesWithoutDocLayer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX shell")
	}
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	setHostSentinels(t)
	ws, wsBin := workspaceEnvFixture(t, home)

	// No SetDocumentRuntime: the doc layer is absent entirely (documentEnvLayer{}).
	tool, err := NewExecToolWithDeps(ws, true, nil, ExecToolDeps{GodMode: false})
	if err != nil {
		t.Fatal(err)
	}
	command := `printf 'sentinelA=%s\nsentinelB=%s\npath=%s\n' "$OMNIPUS_REVIEW_SENTINEL_SECRET" "$SENTINEL_REVIEW_BEARER_TOKEN" "$PATH"`
	result := tool.Execute(bashCtx(t), map[string]any{"command": command})
	if result.IsError {
		t.Fatalf("command must run: %s", result.ForLLM)
	}
	assertChildEnvReport(t, result.ForLLM, wsBin)
}

// TestBashForegroundChildEnvScrubbedWhenDocRuntimeBroken proves R1 with a
// WIRED but BROKEN document runtime (corrupt manifest, AD-3/T-42): the
// truthful notice must accompany the result and the child env must stay
// scrubbed while the generic layer composes.
func TestBashForegroundChildEnvScrubbedWhenDocRuntimeBroken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX shell")
	}
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	setHostSentinels(t)
	ws, wsBin := workspaceEnvFixture(t, home)

	layout := provisionLayout(t, home, "mia")
	if err := os.WriteFile(layout.Manifest, []byte(`{"revision":`), 0o644); err != nil {
		t.Fatal(err)
	}
	tool, err := NewExecToolWithDeps(ws, true, nil, ExecToolDeps{GodMode: false})
	if err != nil {
		t.Fatal(err)
	}
	tool.SetDocumentRuntime(layout)

	command := `printf 'sentinelA=%s\nsentinelB=%s\npath=%s\n' "$OMNIPUS_REVIEW_SENTINEL_SECRET" "$SENTINEL_REVIEW_BEARER_TOKEN" "$PATH"`
	result := tool.Execute(bashCtx(t), map[string]any{"command": command})
	if result.IsError {
		t.Fatalf("command must run despite the broken optional doc runtime: %s", result.ForLLM)
	}
	if !strings.Contains(result.ForLLM, "document runtime is not ready") {
		t.Fatalf("broken doc runtime must be reported truthfully: %s", result.ForLLM)
	}
	assertChildEnvReport(t, result.ForLLM, wsBin)
}

// TestBashBackgroundChildEnvStaysScrubbed pins the background spawn path end
// to end: already scrubbed before this lane's fix (sandboxLimitsEnv baseline)
// and must stay scrubbed after it, with the generic layer still composing.
func TestBashBackgroundChildEnvStaysScrubbed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX shell")
	}
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	setHostSentinels(t)
	ws, wsBin := workspaceEnvFixture(t, home)

	tool, err := NewExecToolWithDeps(ws, true, nil, ExecToolDeps{GodMode: false})
	if err != nil {
		t.Fatal(err)
	}
	tool.sessionManager = &SessionManager{sessions: make(map[string]*ProcessSession)}
	t.Cleanup(func() { tool.sessionManager.KillAll() })

	command := `printf 'sentinelA=%s\nsentinelB=%s\npath=%s\n' "$OMNIPUS_REVIEW_SENTINEL_SECRET" "$SENTINEL_REVIEW_BEARER_TOKEN" "$PATH" > env-report.txt`
	result := tool.Execute(bashCtx(t), map[string]any{"command": command, "run_in_background": true})
	if result.IsError {
		t.Fatalf("background start must succeed: %s", result.ForLLM)
	}

	// Wait for a COMPLETE report, not a merely-existing file (issue #1868):
	// the shell creates the redirect target before printf writes, so the
	// file can exist while still empty or partial, and asserting on it then
	// misreads an incomplete report as an R1 leak. The report is complete
	// once the FINAL `path=` line is present and newline-terminated.
	// (S1) A leak must not WAIT for that completeness: on every successful
	// read, fail at once on a newline-terminated sentinel line with a
	// non-empty value, so a child that leaks and then stalls (never writing
	// `path=`) fails with the leak message instead of timing out.
	report := filepath.Join(ws, "env-report.txt")
	deadline := time.Now().Add(10 * time.Second)
	var data []byte
	for {
		read, readErr := os.ReadFile(report)
		if readErr == nil {
			sentinelLeakFatal(t, read)
			if childEnvReportComplete(read) {
				data = read
				break
			}
		}
		if time.Now().After(deadline) {
			// Timeout diagnostics carry counts only — never report values.
			if readErr != nil {
				t.Fatalf("background child never wrote a complete env report (last read error: %v; bytes=0, lines=0)", readErr)
			}
			t.Fatalf("background child never wrote a complete env report (bytes=%d, lines=%d)", len(read), strings.Count(string(read), "\n"))
		}
		time.Sleep(20 * time.Millisecond)
	}
	assertChildEnvReport(t, string(data), wsBin)
}

// childEnvReportComplete reports whether the env report is complete: the
// final `path=` line is present and newline-terminated — the last bytes the
// child's printf writes, in one flush. An existing-but-partial file (the
// redirect creates the target before the write lands) stays incomplete.
func childEnvReportComplete(data []byte) bool {
	s := string(data)
	if !strings.HasSuffix(s, "\n") {
		return false
	}
	body := strings.TrimSuffix(s, "\n")
	if idx := strings.LastIndexByte(body, '\n'); idx >= 0 {
		body = body[idx+1:]
	}
	return strings.HasPrefix(body, "path=")
}

// sentinelLeakFatal fails the test with the R1 leak message when a COMPLETE
// (newline-terminated) sentinelA=/sentinelB= line carries a non-empty value.
// Safe to call on a report that is still being written: it never fires on a
// torn line and never prints the value. (S1 finding on #1868: a leak must
// fail fast even while the report is still incomplete.)
func sentinelLeakFatal(t *testing.T, report []byte) {
	t.Helper()
	if terminatedSentinelLeak(report) {
		t.Fatalf("child env report shows a non-empty sentinel line — R1 leak through the real child")
	}
}

// terminatedSentinelLeak judges a sentinel value only from a COMPLETE line.
// Splitting the report on "\n", every element is a newline-terminated line
// except a trailing unterminated one, which is TORN (still being written)
// and is skipped: a value is trusted only once its line is provably
// finished, so the leak verdict never rests on partial evidence. A torn
// non-empty prefix would in practice already imply a leak (written bytes
// never shrink and the value cannot become empty later), but the check does
// not rely on that; if a real leak is caught torn, the next poll — 20 ms
// later — sees the terminated line and fires, so fail-fast costs at most
// one poll cycle.
func terminatedSentinelLeak(report []byte) bool {
	s := string(report)
	lines := strings.Split(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		lines = lines[:len(lines)-1]
	}
	for _, line := range lines {
		if after, ok := strings.CutPrefix(line, "sentinelA="); ok && after != "" {
			return true
		}
		if after, ok := strings.CutPrefix(line, "sentinelB="); ok && after != "" {
			return true
		}
	}
	return false
}

// assertChildEnvReport checks a child-printed env report: sentinels UNSET,
// workspace bin present on the child PATH, host PATH tail intact. Values are
// fake sentinels; the failure path never prints the whole report or any
// sentinel value.
//
// Two failures are told apart (issue #1868):
//   - LEAK: a sentinel line is present but non-empty — the host sentinel
//     reached the real child. Keeps the loud R1 message; this is a leak
//     verdict even in a truncated report, because a non-empty sentinel value
//     can only come from the host environ.
//   - INCOMPLETE: a sentinelA/sentinelB/path line is missing entirely — the
//     child had not finished writing or died mid-report. Never a leak
//     verdict.
func assertChildEnvReport(t *testing.T, output, wsBin string) {
	t.Helper()
	// The child prints `sentinelA=%s` with plain `$VAR` expansion: unset
	// expands EMPTY, so a leak shows up as a non-empty value. The guard
	// requires both lines present AND empty (leak judgment here, presence
	// below) — through the SAME terminated-line judgment the wait loop uses
	// (S1: one authority for the leak verdict). A complete report's sentinel
	// lines are all newline-terminated, so this is equivalent for the
	// completed reports and foreground outputs asserted here.
	sentinelLeakFatal(t, []byte(output))
	var missing []string
	for _, prefix := range []string{"sentinelA=", "sentinelB=", "path="} {
		if !hasReportLine(output, prefix) {
			missing = append(missing, prefix)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("child env report is incomplete (missing line prefix(es): %s) — the child had not finished writing or died mid-report; not a leak verdict", strings.Join(missing, ", "))
	}
	pathValue := extractEnvVar(output, "path=")
	if !strings.Contains(pathValue, wsBin) {
		t.Fatalf("child PATH must still carry the workspace env bin %q (composition must keep working)", wsBin)
	}
	if hostPATH := os.Getenv("PATH"); hostPATH != "" && !strings.HasSuffix(pathValue, hostPATH) {
		t.Fatalf("child PATH must keep the host PATH tail intact")
	}
}

// hasReportLine reports whether output carries a line starting with prefix.
// extractEnvVar alone cannot do this: a missing line and an empty value both
// come back "".
func hasReportLine(output, prefix string) bool {
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

// TestScrubbedEnvGodModeCrossCheckAgainstChildAllowlist is the R4 disposition
// pin: everything god mode strips (the three gateway credential keys) is ALSO
// stripped by the real boundary — the #155 child-env allowlist. If the
// allowlist ever starts passing one of those keys through, this fires before
// the god-mode scrub's narrower list can drift below the authority. God mode
// PRESERVING the operator environment is intentional and pinned separately.
func TestScrubbedEnvGodModeCrossCheckAgainstChildAllowlist(t *testing.T) {
	t.Setenv("OMNIPUS_MASTER_KEY", "fake-master-key-not-real")
	t.Setenv("OMNIPUS_KEY_FILE", "/tmp/fake-keyfile-sentinel")
	t.Setenv("OMNIPUS_BEARER_TOKEN", "fake-bearer-not-real")
	t.Setenv("SENTINEL_REVIEW_OPERATOR_PREF", "operator-pref-survives-god-mode")

	godScrubbed := scrubbedEnv(os.Environ())
	for _, kv := range godScrubbed {
		switch {
		case strings.HasPrefix(kv, "OMNIPUS_MASTER_KEY="),
			strings.HasPrefix(kv, "OMNIPUS_KEY_FILE="),
			strings.HasPrefix(kv, "OMNIPUS_BEARER_TOKEN="):
			t.Fatalf("god-mode scrub failed to strip a gateway credential key")
		}
	}
	allowlisted := sandbox.ScrubGatewayEnv()
	for _, kv := range allowlisted {
		if strings.HasPrefix(kv, "OMNIPUS_MASTER_KEY=") || strings.HasPrefix(kv, "OMNIPUS_KEY_FILE=") || strings.HasPrefix(kv, "OMNIPUS_BEARER_TOKEN=") {
			t.Fatalf("child-env allowlist passes a gateway credential key; the god-mode three-key scrub has drifted below the real boundary")
		}
	}
	found := false
	for _, kv := range godScrubbed {
		if kv == "SENTINEL_REVIEW_OPERATOR_PREF=operator-pref-survives-god-mode" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("god mode must preserve the operator environment by design; benign operator key was stripped")
	}
}

// --- R2/R3 policy pins (with the single-snapshot signature) ------------------

// ctxForWorkspace builds the turn context the policy pins use.
func ctxForWorkspace(workspace string) context.Context {
	return WithTurnWorkspaceDir(WithAgentID(context.Background(), "mia"), workspace)
}

// TestTurnKernelPolicyUsesCallerResolvedRuntimeSnapshot pins R2: the kernel
// policy rides the SAME resolved RuntimeEnv the environment composition used.
// Passing the zero RuntimeEnv — the resolution-failure snapshot — while the
// workspace env IS resolvable on disk must compose NO generic rules: a second,
// later re-read would let the env PATH carry bins the kernel never granted
// (EACCES on installed tools) or vice versa. Re-introducing the internal
// re-resolution inside augmentKernelPolicy makes this test fail (mutation M3).
func TestTurnKernelPolicyUsesCallerResolvedRuntimeSnapshot(t *testing.T) {
	home := t.TempDir()
	// The policy rides resolved paths; resolve the temp home once so the expectations compare like for like.
	homeReal, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	home = homeReal
	t.Setenv(config.EnvHome, home)
	ws, _ := workspaceEnvFixture(t, home)

	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen})
	t.Cleanup(func() { sandbox.RegisterTurnPolicyBase(nil) })

	tool, err := NewExecToolWithDeps(ws, true, nil, ExecToolDeps{GodMode: false})
	if err != nil {
		t.Fatal(err)
	}
	ctx := ctxForWorkspace(ws)

	// The moved-places filter: any rule naming the keyed env or the keyed
	// document cache under the data home. Its own guard below proves it
	// matches the rule shapes it exists to reject — a filter that matched
	// nothing would make the zero-snapshot check pass on nothing.
	namesMovedPlace := func(rule sandbox.PathRule) bool {
		return strings.Contains(rule.Path, filepath.Join(home, "toolchains")) ||
			strings.Contains(rule.Path, filepath.Join(home, "cache"))
	}
	if !namesMovedPlace(sandbox.PathRule{Path: movedEnvRoot(home, "ws1")}) ||
		!namesMovedPlace(sandbox.PathRule{Path: movedCacheDir(home, "ws1")}) {
		t.Fatalf("check would pass on nothing: the moved-places filter matches no rule shape it exists to reject")
	}

	// The resolution-failure snapshot (zero RuntimeEnv) composes no generic
	// rules — even though the env exists on disk at its moved place and a
	// re-read would find it.
	zeroSnapshot := environmentsetup.RuntimeEnv{}
	policy, err := tool.turnKernelPolicy(ctx, ws, zeroSnapshot, documentEnvLayer{}, nil)
	if err != nil {
		t.Fatalf("zero-snapshot policy derivation failed: %v", err)
	}
	for _, rule := range policy.FilesystemRules {
		if namesMovedPlace(rule) {
			t.Fatalf("zero-snapshot policy must compose no generic rules, got %q", rule.Path)
		}
	}

	// The resolved snapshot composes the workspace env rules the env
	// composition's PATH segments actually need: read+execute on the env
	// subtree.
	resolved, err := runtimeEnvTurn(ws)
	if err != nil {
		t.Fatalf("resolve runtime env: %v", err)
	}
	policy, err = tool.turnKernelPolicy(ctx, ws, resolved, documentEnvLayer{}, nil)
	if err != nil {
		t.Fatalf("resolved-snapshot policy derivation failed: both snapshots ride one read: %v", err)
	}
	found := false
	filterMatches := 0
	for _, rule := range policy.FilesystemRules {
		if namesMovedPlace(rule) {
			filterMatches++
		}
		if rule.Path == movedEnvRoot(home, "ws1") &&
			rule.Access&sandbox.AccessRead != 0 && rule.Access&sandbox.AccessExecute != 0 {
			found = true
		}
	}
	if filterMatches == 0 {
		t.Fatalf("check would pass on nothing: the resolved snapshot carries no rule at any moved place, so the zero-snapshot rejection above could not have seen a violation")
	}
	if !found {
		t.Fatalf("resolved snapshot must grant read+execute on the moved env root")
	}
}

// TestAugmentKernelPolicyKeepsTurnWorkspaceWriteOverEnvSubtree pins the
// deliberate non-stripping property (review test-gap #2, R3): the generic
// layer's rules must NOT strip the covering workspace write rule — Landlock
// grants by union, so stripping it would silently revoke write across the
// whole turn workspace.
func TestAugmentKernelPolicyKeepsTurnWorkspaceWriteOverEnvSubtree(t *testing.T) {
	home := t.TempDir()
	// The policy rides resolved paths; resolve the temp home once so the expectations compare like for like.
	homeReal, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	home = homeReal
	t.Setenv(config.EnvHome, home)
	ws, _ := workspaceEnvFixture(t, home)

	base := sandbox.SandboxPolicy{FilesystemRules: []sandbox.PathRule{
		{Path: ws, Access: sandbox.AccessRead | sandbox.AccessWrite | sandbox.AccessExecute},
	}}
	tool, err := NewExecToolWithDeps(ws, true, nil, ExecToolDeps{GodMode: false})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := runtimeEnvTurn(ws)
	if err != nil {
		t.Fatalf("resolve runtime env: %v", err)
	}
	augmented, err := tool.augmentKernelPolicy(base, ws, rt, documentEnvLayer{})
	if err != nil {
		t.Fatalf("augment failed: %v", err)
	}

	if !anyRuleGrantsWriteOver(augmented.FilesystemRules, ws) {
		t.Fatalf("turn workspace write rule must survive augmentation (stripping it revokes the whole workspace)")
	}
	// The env now sits outside the work folder, so the preserved workspace
	// rule no longer covers it; its read+execute coverage comes from the
	// generic layer alone and must survive augmentation the same way.
	envReadExec := false
	for _, rule := range augmented.FilesystemRules {
		if rule.Path == movedEnvRoot(home, "ws1") &&
			rule.Access&sandbox.AccessRead != 0 && rule.Access&sandbox.AccessExecute != 0 {
			envReadExec = true
			break
		}
	}
	if !envReadExec {
		t.Fatalf("read+execute over the moved env root must survive augmentation: %+v", augmented.FilesystemRules)
	}
	if len(augmented.UnixSocketRules) != 1 || augmented.UnixSocketRules[0].Path != filepath.Clean(ws) {
		t.Fatalf("augment must keep exactly the cwd socket rule: %+v", augmented.UnixSocketRules)
	}
}

// TestAugmentKernelPolicyStripsWriteOnSharedStoreAncestorRule pins the R3
// DISPOSITION — the conservative broad strip — and its honest limitation:
//
//  1. With a base write rule that is an ANCESTOR of a published shared
//     generation (operator-misconfiguration posture: e.g. write over
//     $OMNIPUS_HOME), the strip clears that ancestor's write. If it was the
//     ONLY write coverage for the turn cwd inside that tree, augmentation
//     FAILS LOUDLY (os.ErrPermission) rather than silently spawning with the
//     wider boot profile — the availability cost of not weakening shared-store
//     isolation, surfaced as an honest refusal.
//  2. With a normal posture — a separate workspace write rule alongside the
//     ancestor — augmentation succeeds, the ancestor's write stays stripped
//     over the generation, and the workspace write survives.
//
// No rule-subtraction machinery is attempted: a rule split that is wrong
// under lexical-vs-resolved path mismatch would silently leave write on a
// path resolving INTO the store — worse than this availability cost.
func TestAugmentKernelPolicyStripsWriteOnSharedStoreAncestorRule(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.EnvHome, home)
	unlockPublished(t, home)

	// A real published shared generation through storage's lifecycle API, so
	// the fixture cannot drift from the runtime reader's layout.
	target, err := environmentsetup.BeginInstall(home, "", environmentsetup.ScopeShared)
	if err != nil {
		t.Fatalf("begin shared install: %v", err)
	}
	writeFakeManagedPython(t, filepath.Join(target.Prefix(), "bin"))
	published, err := target.Commit()
	if err != nil {
		t.Fatalf("commit shared generation: %v", err)
	}

	// The turn workspace INSIDE home: an ancestor rule over home covers both
	// the workspace and the shared store.
	ws := filepath.Join(home, "workspaces", "ws")
	if mkdirErr := os.MkdirAll(ws, 0o755); mkdirErr != nil {
		t.Fatal(mkdirErr)
	}
	rt, err := runtimeEnvTurn(ws)
	if err != nil {
		t.Fatalf("resolve runtime env: %v", err)
	}
	if len(rt.Shared) == 0 {
		t.Fatalf("fixture: published generation missing from the runtime view")
	}
	tool, err := NewExecToolWithDeps(ws, true, nil, ExecToolDeps{GodMode: false})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Ancestor-only write coverage: the strip removes the only write
	// coverage for the cwd → loud refusal, never a silent wider spawn.
	ancestorOnly := sandbox.SandboxPolicy{FilesystemRules: []sandbox.PathRule{
		{Path: home, Access: sandbox.AccessRead | sandbox.AccessWrite | sandbox.AccessExecute},
	}}
	_, err = tool.augmentKernelPolicy(ancestorOnly, ws, rt, documentEnvLayer{})
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("stripped-ancestor-only coverage must fail loudly with os.ErrPermission, got %v", err)
	}

	// 2. Normal posture: separate workspace write rule survives the strip.
	normal := sandbox.SandboxPolicy{FilesystemRules: []sandbox.PathRule{
		{Path: home, Access: sandbox.AccessRead | sandbox.AccessWrite | sandbox.AccessExecute},
		{Path: ws, Access: sandbox.AccessRead | sandbox.AccessWrite | sandbox.AccessExecute},
	}}
	augmented, err := tool.augmentKernelPolicy(normal, ws, rt, documentEnvLayer{})
	if err != nil {
		t.Fatalf("normal posture must augment cleanly: %v", err)
	}
	if anyRuleGrantsWriteOver(augmented.FilesystemRules, published.Dir) {
		t.Fatalf("no rule may carry write over the shared generation after the ancestor strip")
	}
	if !anyRuleGrantsWriteOver(augmented.FilesystemRules, ws) {
		t.Fatalf("workspace write rule must survive the ancestor strip")
	}
}

// anyRuleGrantsWriteOver reports whether any final rule carries WRITE over
// path (helper for the R3 pins; mirrors grantsWriteOver across a rule list).
func anyRuleGrantsWriteOver(rules []sandbox.PathRule, path string) bool {
	for _, rule := range rules {
		if grantsWriteOver(rule, path) {
			return true
		}
	}
	return false
}
