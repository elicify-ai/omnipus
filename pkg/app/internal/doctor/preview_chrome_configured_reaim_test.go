//go:build darwin || linux

package doctor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// Successor of TestDoctor_ChromePicturesLine_SilentWhenAvailableWithoutLaunching.
// R2.10/S7: doctor is offline/read-only, warns only when Chrome is missing.
// docs/documents.md names tools.browser.exec_path as a supported source. This
// fixture is deliberately NOT under the managed Chrome layout and contains no
// GOARCH branch, so it remains resolvable on linux/arm64 as well as amd64.
func TestDoctor_ChromePicturesLine_ConfiguredExecPathSilentWithoutLaunching(t *testing.T) {
	home, programs := t.TempDir(), t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	marker := filepath.Join(programs, "chrome-was-launched.marker")
	bin := filepath.Join(programs, "configured-chrome")
	// The executable writes a marker if accidentally probed/launched. Its
	// availability must be classified by stat, not by executing it.
	script := []byte("#!/bin/sh\nprintf launched > '" + strings.ReplaceAll(marker, "'", "'\\''") + "'\nexit 0\n")
	require.NoError(t, os.WriteFile(bin, script, 0o755))

	cfg := &config.Config{}
	cfg.Tools.Browser.ExecPath = filepath.Join(programs, "missing-configured-chrome")
	warnings := checkConfig(cfg)
	var missing []warning
	for _, w := range warnings {
		if w.code == "WARN-PREVIEW-004" {
			missing = append(missing, w)
		}
	}
	require.Len(t, missing, 1, "instrument: a missing configured path must produce the Chrome warning even if another Chrome is installed")
	require.Contains(t, missing[0].message, cfg.Tools.Browser.ExecPath,
		"the negative control must classify the explicitly configured executable")

	cfg.Tools.Browser.ExecPath = bin
	before, err := json.Marshal(cfg)
	require.NoError(t, err)
	warnings = checkConfig(cfg)
	for _, w := range warnings {
		require.NotEqual(t, "WARN-PREVIEW-004", w.code,
			"R2.10: a present configured Chrome produces no warning, independent of managed-build architecture: %s", w.message)
	}
	after, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.Equal(t, before, after, "offline doctor must not rewrite browser configuration")
	unchanged, err := os.ReadFile(bin)
	require.NoError(t, err)
	require.Equal(t, script, unchanged, "offline doctor must not modify the configured executable")
	_, err = os.Stat(marker)
	require.ErrorIs(t, err, os.ErrNotExist, "R2.10: doctor must never probe or launch Chrome")
}
