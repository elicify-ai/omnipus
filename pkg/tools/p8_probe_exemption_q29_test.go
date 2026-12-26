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
	tool, ctx, requester, _ := permTestFixtureNoSandbox(t, ShellModeAsk, false)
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
	// The keyed places resolve against the data folder, so the work folder
	// must sit below it; the fixture tool's working dir moves with it.
	work := filepath.Join(home, "workspaces", "q29-selection", "work")
	require.NoError(t, os.MkdirAll(work, 0o755))
	tool.workingDir = work
	places, err := environmentsetup.WorkdirPlaces(home, work)
	require.NoError(t, err)
	workspaceBin := filepath.Join(places.Env, "bin")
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

// These process-edge fixtures report an identity baked into each file, so a
// child following the outside-root link cannot masquerade as packaged Python.
func p8Q29WriteIdentityPython(t *testing.T, bin, identity string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(bin, 0o755))
	script := "#!/bin/sh\nprintf 'q29_identity=" + identity + "\\npython=%s\\nargs=%s\\n' \"$0\" \"$*\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(bin, "python"), []byte(script), 0o755))
}

// p8Q29ResolutionFixture keeps the package selected and the writer check real.
// The typed identity models a stale selection, not a verified component archive.
// In the link case the per-call exemption must follow the executable's link
// before checking containment: a lexical bin/python inside Root is not enough.
func p8Q29ResolutionFixture(t *testing.T, scenario string) (*ExecTool, context.Context, *fakeShellApprovalRequester, documentruntime.Layout, string) {
	t.Helper()
	tool, ctx, requester, _ := permTestFixtureNoSandbox(t, ShellModeAsk, false)
	require.False(t, tool.godMode)
	home, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Setenv(config.EnvHome, home)
	layout := provisionLayout(t, home, "mia")
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	bin := filepath.Join(root, "bin")
	require.NoError(t, os.MkdirAll(bin, 0o755))
	layout.Packaged = documentruntime.PackagedRuntime{
		Root: root, Bin: bin, Python: filepath.Join(bin, "python"), Fingerprint: strings.Repeat("a", 64),
	}
	// The keyed places resolve against the data folder, so the work folder
	// must sit below it; the fixture tool's working dir moves with it.
	work := filepath.Join(home, "workspaces", "q29-resolution", "work")
	require.NoError(t, os.MkdirAll(work, 0o755))
	tool.workingDir = work
	places, err := environmentsetup.WorkdirPlaces(home, work)
	require.NoError(t, err)
	workspaceBin := filepath.Join(places.Env, "bin")
	p8Q29WriteIdentityPython(t, workspaceBin, "workspace")
	gatewayBin := filepath.Join(home, "gateway-bin")
	p8Q29WriteIdentityPython(t, gatewayBin, "gateway")
	wantPython, wantIdentity := layout.Packaged.Python, "packaged"
	switch scenario {
	case "empty_bin":
		entries, readErr := os.ReadDir(bin)
		require.NoError(t, readErr)
		require.Empty(t, entries, "selected packaged bin must exist but contain no Python")
		wantPython, wantIdentity = filepath.Join(workspaceBin, "python"), "workspace"
	case "outside_link":
		outside, resolveErr := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, resolveErr)
		p8Q29WriteIdentityPython(t, outside, "outside_packaged_root")
		target := filepath.Join(outside, "python")
		require.NoError(t, os.Symlink(target, layout.Packaged.Python))
		resolved, resolveErr := filepath.EvalSymlinks(layout.Packaged.Python)
		require.NoError(t, resolveErr)
		require.Equal(t, target, resolved, "link target is outside the selected component root")
		wantIdentity = "outside_packaged_root"
	case "gateway_differs":
		p8Q29WriteIdentityPython(t, bin, "packaged")
	default:
		t.Fatalf("unknown Q29 resolution fixture %q", scenario)
	}
	require.NoError(t, documentruntime.Ready(layout))
	require.False(t, layout.Packaged.IsZero(), "new rows must not use the early no-package/refusal rejection")
	tool.SetDocumentRuntime(layout)
	tool.SetDocumentWriters(func() []component.WriteRoot { return nil })
	t.Setenv("PATH", gatewayBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// Both witnesses use the actual execution boundary in already-approved Ask
	// mode, before any rule exists. Only harmless fixture processes are run.
	lookup := tool.Execute(ctx, map[string]any{"command": "command -v python"})
	require.False(t, lookup.IsError, "child lookup witness: %+v", lookup)
	require.NotNil(t, lookup.ExitCode)
	require.Equal(t, 0, *lookup.ExitCode)
	require.Equal(t, wantPython+"\n", lookup.ForLLM, "child PATH must choose the independently expected fixture")
	identity := tool.Execute(ctx, map[string]any{"command": "python --q29-identity"})
	require.False(t, identity.IsError, "child identity witness: %+v", identity)
	require.NotNil(t, identity.ExitCode)
	require.Equal(t, 0, *identity.ExitCode)
	require.Equal(t, "q29_identity="+wantIdentity+"\npython="+wantPython+"\nargs=--q29-identity\n", identity.ForLLM)
	require.Zero(t, requester.callCount(), "witnesses must create no approval or grant")
	require.Equal(t, layout.Packaged, tool.documentRuntime.Packaged, "keep the wired selection unchanged")
	gatewayPython, err := shellrule.ResolveBinary("python", os.Getenv("PATH"))
	require.NoError(t, err)
	require.Equal(t, filepath.Join(gatewayBin, "python"), gatewayPython)
	require.NotEqual(t, gatewayPython, wantPython, "gateway and actual-child Python must be different files")
	tool.commandRules = []shellrule.Rule{{Action: shellrule.ActionAsk, Binary: gatewayPython}}
	tool.shellMode = fakeShellModeResolver{mode: ShellModeAuto}
	ctx = WithToolCallID(ctx, "p8-q29-resolution-"+scenario)
	t.Logf("Q29 resolution=%s: selected=%q; gateway=%q; child=%q; child identity=%q", scenario, layout.Packaged.Python, gatewayPython, wantPython, wantIdentity)
	return tool, ctx, requester, layout, wantPython
}

func TestP8DocumentProbeExemptionRequiresSelectedInterpreter(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		selected, refuse, exempt bool
		resolution               string
	}{
		{"packaged_selected_and_resolved_remains_exempt", true, false, true, ""},
		{"no_packaged_interpreter_requires_approval", false, false, false, ""},
		{"workspace_python_after_packaged_refusal_requires_approval", true, true, false, ""},
		{"selected_packaged_bin_without_python_requires_approval", true, false, false, "empty_bin"},
		{"packaged_python_link_outside_root_requires_approval", true, false, false, "outside_link"},
		{"selected_packaged_python_with_other_gateway_python_remains_exempt", true, false, true, "gateway_differs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var (
				tool       *ExecTool
				ctx        context.Context
				requester  *fakeShellApprovalRequester
				layout     documentruntime.Layout
				wantPython string
			)
			if tc.resolution == "" {
				tool, ctx, requester, layout, wantPython = p8Q29SelectionFixture(t, tc.selected, tc.refuse)
			} else {
				tool, ctx, requester, layout, wantPython = p8Q29ResolutionFixture(t, tc.resolution)
			}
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
