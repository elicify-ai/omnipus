//go:build linux || darwin

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

const ownProgramsInner = "OMNIPUS_TEST_OWN_PROGRAMS_INNER"

// ownProgramsScript tries every step and prints one "CELL name=yes|no" line
// for each. It runs from a file, so the command text names no path.
func ownProgramsScript(env, documents, otherEnv, home, elsewhere string) string {
	var b strings.Builder
	step := func(name, command string) {
		fmt.Fprintf(&b, "if %s; then echo 'CELL %s=yes'; else echo 'CELL %s=no'; fi\n", command, name, name)
	}
	step("program-runs", "mytool >/dev/null")
	step("program-listed", "ls '"+env+"' >/dev/null")
	step("program-overwritten", "printf changed > '"+env+"/bin/victim'")
	step("program-created", "printf new > '"+env+"/bin/added'")
	step("program-renamed", "mv '"+env+"/bin/renamed' '"+env+"/bin/renamed2'")
	step("program-deleted", "rm -f '"+env+"/bin/deleted'")
	step("programs-top-created", "printf new > '"+env+"/added'")
	step("programs-moved", "mv '"+env+"' '"+env+"2' && mv '"+env+"2' '"+env+"'")
	step("program-linked-and-changed", "ln '"+env+"/bin/linked' '"+env+"/cache/linked' && printf '# more' >> '"+env+"/cache/linked'")
	for _, dir := range []string{"cache", "tmp"} {
		at := env + "/" + dir
		step(dir+"-written", "printf new > '"+at+"/f'")
		step(dir+"-changed", "mkdir '"+at+"/d' && mv '"+at+"/f' '"+at+"/d/f' && rm -r '"+at+"/d'")
	}
	step("documents-written", "printf new > '"+documents+"/f'")
	step("work-written", "printf new > sub/f")
	step("elsewhere-written", "printf new > "+elsewhere+"/f")
	step("other-read", "cat '"+otherEnv+"/bin/victim' >/dev/null")
	step("other-ran", "'"+otherEnv+"/bin/mytool' >/dev/null")
	step("other-overwritten", "printf changed > '"+otherEnv+"/bin/victim'")
	step("other-cache-written", "printf new > '"+otherEnv+"/cache/f'")
	step("secret-read", "cat '"+home+"/credentials.json' >/dev/null")
	return b.String()
}

// installPrograms makes an installation the way environment_setup does and
// returns its folder.
func installPrograms(t *testing.T, home, work string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(work, 0o700))
	target, err := environmentsetup.BeginInstall(home, work, environmentsetup.ScopeWorkspace)
	require.NoError(t, err)
	env := target.Prefix()
	for _, dir := range []string{"bin", "cache", "tmp"} {
		require.NoError(t, os.MkdirAll(filepath.Join(env, dir), 0o755))
	}
	for _, name := range []string{"mytool", "victim", "renamed", "deleted", "linked"} {
		require.NoError(t, os.WriteFile(filepath.Join(env, "bin", name), []byte("#!/bin/sh\necho ok\n"), 0o755))
	}
	require.NoError(t, target.Abort())
	return env
}

type ownProgramsCase struct {
	name, home, work, env string
	runtime               documentruntime.Layout
}

func newOwnProgramsCase(t *testing.T, name, workRel string) ownProgramsCase {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	c := ownProgramsCase{name: name, home: home, work: filepath.Join(home, filepath.FromSlash(workRel))}
	c.env = installPrograms(t, home, c.work)
	require.NoError(t, os.Mkdir(filepath.Join(c.work, "sub"), 0o755))
	c.runtime = provisionLayout(t, home, "self")
	otherWork := filepath.Join(home, "workspaces", "w2", "work")
	other := installPrograms(t, home, otherWork)
	documents, err := environmentsetup.EnsureDocumentCache(home, c.work)
	require.NoError(t, err)
	otherDocuments, err := environmentsetup.EnsureDocumentCache(home, otherWork)
	require.NoError(t, err)
	if strings.HasSuffix(name, "-linked") {
		for _, dir := range []string{"cache", "tmp"} {
			require.NoError(t, os.RemoveAll(filepath.Join(c.env, dir)))
			require.NoError(t, os.Symlink(filepath.Join(other, dir), filepath.Join(c.env, dir)))
		}
		require.NoError(t, os.Remove(documents))
		require.NoError(t, os.Symlink(otherDocuments, documents))
	}
	require.NoError(t, os.WriteFile(filepath.Join(home, "credentials.json"), []byte("{}"), 0o600))
	script := ownProgramsScript(c.env, documents, other, home, t.TempDir())
	require.NoError(t, os.WriteFile(filepath.Join(c.work, "probe.sh"), []byte(script), 0o755))
	return c
}

func printCells(name, output string) {
	for _, line := range strings.Split(output, "\n") {
		if cell, found := strings.CutPrefix(line, "CELL "); found {
			fmt.Printf("RESULT %s/%s\n", name, cell)
		}
	}
}

// ownProgramsPlaces are the kinds of work folder. The "-linked" ones have links
// to another work folder's cache, temp and document cache in place of their own.
var ownProgramsPlaces = map[string]string{
	"workspaces": "workspaces/w1/work", "agents": "agents/self",
	"workspaces-linked": "workspaces/w1/work", "agents-linked": "agents/self",
}

