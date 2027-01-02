package agent

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// Row 1 follow-up: a provider can be configured without any configured model
// to select. Settings omits both model fields; the catalog supplies Ollama's
// protocol. Cover both an empty stored model and the generic Settings PUT's
// literal "default" placeholder (neither offers an actual model).
func TestLocalModelsInChat_BuiltinAcceptsPickWithoutConfiguredModels(t *testing.T) {
	for _, tc := range []struct{ name, stored string }{
		{name: "no_model_or_models"},
		{name: "settings_placeholder_without_models", stored: "default"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &localChatPeer{}
			row := &config.ModelConfig{Provider: "ollama", APIBase: p.serve(t, false) + "/v1", Model: tc.stored}
			f, _ := newLocalChatFixture(t, p, row)
			localChatAccept(t, f, p, row, localChatB)
		})
	}
}
