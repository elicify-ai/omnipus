package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/require"
)

func (w *oneOriginWorld) start(t *testing.T, msg bus.InboundMessage) func() {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), oneOriginWait)
	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		_, _, err = w.al.processMessage(ctx, msg)
	}()
	t.Cleanup(func() { cancel(); oneOriginAwait(t, done, "turn shutdown") })
	return func() {
		oneOriginAwait(t, done, "turn completion")
		if err != nil {
			t.Fatal("the inbound message did not finish its turn")
		}
	}
}

func (w *oneOriginWorld) sawInput(t *testing.T, index int, text string) {
	t.Helper()
	w.model.mu.Lock()
	defer w.model.mu.Unlock()
	prompts := w.model.prompts[w.lead]
	require.Greater(t, len(prompts), index, "the post-input command must come from a subsequent model request")
	for _, msg := range prompts[index] {
		if strings.Contains(msg.Content, text) {
			return
		}
	}
	t.Fatal("the real turn did not consume the joining input before issuing the command")
}

func (w *oneOriginWorld) inbound(t *testing.T, matches func(bus.InboundMessage) bool) bus.InboundMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), oneOriginWait)
	defer cancel()
	for {
		select {
		case msg := <-w.bus.InboundChan():
			if matches(msg) {
				return msg
			}
		case <-ctx.Done():
			t.Fatal("the expected wake was not published")
			return bus.InboundMessage{}
		}
	}
}

func oneOriginJoinedHuman(t *testing.T, first, second string, wantFirst, wantSecond bool) {
	t.Helper()
	w := newOneOriginWorld(t, false)
	gate := oneOriginHold(t)
	w.observeModel(t, func(ctx context.Context, sid string, n int) error {
		if sid == w.lead && n == 1 {
			return gate.wait(ctx)
		}
		return nil
	})
	w.model.setScript(w.lead, []providers.LLMResponse{
		oneOriginProbe("before-join"),
		wu5Stop("The initial command finished."),
		oneOriginProbe("after-join"),
		wu5Stop("joined work finished"),
	})
	finish := w.start(t, w.input(t, first, "Start the command work."))
	oneOriginAwait(t, gate.entered, "model request after the first command")
	const joiningText = "While working, run the second command too."
	require.NoError(t, w.al.enqueueSteeringFromMessage(w.input(t, second, joiningText)))
	gate.open()
	finish()
	w.sawInput(t, 2, joiningText)
	oneOriginCheck(t, w.model.resultForCall(w.lead, "before-join"), wantFirst, first)
	origin := first
	if second == "web" {
		origin = second
	}
	oneOriginCheck(t, w.model.resultForCall(w.lead, "after-join"), wantSecond, origin)
}

func TestOneOrigin02WebKeepsLoginWhenDisabledConnectorJoins(t *testing.T) {
	oneOriginJoinedHuman(t, "web", oneOriginOff, true, true)
}

func TestOneOrigin03DisabledConnectorWithholdsAndNamesConnection(t *testing.T) {
	w := newOneOriginWorld(t, false)
	w.scriptProbe("web-control")
	w.run(t, w.input(t, "web", "Run the connected-program control."))
	oneOriginCheck(t, w.model.resultForCall(w.lead, "web-control"), true, "")
	w.scriptProbe("connector-command")
	w.run(t, w.input(t, oneOriginOff, "Run the same command from this chat."))
	oneOriginCheck(t, w.model.resultForCall(w.lead, "connector-command"), false, oneOriginOff)
}

func TestOneOrigin04IdleNoticeKeepsDisabledConnection(t *testing.T) {
	w := newOneOriginWorld(t, false)
	w.scriptProbe("before-notice")
	w.run(t, w.input(t, oneOriginOff, "Start and finish a command from this chat."))
	oneOriginCheck(t, w.model.resultForCall(w.lead, "before-notice"), false, oneOriginOff)
	require.Nil(t, w.al.liveTurnForSession(w.lead), "the command turn must finish before the notice")
	w.scriptProbe("after-notice")
	delivery, err := w.al.WakeSession(context.Background(), w.lead, "creator_notice", "disabled-chat-followup", "A saved job has an update.")
	require.NoError(t, err)
	require.Equal(t, steer.DeliveryWoke, delivery.Outcome)
	w.run(t, w.inbound(t, func(msg bus.InboundMessage) bool {
		return msg.Channel == "system" && msg.AsyncTranscriptSessionID == w.lead
	}))
	oneOriginCheck(t, w.model.resultForCall(w.lead, "after-notice"), false, oneOriginOff)
}

