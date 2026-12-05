package gateway

// HC: /workspace/wt/a-1094-worker22-red/pkg/omnpkg/host.go.
// B4: /workspace/logs/1094/spec-b4-connectors.md.
// CA: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md.
// Live request construction matches rest_packages_loop.go:84 at 694f73e99.
// CA 103:375-377 and 110:413-418: one real Host, api non-nil here, no boot substitute.

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type b6LiveHostFixture struct {
	api  *restAPI
	host omnpkg.Host
	key  []byte
}

func newB6LiveHostFixture(t *testing.T) *b6LiveHostFixture {
	t.Helper()
	api := newTestRestAPIWithHome(t)
	cfg := api.agentLoop.GetConfig()
	cfg.Version = config.CurrentVersion
	cfg.Gateway.LogLevel = "warn"
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)                                        // HC:30-34: real live and durable config fixture.
	require.NoError(t, os.WriteFile(api.configPath(), raw, 0o600)) // HC:30-34: seed the one writer's actual file.
	key := bytes.Repeat([]byte{0x23}, 32)                          // Synthetic fixture key; never an operator key.
	api.credStore = credentials.NewStore(filepath.Join(api.homePath, "credentials.json"))
	require.NoError(t, api.credStore.UnlockWithKey(key))                                     // HC:37-41 / CA 103:377: real open store.
	require.NoError(t, api.credStore.Set("host_fixture_control", "synthetic-control-value")) // HC:37-41: nonempty readable control store.
	t.Cleanup(api.credStore.Close)
	return &b6LiveHostFixture{api: api, host: &packageHost{a: api, actor: "alice"}, key: key}
}

func b6LiveDiskConfig(t *testing.T, f *b6LiveHostFixture) *config.Config {
	t.Helper()
	raw, err := os.ReadFile(f.api.configPath())
	require.NoError(t, err) // HC:30-34: read back the real persisted writer result.
	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg)) // HC:30-34: invalid persisted JSON is not success.
	return &cfg
}

// Oracle HC:30-34,79-89; B4:178,263,265; CA 103:376,110:413.
// Config writer + UpdateConfig are one group: exercise the Host's real writer path, not a copied implementation.
func TestB6HostUpdateConfig(t *testing.T) {
	t.Run("writer_applies_fn_under_configMu", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		beforePort := f.api.agentLoop.GetConfig().Gateway.Port
		called, locked := false, false
		wr, err := f.host.UpdateConfig(func(cfg *config.Config) error {
			called = true
			if f.api.configMu.TryLock() {
				f.api.configMu.Unlock()
			} else {
				locked = true
			}
			cfg.Gateway.LogLevel = "debug"
			return nil
		})
		assert.NoError(t, err)                                                 // HC:30-34: successful mutation, not not_built.
		assert.True(t, called)                                                 // HC:30-34: the supplied mutation must actually execute.
		assert.True(t, locked)                                                 // HC:31: mutation occurs under the real configMu, not a fake lock.
		assert.Equal(t, omnpkg.PersistenceDone, wr.Persistence)                // HC:32-33: known successful save.
		assert.Equal(t, "debug", b6LiveDiskConfig(t, f).Gateway.LogLevel)      // HC:30-34: exact persisted mutation.
		assert.Equal(t, "debug", f.api.agentLoop.GetConfig().Gateway.LogLevel) // HC:30-34: live config follows successful writer refresh.
		assert.Equal(t, beforePort, b6LiveDiskConfig(t, f).Gateway.Port)       // HC:30: apply fn, not unrelated field changes.
	})
	t.Run("refused_fn_leaves_config_unchanged", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		beforeDisk := b6Read(t, f.api.configPath())
		beforeLive, err := json.Marshal(f.api.agentLoop.GetConfig())
		require.NoError(t, err) // HC:30-34 / B4:178: capture unchanged-state control before refusal.
		refused := errors.New("synthetic mutation refusal")
		wr, err := f.host.UpdateConfig(func(cfg *config.Config) error {
			cfg.Gateway.LogLevel = "debug"
			return refused
		})
		assert.ErrorIs(t, err, refused)                            // B4:178 / HC:30-34: closure refusal is surfaced, not swallowed or replaced by not_built.
		assert.Equal(t, omnpkg.PersistenceNone, wr.Persistence)    // HC:33 / B4:178: refusal writes nothing.
		assert.Equal(t, beforeDisk, b6Read(t, f.api.configPath())) // B4:178: exact file bytes unchanged.
		afterLive, marshalErr := json.Marshal(f.api.agentLoop.GetConfig())
		require.NoError(t, marshalErr)                          // HC:30-34 / B4:178: inspect the actual live state.
		assert.JSONEq(t, string(beforeLive), string(afterLive)) // B4:178: mutation returning an error must not leak into live config.
	})
	t.Run("saved_but_refresh_failed_reports_done", func(t *testing.T) {
		f := newB6LiveHostFixture(t)
		f.api.credStore.Close() // Real refresh fault: closed nonempty store; no mocked Host/writer.
		wr, err := f.host.UpdateConfig(func(cfg *config.Config) error {
			cfg.Gateway.LogLevel = "debug"
			return nil
		})
		assert.Error(t, err)                                              // HC:32 / B4:265: refresh failure is surfaced; exact wrapping is unspecified.
		assert.Equal(t, omnpkg.PersistenceDone, wr.Persistence)           // HC:32 / B4:265: refresh error does not erase durable-write evidence.
		assert.Equal(t, "debug", b6LiveDiskConfig(t, f).Gateway.LogLevel) // HC:32: independently confirm the save, not just error/no-error.
	})
}
