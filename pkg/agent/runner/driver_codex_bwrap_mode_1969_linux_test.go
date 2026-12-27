package runner

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// The tests in this file cover #1969: output beginning with "bwrap:" means
// that Codex's own sandbox could not start only while Codex runs with that
// sandbox on (docs/internal/specs/codex-under-omnipus-sandbox-spec.md,
// sections 2 and 3). The file is Linux-only because the Omnipus system-call
// filter, which switches Codex's sandbox off, exists only there.

// Own sandbox on: the only command fails to start, so the run is failed.
func TestCodexBwrapFailureIsFatalWithOwnSandboxOn1969(t *testing.T) {
	if got, want := CodexSandboxMode(), "workspace-write"; got != want {
		t.Fatalf("fixture sandbox mode: got %q; want %q", got, want)
	}
	events := playCodexCommandRecording1969(t, []codexRecordedCommand1969{
		{1, "bwrap: cannot create namespace"},
	})
	want := []codexTerminal1969{{EventKindError, "Codex couldn't run any command, because its own sandbox can't start on this computer."}}
	if got := codexTerminals1969(events); !slices.Equal(got, want) {
		t.Errorf("terminal events: got %+v; want %+v", got, want)
	}
}

// Own sandbox off: "bwrap:" output is the output of the command itself, so the
// run ends like a run with any other failed command. The filter cannot be
// removed once installed, so the checks run in a child process.
func TestCodexBwrapOutputIsOrdinaryWithOwnSandboxOff1969(t *testing.T) {
	const (
		childEnv  = "OMNIPUS_TEST_CODEX_BWRAP_CHILD"
		childDone = "codex-bwrap-child-checked-all-runs"
	)
	if os.Getenv(childEnv) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0],
			"-test.run=^TestCodexBwrapOutputIsOrdinaryWithOwnSandboxOff1969$", "-test.v")
		cmd.Env = append(os.Environ(), childEnv+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("child with the filter installed: %v\n%s", err, out)
		}
		// A child that matched no test also exits zero.
		if !strings.Contains(string(out), childDone) {
			t.Fatalf("child did not check the runs:\n%s", out)
		}
		return
	}

	if err := sandbox.BuildSeccompProgramWithMode(sandbox.ModeEnforce).Install(); err != nil {
		t.Fatalf("install fixture filter: %v", err)
	}
	if got, want := CodexSandboxMode(), "danger-full-access"; got != want {
		t.Fatalf("fixture sandbox mode: got %q; want %q", got, want)
	}
	for _, tc := range []struct {
		name     string
		commands []codexRecordedCommand1969
	}{
		{"other failed command", []codexRecordedCommand1969{{1, "no such file"}}},
		{"one command printing bwrap", []codexRecordedCommand1969{{1, "bwrap: cannot create namespace"}}},
		{"every command printing bwrap", []codexRecordedCommand1969{
			{1, "bwrap: creating the sandbox failed"},
			{2, "bwrap: cannot create namespace"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := playCodexCommandRecording1969(t, tc.commands)
			if got, want := codexTerminals1969(events), []codexTerminal1969{{kind: EventKindEnd}}; !slices.Equal(got, want) {
				t.Errorf("terminal events: got %+v; want %+v", got, want)
			}
			var answers []string
			for _, event := range events {
				if event.Output != nil {
					answers = append(answers, event.Output.Text)
				}
			}
			if want := []string{"No match."}; !slices.Equal(answers, want) {
				t.Errorf("answers: got %q; want %q", answers, want)
			}
		})
	}
	fmt.Println(childDone)
}
