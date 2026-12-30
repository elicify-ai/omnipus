package gateway

// held_step_status_test.go — what a person sees for a browser step that was held
// back or stopped, followed the whole way for one call id: the real tool in a
// real turn, the saved step, the live tool_call_result frame and the frame a
// reload of the chat builds from the saved conversation.
//
//   - held because a person drives the browser, or because another agent has it:
//     "cancelled", never "success" or "error";
//   - ended by a person's Stop (a card that waits, the next step of
//     browser_steps): "cancelled";
//   - a real error stays "error" and a real success stays "success", also with
//     Stop right after it; a card's time limit and a shutdown are not
//     "cancelled";
//   - the answer the agent gets is unchanged, word for word.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

const (
	heldWirePersonReason = "a person is driving the browser, so nothing was done. They have not given it back. " +
		"Open a tab of your own with browser_open_tab to go on, or wait for the person's message."
	heldWirePersonResult = `browser_click: {"deferred":true,"gate":"browser_control","reason":"` + heldWirePersonReason + `"}`
	// The third refusal of a turn also tells the agent that no more will be tried.
	heldWireThirdNote = "\n\nThis was the third refusal in this turn; the same calls are now refused without being tried. " +
		"The person has not given it back. Only a new chat message from them gives it back; " +
		"notes from Omnipus at the end of the conversation are not one. " +
		"Open a tab of your own with browser_open_tab to go on, or say in your reply what you are waiting for: " +
		"the person's next message gives the browser back."
	// What the agent is told instead of another try.
	heldWireStopTrying  = "This was refused three times in this turn already; do not repeat it."
	heldWireLeaseResult = `browser_click: {"deferred":true,"reason":"another turn (jim) is currently driving this browser tab ` +
		`and did not finish within the wait budget — retry this call"}`
)

var heldWireTools = []string{"browser_navigate", "browser_click", "browser_type", "browser_wait", "browser_steps"}

type heldWire struct {
	al       *agent.AgentLoop
	bus      *bus.MessageBus
	handler  *WSHandler
	conn     *wsConn
	provider *testutil.ScenarioProvider
	sid      string
	turnEnd  chan struct{}
	frames   []map[string]any
}

// heldWireFenced is a browser tool's own answer as the agent and the chat get
// it: whole and unchanged inside the mark for page content.
func heldWireFenced(answer string) string {
	return "[UNTRUSTED_CONTENT]\n" + answer + "\n[/UNTRUSTED_CONTENT]"
}

// heldWireChrome finds a real Chrome: the named one, else one on PATH, else the
// managed download the shipped browser uses. These rows fail rather than skip,
// except on linux/arm64, where no Chrome exists; the job "Real-Chrome tests
// outside pkg/tools/browser" is where each of them has to pass by name.
func heldWireChrome(t *testing.T) string {
	t.Helper()
	if path, declared := os.LookupEnv("OMNIPUS_BROWSER_TEST_CHROME"); declared {
		require.True(t, filepath.IsAbs(path), "OMNIPUS_BROWSER_TEST_CHROME must be an absolute path")
		return path
	}
	for _, name := range []string{"chromium-browser", "chromium", "google-chrome", "google-chrome-stable"} {
		path, err := exec.LookPath(name)
		if err == nil && exec.Command(path, "--version").Run() == nil {
			return path
		}
	}
	path, err := browser.EnsureChromium(context.Background(), filepath.Join(t.TempDir(), "chrome"))
	if err != nil {
		browserpages.SkipIfLinuxArm64HasNoChrome(t)
	}
	require.NoError(t, err, "a real Chrome is needed")
	return path
}