func TestOneOrigin13NewPersonMessageRecoversDamagedChatOrigin(t *testing.T) {
	w := newOneOriginWorld(t, false)
	w.scriptProbe("chat-before-damage")
	w.run(t, w.input(t, "web", "Check the connected-program login before the notice."))
	oneOriginCheck(t, w.model.resultForCall(w.lead, "chat-before-damage"), true, "")
	require.Nil(t, w.al.liveTurnForSession(w.lead), "the initial chat job must finish before disk damage")
	w.damageSavedChatOrigin(t)

	w.scriptProbe("chat-damaged-notice")
	delivery, err := w.al.WakeSession(context.Background(), w.lead, "creator_notice", "damaged-chat-followup", "A saved job has an update.")
	require.NoError(t, err)
	require.Equal(t, steer.DeliveryWoke, delivery.Outcome)
	w.run(t, w.inbound(t, func(msg bus.InboundMessage) bool {
		return msg.Channel == "system" && msg.AsyncTranscriptSessionID == w.lead
	}))
	t.Run("damaged_origin_notice", func(t *testing.T) {
		result := w.model.resultForCall(w.lead, "chat-damaged-notice")
		const damageNote = "Omnipus couldn't read who started this job, so this command ran without your logins. Start it again with a new message."
		if strings.Count(result, "ORIGIN_LOGIN::END") != 1 || strings.Contains(result, "ORIGIN_LOGIN:present:END") {
			t.Error("the notice must run the command and withhold the login")
		}
		if strings.Count(result, damageNote) != 1 {
			t.Error("the notice command must report unreadable saved origin before recovery")
		}
		if strings.Contains(result, oneOriginLogin) {
			t.Error("the invented login was printed")
		}
	})

	t.Run("new_person_message_recovers", func(t *testing.T) {
		require.Nil(t, w.al.liveTurnForSession(w.lead), "the damaged-origin job must finish before the fresh message")
		w.scriptProbe("chat-recovered-command")
		msg := w.input(t, "web", "Try the same command again as a new chat message.")
		require.Equal(t, w.lead, msg.SessionID, "recovery must target the damaged conversation, not a new one")
		w.run(t, msg)
		result := w.model.resultForCall(w.lead, "chat-recovered-command")
		oneOriginCheck(t, result, true, "")
		if strings.TrimSpace(result) != "ORIGIN_LOGIN:present:END" {
			t.Error("the fresh command should return only its login-presence receipt, without a note")
		}
	})
}

func (w *oneOriginWorld) damageSavedChatOrigin(t *testing.T) {
	t.Helper()
	store := w.al.GetSessionLifecycleStore()
	path := filepath.Join(store.Dir(), w.lead+".jsonl")
	lock := store.Lock(w.lead)
	lock.Lock()
	defer lock.Unlock()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	lines := bytes.Split(raw, []byte("\n"))
	id, err := json.Marshal(w.lead)
	require.NoError(t, err)
	for i := len(lines) - 1; i >= 0; i-- {
		var doc map[string]json.RawMessage
		if json.Unmarshal(lines[i], &doc) != nil || !bytes.Equal(doc["session_id"], id) || len(doc["state"]) == 0 {
			continue
		}
		// Damage only the origin slot of a real saved chat record. Keep the
		// journal, chat identity and admission state readable.
		doc["provenance"] = json.RawMessage(`["connector:"]`)
		lines[i], err = json.Marshal(doc)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, bytes.Join(lines, []byte("\n")), 0o600))
		return
	}
	t.Fatal("BLOCKED: no readable saved chat record to damage — required by one-origin case 13")
}

func TestOneOrigin05WebJoinAllowsNextCommand(t *testing.T) {
	oneOriginJoinedHuman(t, oneOriginOff, "web", false, true)
}

func TestOneOrigin10FirstConnectorDecidesRunningJob(t *testing.T) {
	t.Run("enabled_then_disabled", func(t *testing.T) { oneOriginJoinedHuman(t, oneOriginOn, oneOriginOff, true, true) })
	t.Run("disabled_then_enabled", func(t *testing.T) { oneOriginJoinedHuman(t, oneOriginOff, oneOriginOn, false, false) })
}

type oneOriginApprover struct{ questions atomic.Int32 }

func (a *oneOriginApprover) RequestApproval(context.Context, PolicyApprovalReq) (bool, string, bool) {
	a.questions.Add(1)
	return false, "the test does not answer approval prompts", false
}

func TestOneOrigin12AutoRunsWithoutQuestionOrLogin(t *testing.T) {
	w := newOneOriginWorld(t, true)
	approver := &oneOriginApprover{}
	w.al.SetToolApprover(approver)
	w.scriptProbe("auto-web-control")
	w.run(t, w.input(t, "web", "Check that the command can receive the login."))
	oneOriginCheck(t, w.model.resultForCall(w.lead, "auto-web-control"), true, "")
	w.scriptProbe("auto-disabled-chat")
	w.run(t, w.input(t, oneOriginOff, "Run the same command from this chat."))
	if got := approver.questions.Load(); got != 0 {
		t.Errorf("approval questions = %d, want 0", got)
	}
	oneOriginCheck(t, w.model.resultForCall(w.lead, "auto-disabled-chat"), false, oneOriginOff)
}

