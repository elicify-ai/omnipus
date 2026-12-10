//go:build !windows

package tools

// P8 §7.1(d–i), T-RT-7/8/9. These use the agreed stubs, not reflection.
// The tiny executable is an identity fixture; native readiness is separate.
import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/require"
)

func p8RuntimeLayout(t *testing.T, home string) documentruntime.Layout {
	t.Helper()
	layout, err := documentruntime.ResolveLayout(home, documentruntime.ManifestRevision, "mia")
	require.NoError(t, err)
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "bin"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "bin", "python3"), []byte("fixture-not-launched"), 0755))
	layout.Packaged = documentruntime.PackagedRuntime{Root: root, Bin: filepath.Join(root, "bin"), Python: filepath.Join(root, "bin", "python3"), Fingerprint: strings.Repeat("a", 64)}
	_, err = documentruntime.ProvisionFirstParty(layout)
	require.NoError(t, err)
	return layout
}

func p8AssertRuntimeReadOnly(t *testing.T, policy sandbox.SandboxPolicy, root string) {
	t.Helper()
	readExec := false
	root = filepath.Clean(root)
	for _, rule := range append(append([]sandbox.PathRule{}, policy.FilesystemRules...), policy.AllowedBranches...) {
		path := filepath.Clean(rule.Path)
		if path == root && rule.Access&(sandbox.AccessRead|sandbox.AccessExecute) == sandbox.AccessRead|sandbox.AccessExecute {
			readExec = true
		}
		pathPrefix := strings.TrimRight(path, string(filepath.Separator)) + string(filepath.Separator)
		rootPrefix := strings.TrimRight(root, string(filepath.Separator)) + string(filepath.Separator)
		if path == root || strings.HasPrefix(root, pathPrefix) || strings.HasPrefix(path, rootPrefix) {
			require.Zero(t, rule.Access&sandbox.AccessWrite, "T-RT-8: overlapping rule %s may not grant component writes", path)
		}
	}
	require.True(t, readExec, "T-RT-8: component needs an explicit read+execute rule at %s", root)
}

func p8RunSetupPath(t *testing.T, tool *EnvironmentSetupTool, ctx context.Context) *ToolResult {
	t.Helper()
	done := make(chan *ToolResult, 1)
	start := tool.ExecuteAsync(ctx, map[string]any{"command": `printf 'P8_PATH=%s\n' "$PATH"`, "purpose": "P8 runtime identity fixture", "scope": "shared"}, func(_ context.Context, result *ToolResult) { done <- result })
	require.NotNil(t, start)
	if start.IsError {
		return start
	}
	select {
	case result := <-done:
		return result
	case <-time.After(10 * time.Second):
		t.Fatal("setup runtime fixture child did not terminate")
		return nil
	}
}

