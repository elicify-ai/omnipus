package agent

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Notifications spec §11.4 item 4: a message that is, byte for byte, one of the
// same code's named catalogue variants with no slot is marked as assembled, on
// the live frame and in the saved record alike, because the web chat otherwise
// shows the code's main sentence instead. The code's main sentence, another
// code's variant and free text under the same code stay unmarked.
//
// The sentences are typed from the approved wording
// (docs/internal/specs/notifications-1857-pending-wording.md W17, W19 to W21)
// and from notifications spec §13.8.5 row B21.
const (
	namedNoFinalReply = "I couldn't save the record of this turn, which ended without a final reply. " +
		"Check what already ran before deciding to repeat anything."
	namedSaveMain = "This turn finished, but I couldn't save its final state. Recent messages may be " +
		"missing from your history; check the answer above before repeating anything."
	namedMCPDuplicate = "I couldn't get my tools ready: two tools have the same name, and one comes from " +
		"a connected MCP server. Check this agent's tools and MCP servers."
	namedDuplicateMain = "I couldn't get my tools ready because two of them have the same name, so this " +
		"turn didn't run. We don't know why this happened; if it keeps happening, please report it to " +
		"the Omnipus.ai team."
	namedNoProgram = "I couldn't start the coding program: its settings for this agent are missing or " +
		"invalid. Check the agent's coding program settings."
)

// namedVariantSavedEntry returns the one saved error record under code.
func namedVariantSavedEntry(t *testing.T, store *session.UnifiedStore, sid, code string) session.TranscriptEntry {
	t.Helper()
	entries, err := store.ReadTranscript(sid)
	require.NoError(t, err)
	var found []session.TranscriptEntry
	for _, entry := range entries {
		if entry.Status == "error" && entry.ErrorCode == code {
			found = append(found, entry)
		}
	}
	require.Len(t, found, 1, "exactly one saved error record under code %s", code)
	return found[0]
}

func TestNamedVariantSentenceIsMarked(t *testing.T) {
	cases := []struct {
		name    string
		code    string
		message string
		marked  bool
		saved   string
	}{
		{
			name: "turn ended without a final reply", code: "transcript_save_failed",
			message: namedNoFinalReply, marked: true, saved: namedNoFinalReply,
		},
		{
			name: "duplicate tool from an MCP server", code: "tool_assembly_duplicate",
			message: namedMCPDuplicate, marked: true, saved: namedMCPDuplicate,
		},
		{
			name: "no coding program known yet, on a code with slots", code: "external_cli_invalid_config",
			message: namedNoProgram, marked: true, saved: namedNoProgram,
		},
		{
			name: "the code's main sentence", code: "transcript_save_failed",
			message: namedSaveMain, marked: false, saved: namedSaveMain,
		},
		{
			name: "another code's variant", code: "transcript_save_failed",
			message: namedMCPDuplicate, marked: false, saved: namedSaveMain,
		},
		{
			name: "free text under the same code", code: "tool_assembly_duplicate",
			message: "two of my tools are called the same", marked: false, saved: namedDuplicateMain,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			live := WireLLMError(ErrorPayload{Code: tc.code, Message: tc.message})
			assert.Equal(t, tc.marked, live.MessageAssembled != nil && *live.MessageAssembled,
				"live frame: message_assembled")
			if tc.marked {
				assert.Equal(t, tc.message, live.Message, "live frame: the variant sentence is sent as written")
			}

			h := wu22NewHarness(t, wu22HealthyProvider())
			h.ts.appendClassifiedError(EventKindError.String(), "runTurn",
				LLMError{Code: LLMErrorCode(tc.code), Message: tc.message})
			saved := namedVariantSavedEntry(t, h.store, h.sid, tc.code)
			assert.Equal(t, tc.marked, saved.ProviderMessage, "saved record: the mark a reload replays")
			assert.Equal(t, tc.saved, saved.Content, "saved record: text")
		})
	}
}

// The tool duplicate raised by the real tool assembly step: with an MCP tool in
// the colliding pair the variant sentence is marked, live and saved
// (notifications spec §11.4 item 4, §13.8.5 row B10); without one the sentence
// is the code's main sentence and stays unmarked.
func TestToolDuplicateVariantMarkFromToolAssembly(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mcp      bool
		sentence string
		marked   bool
	}{
		{name: "an MCP tool in the pair", mcp: true, sentence: namedMCPDuplicate, marked: true},
		{name: "no MCP tool in the pair", mcp: false, sentence: namedDuplicateMain, marked: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := wu22NewHarness(t, wu22HealthyProvider())
			first := &test1857DupTool{name: "named_dup_first", scopeVal: tools.ScopeCore}
			second := &test1857DupTool{name: "named_dup_second", scopeVal: tools.ScopeCore}
			var registered tools.Tool = second
			if tc.mcp {
				wrapper := &test1857MCPDupTool{test1857DupTool{name: "named_dup_second", scopeVal: tools.ScopeCore, mcp: true}}
				second = &wrapper.test1857DupTool
				registered = wrapper
			}
			h.agent.Tools = tools.NewToolRegistry()
			h.agent.Tools.Register(first)
			h.agent.Tools.Register(registered)
			// The registry only rejects a name clash at registration, so the
			// second tool is renamed onto the first afterwards.
			second.name = first.name
			h.agent.StoreToolPolicy(&tools.ToolPolicyCfg{
				GlobalPolicies: map[string]config.ToolPolicy{"named_dup_first": config.ToolPolicyAllow},
				MCPServers:     []config.AgentMCPServerBinding{{ID: "1857-srv"}},
			})
			rq := h.responseStage().rq
			require.Equal(t, agentLoopRunTurnRequestReturn, rq.prepareToolSurface(),
				"the duplicate tool surface ends the request")
			require.Error(t, rq.ret1)

			h.mu.Lock()
			var payloads []ErrorPayload
			for _, event := range h.events {
				if payload, ok := event.Payload.(ErrorPayload); ok && event.Kind == EventKindError &&
					payload.Stage == "tool_assembly" {
					payloads = append(payloads, payload)
				}
			}
			h.mu.Unlock()
			require.Len(t, payloads, 1, "one tool assembly error event")

			live := WireLLMError(payloads[0])
			assert.Equal(t, tc.sentence, live.Message, "live frame: text")
			assert.Equal(t, tc.marked, live.MessageAssembled != nil && *live.MessageAssembled,
				"live frame: message_assembled")
			saved := namedVariantSavedEntry(t, h.store, h.sid, "tool_assembly_duplicate")
			assert.Equal(t, tc.sentence, saved.Content, "saved record: text")
			assert.Equal(t, tc.marked, saved.ProviderMessage, "saved record: the mark a reload replays")
		})
	}
}
