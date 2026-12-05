// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build linux

package preview

// T-125 (b), T-126 and T-128 (a)–(d) — office-preview spec §3.8 (BR-2,
// BR-2.4, BR-2.5; FR-065, FR-066; founder Q100 A), the REAL Linux rows of
// job `office-preview-real` (scripts/office-preview-real/real-tests.txt —
// a wiring note; scripts/ is not a test-author file).
//
// These tests build the gateway's startup rules WITH THE PRODUCTION CODE,
// exactly as the spec mandates for T-126: the §3.8 grant helper in
// pkg/preview/component (component.ConfinementStartupGrants) and the new
// boot sibling sandbox.DefaultBootPolicyForModel. Both do not exist yet, so
// this file does not compile on 24f2f912c — the spec's own RED staging
// (§13 note: "the new function and helper are introduced as stubs first if
// needed"): the developer lands compiling stubs, and from that moment every
// red here is a failing assertion carrying the real permission failure, not
// a compile failure. The pure-policy RED that compiles today lives in
// pkg/sandbox and pkg/preview/component.
//
// Oracles are the spec's texts and page counts, never a converter run: the
// BR-2.5 after-start sentences, StatusReady + "packaged: <slot>" sources,
// FX-DOCX6 → 6 pages with its source strings, the 30-page FX-PDF30 → 1
// page image for page "3", EACCES for the agent's derived policy, and the
// forced-re-exec machinery the T-114/Q1 B rows already use (the production
// reExecProcess code path is unix.Exec of the pre-resolved executable with
// the original argv and environment, pkg/gateway/rest_gateway_restart.go).

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/officepreview/realprograms"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

const (
	// Role dispatch for the forced re-exec, per test (set by the image that
	// applies the startup rules, read by the re-exec'd image).
	t126RoleEnv = "OMNIPUS_TEST_BOOTGRANT_ROLE"
	// Every staged artifact of one orchestration lives under this root, so
	// the re-exec'd image (and the unconfined helper) find it by env.
	t126BaseEnv = "OMNIPUS_TEST_BOOTGRANT_BASE"

	// t126ExecProbeArg is the exec probe's argv marker: the child execs the
	// path in argv[2] and reports the permission outcome on its exit code,
	// because functional_probe's probe has no exec operation.
	t126ExecProbeArg = "__boot-grant-exec-probe"
)

// Exec-probe exit codes (an errno cannot cross exec; the runner maps them
// back to labels).
const (
	t126ProbeStarted = 0
	t126ProbeEACCES  = 13
	t126ProbeEPERM   = 1
	t126ProbeOther   = 125
)

func init() {
	if len(os.Args) == 3 && os.Args[1] == t126ExecProbeArg {
		os.Exit(t126DoExecProbe(os.Args[2]))
	}
}

// t126DoExecProbe starts the program at path. The exit code says whether the
// program STARTED (permission to execute granted), not how the program fared.
func t126DoExecProbe(path string) int {
	cmd := exec.Command(path)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "exec probe: %v\n", err)
		switch {
		case errors.Is(err, unix.EACCES):
			return t126ProbeEACCES
		case errors.Is(err, unix.EPERM):
			return t126ProbeEPERM
		default:
			return t126ProbeOther
		}
	}
	// Started: its own exit status is the program's business.
	_ = cmd.Wait()
	return t126ProbeStarted
}

// t126RunExecProbe mirrors functionalRunProbe for the exec probe: the child
// goes through hooks (the agent shell spawn path) or runs plain (nil hooks,
// the unconfined control). The optional self override re-points the probe at
// a specific copy of the test binary (see functionalRunProbe). Returns "ok",
// "EACCES", "EPERM" or the failure.
func t126RunExecProbe(t *testing.T, hooks *spawnHooks, path, work string, selfOverride ...string) string {
	t.Helper()
	var self string
	var err error
	if len(selfOverride) > 0 {
		self = selfOverride[0]
	} else {
		self, err = os.Executable()
		require.NoError(t, err)
	}
	cmd := exec.Command(self, t126ExecProbeArg, path)
	cmd.Dir = work
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	cmd.Stdin = nil
	var release func()
	if hooks == nil {
		err = cmd.Start()
		if err == nil {
			release = func() {}
		}
	} else {
		require.Empty(t, hooks.unconfined, "T-125(b): unconfined probes are not evidence")
		require.NotNil(t, hooks.start, "T-125(b): the actual Linux start hook is required")
		release, err = hooks.start(cmd)
	}
	require.NoError(t, err, "probe start: %v", err)
	if release != nil {
		defer release()
	}
	runErr := cmd.Wait()
	if runErr == nil {
		return "ok"
	}
	var exitErr *exec.ExitError
	require.ErrorAs(t, runErr, &exitErr, "instrument: exec probe must report a status")
	switch exitErr.ExitCode() {
	case t126ProbeStarted:
		return "ok"
	case t126ProbeEACCES:
		return "EACCES"
	case t126ProbeEPERM:
		return "EPERM"
	default:
		return fmt.Sprintf("other(exit=%d)", exitErr.ExitCode())
	}
}