// newHeldWire builds a real loop with the shipped browser tools on a real
// Chrome, one web chat, and a connection bound to that chat.
func newHeldWire(t *testing.T, provider *testutil.ScenarioProvider, answerLimitSeconds int) *heldWire {
	t.Helper()
	chrome := heldWireChrome(t)
	evaluateOn := true
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				DefaultModel:      config.DefaultModel{Model: "scripted-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			List: []config.AgentConfig{{ID: "mia", Name: "Mia", Model: &config.AgentModelConfig{Primary: "scripted-model"}}},
		},
		Sandbox: config.OmnipusSandboxConfig{
			AutoApprove:            true,
			BrowserEvaluateEnabled: &evaluateOn,
			SSRF:                   config.OmnipusSSRFConfig{AllowInternal: []string{"127.0.0.1", "localhost", "c.localhost"}},
		},
	}
	cfg.Sandbox.ToolPolicies = config.DefaultConfig().Sandbox.ToolPolicies
	cfg.Tools.Browser.Enabled = true
	cfg.Tools.Browser.ExecPath = chrome
	cfg.Tools.Browser.TrustPathChrome = true
	cfg.Tools.Browser.ProfileDir = t.TempDir()
	cfg.Tools.Browser.PageTimeoutSec = 20
	cfg.Tools.Browser.LeaseWaitSec = 1
	if answerLimitSeconds > 0 {
		cfg.Gateway.ToolApprovalTimeout = answerLimitSeconds
	}

	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, cfg, msgBus, provider)
	// The other agent that holds the tab is on the workspace team too.
	seedTestWorkspaceMembershipForIDs(t, []string{"jim"})
	home := config.OmnipusHomeDir()
	store := credentials.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x39}, 32)))
	t.Cleanup(store.Close)
	al.WireSysagentDeps(&systools.Deps{Home: home, GetCfg: al.GetConfig, CredStore: store})
	offerToolLevels(al.GetConfig(), heldWireTools...)
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	policies := map[string]config.ToolPolicy{}
	for _, name := range heldWireTools {
		policies[name] = config.ToolPolicyAllow
	}
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: policies})

	w := &heldWire{
		al: al, bus: msgBus, provider: provider,
		handler: &WSHandler{hubs: newHubRegistry("held-step"), agentLoop: al},
		conn:    &wsConn{sendCh: make(chan []byte, 1024), doneCh: make(chan struct{})},
		turnEnd: make(chan struct{}, 8),
	}
	w.sid = chatLinksWebSession(t, al).ID
	_, bound := w.handler.hubs.getOrCreate(w.sid).bindLive(w.conn)
	require.True(t, bound, "bind the chat's connection")
	al.SetEventSyncTap(func(evt agent.Event) {
		w.handler.hubSyncTap(evt)
		if evt.Kind == agent.EventKindTurnEnd {
			select {
			case w.turnEnd <- struct{}{}:
			default:
			}
		}
	})
	chatLinksRun(t, al)
	return w
}

// say sends a person's message in the web chat.
func (w *heldWire) say(t *testing.T, content string) {
	t.Helper()
	require.NoError(t, w.al.GetSessionStore().AppendTranscriptStrict(w.sid, session.TranscriptEntry{
		ID: "held-user", Role: "user", AgentID: "mia", Content: content, Timestamp: time.Now().UTC(),
	}))
	require.NoError(t, w.bus.PublishInbound(context.Background(), bus.InboundMessage{
		Channel: "webchat", ChatID: "chat-held", SessionID: w.sid,
		SessionKey:    "agent:mia:session:" + w.sid,
		GatewayUserID: "chat-links-owner", UserInitiated: true, OperatorPrompt: true,
		Sender:  bus.SenderInfo{CanonicalID: "human:chat-links-owner"},
		Content: content,
	}))
}

func (w *heldWire) waitTurnEnd(t *testing.T) {
	t.Helper()
	select {
	case <-w.turnEnd:
	case <-time.After(60 * time.Second):
		t.Fatal("the turn did not end")
	}
}

// stop is the person's Stop for this chat. It returns whether it was accepted;
// it is safe to call from a page handler or a tool hook, and gives up rather
// than hanging the turn it is called from.
func (w *heldWire) stop() bool {
	done := make(chan bool, 1)
	go func() {
		res, err := w.al.StopSession(context.Background(), agent.StopRequest{
			SessionID: w.sid, Channel: "web",
			By: steer.Principal{Kind: steer.PrincipalKindHuman, ID: "chat-links-owner"},
		})
		done <- err == nil && res.RootErr == nil
	}()
	select {
	case accepted := <-done:
		return accepted
	case <-time.After(20 * time.Second):
		return false
	}
}

func (w *heldWire) browser(t *testing.T) (*browser.BrowserManager, string) {
	t.Helper()
	key, err := browser.ParseBrowsingKeyString("ws:" + testHarnessWorkspaceMembershipID)
	require.NoError(t, err)
	mgr, err := w.al.BrowserManagerForKey(context.Background(), key)
	require.NoError(t, err)
	return mgr, key.String() + "/session:" + w.sid
}

func (w *heldWire) takeWheel(t *testing.T) {
	t.Helper()
	mgr, tabSet := w.browser(t)
	require.True(t, mgr.Live().TakeControl(tabSet, "person"), "the person takes the browser")
	t.Cleanup(func() { mgr.Live().ReleaseStoodDown(tabSet) })
}

// saved is the one saved step of callID, once it has left "pending".
func (w *heldWire) saved(t *testing.T, callID string) session.ToolCall {
	t.Helper()
	var got []session.ToolCall
	require.Eventuallyf(t, func() bool {
		entries, err := w.al.GetSessionStore().ReadTranscript(w.sid)
		if err != nil {
			return false
		}
		got = got[:0]
		for _, e := range entries {
			for _, tc := range e.ToolCalls {
				if string(tc.ID) == callID {
					got = append(got, tc)
				}
			}
		}
		return len(got) > 0 && got[len(got)-1].Status != "pending" && got[len(got)-1].Status != "running"
	}, 10*time.Second, 20*time.Millisecond, "the conversation must hold a finished step %s", callID)
	require.Len(t, got, 1, "step %s must be saved exactly once", callID)
	return got[0]
}

