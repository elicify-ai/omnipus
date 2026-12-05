package gateway

// F55 (main decision, option A) — the pending-restart answer carries the real
// empty value for the omitempty restart_required keys, never null.
//
// Oracle: the lead's F55 decision (steer-2, 3 Dec 2026) and
// /workspace/logs/epic-1519/settings-visual/be-keylist.txt: the server is the
// source of truth. When a restart-gated key sits at its empty default at boot
// (false / [] / "") the boot snapshot omits it — but the value in force is
// still false, [] or "", and the pending-restart answer must say so. Null
// stays unknown only for genuinely missing values (apply_failed).
//
// Red on backup/settings-fixes-backend f17a1d48f: today the answer carries
// null for these keys, which the Settings restart banner would have to print
// as "unknown" for a value the server actually knows.

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandlePendingRestart_EmptyValuesAreRealValuesNotRed(t *testing.T) {
	t.Run("enable_proxy omitted at boot reads false against a saved true", func(t *testing.T) {
		// Boot ran with tools.exec.enable_proxy at its empty default (the key
		// is omitted from the applied snapshot); the admin then turned it on.
		applied := map[string]any{
			"gateway": map[string]any{"host": "127.0.0.1", "port": float64(5000)},
			"tools":   map[string]any{"exec": map[string]any{"timeout_seconds": float64(30)}},
		}
		persisted := map[string]any{
			"gateway": map[string]any{"host": "127.0.0.1", "port": float64(5000)},
			"tools":   map[string]any{"exec": map[string]any{"timeout_seconds": float64(30), "enable_proxy": true}},
		}
		api := newPendingRestartAPI(t, applied, persisted)

		w := callPendingRestart(t, api)
		require.Equal(t, http.StatusOK, w.Code)
		diffs := decodeDiffs(t, w.Body.Bytes())

		var entry *pendingRestartEntry
		for i := range diffs {
			if diffs[i].Key == "tools.exec.enable_proxy" {
				entry = &diffs[i]
				break
			}
		}
		require.NotNil(t, entry, "enable_proxy must surface as a waiting change; got %+v", diffs)
		require.Equal(t, false, entry.AppliedValue,
			"F55 decision A: the running value is false (the real empty default), never null — the banner prints Off, not unknown")
		require.Equal(t, true, entry.PersistedValue,
			"F55 decision A: the saved value is true — the banner prints On")
	})

	t.Run("allowed_paths omitted at boot reads as an empty list against a saved folder", func(t *testing.T) {
		applied := map[string]any{
			"gateway": map[string]any{"host": "127.0.0.1", "port": float64(5000)},
			"sandbox": map[string]any{"mode": "enforce"},
		}
		persisted := map[string]any{
			"gateway": map[string]any{"host": "127.0.0.1", "port": float64(5000)},
			"sandbox": map[string]any{"mode": "enforce", "allowed_paths": []any{"/srv/data"}},
		}
		api := newPendingRestartAPI(t, applied, persisted)

		w := callPendingRestart(t, api)
		require.Equal(t, http.StatusOK, w.Code)
		diffs := decodeDiffs(t, w.Body.Bytes())

		var entry *pendingRestartEntry
		for i := range diffs {
			if diffs[i].Key == "sandbox.allowed_paths" {
				entry = &diffs[i]
				break
			}
		}
		require.NotNil(t, entry, "allowed_paths must surface as a waiting change; got %+v", diffs)
		require.Equal(t, []any{}, entry.AppliedValue,
			"F55 decision A: the running value is an empty list (the banner prints none), never null")
		require.Equal(t, []any{"/srv/data"}, entry.PersistedValue,
			"F55 decision A: the saved list names its folder in words")
	})

	t.Run("a cleared public_url reads as an empty string, not null", func(t *testing.T) {
		// The public URL was set at boot and the admin cleared it: the saved
		// value is the empty string, and the banner prints "not set" — only a
		// value the gateway does not know reads unknown.
		applied := map[string]any{
			"gateway": map[string]any{"host": "127.0.0.1", "port": float64(5000), "public_url": "https://gw.example.com"},
		}
		persisted := map[string]any{
			"gateway": map[string]any{"host": "127.0.0.1", "port": float64(5000), "public_url": ""},
		}
		api := newPendingRestartAPI(t, applied, persisted)

		w := callPendingRestart(t, api)
		require.Equal(t, http.StatusOK, w.Code)
		diffs := decodeDiffs(t, w.Body.Bytes())

		var entry *pendingRestartEntry
		for i := range diffs {
			if diffs[i].Key == "gateway.public_url" {
				entry = &diffs[i]
				break
			}
		}
		require.NotNil(t, entry, "public_url must surface as a waiting change; got %+v", diffs)
		require.Equal(t, "https://gw.example.com", entry.AppliedValue,
			"F55 decision A: the running URL renders verbatim")
		require.Equal(t, "", entry.PersistedValue,
			"F55 decision A: a cleared text saves the empty string (the banner prints \"not set\"), never null")
	})

	t.Run("a set-then-revert pair still clears the banner", func(t *testing.T) {
		// Belt for the new path: reverting enable_proxy back to its empty
		// default must produce NO waiting change (the saved false equals the
		// running false), not a phantom "true → null" entry.
		applied := map[string]any{
			"gateway": map[string]any{"host": "127.0.0.1", "port": float64(5000)},
			"tools":   map[string]any{"exec": map[string]any{"timeout_seconds": float64(30)}},
		}
		persisted := map[string]any{
			"gateway": map[string]any{"host": "127.0.0.1", "port": float64(5000)},
			"tools":   map[string]any{"exec": map[string]any{"timeout_seconds": float64(30), "enable_proxy": false}},
		}
		api := newPendingRestartAPI(t, applied, persisted)

		w := callPendingRestart(t, api)
		require.Equal(t, http.StatusOK, w.Code)
		diffs := decodeDiffs(t, w.Body.Bytes())
		for _, d := range diffs {
			assert.NotEqual(t, "tools.exec.enable_proxy", d.Key,
				"enable_proxy reverted to its empty default must not wait for a restart; got %+v", diffs)
		}
	})
}
