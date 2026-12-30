//go:build darwin || linux

package tools

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/stretchr/testify/require"
)

// R7's oracle is derived from the founder-approved SEC-03 correction, not
// blindReachSentence output. Keep the exact pre-round macOS/older-ABI copy;
// the new Linux copy names TCP destination ports and the UDP exception.
// No fake OS/kernel probe, production mutation, copied function, or skip.
// A run covers ONLY its logged native platform and ABI, never all variants.
func TestP8BlindReachSentenceMatchesNativeBoundary(t *testing.T) {
	t.Run("exact-native-policy-ports", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, 0)
		proxy, port := s1BashProxy(t)
		tool.proxy = proxy
		perm, refused := tool.enforceShellPermissionMode(ctx, `curl "$X" https://example.test`)
		require.Nil(t, refused)
		require.NotNil(t, perm)
		require.Empty(t, human.requests)
		policy, err := tool.turnKernelPolicy(ctx, tool.workingDir, environmentsetup.RuntimeEnv{}, documentEnvLayer{}, perm)
		require.NoError(t, err)
		connect := []uint16{53, 80, 443, port}
		slices.Sort(connect)
		s1BashAssertPorts(t, policy, connect, []uint16{})
	})
	t.Run("unreadable-local-command-no-card", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, 0)
		const command = `echo "$X"`
		perm, refused := tool.enforceShellPermissionMode(ctx, command)
		require.Nil(t, refused)
		require.NotNil(t, perm)
		require.Empty(t, human.requests)
	})
}

// FR-009 / T-BC-1–3: successful permission is not evidence that the unchanged
// command ran. Observe the actual child argument at the process boundary.
func TestP8BlindAutoExecutesExactCommandWithoutCardOrGrant(t *testing.T) {
	tool, ctx, human := p8BlindFixture(t, 0)
	// The quoted semicolon splits the rule check's segments, not the shell's
	// arguments. The last argument prints zero bytes, so output stays fixed.
	const command = `printf  '%s%.0s'  'literal  value'  'unused;argument'`
	verdict := tool.evaluateCommandRules(command)
	var blind bool
	for _, segment := range verdict.Segments {
		blind = blind || segment.BlindReason != ""
	}
	require.True(t, blind, "fixture: a quoted separator must leave the rule classifier blind")

	auditDir := t.TempDir()
	logger, err := audit.NewLogger(audit.LoggerConfig{Dir: auditDir, RetentionDays: 1})
	require.NoError(t, err)
	tool.SetAuditLogger(logger)
	received := installP8CommandObserver(t, tool.workingDir)
	call := autoShellAuditCall2305{id: "p8-blind-auto-call", command: command}
	ctx = WithToolCallID(ctx, call.id)
	result := tool.Execute(ctx, map[string]any{"command": command})
	require.NotNil(t, result)
	require.False(t, result.IsError, "the unreadable command must run under Auto: %s", result.ForLLM)
	require.NotNil(t, result.ExitCode, "the real child must finish")
	require.Zero(t, *result.ExitCode)
	raw, err := os.ReadFile(received)
	require.NoError(t, err, "preflight without a child leaves no argument receipt")
	require.Equal(t, []byte(command), raw, "the child must see the command byte for byte")
	require.Equal(t, "literal  value", result.ForLLM, "the real shell evaluated the command")
	require.Empty(t, human.requests, "Auto must not ask about the unreadable command")
	store := tool.approvalGrants
	require.NotNil(t, store)
	require.Empty(t, store.AllPathGrants(), "there must be no saved path authority")
	require.False(t, store.IsAllowed("session-1", "agent-1", "bash", map[string]any{"command": command}),
		"there must be no saved exact-command authority")
	printfBinary, err := shellrule.ResolveBinary("printf", os.Getenv("PATH"))
	require.NoError(t, err)
	require.False(t, store.IsPrefixAllowed("session-1", "agent-1", "bash", printfBinary, []string{"%s%.0s", "literal  value", "unused;argument"}, false),
		"there must be no saved prefix authority")
	rows := readAuditRows(t, logger, auditDir)
	require.Empty(t, rowsForEventType(rows, audit.EventShellGrantRecorded),
		"no authority was recorded even temporarily in the grant store")
	// T-BC-10 / FR-027: the isolated log must contain only this action.
	requireAutoShellAudit2305(t, rows, call)
}

func installP8CommandObserver(t *testing.T, workingDir string) string {
	t.Helper()
	realShell, err := exec.LookPath("sh")
	require.NoError(t, err)
	require.True(t, filepath.IsAbs(realShell), "fixture needs an absolute real shell before replacing PATH")
	const receipt = "p8-child-command.bin"
	bin := filepath.Join(workingDir, "p8-observer-bin")
	require.NoError(t, os.Mkdir(bin, 0o700))
	// This child records raw argv, then really runs the same argv with the
	// system shell. No shell decision or execution result is stubbed out.
	observer := "#!/bin/sh\n" +
		"[ \"$#\" -eq 2 ] && [ \"$1\" = -c ] || exit 91\n" +
		"printf '%s' \"$2\" > " + receipt + " || exit 92\n" +
		"exec " + wu23Quote(realShell) + " \"$@\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(bin, "sh"), []byte(observer), 0o700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return filepath.Join(workingDir, receipt)
}
