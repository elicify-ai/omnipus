//go:build darwin || linux

package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/stretchr/testify/require"
)

// Founder Q28 A and H1 ruling D: independent of the production argv builder.
const p8H1ExactProbeCommand = "python -P -s -m omnipus_document_probe --format all"

// H1 F1: runnable variants still obey the operator Ask under Auto. The
// independently forbidden suffix is refused before a card (FR-008/010).
// The human decision, mode source and Python process are fixtures; Execute,
// rule evaluation and approval routing are real.
func TestP8DocumentProbeExemptionRequiresExactCommand(t *testing.T) {
	for _, tc := range []struct {
		name           string
		suffix         string
		appendManifest bool
	}{
		{"protected_manifest_suffix_refused_without_approval", "; cat ", true},
		{"extra_argument_requires_approval", " --format docx", false},
		{"piped_probe_requires_approval", " 2>&1 | head -60", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tool, ctx, requester, _ := permTestFixtureNoSandbox(t, ShellModeAuto, false)
			require.False(t, tool.godMode, "the exemption must be distinguished outside God Mode")
			home, err := filepath.EvalSymlinks(t.TempDir())
			require.NoError(t, err)
			t.Setenv(config.EnvHome, home)
			// Q29 A retains this control's exemption only for selected packaged
			// Python. Keep every exact/variant approval assertion below intact.
			layout := p8Q29PackagedLayout(t, home)
			tool.SetDocumentRuntime(layout)
			tool.SetDocumentWriters(func() []component.WriteRoot { return nil })
			// Resolve the operator rule and child process to the same isolated
			// executable, independent of whichever Python the host provides.
			t.Setenv("PATH", layout.Packaged.Bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			python, err := shellrule.ResolveBinary("python", os.Getenv("PATH"))
			require.NoError(t, err)
			require.Equal(t, layout.Packaged.Python, python)
			tool.commandRules = []shellrule.Rule{{Action: shellrule.ActionAsk, Binary: python}}
			ctx = WithToolCallID(ctx, "p8-h1-exact-match")

			published := strings.Join(documentruntime.ProbeArgv(layout), " ")
			require.Equal(t, p8H1ExactProbeCommand, published, "founder Q28 A published command")
			exact := tool.Execute(ctx, map[string]any{"command": published})
			require.Zero(t, requester.callCount(), "the exact published command remains exempt from Ask")
			require.False(t, exact.IsError, "exact-command control must really run: %+v", exact)
			require.NotNil(t, exact.ExitCode, "exact-command control must reach the process edge")
			require.Equal(t, 0, *exact.ExitCode)
			require.Contains(t, exact.ForLLM, "args=-P -s -m omnipus_document_probe --format all\n")

			variant := published + tc.suffix
			var manifestBefore []byte
			if tc.appendManifest {
				manifestBefore, err = os.ReadFile(layout.Manifest)
				require.NoError(t, err)
				variant += strconv.Quote(layout.Manifest)
			}
			require.True(t, VerdictHasGenuineAskRuleMatch(tool.evaluateCommandRules(variant)),
				"the operator rule genuinely matches the changed command")
			denied := tool.Execute(ctx, map[string]any{"command": variant})
			require.NotNil(t, denied)
			require.True(t, denied.IsError, "a denied variant must not run")
			if tc.appendManifest {
				require.Zero(t, requester.callCount(), "a permanent protected-file refusal precedes any card")
				var refusal gen.PermissionDenied
				require.NoError(t, json.Unmarshal([]byte(denied.ForLLM), &refusal))
				require.Equal(t, "permission_denied", refusal.Error)
				require.Equal(t, "bash", refusal.Tool)
				require.NotNil(t, refusal.Code)
				require.Equal(t, "protected_internal_file", *refusal.Code)
				require.ErrorIs(t, denied.Err, ErrCarveOut)
				require.True(t, refusal.Permanent)
				require.Contains(t, refusal.Reason, "protected internal files")
				manifestAfter, err := os.ReadFile(layout.Manifest)
				require.NoError(t, err)
				require.Equal(t, manifestBefore, manifestAfter, "the protected fixture manifest is untouched")
			} else {
				require.Equal(t, 1, requester.callCount(), "a runnable non-exempt variant must request ordinary rule approval")
				require.Equal(t, map[string]any{"command": variant, "adr092_kind": "rule_ask"}, requester.lastArg,
					"approval must identify the complete unchanged variant and its operator-rule cause")
				require.Contains(t, denied.ForLLM, "denied by test fixture", "the refusal must preserve the human decision")
			}
			require.Nil(t, denied.ExitCode, "refusal must occur before spawning the variant")
			require.Empty(t, tool.approvalGrants.AllPathGrants(), "neither exemption nor denial creates a path grant")
			require.False(t, tool.approvalGrants.IsAllowed("session-1", "agent-1", "bash", map[string]any{"command": variant}),
				"a denied variant must not acquire a reusable command grant")

			if tc.name == "extra_argument_requires_approval" {
				// Prove this Ask control is runnable: only the person's answer
				// changes, and the same variant reaches the fixture interpreter.
				requester.approve = true
				accepted := tool.Execute(WithToolCallID(ctx, "p8-h1-approved-variant"), map[string]any{"command": variant})
				require.Equal(t, 2, requester.callCount(), "the second attempt asks exactly once again")
				require.False(t, accepted.IsError)
				require.NotNil(t, accepted.ExitCode)
				require.Equal(t, 0, *accepted.ExitCode)
				require.Contains(t, accepted.ForLLM, "args=-P -s -m omnipus_document_probe --format all --format docx\n")
			}
		})
	}
}
