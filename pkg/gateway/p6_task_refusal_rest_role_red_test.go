package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Oracle: gate/DECISION-arch-dv-r6-02.md ("Tests that must prove it", 1-3) and
// REPORT-dv-r6.md DV-R6-02. A saved UNCODED task-chat refusal must come back
// through the real REST history page as role "system", status "error" (the
// writer already sets type system); a CODED refusal must stay roleless so
// coded parity with the live assistant card is unchanged.
//
// Real parts: the WebSocket intake and refuseTaskChat, AgentLoop.AppendSessionRefusal,
// the session archive, the REST history handler, and the OpenAPI Message
// schema. Nothing about the entry is hand-built here.

// p6r6FixturePath is the frontend capture, committed like
// tests/p6-fix-round-2/hub-replay-errors.json (raw bytes of the real REST pages).
const p6r6FixturePath = "../../tests/p6-fix-round-6/task-refusal-rest-pages.json"

// p6r6SavedRefusalPage saves one refusal through the real writer and returns the
// raw bytes of the session's real REST history page. coded=false takes the
// real task-chat intake (refuseTaskChat, empty code); coded=true calls the
// same AppendSessionRefusal writer the helper-chat refusal
// (pkg/agent.refuseHumanHelperInput, unexported) calls, with
// delegation_not_resumable.
func p6r6SavedRefusalPage(t *testing.T, coded bool) (page []byte, refusal string) {
	t.Helper()
	f := opencodeR4GatewayFixture(t, "opencode")
	if coded {
		refusal = "This helper's previous conversation can't be resumed, so it can't take your message."
		_, err := f.handler.agentLoop.AppendSessionRefusal(f.sid, opencodeR4GWWorker, agent.CodeDelegationNotResumable, refusal)
		require.NoError(t, err, "instrument: the real writer saved the coded refusal")
	} else {
		opencodeR5Send(t, f, f.sid, f.task.WorkspaceID, false)
		visible, _ := opencodeR5Visible(t, f)
		f.assertNoAdmission(t)
		require.Len(t, visible, 1, "instrument: the real intake sent exactly the live refusal")
		refusal = visible[0].text
		require.Equal(t, opencodeR4TaskChatSentence("opencode"), refusal, "instrument: the task-chat refusal sentence")
	}
	api := &restAPI{agentLoop: f.handler.agentLoop, homePath: f.handler.agentLoop.GetConfig().Agents.Defaults.Home}
	w := pagingRequest(api, f.sid, "")
	require.Equal(t, http.StatusOK, w.Code, "REST history page: %s", w.Body.String())
	return append([]byte(nil), w.Body.Bytes()...), refusal
}

// p6r6RefusalEntry returns the one saved refusal entry (the system/error row
// that is not the seed prompt) as raw JSON and decoded.
func p6r6RefusalEntry(t *testing.T, page []byte) (json.RawMessage, generated.Message) {
	t.Helper()
	var envelope struct {
		Entries []json.RawMessage `json:"entries"`
	}
	require.NoError(t, json.Unmarshal(page, &envelope))
	var found []json.RawMessage
	for _, raw := range envelope.Entries {
		var m generated.Message
		require.NoError(t, json.Unmarshal(raw, &m))
		if m.Type != nil && *m.Type == generated.MessageType("system") {
			found = append(found, raw)
		}
	}
	require.Len(t, found, 1, "instrument: exactly one saved system entry (the refusal) on the page")
	var m generated.Message
	require.NoError(t, json.Unmarshal(found[0], &m))
	return found[0], m
}

