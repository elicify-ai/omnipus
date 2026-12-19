package agent

// #1931 T-08/T-19/T-25: spec FR-028, DS-4 4/4b/4c/4d/4e.
// Real admission/ledger/answer_request/turn/stop/bus. Script only the provider.
import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/addressing"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

const chat1931 = "tg-chat-42"

// Protect error-frame capture because a continuation is a detached real turn.
type connector1931Deps struct {
	publishingDeps
	mu     sync.Mutex
	errors []string
}

func (d *connector1931Deps) PublishSessionError(_ string, message string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.errors = append(d.errors, message)
}
func (d *connector1931Deps) errorFrames() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.errors...)
}

func bound1931Fixture(t *testing.T) (*addrFixture, *connector1931Deps) {
	t.Helper()
	f := boundConnFixture(t)
	home := f.al.GetConfig().Agents.Defaults.Home
	f.al.SetSessionMessagingStores(session.NewMessageInboxStore(filepath.Join(home, "session_messages")), session.NewLifecycleStore(filepath.Join(home, "session_lifecycle")))
	epochDir := filepath.Join(home, "1931-boot")
	require.NoError(t, os.MkdirAll(epochDir, 0o700))
	boot := session.NewBootEpochStore(epochDir)
	_, err := boot.Mint()
	require.NoError(t, err)
	f.al.SetBootEpochStore(boot)
	wireSteerCompletionDeps(t, f.al)
	d := &connector1931Deps{publishingDeps: publishingDeps{fakeAddressDeps: fakeAddressDeps{eligible: f.deps.eligible}}}
	f.al.SetAddressDeps(d)
	inst, ok := f.al.GetRegistry().GetAgent(addrReceiver)
	require.True(t, ok)
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{"send_message": config.ToolPolicyAllow, "answer_request": config.ToolPolicyAllow}})
	return f, d
}

func admit1931Connector(t *testing.T, f *addrFixture, chat, sender, text string) bus.InboundMessage {
	t.Helper()
	msg := connMsg(chat, text)
	msg.Channel = connInst // Same as BaseChannel.Name in production: instance key.
	msg.Sender.CanonicalID = sender
	msg.Sender.PlatformID = strings.TrimPrefix(sender, "telegram:")
	refusal, err := f.al.admitBoundConnectorInput(&msg)
	require.NoError(t, err)
	require.Empty(t, refusal)
	require.NotEmpty(t, msg.TranscriptEntryID)
	return msg
}

func captures1931(t *testing.T, f *addrFixture, sid string) map[string]addressing.Capture {
	t.Helper()
	path := filepath.Join(f.al.GetSessionStore().BaseDir(), sid, "requests.jsonl")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]addressing.Capture{}
	}
	require.NoError(t, err)
	out := map[string]addressing.Capture{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var c addressing.Capture
		require.NoError(t, json.Unmarshal([]byte(line), &c), "every normal ledger line must parse")
		out[c.RequestID] = c
	}
	return out
}

// First provider call uses the existing stop-redirect cancellation fixture.
// The next call answers ONLY the id in the instruction's actual model envelope;
// it does not manufacture an id or bypass the real answer_request tool.
type connector1931Provider struct {
	hold      *r1CompletionProvider
	mu        sync.Mutex
	requests  [][]providers.Message
	answer    bool
	requestID string
	offered   bool
}

func (p *connector1931Provider) GetDefaultModel() string { return "connector-1931-script" }
func (p *connector1931Provider) Chat(ctx context.Context, messages []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	index := len(p.requests)
	p.requests = append(p.requests, append([]providers.Message(nil), messages...))
	p.mu.Unlock()
	if index == 0 {
		return p.hold.Chat(ctx, messages, defs, model, opts)
	}
	if index == 1 && p.answer {
		id := ""
		for _, m := range messages {
			if m.Role == "user" && strings.Contains(m.Content, instruction1931) {
				match := regexp.MustCompile(`request_id="([^"]+)"`).FindStringSubmatch(m.Content)
				if len(match) == 2 {
					id = match[1]
				}
			}
		}
		offered := false
		for _, d := range defs {
			if d.Function.Name == "answer_request" {
				offered = true
			}
		}
		p.mu.Lock()
		p.requestID = id
		p.offered = offered
		p.mu.Unlock()
		if id != "" {
			return &providers.LLMResponse{FinishReason: "tool_calls", ToolCalls: []providers.ToolCall{{ID: "answer-1931", Name: "answer_request", Arguments: map[string]any{"request_id": id, "text": answer1931}}}}, nil
		}
		// Today's missing capture has no new id: finish so the test can fail
		// on the missing capture assertion, rather than timing out a provider.
		return &providers.LLMResponse{Content: "no request id was admitted", FinishReason: "stop"}, nil
	}
	return &providers.LLMResponse{Content: "closing text must not be sent", FinishReason: "stop"}, nil
}
func (p *connector1931Provider) snapshot() ([][]providers.Message, string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([][]providers.Message(nil), p.requests...), p.requestID, p.offered
}