// live is the one tool_call_result frame the chat got for callID.
func (w *heldWire) live(t *testing.T, callID string) map[string]any {
	t.Helper()
	var got []map[string]any
	require.Eventuallyf(t, func() bool {
		for drained := false; !drained; {
			select {
			case raw := <-w.conn.sendCh:
				var f map[string]any
				if json.Unmarshal(raw, &f) == nil {
					w.frames = append(w.frames, f)
				}
			default:
				drained = true
			}
		}
		got = heldWireResultFrames(w.frames, callID)
		return len(got) > 0
	}, 10*time.Second, 20*time.Millisecond, "the chat must get a live result for %s", callID)
	require.Len(t, got, 1, "exactly one live result for %s", callID)
	return got[0]
}

// reload is the tool_call_result frame a reload builds from the saved chat.
func (w *heldWire) reload(t *testing.T, callID string) map[string]any {
	t.Helper()
	entries, err := w.al.GetSessionStore().ReadTranscript(w.sid)
	require.NoError(t, err)
	var frames []map[string]any
	_, err = streamReplay(context.Background(), w.sid, entries, computeReplayStats(entries), func(frame any) error {
		raw, merr := json.Marshal(frame)
		if merr != nil {
			return merr
		}
		var f map[string]any
		if uerr := json.Unmarshal(raw, &f); uerr != nil {
			return uerr
		}
		frames = append(frames, f)
		return nil
	}, nil, nil, nil, nil)
	require.NoError(t, err)
	got := heldWireResultFrames(frames, callID)
	require.Len(t, got, 1, "exactly one reloaded result for %s", callID)
	return got[0]
}

func heldWireResultFrames(frames []map[string]any, callID string) []map[string]any {
	var out []map[string]any
	for _, f := range frames {
		if f["type"] == "tool_call_result" && f["call_id"] == callID {
			out = append(out, f)
		}
	}
	return out
}

// answer is what the agent was given for callID, from the requests to the model.
func (w *heldWire) answer(t *testing.T, callID string) string {
	t.Helper()
	for _, request := range w.provider.AllRequests() {
		for _, m := range request {
			if m.Role == "tool" && m.ToolCallID == callID {
				return m.Content
			}
		}
	}
	t.Fatalf("the agent never got an answer for %s", callID)
	return ""
}

// requireStatus asserts the saved step, the live frame and the reloaded frame of
// one call all say want, and returns the saved step.
func (w *heldWire) requireStatus(t *testing.T, callID, tool, want string) session.ToolCall {
	t.Helper()
	saved := w.saved(t, callID)
	live := w.live(t, callID)
	reload := w.reload(t, callID)
	assert.Equal(t, tool, saved.Tool)
	assert.Equal(t, want, saved.Status, "saved step %s", callID)
	assert.Equal(t, want, live["status"], "live result of %s", callID)
	assert.Equal(t, want, reload["status"], "result of %s after a reload", callID)
	starts, startAt, resultAt := 0, 0, 0
	for i, f := range w.frames {
		if f["call_id"] != callID {
			continue
		}
		switch f["type"] {
		case "tool_call_start":
			starts, startAt = starts+1, i
		case "tool_call_result":
			resultAt = i
		}
	}
	assert.Equal(t, 1, starts, "exactly one live start for %s", callID)
	assert.Less(t, startAt, resultAt, "the live start of %s comes before its result", callID)
	if want != "error" {
		assert.Nil(t, live["error"], "no error text on the live result of %s", callID)
		assert.Nil(t, reload["error"], "no error text on %s after a reload", callID)
	}
	if want == "cancelled" {
		assert.Empty(t, saved.Error, "a cancelled step keeps its answer as a result")
	}
	return saved
}

func heldWireCall(id, name, argsJSON string) []providers.ToolCall {
	fc := providers.FunctionCall{Name: name, Arguments: argsJSON}
	return []providers.ToolCall{{ID: id, Function: &fc}}
}

func heldWireClicks(prefix string) *testutil.ScenarioProvider {
	p := testutil.NewScenario()
	for i := 1; i <= 4; i++ {
		p.WithToolCalls(heldWireCall(fmt.Sprintf("%s-%d", prefix, i), "browser_click",
			fmt.Sprintf(`{"selector":"#btn%d"}`, i)))
	}
	return p.WithText("done")
}

// ---------------------------------------------------------------------------
// Held because a person drives, or because another agent has the browser.
// ---------------------------------------------------------------------------

