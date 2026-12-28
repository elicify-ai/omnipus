package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestConfigPUTOnlyChecksImageModelWhenItChanges(t *testing.T) {
	const path = "/api/v1/config"
	t.Run("changed image choice still validated", func(t *testing.T) {
		f := newLaneB2ImageREST(t, nil)
		f.requireRoute(t, path)
		before := f.raw(t)
		body := laneB2ConfigBody(t, map[string]any{"image_creation_model": map[string]any{
			"provider": "never-configured", "model": "fixture-model",
		}})
		e := laneB2ImageError(t, f.request(http.MethodPut, path, body), http.StatusBadRequest)
		require.Equal(t, "provider not configured", e.Error)
		require.NotNil(t, e.Field)
		require.Equal(t, "provider", *e.Field)
		require.Equal(t, before, f.raw(t), "rejection preserves the stored config")
	})

	t.Run("unrelated save works with an older stored document", func(t *testing.T) {
		f := newLaneB2ImageREST(t, nil)
		f.requireRoute(t, path)
		var saved map[string]any
		require.NoError(t, json.Unmarshal(f.raw(t), &saved))
		require.NotEqual(t, "all", gateFixDefaultsOf(t, saved)["steering_mode"], "the requested field will change")
		saved["version"] = 0 // This saved JSON can be merged, but not decoded as a current config.
		_, err := config.DecodeDocument(saved)
		require.ErrorContains(t, err, "unsupported config version: 0", "the image check cannot decode this input")
		before, err := json.Marshal(saved)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(f.api.configPath(), before, 0o600))

		body := laneB2ConfigBody(t, map[string]any{"steering_mode": "all"})
		w := f.request(http.MethodPut, path, body)
		require.Equal(t, http.StatusOK, w.Code, "unchanged image setting must not veto an unrelated save: %s", w.Body.String())
		stored := gateFixDiskDefaults(t, f.api)
		require.Equal(t, "all", stored["steering_mode"], "the requested field was actually saved")
		require.NotContains(t, stored, "image_creation_model", "the unrelated save did not configure a picture model")
	})
}
