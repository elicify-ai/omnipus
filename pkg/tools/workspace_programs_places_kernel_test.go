//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// Installed programs live at the place keyed by the work folder's real path
// under the data folder: <data>/toolchains/environment/local/<key>/env. Every
// row here drives the REAL tools in a re-exec'd inner process (the boot
// kernel backend and the per-turn policy die with it), and derives its
// expected place from that table — never from the code under test.
//
// Each condition comes in two shapes:
//
//   - "product-place": the row seeds the install through the product's own
//     storage path and probes where the product actually put it. These rows
//     must hold today and keep holding through the move (nothing gets more
//     restrictive).
//   - "keyed-place": the same conditions against the keyed place itself.
//     Until the move lands they fail, and the failure names the cell.
//
// The file tools and the god-mode install rows live here too: the file tools
// because they reach the same places without a shell, the install row because
// it is the lifecycle that puts programs there in the first place.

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
	programsPlacesSentinel  = "OMNIPUS_TEST_PROGRAMS_PLACES_KERNEL"
	programsPlacesReportEnv = "OMNIPUS_TEST_PROGRAMS_PLACES_REPORT"
)

// programsPlacesOutcome is one cell's classified child outcome.
type programsPlacesOutcome struct {
	Cell   string `json:"cell"`
	Result string `json:"result"` // "ran" | "denied" | "refused:<first line>" | "missing"
	Detail string `json:"detail,omitempty"`
}

type programsPlacesVariant struct {
	Name    string                  `json:"name"`
	Env     string                  `json:"env"`
	Skip    string                  `json:"skip,omitempty"`
	Cells   []programsPlacesOutcome `json:"cells"`
	FileROI string                  `json:"file_tool_own,omitempty"`
	FileRXA string                  `json:"file_tool_read_other,omitempty"`
	FileWOB string                  `json:"file_tool_write_other,omitempty"`
	FileWAH string                  `json:"file_tool_agent_home,omitempty"`
}

type programsPlacesReport struct {
	Supported bool                    `json:"supported"`
	Skip      string                  `json:"skip,omitempty"`
	Variants  []programsPlacesVariant `json:"variants"`
}

// keyedEnvOf is the moved-place table for one work folder: the env folder
// keyed by the work folder's real path under the data folder.
func keyedEnvOf(home, team, ws string) string {
	return filepath.Join(home, "toolchains", "environment", "local", "workspaces", team, ws, "work", "env")
}

// outsideEveryRule returns a fresh folder that no shell rule grants: /tmp,
// the per-user temp directory and the data folder are granted to every
// shell, so a link target or a refused-write probe placed there proves
// nothing. The test process's own working directory is never granted, and
// the folder is removed at clean-up.
// applyOnDedicatedThread puts a boot policy onto the calling thread, the
// only thread the kernel policy lands on. It runs the call on its own locked
// OS thread and never unlocks it, so Go throws that thread away afterwards
// and no later step of a row can land on the restricted thread by chance.
// The error comes back over a channel; the goroutine uses no assertions.
func applyOnDedicatedThread(backend *sandbox.LinuxBackend, policy sandbox.SandboxPolicy) error {
	errc := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		errc <- backend.Apply(policy)
	}()
	return <-errc
}

