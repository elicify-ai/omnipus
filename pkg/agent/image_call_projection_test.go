package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

const laneB2ImageCallProjectionMarker = "IMAGE-CALL-PROJECTION-MIDDLE-2310"

func newImageCallProjectionHarness(t *testing.T, agentID, channel string, p providers.LLMProvider) *attachHarness {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: filepath.Join(home, "workspace"), DefaultModel: config.DefaultModel{Model: p.GetDefaultModel()}},
			List:     []config.AgentConfig{{ID: agentID, Name: "Projection fixture", Home: filepath.Join(home, "agents", agentID)}},
		},
	}
	if channel == "web" {
		cfg.Agents.Defaults.AutoRecapEnabled = true
		cfg.Agents.Defaults.RecapModel = p.GetDefaultModel()
	}
	messages := bus.NewMessageBus()
	t.Cleanup(messages.Close)
	al := mustNewAgentLoop(t, cfg, messages, p)
	t.Cleanup(func() {
		al.Stop()
		al.Close() // Releases the managed session store and flushes before TempDir is removed.
	})
	store := al.GetSessionStore()
	require.NotNil(t, store)
	ag, ok := al.registry.GetAgent(agentID)
	require.True(t, ok)
	meta, err := store.NewSession(session.SessionTypeChat, channel, agentID)
	require.NoError(t, err)
	return &attachHarness{al: al, store: store, ag: ag, agentID: agentID, transcriptID: meta.ID}
}

func laneB2ImageCallProjectionRow(t *testing.T, store *session.UnifiedStore, sid, agentID string, typ session.EntryType) {
	t.Helper()
	// The same probe text would reach these readers as an ordinary user row.
	// The recorder normally stores no text; the test deliberately puts text
	// behind image_call to verify type-based exclusion rather than emptiness.
	row := session.TranscriptEntry{ID: "middle-projection-row", Type: typ, AgentID: agentID, Role: "user",
		Content: laneB2ImageCallProjectionMarker, Timestamp: time.Now().UTC()}
	if typ == "image_call" {
		row.ProviderID, row.ModelID, row.Tokens = "openrouter", "projection-picture-fixture", 25
	}
	addr, err := store.AppendTranscriptAddressed(sid, row)
	require.NoError(t, err)
	require.NotEmpty(t, addr, "fixture must write a real archive row")
}

type laneB2ImageCallRecapProvider struct{ requests [][]providers.Message }

func (p *laneB2ImageCallRecapProvider) Chat(_ context.Context, messages []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.requests = append(p.requests, append([]providers.Message(nil), messages...))
	return &providers.LLMResponse{Content: recapJSONResponse}, nil
}

func (*laneB2ImageCallRecapProvider) GetDefaultModel() string { return "recap-test-model" }

// T-46 / FR-40: real recap request and independent heuristic-reader
// path must both exclude the accounting entry. The normal row is a control
// for recap context and the exact fallback count.
func TestLaneB22310ImageCallDoesNotEnterRecapOrHeuristicFallback(t *testing.T) {
	for _, tc := range []struct {
		name   string
		kind   session.EntryType
		turns  string
		recent string
	}{
		{"no_insertion", "", "1", "transient retry test conversation"},
		{"image_call", "image_call", "1", "transient retry test conversation"},
		{"ordinary_control", session.EntryTypeMessage, "2", "transient retry test conversation\n\n" + laneB2ImageCallProjectionMarker},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &laneB2ImageCallRecapProvider{}
			h := newImageCallProjectionHarness(t, "retry-test-agent", "web", p)
			al, sid, ag := h.al, h.transcriptID, h.ag
			wu21ReaimStampWorkspace(t, h.store, sid)
			require.NoError(t, h.store.AppendTranscript(sid, session.TranscriptEntry{
				Role: "user", Content: "transient retry test conversation", Timestamp: time.Now().UTC(), AgentID: ag.ID,
			}))
			if tc.kind != "" {
				laneB2ImageCallProjectionRow(t, h.store, sid, ag.ID, tc.kind)
			}
			al.runRecap(sid, "idle")
			require.Len(t, p.requests, 1, "normal recap must cross the provider boundary once")
			require.Len(t, p.requests[0], 1)
			require.Equal(t, "user", p.requests[0][0].Role)
			beforeInstruction, _, found := strings.Cut(p.requests[0][0].Content, "\n\nSummarize this conversation")
			require.True(t, found, "recap request should carry its instruction after the conversation")
			require.Equal(t, tc.recent, beforeInstruction)
			path := wu21ReaimPairPath(wu21ReaimHome(ag), ag.ID)
			summary, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, "recap body", strings.TrimSpace(string(summary)))

			// Use the fallback that reloads the file itself, not the variant
			// passed the normal recap's already-filtered entries.
			const failure = "t46-test-provider-unavailable"
			require.NoError(t, al.writeHeuristicFallbackRetro(sid, "idle", failure, ag))
			summary, err = os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, "Session "+sid+" ended. Turns: "+tc.turns+". Tool calls: 0. Fallback reason: "+failure+
				".\n\nRecent context (verbatim — automatic summary unavailable):\n"+tc.recent, strings.TrimSpace(string(summary)))
		})
	}
}

// T-46 / FR-40: observe the real outgoing chat model request. The
// positive control runs an ordinary turn so its entry belongs to the model
// window, rather than assuming any transcript-only message is re-sent.
func TestLaneB22310ImageCallDoesNotEnterChatModelRequest(t *testing.T) {
	const first, last = "IMAGE-CALL-PROJECTION-FIRST-2310", "IMAGE-CALL-PROJECTION-LAST-2310"
	for _, scenario := range []string{"no_insertion", "image_call", "ordinary_control"} {
		t.Run(scenario, func(t *testing.T) {
			recorder := &userRecordingProvider{}
			h := newImageCallProjectionHarness(t, "once-agent", "webchat", recorder)
			sendWebchat(t, h, first)
			want := []string{first, last}
			switch scenario {
			case "image_call":
				laneB2ImageCallProjectionRow(t, h.store, h.transcriptID, h.agentID, "image_call")
			case "ordinary_control":
				sendWebchat(t, h, laneB2ImageCallProjectionMarker)
				want = []string{first, laneB2ImageCallProjectionMarker, last}
			}
			sendWebchat(t, h, last)
			messages := lastRequest(t, recorder)
			var actual []string
			for _, msg := range messages {
				for _, marker := range []string{first, laneB2ImageCallProjectionMarker, last} {
					for range strings.Count(msg.Content, marker) {
						require.Equal(t, "user", msg.Role, "conversation marker %q changed roles", marker)
						actual = append(actual, marker)
					}
				}
			}
			require.Equal(t, want, actual)
			req, err := json.Marshal(messages)
			require.NoError(t, err)
			require.NotContains(t, string(req), "projection-picture-fixture", "accounting model id is not chat-model input")
		})
	}
}
