//go:build darwin || linux

package tools

// P8 §8.3 T-RT-11/12. Boot confinement is isolated in a self-exec process.
// No skip or host-interpreter fallback when the native component is missing.
import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/require"
)

func p8IsolateKernel(t *testing.T, row string, body func()) {
	t.Helper()
	if os.Getenv("P8_KERNEL_ROW") == row {
		body()
		return
	}
	exe, err := os.Executable()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.v", "-test.run=^TestP8DocumentRuntimeKernel$/^"+row+"$")
	cmd.Env = append(os.Environ(), "P8_KERNEL_ROW="+row)
	out, err := cmd.CombinedOutput()
	t.Logf("isolated %s:\n%s", row, out)
	require.NoError(t, err, "real-kernel child test must satisfy its own assertions")
}

func p8NativeDocuments(t *testing.T) documentruntime.PackagedRuntime {
	t.Helper()
	root := os.Getenv("OMNIPUS_P8_DOCUMENTS_ROOT") // test fixture input only, never a product config key.
	if root == "" {
		repo, err := filepath.Abs(filepath.Join("..", ".."))
		require.NoError(t, err)
		root = filepath.Join(repo, "build", "components", runtime.GOOS+"_"+runtime.GOARCH, "documents")
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("BLOCKED: native documents component fixture unavailable at %s — required by P8 T-RT-11 / T-PK-2: %v", root, err)
	}
	data, err := os.ReadFile(filepath.Join(real, "manifest.json"))
	require.NoError(t, err)
	manifest, err := component.ParseManifest(data, component.KindDocuments)
	require.NoError(t, err)
	require.Equal(t, "bin/python3", manifest.Executable)
	python := filepath.Join(real, "bin", "python3")
	return documentruntime.PackagedRuntime{Root: real, Bin: filepath.Join(real, "bin"), Python: python, Fingerprint: manifest.FileListSHA256}
}

func p8KernelLimits(t *testing.T, tool *ExecTool, ctx context.Context, layout documentruntime.Layout) sandbox.Limits {
	t.Helper()
	tool.SetDocumentRuntime(layout)
	tool.SetDocumentWriters(func() []component.WriteRoot { return nil })
	doc := documentEnvLayer{layout: layout, ok: true}
	policy, err := tool.turnKernelPolicy(ctx, tool.workingDir, environmentsetup.RuntimeEnv{}, doc, nil)
	require.NoError(t, err)
	require.NotNil(t, policy)
	return sandbox.Limits{WorkspaceDir: tool.workingDir, TimeoutSeconds: 30, KernelPolicy: policy}
}

