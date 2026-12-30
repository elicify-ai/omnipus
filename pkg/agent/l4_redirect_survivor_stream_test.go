package agent

// O5 / F4-stream: CA 7 Dec 15:07Z (coordination d2cefe8f), Q1 A and the
// 13:57Z limit ruling; exact limit text is the independent spec fixture from
// docs/internal/specs/tool-iteration-limit-spec.md::Tool-limit message.
// This is NOT a gateway/socket test. A webchat StreamDelegate is registered at
// the transport edge, with real strict transcript persistence. The actual
// engine must take its active-streamer path. Its M10 kill remains OPEN until
// the commissioned job observes it; without that kill, O5 stays OPEN.

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Only the external model is scripted. Both Chat and ChatStream drive the
// same recorded two-tool-step answer; no engine exit/result is fabricated.
type l4SurvivorStreamingLimitWorker struct{ *l4RowsLimitWorker }

func (w *l4SurvivorStreamingLimitWorker) ChatStream(ctx context.Context, msgs []providers.Message,
	defs []providers.ToolDefinition, model string, options map[string]any,
	_ func(string), _ providers.OnToolCallProgress,
) (*providers.LLMResponse, error) {
	return w.Chat(ctx, msgs, defs, model, options)
}

type l4SurvivorFinal struct {
	turnID, content string
	failed          bool
}

// A fresh web transport per provider call, via the same bus registration seam
// as the gateway streaming redirect fixture. It does NOT replace the engine's
// archive writer: Finalize also uses the actual store's strict append. Unlike
// a capture-only fake, an offered synthetic final answer survives reload here.
type l4SurvivorWebDelegate struct {
	store *session.UnifiedStore
	mu    sync.Mutex
	sids  []string
	final []l4SurvivorFinal
}

func (d *l4SurvivorWebDelegate) GetStreamer(_ context.Context, channel, _ string, sid string) (bus.Streamer, bool) {
	if channel != "webchat" || sid == "" {
		return nil, false
	}
	d.mu.Lock()
	d.sids = append(d.sids, sid)
	d.mu.Unlock()
	return &l4SurvivorWebStreamer{delegate: d, sid: sid}, true
}

type l4SurvivorWebStreamer struct {
	delegate *l4SurvivorWebDelegate
	sid      string
	turnID   string
	failed   bool
}

func (*l4SurvivorWebStreamer) Update(context.Context, string) error { return nil }
func (*l4SurvivorWebStreamer) Cancel(context.Context)               {}
func (s *l4SurvivorWebStreamer) SetTurnID(id string)                { s.turnID = id }
func (s *l4SurvivorWebStreamer) SetTurnFailed(failed bool)          { s.failed = failed }
func (s *l4SurvivorWebStreamer) Finalize(_ context.Context, content string) error {
	s.delegate.mu.Lock()
	s.delegate.final = append(s.delegate.final, l4SurvivorFinal{turnID: s.turnID, content: content, failed: s.failed})
	s.delegate.mu.Unlock()
	if content == "" {
		return nil
	}
	return s.delegate.store.AppendTranscriptStrict(s.sid, session.TranscriptEntry{
		ID: uuid.NewString(), Role: "assistant", Content: content, TurnID: s.turnID, Timestamp: time.Now().UTC(),
	})
}

func l4SurvivorLimitCopies(entries []session.TranscriptEntry) int {
	copies := 0
	for _, entry := range entries {
		if entry.Role == "assistant" && strings.Contains(entry.Content, specToolLimitMessage) {
			copies++
		}
	}
	return copies
}

