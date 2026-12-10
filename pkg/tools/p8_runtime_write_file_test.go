//go:build darwin || linux

package tools

// P8 §8.3 T-RT-12: this app-level half needs no native component or installed
// kernel policy, so it remains in ordinary Go tests rather than p8native.
import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

func TestP8DocumentRuntimeWriteFile(t *testing.T) {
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
}
