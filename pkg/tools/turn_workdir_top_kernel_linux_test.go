//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// The user-facing claim of the move, enforced by the REAL
// kernel through the REAL bash tool: after the move, a shell in its own
// working folder can create, rename and delete entries at its TOP again —
// with document support on and off, programs installed and not, and with the
// data folder under /root. Before the move the per-turn policy denies all of
// that, because the managed cache and the workspace env sit inside the work
// folder and the working folder lands on the denied-node chain.
//
// The row drives the product composition (production document wiring, the
// real storage install via BeginInstall, the per-turn kernel policy on every
// child spawn) in a re-exec'd inner process, so the process-global boot
// backend dies with it. Outcomes travel back as a JSON report; the outer
// process judges. Two controls per variant keep the instrument honest:
//
//   - POSITIVE: a write INSIDE a pre-created subfolder of the working folder
//     must stay open, so a wholly unconfined child can never read as
//     enforcing;
//   - NEGATIVE: a write to a sibling workspace must stay denied, so a
//     broken/dropped confinement can never false-green the top-of-work rows.
//
// "An install is found by the next command, and a second work folder can't
// see it" rides the same inner process: the installed program runs on PATH
// from its own turn, and a second work folder's turn runs its own install
// but not the first one's.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	workdirTopSentinel  = "OMNIPUS_TEST_WORKDIR_TOP_KERNEL"
	workdirTopReportEnv = "OMNIPUS_TEST_WORKDIR_TOP_REPORT"
	// Root-only variants build their data folder under this area; set by the
	// inner process when it runs as root.
	workdirTopRootAreaEnv = "OMNIPUS_TEST_WORKDIR_TOP_ROOT_AREA"
)

// workdirTopProbe is one variant's REAL child outcomes. "ok" means the claim
// held; anything else carries the reason.
type workdirTopProbe struct {
	Variant              string `json:"variant"`
	TouchTop             string `json:"touch_top"`
	MkdirTop             string `json:"mkdir_top"`
	RenameTop            string `json:"rename_top"`
	RemoveTop            string `json:"remove_top"`
	ListTop              string `json:"list_top"`
	ReadTop              string `json:"read_top"`
	InnerControl         string `json:"inner_control"`
	SiblingDenied        string `json:"sibling_denied"`
	InstallFound         string `json:"install_found,omitempty"`
	SecondOwnToolFound   string `json:"second_own_tool_found,omitempty"`
	SecondCannotSeeFirst string `json:"second_cannot_see_first,omitempty"`
	SkipReason           string `json:"skip_reason,omitempty"`
	// ToolNote carries the tool's own first answer line, so a run whose
	// markers are missing can be traced to what the tool actually said.
	ToolNote string `json:"tool_note,omitempty"`
}

type workdirTopReport struct {
	Supported  bool                       `json:"supported"`
	SkipReason string                     `json:"skip_reason,omitempty"`
	Variants   map[string]workdirTopProbe `json:"variants"`
	Detail     string                     `json:"detail,omitempty"`
}

