package agent

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

func TestUnresolvableBareModelAnswersWithAgentModelAndRecordsNotice(t *testing.T) {
	const notice = "The model you picked isn't available. Any reply here came from the agent's own model. Check the model in Settings."
	cases := []struct {
		name      string
		providers int
	}{
		{name: "two providers offer the named model", providers: 2},
		{name: "the only provider no longer offers the named model", providers: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newChoiceFixture(t, nil)
			require.NoError(t, f.al.MutateConfig(func(cfg *config.Config) error {
				switch tc.providers {
				case 2:
					cfg.Providers[1].Models = append(cfg.Providers[1].Models, choiceX)
				case 1:
					cfg.Providers = cfg.Providers[:1]
					cfg.Providers[0].Models = []string{choiceDefault}
				}
				return nil
			}), "set which providers offer the requested model, leaving the agent's own pair unchanged")
			sid := f.chatSession(t)
			const prompt = "bare-model-request"
			f.turn(t, choiceChat(sid, prompt, "", choiceX))
			f.peer.requireRequests(t, map[string][]choiceRequest{prompt: {{choiceP1, choiceDefault}}})

			entries, err := f.store.ReadTranscript(sid)
			require.NoError(t, err)
			var answerModels, notices []string
			for _, entry := range entries {
				if entry.Role == "assistant" && entry.Content == choiceAnswer {
					answerModels = append(answerModels, entry.Model)
				}
				if entry.Type == session.EntryTypeSystem && entry.Status == "error" && entry.ErrorCode == "model_unavailable" {
					notices = append(notices, entry.Content)
				}
			}
			require.Equal(t, []string{choiceDefault}, answerModels, "the transcript records which model answered")
			require.Equal(t, []string{notice}, notices, "the transcript records one model_unavailable explanation for the fallback")
		})
	}
}
