// system_line_save_failure_test.go — T-57 for the retry-outcome record
// line (spec :688 and :2560; CA GAP-3(b), amended by the CA at 17:12Z: for
// the record line the ERROR names the line type in place of the outcome
// class). The rule: a system line that cannot be saved is still sent live,
// with exactly one ERROR naming the session, the line_id and the line_type;
// nothing is persisted — no retry and no fallback store; after a reload the
// line is missing, which is accepted. Never the opposite: the line is never
// withheld live because saving it failed.
//
// The rule has exactly two implementations (brief 20's check): the Stop
// lines in pkg/gateway (publishStopLine) and this turn's own record line
// (provider_status.go::recordRetryOutcomeLine, reached through the real
// loop's noteRetryOutcome). The Stop-line implementation is covered by
// pkg/gateway's TestStopLine_SaveFailure_StillSendsTheLiveLine; together
// the two tests cover T-57, which is why this test carries the spec's
// T-57 name (team-lead brief 21, item 2).
//
// The harness is the conversation-test one: the provider edge is scripted
// at the network boundary, and its ANSWERING call flips the chat's
// transcript file read-only — every earlier append (the user message)
// succeeded, so the premise "the record-line save fails" is built, not
// assumed (the gateway Stop-line test's W2 lesson: a read-only store ROOT
// does nothing, the file itself must go 0o400). The turn's LATER appends
// then fail too; their disposition is not this test's subject.
package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
)

func TestSystemLineSaveFailureStillSentLive(t *testing.T) {
	installConversationCatalog(t, nil, false, false)
	cfg := &config.Config{}
	cfg.Agents.Defaults.Home = t.TempDir()
	cfg.Agents.Defaults.DefaultModel.Model = "primary-m"
	// The model needs its provider row for §11.3's {provider} slot
	// ("OpenRouter"); the row's APIBase points at the scripted endpoint.
	// The context-window override satisfies the ADR-066 pre-turn gate.
	window := 128000
	cfg.Agents.List = []config.AgentConfig{{
		ID: testDefaultAgentID, Home: cfg.Agents.Defaults.Home,
		Model:                 &config.AgentModelConfig{Primary: "primary-m", Provider: "openrouter"},
		ContextWindowOverride: &window,
	}}

	var transcriptPath atomic.Value // string: BaseDir/<sid>/transcript.jsonl
	calls := 0
	var callsMu sync.Mutex
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		callsMu.Lock()
		calls++
		n := calls
		callsMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			// First attempt fails retryably in place (Retry-After 1), so the
			// round needs an automatic retry — the only state that records
			// the line.
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":{"message":"bad gateway"}}`))
			return
		}
		if n == 2 {
			// The answering call: flip the transcript read-only before the
			// answer streams. By now the user-message append has succeeded,
			// so the file must exist — a missing file is a fixture failure,
			// not a tested premise.
			p, _ := transcriptPath.Load().(string)
			if p == "" {
				t.Error("fixture: the answering call ran before the transcript path was set")
			} else if _, err := os.Stat(p); err != nil {
				t.Errorf("fixture: the transcript file does not exist at the answering call: %v", err)
			} else if err := os.Chmod(p, 0o400); err != nil {
				t.Errorf("fixture: chmod the transcript read-only: %v", err)
			} else {
				t.Cleanup(func() { _ = os.Chmod(p, 0o644) })
			}
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"answered by primary-m"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`))
	}))
	t.Cleanup(endpoint.Close)
	cfg.Providers = append(cfg.Providers,
		&config.ModelConfig{Provider: "openrouter", Model: "primary-m", APIBase: endpoint.URL + "/v1"})
	al, store, _ := newContainmentLoop(t, cfg, retryRecordFallbackStub{})

	meta, err := store.NewSession(session.SessionTypeChat, "webchat", testDefaultAgentID)
	require.NoError(t, err)
	sid := meta.ID
	transcriptPath.Store(filepath.Join(store.BaseDir(), sid, "transcript.jsonl"))

	// The live line arrives through the loop's event stream
	// (EventKindSystemLine → the gateway's hub forwards it as a
	// SystemLineFrame); the tap observes it synchronously. Install it —
	// and the log capture — BEFORE the turn, or the line's emit runs
	// against a nil tap (the exact miss this test's first green run made).
	var mu sync.Mutex
	var live []SystemLinePayload
	al.SetEventSyncTap(func(evt Event) {
		if evt.Kind != EventKindSystemLine {
			return
		}
		p, ok := evt.Payload.(SystemLinePayload)
		if !ok {
			return
		}
		mu.Lock()
		live = append(live, p)
		mu.Unlock()
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })
	logs := captureAgentLog(t)

	// The turn runs in THIS session (its own user-message append creates
	// the transcript file the answering call then flips read-only) — not
	// through retryRecordTurn, which would open a different session and
	// leave the chmod pointing at a transcript the turn never writes.
	_, _, turnErr := al.processMessageAsPrimaryForTest(context.Background(), bus.InboundMessage{
		Channel: "webchat", ChatID: sid, Content: "hello",
		SessionID: sid, SessionKey: "agent:" + testDefaultAgentID + ":session:" + sid,
	})
	// turnErr is not this test's subject: the turn's later appends also hit
	// the read-only file and the turn reports their failure. Only the
	// record line's save-failure contract is asserted below.
	_ = turnErr

	// T-57, clause 2: the live line is sent DESPITE the failed save.
	mu.Lock()
	sent := live
	mu.Unlock()
	require.Len(t, sent, 1,
		"T-57: the failed save must not withhold the live record line")
	require.Equal(t, sid, sent[0].SessionID, "the live line names this chat")
	line := sent[0].Line
	require.NotEmpty(t, line.LineId, "the live line carries its line_id")
	assert.Equal(t, "resolved", line.LineType, "§11.2: the record line is resolved")
	assert.Regexp(t, `^Connection to OpenRouter restored after 1 retries \([1-9][0-9]* s\)\.$`, line.Text,
		"§11.3: the record sentence carries the turn's own retry count (1, from the script) and its measured wait")

	// T-57, clause 4: nothing is persisted — no retry, no fallback store;
	// reads stay healthy on the write-failing file.
	entries, err := store.ReadTranscript(sid)
	require.NoError(t, err, "reads stay healthy on the write-failing file")
	for _, e := range entries {
		assert.False(t, e.Type == session.EntryTypeSystem && e.SystemSubtype == "system_line",
			"T-57: a failed save persists nothing — found %q in the transcript", e.Content)
	}

	// T-57, clause 3: exactly one ERROR, naming the session, the line_id
	// and the line type (CA 17:12Z — the line type in place of the
	// outcome class; a record line has no outcome class to name).
	captured := logs()
	assert.Equal(t, 1, strings.Count(captured, "retry outcome record line not saved"),
		"exactly one ERROR for the failed record-line save, log:\n%s", captured)
	assert.Contains(t, captured, sid, "the ERROR names the session, log:\n%s", captured)
	assert.Contains(t, captured, line.LineId, "the ERROR names the line_id, log:\n%s", captured)
	assert.Contains(t, captured, "line_type", "the ERROR names the line type (the amended T-57 form), log:\n%s", captured)
	assert.Contains(t, captured, "resolved", "the ERROR carries the line's type value, log:\n%s", captured)
}