// t126Layout is one orchestration's staged world.
type t126Layout struct {
	Base        string // scratch root (outside /tmp and the data folder)
	Prefix      string // P
	Home        string // the gateway home (outside /tmp)
	Bin         string // P/bin/omnipus (copy of the test binary = the program file)
	ProbeBin    string // work-dir copy of the test binary: the per-turn rules cover the turn's WorkDir for exec and nothing else here, so probes must run from inside it
	OfficeSlot  string // P/share/omnipus/office (present or absent per scenario)
	PdfiumSlot  string // P/share/omnipus/pdfium
	OfficeSrc   string // pristine real LibreOffice (staged outside P)
	RendererSrc string // pristine real renderer release folder
}

// t126PinBase returns the staging root, mirroring functionalPinDataOutsideTmp.
func t126PinBase(t *testing.T) string {
	t.Helper()
	functionalPinDataOutsideTmp(t)
	base := os.Getenv("OMNIPUS_TEST_OFFICE_DATA_ROOT")
	if base == "" {
		var err error
		base, err = os.Getwd()
		require.NoError(t, err)
	}
	return base
}

// t126RequirePrefixOutside asserts, before anything else, that P is outside
// /opt, /usr, /tmp, $TMPDIR and the gateway home — the spec's T-126 guard:
// those are already granted (or writable), and the test could not see the
// defect from inside them.
func t126RequirePrefixOutside(t *testing.T, prefix, home string) {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(prefix)
	require.NoError(t, err)
	banned := []string{"/opt", "/usr"}
	for _, b := range banned {
		rb, bErr := filepath.EvalSymlinks(b)
		require.NoError(t, bErr)
		require.False(t, resolved == rb || strings.HasPrefix(resolved, rb+string(os.PathSeparator)),
			"T-126: prefix %s must lie outside %s, or the test cannot see the defect", prefix, b)
	}
	tmp, tmpErr := filepath.EvalSymlinks("/tmp")
	require.NoError(t, tmpErr)
	require.False(t, resolved == tmp || strings.HasPrefix(resolved, tmp+string(os.PathSeparator)),
		"T-126: prefix %s must lie outside /tmp", prefix)
	if tmpdir := os.Getenv("TMPDIR"); tmpdir != "" {
		if rt, err := filepath.EvalSymlinks(tmpdir); err == nil {
			require.False(t, resolved == rt || strings.HasPrefix(resolved, rt+string(os.PathSeparator)),
				"T-126: prefix %s must lie outside $TMPDIR (%s)", prefix, tmpdir)
		}
	}
	rh, hErr := filepath.EvalSymlinks(home)
	require.NoError(t, hErr)
	require.False(t, resolved == rh || strings.HasPrefix(resolved, rh+string(os.PathSeparator)),
		"T-126: prefix %s must lie outside the test's home %s", prefix, home)
}