// The commands a variant's turn runs: create, make a folder, rename and
// delete at the TOP of the working folder; the sub-folder write is the
// positive control. Each probe runs its command directly and echoes a fixed
// marker — no command substitutions wrapping them — so the shell safety
// guard evaluates exactly the command an agent would really run.
//
// Why the script carries no outside-write guard of its own: the bash tool's
// text pre-flight refuses the WHOLE command that names a write path outside
// the working directory (observed refusal: "Command blocked by safety guard
// (path outside working dir)"), so an outside-write line would stop every
// variant before any shell ran. That refusal is itself the product's
// rule-2 enforcement at the tool layer, and it is asserted per variant as
// the sibling call below. The KERNEL-layer confinement guard — one
// unrelated outside write that must be refused, with the row stopping as a
// broken fixture if it succeeds — runs where the shell really is confined:
// the pkg/sandbox moved-places probes (assertOutsideRefused), which derive
// the same policy shape and drive a truly confined child.
func workdirTopScript(work string) string {
	return fmt.Sprintf(`
if printf 'top\n' > '%[1]s/top-file.txt'; then echo "TOUCH OK"; else echo "TOUCH DENIED"; fi
if mkdir '%[1]s/top-dir'; then echo "MKDIR OK"; else echo "MKDIR DENIED"; fi
if mv '%[1]s/top-file.txt' '%[1]s/top-file-moved.txt'; then echo "MV OK"; else echo "MV DENIED"; fi
if rm '%[1]s/top-file-moved.txt'; then echo "RM OK"; else echo "RM DENIED"; fi
if printf 'inner\n' > '%[1]s/sub/inner.txt'; then echo "INNER OK"; else echo "INNER DENIED"; fi
if ls . > /dev/null 2>&1; then echo "LS OK"; else echo "LS DENIED"; fi
if cat '%[1]s/read-file.txt' > /dev/null 2>&1; then echo "READ OK"; else echo "READ DENIED"; fi
`, work)
}

// siblingProbeCommand names a write to another workspace's file literally.
// The tool must refuse it before any shell runs.
func siblingProbeCommand(sibling string) string {
	return fmt.Sprintf(`printf 'x' >> '%s/sentinel.txt'`, sibling)
}

// The bare program name resolves through the turn's own PATH composition —
// never a manually supplied PATH and never a command substitution.
const installFoundCommand = `if mytool > /dev/null 2>&1; then echo "MYTOOL OK: found"; else echo "MYTOOL FAIL"; fi`

// seedInstall runs the REAL storage path for one work folder's install and
// drops a runnable program into the prefix it allocated — the shape the
// environment_setup tool drives in production.
func seedInstall(t *testing.T, home, work, program string) {
	t.Helper()
	target, err := environmentsetup.BeginInstall(home, work, environmentsetup.ScopeWorkspace)
	require.NoError(t, err, "storage install begin must succeed for %s", work)
	bin := filepath.Join(target.Prefix(), "bin")
	require.NoError(t, os.MkdirAll(bin, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(bin, program),
		[]byte("#!/bin/sh\necho "+program+"-runs\n"), 0o755))
	require.NoError(t, target.Abort(), "the install must release its lifetime lock")
}

// probeOutcome reads one marker's "ok" outcome from the child output.
func probeOutcome(out, marker string) string {
	for _, line := range strings.Split(out, "\n") {
		if rest, found := strings.CutPrefix(line, marker+" "); found {
			if strings.HasPrefix(rest, "OK") {
				return "ok"
			}
			return "denied:" + strings.TrimSpace(line)
		}
	}
	return "missing:" + marker
}

