package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadConfigAcceptsRetiredControlIdleRelease(t *testing.T) {
	for _, tc := range []struct {
		name string
		idle int
	}{
		{"release disabled", 0},
		{"release configured", 120},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			oldFile := fmt.Sprintf(`{"version":1,"tools":{"browser":{"take_control_enabled":false,"control_idle_release":%d}}}`, tc.idle)
			require.NoError(t, os.WriteFile(path, []byte(oldFile), 0o600))

			cfg, err := LoadConfig(path)
			require.NoError(t, err, "an old settings file with control_idle_release must still load")
			require.Equal(t, 1, cfg.Version, "load the existing settings file rather than replacing it with defaults")
			require.False(t, cfg.Tools.Browser.TakeControlEnabled, "the neighboring watch-only setting must survive load")
		})
	}
}
