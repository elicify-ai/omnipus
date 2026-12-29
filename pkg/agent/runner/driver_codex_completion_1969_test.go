//go:build !windows

package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Spec section 3, T4: a clean CLI exit is not a successful run if no command could start.
func TestCodexSandboxStartFailuresEndFatally1969(t *testing.T) {
	events := playCodexCommandRecording1969(t, []codexRecordedCommand1969{
		{1, "bwrap: creating the sandbox failed"},
		{1, "bwrap: cannot create namespace"},
	})
	checkCodexOwnSandboxCause1969(t, events)
}

// checkCodexOwnSandboxCause1969 checks that the run ends with one fatal error
// that reports the cause of spec section 3 and carries text for the log. The
// sentence a person sees comes from the error catalogue, not from the driver.
func checkCodexOwnSandboxCause1969(t *testing.T, events []RunEvent) {
	t.Helper()
	got := codexTerminals1969(events)
	if len(got) != 1 || got[0].kind != EventKindError {
		t.Fatalf("terminal events: got %+v; want one fatal error", got)
	}
	// Spec section 3 names the cause: "Codex's own sandbox".
	if !strings.Contains(got[0].message, "Codex's own sandbox") {
		t.Errorf("log text: got %q; want it to name Codex's own sandbox", got[0].message)
	}
	for _, event := range events {
		if event.Kind == EventKindError && event.Err != nil && event.Err.Fatal && event.Err.Type != ErrorTypeCodexOwnSandboxStart {
			t.Errorf("error cause: got %q; want %q", event.Err.Type, ErrorTypeCodexOwnSandboxStart)
		}
	}
}

// Spec section 3, T5: ordinary nonzero results and runs where a command ran still finish.
func TestCodexCommandsThatRanCanFinish1969(t *testing.T) {
	for _, tc := range []struct {
		name     string
		commands []codexRecordedCommand1969
	}{
		{"ordinary exit one", []codexRecordedCommand1969{{1, ""}}},
		{"one start failure and one success", []codexRecordedCommand1969{{1, "bwrap: cannot create namespace"}, {0, "ran"}}},
		{"no commands", nil},
		{"start prefix only in later output", []codexRecordedCommand1969{{1, "command ran\nbwrap: quoted diagnostic"}}},
		{"prefix with successful exit", []codexRecordedCommand1969{{0, "bwrap: quoted diagnostic"}}},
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
			if len(events) == 0 || events[len(events)-1].Kind != EventKindEnd {
				t.Errorf("the successful end must be last: got %+v", events)
			}
		})
	}
}

type codexRecordedCommand1969 struct {
	exitCode int
	output   string
}

type codexTerminal1969 struct {
	kind    EventKind
	message string
}

func codexTerminals1969(events []RunEvent) []codexTerminal1969 {
	var terminals []codexTerminal1969
	for _, event := range events {
		switch {
		case event.Kind == EventKindEnd:
			terminals = append(terminals, codexTerminal1969{kind: EventKindEnd})
		case event.Kind == EventKindError && event.Err != nil && event.Err.Fatal:
			terminals = append(terminals, codexTerminal1969{kind: EventKindError, message: event.Err.Message})
		}
	}
	return terminals
}

func playCodexCommandRecording1969(t *testing.T, commands []codexRecordedCommand1969) []RunEvent {
	t.Helper()
	var recording strings.Builder
	recording.WriteString("{\"type\":\"thread.started\",\"thread_id\":\"thread-fixture\"}\n{\"type\":\"turn.started\"}\n")
	for i, command := range commands {
		fmt.Fprintf(&recording, "{\"type\":\"item.started\",\"item\":{\"id\":\"item_%d\",\"type\":\"command_execution\",\"command\":\"grep needle fixture\",\"aggregated_output\":\"\",\"exit_code\":null,\"status\":\"in_progress\"}}\n", i)
		status := "completed"
		if command.exitCode != 0 {
			status = "failed"
		}
		fmt.Fprintf(&recording, "{\"type\":\"item.completed\",\"item\":{\"id\":\"item_%d\",\"type\":\"command_execution\",\"command\":\"grep needle fixture\",\"aggregated_output\":%q,\"exit_code\":%d,\"status\":%q}}\n", i, command.output, command.exitCode, status)
	}
	recording.WriteString("{\"type\":\"item.completed\",\"item\":{\"id\":\"answer\",\"type\":\"agent_message\",\"text\":\"No match.\"}}\n{\"type\":\"turn.completed\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}\n")
	binary := filepath.Join(t.TempDir(), "recording")
	script := "#!/bin/sh\nif [ \"$1\" = --version ]; then printf '%s\\n' 'codex-cli 0.1.0'; exit 0; fi\nprintf '%s' " + shellQuote1979(recording.String()) + "\n"
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	events, err := NewCodexDriver(nil).Run(t.Context(), RunOptions{CLIPath: binary, MaxTurns: 4, TimeoutSeconds: 15})
	if err != nil {
		t.Fatalf("play CLI recording: %v", err)
	}
	var got []RunEvent
	for event := range events {
		got = append(got, event)
	}
	return got
}
