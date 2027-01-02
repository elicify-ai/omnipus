package agent

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
)

func TestModelChoice2162Row21_PickedModelBypassesLightRouting(t *testing.T) {
	const lightProvider, lightModel = "scope-light-provider", "scope-light-model"
	p := &choiceExtPeer{}
	f := newChoiceExtFixture(t, p)
	f.stopLoop()
	f.cfg.Providers = append(f.cfg.Providers, &config.ModelConfig{
		Provider: lightProvider, Protocol: "openai-compatible", Custom: true, APIBase: p.serve(t, lightProvider), Model: lightModel, Models: []string{lightModel},
	})
	f.cfg.Agents.Defaults.Routing = &config.RoutingConfig{Enabled: true, LightModel: lightModel, Threshold: 0.99}
	f.open(t)
	f.turn(t, choiceChat(f.chatSession(t), "hello-a", "", ""))
	f.turn(t, choiceChat(f.chatSession(t), "hello-b", choiceP2, choiceX))
	p.assertCalls(t, "hello-a", choiceExtExpected(lightProvider, lightModel, choiceExtLimit))
	p.assertCalls(t, "hello-b", choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
}
