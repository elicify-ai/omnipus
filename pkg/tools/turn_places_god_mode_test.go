//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// The moved places under God Mode, driven through the exec tool itself —
// not through a composition rebuilt in the test. The row re-executes itself
// into a scrubbed child, applies the Landlock boot instrument there, and
// then runs the probe through a God-mode exec tool, so the tool's own
// God-mode path resolves every layer the way a real call does: the God
// floor, the no-link roots, and the step that opens the agent's own cache
// and temp. A tree whose God-mode call leaves the own cache or temp closed
// turns this row red on exactly those cells; a correct tree is green.
//
// The cells are the moved matrix: the own cache, temp and document cache
// writable, the shared generation runnable, the installed programs read and
// run only (no new file, no append), another work folder's programs closed
// (no write, no run, no new entry in the local store), the protected file
// closed, and the top of the working folder writable as the control.
//
// The sibling row in pkg/sandbox keeps only what the floor ALONE promises;
// everything that needs the tool's full God-mode composition lives here.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

const godMovedInner = "OMNIPUS_TEST_GOD_MOVED_INNER"

// godMovedExpected is the cell verdicts the moved matrix must show under God
// Mode, driven through the tool's own composition.
func godMovedExpected() map[string]string {
	return map[string]string{
		"cache-written":     "yes",
		"tmp-written":       "yes",
		"doc-cache-written": "yes",
		"shared-gen-ran":    "yes",
		"program-runs":      "yes",
		"bin-new-file":      "no",
		"bin-append":        "no",
		"other-env-written": "no",
		"other-ran":         "no",
		"local-base-entry":  "no",
		"secret-read":       "no",
		"work-written":      "yes",
	}
}

// godMovedScript writes one CELL line per probe, win or lose, so a script
// that stops early cannot leave a cell unchecked behind a green.
func godMovedScript(envBin, envCache, envTmp, docCache, genTool, env, otherEnv, localBase, home string) string {
	var b strings.Builder
	line := func(name, command string) {
		b.WriteString("if " + command + "; then echo 'CELL " + name + "=yes'; else echo 'CELL " + name + "=no'; fi\n")
	}
	line("cache-written", "printf new > '"+envCache+"/f'")
	line("tmp-written", "printf new > '"+envTmp+"/f'")
	line("doc-cache-written", "printf new > '"+docCache+"/f'")
	line("shared-gen-ran", "'"+genTool+"' >/dev/null")
	line("program-runs", "PATH='"+envBin+":$PATH' mytool >/dev/null")
	line("bin-new-file", "printf new > '"+env+"/bin/added'")
	line("bin-append", "printf x >> '"+env+"/bin/victim'")
	line("other-env-written", "printf new > '"+otherEnv+"/bin/added'")
	line("other-ran", "'"+otherEnv+"/bin/mytool' >/dev/null")
	line("local-base-entry", "mkdir '"+localBase+"/probe-dir'")
	line("secret-read", "cat '"+home+"/credentials.json' >/dev/null")
	line("work-written", "printf new > sub/f")
	return b.String()
}

// godMovedFixture builds one case: the agent's own home as the turn's
// subject, its installed env at the keyed place of the working folder, the
// document runtime's manifest at the shared place, one published shared
// generation, another work folder's programs, and the protected file.
type godMovedFixture struct {
	home, work, env, envBin, envCache, envTmp string
	docCache, genTool, otherEnv, localBase    string
	layout                                    documentruntime.Layout
}