func running1931Main(t *testing.T, f *addrFixture, answer bool) (*connector1931Provider, bus.InboundMessage, <-chan error) {
	t.Helper()
	first := admit1931Connector(t, f, chat1931, "telegram:42", "Draft the full rollout plan.")
	p := &connector1931Provider{answer: answer, hold: &r1CompletionProvider{answers: []string{"cancelled initial answer"}, entered: make(chan int, 1), release: []chan struct{}{make(chan struct{})}}}
	inst, ok := f.al.GetRegistry().GetAgent(addrReceiver)
	require.True(t, ok)
	inst.Provider = p
	done := make(chan error, 1)
	go func() { _, _, err := f.al.processMessage(context.Background(), first); done <- err; close(done) }()
	t.Cleanup(func() {
		p.hold.openAll()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("initial bound Main turn did not join")
		}
	})
	r1AwaitProvider(t, p.hold, 0)
	require.NotNil(t, f.al.activeTurnForCancel(first.SessionID, CancelScope{SessionID: first.SessionID, TurnOnly: true}), "SETUP: bound Main turn is running")
	require.Equal(t, first.SessionID, f.al.resolveSessionIDByChannelChat(connInst, chat1931), "SETUP: channel-control boundary resolves the real Main")
	return p, first, done
}

func redirected1931Capture(t *testing.T, f *addrFixture, sid string, earlierIDs ...string) addressing.Capture {
	t.Helper()
	all := captures1931(t, f, sid)
	// Exclude only the known setup ids, never a route field under test. That
	// way an extra/wrong capture for chat 77 cannot hide behind the fixture.
	for _, id := range earlierIDs {
		delete(all, id)
	}
	require.Len(t, all, 1, "FR-028: redirect must admit exactly one NEW capture; a plain continuation is not a captured request")
	var c addressing.Capture
	for _, v := range all {
		c = v
	}
	pair := addressing.Pair{WorkspaceID: addrWS, AgentID: addrReceiver}
	require.Equal(t, pair, c.Receiver)
	require.Equal(t, sid, c.ReceiverSessionID)
	require.Equal(t, addressing.SourceConnector, c.Source.Kind)
	require.Equal(t, pair, c.Source.Owner)
	require.Equal(t, sid, c.Source.SessionID)
	require.Equal(t, connInst, c.Source.InstanceID)
	require.Equal(t, chat1931, c.Source.ChatID)
	require.Equal(t, "telegram:42", c.Sender.CanonicalID)
	require.Empty(t, c.Sender.DisplayName, "FR-028(d): control does not carry a display name")
	require.True(t, c.Delivered, "FR-028: real turn admission marks this request delivered")
	require.False(t, c.Discarded, "successfully started instruction remains answerable")
	require.Empty(t, c.Source.PlatformMessageID, "accepted control interface limit, FR-028(d)")
	entries, err := f.al.GetSessionStore().ReadTranscript(sid)
	require.NoError(t, err)
	var matches []session.TranscriptEntry
	for _, e := range entries {
		if e.Role == "user" && e.Content == instruction1931 {
			matches = append(matches, e)
		}
	}
	require.Len(t, matches, 1, "raw instruction appears once, no double transcript write")
	require.Equal(t, c.RequestID, matches[0].ID)
	return c
}

// Observe the tracker, never call its shutdown-only Wait (which closes intake).
func await1931Requests(t *testing.T, al *AgentLoop) {
	t.Helper()
	require.Eventually(t, func() bool {
		al.activeRequests.mu.Lock()
		defer al.activeRequests.mu.Unlock()
		return al.activeRequests.active == 0
	}, 10*time.Second, 10*time.Millisecond, "all continuation and provider work must join without closing intake")
}