func TestP6R6_SavedUncodedTaskRefusalIsSystemErrorOnRESTPage(t *testing.T) {
	page, refusal := p6r6SavedRefusalPage(t, false)
	raw, m := p6r6RefusalEntry(t, page)

	msg, serverErr := validateBodyAgainstSchema("Message", raw)
	require.False(t, serverErr, "instrument: the Message schema compiled")
	require.Empty(t, msg, "the entry the real writer produced is valid against the OpenAPI Message schema")

	require.NotNil(t, m.Content)
	assert.Equal(t, refusal, *m.Content, "the full refusal text is retained")
	require.NotNil(t, m.Status, "status error is retained")
	assert.Equal(t, generated.MessageStatus("error"), *m.Status)
	require.NotNil(t, m.Role, "DV-R6-02: an uncoded saved refusal must carry role system on the REST page (a missing role becomes an assistant row in the SPA)")
	assert.Equal(t, generated.MessageRole("system"), *m.Role)
}

func TestP6R6_SavedCodedHelperRefusalStaysRolelessOnRESTPage(t *testing.T) {
	// Control: coded turn errors have no role on every path
	// (turn_transcript.go::persistErrorTranscript); a role here would break the
	// coded live/reload match. Must pass before and after the fix.
	page, refusal := p6r6SavedRefusalPage(t, true)
	raw, m := p6r6RefusalEntry(t, page)

	msg, serverErr := validateBodyAgainstSchema("Message", raw)
	require.False(t, serverErr)
	require.Empty(t, msg, "the coded entry is valid against the Message schema")
	require.NotNil(t, m.Content)
	assert.NotEmpty(t, *m.Content)
	require.NotNil(t, m.Status)
	assert.Equal(t, generated.MessageStatus("error"), *m.Status)
	assert.Nil(t, m.Role, "coded refusal %q must stay roleless", refusal)
}

// normalizedPage drops what differs between runs (ids, times, opaque
// positions, the session id and paging envelope), keeping what the writer decides.
func p6r6NormalizedEntries(t *testing.T, page []byte) []map[string]any {
	t.Helper()
	var envelope struct {
		Entries []map[string]any `json:"entries"`
	}
	require.NoError(t, json.Unmarshal(page, &envelope))
	for _, e := range envelope.Entries {
		for _, k := range []string{"id", "timestamp", "history_position"} {
			delete(e, k)
		}
	}
	return envelope.Entries
}

// The frontend fixture is captured from the real writer. This test re-captures
// and compares, so a writer change cannot leave the fixture stale: after
// the DV-R6-02 fix it fails until the fixture is refreshed with
//
//	OMNIPUS_P6_CAPTURE_FIXTURE=1 go test -tags goolm,stdjson -run '^TestP6R6_CapturedFixtureMatchesRealWriterOutput$' ./pkg/gateway/
//
// which rewrites tests/p6-fix-round-6/task-refusal-rest-pages.json from real output.
func TestP6R6_CapturedFixtureMatchesRealWriterOutput(t *testing.T) {
	var uncoded, coded []byte
	t.Run("uncoded", func(t *testing.T) { uncoded, _ = p6r6SavedRefusalPage(t, false) })
	t.Run("coded", func(t *testing.T) { coded, _ = p6r6SavedRefusalPage(t, true) })
	if os.Getenv("OMNIPUS_P6_CAPTURE_FIXTURE") != "" {
		out, err := json.MarshalIndent(map[string]json.RawMessage{"uncoded": uncoded, "coded": coded}, "", "  ")
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Dir(p6r6FixturePath), 0o755))
		require.NoError(t, os.WriteFile(p6r6FixturePath, append(out, '\n'), 0o644))
	}
	committed, err := os.ReadFile(p6r6FixturePath)
	require.NoError(t, err, "BLOCKED: the committed REST-page fixture is missing; capture it with OMNIPUS_P6_CAPTURE_FIXTURE=1")
	var pages map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(committed, &pages))
	assert.Equal(t, p6r6NormalizedEntries(t, uncoded), p6r6NormalizedEntries(t, pages["uncoded"]), "fixture is stale for the uncoded page: re-capture it")
	assert.Equal(t, p6r6NormalizedEntries(t, coded), p6r6NormalizedEntries(t, pages["coded"]), "fixture is stale for the coded page: re-capture it")
}
