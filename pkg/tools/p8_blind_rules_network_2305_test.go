//go:build !windows

package tools

// T-BC-8 and T-BC-9b, returned in order 20 in the form the spec names
// (net-old-tests.md rows "T-BC-8, all five rows" and "T-BC-9b", spec §10).
// T-BC-8: when a command that asks under Auto-approve is refused — no answer,
// cancel, end of the time, stop, or nobody there — nothing runs, no file is
// created, and nothing is stored. With nobody there no card is shown at all.
// T-BC-9b: when no refusal happens and the command really starts, the
// operating system refuses the write ("permission denied"): no file, nothing
// stored for a file, a command or the internet, and no card. The timed-card
// variant is gone because the time choice no longer exists.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/stretchr/testify/require"
)

// destructiveWithMarker2305 is visibly destructive under Auto (git reset
// --hard is in shell_destructive.go's destructive table) and also tries to
// leave a marker file, so "nothing was run" is checked on disk as well as in
// the refusal text.
func destructiveWithMarker2305(marker string) string {
	return `git reset --hard HEAD; printf '%s' "$X" > '` + marker + `'`
}

func assertNothingStored2305(t *testing.T, tool *ExecTool, command string) {
	t.Helper()
	require.Empty(t, tool.approvalGrants.AllPathGrants(),
		"a refused or OS-refused call must store no path allowance")
	require.False(t, tool.approvalGrants.IsAllowed("session-1", "agent-1", "bash", map[string]any{"command": command}),
		"the refused command must not become an exact allowance")
	resolved, err := shellrule.ResolveBinary("ls", os.Getenv("PATH"))
	require.NoError(t, err)
	require.False(t, tool.approvalGrants.IsPrefixAllowed("session-1", "agent-1", "bash", resolved, []string{"-la"}, false),
		"no shell-family allowance may be stored")
	require.Empty(t, tool.approvalGrants.EndFor(nil, "bash"),
		"a refused or OS-refused call must store no bash/file/command allowance")
}

func TestP8BlindNoAnswerCancelTimeoutStop_2305_TBC8(t *testing.T) {
	for _, row := range []struct {
		name   string
		reason string
	}{
		{"T-BC-8_no_answer", ""},
		{"T-BC-8_cancel", "cancelled"},
		{"T-BC-8_end_of_the_time", "approval_timeout"},
		{"T-BC-8_stop", "turn_cancelled"},
	} {
		t.Run(row.name, func(t *testing.T) {
			tool, ctx, human := p8BlindFixture(t, time.Hour)
			human.approve = false
			human.reason = row.reason
			marker := filepath.Join(tool.workingDir, "tbc8-must-not-exist")
			command := destructiveWithMarker2305(marker)

			result := tool.Execute(ctx, map[string]any{"command": command})
			require.NotNil(t, result)
			require.True(t, result.IsError, "a refused destructive command must be an error: %s", result.ForLLM)
			require.Contains(t, result.ForLLM, "Nothing was run.",
				"the refusal must say nothing was run: %s", result.ForLLM)
			require.Len(t, human.requests, 1, "the destructive command asks once under Auto")
			require.Equal(t, destructiveKind, human.requests[0]["adr092_kind"],
				"the card is the destructive card")
			require.Contains(t, human.requests[0]["command"], "git reset --hard",
				"the card names the destructive command")
			require.NoFileExists(t, marker, "no command may run after a refusal")
			assertNothingStored2305(t, tool, command)
		})
	}
}

func TestP8BlindNobodyThereNoCard_2305_TBC8(t *testing.T) {
	tool, ctx, human := p8BlindFixture(t, time.Hour)
	touchBinary, err := shellrule.ResolveBinary("touch", os.Getenv("PATH"))
	require.NoError(t, err)
	tool.commandRules = []shellrule.Rule{{Binary: touchBinary, Action: shellrule.ActionAsk}}
	ctx = WithAutoDenyAsk(ctx, true)
	marker := filepath.Join(tool.workingDir, "tbc8-unattended-must-not-exist")
	command := "touch '" + marker + "'"

	result := tool.Execute(ctx, map[string]any{"command": command})
	require.NotNil(t, result)
	require.True(t, result.IsError, "nobody-there refusal must be an error: %s", result.ForLLM)
	require.Contains(t, result.ForLLM, "auto-denied",
		"the refusal must give the unattended reason: %s", result.ForLLM)
	require.Empty(t, human.requests,
		"T-BC-8 nobody there: no approval card may be shown at all")
	require.NoFileExists(t, marker, "nothing may run when nobody is there")
	assertNothingStored2305(t, tool, command)
}

func TestP8BlindOSWriteRefusalAfterStart_2305_TBC9b(t *testing.T) {
	tool, ctx, human := p8BlindFixture(t, 0)
	locked := filepath.Join(tool.workingDir, "read-only-dir")
	require.NoError(t, os.Mkdir(locked, 0o500))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	// Quote the literal directory; no interpolation of shell text by the test.
	command := `d='` + locked + `'; printf '%s' "$X" > "$d/f"; code=$?; exit "$code"`

	result := tool.Execute(ctx, map[string]any{"command": command})
	require.NotNil(t, result)
	require.True(t, result.IsError, "the OS refusal must make the call fail: %s", result.ForLLM)
	require.NotNil(t, result.ExitCode, "the command really started and exited")
	require.NotZero(t, *result.ExitCode, "the shell's write failed")
	require.Contains(t, strings.ToLower(result.ForLLM), "permission denied",
		"the operating system's refusal must reach the result: %s", result.ForLLM)
	_, err := os.Stat(filepath.Join(locked, "f"))
	require.True(t, errors.Is(err, os.ErrNotExist),
		"the OS-refused write must leave no file, got err=%v", err)
	require.Empty(t, human.requests,
		"T-BC-9b: an Auto command that starts and hits the OS refusal shows no card")
	assertNothingStored2305(t, tool, command)
}