func TestL4StreamedNoticeFailure_ReportsOnceAndNeverPersistsSyntheticAssistantText(t *testing.T) {
	control := ho3PlainStopEndingControl(t)
	oldHook := naturalExitSteeringPollTestHook
	t.Cleanup(func() { naturalExitSteeringPollTestHook = oldHook })
	worker := &l4SurvivorStreamingLimitWorker{l4RowsLimitWorker: &l4RowsLimitWorker{reWorker: newREWorker(0)}}
	al, ji := newGoalLoopTestLoop(t, worker, func(cfg *config.Config) {
		cfg.Agents.Defaults.MaxToolIterations = 2 // two real steps in the single answering turn
		cfg.Sandbox.ToolPolicies["tool_limit_test_tool"] = "allow"
	})
	ho3WireTaskRedirectDeps(t, al)
	al.RegisterTool(&toolLimitTestTool{})
	judge := &b6ScriptedJudge{metFromCall: 1, reason: "F4-stream must not call the Judge"}
	ji.Provider = judge
	web := &l4SurvivorWebDelegate{store: al.GetSessionStore()}
	al.bus.SetStreamDelegate(web)
	tk := newRunLoopTask(t, al, nil)
	roundBefore := taskGoalRecordOf(t, tk.ID).Round

	var mu sync.Mutex
	var events []Event
	var restore func() error
	var armErr, restoreErr, repairReadErr error
	armed, repaired := false, false
	repairCopies := -1
	t.Cleanup(func() {
		al.Close() // drain before changing tap, streamer delegate or global hook
		mu.Lock()
		defer mu.Unlock()
		if restore != nil {
			require.NoError(t, restore(), "F4-stream cleanup: rename-only repair preserves both fault objects")
		}
		al.SetEventSyncTap(nil)
		al.bus.SetStreamDelegate(nil)
	})
	al.SetEventSyncTap(func(event Event) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, event)
		if p, ok := event.Payload.(ErrorPayload); ok && event.Kind == EventKindError && p.Stage == "session_save" && restore != nil && !repaired {
			restoreErr = restore()
			repaired = true
			// Repair BEFORE deferred finalization: M10 must be able to persist
			// its forbidden fallback instead of hiding behind the original fault.
			entries, err := al.GetSessionStore().ReadTranscript(p.SessionID)
			repairReadErr = err
			repairCopies = l4SurvivorLimitCopies(entries)
		}
	})
	naturalExitSteeringPollTestHook = func() {
		if worker.callCount() != 3 { // initial request plus two answering tool steps
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if armed {
			return
		}
		armed = true
		running, err := al.taskStore.Get(tk.ID)
		if err != nil {
			armErr = err
			return
		}
		restore, armErr = l4F4BlockTranscript(filepath.Join(al.GetSessionStore().BaseDir(), running.SessionID, "transcript.jsonl"))
	}

	require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
	worker.awaitCall(t, 1, 10*time.Second)
	running, err := al.taskStore.Get(tk.ID)
	require.NoError(t, err)
	sid := running.SessionID
	require.NotEmpty(t, sid)
	require.NoError(t, al.RedirectSteeredSession(context.Background(), sid,
		steer.Principal{Kind: steer.PrincipalKindHuman, ID: ho3PersonID}, ho3RedirectInstruction))
	answer := worker.awaitCall(t, 2, 20*time.Second)
	instruction, found := ho3LatestRealUserMessage(answer)
	require.True(t, found, "F4-stream arrange: the actual answering request has a user instruction")
	require.Equal(t, ho3RedirectInstruction, instruction, "F4-stream / US-1: the failing streamed turn answers the exact redirect")
	ho3RequirePlainStopEnding(t, al, tk, control, judge, roundBefore)
	waitForGoalOutcomeEntry(t, al.GetSessionStore(), sid)
	require.Equal(t, 3, worker.callCount(), "F4-stream / Q1 A: initial request plus two tool steps, no restart")

	mu.Lock()
	captured := append([]Event(nil), events...)
	wasArmed, wasRepaired := armed, repaired
	armFailure, repairFailure, readFailure, copiesAtRepair := armErr, restoreErr, repairReadErr, repairCopies
	mu.Unlock()
	require.True(t, wasArmed, "F4-stream instrument: fault installed after the last actual tool write")
	require.NoError(t, armFailure, "F4-stream instrument: real append fault positively probed with PathError")
	require.True(t, wasRepaired, "F4-stream: real session_save report reached the synchronous observation boundary")
	require.NoError(t, repairFailure, "F4-stream instrument: archive usable before deferred streamer finalization")
	require.NoError(t, readFailure, "F4-stream: real transcript readable immediately after repair")
	require.Equal(t, 0, copiesAtRepair, "F4-stream / CA F4: no assistant limit copy at repair")

	// Work had already run, so no line may say the message was not sent
	// (notifications spec §13.8.5 rows B7 and B21): not live, not in the chat.
	for _, event := range captured {
		if p, ok := event.Payload.(ErrorPayload); ok && event.Kind == EventKindError {
			require.NotContains(t, p.Message, b7NotSent, "live error line")
		}
	}

	saveIndexes, saveTurnID := []int{}, ""
	for i, event := range captured {
		if p, ok := event.Payload.(ErrorPayload); ok && event.Kind == EventKindError && p.Stage == "session_save" {
			saveIndexes = append(saveIndexes, i)
			saveTurnID = event.Meta.TurnID
			require.Equal(t, wu22NoFinalReplyNotice, p.Message,
				"notifications spec §13.8.5 row B21: the turn ended without a final reply")
			// CA 20:55Z 28c3fdbe: require the session_save report and error end, not a translated Code.
		}
	}
	require.Len(t, saveIndexes, 1, "F4-stream / CA F4: exactly one actual save-failure report")
	require.NotEmpty(t, saveTurnID, "F4-stream: failure report identifies its answering turn")
	statuses, endIndexes := []TurnEndStatus{}, []int{}
	for i, event := range captured {
		if p, ok := event.Payload.(TurnEndPayload); ok && event.Kind == EventKindTurnEnd && event.Meta.TurnID == saveTurnID {
			statuses = append(statuses, p.Status)
			endIndexes = append(endIndexes, i)
		}
	}
	require.Equal(t, []TurnEndStatus{TurnEndStatusError}, statuses, "F4-stream / CA F4: the answering turn ends error")
	require.Greater(t, endIndexes[0], saveIndexes[0], "F4-stream: save failure reported before its turn-end")

	web.mu.Lock()
	streamSIDs, finals := append([]string(nil), web.sids...), append([]l4SurvivorFinal(nil), web.final...)
	web.mu.Unlock()
	for _, final := range finals {
		require.NotContains(t, final.content, b7NotSent, "live reply stream")
	}
	require.Equal(t, []string{sid, sid, sid}, streamSIDs, "F4-stream instrument: actual webchat streamer acquired for initial and both answering calls")
	answerFinals := []l4SurvivorFinal{}
	for _, final := range finals {
		if final.turnID == saveTurnID {
			answerFinals = append(answerFinals, final)
		}
	}
	require.Equal(t, []l4SurvivorFinal{{turnID: saveTurnID, content: "", failed: true}}, answerFinals,
		"F4-stream / CA F4 / M10: active streamer receives exactly one failed finalization with no synthetic answer text")
	entries, err := al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err, "F4-stream: reload actual archive after repair and finalization")
	require.Equal(t, 0, l4SurvivorLimitCopies(entries), "F4-stream / CA F4 / M10: no assistant limit text persists after repair")
	for _, entry := range entries {
		require.NotContains(t, entry.Content, b7NotSent, "saved chat")
	}
	classified, outcomeIndex, notices := []int{}, -1, 0
	for i, entry := range entries {
		if entry.Status == "error" && entry.TurnID == saveTurnID {
			classified = append(classified, i)
		}
		if entry.SystemSubtype == session.SystemSubtypeGoalOutcome {
			outcomeIndex = i
		}
		if entry.Role == "system" && entry.Content == specToolLimitMessage {
			notices++
		}
	}
	require.Len(t, classified, 1, "F4-stream: exactly one saved error line for the turn")
	require.Equal(t, wu22NoFinalReplyNotice, entries[classified[0]].Content,
		"notifications spec §13.8.5 row B21: the saved error line")
	requireRedirectSaveFailureLines(t, entries, saveTurnID, true)
	require.Greater(t, outcomeIndex, classified[0], "F4-stream / Q1 A: classified failure precedes held-Stop ending")
	require.Equal(t, 0, notices, "F4-stream: the failed system-notice append did not persist its unsaved text")
	t.Logf("F4-stream observed: save_reports=%d turn_end=%v assistant_limit_copies=%d active_webchat_lookups=%d; not a gateway/socket test", len(saveIndexes), statuses, l4SurvivorLimitCopies(entries), len(streamSIDs))
}

var _ providers.StreamingProvider = (*l4SurvivorStreamingLimitWorker)(nil)
var _ bus.StreamDelegate = (*l4SurvivorWebDelegate)(nil)
var _ bus.Streamer = (*l4SurvivorWebStreamer)(nil)
