package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// T-46 (S-37 / FR-40): the actual recap loader, fallback writer and
// inspect_session tool all consume the effective stored transcript.
func TestImage2310StoredAccountingStaysOutOfRecapAndInspectSession(t *testing.T) {
	const extraText = "ordinary addendum about the harbour"
	var baselineCarry string
	for _, tc := range []struct {
		name     string
		insert   *session.TranscriptEntry
		wantUser []string
	}{
		{"ordinary entry control", &session.TranscriptEntry{ID: "another-user", Role: "user", Type: session.EntryTypeMessage, Content: extraText}, []string{"transient retry test conversation", extraText}},
		{"no accounting entry", nil, []string{"transient retry test conversation"}},
		{"with accounting entry", &session.TranscriptEntry{ID: "accounting-only", Type: "image_call", ProviderID: "openrouter", ModelID: "image-model", PromptTokens: 10, CompletionTokens: 20, Tokens: 30}, []string{"transient retry test conversation"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loop, sid, inst := buildRecapTestLoop(t, &scriptChatProvider{})
			store := loop.GetSessionStore()
			if tc.insert != nil {
				e := *tc.insert
				e.AgentID = inst.ID
				require.NoError(t, store.AppendTranscriptStrict(sid, e))
			}
			recap := &agentLoopRunRecap{al: loop, sessionID: sid}
			require.False(t, recap.loadTranscript(), "fixture: normal recap must be able to load this session")
			assert.Len(t, recap.entries, len(tc.wantUser), "FR-40: image accounting must not reach recap as an extra transcript entry")
			assert.Equal(t, tc.wantUser, recap.userTurns, "FR-40: the recap's user input is unchanged")
			assert.Zero(t, recap.toolCallCount, "a conversation with no tool-call records has no recap tool calls")
			require.NoError(t, loop.writeHeuristicFallbackRetro(sid, "close", "scripted failure", inst))
			memory := inst.ContextBuilder.Memory()
			carry, err := memory.ReadCarryForward(CarryForwardScope{AgentID: inst.ID, WorkspaceID: recap.workspaceID})
			require.NoError(t, err)
			assert.Contains(t, carry, fmt.Sprintf("Turns: %d. Tool calls: 0. Fallback reason: scripted failure.", len(tc.wantUser)),
				"FR-40: the real saved fallback count ignores accounting")
			for _, text := range tc.wantUser {
				assert.Contains(t, carry, text, "saved fallback must still carry the ordinary conversation")
			}
			// The two fixtures have different session IDs, not different conversations.
			normalizedCarry := strings.Replace(carry, "Session "+sid+" ended.", "Session ended.", 1)
			switch tc.name {
			case "no accounting entry":
				baselineCarry = normalizedCarry
			case "with accounting entry":
				require.NotEmpty(t, baselineCarry, "fixture: read the baseline fallback first")
				assert.Equal(t, baselineCarry, normalizedCarry, "FR-40: the complete saved fallback is unchanged")
			}

			ctx := tools.WithVerifierSessionScope(context.Background(), []string{sid})
			result := tools.NewInspectSessionTool(store).Execute(ctx, map[string]any{"session_id": sid})
			require.False(t, result.IsError, "inspect_session must run against the authorized stored session: %s", result.ForLLM)
			var payload map[string]any
			require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &payload))
			assert.Equal(t, sid, payload["session_id"])
			assert.Equal(t, float64(len(tc.wantUser)), payload["entry_count"], "inspect_session counts only visible entries")
			entries, ok := payload["entries"].([]any)
			require.True(t, ok, "inspect_session must return its entries")
			texts := make([]string, 0, len(entries))
			for _, raw := range entries {
				entry, ok := raw.(map[string]any)
				require.True(t, ok)
				text, ok := entry["content"].(string)
				require.True(t, ok, "each visible entry must have text: %#v", entry)
				texts = append(texts, text)
			}
			assert.Equal(t, tc.wantUser, texts, "FR-40: no accounting entry in the exact inspect_session result")
		})
	}
}

