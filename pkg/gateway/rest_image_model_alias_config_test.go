package gateway

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// #2310 T-05: an unrelated section leaves the pair alone. Replacing
// agents.defaults can remove it, and changed pairs are validated by effect.
func TestConfigPUTImageModelAliasOmitAndClear(t *testing.T) {
	const path = "/api/v1/config"
	const provider, model = "openrouter", "typed/configured-image"
	pair := &config.ImageCreationModel{Provider: provider, Model: model}
	seedAudit := []string{"", "", provider, model}
	seed := func(t *testing.T) *laneB2ImageRESTFixture {
		t.Helper()
		f := newLaneB2ImageREST(t, []*config.ModelConfig{laneB2ImageProvider(provider, "fixture-chat", laneB2OpenRouterRef)}, laneB2OpenRouterRef)
		f.requireRoute(t, path)
		laneB2ImageExpectModel(t, f.request(http.MethodPut, laneB2ImageModelPath, laneB2ImagePutBody(t, provider, model)), provider, model, "ready", "")
		require.Equal(t, pair, decodeImageSettingsDisk(t, f).Agents.Defaults.ImageCreationModel)
		f.expectAudit(t, seedAudit)
		return f
	}

	t.Run("full writable document preserves the pair", func(t *testing.T) {
		f := seed(t)
		before := decodeImageSettingsDisk(t, f)
		view := f.request(http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, view.Code, view.Body.String())
		var doc map[string]any
		require.NoError(t, json.Unmarshal(view.Body.Bytes(), &doc))
		defaults := gateFixDefaultsOf(t, doc)
		require.Equal(t, map[string]any{"provider": provider, "model": model}, defaults["image_creation_model"], "the full-document control starts with the real pair")
		// Round-trip the writable Settings view, not credential/security
		// sections, the roster, or the Performance-only defaults.
		gateway, ok := doc["gateway"].(map[string]any)
		require.True(t, ok)
		delete(defaults, "max_tool_iterations")
		delete(defaults, "max_tool_iterations_env_imported")
		const port = 8083
		require.NotEqual(t, port, before.Gateway.Port)
		full, err := json.Marshal(map[string]any{
			"gateway": map[string]any{"host": gateway["host"], "port": port},
			"agents":  map[string]any{"defaults": defaults},
		})
		require.NoError(t, err)
		w := f.request(http.MethodPut, path, string(full))
		require.Equal(t, http.StatusOK, w.Code, "full writable settings: %s", w.Body.String())
		saved := decodeImageSettingsDisk(t, f)
		require.Equal(t, port, saved.Gateway.Port)
		require.Equal(t, pair, saved.Agents.Defaults.ImageCreationModel)
		f.expectAudit(t, seedAudit)
	})

	t.Run("saving outside agent defaults preserves the pair", func(t *testing.T) {
		f := seed(t)
		const port = 8083
		before := decodeImageSettingsDisk(t, f)
		require.NotEqual(t, port, before.Gateway.Port)
		w := f.request(http.MethodPut, path, `{"gateway":{"port":8083}}`)
		require.Equal(t, http.StatusOK, w.Code, "unrelated gateway save: %s", w.Body.String())
		saved := decodeImageSettingsDisk(t, f)
		require.Equal(t, port, saved.Gateway.Port, "the unrelated change really persisted")
		require.Equal(t, pair, saved.Agents.Defaults.ImageCreationModel)
		f.expectAudit(t, seedAudit)
	})

	assertRemoval := func(t *testing.T, f *laneB2ImageRESTFixture) {
		t.Helper()
		require.Nil(t, decodeImageSettingsDisk(t, f).Agents.Defaults.ImageCreationModel)
		readback := laneB2ImageError(t, f.request(http.MethodGet, laneB2ImageModelPath, ""), http.StatusNotFound)
		require.Equal(t, "no image model", readback.Error)
		f.expectAudit(t, seedAudit, []string{provider, model, "", ""})
	}

	t.Run("replacing agent defaults without the pair removes it", func(t *testing.T) {
		f := seed(t)
		const temperature = 0.125
		before := decodeImageSettingsDisk(t, f)
		require.NotEqual(t, new(temperature), before.Agents.Defaults.Temperature)
		w := f.request(http.MethodPut, path, laneB2ConfigBody(t, map[string]any{"temperature": temperature}))
		require.Equal(t, http.StatusOK, w.Code, "defaults replacement: %s", w.Body.String())
		saved := decodeImageSettingsDisk(t, f)
		require.Equal(t, new(temperature), saved.Agents.Defaults.Temperature)
		f.expectDisk(t, "", "")
		assertRemoval(t, f)
	})

	t.Run("explicit null clears the pair", func(t *testing.T) {
		f := seed(t)
		w := f.request(http.MethodPut, path, laneB2ConfigBody(t, map[string]any{"image_creation_model": nil}))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assertRemoval(t, f)
	})

	t.Run("changed alias is validated even beside the canonical spelling", func(t *testing.T) {
		f := seed(t)
		before := f.raw(t)
		const invalid = "never-configured"
		alias := map[string]any{"provider": invalid, "model": "fixture-image"}
		for _, tc := range []struct {
			label    string
			defaults map[string]any
		}{
			{"mixed case alone", map[string]any{"Image_Creation_Model": alias}},
			// Case-equivalent members bind to the same struct. The second
			// spelling supplies only model, so it cannot hide the changed provider.
			{"both spellings", map[string]any{"Image_Creation_Model": alias, "image_creation_model": map[string]any{"model": model}}},
		} {
			var candidate map[string]any
			require.NoError(t, json.Unmarshal(before, &candidate))
			agents, ok := candidate["agents"].(map[string]any)
			require.True(t, ok)
			agents["defaults"] = tc.defaults
			decoded, err := config.DecodeDocument(candidate)
			require.NoError(t, err, "%s fixture must decode as a config", tc.label)
			require.NotNil(t, decoded.Agents.Defaults.ImageCreationModel)
			require.Equal(t, invalid, decoded.Agents.Defaults.ImageCreationModel.Provider, "%s changes the decoded provider", tc.label)

			w := f.request(http.MethodPut, path, laneB2ConfigBody(t, tc.defaults))
			e := laneB2ImageError(t, w, http.StatusBadRequest)
			require.Equal(t, "provider not configured", e.Error, tc.label)
			require.Equal(t, new("provider"), e.Field, tc.label)
			require.Equal(t, before, f.raw(t), "%s cannot change the saved document", tc.label)
			require.Equal(t, pair, decodeImageSettingsDisk(t, f).Agents.Defaults.ImageCreationModel)
			f.expectAudit(t, seedAudit)
		}
	})
}

func decodeImageSettingsDisk(t *testing.T, f *laneB2ImageRESTFixture) *config.Config {
	t.Helper()
	decoded, err := config.DecodeConfigView(f.api.configPath(), f.raw(t))
	require.NoError(t, err, "durable config must decode")
	return decoded
}
