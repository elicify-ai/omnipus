package agent

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

func TestUnresolvableBareModelAnswersWithAgentModelAndRecordsNotice(t *testing.T) {
	const noticeCode = "model_unavailable"
	notice := generated.LLMErrorUserMessages[noticeCode]
	require.NotEmpty(t, notice, "the generated catalogue has a model_unavailable message")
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
			var answerModels []string
			var notices []session.TranscriptEntry
			for _, entry := range entries {
				if entry.Role == "assistant" && entry.Content == choiceAnswer {
					answerModels = append(answerModels, entry.Model)
				}
				if entry.Type == session.EntryTypeSystem && entry.Status == "error" {
					notices = append(notices, entry)
				}
			}
			require.Equal(t, []string{choiceDefault}, answerModels, "the transcript records which model answered")
			require.Len(t, notices, 1, "the transcript records exactly one fallback notice")
			require.Equal(t, noticeCode, notices[0].ErrorCode, "the fallback notice has the model_unavailable code")
			require.Equal(t, notice, notices[0].Content, "the fallback notice is the full catalogue message with nothing added")
		})
	}
}