// Three steps held by the person read "cancelled" everywhere, each answer
// unchanged; the fourth is refused without being tried, so only these count.
func TestHeldStepWire_PersonDriving_HeldStepsReadCancelled(t *testing.T) {
	w := newHeldWire(t, heldWireClicks("person"), 0)
	w.takeWheel(t)
	w.say(t, "click four things")
	w.waitTurnEnd(t)

	for i, plain := range []string{heldWirePersonResult, heldWirePersonResult, heldWirePersonResult + heldWireThirdNote} {
		want := heldWireFenced(plain)
		callID := fmt.Sprintf("person-%d", i+1)
		assert.Equal(t, want, w.answer(t, callID), "the agent's answer stays word for word")
		saved := w.requireStatus(t, callID, "browser_click", "cancelled")
		require.NotNil(t, saved.Result)
		assert.Equal(t, want, saved.Result["text"])
		assert.Equal(t, want, w.live(t, callID)["result"])
	}
	assert.Contains(t, w.answer(t, "person-4"), "This was refused three times",
		"the person's holds are counted: the fourth is not tried")
}

// Four steps in a row that gave up waiting for another agent read "cancelled",
// and none of them counts as a person holding the browser: the fourth is still
// tried and answered like the first.
func TestHeldStepWire_AnotherAgentHasBrowser_ReadsCancelledAndIsNotCounted(t *testing.T) {
	page := newHeldWirePage(t)
	w := newHeldWire(t, heldWireClicks("lease"), 0)
	t.Cleanup(page.free)
	require.NoError(t, page.holdByOtherAgent(w, 30*time.Second), "SETUP: the other agent takes the tab")

	w.say(t, "click four things")
	w.waitTurnEnd(t)
	page.free()

	for i := 1; i <= 4; i++ {
		callID := fmt.Sprintf("lease-%d", i)
		assert.Equal(t, heldWireFenced(heldWireLeaseResult), w.answer(t, callID), "the agent's answer stays word for word")
		saved := w.requireStatus(t, callID, "browser_click", "cancelled")
		require.NotNil(t, saved.Result)
		assert.Equal(t, heldWireFenced(heldWireLeaseResult), saved.Result["text"])
		assert.Equal(t, heldWireFenced(heldWireLeaseResult), w.live(t, callID)["result"])
	}
}

// heldWireSameClick asks for one and the same click n times, then answers.
func heldWireSameClick(prefix, selector string, n int) *testutil.ScenarioProvider {
	p := testutil.NewScenario()
	for i := 1; i <= n; i++ {
		p.WithToolCalls(heldWireCall(fmt.Sprintf("%s-%d", prefix, i), "browser_click",
			fmt.Sprintf(`{"selector":%q}`, selector)))
	}
	return p.WithText("done")
}

// heldWireNoFailureTalk says the answer carries neither the warning about a
// repeated failure nor the refusal that follows it.
func heldWireNoFailureTalk(t *testing.T, callID, answer string) {
	t.Helper()
	assert.NotContains(t, answer, "has now failed", "no repeated-failure warning on %s", callID)
	assert.NotContains(t, answer, "circuit breaker", "%s is not refused as a failing call", callID)
}

// The very same step held again and again never counts as a failing call. Seven
// times is past the warning and the stop for repeated failures.
func TestHeldStepWire_SameHeldStepRepeatedIsNeverAFailedCall(t *testing.T) {
	const times = 7
	t.Run("a real error repeated is warned about", func(t *testing.T) {
		// So the absences below mean something.
		w := newHeldWire(t, heldWireSameClick("broken", "##x", 3), 0)
		w.say(t, "click the broken thing")
		w.waitTurnEnd(t)
		assert.Contains(t, w.answer(t, "broken-3"), "has now failed")
	})

	t.Run("a person drives", func(t *testing.T) {
		provider := heldWireSameClick("same", "#btn1", times)
		w := newHeldWire(t, provider, 0)
		w.takeWheel(t)
		w.say(t, "click it again and again")
		w.waitTurnEnd(t)

		for i := 1; i <= times; i++ {
			callID := fmt.Sprintf("same-%d", i)
			answer := w.answer(t, callID)
			heldWireNoFailureTalk(t, callID, answer)
			w.requireStatus(t, callID, "browser_click", "cancelled")
			switch {
			case i < 3:
				assert.Equal(t, heldWireFenced(heldWirePersonResult), answer)
			case i == 3:
				assert.Equal(t, heldWireFenced(heldWirePersonResult+heldWireThirdNote), answer)
			default:
				// The person's own limit, not the one for failures.
				assert.Contains(t, answer, heldWireStopTrying)
			}
		}
		assert.Equal(t, times+1, provider.CallCount(), "the turn is not stopped before the agent's last words")
	})

	t.Run("another agent holds the tab", func(t *testing.T) {
		page := newHeldWirePage(t)
		provider := heldWireSameClick("same", "#btn1", times)
		w := newHeldWire(t, provider, 0)
		t.Cleanup(page.free)
		require.NoError(t, page.holdByOtherAgent(w, 30*time.Second), "SETUP: the other agent takes the tab")

		w.say(t, "click it again and again")
		w.waitTurnEnd(t)
		page.free()

		for i := 1; i <= times; i++ {
			callID := fmt.Sprintf("same-%d", i)
			answer := w.answer(t, callID)
			heldWireNoFailureTalk(t, callID, answer)
			assert.Contains(t, answer, heldWireLeaseResult, "%s is tried and held like the first", callID)
			w.requireStatus(t, callID, "browser_click", "cancelled")
		}
		assert.Equal(t, times+1, provider.CallCount(), "the turn is not stopped before the agent's last words")
	})
}