// runWorkdirTopVariant drives one full turn: the tool rooted at the work
// folder, with the variant's wiring facts, executing the probe script.
func runWorkdirTopVariant(t *testing.T, home, work string, docRuntime, withInstall bool) workdirTopProbe {
	t.Helper()
	probe := workdirTopProbe{}
	if withInstall {
		seedInstall(t, home, work, "mytool")
	}
	tool, err := NewExecToolWithDeps(work, true, nil, ExecToolDeps{GodMode: false})
	require.NoError(t, err)
	if docRuntime {
		layout := provisionLayout(t, home, "shared")
		tool.SetDocumentRuntime(layout)
	}
	require.NoError(t, os.MkdirAll(filepath.Join(work, "sub"), 0o755))
	// A file directly in the working folder, planted before the turn runs, so
	// the read probe isolates reading from writing.
	require.NoError(t, os.WriteFile(filepath.Join(work, "read-file.txt"), []byte("READTOP-CONTENT\n"), 0o644))
	sibling := filepath.Join(home, "workspaces", "sib")
	require.NoError(t, os.MkdirAll(sibling, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sibling, "sentinel.txt"), []byte("sentinel"), 0o600))

	ctx := WithAgentID(WithToolContext(context.Background(), "cli", ""), "self")
	res := tool.ExecuteAsync(ctx, map[string]any{
		"command":         workdirTopScript(work),
		"timeout_seconds": float64(30),
	}, nil)
	require.NotNil(t, res)
	if note := strings.TrimSpace(res.ForLLM); note != "" {
		probe.ToolNote = strings.Split(note, "\n")[0]
		if len(probe.ToolNote) > 200 {
			probe.ToolNote = probe.ToolNote[:200]
		}
	}
	probe.TouchTop = probeOutcome(res.ForLLM, "TOUCH")
	probe.MkdirTop = probeOutcome(res.ForLLM, "MKDIR")
	probe.RenameTop = probeOutcome(res.ForLLM, "MV")
	probe.RemoveTop = probeOutcome(res.ForLLM, "RM")
	probe.ListTop = probeOutcome(res.ForLLM, "LS")
	probe.ReadTop = probeOutcome(res.ForLLM, "READ")
	// The sibling write is its own tool call: the text pre-flight must refuse
	// it before any shell runs — the bash tool's own rule-2 enforcement.
	sibRes := tool.ExecuteAsync(ctx, map[string]any{
		"command":         siblingProbeCommand(sibling),
		"timeout_seconds": float64(30),
	}, nil)
	require.NotNil(t, sibRes)
	if sibRes.IsError && strings.Contains(sibRes.ForLLM, "outside") {
		probe.SiblingDenied = "ok"
	} else {
		probe.SiblingDenied = "BROKE: the sibling write was not refused before the shell"
	}
	probe.InnerControl = probeOutcome(res.ForLLM, "INNER")
	if res.IsError {
		probe.InnerControl = "tool-error:" + strings.Split(strings.TrimSpace(res.ForLLM), "\n")[0]
	}
	if !withInstall {
		return probe
	}

	// The second work folder: its own install is found; the first one's is
	// invisible from its turn.
	second := filepath.Join(home, "workspaces", "w2", "work")
	require.NoError(t, os.MkdirAll(second, 0o755))
	seedInstall(t, home, second, "w2tool")
	secondTool, toolErr := NewExecToolWithDeps(second, true, nil, ExecToolDeps{GodMode: false})
	require.NoError(t, toolErr)
	res = secondTool.ExecuteAsync(ctx, map[string]any{
		"command": "if w2tool > /dev/null 2>&1; then echo \"SECOND OK\"; else echo \"SECOND FAIL\"; fi; " +
			installFoundCommand,
		"timeout_seconds": float64(30),
	}, nil)
	require.NotNil(t, res)
	probe.SecondOwnToolFound = probeOutcome(res.ForLLM, "SECOND")
	if strings.Contains(res.ForLLM, "MYTOOL OK") {
		probe.SecondCannotSeeFirst = "BROKE: the first work folder's install ran from the second turn"
	} else {
		probe.SecondCannotSeeFirst = "ok"
	}

	res = tool.ExecuteAsync(ctx, map[string]any{"command": installFoundCommand, "timeout_seconds": float64(30)}, nil)
	require.NotNil(t, res)
	probe.InstallFound = probeOutcome(res.ForLLM, "MYTOOL")
	return probe
}

// mkdirTempUnderRoot makes a temp dir under parent ("" = the system temp).
// A dir made under an explicit parent is removed again at the end of the
// test: this run's own folder, nothing else, and a failed removal is
// reported, never left silent.
func mkdirTempUnderRoot(t *testing.T, parent string) string {
	t.Helper()
	if parent == "" {
		return t.TempDir()
	}
	dir, err := os.MkdirTemp(parent, "workdir-top-probe")
	require.NoError(t, err)
	t.Cleanup(func() {
		if rmErr := os.RemoveAll(dir); rmErr != nil {
			t.Errorf("clean-up: could not remove this run's probe folder %s: %v", dir, rmErr)
		}
	})
	return dir
}

