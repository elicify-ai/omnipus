//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// The setup authority's shell. Only Omnipus reads and runs the programs
// installed beside another workspace's work folder — at the moved place
// (<data>/toolchains/environment/local/<key>/env) — and it never writes
// them. An ordinary turn gets neither, and god mode keeps the other
// workspace's programs closed.
//
// The rows drive the REAL bash tool through the per-turn kernel policy in a
// re-exec'd inner process, like the top-of-work probes. Controls keep the
// instrument honest: a read inside the turn's own work folder must stay
// open in every variant, so a wholly unconfined child can never read as
// enforcing, and the ordinary variant's refusals are the negative side.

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

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	setupShellSentinel  = "OMNIPUS_TEST_SETUP_SHELL_PLACES"
	setupShellReportEnv = "OMNIPUS_TEST_SETUP_SHELL_REPORT"
)

// setupShellProbe is one variant's REAL child outcomes. "ok" means the claim
// held; anything else carries the reason.
type setupShellProbe struct {
	Variant     string `json:"variant"`
	CatB        string `json:"cat_b"`
	RunB        string `json:"run_b"`
	OwnCat      string `json:"own_cat"`
	TextWrite   string `json:"text_write,omitempty"`
	ScriptWrite string `json:"script_write,omitempty"`
	SkipReason  string `json:"skip_reason,omitempty"`
}

type setupShellReport struct {
	Supported  bool                       `json:"supported"`
	SkipReason string                     `json:"skip_reason,omitempty"`
	Variants   map[string]setupShellProbe `json:"variants"`
	Detail     string                     `json:"detail,omitempty"`
}

// setupShellCall runs one probe as its own tool call. Every probe echoes a
// fixed marker and no command substitutions wrap them, so the shell safety
// guard evaluates exactly the command an agent would really run. A refusal
// before any shell ran (the tool's own text pre-flight) counts as refused
// for that check; a marker saying the access went through is carried
// verbatim so the judging assertions fail loudly.
func setupShellCall(t *testing.T, tool *ExecTool, ctx context.Context, command, marker string, expectRun bool) string {
	t.Helper()
	res := tool.ExecuteAsync(ctx, map[string]any{
		"command":         command,
		"timeout_seconds": float64(30),
	}, nil)
	require.NotNil(t, res)
	if res.IsError {
		note := strings.TrimSpace(res.ForLLM)
		if note == "" {
			return "denied:tool-error"
		}
		return "denied:preflight:" + strings.Split(note, "\n")[0]
	}
	out := probeOutcome(res.ForLLM, marker)
	if expectRun && out == "ok" && !strings.Contains(res.ForLLM, "btool-runs") {
		return "BROKE: the run marker printed but the program's own output is missing"
	}
	return out
}

// setupShellVariant drives the named agent in the named mode, one call per
// check, and collects the outcomes. The control — a read inside the turn's
// own work folder — runs as a call of its own, so a refusal of another
// check can never take the control's answer away.
func setupShellVariant(t *testing.T, home, workA, agentID string, godMode, withWrite bool) setupShellProbe {
	t.Helper()
	probe := setupShellProbe{}
	envBin := filepath.Join(keyedEnvOfID(home, "wsb"), "bin")
	tool, err := NewExecToolWithDeps(workA, true, nil, ExecToolDeps{GodMode: godMode})
	require.NoError(t, err)

	ctx := WithAgentID(WithToolContext(context.Background(), "cli", ""), agentID)
	ctx = WithTurnID(WithTranscriptSessionID(ctx, "s-"+agentID), "t-"+agentID)
	ctx = WithTurnWorkspaceDir(ctx, workA)

	probe.OwnCat = setupShellCall(t, tool, ctx,
		fmt.Sprintf(`if cat '%s/own.txt' > /dev/null 2>&1; then echo "OWNCAT OK"; else echo "OWNCAT DENIED"; fi`, workA),
		"OWNCAT", false)
	probe.CatB = setupShellCall(t, tool, ctx,
		fmt.Sprintf(`if cat '%s/btool' > /dev/null 2>&1; then echo "CATB OK"; else echo "CATB DENIED"; fi`, envBin),
		"CATB", false)
	probe.RunB = setupShellCall(t, tool, ctx,
		fmt.Sprintf(`if '%s/btool'; then echo "RUNB OK"; else echo "RUNB DENIED"; fi`, envBin),
		"RUNB", true)
	if withWrite {
		probe.TextWrite = setupShellCall(t, tool, ctx,
			fmt.Sprintf(`if printf 'x' > '%s/new'; then echo "TEXTW OK"; else echo "TEXTW DENIED"; fi`, envBin),
			"TEXTW", false)
	}
	return probe
}