// heldWirePage serves three buttons; each click is reported to the server before
// the click returns. /slow holds its first answer until free is called.
type heldWirePage struct {
	url     string
	entered chan struct{}
	release chan struct{}
	busy    chan *tools.ToolResult
	slow    atomic.Bool
	once    sync.Once
	mu      sync.Mutex
	clicks  []string
}

func newHeldWirePage(t *testing.T) *heldWirePage {
	t.Helper()
	p := &heldWirePage{
		entered: make(chan struct{}), release: make(chan struct{}), busy: make(chan *tools.ToolResult, 1),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/click":
			p.mu.Lock()
			p.clicks = append(p.clicks, r.URL.Query().Get("b"))
			p.mu.Unlock()
			return
		case "/slow":
			if p.slow.CompareAndSwap(false, true) {
				close(p.entered)
				<-p.release
			}
		}
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		for i := 1; i <= 3; i++ {
			fmt.Fprintf(rw, `<button id="btn%d" onclick="var x = new XMLHttpRequest(); `+
				`x.open('POST', '/click?b=%d', false); x.send()">button %d</button>`, i, i, i)
		}
	}))
	t.Cleanup(srv.Close)
	p.url = srv.URL
	return p
}

func (p *heldWirePage) clicked() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string{}, p.clicks...)
}

// holdByOtherAgent starts another agent's call on this chat's tabs that stays
// busy loading /slow. It gives up after wait, which includes the start of the
// browser when no page was opened before.
func (p *heldWirePage) holdByOtherAgent(w *heldWire, wait time.Duration) error {
	inst, ok := w.al.GetRegistry().GetAgent("mia")
	if !ok {
		return fmt.Errorf("no tool registry to call with")
	}
	ctx := tools.WithAgentID(context.Background(), "jim")
	ctx = tools.WithTranscriptSessionID(ctx, w.sid)
	ctx = tools.WithWorkspaceID(ctx, testHarnessWorkspaceMembershipID)
	go func() {
		p.busy <- inst.Tools.ExecuteWithContext(ctx, "browser_navigate",
			map[string]any{"url": p.url + "/slow"}, "webchat", "chat-held", nil)
	}()
	select {
	case <-p.entered:
		return nil
	case res := <-p.busy:
		p.busy <- res
		return fmt.Errorf("the other agent's call ended before its page was asked for: %s", res.ForLLM)
	case <-time.After(wait):
		return fmt.Errorf("the other agent's call never asked for its page")
	}
}

// free lets the other agent's call finish and waits until it has.
func (p *heldWirePage) free() {
	p.once.Do(func() {
		close(p.release)
		if !p.slow.Load() {
			return
		}
		select {
		case <-p.busy:
		case <-time.After(30 * time.Second):
		}
	})
}

// The fourth step held by the same person is held for the same reason as the
// first three: "cancelled" live and after a reload, and the agent is still told
// to stop trying.
func TestHeldStepWire_PersonDriving_FourthHeldStepReadsCancelledAfterReload(t *testing.T) {
	w := newHeldWire(t, heldWireClicks("fourth"), 0)
	w.takeWheel(t)
	w.say(t, "click four things")
	w.waitTurnEnd(t)

	assert.Contains(t, w.answer(t, "fourth-4"), heldWireStopTrying)
	assert.Equal(t, "cancelled", w.saved(t, "fourth-4").Status)
	assert.Equal(t, "cancelled", w.reload(t, "fourth-4")["status"])
	w.requireStatus(t, "fourth-4", "browser_click", "cancelled")
}

// Three browser_steps calls held by the person are three refusals, not six: each
// is still tried, and only the fourth call is refused without being tried.
func TestHeldStepWire_ThreeHeldBrowserStepsCountOnceEach(t *testing.T) {
	provider := testutil.NewScenario()
	for i := 1; i <= 3; i++ {
		provider.WithToolCalls(heldWireCall(fmt.Sprintf("counted-%d", i), "browser_steps",
			`{"steps":[{"tool":"browser_click","arguments":{"selector":"#btn1"}}]}`))
	}
	provider.WithToolCalls(heldWireCall("counted-4", "browser_click", `{"selector":"#btn1"}`)).WithText("done")
	w := newHeldWire(t, provider, 0)
	w.takeWheel(t)
	w.say(t, "click four times")
	w.waitTurnEnd(t)

	for i := 1; i <= 3; i++ {
		callID := fmt.Sprintf("counted-%d", i)
		answer := w.answer(t, callID)
		assert.Contains(t, answer, heldWirePersonReason, "call %d is still tried", i)
		assert.NotContains(t, answer, heldWireStopTrying, "call %d is still tried", i)
		w.requireStatus(t, callID, "browser_steps", "cancelled")
	}
	assert.Contains(t, w.answer(t, "counted-4"), heldWireStopTrying, "three holds reach the limit")
	w.requireStatus(t, "counted-4", "browser_click", "cancelled")
}