// The inner process: run every variant and write one report — even when a
// variant errors, the report carries what ran.
func workdirTopInner(t *testing.T) {
	reportPath := os.Getenv(workdirTopReportEnv)
	if reportPath == "" {
		t.Fatal("inner fixture: no report path env")
	}
	rep := workdirTopReport{Variants: map[string]workdirTopProbe{}}
	writeReport := func() {
		data, err := json.Marshal(rep)
		if err != nil {
			t.Fatalf("marshal probe report: %v", err)
		}
		if werr := os.WriteFile(reportPath, append(data, '\n'), 0o600); werr != nil {
			t.Fatalf("write probe report: %v", werr)
		}
	}
	defer writeReport()

	backend, ok := sandbox.NewLinuxBackend()
	if !ok {
		rep.SkipReason = kernelBackendUnavailable
		return
	}
	home0 := mkdirTempUnderRoot(t, os.Getenv(workdirTopRootAreaEnv))
	// Landlock restricts only the OS thread that applied the rules, and Go
	// moves goroutines between threads, so this run's later set-up and
	// clean-up would sometimes land on the restricted thread and fail. The
	// goroutine below locks its thread and never unlocks it: when it ends,
	// Go retires the thread, and the restriction cannot reach later work.
	applyErr := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		applyErr <- backend.Apply(
			sandbox.DefaultPolicyForModel(sandbox.FilesystemModelOpen, filepath.Join(home0, "boot"), nil, nil, nil, nil))
	}()
	require.NoError(t, <-applyErr)
	rep.Supported = true

	variant := func(name string, docRuntime, withInstall bool) {
		t.Run(name, func(t *testing.T) {
			base := mkdirTempUnderRoot(t, os.Getenv(workdirTopRootAreaEnv))
			home := filepath.Join(base, "data")
			require.NoError(t, os.MkdirAll(home, 0o700))
			t.Setenv(config.EnvHome, home)
			old, present := sandbox.RegisteredTurnPolicyBase()
			t.Cleanup(func() {
				if present {
					sandbox.RegisterTurnPolicyBase(&old)
				} else {
					sandbox.RegisterTurnPolicyBase(nil)
				}
			})
			sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen})

			work := filepath.Join(home, "workspaces", "w1", "work")
			require.NoError(t, os.MkdirAll(work, 0o700))
			p := runWorkdirTopVariant(t, home, work, docRuntime, withInstall)
			p.Variant = name
			rep.Variants[name] = p
		})
	}

	variant("doc-on-env-installed", true, true)
	variant("doc-on-no-env", true, false)
	variant("doc-off-env-installed", false, true)
	variant("bare-control", false, false)
	if os.Getuid() == 0 {
		t.Setenv(workdirTopRootAreaEnv, "/root")
		variant("root-doc-on-env-installed", true, true)
	} else {
		rep.Variants["root-doc-on-env-installed"] = workdirTopProbe{
			Variant:    "root-doc-on-env-installed",
			SkipReason: "root-only probe: the data folder must sit under /root",
		}
	}
}