func run1931ConnectorRedirect(t *testing.T, f *addrFixture, p *connector1931Provider, first bus.InboundMessage, done <-chan error) {
	t.Helper()
	require.NoError(t, f.al.RequestRedirectByChannelChat(context.Background(), connInst, chat1931, "telegram:42", instruction1931))
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("FR-028: bound Main's original turn did not stop")
	}
	await1931Requests(t, f.al)
	joinGoalFixtureRuns(t, f.al)
	requests, _, _ := p.snapshot()
	require.GreaterOrEqual(t, len(requests), 2, "one continued turn must reach the real provider")
}

func assert1931AddressedAnswer(t *testing.T, f *addrFixture, d *connector1931Deps, p *connector1931Provider, c addressing.Capture) {
	t.Helper()
	requests, id, offered := p.snapshot()
	require.Equal(t, c.RequestID, id, "continued turn must read the redirect's new envelope id")
	require.True(t, offered, "real answer_request tool must be offered")
	require.Len(t, requests, 3, "initial turn, continuation tool call, continuation closing text")
	require.Equal(t, 1, stopRedirectUserCopies(requests[1], instruction1931))
	toolResults := 0
	for _, m := range requests[2] {
		if m.Role == "tool" && m.ToolCallID == "answer-1931" {
			toolResults++
			require.Contains(t, m.Content, "accepted", "real answer_request must succeed")
		}
	}
	require.Equal(t, 1, toolResults)
	out, ok := addrDrainOutbound(f.bus)
	require.True(t, ok)
	require.Equal(t, [3]string{connInst, chat1931, c.ReceiverSessionID}, [3]string{out.Channel, out.ChatID, out.SessionID})
	require.Equal(t, answer1931, out.Content)
	require.NotNil(t, out.Return)
	require.Equal(t, c.RequestID, out.Return.RequestID)
	other, more := addrDrainOutbound(f.bus)
	require.False(t, more, "exactly one outbound total; no closing send or other chat: %+v", other)
	require.Empty(t, d.errorFrames(), "successful addressed answer must not trigger a Main default-send refusal")
}

func TestRedirect1931_MainChatTypedInConnectorIsAnsweredThroughItsCapturedRequest(t *testing.T) { // T-08.
	t.Run("answered", func(t *testing.T) {
		f, d := bound1931Fixture(t)
		p, first, done := running1931Main(t, f, true)
		run1931ConnectorRedirect(t, f, p, first, done)
		c := redirected1931Capture(t, f, first.SessionID, first.TranscriptEntryID)
		assert1931AddressedAnswer(t, f, d, p, c)
	})
	t.Run("plain_only", func(t *testing.T) {
		f, d := bound1931Fixture(t)
		p, first, done := running1931Main(t, f, false)
		run1931ConnectorRedirect(t, f, p, first, done)
		out, ok := addrDrainOutbound(f.bus)
		require.False(t, ok, "plain Main answer reaches no connector: %+v", out)
		frames := d.errorFrames()
		require.Len(t, frames, 1)
		require.Contains(t, frames[0], "Not sent to "+connInst)
		note, ok := addrDrainInbound(t, f.bus)
		require.True(t, ok)
		require.Equal(t, "1", note.Metadata["reply_refusal_note"])
		require.Equal(t, first.SessionID, note.SessionID)
		require.Equal(t, "webchat", note.Channel)
		// CA 7 Dec 23:09Z (coordination bbc85f4e): a normal plain-text
		// end owes this captured request exactly one reminder after the note.
		c := redirected1931Capture(t, f, first.SessionID, first.TranscriptEntryID)
		reminder, reminded := addrDrainInbound(t, f.bus)
		require.True(t, reminded, "#1931 plain_only: one still-unanswered reminder follows the refusal note")
		require.Equal(t, first.SessionID, reminder.SessionID, "#1931 plain_only: the reminder addresses the same session")
		require.Equal(t, "1", reminder.Metadata["request_reminder"], "#1931 plain_only: the second inbound is a request reminder")
		require.Contains(t, reminder.Content, "still unanswered", "#1931 plain_only: the reminder says the request is still unanswered")
		require.Contains(t, reminder.Content, c.RequestID, "#1931 plain_only: the reminder names the redirected request, not the earlier request")
		_, extra := addrDrainInbound(t, f.bus)
		require.False(t, extra, "#1931 plain_only: exactly one reminder after the refusal note, then no further inbound")
	})
	for _, change := range []string{"unbound", "rebound_new_main", "rebound_existing_main"} {
		t.Run("binding_change_"+change, func(t *testing.T) { test1931BindingChange(t, change) })
	}
}

