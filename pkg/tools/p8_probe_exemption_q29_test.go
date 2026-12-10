//go:build darwin || linux

package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/stretchr/testify/require"
)

// Founder Q28 A fixes the text; Q29 A additionally binds its exemption to
// the selected packaged interpreter that the composed child PATH will run.
const p8Q29PublishedProbe = "python -P -s -m omnipus_document_probe --format all"

// The typed selection is the existing PackagedRuntime seam. Only the Python
// process is a harmless identity/argv fixture; real document readiness and
// component archive verification remain separate tests.
func p8Q29PackagedLayout(t *testing.T, home string) documentruntime.Layout {
	t.Helper()
	layout, err := documentruntime.ResolveLayout(home, documentruntime.ManifestRevision, "mia")
	require.NoError(t, err)
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	bin := filepath.Join(root, "bin")
	writeFakeManagedPython(t, bin)
	layout.Packaged = documentruntime.PackagedRuntime{
		Root: root, Bin: bin, Python: filepath.Join(bin, "python"), Fingerprint: strings.Repeat("a", 64),
	}
	_, err = documentruntime.ProvisionFirstParty(layout)
	require.NoError(t, err)
	require.NoError(t, documentruntime.Ready(layout))
	return layout
}

func p8Q29SelectionFixture(t *testing.T, selected, refuse bool) (*ExecTool, context.Context, *fakeShellApprovalRequester, documentruntime.Layout, string) {
	t.Helper()
	// Ask here represents the direct tool boundary's already-approved mode.
	// The harmless lookup witness precedes the operator rule and Auto below.
	tool, ctx, requester, work := permTestFixtureNoSandbox(t, ShellModeAsk, false)
	require.False(t, tool.godMode)
	home, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Setenv(config.EnvHome, home)
	var layout documentruntime.Layout
	if selected {
		layout = p8Q29PackagedLayout(t, home)
	} else {
		layout = provisionLayout(t, home, "mia")
		writeFakeManagedPython(t, layout.Bin)
		require.True(t, layout.Packaged.IsZero(), "Q29(ii): source/fallback has no packaged selection")
	}
	tool.SetDocumentRuntime(layout)
	tool.SetDocumentWriters(func() []component.WriteRoot { return nil })
	if refuse {
		require.False(t, layout.Packaged.IsZero(), "Q29(iii): a wired identity alone is insufficient")
		tool.SetDocumentWriters(func() []component.WriteRoot {
			return []component.WriteRoot{{Path: layout.Packaged.Root, Grant: "Q29 fixture live writer"}}
		})
	}
	paths, err := environmentsetup.WorkspaceEnvPaths(work)
	require.NoError(t, err)
	workspaceBin := filepath.Join(paths.Root, "bin")
	writeFakeManagedPython(t, workspaceBin)
	wantPython := filepath.Join(workspaceBin, "python")
	hostBin := layout.Bin
	if selected {
		hostBin = layout.Packaged.Bin
		if !refuse {
			wantPython = layout.Packaged.Python
		}
	}
	// For (iii), gateway lookup still finds packaged Python while the
	// actual child must select workspace Python after per-call refusal.
	t.Setenv("PATH", hostBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	lookup := tool.Execute(ctx, map[string]any{"command": "command -v python"})
	require.False(t, lookup.IsError, "actual child lookup must succeed: %+v", lookup)
	require.NotNil(t, lookup.ExitCode)
	require.Equal(t, 0, *lookup.ExitCode)
	require.Contains(t, strings.Split(lookup.ForLLM, "\n"), wantPython,
		"Q29 fixture must observe the independently expected Python in the composed child environment")
	require.Zero(t, requester.callCount(), "the lookup witness must not create an approval or grant")
	if refuse {
		require.NotEqual(t, layout.Packaged.Python, wantPython)
		require.Contains(t, lookup.ForLLM, "Q29 fixture live writer", "the per-call refusal must explain the workspace selection")
		require.Equal(t, layout.Packaged, tool.documentRuntime.Packaged, "per-call refusal must not clear the wired identity")
	}
	python, err := shellrule.ResolveBinary("python", os.Getenv("PATH"))
	require.NoError(t, err)
	require.Equal(t, filepath.Join(hostBin, "python"), python)
	tool.commandRules = []shellrule.Rule{{Action: shellrule.ActionAsk, Binary: python}}
	tool.shellMode = fakeShellModeResolver{mode: ShellModeAuto}
	ctx = WithToolCallID(ctx, "p8-q29-exact-probe")
	t.Logf("Q29 selection: wired packaged=%q, gateway Python=%q, actual child Python=%q", layout.Packaged.Python, python, wantPython)
	return tool, ctx, requester, layout, wantPython
}

func TestP8DocumentProbeExemptionRequiresSelectedInterpreter(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		selected, refuse, exempt bool
	}{
		{"packaged_selected_and_resolved_remains_exempt", true, false, true},
		{"no_packaged_interpreter_requires_approval", false, false, false},
		{"workspace_python_after_packaged_refusal_requires_approval", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tool, ctx, requester, layout, wantPython := p8Q29SelectionFixture(t, tc.selected, tc.refuse)
			command := strings.Join(documentruntime.ProbeArgv(layout), " ")
			require.Equal(t, p8Q29PublishedProbe, command, "all Q29 rows invoke exactly the same published text")
			result := tool.Execute(ctx, map[string]any{"command": command})
			t.Logf("Q29 exact-probe result: approvals=%d; result=%+v", requester.callCount(), result)
			if tc.exempt {
				require.Zero(t, requester.callCount(), "Q29(i): the resolved packaged interpreter retains the exemption")
				require.False(t, result.IsError, "packaged exact-command control must run: %+v", result)
				require.NotNil(t, result.ExitCode)
				require.Equal(t, 0, *result.ExitCode)
				require.Contains(t, result.ForLLM, "python="+layout.Packaged.Python+"\n")
				require.Contains(t, result.ForLLM, "args=-P -s -m omnipus_document_probe --format all\n")
			} else {
				require.Equal(t, 1, requester.callCount(), "Q29 A: exact text must not exempt a Python other than the usable selected packaged interpreter")
				require.Equal(t, map[string]any{"command": command, "adr092_kind": "rule_ask"}, requester.lastArg,
					"normal handling must request approval for the complete exact probe")
				require.True(t, result.IsError, "the rejecting human must stop the untrusted interpreter")
				require.Contains(t, result.ForLLM, "denied by test fixture")
				require.Nil(t, result.ExitCode, "approval denial must precede Python process startup")
				require.NotContains(t, result.ForLLM, "python="+wantPython+"\n", "no interpreter output may precede approval")
			}
			require.Empty(t, tool.approvalGrants.AllPathGrants())
			require.False(t, tool.approvalGrants.IsAllowed("session-1", "agent-1", "bash", map[string]any{"command": command}),
				"neither exact exemption nor a rejected approval creates a reusable command grant")
		})
	}
}