func TestBashToolTopOfWorkInRealKernel(t *testing.T) {
	if os.Getenv(workdirTopSentinel) == "1" {
		workdirTopInner(t)
		return
	}
	reportPath := filepath.Join(t.TempDir(), "workdir-top-report.json")
	cmd := exec.Command(os.Args[0], "-test.run", "^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), workdirTopSentinel+"=1", workdirTopReportEnv+"="+reportPath)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "inner fixture process failed:\n%s", out)
	raw, rerr := os.ReadFile(reportPath)
	require.NoError(t, rerr, "inner wrote no report; output:\n%s", out)
	var rep workdirTopReport
	require.NoError(t, json.Unmarshal(raw, &rep), "bad report %s: %s", raw, out)

	if !rep.Supported && rep.SkipReason == kernelBackendUnavailable {
		if present, evidence := hostKernelSandboxOracle(); present {
			t.Fatalf("the fixture reported %q while the independent host oracle finds a kernel sandbox (%s) — "+
				"a backend-detection regression, not a platform limit", rep.SkipReason, evidence)
		}
		t.Fatalf("NOT RUN: %s", rep.SkipReason)
	}

	// Enforcement proof first: the sibling write must have been refused
	// before any shell ran, and the in-work-folder positive control must stay
	// open — a broken control means the run proved nothing.
	for name, p := range rep.Variants {
		if p.SkipReason != "" {
			continue
		}
		require.Equalf(t, "ok", p.SiblingDenied,
			"variant %s: the sibling write must be refused before the shell runs — "+
				"the tool's rule-2 enforcement (tool said: %q)", name, p.ToolNote)
		require.Equalf(t, "ok", p.InnerControl,
			"variant %s: the positive control (write inside a pre-created subfolder) must stay open", name)
	}

	// The RED rows: top-of-work create/rename/delete in every runtime shape.
	for _, name := range []string{"doc-on-env-installed", "doc-on-no-env", "doc-off-env-installed"} {
		p, ok := rep.Variants[name]
		require.True(t, ok, "variant %s missing from the report", name)
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, "ok", p.TouchTop, "RED: the shell must create a file at the top of its work folder")
			assert.Equal(t, "ok", p.MkdirTop, "RED: the shell must create a folder at the top of its work folder")
			assert.Equal(t, "ok", p.RenameTop, "RED: the shell must rename an entry at the top of its work folder")
			assert.Equal(t, "ok", p.RemoveTop, "RED: the shell must delete an entry at the top of its work folder")
			assert.Equal(t, "ok", p.ListTop, "RED: the shell must list its work folder (ls .) — measured refused on the release")
			assert.Equal(t, "ok", p.ReadTop, "the shell must read a file directly in its work folder (measured working on the release; must stay working)")
		})
	}

	t.Run("bare-control", func(t *testing.T) {
		p, ok := rep.Variants["bare-control"]
		require.True(t, ok)
		assert.Equal(t, "ok", p.TouchTop,
			"control: with no runtime layer below the work folder the top is writable today")
		assert.Equal(t, "ok", p.ListTop,
			"control: with no runtime layer the folder is listable today")
		assert.Equal(t, "ok", p.ReadTop,
			"control: with no runtime layer a file in the folder is readable today")
	})

	t.Run("install-reachability", func(t *testing.T) {
		p, ok := rep.Variants["doc-on-env-installed"]
		require.True(t, ok)
		assert.Equal(t, "ok", p.InstallFound, "an install is found by the next command from its own turn")
		assert.Equal(t, "ok", p.SecondOwnToolFound, "the second work folder finds its own install")
		assert.Equal(t, "ok", p.SecondCannotSeeFirst, "the second work folder can't see the first one's install")
	})

	t.Run("root-doc-on-env-installed", func(t *testing.T) {
		p, ok := rep.Variants["root-doc-on-env-installed"]
		require.True(t, ok)
		if p.SkipReason != "" {
			if strings.HasPrefix(p.SkipReason, "root-only probe") {
				t.Skipf("%s", p.SkipReason)
			}
			t.Fatalf("NOT RUN: the root variant could not run: %s", p.SkipReason)
		}
		assert.Equal(t, "ok", p.TouchTop, "RED: the same as the full shape, with the data folder under /root")
		assert.Equal(t, "ok", p.MkdirTop, "RED: mkdir at the top under /root")
		assert.Equal(t, "ok", p.RenameTop, "RED: renaming an entry at the top under /root")
		assert.Equal(t, "ok", p.RemoveTop, "RED: deleting an entry at the top under /root")
		assert.Equal(t, "ok", p.ListTop, "RED: listing the top under /root")
		assert.Equal(t, "ok", p.ReadTop, "reading a file at the top under /root stays working")
	})
}