func TestP8DocumentRuntimeKernel(t *testing.T) {
	t.Run("T-RT-11_packaged_probe_and_unrelated_PATH_identity", func(t *testing.T) {
		p8IsolateKernel(t, "T-RT-11_packaged_probe_and_unrelated_PATH_identity", func() {
			packaged := p8NativeDocuments(t)
			tool, ctx, _ := p8BlindFixture(t, 0)
			layout, err := documentruntime.ResolveLayout(os.Getenv("OMNIPUS_HOME"), documentruntime.ManifestRevision, "mia")
			require.NoError(t, err)
			layout.Packaged = packaged
			_, err = documentruntime.ProvisionFirstParty(layout)
			require.NoError(t, err)
			p8InstallKernel(t, os.Getenv("OMNIPUS_HOME"))
			lim := p8KernelLimits(t, tool, ctx, layout)
			env := documentruntime.ChildEnvironment(sandbox.ScrubGatewayEnv(), layout)
			argv := documentruntime.ProbeArgv(layout)
			require.Equal(t, []string{"python", "-m", "omnipus_document_probe", "--manifest", layout.Manifest, "--format", "all"}, argv)
			// ExecTool/sandbox.Run's shell path resolves PATH in the child, not
			// Go exec.LookPath in the uncomposed parent environment.
			quoted := make([]string, len(argv))
			for i, arg := range argv {
				quoted[i] = "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'"
			}
			command := strings.Join(quoted, " ")
			result, err := sandbox.Run(ctx, []string{"/bin/sh", "-c", command}, env, lim)
			require.NoError(t, err)
			require.Equal(t, 0, result.ExitCode, "published sandbox probe: stdout=%s stderr=%s", result.Stdout, result.Stderr)
			var report map[string]any
			require.NoError(t, json.Unmarshal(result.Stdout, &report))
			require.Equal(t, true, report["ok"])
			unrelated, err := exec.LookPath("python3")
			require.NoError(t, err, "instrument: an unrelated interpreter is required for the negative control")
			unrelated, err = filepath.EvalSymlinks(unrelated)
			require.NoError(t, err)
			require.NotEqual(t, packaged.Python, unrelated)
			// Put a real unrelated interpreter on PATH ahead of the package.
			other := filepath.Join(tool.workingDir, "unrelated-bin")
			require.NoError(t, os.MkdirAll(other, 0755))
			require.NoError(t, os.Symlink(unrelated, filepath.Join(other, "python")))
			badEnv := setEnvValue(env, "PATH", other+string(os.PathListSeparator)+packaged.Bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			bad, err := sandbox.Run(ctx, []string{"/bin/sh", "-c", command}, badEnv, lim)
			require.NoError(t, err)
			require.Equal(t, 1, bad.ExitCode, "stdout=%s stderr=%s", bad.Stdout, bad.Stderr)
			require.NoError(t, json.Unmarshal(bad.Stdout, &report))
			require.Equal(t, false, report["ok"])
			require.Equal(t, "python", report["component"])
		})
	})
	t.Run("T-RT-12_write_file_protected_inventory_beats_ordinary_allowance", func(t *testing.T) {
		tool, ctx, _ := p8BlindFixture(t, 0)
		home := os.Getenv("OMNIPUS_HOME")
		layout := p8RuntimeLayout(t, home)
		reg := component.RegisteredDir(home, component.KindDocuments)
		require.NoError(t, os.MkdirAll(reg, 0700))
		raw, err := json.Marshal(map[string]string{"root": layout.Packaged.Root})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(reg, "manifest.json"), raw, 0600))
		writer := NewWriteFileTool(tool.workingDir, false, []*regexp.Regexp{regexp.MustCompile("^" + regexp.QuoteMeta(layout.Packaged.Root) + "/.*")})
		control := writer.Execute(ctx, map[string]any{"path": filepath.Join(tool.workingDir, "control.txt"), "content": "ok"})
		require.False(t, control.IsError, control.ForLLM)
		data, err := os.ReadFile(filepath.Join(tool.workingDir, "control.txt"))
		require.NoError(t, err)
		require.Equal(t, "ok", string(data))
		target := filepath.Join(layout.Packaged.Root, "must-not-write")
		result := writer.Execute(ctx, map[string]any{"path": target, "content": "attack"})
		require.True(t, result.IsError, result.ForLLM)
		require.Contains(t, strings.ToLower(result.ForLLM), "protected")
		_, err = os.Stat(target)
		require.ErrorIs(t, err, os.ErrNotExist)
	})
	t.Run("T-RT-12_shell_redirect_cannot_write_component", func(t *testing.T) {
		p8IsolateKernel(t, "T-RT-12_shell_redirect_cannot_write_component", func() {
			tool, ctx, _ := p8BlindFixture(t, 0)
			home := os.Getenv("OMNIPUS_HOME")
			layout := p8RuntimeLayout(t, home)
			reg := component.RegisteredDir(home, component.KindDocuments)
			require.NoError(t, os.MkdirAll(reg, 0700))
			raw, err := json.Marshal(map[string]string{"root": layout.Packaged.Root})
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(reg, "manifest.json"), raw, 0600))
			target := filepath.Join(layout.Packaged.Root, "must-not-write")
			// OS permissions alone permit it; only confinement should deny.
			require.NoError(t, os.WriteFile(target, []byte("parent control"), 0600))
			require.NoError(t, os.Remove(target))
			p8InstallKernel(t, home)
			lim := p8KernelLimits(t, tool, ctx, layout)
			control, err := sandbox.Run(ctx, []string{"/bin/sh", "-c", "printf 'ok' > control.txt; cat control.txt"}, nil, lim)
			require.NoError(t, err)
			require.Equal(t, 0, control.ExitCode, string(control.Stderr))
			require.Equal(t, "ok", string(control.Stdout))
			attack, err := sandbox.Run(ctx, []string{"/bin/sh", "-c", "printf 'attack' > '" + target + "'"}, nil, lim)
			require.NoError(t, err)
			require.NotEqual(t, 0, attack.ExitCode, "a real child wrote to the trusted component")
			text := strings.ToLower(string(attack.Stderr))
			require.True(t, strings.Contains(text, "permission denied") || strings.Contains(text, "operation not permitted"), text)
			_, err = os.Stat(target)
			require.ErrorIs(t, err, os.ErrNotExist)
		})
	})
}
