package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

const laneB1ImageKey = "image_creation_model"

func laneB1LoadFixture(t *testing.T, defaults string) (string, *Config) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	text := `{"version":1,"gateway":{"port":17310},"agents":{"defaults":{` + defaults + `}}}`
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig of %s: %v", defaults, err)
	}
	return path, cfg
}

func laneB1Object(t *testing.T, value any) map[string]any {
	t.Helper()
	bytes, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]any
	if err := json.Unmarshal(bytes, &object); err != nil {
		t.Fatal(err)
	}
	return object
}

// FR-04, B1 §1. The input is a real config file, and the typed defaults from
// the load pass through the real config writer on an unrelated port change.
func TestLaneB12310ImageCreationModelLoadSaveCloneRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name, defaults string
		want           *ImageCreationModel
		zero           bool
	}{
		{"absent", ``, nil, true},
		{"null", `"image_creation_model":null`, nil, true},
		{"both fields", `"image_creation_model":{"provider":"openrouter","model":"chosen-picture-model"}`, &ImageCreationModel{Provider: "openrouter", Model: "chosen-picture-model"}, false},
		{"empty object", `"image_creation_model":{}`, &ImageCreationModel{}, true},
		{"provider only", `"image_creation_model":{"provider":"openrouter"}`, &ImageCreationModel{Provider: "openrouter"}, true},
		{"model only", `"image_creation_model":{"model":"chosen-picture-model"}`, &ImageCreationModel{Model: "chosen-picture-model"}, true},
		{"spaces are blank but retained", `"image_creation_model":{"provider":"  ","model":"chosen-picture-model"}`, &ImageCreationModel{Provider: "  ", Model: "chosen-picture-model"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, cfg := laneB1LoadFixture(t, tc.defaults)
			laneB1Pair(t, "load", cfg, tc.want, tc.zero)
			cloned, err := cfg.Clone()
			if err != nil {
				t.Fatalf("Config.Clone: %v", err)
			}
			laneB1Pair(t, "clone", cloned, tc.want, tc.zero)
			if tc.want != nil {
				cloned.Agents.Defaults.ImageCreationModel.Model = "different-clone-model"
				laneB1Pair(t, "original after mutating clone", cfg, tc.want, tc.zero)
			}
			laneB1WriteAndReload(t, path, cfg, tc.want, tc.zero)
		})
	}
}

func laneB1Pair(t *testing.T, moment string, cfg *Config, want *ImageCreationModel, zero bool) {
	t.Helper()
	got := cfg.Agents.Defaults.ImageCreationModel
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: image pair = %+v, want %+v", moment, got, want)
	}
	if got.IsZero() != zero {
		t.Errorf("%s: IsZero() = %t, want %t for %+v", moment, !zero, zero, got)
	}
}