func fileTree1931(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	require.NoError(t, filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[path] = string(raw)
		return nil
	}))
	return out
}

func test1931BindingChange(t *testing.T, change string) {
	t.Helper()
	f, _ := bound1931Fixture(t)
	m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
	require.NoError(t, err)
	const otherAgent = "other-member-1931"
	// Change the agent within the same workspace. That isolates the pinned-Main
	// check from the separate workspace-immutability guard: old admission must
	// not appear safe just because an unrelated guard refused later.
	f.deps.eligible[addrWS+"/"+otherAgent] = true
	n, err := session.MainSessionID(addrWS, otherAgent)
	require.NoError(t, err)
	if change == "rebound_existing_main" {
		_, err = f.al.GetSessionStore().GetOrCreateMainSession(addrWS, otherAgent)
		require.NoError(t, err)
	}
	msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
	require.NoError(t, err)
	before := fileTree1931(t, f.al.GetSessionStore().BaseDir())
	cfg := *f.al.GetConfig()
	cfg.Channels = map[string]config.ChannelInstanceConfig{}
	if change != "unbound" {
		cfg.Channels[connInst] = config.ChannelInstanceConfig{WorkspaceID: addrWS, Identity: &config.ChannelIdentity{Kind: config.ChannelIdentityKindAgent, ID: otherAgent}}
	}
	f.al.SwapConfig(&cfg)
	p := provider1931(t, f.al, "must not run")
	p.openAll()
	f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
	await1931Requests(t, f.al)
	require.Empty(t, p.Requests(), "FR-028(a): binding changed after route selection; admission must refuse BEFORE provider/any write")
	require.Equal(t, before, fileTree1931(t, f.al.GetSessionStore().BaseDir()), "M and N must remain byte-identical")
	if change != "rebound_existing_main" {
		_, err := os.Stat(filepath.Join(f.al.GetSessionStore().BaseDir(), n))
		require.True(t, errors.Is(err, os.ErrNotExist), "rebind must not create N")
	}
	out, ok := addrDrainOutbound(f.bus)
	require.True(t, ok)
	assert1931Notice(t, out, m.ID)
	for _, leak := range []string{"connector intake", "request_id=", addrWS, addrReceiver, otherAgent} {
		require.NotContains(t, out.Content, leak, "curated notice must not leak diagnostics")
	}
	require.Contains(t, out.Content, "This conversation can't be handled right now.")
	extra, more := addrDrainOutbound(f.bus)
	require.False(t, more, "only the one curated not-applied notice: %+v", extra)
}

func assert1931Notice(t *testing.T, out bus.OutboundMessage, sid string) {
	t.Helper()
	require.Equal(t, [3]string{connInst, chat1931, sid}, [3]string{out.Channel, out.ChatID, out.SessionID})
	require.Contains(t, out.Content, "Redirect was not applied")
	require.Contains(t, out.Content, instruction1931)
	require.NotContains(t, out.Content, "request_id=", "must quote raw instruction, never model envelope")
}

func TestRedirect1931_MainConnectorRedirectCannotAnswerAnotherChat(t *testing.T) { // T-19.
	f, d := bound1931Fixture(t)
	earlier := admit1931Connector(t, f, "tg-chat-77", "telegram:77", "Earlier question from a different sender.")
	p, first, done := running1931Main(t, f, true)
	require.Equal(t, earlier.SessionID, first.SessionID, "two distinct senders share Main")
	run1931ConnectorRedirect(t, f, p, first, done)
	c := redirected1931Capture(t, f, first.SessionID, first.TranscriptEntryID, earlier.TranscriptEntryID)
	assert1931AddressedAnswer(t, f, d, p, c)
	_, err := f.r.Reply(context.Background(), f.replyReq(first.SessionID, "unknown-request-1931"))
	require.EqualError(t, err, "no such request is waiting for an answer from you in this conversation")
	out, ok := addrDrainOutbound(f.bus)
	require.False(t, ok, "unknown id cannot publish: %+v", out)
}