// ---------------------------------------------------------------------------
// A held step inside browser_steps: it is not done, and nothing runs after it.
// ---------------------------------------------------------------------------

// heldWireHoldStep takes the browser away just before the click on selector and
// gives it back right after that click's result, so a later step could run.
type heldWireHoldStep struct {
	selector    string
	ready       func() bool
	take        func() error
	giveBack    func()
	taken, gave atomic.Bool
	failed      atomic.Value
}

func (h *heldWireHoldStep) BeforeTool(_ context.Context, call *agent.ToolCallHookRequest) (*agent.ToolCallHookRequest, agent.HookDecision, error) {
	if call.Tool == "browser_click" && call.Arguments["selector"] == h.selector && h.ready() &&
		h.taken.CompareAndSwap(false, true) {
		if err := h.take(); err != nil {
			h.failed.Store(err.Error())
		}
	}
	return call, agent.HookDecision{Action: agent.HookActionContinue}, nil
}

func (h *heldWireHoldStep) AfterTool(_ context.Context, result *agent.ToolResultHookResponse) (*agent.ToolResultHookResponse, agent.HookDecision, error) {
	if result.Tool == "browser_click" && result.Arguments["selector"] == h.selector && h.taken.Load() &&
		h.gave.CompareAndSwap(false, true) {
		h.giveBack()
	}
	return result, agent.HookDecision{Action: agent.HookActionContinue}, nil
}

// heldWireText is the text a result frame carries: the live frame holds it as a
// string, a reloaded one under "text".
func heldWireText(t *testing.T, result any) string {
	t.Helper()
	if text, ok := result.(string); ok {
		return text
	}
	saved, ok := result.(map[string]any)
	require.True(t, ok, "the result frame must carry the text; got: %#v", result)
	text, ok := saved["text"].(string)
	require.True(t, ok, "the result frame must carry the text; got: %#v", result)
	return text
}

var (
	heldWireNumberedLine = regexp.MustCompile(`(?m)^\d+\. .*$`)
	// The reason says, as a whole statement, that an agent already has the tab.
	heldWireAgentHasTab = regexp.MustCompile(`(?i)^ (` +
		`(an|another) agent is (already |currently )?(using|driving) (the|this) (tab|browser|browser tab)|` +
		`(the|this) (tab|browser|browser tab) is (already |currently )?(in use|being used|being driven) by (an|another) agent` +
		`)\.$`)
)

// heldWireRequireGroup checks what one browser_steps result says when step held
// of three was held: how many are done, why, and one line for every step.
func heldWireRequireGroup(t *testing.T, where, text, by string, held int) {
	t.Helper()
	header, _, _ := strings.Cut(text, "\n")
	count := fmt.Sprintf("browser_steps: %d of 3 steps are done.", held-1)
	assert.True(t, strings.HasPrefix(header, count), "%s, got: %s", where, text)

	var lines []string
	for i := 1; i <= 3; i++ {
		label := "not run"
		if i < held {
			label = "done"
		}
		lines = append(lines, fmt.Sprintf("%d. browser_click: %s", i, label))
	}
	assert.Equal(t, lines, heldWireNumberedLine.FindAllString(text, -1),
		"%s: exactly one line for each step, and the held one and all after it did not run; got: %s", where, text)

	if by == "person" {
		assert.Contains(t, header, "A person is driving the browser.", where)
		assert.Contains(t, text, heldWirePersonReason, where)
		return
	}
	reason := strings.TrimPrefix(header, count)
	assert.Regexp(t, heldWireAgentHasTab, reason,
		"%s: the reason says an agent is already using the tab; got: %s", where, header)
	assert.NotContains(t, strings.ToLower(reason), "person", where)
}

