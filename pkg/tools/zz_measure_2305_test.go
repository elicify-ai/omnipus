package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestZZMeasure2305(t *testing.T) {
	for _, name := range []string{"sed-read-outside", "cat-read-outside", "scp-remote-in", "scp-remote-out"} {
		t.Run(name, func(t *testing.T) {
			tool, ctx, requester, workDir := permTestFixture(t, ShellModeAuto, true)
			out, err := filepath.EvalSymlinks(t.TempDir())
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(out, "f"), []byte("a\n"), 0o600))
			cmd := map[string]string{
				"sed-read-outside": "sed s/a/b/ " + filepath.Join(out, "f"),
				"cat-read-outside": "cat " + filepath.Join(out, "f"),
				"scp-remote-in":    "scp user@host.invalid:/remote/file " + filepath.Join(workDir, "dst"),
				"scp-remote-out":   "scp user@host.invalid:/remote/file " + filepath.Join(out, "dst"),
			}[name]
			r := tool.Execute(ctx, map[string]any{"action": "run", "command": cmd, "timeout": 20})
			text := r.ForLLM
			if len(text) > 260 {
				text = text[:260]
			}
			t.Logf("MEASURE %s questions=%d error=%v text=%q", name, requester.callCount(), r.IsError, text)
		})
	}
}