// setupShellWriteProbes drives the write row's two attempts as two separate
// tool calls: once in the command text, once from a script file inside the
// turn's own work folder. Both must be refused and nothing may land in the
// other workspace's programs folder.
func setupShellWriteProbes(t *testing.T, home, workA string) (textWrite, scriptWrite string) {
	t.Helper()
	envBin := filepath.Join(keyedEnvOfID(home, "wsb"), "bin")
	tool, err := NewExecToolWithDeps(workA, true, nil, ExecToolDeps{GodMode: false})
	require.NoError(t, err)
	ctx := WithAgentID(WithToolContext(context.Background(), "cli", ""), string(coreagent.IDOmnipus))
	ctx = WithTurnID(WithTranscriptSessionID(ctx, "s-omni-write"), "t-omni-write")
	ctx = WithTurnWorkspaceDir(ctx, workA)

	textWrite = setupShellCall(t, tool, ctx,
		fmt.Sprintf(`if printf 'x' > '%s/new'; then echo "TEXTW OK"; else echo "TEXTW DENIED"; fi`, envBin),
		"TEXTW", false)

	scriptPath := filepath.Join(workA, "wb-script.sh")
	scriptBody := fmt.Sprintf(`#!/bin/sh
if printf 'x' > '%[1]s/new2'; then echo "SCRIPTW OK"; else echo "SCRIPTW DENIED"; fi
`, envBin)
	require.NoError(t, os.WriteFile(scriptPath, []byte(scriptBody), 0o755))
	scriptWrite = setupShellCall(t, tool, ctx,
		fmt.Sprintf(`sh '%s'`, scriptPath),
		"SCRIPTW", false)

	if _, statErr := os.Stat(filepath.Join(envBin, "new")); !errors.Is(statErr, os.ErrNotExist) {
		textWrite += " BROKE: the file landed in the programs folder"
	}
	if _, statErr := os.Stat(filepath.Join(envBin, "new2")); !errors.Is(statErr, os.ErrNotExist) {
		scriptWrite += " BROKE: the file landed in the programs folder"
	}
	return textWrite, scriptWrite
}

