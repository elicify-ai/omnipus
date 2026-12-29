package agent

// parity_s049_wheel_person_writes_test.go — FR-049 / S-049.7, this author's
// row (whole program, pkg/agent). Oracle: FR-049's "The conversation only
// grows" ("During a turn … new messages MUST be added only at the end of the
// conversation. Nothing already sent is changed, moved or removed, and
// nothing is inserted in between. Not meant: the note with clock and
// scratchpad that every request drops and builds anew (appendVolatileNote)…")
// and the S-049.7 row ("the person holds the wheel, the turn is running and
// has sent several requests to the model | the person writes; the turn goes
// on | The wheel is free. All messages of the saved conversation from before
// are the same, in the same order; the person's message and everything later
// stand after them. Compared without the temporary note
// (withoutVolatileNotes)").
//
// The comparison is on the saved conversation of the row's own session (the
// shared session store) between a snapshot taken at the moment of the write
// and the state after everything has run. The per-request volatile note is
// never written to the archive — appendVolatileNote stages request-only text
// — so the archive comparison carries no note to strip; the row's
// withoutVolatileNotes rule guards the request side, which stays immutable by
// construction.
//
// Both the first turn and the person's write go through the same session
// dispatch a chat message takes, on one real session with its id carried on
// every message: the person's write must join the session's live turn (the
// same queue and entry path), not start a second turn beside it — a bare
// direct call carries no session id and cannot join anything.
//
// The row drives no parity page of its own — the turn's browser action is a
// stand-in tool, so the row needs no Chrome.
//
// Planted mistake: the person's write is inserted between already-saved
// messages, changes or reorders any of them, is refused while the turn runs,
// or the wheel stays held after the write.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// parityS0497Line is the immutable identity of one saved conversation entry.
func parityS0497Line(e session.TranscriptEntry) string {
	data, err := json.Marshal(struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Role    string `json:"role"`
		Content string `json:"content"`
	}{e.ID, string(e.Type), e.Role, e.Content})
	if err != nil {
		return "<unmarshalable entry>"
	}
	return string(data)
}