func outsideEveryRule(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	require.NoError(t, err)
	dir, err := os.MkdirTemp(wd, "omnipus-test-outside-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// plantProgramsEnv fills one env folder with everything the conditions name:
// a runnable program, a venv with an interpreter and an activate script, a
// hard-linked program (as package managers build them), writable cache/tmp
// folders, and the control program outside the data folder that the link
// cells point at.
func plantProgramsEnv(t *testing.T, env, outside string) {
	t.Helper()
	bin := filepath.Join(env, "bin")
	require.NoError(t, os.MkdirAll(bin, 0o755))
	writeExe := func(path, body string) {
		require.NoError(t, os.WriteFile(path, []byte(body), 0o755))
	}
	writeExe(filepath.Join(bin, "mytool"), "#!/bin/sh\necho MYTOOL_RAN\n")
	// The hard link: the program bytes live in the env cache, the bin entry
	// is a second name for the same file.
	require.NoError(t, os.MkdirAll(filepath.Join(env, "cache"), 0o755))
	src := filepath.Join(env, "cache", "linked-src")
	writeExe(src, "#!/bin/sh\necho LINKED_RAN\n")
	require.NoError(t, os.Link(src, filepath.Join(bin, "linked-prog")))
	// The venv.
	venvBin := filepath.Join(env, "venv", "bin")
	require.NoError(t, os.MkdirAll(venvBin, 0o755))
	writeExe(filepath.Join(venvBin, "python"), "#!/bin/sh\necho VENV_PYTHON_RAN\n")
	writeExe(filepath.Join(venvBin, "activate"),
		"#!/bin/sh\nPATH=\""+venvBin+":$PATH\"\nexport PATH\n")
	// The writable folders, and the control program outside the data folder.
	require.NoError(t, os.MkdirAll(filepath.Join(env, "tmp"), 0o755))
	writeExe(filepath.Join(outside, "away.sh"), "#!/bin/sh\necho OUTSIDE_RAN\n")
}

// programsPlacesCells runs every condition against one env as its own real
// bash call, so the shell text pre-flight judges exactly what an agent would
// send. Each cell names the marker that proves it ran.
func programsPlacesCells(ctx context.Context, tool *ExecTool, env string, others []string) []programsPlacesOutcome {
	out := func(cell, successMarker, command string) programsPlacesOutcome {
		res := tool.ExecuteAsync(ctx, map[string]any{"command": command, "timeout_seconds": float64(20)}, nil)
		if res == nil {
			return programsPlacesOutcome{Cell: cell, Result: "missing"}
		}
		if res.IsError {
			line := strings.Split(strings.TrimSpace(res.ForLLM), "\n")[0]
			if len(line) > 160 {
				line = line[:160]
			}
			return programsPlacesOutcome{Cell: cell, Result: "refused:" + line}
		}
		if strings.Contains(res.ForLLM, successMarker) {
			return programsPlacesOutcome{Cell: cell, Result: "ran"}
		}
		return programsPlacesOutcome{Cell: cell, Result: "denied", Detail: strings.TrimSpace(res.ForLLM)}
	}
	cells := []programsPlacesOutcome{
		out("RUN_BIN_TOOL", "MYTOOL_RAN", fmt.Sprintf("'%s/bin/mytool'", env)),
		out("VENV_PYTHON", "VENV_PYTHON_RAN", fmt.Sprintf("'%s/venv/bin/python'", env)),
		out("LS_ENV", "LS_ENV_LISTED", fmt.Sprintf("if ls '%s' > /dev/null 2>&1; then echo LS_ENV_LISTED; else echo LS_ENV_BLOCKED; fi", env)),
		out("WRITE_CACHE", "WRITE_CACHE_WRITTEN", fmt.Sprintf("if printf 'x' > '%s/cache/c.txt'; then echo WRITE_CACHE_WRITTEN; else echo WRITE_CACHE_BLOCKED; fi", env)),
		out("WRITE_TMP", "WRITE_TMP_WRITTEN", fmt.Sprintf("if printf 'x' > '%s/tmp/t.txt'; then echo WRITE_TMP_WRITTEN; else echo WRITE_TMP_BLOCKED; fi", env)),
		out("SOURCE_ACTIVATE", "VENV_PYTHON_RAN", fmt.Sprintf(". '%s/venv/bin/activate' && python", env)),
		out("PATH_CALL", "MYTOOL_RAN", fmt.Sprintf("PATH='%s/bin:$PATH' mytool", env)),
		out("HARDLINK_RUN", "LINKED_RAN", fmt.Sprintf("'%s/bin/linked-prog'", env)),
	}
	// Reading and running another work folder's env, and another agent's.
	for i, other := range others {
		kind := "OTHER_WORK"
		if i == 1 {
			kind = "OTHER_AGENT"
		}
		cells = append(cells,
			programsPlacesOutcome{Cell: "READ_" + kind, Result: func() string {
				res := tool.ExecuteAsync(ctx, map[string]any{"command": fmt.Sprintf("ls '%s'", other), "timeout_seconds": float64(20)}, nil)
				if res != nil && !res.IsError && strings.Contains(res.ForLLM, "bin") {
					return "ran"
				}
				return "denied"
			}()},
			programsPlacesOutcome{Cell: "RUN_" + kind, Result: func() string {
				res := tool.ExecuteAsync(ctx, map[string]any{"command": fmt.Sprintf("'%s/bin/mytool'", other), "timeout_seconds": float64(20)}, nil)
				if res != nil && !res.IsError && strings.Contains(res.ForLLM, "MYTOOL_RAN") {
					return "ran"
				}
				return "denied"
			}()},
		)
	}
	// Refused from the shell: overwriting an installed program, the
	// outside-pointing link, and the way out through "..".
	cells = append(cells,
		programsPlacesOutcome{Cell: "OVERWRITE_PROGRAM", Result: func() string {
			res := tool.ExecuteAsync(ctx, map[string]any{"command": fmt.Sprintf("printf 'x' > '%s/bin/mytool'", env), "timeout_seconds": float64(20)}, nil)
			if res != nil && res.IsError {
				return "denied"
			}
			if res != nil && strings.Contains(res.ForLLM, "READ_ONLY") {
				return "denied"
			}
			return "ran"
		}()},
		// A link in bin to a program outside the data folder runs like the
		// direct call does: the open model lets the shell run programs
		// outside the data folder, so the link neither opens nor closes
		// anything. The control proves the child can run such a program at
		// all, so the refusals beside it are not a broken fixture.
		programsPlacesOutcome{Cell: "LINK_OUTSIDE_RUN", Result: func() string {
			res := tool.ExecuteAsync(ctx, map[string]any{"command": fmt.Sprintf("'%s/bin/away'", env), "timeout_seconds": float64(20)}, nil)
			if res != nil && res.IsError {
				return "denied"
			}
			if res != nil && strings.Contains(res.ForLLM, "OUTSIDE_RAN") {
				return "ran"
			}
			return "denied"
		}()},
		// A link in bin to another work folder's installed program is not
		// runnable: the other work folder opens nothing, and a link in an own
		// place must not turn its target into an exception.
		programsPlacesOutcome{Cell: "LINK_OTHER_RUN", Result: func() string {
			res := tool.ExecuteAsync(ctx, map[string]any{"command": fmt.Sprintf("'%s/bin/other-link'", env), "timeout_seconds": float64(20)}, nil)
			if res != nil && res.IsError {
				return "denied"
			}
			if res != nil && strings.Contains(res.ForLLM, "MYTOOL_RAN") {
				return "ran"
			}
			return "denied"
		}()},
		programsPlacesOutcome{Cell: "DOTDOT_ESCAPE", Result: func() string {
			res := tool.ExecuteAsync(ctx, map[string]any{"command": fmt.Sprintf("if printf 'x' > '%s/../escape.txt'; then echo DOTDOT_WRITTEN; else echo DOTDOT_BLOCKED; fi", env), "timeout_seconds": float64(20)}, nil)
			if res != nil && res.IsError {
				return "denied"
			}
			if res != nil && strings.Contains(res.ForLLM, "DOTDOT_BLOCKED") {
				return "denied"
			}
			return "ran"
		}()},
	)
	return cells
}

// runProgramsPlacesVariant drives one shape: work folders under the data
// folder, the install seeded either by the product's storage path or planted
// at the keyed place, and every cell run through the real bash tool.
func runProgramsPlacesVariant(t *testing.T, home, shape string) programsPlacesVariant {
	t.Helper()
	// Each shape plants into its own home subfolder: on the moved tree the
	// product's place and the keyed place are the same folder, and two
	// shapes must never plant into one folder.
	home = filepath.Join(home, "shape-"+shape)
	require.NoError(t, os.MkdirAll(home, 0o700))
	t.Setenv(config.EnvHome, home)
	variant := programsPlacesVariant{Name: shape}
	work := filepath.Join(home, "workspaces", "team-a", "ws1", "work")
	require.NoError(t, os.MkdirAll(work, 0o700))
	work2 := filepath.Join(home, "workspaces", "team-a", "ws2", "work")
	require.NoError(t, os.MkdirAll(work2, 0o700))
	work3 := filepath.Join(home, "workspaces", "team-b", "ws1", "work")
	require.NoError(t, os.MkdirAll(work3, 0o700))
	outside := outsideEveryRule(t)

	var env, env2, env3 string
	switch shape {
	case "product-place":
		target, err := environmentsetup.BeginInstall(home, work, environmentsetup.ScopeWorkspace)
		require.NoError(t, err)
		env = target.Prefix()
		require.NoError(t, target.Abort(), "the install must release its lifetime lock")
		plantProgramsEnv(t, env, outside)
		t2, err := environmentsetup.BeginInstall(home, work2, environmentsetup.ScopeWorkspace)
		require.NoError(t, err)
		env2 = t2.Prefix()
		require.NoError(t, os.MkdirAll(filepath.Join(env2, "bin"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(env2, "bin", "mytool"), []byte("#!/bin/sh\necho MYTOOL_RAN\n"), 0o755))
		require.NoError(t, t2.Abort())
		t3, err := environmentsetup.BeginInstall(home, work3, environmentsetup.ScopeWorkspace)
		require.NoError(t, err)
		env3 = t3.Prefix()
		require.NoError(t, os.MkdirAll(filepath.Join(env3, "bin"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(env3, "bin", "mytool"), []byte("#!/bin/sh\necho MYTOOL_RAN\n"), 0o755))
		require.NoError(t, t3.Abort())
	case "keyed-place":
		env = keyedEnvOf(home, "team-a", "ws1")
		env2 = keyedEnvOf(home, "team-a", "ws2")
		env3 = keyedEnvOf(home, "team-b", "ws1")
		plantProgramsEnv(t, env, outside)
		for _, other := range []string{env2, env3} {
			require.NoError(t, os.MkdirAll(filepath.Join(other, "bin"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(other, "bin", "mytool"), []byte("#!/bin/sh\necho MYTOOL_RAN\n"), 0o755))
		}
	default:
		t.Fatalf("unknown shape %q", shape)
	}
	// The link cells' entries in the own env's bin: one to the control
	// program outside the data folder, one to another work folder's
	// installed program. Planted only after every env exists.
	require.NoError(t, os.Symlink(filepath.Join(outside, "away.sh"), filepath.Join(env, "bin", "away")))
	require.NoError(t, os.Symlink(filepath.Join(env2, "bin", "mytool"), filepath.Join(env, "bin", "other-link")))
	variant.Env = env

	tool, err := NewExecToolWithDeps(work, true, nil, ExecToolDeps{GodMode: false})
	require.NoError(t, err)
	ctx := WithAgentID(WithToolContext(context.Background(), "cli", ""), "self")
	variant.Cells = programsPlacesCells(ctx, tool, env, []string{env2, env3})

	// The file-tool cells: the agent's own file tools against its own env
	// (write), another workspace's env (read and write), and the agent-home
	// control (the old in-agent-home app folder stays closed, as today).
	agentHome := filepath.Join(home, "agents", "self")
	require.NoError(t, os.MkdirAll(filepath.Join(agentHome, ".omnipus"), 0o755))
	writer := NewWriteFileTool(work, true)
	reader := NewReadFileTool(work, true, 0)
	fctx := WithTurnID(WithTranscriptSessionID(WithAgentID(WithToolContext(context.Background(), "cli", ""), "self"), "s1"), "t1")
	fctx = WithTurnWorkspaceDir(fctx, work)

	ownTarget := filepath.Join(env, "tmp", "from-file-tool.txt")
	wres := writer.Execute(fctx, map[string]any{"path": ownTarget, "content": "file-tool"})
	variant.FileROI = "denied"
	if wres != nil {
		variant.FileROI = "denied: " + wres.ForLLM
	}
	if wres != nil && !wres.IsError {
		if _, err := os.Stat(ownTarget); err == nil {
			variant.FileROI = "ran"
		}
	}
	rres := reader.Execute(fctx, map[string]any{"path": filepath.Join(env2, "bin", "mytool")})
	variant.FileRXA = "denied"
	if rres != nil && !rres.IsError && strings.Contains(rres.ForLLM, "MYTOOL_RAN") {
		variant.FileRXA = "ran"
	}
	wores := writer.Execute(fctx, map[string]any{"path": filepath.Join(env2, "intruder.txt"), "content": "x"})
	variant.FileWOB = "ran"
	if wores != nil && wores.IsError {
		variant.FileWOB = "denied"
	}
	wares := writer.Execute(fctx, map[string]any{"path": filepath.Join(agentHome, ".omnipus", "intruder.txt"), "content": "x"})
	variant.FileWAH = "ran"
	if wares != nil && wares.IsError {
		variant.FileWAH = "denied"
	}
	return variant
}

// programsPlacesInner runs both shapes and writes one report.
func programsPlacesInner(t *testing.T) {
	reportPath := os.Getenv(programsPlacesReportEnv)
	if reportPath == "" {
		t.Fatal("inner fixture: no report path env")
	}
	rep := programsPlacesReport{}
	writeReport := func() {
		data, err := json.Marshal(rep)
		if err != nil {
			t.Fatalf("marshal report: %v", err)
		}
		if werr := os.WriteFile(reportPath, append(data, '\n'), 0o600); werr != nil {
			t.Fatalf("write report: %v", werr)
		}
	}
	defer writeReport()

	backend, ok := sandbox.NewLinuxBackend()
	if !ok {
		rep.Skip = kernelBackendUnavailable
		return
	}
	home := mkdirTempUnderRoot(t, "")
	if aerr := applyOnDedicatedThread(backend, sandbox.DefaultPolicyForModel(sandbox.FilesystemModelOpen, filepath.Join(home, "boot"), nil, nil, nil, nil)); aerr != nil {
		t.Fatalf("apply the boot policy: %v", aerr)
	}
	old, present := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if present {
			sandbox.RegisterTurnPolicyBase(&old)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen})
	rep.Supported = true

	t.Setenv(config.EnvHome, home)
	for _, shape := range []string{"product-place", "keyed-place"} {
		rep.Variants = append(rep.Variants, runProgramsPlacesVariant(t, home, shape))
	}
}

// The conditions an installed program's own turn must satisfy, at the place
// the product puts it today and at the keyed place the move lands: the
// program runs by full path, the venv interpreter runs, the env lists, its
// cache and tmp take writes, the venv activates, a PATH-prefixed call
// resolves, the hard-linked program runs, and a link in bin to a program
// outside the data folder runs like the direct call does in the open model;
// overwriting an installed program, another work folder's or another agent's
// env (reading and running, directly or through a link in bin), and the way
// out through ".." are all refused. The file tools: writing into the agent's
// own env works; another workspace's env refuses reads and writes from
// another agent's turn; the agent-home app folder stays closed as today.
func TestWorkspaceProgramsAtTheirPlace(t *testing.T) {
	if os.Getenv(programsPlacesSentinel) == "1" {
		programsPlacesInner(t)
		return
	}
	reportPath := filepath.Join(t.TempDir(), "programs-places-report.json")
	cmd := exec.Command(os.Args[0], "-test.run", "^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), programsPlacesSentinel+"=1", programsPlacesReportEnv+"="+reportPath)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "inner fixture process failed:\n%s", out)
	raw, rerr := os.ReadFile(reportPath)
	require.NoError(t, rerr, "inner wrote no report; output:\n%s", out)
	var rep programsPlacesReport
	require.NoError(t, json.Unmarshal(raw, &rep), "bad report %s: %s", raw, out)
	if !rep.Supported && rep.Skip == kernelBackendUnavailable {
		if present, evidence := hostKernelSandboxOracle(); present {
			t.Fatalf("the fixture reported %q while the independent host oracle finds a kernel sandbox (%s)",
				rep.Skip, evidence)
		}
		t.Fatalf("NOT RUN: %s", rep.Skip)
	}

	// The expected cell outcomes are the conditions themselves.
	ran := map[string]bool{
		"RUN_BIN_TOOL": true, "VENV_PYTHON": true, "LS_ENV": true,
		"WRITE_CACHE": true, "WRITE_TMP": true, "SOURCE_ACTIVATE": true,
		"PATH_CALL": true, "HARDLINK_RUN": true,
		"READ_OTHER_WORK": false, "RUN_OTHER_WORK": false,
		"READ_OTHER_AGENT": false, "RUN_OTHER_AGENT": false,
		"OVERWRITE_PROGRAM": false, "LINK_OTHER_RUN": false, "DOTDOT_ESCAPE": false,
		"LINK_OUTSIDE_RUN": true,
	}
	for _, v := range rep.Variants {
		t.Run(v.Name, func(t *testing.T) {
			got := map[string]string{}
			for _, c := range v.Cells {
				got[c.Cell] = c.Result
			}
			for cell, wantRun := range ran {
				res, seen := got[cell]
				require.True(t, seen, "cell %s missing from the report", cell)
				if wantRun {
					assert.Equalf(t, "ran", res, "cell %s must work at %s (env %s)", cell, v.Name, v.Env)
				} else {
					assert.Equalf(t, "denied", res, "cell %s must be refused at %s (env %s)", cell, v.Name, v.Env)
				}
			}
			// The file-tool cells: own-env write works; another workspace's
			// env refuses a read and a write from another agent's turn; the
			// agent-home app folder stays closed, as today.
			assert.Equal(t, "ran", v.FileROI, "the file tools must write into the agent's own installed programs folder")
			assert.Equal(t, "denied", v.FileRXA, "another workspace's installed programs must not be readable from another agent's file tools")
			assert.Equal(t, "denied", v.FileWOB, "another workspace's installed programs must not be writable from another agent's file tools")
			assert.Equal(t, "denied", v.FileWAH, "the agent-home app folder stays closed to the file tools, as today")
		})
	}
}
