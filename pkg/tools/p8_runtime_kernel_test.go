//go:build p8native && (darwin || linux)

package tools

// P8 §8.3 T-RT-11/12 and H1 ruling T-RT-13. Boot confinement is isolated in a self-exec process.
// The dedicated p8native lane must install the native component first.
// No skip or host-interpreter fallback when the native component is missing.
import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// H1 ruling amended by founder Q28 A, 2026-12-06 10:28Z. This literal is
// independent of ProbeArgv; keep the exact command in one constant per file.
const p8KernelExpectedProbeCommand = "python -P -s -m omnipus_document_probe --format all"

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
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("BLOCKED: native documents component fixture unavailable at %s — required by P8 T-RT-11 / T-PK-2: %v", root, err)
	}
	data, err := os.ReadFile(filepath.Join(realRoot, "manifest.json"))
	require.NoError(t, err)
	manifest, err := component.ParseManifest(data, component.KindDocuments)
	require.NoError(t, err)
	require.Equal(t, "bin/python3", manifest.Executable)
	python := filepath.Join(realRoot, "bin", "python3")
	return documentruntime.PackagedRuntime{Root: realRoot, Bin: filepath.Join(realRoot, "bin"), Python: python, Fingerprint: manifest.FileListSHA256}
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

// Prepare before installing the boot sandbox (Linux confines this process).
// Parent permissions permit the write; the child must be denied by the kernel.
func p8PrepareH1KernelControl(t *testing.T, tool *ExecTool, layout documentruntime.Layout) string {
	t.Helper()
	marker := filepath.Join(layout.Prefix, "h1-kernel-write-control.txt")
	require.NoError(t, os.WriteFile(marker, []byte("parent-write-control"), 0600))
	script := fmt.Sprintf(`from pathlib import Path
try:
    Path(%q).write_text("child-mutated", encoding="utf-8")
except PermissionError:
    print("P8-H1-KERNEL-WRITE-DENIED")
else:
    raise SystemExit("BLOCKED: document prefix was writable; kernel did not confine")
`, marker)
	require.NoError(t, os.WriteFile(filepath.Join(tool.workingDir, "h1_kernel_control.py"), []byte(script), 0600))
	return marker
}

func p8H1ProbeViaAutoExec(t *testing.T, suffix string) {
	t.Helper()
	packaged := p8NativeDocuments(t)
	tool, ctx, human := p8BlindFixture(t, 0)
	// An accidental approval must not turn this into an approved success.
	human.approve = false
	require.False(t, tool.godMode, "T-RT-13 requires the ordinary sandbox path")
	require.Equal(t, ShellModeAuto, tool.shellMode.ResolveShellMode(ctx, "agent-1", "session-1"))
	home := os.Getenv("OMNIPUS_HOME")
	layout, err := documentruntime.ResolveLayout(home, documentruntime.ManifestRevision, "mia")
	require.NoError(t, err)
	layout.Packaged = packaged
	_, err = documentruntime.ProvisionFirstParty(layout)
	require.NoError(t, err)
	tool.SetDocumentRuntime(layout)
	tool.SetDocumentWriters(func() []component.WriteRoot { return nil })
	marker := p8PrepareH1KernelControl(t, tool, layout)
	p8InstallKernel(t, home)

	// Drive this instrument through Execute too: a permissive/fake sandbox
	// must not be mistaken for a successful native-kernel test.
	control := tool.Execute(ctx, map[string]any{"command": "python3 h1_kernel_control.py"})
	require.Empty(t, human.requests, "BLOCKED: kernel instrument unexpectedly requested approval")
	require.False(t, control.IsError, "BLOCKED: real-kernel instrument failed: %s", control.ForLLM)
	require.NotNil(t, control.ExitCode)
	require.Equal(t, 0, *control.ExitCode)
	require.Equal(t, "P8-H1-KERNEL-WRITE-DENIED", strings.TrimSpace(control.ForLLM))
	data, err := os.ReadFile(marker)
	require.NoError(t, err)
	require.Equal(t, "parent-write-control", string(data))
	t.Log("T-RT-13 instrument: real ExecTool child denied a parent-permitted prefix write")

	// The input is what the product actually publishes. On the unfixed
	// candidate the pipe must expose the old protected-manifest operand;
	// using the final literal here would only exercise its old argparse error.
	command := strings.Join(documentruntime.ProbeArgv(layout), " ") + suffix
	result := tool.Execute(ctx, map[string]any{"command": command, "timeout_seconds": float64(60)})
	t.Logf("T-RT-13 command=%q result=%s", command, result.ForLLM)
	require.Empty(t, human.requests, "T-RT-13: published probe variant must not request approval")
	require.False(t, result.IsError, "T-RT-13: no guard/pre-flight refusal or probe error: %s", result.ForLLM)
	require.NotNil(t, result.ExitCode, "a guard refusal is not a completed probe")
	require.Equal(t, 0, *result.ExitCode)
	var report map[string]any
	require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &report))
	require.Equal(t, true, report["ok"], "T-RT-13: successful shell/pipe exit alone is not document readiness")
	require.Empty(t, tool.approvalGrants.AllPathGrants(), "probe must not acquire a filesystem widening")
}

func TestP8DocumentRuntimeKernel(t *testing.T) {
	for _, tc := range []struct{ row, suffix string }{
		{"T-RT-13_published_probe_Auto_ExecTool_no_approval", ""},
		{"T-RT-13_piped_probe_Auto_ExecTool_no_approval", " 2>&1 | head -60"},
	} {
		t.Run(tc.row, func(t *testing.T) {
			p8IsolateKernel(t, tc.row, func() { p8H1ProbeViaAutoExec(t, tc.suffix) })
		})
	}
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
			require.Equal(t, strings.Fields(p8KernelExpectedProbeCommand), argv, "H1/Q28 A exact published probe")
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