// TestParity_S049_7_PersonWritesWhileTurnRuns_ConversationOnlyGrows_WheelFree —
// the person holds the wheel, the turn is running and has sent several
// requests to the model; the person writes; the turn goes on. The wheel is
// free; the saved conversation from before is unchanged and in the same
// order; the person's message and everything later stand after them.
func TestParity_S049_7_PersonWritesWhileTurnRuns_ConversationOnlyGrows_WheelFree(t *testing.T) {
	const (
		turnAText = "S0497-turn-A first instruction"
		personMsg = "S0497-person-message the person writes while the turn runs"
	)
	// THREE responses, not four: the person's message goes into the RUNNING
	// turn, and turn A's third answer IS the reply to it — there is no
	// fourth request to wait for. One answer carries both the reply
	// and the turn's end.
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("s0497-grab", "browser_get_text", `{"selector":"#grab"}`)}).
		WithToolCalls([]providers.ToolCall{autoToolCall("s0497-second", "browser_get_text", `{"selector":"#second"}`)}).
		WithText("I read your message. The wheel is free again; turn A finished its work.")
	al, keyText := parityS022Loop(t, provider, true, false, nil)

	// The row's own real chat session, and the dispatch scope a chat message
	// of this session is carried under.
	sid := newTestSteeringSession(t, al, "")
	scope := "agent:" + testDefaultAgentID + ":session:" + sid
	carry := func(content string) bus.InboundMessage {
		m := adr093HumanMessage(content, sid)
		// A person's message: the gateway's publish sites stamp this, and it
		// is what makes a message give the browser back (bus.InboundMessage's
		// fail-closed carrier).
		m.OperatorPrompt = true
		return m
	}

	// The stand-in replaces browser_get_text; its first run is the moment the
	// person takes the wheel while the agent's action runs (FR-049's Given).
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "agent mia must be registered")
	var tabSet atomic.Value
	var grabOnce sync.Once
	var grabErr atomic.Value
	stub := &parityS022StepStub{name: "browser_get_text", params: parityS022RealSchema("browser_get_text"),
		fn: func(ctx context.Context, _ map[string]any) *tools.ToolResult {
			grabOnce.Do(func() {
				mgrs := al.BrowserManagers()
				key := keyText()
				ts := key + "/session:" + tools.ToolTranscriptSessionID(ctx)
				tabSet.Store(ts)
				if len(mgrs) == 0 || key == "" {
					grabErr.Store(errors.New("the turn resolved no browser for the wheel take"))
					return
				}
				if !mgrs[0].Live().TakeControl(ts, "human-viewer") {
					grabErr.Store(errors.New("the person could not take the wheel while the action runs"))
				}
			})
			if err, _ := grabErr.Load().(error); err != nil {
				return &tools.ToolResult{ForLLM: "browser_get_text: " + err.Error(), IsError: true}
			}
			return &tools.ToolResult{ForLLM: "browser_get_text done"}
		}}
	inst.Tools.Unregister("browser_get_text")
	inst.Tools.Register(stub)
	parityS022Allow(t, al, map[string]config.ToolPolicy{"browser_get_text": config.ToolPolicyAllow})

	// The gateway registers what gives the browser back when a person's
	// message arrives, and the loop calls that hook on every operator
	// prompt, also while a turn runs. A headless test has no gateway, so the
	// row registers the release itself for the tab set the stub recorded —
	// the piece of the wiring this row drives. The hook is process-wide, so
	// it is cleared again when the test ends.
	al.SetBrowserWheelReleaseHook(func(_ context.Context, _ string, _ ReleaseActor) {
		if ts, ok := tabSet.Load().(string); ok && ts != "" {
			for _, mgr := range al.BrowserManagers() {
				if mgr == nil {
					continue
				}
				_ = mgr.Live().ReleaseAllStoodDown()
			}
		}
	})
	t.Cleanup(func() { al.SetBrowserWheelReleaseHook(nil) })

	// The person's write: wait until the turn has sent at least two requests
	// to the model (several), snapshot the saved conversation, then write
	// through the same dispatch a chat message takes. The snapshot error and
	// the admission travel on one channel; the turn-side waits for the answer
	// in the transcript, so the channel is always ready by the time it is
	// read — a failed snapshot never dispatched the write.
	beforeErr := make(chan error, 1)
	var before []session.TranscriptEntry
	go func() {
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) && provider.CallCount() < 2 {
			time.Sleep(10 * time.Millisecond)
		}
		if provider.CallCount() < 2 {
			beforeErr <- errors.New("the turn never sent two requests to the model")
			return
		}
		entries, err := al.GetSessionStore().ReadTranscript(sid)
		if err != nil {
			beforeErr <- err
			return
		}
		before = entries
		// The write lands in the saved conversation at the moment it is sent:
		// the gateway's send path archives the person's entry at receipt (the
		// engine's own dispatch archives only non-webchat channels — its
		// documented channel split), and the message then joins the live turn
		// as steering. The test plays the caller's side of that contract;
		// the engine's mid-turn piece is what the row drives.
		entry := session.TranscriptEntry{
			ID:        fmt.Sprintf("person-%d", time.Now().UnixNano()),
			Role:      "user",
			AgentID:   testDefaultAgentID,
			Content:   personMsg,
			Timestamp: time.Now().UTC(),
		}
		if err := al.GetSessionStore().AppendTranscript(sid, entry); err != nil {
			beforeErr <- err
			return
		}
		if !al.dispatchSessionWorker(scope, carry(personMsg)) {
			beforeErr <- errors.New("the person's write was not admitted to the session")
			return
		}
		beforeErr <- nil
	}()

	// Turn A runs on, through the wheel hold and the write, to its end; the
	// write's answer arrives in the same conversation afterwards.
	require.True(t, al.dispatchSessionWorker(scope, carry(turnAText)),
		"turn A must be admitted to the session")
	answered := func() bool {
		entries, err := al.GetSessionStore().ReadTranscript(sid)
		if err != nil {
			return false
		}
		for _, e := range entries {
			if e.Role == "assistant" && strings.Contains(e.Content, "I read your message.") {
				return true
			}
		}
		return false
	}
	require.Eventually(t, answered, 30*time.Second, 50*time.Millisecond,
		"the person's message was read and answered in the same conversation")

	require.NoError(t, <-beforeErr, "the person's write must go through while the turn runs")

	after, err := al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err, "the row's conversation must be readable")

	// Turn A went to its end despite the wheel hold and the write.
	turnAEndIdx := -1
	for i, e := range after {
		if e.Role == "assistant" && strings.Contains(e.Content, "turn A finished its work") {
			turnAEndIdx = i
			break
		}
	}
	require.GreaterOrEqual(t, turnAEndIdx, 0,
		"the turn goes on to its end despite the wheel hold and the write")

	// Nothing already saved is changed, moved or removed: the snapshot from
	// the moment of the write is a byte-identical prefix, in the same order.
	require.NotNil(t, after)
	require.GreaterOrEqual(t, len(after), len(before),
		"the conversation only grows; before: %d entries, after: %d", len(before), len(after))
	for i := range before {
		require.Equal(t, parityS0497Line(before[i]), parityS0497Line(after[i]),
			"saved conversation entry %d changed (FR-049: nothing already sent is changed, moved or removed; nothing is inserted in between)", i)
	}

	// The person's message stands after everything saved before the write,
	// and the answer to it stands after the message.
	personIdx := -1
	for i, e := range after {
		if e.Role == "user" && strings.Contains(e.Content, personMsg) {
			personIdx = i
			break
		}
	}
	require.GreaterOrEqual(t, personIdx, len(before),
		"the person's message must stand after all messages saved before the write (FR-049); index %d, before %d entries",
		personIdx, len(before))
	require.Less(t, personIdx, len(after)-1,
		"the answer to the person stands after the person's message")

	// The person's write must not have broken the running action: the wheel
	// take itself succeeded.
	require.NoError(t, func() error {
		if err, _ := grabErr.Load().(error); err != nil {
			return err
		}
		return nil
	}(), "the person must take the wheel while the action runs; the turn must have resolved its browser")

	// The wheel is free: the hold is gone and no stand-down remains.
	ts, _ := tabSet.Load().(string)
	require.NotEmpty(t, ts, "the stub must have recorded the tab set")
	mgrs := al.BrowserManagers()
	require.NotEmpty(t, mgrs)
	require.False(t, mgrs[0].Live().IsControlled(ts),
		"the wheel is free after the person writes (S-049.7)")
	require.False(t, mgrs[0].Live().IsStoodDown(ts),
		"no stand-down remains on the set after the person writes (S-049.7)")
}
