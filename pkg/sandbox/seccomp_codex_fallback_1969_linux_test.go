package sandbox_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"golang.org/x/sys/unix"
)

// Spec sections 1–2, T1/T2: saved Enforce alone must not change Codex's sandbox.
func TestCodexKeepsWorkspaceWriteWithoutInstalledEnforce1969(t *testing.T) {
	const childCase = "OMNIPUS_TEST_CODEX_FALLBACK_1969"
	if name := os.Getenv(childCase); name != "" {
		checkCodexFallback1969(t, name)
		return
	}
	for _, name := range []string{"failed-enforce-load", "installed-permissive"} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCodexKeepsWorkspaceWriteWithoutInstalledEnforce1969$", "-test.v")
			cmd.Env = append(os.Environ(), childCase+"="+name)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s child: %v\n%s", name, err, out)
			}
			t.Logf("%s child:\n%s", name, out)
		})
	}
}

func checkCodexFallback1969(t *testing.T, name string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"sandbox":{"mode":"enforce"}}`), 0o600); err != nil {
		t.Fatalf("save Enforce setting: %v", err)
	}
	if sandbox.SeccompEnforceInstalled() {
		t.Fatal("fresh child reports an installed Enforce filter before the install attempt")
	}

	switch name {
	case "failed-enforce-load":
		calls := sandbox.ForceSeccompLoadFailure1969(t)
		err := sandbox.BuildSeccompProgramWithMode(sandbox.ModeEnforce).Install()
		if !errors.Is(err, unix.EPERM) || calls() != 1 {
			t.Fatalf("Enforce installation returned %v after %d filter loads; want injected EPERM after one load", err, calls())
		}
	case "installed-permissive":
		if err := sandbox.BuildSeccompProgramWithMode(sandbox.ModePermissive).Install(); err != nil {
			t.Fatalf("install real Permissive filter: %v", err)
		}
	default:
		t.Fatalf("unknown filter fixture %q", name)
	}
	if got := sandbox.SeccompEnforceInstalled(); got {
		t.Errorf("%s with saved Enforce: installed Enforce = %v; want false", name, got)
	}
	checkCodexFallbackArguments1969(t)
}

func checkCodexFallbackArguments1969(t *testing.T) {
	t.Helper()
	// Record the actual launch arguments and announce a native thread for the resume.
	const recorder = `#!/bin/sh
set -eu
if [ "$1" = --version ]; then
    printf '%s\n' 'codex-cli 0.1.0'
    exit 0
fi
printf '%s\n' "$@" > argv
printf '%s\n' '{"type":"thread.started","thread_id":"thread-fixture"}'
`
	binary := filepath.Join(t.TempDir(), "record-argv")
	if err := os.WriteFile(binary, []byte(recorder), 0o700); err != nil {
		t.Fatalf("write Codex argument recorder: %v", err)
	}
	driver := runner.NewCodexDriver(nil)
	for _, launch := range []struct {
		name   string
		start  func(context.Context, runner.RunOptions) (<-chan runner.RunEvent, error)
		prefix []string
		want   []string
	}{
		{"first", driver.Run, []string{"--ask-for-approval", "never", "exec", "--json"}, []string{"--sandbox", "workspace-write"}},
		{"resume", driver.ResumeWith, []string{"--ask-for-approval", "never", "exec", "resume", "thread-fixture"}, []string{"-c", `sandbox_mode="workspace-write"`}},
	} {
		work := t.TempDir()
		events, err := launch.start(t.Context(), runner.RunOptions{CLIPath: binary, WorkDir: work, MaxTurns: 1, TimeoutSeconds: 15, Env: []string{}})
		if err != nil {
			t.Fatalf("%s launch: %v", launch.name, err)
		}
		var terminal []runner.EventKind
		for event := range events {
			if event.Kind == runner.EventKindEnd || (event.Err != nil && event.Err.Fatal) {
				terminal = append(terminal, event.Kind)
			}
		}
		if !slices.Equal(terminal, []runner.EventKind{runner.EventKindEnd}) {
			t.Fatalf("%s recorder terminal events: got %v; want one End", launch.name, terminal)
		}
		data, err := os.ReadFile(filepath.Join(work, "argv"))
		if err != nil {
			t.Fatalf("read %s recorded argv: %v", launch.name, err)
		}
		argv := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		if len(argv) < len(launch.prefix) || !slices.Equal(argv[:len(launch.prefix)], launch.prefix) {
			t.Errorf("%s launch argv = %q; want prefix %q", launch.name, argv, launch.prefix)
		}
		assertCodexFallbackOptions1969(t, launch.name, argv, launch.want)
	}
}

func assertCodexFallbackOptions1969(t *testing.T, name string, argv, want []string) {
	t.Helper()
	var got []string
	for i, arg := range argv {
		if strings.Contains(arg, "danger-full-access") || arg == "--dangerously-bypass-approvals-and-sandbox" {
			t.Errorf("%s launch includes forbidden sandbox argument %q", name, arg)
		}
		switch {
		case arg == "--sandbox":
			got = append(got, arg)
			if i+1 < len(argv) {
				got = append(got, argv[i+1])
			}
		case (arg == "-c" || arg == "--config") && i+1 < len(argv) && strings.HasPrefix(argv[i+1], "sandbox_mode="):
			got = append(got, arg, argv[i+1])
		case strings.HasPrefix(arg, "--sandbox="), strings.Contains(arg, "=sandbox_mode="):
			got = append(got, arg)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s sandbox arguments = %q; want %q", name, got, want)
	}
}
