package gateway

// Oracle: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md::115
// addendum (14:15Z): the boot config writer updates rc.cfg AND config.json in
// the same step, so seedAndPersistAgentRoster(rc.cfg, home, path) cannot restore
// stale pre-recovery config. The MCP entries below are synthetic fixed inputs,
// not observed implementation output. No manager or network call is needed.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The production name agreed for this seam is newBootPackageHost(packageHostDeps).
// Do not substitute a request Host, fake writer, or a disk-reloaded cfg here:
// the same real boot rc.cfg must be passed to the later roster save.
func b6BootConfigHostForRoster(t *testing.T, rc *runContextWithOptions) omnpkg.Host {
	t.Helper()
	return newBootPackageHost(packageHostDeps{
		home: rc.homePath, configPath: rc.configPath,
		config:       func() *config.Config { return rc.cfg },
		configWriter: bootConfigWriter(rc.configPath, rc.cfg),
		creds:        rc.credStore, api: nil,
	})
}

func b6BootRosterDiskConfig(t *testing.T, path string) *config.Config {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "CA115: independently read the actual boot config.json")
	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg), "CA115: saved boot config must remain valid JSON")
	return &cfg
}

func TestB6BootConfigRecoveryEditSurvivesRosterSave(t *testing.T) {
	t.Log("oracle: CA ruling 115 addendum (14:15Z): boot writer updates the same rc.cfg and config.json; recovery edit survives subsequent roster save")
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	cfg := config.DefaultConfig()
	removed := config.MCPServerConfig{Enabled: true, Type: "http", URL: "https://rolled-back.invalid/mcp"}
	kept := config.MCPServerConfig{Enabled: false, Type: "http", URL: "https://retained.invalid/mcp"}
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"boot-rolled-back": removed,
		"boot-retained":    kept,
	}
	rc := &runContextWithOptions{homePath: home, configPath: filepath.Join(home, "config.json"), cfg: cfg}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err, "CA115 fixture: serialize fixed initial boot config")
	require.NoError(t, os.WriteFile(rc.configPath, raw, 0o600), "CA115 fixture: seed the real file")
	require.Equal(t, cfg.Tools.MCP.Servers, b6BootRosterDiskConfig(t, rc.configPath).Tools.MCP.Servers,
		"CA115 fixture: both entries genuinely exist on disk before recovery")

	h := b6BootConfigHostForRoster(t, rc)
	require.Same(t, cfg, h.RunningConfig(), "CA115: Host uses the boot config object, not a stale or reloaded copy")
	wr, err := h.UpdateConfig(func(current *config.Config) error {
		delete(current.Tools.MCP.Servers, "boot-rolled-back")
		return nil
	})
	require.NoError(t, err, "CA115: the real boot writer accepts the recovery edit")
	assert.Equal(t, omnpkg.PersistenceDone, wr.Persistence, "CA115 / Host.UpdateConfig: recovery edit is durably saved")
	want := map[string]config.MCPServerConfig{"boot-retained": kept}
	assert.Same(t, cfg, rc.cfg, "CA115: recovery updates the same rc.cfg later handed to roster save")
	assert.Equal(t, want, rc.cfg.Tools.MCP.Servers, "CA115: in-memory edit is visible before roster save")
	assert.Equal(t, want, b6BootRosterDiskConfig(t, rc.configPath).Tools.MCP.Servers,
		"CA115: disk edit is visible in the same step; unrelated connector remains exact")

	require.NoError(t, seedAndPersistAgentRoster(rc.cfg, rc.homePath, rc.configPath),
		"CA115: invoke the real next boot step using rc.cfg, never reload disk to conceal stale memory")
	assert.Equal(t, want, rc.cfg.Tools.MCP.Servers, "CA115: roster seeding does not restore the rolled-back connector in memory")
	assert.Equal(t, want, b6BootRosterDiskConfig(t, rc.configPath).Tools.MCP.Servers,
		"CA115: recovery edit survives roster persistence on disk, with exact unrelated connector retained")
}