func TestP8RuntimeToolContract(t *testing.T) {
	t.Run("T-RT-8_bash_strips_component_ancestor_and_descendant_write_bits", func(t *testing.T) {
		tool, _, _ := p8BlindFixture(t, 0)
		layout := p8RuntimeLayout(t, os.Getenv("OMNIPUS_HOME"))
		tool.SetDocumentRuntime(layout)
		tool.SetDocumentWriters(func() []component.WriteRoot { return nil })
		access := sandbox.AccessRead | sandbox.AccessWrite | sandbox.AccessExecute
		base := sandbox.SandboxPolicy{FilesystemRules: []sandbox.PathRule{
			{Path: string(filepath.Separator), Access: access}, // covering root authority is not a special-case escape.
			{Path: filepath.Dir(layout.Packaged.Root), Access: access},
			{Path: layout.Packaged.Root, Access: access},
			{Path: layout.Packaged.Bin, Access: access},
			{Path: tool.workingDir, Access: access},
		}}
		original := append([]sandbox.PathRule{}, base.FilesystemRules...)
		doc := documentEnvLayer{layout: layout, ok: true}
		policy, err := tool.augmentKernelPolicy(base, tool.workingDir, environmentsetup.RuntimeEnv{}, doc)
		require.NoError(t, err)
		p8AssertRuntimeReadOnly(t, policy, layout.Packaged.Root)
		require.Equal(t, original, base.FilesystemRules, "augmentation must not mutate another call's base policy")
	})
	t.Run("T-RT-8_setup_exposes_read_execute_never_write", func(t *testing.T) {
		tool, ctx, area, work := p8SetupFixture(t, nil, false)
		layout := p8RuntimeLayout(t, os.Getenv("OMNIPUS_HOME"))
		tool.SetDocumentRuntime(layout)
		tool.SetDocumentWriters(func() []component.WriteRoot { return nil })
		limits, err := tool.buildSetupLimits(ctx, area, work, environmentsetup.RuntimeEnv{}, 30)
		require.NoError(t, err)
		require.NotNil(t, limits.KernelPolicy)
		p8AssertRuntimeReadOnly(t, *limits.KernelPolicy, layout.Packaged.Root)
	})
	t.Run("T-RT-9_setup_PATH_puts_packaged_bin_before_generic_and_host", func(t *testing.T) {
		tool, ctx, area, work := p8SetupFixture(t, nil, false)
		layout := p8RuntimeLayout(t, os.Getenv("OMNIPUS_HOME"))
		tool.SetDocumentRuntime(layout)
		tool.SetDocumentWriters(func() []component.WriteRoot { return nil })
		rt := environmentsetup.RuntimeEnv{BinDirs: []string{filepath.Join(work, "workspace-bin")}}
		limits, err := tool.buildSetupLimits(ctx, area, work, rt, 30)
		require.NoError(t, err)
		value, ok := envValue(tool.setupEnv(limits, area, rt), "PATH")
		require.True(t, ok)
		require.Equal(t, layout.Packaged.Bin, filepath.SplitList(value)[0])
	})
	t.Run("T-RT-9_real_bash_child_uses_packaged_bin_first", func(t *testing.T) {
		tool, ctx, _ := p8BlindFixture(t, 0)
		layout := p8RuntimeLayout(t, os.Getenv("OMNIPUS_HOME"))
		tool.SetDocumentRuntime(layout)
		tool.SetDocumentWriters(func() []component.WriteRoot { return nil })
		result := tool.Execute(ctx, map[string]any{"command": `printf 'P8_PATH=%s\n' "$PATH"`})
		require.False(t, result.IsError, result.ForLLM)
		require.Contains(t, result.ForLLM, "P8_PATH="+layout.Packaged.Bin+string(os.PathListSeparator))
	})
	for _, name := range []string{"workspace mount", "operator allowance", "live path grant", "symlink alias", "nil source"} {
		t.Run("T-RT-7_bash_"+name, func(t *testing.T) {
			tool, ctx, _ := p8BlindFixture(t, 0)
			layout := p8RuntimeLayout(t, os.Getenv("OMNIPUS_HOME"))
			tool.SetDocumentRuntime(layout)
			if name != "nil source" {
				path := layout.Packaged.Root
				if name == "symlink alias" {
					path = filepath.Join(t.TempDir(), "alias")
					require.NoError(t, os.Symlink(layout.Packaged.Root, path))
				}
				tool.SetDocumentWriters(func() []component.WriteRoot { return []component.WriteRoot{{Path: path, Grant: name}} })
			}
			result := tool.Execute(ctx, map[string]any{"command": `printf 'P8_PATH=%s\n' "$PATH"`})
			require.NotContains(t, result.ForLLM, "P8_PATH="+layout.Packaged.Bin+string(os.PathListSeparator), "rejected component cannot be on the child's PATH")
			require.Contains(t, strings.ToLower(result.ForLLM), "document", "a refusal must be visible, not a silent host fallback")
			require.Contains(t, strings.ToLower(result.ForLLM), "disabled", "a PATH containing 'documents' alone is not a refusal notice")
			if name != "nil source" {
				require.Contains(t, result.ForLLM, name)
			}
			require.Equal(t, layout.Packaged, tool.documentRuntime.Packaged, "per-call refusal clears only a copy, not the wired identity")
		})
		t.Run("T-RT-7_setup_"+name, func(t *testing.T) {
			tool, ctx, _, _ := p8SetupFixture(t, nil, false)
			layout := p8RuntimeLayout(t, os.Getenv("OMNIPUS_HOME"))
			tool.SetDocumentRuntime(layout)
			if name != "nil source" {
				path := layout.Packaged.Root
				if name == "symlink alias" {
					path = filepath.Join(t.TempDir(), "alias")
					require.NoError(t, os.Symlink(layout.Packaged.Root, path))
				}
				tool.SetDocumentWriters(func() []component.WriteRoot { return []component.WriteRoot{{Path: path, Grant: name}} })
			}
			result := p8RunSetupPath(t, tool, ctx)
			require.NotContains(t, result.ForLLM, "P8_PATH="+layout.Packaged.Bin+string(os.PathListSeparator))
			require.Contains(t, strings.ToLower(result.ForLLM), "document", "setup must report why its runtime is disabled")
			require.Contains(t, strings.ToLower(result.ForLLM), "disabled", "absence from PATH is insufficient without an explicit refusal")
			if name != "nil source" {
				require.Contains(t, result.ForLLM, name)
			}
		})
	}
	t.Run("T-RT-7_bash_rechecks_live_writers_on_every_call", func(t *testing.T) {
		tool, ctx, _ := p8BlindFixture(t, 0)
		layout := p8RuntimeLayout(t, os.Getenv("OMNIPUS_HOME"))
		tool.SetDocumentRuntime(layout)
		var roots []component.WriteRoot
		tool.SetDocumentWriters(func() []component.WriteRoot { return roots })
		args := map[string]any{"command": `printf 'P8_PATH=%s\n' "$PATH"`}
		first := tool.Execute(ctx, args)
		require.False(t, first.IsError, first.ForLLM)
		require.Contains(t, first.ForLLM, "P8_PATH="+layout.Packaged.Bin+string(os.PathListSeparator))
		roots = []component.WriteRoot{{Path: layout.Packaged.Root, Grant: "new timed file allowance"}}
		next := tool.Execute(ctx, args)
		require.NotContains(t, next.ForLLM, "P8_PATH="+layout.Packaged.Bin+string(os.PathListSeparator))
		require.Contains(t, next.ForLLM, "new timed file allowance")
	})
}
