//go:build darwin || linux

package tools

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/stretchr/testify/require"
)

// Founder Q28 A and H1 ruling D: independent of the production argv builder.
const p8H1ExactProbeCommand = "python -P -s -m omnipus_document_probe --format all"

// CHECK H1 F1: ordinary Auto can also run a piped probe without approval.
// Install an explicit Ask rule so observing a successful variant cannot hide
// a broadened exemption. Only the human decision, mode source and Python
// process are fixtures; Execute, rule evaluation and approval routing are real.
func TestP8DocumentProbeExemptionRequiresExactCommand(t *testing.T) {
	for _, tc := range []struct {
		name           string
		suffix         string
		appendManifest bool
	}{
		{"protected_manifest_suffix_requires_approval", "; cat ", true},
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
			if tc.appendManifest {
				variant += strconv.Quote(layout.Manifest)
			}
			t.Logf("exact=%q; non-exempt variant=%q", published, variant)
			denied := tool.Execute(ctx, map[string]any{"command": variant})
			require.Equal(t, 1, requester.callCount(), "H1 exact-match exemption: a suffixed probe must request ordinary rule approval")
			require.Equal(t, map[string]any{"command": variant, "adr092_kind": "rule_ask"}, requester.lastArg,
				"approval must identify the complete unchanged variant and its operator-rule cause")
			require.True(t, denied.IsError, "a denied variant must not run: %+v", denied)
			require.Contains(t, denied.ForLLM, "denied by test fixture", "the refusal must preserve the human decision")
			require.Nil(t, denied.ExitCode, "refusal must occur before spawning the variant")
			require.Empty(t, tool.approvalGrants.AllPathGrants(), "neither exemption nor denial creates a path grant")
			require.False(t, tool.approvalGrants.IsAllowed("session-1", "agent-1", "bash", map[string]any{"command": variant}),
				"a denied variant must not acquire a reusable command grant")
		})
	}
}