// t126StagePrefix builds the T-126 world: P with its packaged slots (per the
// flags), P/bin/omnipus as a copy of the test binary, and a home outside
// /tmp. The office slot's manifest is written by the production writer; the
// renderer release folder ships its own packaged manifest.
func t126StagePrefix(t *testing.T, withOffice, withRenderer bool) *t126Layout {
	t.Helper()
	officeSrc, rendererSrc := realprograms.Roots(t, true, true)
	base, err := os.MkdirTemp(t126PinBase(t), "bootgrant-")
	require.NoError(t, err)
	t126RemoveBaseAtExit(t, base)
	layout := &t126Layout{
		Base:        base,
		Prefix:      filepath.Join(base, "prefix"),
		Home:        filepath.Join(base, "home"),
		OfficeSrc:   officeSrc,
		RendererSrc: rendererSrc,
		Bin:         filepath.Join(base, "prefix", "bin", "omnipus"),
		ProbeBin:    filepath.Join(base, "home", "scratch", "probe"),
	}
	layout.OfficeSlot = filepath.Join(layout.Prefix, "share", "omnipus", "office")
	layout.PdfiumSlot = filepath.Join(layout.Prefix, "share", "omnipus", "pdfium")
	// The prefix and home must EXIST before the outside-guard runs: it
	// resolves them with EvalSymlinks, which fails ENOENT on a path that is
	// not there yet (the failure mode the first real-fixture run hit).
	require.NoError(t, os.MkdirAll(filepath.Join(layout.Prefix, "bin"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(layout.Prefix, "share", "omnipus"), 0o755))
	require.NoError(t, os.MkdirAll(layout.Home, 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(layout.Home, "scratch"), 0o700))
	t126RequirePrefixOutside(t, layout.Prefix, layout.Home)
	self, err := os.Executable()
	require.NoError(t, err)
	q1bCopyFile(t, self, layout.Bin, 0o755)
	// The probe copy lives under the home's scratch dir on purpose: the
	// per-turn derivation grants the turn's WorkDir RWX (here: scratch) and
	// nothing else exec-able in this world, so a probe exec'd from the
	// binary's original location would die with EACCES before it ever
	// probed — a denial for the wrong reason (false pass).
	q1bCopyFile(t, self, layout.ProbeBin, 0o755)
	// functionalCopyTree is `cp -a <src> <dst>`: the destination must NOT
	// exist, or GNU cp nests the fixture inside it (office slot then lacks
	// program/soffice at its root — the failure mode the first real-fixture
	// run hit). cp -a creates the destination itself.
	if withOffice {
		functionalCopyTree(t, officeSrc, layout.OfficeSlot)
		require.NoError(t, component.WritePackagedOfficeManifest(layout.OfficeSlot, component.PackagedOfficeOptions{
			GOOS: "linux", GOARCH: runtime.GOARCH,
		}))
	} else {
		// The after-start scenarios need the pristine tree outside P.
		pristine := filepath.Join(base, "install-office")
		functionalCopyTree(t, officeSrc, pristine)
		layout.OfficeSrc = pristine
	}
	if withRenderer {
		functionalCopyTree(t, rendererSrc, layout.PdfiumSlot)
	} else {
		pristine := filepath.Join(base, "install-pdfium")
		functionalCopyTree(t, rendererSrc, pristine)
		layout.RendererSrc = pristine
		require.FileExists(t, filepath.Join(pristine, "manifest.json"),
			"BLOCKED: the real renderer fixture is an unpacked release folder and must carry its packaged manifest.json")
	}
	if withRenderer {
		require.FileExists(t, filepath.Join(layout.PdfiumSlot, "manifest.json"),
			"BLOCKED: the real renderer release folder must carry its packaged manifest.json")
	}
	return layout
}

// t126RemoveBaseAtExit arranges the staged bootgrant world's removal (D11:
// the worlds are 0.8–1.5 GB each and were never removed). Neither side of
// the re-exec can remove it directly: the staging parent's cleanups never
// run (unix.Exec replaces the process image), and the re-exec'd child ends
// its life CONFINED by the very startup rules under test, so the world is
// outside its reach. The staging parent therefore spawns an UNCONFINED
// detached cleaner before any rule exists, and this test's cleanup (both
// sides register it) only writes the trigger file under the home — the one
// folder the startup rules grant for writing. The cleaner removes the world
// and exits; a hard crash without a trigger leaves the world after the
// deadline rather than blocking forever.
func t126RemoveBaseAtExit(t *testing.T, base string) {
	t.Helper()
	// The cleaner polls the trigger once a second and, even without one
	// (a hard kill never reaches t.Cleanup), removes the world after
	// 15 minutes. Both call sites run before any rule is applied, so the
	// cleaner itself is never confined; it outlives this process.
	trigger := filepath.Join(base, "home", "remove-me")
	cleaner := exec.Command("sh", "-c", fmt.Sprintf(
		`deadline=$(($(date +%%s) + 900)); while [ ! -f %q ] && [ $(date +%%s) -lt $deadline ]; do sleep 1; done; rm -rf %q`,
		trigger, base))
	require.NoError(t, cleaner.Start(), "D11: the unconfined world cleaner must start")
	t.Cleanup(func() {
		if err := os.WriteFile(trigger, []byte("remove\n"), 0o600); err != nil {
			t.Logf("cleanup: could not write the removal trigger %s: %v", trigger, err)
		}
	})
}

// t126LayoutFor is every real T12x test's entry point. An unconfined first
// run stages a fresh world; a re-exec'd role RECONSTRUCTS the parent's world
// from the carried base instead of re-staging — the child already runs under
// the inherited startup rules and can create nothing outside them, and the
// rules name the parent's exact slot paths, so the child must use the same
// world, not a new one.
func t126LayoutFor(t *testing.T, withOffice, withRenderer bool) *t126Layout {
	t.Helper()
	if os.Getenv(t126RoleEnv) == "" {
		return t126StagePrefix(t, withOffice, withRenderer)
	}
	base := os.Getenv(t126BaseEnv)
	require.NotEmpty(t, base, "instrument: the re-exec'd image must carry the staged base")
	t126RemoveBaseAtExit(t, base)
	layout := &t126Layout{
		Base:     base,
		Prefix:   filepath.Join(base, "prefix"),
		Home:     filepath.Join(base, "home"),
		Bin:      filepath.Join(base, "prefix", "bin", "omnipus"),
		ProbeBin: filepath.Join(base, "home", "scratch", "probe"),
	}
	layout.OfficeSlot = filepath.Join(layout.Prefix, "share", "omnipus", "office")
	layout.PdfiumSlot = filepath.Join(layout.Prefix, "share", "omnipus", "pdfium")
	return layout
}

// t126GrantsAndPolicy builds the startup rules with the production code,
// exactly as the spec's T-126 mandates (BR-2.2): the §3.8 grant helper, then
// the new boot sibling (nil allowed paths — the Linux exec-path seed is
// empty).
func t126GrantsAndPolicy(t *testing.T, layout *t126Layout) ([]string, *sandbox.SandboxPolicy) {
	t.Helper()
	resolver := &component.Resolver{Home: layout.Home, Executable: layout.Bin}
	grants, grantNotes := component.ConfinementStartupGrants(resolver)
	t.Logf("§3.8: startup grants=%v notes=%v", grants, grantNotes)
	policy := sandbox.DefaultBootPolicyForModel(sandbox.FilesystemModelConfined, layout.Home, nil, nil, nil, nil, grants)
	return grants, &policy
}

// t126ApplyAndReexec applies the startup rules to a locked thread and
// re-execs through the production reExecProcess code path (unix.Exec of the
// pre-resolved executable with the original argv and environment). Only
// returns on failure.
func t126ApplyAndReexec(t *testing.T, layout *t126Layout, grants []string, policy *sandbox.SandboxPolicy, role string) {
	t.Helper()
	require.NoError(t, os.Setenv("TMPDIR", filepath.Join(layout.Home, "scratch")))
	require.NoError(t, os.Setenv(t126RoleEnv, role))
	require.NoError(t, os.Setenv(t126BaseEnv, layout.Base))
	runtime.LockOSThread()
	backend, ok := sandbox.NewLinuxBackend()
	require.True(t, ok, "BLOCKED: enforcing Linux Landlock unavailable — required by §3.8; an unconfined run fails, never skips")
	require.NoError(t, backend.ApplyWithMode(*policy, sandbox.ModeEnforce))
	require.True(t, backend.EnforcingChildren(), "§3.8: no unconfined acceptance")
	err := unix.Exec(layout.Bin, os.Args, os.Environ())
	t.Fatalf("§3.8 forced re-exec of %s: %v", layout.Bin, err)
}

// t126InstallStartupRules is the re-exec'd image's first breath, and it does
// what the gateway does: the spec's T-126 and T-128(d) have the new image
// APPLY its own startup rules, and BR-2.5 needs the grant record —
// ConfinementStartupGrants → DefaultBootPolicyForModel →
// RecordStartupGrants → ApplyWithMode → component.SetStartupGrants, the
// gateway's exact sequence (pkg/gateway/sandbox_apply.go). A fresh backend
// object enforces nothing until ApplyWithMode runs.
func t126InstallStartupRules(t *testing.T, layout *t126Layout) {
	t.Helper()
	require.Equal(t, layout.Base, os.Getenv(t126BaseEnv), "instrument: staged base carried through the re-exec")
	backend, ok := sandbox.NewLinuxBackend()
	require.True(t, ok, "BLOCKED: enforcing Linux Landlock unavailable — required by §3.8; an unconfined run fails, never skips")
	grants, policy := t126GrantsAndPolicy(t, layout)
	rec, recordNotes := RecordStartupGrants(*policy, grants)
	require.NoError(t, backend.ApplyWithMode(*policy, sandbox.ModeEnforce))
	require.True(t, backend.EnforcingChildren(), "§3.8: the re-exec'd image must re-apply its own startup rules and enforce them (no unconfined acceptance)")
	component.SetStartupGrants(rec)
	// The gateway registers the per-turn base right after the enforcing
	// apply (pkg/gateway/sandbox_apply.go); without it KernelPolicyForTurn
	// yields no policy and T-125(b)'s spawn path would confine nothing.
	// The allowance lists are nil: this boot carries no operator allowances,
	// so the gateway's connectPortsFromRules would derive nothing either.
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{
		HomePath: layout.Home,
		Model:    sandbox.FilesystemModelConfined,
	})
	t.Logf("§3.8: startup rules re-applied and the BR-2.5 record installed; record notes=%v", recordNotes)
}

