package agent

import (
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests below compare the transcript with the generated catalogue, so they
// pass with any wording. This one states the whole message the person reads:
// three sentences, in this order, and nothing else. The first sentence is
// checked by its first word, its ending, its number of words and its single
// spaces, because a written-out copy of the opening of a catalogue message is
// not allowed outside the catalogue.
func TestModelUnavailableNoticeSaysWhatHappened(t *testing.T) {
	sentences := strings.SplitAfter(generated.LLMErrorUserMessages["model_unavailable"], ". ")
	require.Len(t, sentences, 3, "the notice has three sentences: %q", sentences)

	assert.True(t, strings.HasSuffix(sentences[0], "model you picked isn't available. "),
		"the first sentence says the picked model is not available: %q", sentences[0])
	words := strings.Fields(sentences[0])
	require.Len(t, words, 6, "the first sentence adds nothing: %q", sentences[0])
	assert.Equal(t, "The", words[0], "the first word of the first sentence: %q", sentences[0])
	assert.Equal(t, strings.Join(words, " ")+" ", sentences[0], "single spaces between the words")
	assert.Equal(t, "Any reply here came from the agent's own model. ", sentences[1])
	assert.Equal(t, "Check the model in Settings.", sentences[2])
}

func TestUnresolvableBareModelAnswersWithAgentModelAndRecordsNotice(t *testing.T) {
	const noticeCode = "model_unavailable"
	const wantNotice = "chat-x-model isn't available right now, so this reply used configured-model. Check the model in the agent's settings."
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
			require.Equal(t, wantNotice, notices[0].Content, "the fallback notice is the full catalogue message with nothing added")
		})
	}
}

func TestAmbiguousSavedModelWarnsOnEveryAnswerIncludingAfterReopening(t *testing.T) {
	const noticeCode = "model_unavailable"
	const wantNotice = "chat-x-model isn't available right now, so this reply used configured-model. Check the model in the agent's settings."
	notice := generated.LLMErrorUserMessages[noticeCode]
	require.NotEmpty(t, notice, "the catalogue has the full fallback notice")
	f := newChoiceFixture(t, nil)
	require.NoError(t, f.al.MutateConfig(func(cfg *config.Config) error {
		cfg.Providers[1].Models = append(cfg.Providers[1].Models, choiceX)
		return nil
	}), "two configured providers offer the same saved model")
	sid := f.chatSession(t)

	type displayed struct{ code, content, model string }
	warning := displayed{code: noticeCode, content: wantNotice}
	answer := displayed{content: choiceAnswer, model: choiceDefault}
	want := make([]displayed, 0, 6) // three answers, each with its notice
	wantRequests := make(map[string][]choiceRequest)
	readChat := func(stage string) {
		t.Helper()
		view, err := f.store.ReadTranscriptView(sid)
		require.NoError(t, err)
		var got []displayed
		for _, row := range view.Entries {
			if row.Type == session.EntryTypeSystem && row.Status == "error" {
				got = append(got, displayed{code: row.ErrorCode, content: row.Content})
			}
			if row.Role == "assistant" && row.Content == choiceAnswer {
				got = append(got, displayed{content: row.Content, model: row.Model})
			}
		}
		require.Equal(t, want, got, "%s: each answer in the visible history must have its own full fallback notice", stage)
	}
	watch := f.al.eventBus.Subscribe(256)
	defer f.al.eventBus.Unsubscribe(watch.ID)
	readLiveNotices := func() []displayed {
		var got []displayed
		for {
			select {
			case event := <-watch.C:
				payload, ok := event.Payload.(ErrorPayload)
				if ok && event.Kind == EventKindError && payload.SessionID == sid {
					got = append(got, displayed{code: payload.Code, content: payload.Message})
				}
			default:
				return got
			}
		}
	}
	for index, marker := range []string{"first-ambiguous-pick", "second-ambiguous-pick", "ambiguous-pick-after-reopen"} {
		msg := choiceChat(sid, marker, "", choiceX)
		if index == 2 {
			// Reload the chat view used by the gateway's attach replay. A new
			// connection has a fresh ChatID but keeps the same stored session.
			readChat("reload before the third message")
			msg.ChatID = "reopened-" + sid
		}
		f.turn(t, msg)
		wantRequests[marker] = []choiceRequest{{choiceP1, choiceDefault}}
		f.peer.requireRequests(t, wantRequests)
		want = append(want, warning, answer)
		readChat(marker)
		require.Equal(t, []displayed{warning}, readLiveNotices(), "%s: the open chat receives one fallback notice for the answer", marker)
	}
}