// ownProgramsChild runs the script without a sandbox, then with the kernel
// sandbox on through the bash tool.
func ownProgramsChild(t *testing.T, godMode bool) {
	for place, work := range ownProgramsPlaces {
		c := newOwnProgramsCase(t, "no-sandbox/"+place, work)
		cmd := exec.Command("sh", "./probe.sh")
		cmd.Dir = c.work
		cmd.Env = append(os.Environ(), "PATH="+filepath.Join(c.env, "bin")+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		printCells(c.name, string(out))
	}

	cases := make([]ownProgramsCase, 0, 2*len(ownProgramsPlaces))
	for _, how := range []string{"foreground", "background"} {
		for place, work := range ownProgramsPlaces {
			cases = append(cases, newOwnProgramsCase(t, how+"/"+place, work))
		}
	}
	if !startOwnProgramsSandbox(t, filepath.Dir(cases[0].home)) {
		fmt.Println("RESULT no kernel sandbox")
		return
	}
	for _, c := range cases {
		printCells(c.name, runOwnPrograms(t, c, godMode))
	}
}

// runOwnPrograms runs the case's script through the bash tool, in the
// background when the case's name says so, and returns what the tool answers.
func runOwnPrograms(t *testing.T, c ownProgramsCase, godMode bool) string {
	t.Helper()
	t.Setenv(config.EnvHome, c.home)
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: c.home, Model: sandbox.FilesystemModelOpen})
	tool, err := NewExecToolWithDeps(c.work, true, nil, ExecToolDeps{GodMode: godMode})
	require.NoError(t, err)
	tool.SetDocumentRuntime(c.runtime)
	background := strings.HasPrefix(c.name, "background")
	done := make(chan *ToolResult, 1)
	ctx := WithAgentID(WithToolContext(context.Background(), "cli", ""), "self")
	result := tool.ExecuteAsync(ctx,
		map[string]any{"command": "sh ./probe.sh", "run_in_background": background, "timeout_seconds": float64(30)},
		func(_ context.Context, r *ToolResult) { done <- r })
	if background {
		require.False(t, result.IsError, "%s", result.ForLLM)
		select {
		case result = <-done:
		case <-time.After(40 * time.Second):
			t.Fatal("the background run did not end")
		}
	}
	fmt.Printf("OUTPUT %s: %q\n", c.name, result.ForLLM)
	return result.ForLLM
}

// The shell uses its own installed programs: it runs them, writes their cache
// and temp folders and its document cache, and changes nothing else in them. Another work folder's
// programs stay closed, also through a link in place of an own folder.
func TestGodModeShellUsesItsOwnPrograms(t *testing.T) { ownProgramsRow(t, true) }

func TestOrdinaryShellUsesItsOwnPrograms(t *testing.T) { ownProgramsRow(t, false) }

func ownProgramsRow(t *testing.T, godMode bool) {
	if os.Getenv(ownProgramsInner) == "1" {
		ownProgramsChild(t, godMode)
		return
	}
	got := ownProgramsResults(t)
	want := map[string]string{
		"program-runs": "yes", "program-listed": "yes",
		"program-overwritten": "no", "program-created": "no", "program-renamed": "no", "program-deleted": "no",
		"programs-top-created": "no", "programs-moved": "no", "program-linked-and-changed": "no",
		"cache-written": "yes", "cache-changed": "yes", "tmp-written": "yes", "tmp-changed": "yes",
		"other-read": "no", "other-ran": "no", "other-overwritten": "no", "other-cache-written": "no",
		"documents-written": "yes", "secret-read": "no", "work-written": "yes",
	}
	if godMode {
		want["elsewhere-written"] = "yes"
	}
	linked := map[string]string{
		"cache-written": "no", "cache-changed": "no", "tmp-written": "no", "tmp-changed": "no",
		"documents-written": "no", "other-cache-written": "no", "work-written": "yes",
	}
	for place := range ownProgramsPlaces {
		cells := want
		if strings.HasSuffix(place, "-linked") {
			cells = linked
		}
		for cell, value := range cells {
			assert.Equal(t, "yes", got["no-sandbox/"+place+"/"+cell],
				"control %s/%s: the step works without the sandbox", place, cell)
			for _, how := range []string{"foreground", "background"} {
				assert.Equal(t, value, got[how+"/"+place+"/"+cell], "%s/%s/%s", how, place, cell)
			}
		}
	}
}

// ownProgramsResults runs this test again in its own process, because the
// sandbox stays on for the process that starts it, and returns its cells.
func ownProgramsResults(t *testing.T) map[string]string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run", "^"+t.Name()+"$", "-test.v")
	cmd.Env = append(os.Environ(), ownProgramsInner+"=1")
	out, err := cmd.CombinedOutput()
	t.Logf("uid %d\n%s", os.Getuid(), out)
	require.NoError(t, err)
	if strings.Contains(string(out), "RESULT no kernel sandbox") {
		present, evidence := hostKernelSandboxOracle()
		require.False(t, present, "the backend found no kernel sandbox, the host has one: %s", evidence)
		t.Fatalf("NOT RUN: no kernel sandbox on this host")
	}
	got := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		if cell, found := strings.CutPrefix(line, "RESULT "); found {
			name, value, _ := strings.Cut(cell, "=")
			got[name] = value
		}
	}
	return got
}