// FR-40 also applies to the chat model request, not just to the public
// transcript. An ordinary message goes through the real model-window writer;
// the image entry uses the same canonical strict append as ADR D6 specifies.
func TestImage2310StoredAccountingStaysOutOfChatModelRequest(t *testing.T) {
	const prior = "prior chat message about the boat"
	const extra = "ordinary addendum about the light"
	const accountingOnly = "private-image-accounting-2310"
	var baselineConversation []providers.Message
	for _, tc := range []struct {
		name string
		want []string
		add  func(t *testing.T, store *session.UnifiedStore, sid string)
	}{
		{"ordinary entry control", []string{prior, extra}, func(t *testing.T, store *session.UnifiedStore, sid string) {
			require.NoError(t, store.AddFullMessage(sid, providers.Message{Role: "user", Content: extra}))
		}},
		{"no accounting entry", []string{prior}, nil},
		{"with accounting entry", []string{prior}, func(t *testing.T, store *session.UnifiedStore, sid string) {
			require.NoError(t, store.AppendTranscriptStrict(sid, session.TranscriptEntry{
				ID: accountingOnly, Type: "image_call", AgentID: "mia", ProviderID: "openrouter", ModelID: accountingOnly,
				PromptTokens: 10, CompletionTokens: 20, Tokens: 30,
			}))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(config.EnvHome, t.TempDir())
			peer := &scriptChatProvider{fallback: "done"}
			loop, _ := newChatTargetAskUserLoop(t, peer)
			store := loop.GetSessionStore()
			chat, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
			require.NoError(t, err)
			ws := testHarnessWorkspaceMembershipID
			require.NoError(t, store.SetMeta(chat.ID, session.MetaPatch{WorkspaceID: &ws}))
			require.NoError(t, store.AddFullMessage(chat.ID, providers.Message{Role: "user", Content: prior}))
			if tc.add != nil {
				tc.add(t, store, chat.ID)
			}
			inst, ok := loop.GetRegistry().GetAgent("mia")
			require.True(t, ok)
			const prompt = "What is next for the boat?"
			answer, err := loop.runAgentLoop(context.Background(), inst, processOptions{
				SessionKey: chat.ID, TranscriptSessionID: chat.ID, TranscriptStore: store,
				Channel: "webchat", ChatID: chat.ID, WorkspaceID: ws, UserMessage: prompt,
			})
			require.NoError(t, err)
			require.Equal(t, "done", answer)
			require.Equal(t, 1, peer.callCount(), "the model really received a request")
			messages, ok := peer.lastMessages(1)
			require.True(t, ok)
			var priorTexts []string
			var conversation []providers.Message
			for _, m := range messages {
				// System metadata and the request clock vary between independent sessions.
				if m.Role == "system" || m.Volatile {
					continue
				}
				conversation = append(conversation, m)
				// The loop may merge consecutive user messages. Measure their
				// order at the provider without prescribing the merge separator.
				if m.Role == "user" {
					priorTexts = append(priorTexts, m.Content)
				}
			}
			wantInOrder := append(append([]string(nil), tc.want...), prompt)
			text := strings.Join(priorTexts, "\n")
			for _, want := range wantInOrder {
				var found bool
				_, text, found = strings.Cut(text, want)
				require.True(t, found, "model request is missing %q in order: %q", want, priorTexts)
			}
			if len(tc.want) == 1 {
				assert.NotContains(t, strings.Join(priorTexts, "\n"), extra, "the comparison message was only in the control")
			}
			switch tc.name {
			case "no accounting entry":
				baselineConversation = conversation
			case "with accounting entry":
				require.NotEmpty(t, baselineConversation, "fixture: capture the baseline conversation first")
				assert.Equal(t, baselineConversation, conversation, "FR-40: exact conversation messages are unchanged")
			}
			encoded, err := json.Marshal(messages)
			require.NoError(t, err)
			assert.NotContains(t, string(encoded), accountingOnly, "FR-40: no accounting record reaches the chat model")
			assert.NotContains(t, string(encoded), `"image_call"`, "FR-40: the accounting type is not a model message")
		})
	}
}