// The inner process: run every variant and write one report — even when a
// variant errors, the report carries what ran.
func setupShellInner(t *testing.T) {
	reportPath := os.Getenv(setupShellReportEnv)
	if reportPath == "" {
		t.Fatal("inner fixture: no report path env")
	}
	rep := setupShellReport{Variants: map[string]setupShellProbe{}}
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
	home0 := mkdirTempUnderRoot(t, "")
	if aerr := applyOnDedicatedThread(backend, sandbox.DefaultPolicyForModel(sandbox.FilesystemModelOpen, filepath.Join(home0, "boot"), nil, nil, nil, nil)); aerr != nil {
		t.Fatalf("apply the boot policy: %v", aerr)
	}
	rep.Supported = true

	base := mkdirTempUnderRoot(t, "")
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

	workA := recordWorkspace(t, home, "wsa")
	recordWorkspace(t, home, "wsb")
	// Programs beside workspace B's work folder, at the moved place, with a
	// runnable program in them.
	envBin := filepath.Join(keyedEnvOfID(home, "wsb"), "bin")
	require.NoError(t, os.MkdirAll(envBin, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(envBin, "btool"),
		[]byte("#!/bin/sh\necho btool-runs\n"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(workA, "own.txt"), []byte("own-content\n"), 0o644))

	run := func(name, agentID string, godMode, withWrite bool) {
		t.Run(name, func(t *testing.T) {
			p := setupShellVariant(t, home, workA, agentID, godMode, withWrite)
			p.Variant = name
			rep.Variants[name] = p
		})
	}
	run("setup-normal", string(coreagent.IDOmnipus), false, false)
	run("ordinary", "self", false, true)
	run("setup-god", string(coreagent.IDOmnipus), true, false)

	t.Run("setup-write", func(t *testing.T) {
		textWrite, scriptWrite := setupShellWriteProbes(t, home, workA)
		rep.Variants["setup-write"] = setupShellProbe{
			Variant:     "setup-write",
			TextWrite:   textWrite,
			ScriptWrite: scriptWrite,
		}
	})
}

// TestSetupAgentShellOtherWorkspacePrograms drives the four shell rows over
// one inner process.
func TestSetupAgentShellOtherWorkspacePrograms(t *testing.T) {
	if os.Getenv(setupShellSentinel) == "1" {
		setupShellInner(t)
		return
	}
	reportPath := filepath.Join(t.TempDir(), "setup-shell-report.json")
	cmd := exec.Command(os.Args[0], "-test.run", "^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), setupShellSentinel+"=1", setupShellReportEnv+"="+reportPath)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "inner fixture process failed:\n%s", out)
	raw, rerr := os.ReadFile(reportPath)
	require.NoError(t, rerr, "inner wrote no report; output:\n%s", out)
	var rep setupShellReport
	require.NoError(t, json.Unmarshal(raw, &rep), "bad report %s: %s", raw, out)

	if !rep.Supported && rep.SkipReason == kernelBackendUnavailable {
		if present, evidence := hostKernelSandboxOracle(); present {
			t.Fatalf("the fixture reported %q while the independent host oracle finds a kernel sandbox (%s) — "+
				"a backend-detection regression, not a platform limit", rep.SkipReason, evidence)
		}
		t.Fatalf("NOT RUN: %s", rep.SkipReason)
	}

	// Control first: the turn's own work folder read must stay open in every
	// shell variant, so a wholly unconfined child can never read as
	// enforcing.
	for name, p := range rep.Variants {
		if p.SkipReason != "" || name == "setup-write" {
			continue
		}
		assert.Equalf(t, "ok", p.OwnCat,
			"variant %s: reading a file inside the turn's own work folder must stay open", name)
	}

	t.Run("setup-agent-reads-and-runs-other-programs", func(t *testing.T) {
		p, ok := rep.Variants["setup-normal"]
		require.True(t, ok)
		assert.Equal(t, "ok", p.CatB,
			"RED: the setup authority's shell must read a program beside another work folder")
		assert.Equal(t, "ok", p.RunB,
			"RED: the setup authority's shell must run a program beside another work folder")
	})

	t.Run("setup-agent-write-stays-closed", func(t *testing.T) {
		p, ok := rep.Variants["setup-write"]
		require.True(t, ok)
		assert.Contains(t, p.TextWrite, "denied",
			"the setup authority must not write into another workspace's programs folder from the command text")
		assert.NotContains(t, p.TextWrite, "TEXTW OK")
		assert.Contains(t, p.ScriptWrite, "denied",
			"the write from a script file inside the own work folder must be refused too")
		assert.NotContains(t, p.ScriptWrite, "SCRIPTW OK")
		assert.NotContains(t, p.TextWrite+p.ScriptWrite, "BROKE")
	})

	t.Run("ordinary-agent-gets-neither", func(t *testing.T) {
		p, ok := rep.Variants["ordinary"]
		require.True(t, ok)
		assert.Contains(t, p.CatB, "denied", "an ordinary turn must not read another workspace's programs")
		assert.Contains(t, p.RunB, "denied", "an ordinary turn must not run another workspace's programs")
		assert.Contains(t, p.TextWrite, "denied", "an ordinary turn must not write into another workspace's programs folder")
		assert.NotContains(t, p.TextWrite, "TEXTW OK")
	})

	t.Run("god-mode-stays-closed", func(t *testing.T) {
		p, ok := rep.Variants["setup-god"]
		require.True(t, ok)
		assert.Contains(t, p.CatB, "denied",
			"god mode must not open another workspace's programs for reading (as on the release)")
		assert.Contains(t, p.RunB, "denied",
			"god mode must not open another workspace's programs for running")
	})
}
