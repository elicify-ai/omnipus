package agent

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestPreviewResult_TranscriptAndEventCarryUserCardText(t *testing.T) {
	store, err := session.NewUnifiedStore(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	meta, err := store.NewSession(session.SessionTypeChat, "web", "mia")
	require.NoError(t, err)

	const fixtureValue = "preview-private-fixture-value"
	const modelText = "Check that the command listens on the port it is given."
	const card = "The development command ended.\n\nLast output:\n"
	const wantCard = card + "[FILTERED]"
	cfg := &config.Config{Tools: config.ToolsConfig{FilterSensitiveData: true}}
	cfg.RegisterSensitiveValues([]string{fixtureValue})
	t.Cleanup(func() { cfg.RegisterSensitiveValues(nil) })
	bus := NewEventBus()
	sub := bus.Subscribe(4)
	al := &AgentLoop{cfg: cfg, eventBus: bus}
	ts := &turnState{transcriptStore: store, transcriptSessionID: meta.ID, agentID: "mia"}
	ex := &agentLoopRunTurnToolsExecute{
		toolName:      tools.ToolNameWebServe,
		toolCallID:    "preview-call",
		contentForLLM: modelText,
		toolResult:    &tools.ToolResult{IsError: true, ForLLM: modelText, ForUser: card + fixtureValue, Silent: true},
		toolResultMsg: providers.Message{Content: modelText},
		tcRecord:      session.ToolCall{ID: "preview-call", Tool: tools.ToolNameWebServe, Status: "error"},
		admitted:      admittedToolResult{ArchiveLine: -1},
		rx: &agentLoopRunTurnTools{rr: &agentLoopRunTurnResponse{rq: &agentLoopRunTurnRequest{ri: &agentLoopRunTurnIteration{rf: &agentLoopRunTurnFallbacks{rt: &agentLoopRunTurn{
			al: al,
			ts: ts,
		}}}}}},
	}

	ex.projectRecordedResult()
	require.NoError(t, ex.recordAdmittedTranscript())
	ex.emitAdmittedToolResult()
	entries, err := store.ReadTranscript(meta.ID)
	require.NoError(t, err)
	require.Len(t, entries, 1, "one completed call must be saved")
	require.Len(t, entries[0].ToolCalls, 1)
	saved := entries[0].ToolCalls[0]
	require.Equal(t, ex.tcRecord.ID, saved.ID)
	require.Equal(t, wantCard, saved.Result["display_text"], "saved preview must carry the masked person's card text")
	require.Equal(t, modelText, saved.Error, "recording the card must not replace the model diagnostic")
	select {
	case evt := <-sub.C:
		require.Equal(t, EventKindToolExecEnd, evt.Kind)
		live, ok := evt.Payload.(ToolExecEndPayload)
		require.True(t, ok, "completion event must use the tool result payload")
		require.Equal(t, wantCard, live.DisplayText, "live and saved cards must have the same masked text")
		require.Equal(t, modelText, live.Result, "the admitted model text must not change")
	default:
		t.Fatal("preview completion did not emit a live tool event")
	}

	ex.toolResult.ForUser = ""
	require.Empty(t, ex.previewCardText(), "no person-facing result must not produce card copy")
	ex.toolResult.ForUser = "A different tool's feedback."
	ex.toolName = "read_file"
	require.Empty(t, ex.previewCardText(), "only the preview takes this card path")
}

func TestPreviewDevErrorDoesNotAlsoPostChatMessage(t *testing.T) {
	cfg := &config.Config{Gateway: config.GatewayConfig{PublicURL: "http://127.0.0.1"}}
	// No dev registry: the real tool reports a startup error without spawning.
	tool := tools.NewWebServeTool(t.TempDir(), "mia", func() *config.Config { return cfg }, nil, nil,
		tools.WebServeDevConfig{}, nil, nil, 60, 86400)
	result := tool.Execute(t.Context(), map[string]any{"path": ".", "command": "npm run dev"})
	require.True(t, result.IsError)
	require.NotEmpty(t, result.ForUser, "the person still needs a card message")
	require.Empty(t, toolResultUserContent(tools.ToolNameWebServe, "webchat", false, result), "a preview error must not also post a chat message")
	control := *result
	control.Silent = false
	require.Equal(t, result.ForUser, toolResultUserContent(tools.ToolNameWebServe, "webchat", false, &control),
		"without the card-only flag the same feedback would appear in chat")
}