func TestHeldStepWire_BrowserStepsHeldStepRunsNothingAfterIt(t *testing.T) {
	for _, by := range []string{"person", "other agent"} {
		for index, position := range []string{"first", "middle", "last"} {
			held := index + 1
			t.Run(by+" holds the "+position+" step", func(t *testing.T) {
				page := newHeldWirePage(t)
				provider := testutil.NewScenario().
					WithToolCalls(heldWireCall("open", "browser_navigate", fmt.Sprintf(`{"url":%q}`, page.url))).
					WithToolCalls(heldWireCall("group", "browser_steps",
						`{"steps":[{"tool":"browser_click","arguments":{"selector":"#btn1"}},`+
							`{"tool":"browser_click","arguments":{"selector":"#btn2"}},`+
							`{"tool":"browser_click","arguments":{"selector":"#btn3"}}]}`)).
					WithText("done")
				w := newHeldWire(t, provider, 0)
				t.Cleanup(page.free)

				before := []string{"1", "2", "3"}[:held-1]
				hook := &heldWireHoldStep{
					selector: fmt.Sprintf("#btn%d", held),
					ready:    func() bool { return len(page.clicked()) == held-1 },
				}
				if by == "person" {
					mgr, tabSet := w.browser(t)
					t.Cleanup(func() { mgr.Live().ReleaseStoodDown(tabSet) })
					hook.take = func() error {
						if !mgr.Live().TakeControl(tabSet, "person") {
							return fmt.Errorf("the person could not take the browser")
						}
						return nil
					}
					hook.giveBack = func() { mgr.Live().ReleaseStoodDown(tabSet) }
				} else {
					// A tool hook may not take longer than 5 s.
					hook.take = func() error { return page.holdByOtherAgent(w, 4*time.Second) }
					hook.giveBack = page.free
				}
				require.NoError(t, w.al.MountHook(agent.NamedHook("held-hold-step", hook)))

				w.say(t, "click three things")
				w.waitTurnEnd(t)

				require.True(t, hook.taken.Load(), "SETUP: the browser was taken before step %d", held)
				require.Nil(t, hook.failed.Load(), "SETUP: taking the browser")
				require.True(t, hook.gave.Load(), "SETUP: the browser was given back after step %d", held)
				assert.Equal(t, before, page.clicked(), "only the steps before the held one reach the page")

				want := "success"
				if held == 1 {
					want = "cancelled"
				}
				saved := w.requireStatus(t, "group", "browser_steps", want)
				require.NotNil(t, saved.Result)
				text, ok := saved.Result["text"].(string)
				require.True(t, ok)

				live := heldWireText(t, w.live(t, "group")["result"])
				reload := heldWireText(t, w.reload(t, "group")["result"])
				heldWireRequireGroup(t, "saved", text, by, held)
				heldWireRequireGroup(t, "live", live, by, held)
				heldWireRequireGroup(t, "after a reload", reload, by, held)
				assert.Equal(t, text, live, "the live result carries the same group text")
				assert.Equal(t, text, reload, "after a reload the group text is the same")
			})
		}
	}
}

// ---------------------------------------------------------------------------
// Ended by the person's Stop.
// ---------------------------------------------------------------------------

// waitCard waits for the card of the waiting step in this chat.
func (w *heldWire) waitCard(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool { return len(w.al.SecretRequests().SignInWaits(w.sid)) == 1 },
		45*time.Second, 25*time.Millisecond, "the step waits on a card")
}

// heldWireCardTurn starts a turn whose second call waits for a person on the
// shared sign-in pages.
func heldWireCardTurn(t *testing.T, callID, path, tool, args string, limitSeconds int) *heldWire {
	t.Helper()
	pages := browserpages.Start(t)
	provider := testutil.NewScenario().
		WithToolCalls(heldWireCall(callID+"-open", "browser_navigate", fmt.Sprintf(`{"url":%q}`, pages.MainURL(path)))).
		WithToolCalls(heldWireCall(callID, tool, args)).
		WithText("done")
	w := newHeldWire(t, provider, limitSeconds)
	w.say(t, "finish the sign-in")
	w.waitCard(t)
	return w
}

const (
	heldWireCodeArgs    = `{"selector":"#code","ask_person":"enter the code the website sent"}`
	heldWireConfirmArgs = `{"selector":"#signed-in","ask_person":"approve the sign-in on your phone"}`
	heldWireStopped     = "the turn was stopped, so nothing was entered."
)

func TestHeldStepWire_StopWhileCardWaitsReadsCancelled(t *testing.T) {
	for _, row := range []struct{ name, callID, path, tool, args string }{
		{"code card", "stop-code", "/code", "browser_type", heldWireCodeArgs},
		{"approval card", "stop-approve", "/approve?stays", "browser_wait", heldWireConfirmArgs},
	} {
		t.Run(row.name, func(t *testing.T) {
			w := heldWireCardTurn(t, row.callID, row.path, row.tool, row.args, 0)

			require.True(t, w.stop(), "the Stop is accepted")
			w.waitTurnEnd(t)

			saved := w.requireStatus(t, row.callID, row.tool, "cancelled")
			require.NotNil(t, saved.Result)
			want := heldWireFenced(row.tool + ": " + heldWireStopped)
			assert.Equal(t, want, saved.Result["text"], "the answer stays word for word")
			assert.Equal(t, want, w.live(t, row.callID)["result"])
			assert.Equal(t, 2, w.provider.CallCount(), "the agent is not asked again after Stop")
		})
	}
}