func (w *oneOriginWorld) helperID(t *testing.T, parent, call string) string {
	t.Helper()
	var response gen.DelegateSessionResponse
	if err := json.Unmarshal([]byte(w.model.resultForCall(parent, call)), &response); err != nil || response.SessionId == "" || response.SessionId == parent {
		t.Fatal("real delegate tool did not return a distinct helper session ID")
	}
	return response.SessionId
}

func (w *oneOriginWorld) installHelperScript(ctx context.Context, sid string, n int, responses ...providers.LLMResponse) error {
	if n != 0 {
		return nil
	}
	meta, err := w.al.GetSessionStore().GetMeta(sid)
	if err != nil || meta == nil || meta.ParentSessionID == "" {
		return fmt.Errorf("helper model request has no parent session: %w", err)
	}
	w.model.setScript(sid, responses)
	return ctx.Err()
}

func TestOneOrigin06EnabledConnectionReachesBothHelperLevels(t *testing.T) {
	w := newOneOriginWorld(t, false)
	w.observeModel(t, func(ctx context.Context, sid string, n int) error {
		if sid == w.lead || n != 0 {
			return nil
		}
		meta, err := w.al.GetSessionStore().GetMeta(sid)
		if err != nil || meta == nil || meta.ParentSessionID == "" {
			return fmt.Errorf("cannot identify helper level: %w", err)
		}
		script := []providers.LLMResponse{oneOriginProbe("helper-command")}
		if meta.ParentSessionID == w.lead {
			script = append(script, oneOriginDelegate("launch-nested"))
		}
		script = append(script, wu5Stop("helper finished"))
		return w.installHelperScript(ctx, sid, n, script...)
	})
	w.model.setScript(w.lead, []providers.LLMResponse{oneOriginProbe("lead-command"), oneOriginDelegate("launch-helper"), wu5Stop("delegated work")})
	w.run(t, w.input(t, oneOriginOn, "Run the command and delegate it down two levels."))
	joinGoalFixtureRuns(t, w.al)
	helper := w.helperID(t, w.lead, "launch-helper")
	nested := w.helperID(t, helper, "launch-nested")
	require.NotEqual(t, w.lead, nested)
	for _, row := range []struct{ name, sid, call string }{{"lead", w.lead, "lead-command"}, {"helper", helper, "helper-command"}, {"nested_helper", nested, "helper-command"}} {
		t.Run(row.name, func(t *testing.T) { oneOriginCheck(t, w.model.resultForCall(row.sid, row.call), true, "") })
	}
}

func TestOneOrigin07IdleLeadUsesReportingHelpersOrigin(t *testing.T) {
	w := newOneOriginWorld(t, false)
	helperGate := oneOriginHold(t)
	w.observeModel(t, func(ctx context.Context, sid string, n int) error {
		if sid == w.lead || n != 0 {
			return nil
		}
		if err := helperGate.wait(ctx); err != nil {
			return err
		}
		return w.installHelperScript(ctx, sid, n, oneOriginProbe("held-helper-command"), wu5Stop("The helper has finished the requested command."))
	})
	w.model.setScript(w.lead, []providers.LLMResponse{oneOriginDelegate("launch-held-helper"), wu5Stop("helper launched")})
	w.run(t, w.input(t, oneOriginOff, "Launch a helper from this chat."))
	helper := w.helperID(t, w.lead, "launch-held-helper")
	oneOriginAwait(t, helperGate.entered, "helper launched before the web turn")
	w.scriptProbe("later-web-command")
	w.run(t, w.input(t, "web", "Use the login in this separate web job."))
	oneOriginCheck(t, w.model.resultForCall(w.lead, "later-web-command"), true, "")
	require.Nil(t, w.al.liveTurnForSession(w.lead), "the intervening web turn has ended; the lead is idle")
	w.scriptProbe("wake-command")
	helperGate.open()
	wake := w.inbound(t, func(msg bus.InboundMessage) bool {
		return msg.Channel == "system" && msg.AsyncTranscriptSessionID == w.lead && strings.Contains(msg.Content, "The helper has finished the requested command.")
	})
	w.run(t, wake)
	joinGoalFixtureRuns(t, w.al)
	oneOriginCheck(t, w.model.resultForCall(helper, "held-helper-command"), false, oneOriginOff)
	oneOriginCheck(t, w.model.resultForCall(w.lead, "wake-command"), false, oneOriginOff)
}