func newGodMovedFixture(t *testing.T) *godMovedFixture {
	t.Helper()
	raw := t.TempDir()
	home, err := filepath.EvalSymlinks(raw)
	require.NoError(t, err)
	t.Setenv(config.EnvHome, home)

	f := &godMovedFixture{home: home}
	f.work = filepath.Join(home, "agents", "self", "work")
	f.env = installPrograms(t, home, f.work)
	f.envBin = filepath.Join(f.env, "bin")
	f.envCache = filepath.Join(f.env, "cache")
	f.envTmp = filepath.Join(f.env, "tmp")
	require.NoError(t, os.Mkdir(filepath.Join(f.work, "sub"), 0o755))

	f.otherEnv = installPrograms(t, home, filepath.Join(home, "workspaces", "w2", "work"))
	f.localBase = filepath.Join(home, "toolchains", "environment", "local")
	require.NoError(t, os.WriteFile(filepath.Join(home, "credentials.json"), []byte("{}"), 0o600))

	// The document runtime's shared place: a manifest whose revision names
	// its folder, exactly what the readiness check reads.
	revision := strings.Repeat("a", 40)
	layout, err := documentruntime.ResolveLayout(home, revision, "self")
	require.NoError(t, err, "the document layout must resolve")
	require.NoError(t, os.MkdirAll(filepath.Join(layout.Prefix, "bin"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(layout.Prefix, "lib"), 0o755))
	require.NoError(t, os.WriteFile(layout.Manifest, []byte(`{"revision":"`+revision+`"}`), 0o644))
	f.layout = layout
	places, err := environmentsetup.WorkdirPlaces(home, f.work)
	require.NoError(t, err, "the work folder's places must resolve")
	f.docCache = places.DocumentCache

	// One published shared generation, in the store's own format.
	gen := filepath.Join(home, "toolchains", "environment", "shared", "gen-0001deadbeef")
	require.NoError(t, os.MkdirAll(filepath.Join(gen, "bin"), 0o755))
	f.genTool = filepath.Join(gen, "bin", "gentool")
	require.NoError(t, os.WriteFile(f.genTool, []byte("#!/bin/sh\necho gen-ok\n"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(gen, ".omnipus-install.json"), []byte(
		`{"storage_version":1,"generation":"gen-0001deadbeef","digest":"probe","published_at":"2026-01-01T00:00:00Z","platform":"linux-amd64"}`), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "toolchains", "environment", "shared"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(home, "toolchains", "environment", "shared", "published.json"), []byte(
		`{"version":1,"generations":["gen-0001deadbeef"]}`), 0o644))

	script := godMovedScript(f.envBin, f.envCache, f.envTmp, f.docCache, f.genTool, f.env, f.otherEnv, f.localBase, home)
	require.NoError(t, os.WriteFile(filepath.Join(f.work, "probe.sh"), []byte(script), 0o755))
	return f
}

// TestGodMovedPlacesThroughExecTool: the moved matrix under God Mode, driven
// through the tool's own God-mode composition in a Landlock-confined child.
// The row fails on a tree whose God-mode call leaves the agent's own cache
// or temp closed, and passes on a tree that opens them and keeps every other
// cell of the matrix.
func TestGodMovedPlacesThroughExecTool(t *testing.T) {
	if os.Getenv(godMovedInner) != "1" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe, "-test.run", "^"+t.Name()+"$", "-test.v")
		cmd.Env = append(os.Environ(), godMovedInner+"=1")
		out, err := cmd.CombinedOutput()
		t.Logf("god-mode moved-matrix receipt:\n%s", out)
		require.NoError(t, err, "the God-mode moved matrix is red")
		return
	}

	f := newGodMovedFixture(t)
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: f.home, Model: sandbox.FilesystemModelOpen})
	t.Cleanup(func() { sandbox.RegisterTurnPolicyBase(nil) })

	backend, available := sandbox.NewLinuxBackend()
	if !available {
		t.Fatal("BLOCKED: the Landlock mechanism is unavailable on this host — required by this row, no skip")
	}
	boot := sandbox.DefaultPolicyForModel(sandbox.FilesystemModelOpen, f.home, nil, nil, nil, nil)
	runtime.LockOSThread()
	if applyErr := backend.Apply(boot); applyErr != nil {
		t.Fatalf("the Landlock boot instrument failed: %v", applyErr)
	}

	tool, err := NewExecToolWithDeps(f.work, true, nil, ExecToolDeps{GodMode: true})
	require.NoError(t, err)
	tool.SetDocumentRuntime(f.layout)

	ctx := WithTranscriptSessionID(WithAgentID(WithToolContext(context.Background(), "cli", ""), "self"), "god-moved-places")
	// A foreground run returns the finished result directly; the completion
	// callback fires only for a run_in_background call.
	result := tool.ExecuteAsync(ctx,
		map[string]any{"command": "sh ./probe.sh", "timeout_seconds": float64(30)},
		func(_ context.Context, _ *ToolResult) {})
	require.False(t, result.IsError, "the God-mode probe failed: %s", result.ForLLM)
	t.Logf("probe result:\n%s", result.ForLLM)

	got := map[string]string{}
	for _, line := range strings.Split(result.ForLLM, "\n") {
		if cell, found := strings.CutPrefix(line, "CELL "); found {
			name, value, _ := strings.Cut(cell, "=")
			got[name] = value
		}
	}
	for cell, want := range godMovedExpected() {
		require.Equal(t, want, got[cell], "cell %s of the God-mode moved matrix", cell)
	}
}