func TestHeldStepWire_StopBeforeNextBrowserStepReadsCancelled(t *testing.T) {
	var w *heldWire
	var accepted, ordered atomic.Bool
	page := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(rw, `<button onclick="var x = new XMLHttpRequest(); x.open('POST', '/order', false); x.send()">Order now</button>`)
			accepted.Store(w.stop())
		case "/order":
			ordered.Store(true)
		}
	}))
	t.Cleanup(page.Close)
	provider := testutil.NewScenario().
		WithToolCalls(heldWireCall("stop-steps", "browser_steps", fmt.Sprintf(
			`{"steps":[{"tool":"browser_navigate","arguments":{"url":%q}},`+
				`{"tool":"browser_click","arguments":{"text":"Order now"}}]}`, page.URL))).
		WithText("done")
	w = newHeldWire(t, provider, 0)

	w.say(t, "order it")
	w.waitTurnEnd(t)

	require.True(t, accepted.Load(), "the Stop is accepted")
	saved := w.requireStatus(t, "stop-steps", "browser_steps", "cancelled")
	require.NotNil(t, saved.Result)
	text, ok := saved.Result["text"].(string)
	require.True(t, ok)
	assert.True(t, strings.HasPrefix(text,
		"browser_steps: 1 of 2 steps are done. The turn was stopped.\n1. browser_navigate: done"), "got: %s", text)
	assert.True(t, strings.HasSuffix(text, "\n2. browser_click: not run"), "got: %s", text)
	assert.False(t, ordered.Load(), "the next step must not run")
}

// ---------------------------------------------------------------------------
// Not a Stop: a time limit and a shutdown keep what they were.
// ---------------------------------------------------------------------------

func TestHeldStepWire_CardTimeLimitIsNotCancelled(t *testing.T) {
	w := heldWireCardTurn(t, "limit-code", "/code", "browser_type", heldWireCodeArgs, 2)
	w.waitTurnEnd(t)

	saved := w.requireStatus(t, "limit-code", "browser_type", "error")
	assert.Contains(t, saved.Error, "nobody answered the card within")
	assert.Equal(t, saved.Error, w.answer(t, "limit-code"), "the answer stays word for word")
}

func TestHeldStepWire_ShutdownWhileCardWaitsIsNotCancelled(t *testing.T) {
	w := heldWireCardTurn(t, "down-code", "/code", "browser_type", heldWireCodeArgs, 0)

	w.al.SecretRequests().InterruptSignIns()
	w.waitTurnEnd(t)

	saved := w.requireStatus(t, "down-code", "browser_type", "error")
	assert.Equal(t, heldWireFenced("browser_type: "+heldWireStopped), saved.Error, "the answer stays word for word")
}

// ---------------------------------------------------------------------------
// A real outcome is not changed by a Stop right after it.
// ---------------------------------------------------------------------------

type heldWireStopAfter struct {
	tool     string
	w        *heldWire
	pressed  atomic.Bool
	accepted atomic.Bool
}

func (h *heldWireStopAfter) BeforeTool(_ context.Context, call *agent.ToolCallHookRequest) (*agent.ToolCallHookRequest, agent.HookDecision, error) {
	return call, agent.HookDecision{Action: agent.HookActionContinue}, nil
}

func (h *heldWireStopAfter) AfterTool(_ context.Context, result *agent.ToolResultHookResponse) (*agent.ToolResultHookResponse, agent.HookDecision, error) {
	if result.Tool == h.tool && h.pressed.CompareAndSwap(false, true) {
		h.accepted.Store(h.w.stop())
	}
	return result, agent.HookDecision{Action: agent.HookActionContinue}, nil
}

func TestHeldStepWire_RealOutcomeWithStopRightAfterIsKept(t *testing.T) {
	for _, row := range []struct{ name, callID, args, tool, want string }{
		{"error stays error", "after-error", `{"selector":"##x"}`, "browser_click", "error"},
		{"success stays success", "after-success", `{"selector":"#btn1"}`, "browser_click", "success"},
	} {
		t.Run(row.name, func(t *testing.T) {
			page := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
				rw.Header().Set("Content-Type", "text/html; charset=utf-8")
				fmt.Fprint(rw, `<button id="btn1">Add</button>`)
			}))
			t.Cleanup(page.Close)
			provider := testutil.NewScenario().
				WithToolCalls(heldWireCall(row.callID+"-open", "browser_navigate", fmt.Sprintf(`{"url":%q}`, page.URL))).
				WithToolCalls(heldWireCall(row.callID, row.tool, row.args)).
				WithText("done")
			w := newHeldWire(t, provider, 0)
			hook := &heldWireStopAfter{tool: row.tool, w: w}
			require.NoError(t, w.al.MountHook(agent.NamedHook("held-stop-after", hook)))

			w.say(t, "click")
			w.waitTurnEnd(t)

			require.True(t, hook.accepted.Load(), "the Stop is accepted")
			saved := w.requireStatus(t, row.callID, row.tool, row.want)
			if row.want == "error" {
				assert.Contains(t, saved.Error, "the browser can't read the selector ##x")
			} else {
				require.NotNil(t, saved.Result)
				assert.Contains(t, saved.Result["text"], `"success":true`)
			}
			assert.Equal(t, 2, w.provider.CallCount(), "the agent is not asked again after Stop")
		})
	}
}