// TestT125B_RealAgentPolicyNeverReachesTheGrants (T-125 b, BR-2.4): under
// T-126's startup rules applied to the whole process, a child started
// through the agent shell spawn path with the agent's DERIVED PER-TURN
// policy cannot read the office slot's manifest nor execute the renderer
// program (EACCES both); the same two actions by an unconfined control
// process succeed.
func TestT125B_RealAgentPolicyNeverReachesTheGrants(t *testing.T) {
	layout := t126LayoutFor(t, true, true)
	if os.Getenv(t126RoleEnv) == "" {
		// Unconfined controls, before any rule exists.
		manifest := filepath.Join(layout.OfficeSlot, "manifest.json")
		controlRead := functionalRunProbe(t, nil, "read", manifest, layout.Home, layout.ProbeBin)
		require.Equal(t, "ok", controlRead.Errno, "T-125(b) control: the manifest is readable before the rules")
		rendererProgram := t126RendererProgram(t, layout)
		controlExec := t126RunExecProbe(t, nil, rendererProgram, layout.Home, layout.ProbeBin)
		require.Equal(t, "ok", controlExec, "T-125(b) control: the renderer program starts unconfined")
		require.NoError(t, os.WriteFile(filepath.Join(layout.Home, "control-ok"), []byte(controlRead.Errno+","+controlExec+"\n"), 0o600))
		grants, policy := t126GrantsAndPolicy(t, layout)
		t126ApplyAndReexec(t, layout, grants, policy, "child")
	}
	// Enforced image: prove the controls really ran, then deny. The proof
	// file lives under the home — the startup rules grant the home for
	// reading and writing, and the enforced image must be able to read it.
	raw, err := os.ReadFile(filepath.Join(layout.Home, "control-ok"))
	require.NoError(t, err, "T-125(b): the unconfined controls must have run before the rules")
	require.Equal(t, "ok,ok\n", string(raw), "T-125(b): unconfined controls must succeed")
	t126InstallStartupRules(t, layout)

	work := filepath.Join(layout.Home, "scratch")
	agentPolicy, err := sandbox.KernelPolicyForTurn(fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined})
	require.NoError(t, err, "T-125(b): the real tool seam must produce the agent's per-turn policy")
	hooks := spawnHooks{start: func(cmd *exec.Cmd) (func(), error) {
		return sandbox.StartLockedWithPolicyHeld(cmd, agentPolicy)
	}}
	manifest := filepath.Join(layout.OfficeSlot, "manifest.json")
	deniedRead := functionalRunProbe(t, &hooks, "read", manifest, work, layout.ProbeBin)
	t.Logf("T-125(b): agent-policy manifest read=%s", deniedRead.Errno)
	require.Equal(t, "EACCES", deniedRead.Errno,
		"T-125(b): the agent's derived per-turn policy must deny the startup-granted office slot (BR-2.4)")

	rendererProgram := t126RendererProgram(t, layout)
	deniedExec := t126RunExecProbe(t, &hooks, rendererProgram, work, layout.ProbeBin)
	t.Logf("T-125(b): agent-policy renderer exec=%s", deniedExec)
	require.Equal(t, "EACCES", deniedExec,
		"T-125(b): the agent's derived per-turn policy must deny executing the startup-granted renderer program (BR-2.4)")
}

// t126RendererProgram returns the renderer program's absolute path from the
// staged slot's manifest.
func t126RendererProgram(t *testing.T, layout *t126Layout) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(layout.PdfiumSlot, "manifest.json"))
	require.NoError(t, err)
	var manifest struct {
		Executable string `json:"executable"`
	}
	require.NoError(t, json.Unmarshal(raw, &manifest), "instrument: renderer manifest must name its executable")
	require.NotEmpty(t, manifest.Executable)
	return filepath.Join(layout.PdfiumSlot, filepath.FromSlash(manifest.Executable))
}

// t126DocxFixture returns the FX-DOCX6 source fixture, failing the test with
// the same instrument message as before if the source fixtures lost it. It
// returns a struct (never nil), so the not-found failure stays a loud Fatalf
// rather than a nil result the caller would have to interpret.
func t126DocxFixture(t *testing.T) functionalDocument {
	t.Helper()
	for _, doc := range functionalDocuments(t) {
		if doc.ID == "FX-DOCX6" {
			return doc
		}
	}
	t.Fatalf("instrument: FX-DOCX6 missing from the source fixtures")
	return functionalDocument{}
}