func laneB1WriteAndReload(t *testing.T, path string, cfg *Config, want *ImageCreationModel, zero bool) {
	t.Helper()
	const newPort = 17311
	// Convert the loader's typed defaults, rather than copying the original
	// raw JSON: this catches a lost pair and a null erroneously written out.
	defaults := laneB1Object(t, cfg.Agents.Defaults)
	write, err := UpdateConfigFile(path, func(doc map[string]any) error {
		doc["agents"].(map[string]any)["defaults"] = defaults
		doc["gateway"].(map[string]any)["port"] = newPort
		return nil
	})
	if err != nil || !write.Committed {
		t.Fatalf("save unrelated port change: committed=%v, error=%v", write.Committed, err)
	}
	var wire struct {
		Agents struct {
			Defaults map[string]json.RawMessage `json:"defaults"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(write.Bytes, &wire); err != nil {
		t.Fatalf("read actual saved JSON: %v", err)
	}
	raw, present := wire.Agents.Defaults[laneB1ImageKey]
	if want == nil {
		if present {
			t.Errorf("nil saved pair was written as %s, want omitted key", raw)
		}
	} else {
		var pair map[string]any
		if err := json.Unmarshal(raw, &pair); err != nil || !present || !reflect.DeepEqual(pair, map[string]any{"provider": want.Provider, "model": want.Model}) {
			t.Errorf("saved pair = %s (%v), want a pair with exact provider and model %+v", raw, err, want)
		}
	}
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("reload after unrelated save: %v", err)
	}
	if loaded.Gateway.Port != newPort {
		t.Errorf("saved port = %d, want %d", loaded.Gateway.Port, newPort)
	}
	laneB1Pair(t, "reload", loaded, want, zero)
}

// FR-06/S-31 as narrowed for B1: old fields continue to exist, but do not
// choose or override the new setting. Compare all other serialized settings.
func TestLaneB12310LegacyImageValuesDoNotChooseOrReplaceTheNewPair(t *testing.T) {
	const oldEnv = "OMNIPUS_AGENTS_DEFAULTS_IMAGE_MODEL"
	for _, next := range []struct {
		name, pair string
		want       *ImageCreationModel
	}{
		{"no new pair", ``, nil},
		{"explicit new pair", `,"image_creation_model":{"provider":"openrouter","model":"new-picture-model"}`, &ImageCreationModel{Provider: "openrouter", Model: "new-picture-model"}},
	} {
		t.Run(next.name, func(t *testing.T) {
			const unchanged = `"max_tokens":3371`
			t.Setenv(oldEnv, "")
			_, control := laneB1LoadFixture(t, unchanged+next.pair)
			laneB1Pair(t, "no legacy inputs", control, next.want, next.want == nil)
			for _, legacy := range []struct{ name, fields, env string }{
				{"legacy text", `,"image_model":"legacy-image-text"`, ""},
				{"legacy list", `,"image_model_fallbacks":["legacy-fallback-one","legacy-fallback-two"]`, ""},
				{"legacy environment only", "", "old-environment-image"},
				{"old file and environment", `,"image_model":"legacy-image-text","image_model_fallbacks":["legacy-fallback-one","legacy-fallback-two"]`, "old-environment-image"},
			} {
				t.Run(legacy.name, func(t *testing.T) {
					t.Setenv(oldEnv, legacy.env)
					_, got := laneB1LoadFixture(t, unchanged+next.pair+legacy.fields)
					laneB1Pair(t, "legacy inputs", got, next.want, next.want == nil)
					if got.Agents.Defaults.MaxTokens != 3371 || got.Gateway.Port != 17310 {
						t.Errorf("unrelated sentinels = (%d, %d), want (3371, 17310)", got.Agents.Defaults.MaxTokens, got.Gateway.Port)
					}
					if !reflect.DeepEqual(laneB1WithoutOldImage(t, got), laneB1WithoutOldImage(t, control)) {
						t.Error("legacy inputs changed some serialized setting other than the two old fields")
					}
				})
			}
		})
	}
}

func laneB1WithoutOldImage(t *testing.T, cfg *Config) map[string]any {
	t.Helper()
	doc := laneB1Object(t, cfg)
	defaults := doc["agents"].(map[string]any)["defaults"].(map[string]any)
	delete(defaults, "image_model")
	delete(defaults, "image_model_fallbacks")
	return doc
}

// B1 §8: characterize the explicit existing gateway seed predicate with
// fixed outcomes; do not make a second copy of its boolean expression.
func TestLaneB12310IsSeedTemplateRowMatchesGatewayContract(t *testing.T) {
	stamp := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		row  *ModelConfig
		want bool
	}{
		{"nil", nil, true},
		{"blank provider wins over configured markers", &ModelConfig{Provider: " \t", APIKeyRef: "B1_REF", APIBase: "https://fixture.invalid", AuthMethod: AuthMethodAPIKey, UpdatedAt: &stamp, Models: []string{"explicit"}}, true},
		{"untouched empty row", &ModelConfig{Provider: "openrouter"}, true},
		{"seed label model and protocol alone", &ModelConfig{Provider: "openrouter", Name: "OpenRouter", Model: "auto", Protocol: "openai", Models: []string{}}, true},
		{"key reference", &ModelConfig{Provider: "openrouter", APIKeyRef: "B1_REF"}, false},
		{"address", &ModelConfig{Provider: "openrouter", APIBase: "https://fixture.invalid"}, false},
		{"auth method", &ModelConfig{Provider: "openrouter", AuthMethod: AuthMethodAPIKey}, false},
		{"updated", &ModelConfig{Provider: "openrouter", UpdatedAt: &stamp}, false},
		{"explicit models", &ModelConfig{Provider: "openrouter", Models: []string{"image-fixture"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.row.IsSeedTemplateRow(); got != tc.want {
				t.Errorf("IsSeedTemplateRow() = %t, want %t", got, tc.want)
			}
		})
	}
}
