package gateway

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// #2310 T-07, B1 §8: the persisted pair, not the legacy slug, produces the
// image-model dependent. A model id that looks like it names the other
// provider makes this sensitive to incorrectly inferring a provider by slug.
func TestLaneB12310ProviderDependentsNamesOnlyTheChosenProvider(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	const fixture = `{
	  "version": 1,
	  "providers": [
	    {"provider":"openrouter","model":"image-test","api_key_ref":"B1_IMAGE_TEST_KEY"},
	    {"provider":"anthropic","model":"same-slug","api_key_ref":"B1_OTHER_TEST_KEY"}
	  ],
	  "agents":{"defaults":{"image_creation_model":{"provider":"openrouter","model":"same-slug"}}}
	}`
	if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatalf("load selected image model: %v", err)
	}
	const id = "agents.defaults.image_creation_model"
	want := []gen.ProviderDependent{{Id: id, Name: "Image model", Role: gen.ProviderDependentRoleImage}}
	selected := computeProviderDependents(cfg, "openrouter")
	images := make([]gen.ProviderDependent, 0, 1)
	for _, dep := range selected {
		if dep.Role == gen.ProviderDependentRoleImage || dep.Id == id || dep.Name == "Image model" {
			images = append(images, dep)
		}
	}
	if !reflect.DeepEqual(images, want) {
		t.Errorf("chosen provider image-model dependents = %+v, want %+v (full list: %+v)", images, want, selected)
	}
	for _, dep := range computeProviderDependents(cfg, "anthropic") {
		if dep.Role == gen.ProviderDependentRoleImage || dep.Id == id || dep.Name == "Image model" {
			t.Errorf("other provider lists an image-model dependent: %+v; want none", dep)
		}
	}
}