func TestRedirect1931_MainConnectorRedirectNotStartedIsWithdrawn(t *testing.T) { // T-25.
	for _, variant := range []string{"withdrawn", "withdraw_fails"} {
		t.Run(variant, func(t *testing.T) {
			f, _ := bound1931Fixture(t)
			m, err := f.al.GetSessionStore().GetOrCreateMainSession(addrWS, addrReceiver)
			require.NoError(t, err)
			ledgerPath := filepath.Join(f.al.GetSessionStore().BaseDir(), m.ID, "requests.jsonl")
			if variant == "withdraw_fails" {
				require.NoError(t, os.WriteFile(ledgerPath, []byte("unreadable line\n"), 0o600))
			}
			logPath := filepath.Join(t.TempDir(), "withdraw.jsonl")
			require.NoError(t, logger.EnableFileLogging(logPath))
			t.Cleanup(logger.DisableFileLogging)
			msg, err := f.al.ordinaryRedirectMessage(m.ID, instruction1931, "telegram:42", connInst, chat1931)
			require.NoError(t, err)
			p := provider1931(t, f.al, "must not run")
			f.al.stopActiveRequestIntake()
			f.al.continueOrdinaryAfterStop(context.Background(), msg, time.Second)
			require.Empty(t, p.Requests())
			entries, err := f.al.GetSessionStore().ReadTranscript(m.ID)
			require.NoError(t, err)
			var instructions []session.TranscriptEntry
			for _, e := range entries {
				if e.Role == "user" && e.Content == instruction1931 {
					instructions = append(instructions, e)
				}
			}
			require.Len(t, instructions, 1, "FR-028(a3): capture and raw instruction exist even though the turn could not start")
			id := instructions[0].ID
			out, ok := addrDrainOutbound(f.bus)
			require.True(t, ok)
			assert1931Notice(t, out, m.ID)
			require.Contains(t, out.Content, "the instruction could not be started", "FR-028(a4): only the curated start refusal is shown")
			require.NotContains(t, out.Content, m.ID, "diagnostic Main identity stays in logs, not the notice")
			extraNotice, extraSent := addrDrainOutbound(f.bus)
			require.False(t, extraSent, "only the not-applied notice is published: %+v", extraNotice)
			if variant == "withdraw_fails" {
				raw, readErr := os.ReadFile(ledgerPath)
				require.NoError(t, readErr)
				lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
				require.Len(t, lines, 2)
				require.Equal(t, "unreadable line", lines[0])
				var captured addressing.Capture
				require.NoError(t, json.Unmarshal([]byte(lines[1]), &captured))
				require.Equal(t, id, captured.RequestID)
				require.Contains(t, out.Content, "could not be withdrawn")
				require.Contains(t, out.Content, "answer may still arrive")
				logRaw, logReadErr := os.ReadFile(logPath)
				require.NoError(t, logReadErr)
				found := false
				for _, line := range strings.Split(strings.TrimSpace(string(logRaw)), "\n") {
					var event map[string]any
					require.NoError(t, json.Unmarshal([]byte(line), &event))
					if event["level"] == "error" && strings.Contains(line, m.ID) && strings.Contains(line, id) {
						found = true
					}
				}
				require.True(t, found, "withdrawal error log must name both Main and request id: %s", logRaw)
				return
			}
			all := captures1931(t, f, m.ID)
			require.Len(t, all, 1)
			require.Contains(t, all, id)
			require.True(t, all[id].Discarded)
			_, err = f.al.RequestLedger().Resolve(m.ID, addressing.Pair{WorkspaceID: addrWS, AgentID: addrReceiver}, id)
			require.ErrorIs(t, err, addressing.ErrDiscarded)
			_, err = f.r.Reply(context.Background(), f.replyReq(m.ID, id))
			require.EqualError(t, err, "that request was discarded before it was delivered and can no longer be answered")
			extra, sent := addrDrainOutbound(f.bus)
			require.False(t, sent, "discarded request sends nothing: %+v", extra)
			second := admit1931Connector(t, f, chat1931, "telegram:42", instruction1931)
			require.NotEqual(t, id, second.TranscriptEntryID)
			_, err = f.al.RequestLedger().Resolve(m.ID, addressing.Pair{WorkspaceID: addrWS, AgentID: addrReceiver}, second.TranscriptEntryID)
			require.NoError(t, err)
			_, err = f.al.RequestLedger().Resolve(m.ID, addressing.Pair{WorkspaceID: addrWS, AgentID: addrReceiver}, id)
			require.ErrorIs(t, err, addressing.ErrDiscarded)
		})
	}
}
