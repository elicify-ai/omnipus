// landing2_message_assembled_test.go — the §11.4 trust/persistence RED rows
// for landing 2 (spec a194b2d98 §7.4 LLMError row, §11.4 items 4–5, §13.7;
// S-132, S-55).
//
// RED contracts:
//   - The trust flag `provider_message` is REPLACED by `message_assembled`
//     (greenfield, no alias — §7.4). Only the assembly sets it (S-132: the
//     own-limiter's internal rate_limited row and raw provider text never
//     carry it).
//   - The persisted transcript error entry stores `message_assembled`,
//     `provider_says`, `failure_class` and `facts.host`; `detail`,
//     `facts.http_status` and `facts.request_id` stay live-only (§11.4 item 5,
//     C14 corrected).
//
// Raw-JSON assertions are deliberate: the wire and entry field names are the
// spec's contract, and the test must compile before WP-0 generates the
// landing-2 types.
package agent

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/session"
)

func TestWireLLMError_MessageAssembledReplacesProviderMessage(t *testing.T) {
	payload := ErrorPayload{
		Code:    "provider_error",
		Message: "OpenRouter answered with an error.",
		ProviderError: &ProviderError{
			Status: 502, Body: "upstream connect error",
			Provider: "openrouter", Model: "primary-m", RequestID: "req-1",
		},
	}
	wire := WireLLMError(payload)
	raw, err := json.Marshal(wire)
	require.NoError(t, err)

	require.Contains(t, string(raw), `"message_assembled"`,
		"§7.4: the trust flag is renamed to message_assembled (greenfield, no alias) — today the wire carries provider_message")
	require.NotContains(t, string(raw), `"provider_message"`,
		"§7.4 DS-FRAME 19: provider_message is removed; carrying it must be impossible on the new shape")

	assert.Contains(t, string(raw), `"provider_says"`,
		"§7.4: the provider's own masked message rides the error shape (persisted + replayed)")
	assert.Contains(t, string(raw), `"failure_class"`,
		"§7.4: failure_class network|api rides the error shape")
	assert.Contains(t, string(raw), `"host"`,
		"§7.4: facts.host rides the error shape and names the final network/API sentence (D64)")
	assert.Contains(t, string(raw), `"http_status"`,
		"§7.4: facts.http_status rides the LIVE shape (technical details only, VS-2)")
}

// TestPersistedErrorEntry_Landing2Fields pins §11.4 item 5 on the real
// persistence path: persistErrorTranscript writes the entry a reload replays.
func TestPersistedErrorEntry_Landing2Fields(t *testing.T) {
	store, err := session.NewUnifiedStore(t.TempDir() + "/sessions")
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)

	ts := &turnState{
		turnID:              "t-1",
		agentID:             "mia",
		transcriptSessionID: meta.ID,
		transcriptStore:     store,
	}
	llm := LLMError{
		Code:     CodeProviderError,
		Message:  "OpenRouter answered with an error.",
		Provider: "openrouter", Model: "primary-m", RequestID: "req-1",
		Detail: "opaque live diagnostics",
	}
	ts.persistErrorTranscript("error", "provider_call", llm, llm.Message, true)

	entries, err := store.ReadTranscript(meta.ID)
	require.NoError(t, err)
	require.Len(t, entries, 1, "fixture: the error entry persists")
	entry := entries[0]
	raw, err := json.Marshal(entry)
	require.NoError(t, err)

	assert.Contains(t, string(raw), `"message_assembled"`,
		"§11.4 item 5: the persisted entry stores message_assembled — today it stores provider_message")
	assert.NotContains(t, string(raw), `"provider_message"`,
		"§11.4 item 5: the renamed flag leaves no alias in the persisted shape")
	assert.Contains(t, string(raw), `"provider_says"`,
		"§11.4 item 5: provider_says is persisted and replayed")
	assert.Contains(t, string(raw), `"failure_class"`,
		"§11.4 item 5: failure_class is persisted and replayed")
	assert.Contains(t, string(raw), `"host"`,
		"§11.4 item 5: facts.host is persisted (the final sentence names it, D64)")

	// Live-only facts never enter the persisted entry (S-55: a reloaded or
	// paged copy has no http_status / request_id, no detail).
	for _, liveOnly := range []string{`"http_status"`, `"request_id"`, `"detail"`} {
		assert.NotContains(t, string(raw), liveOnly,
			"§11.4 item 5: %s stays live-only — the persisted entry must not carry it", liveOnly)
	}
	assert.Equal(t, "t-1", entry.TurnID, "the entry keeps its turn (R2-MAJ-010 scoping)")
}

// TestPersistedErrorEntry_TimestampShape is an instrument control: the
// persistence path writes the timestamp the replay frame needs.
func TestPersistedErrorEntry_TimestampShape(t *testing.T) {
	store, err := session.NewUnifiedStore(t.TempDir() + "/sessions")
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)

	ts := &turnState{
		turnID: "t-1", agentID: "mia",
		transcriptSessionID: meta.ID, transcriptStore: store,
	}
	ts.persistErrorTranscript("error", "provider_call",
		LLMError{Code: CodeProviderError, Message: "failed"}, "failed", true)

	entries, err := store.ReadTranscript(meta.ID)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.WithinDuration(t, time.Now(), entries[0].Timestamp, time.Minute,
		"the persisted entry carries a real timestamp")
	assert.Equal(t, session.EntryTypeSystem, entries[0].Type,
		"the error entry rides the system entry path the replay frame discriminates on")
}
