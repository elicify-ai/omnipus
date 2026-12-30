package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/stretchr/testify/require"
)

func browserAttendanceCall2305(id, tool, args string) providers.LLMResponse {
	return providers.LLMResponse{ToolCalls: []providers.ToolCall{autoToolCall(id, tool, args)}}
}

func browserAttendanceOpen2305(url string) providers.LLMResponse {
	return browserAttendanceCall2305("2305-open", "browser_navigate", fmt.Sprintf(`{"url":%q}`, url))
}

func browserAttendanceTask2305(t *testing.T, e *step52World, start string, script ...providers.LLMResponse) string {
	t.Helper()
	script = append(script, providers.LLMResponse{Content: "Browser steps complete.", FinishReason: "stop"})
	e.w.provider.setDefault(script)
	store := GetTaskStore(e.w.al)
	te := GetTaskExecutor(e.w.al)
	one := 1
	tk := &task.Task{ID: "browser-attendance-2305", AgentID: "mia", WorkspaceID: testHarnessWorkspaceMembershipID,
		Title: "Browser attendance", Prompt: "Run the browser steps", Status: task.StatusNext, MaxAttempts: &one,
		Criteria: []task.AcceptanceCriterion{step52CriterionWithAuthor("The fixture site was opened", "browser_navigate")}}
	if start == "person" {
		main, merr := e.w.al.GetSessionStore().GetOrCreateMainSession(testHarnessWorkspaceMembershipID, "mia")
		require.NoError(t, merr, "the person's agent main chat must exist for the card chain")
		te.SetMainSessionResolver(&u6FakeMainResolver{elig: map[[2]string]string{{testHarnessWorkspaceMembershipID, "mia"}: main.ID}})
		createTaskWithGoal(t, e.w.al, tk, "Report the outcome of the browser step")
		sid, err := te.StartTaskNow(t.Context(), tk.ID)
		require.NoError(t, err, "person's task start succeeds")
		require.NotEmpty(t, sid)
		return sid
	}
	require.Equal(t, "scheduled", start, "fixture only supports real task start paths")
	clock := newTriggerFakeClock()
	at := clock.Now().Add(time.Minute).UnixMilli()
	tk.Trigger = &task.Trigger{Type: task.TriggerOnce, Config: task.TriggerConfig{AtMs: &at}}
	scheduler := NewTaskTriggerScheduler(filepath.Join(t.TempDir(), "jobs.json"), store, te)
	scheduler.SetClock(clock)
	require.NoError(t, scheduler.Start())
	t.Cleanup(scheduler.Stop)
	stored := createTaskWithGoal(t, e.w.al, tk, "Report the outcome of the browser step")
	scheduler.OnTaskUpserted(stored)
	clock.Advance(2 * time.Minute)
	scheduler.RunDueJobs(clock.Now())
	scheduler.WaitForLane()
	var sid string
	require.Eventually(t, func() bool {
		runs, err := store.ListRuns(tk.ID)
		if err != nil || len(runs) != 1 || runs[0].Kind != task.RunKindScheduled {
			return false
		}
		sid = runs[0].SessionID
		return sid != ""
	}, 5*time.Second, 25*time.Millisecond, "one real scheduled run opens its own conversation")
	return sid
}

// This starts at the real AgentLoop entry called by scheduledRunner, using
// a standing main and independent input as the heartbeat supplies. It does
// not claim coverage of the gateway's cron job selection or provenance write.
func browserAttendanceHeartbeat2305(t *testing.T, e *step52World, script ...providers.LLMResponse) string {
	t.Helper()
	meta, err := e.w.al.GetSessionStore().GetOrCreateMainSession(testHarnessWorkspaceMembershipID, "mia")
	require.NoError(t, err)
	e.w.provider.setScript(meta.ID, append(script, providers.LLMResponse{Content: "Heartbeat steps complete.", FinishReason: "stop"}))
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	ctx = WithScheduledInputProvenance(ctx, bus.NewProvenance(bus.OriginIndependent))
	reply, err := e.w.al.ProcessScheduled(ctx, "mia", meta.ID, "# Heartbeat Check\nCheck the website.", "", "")
	require.NoError(t, err, "heartbeat went on instead of parking on a question")
	require.Equal(t, "Heartbeat steps complete.", reply)
	return meta.ID
}

func browserAttendanceStart2305(t *testing.T, e *step52World, start string, script ...providers.LLMResponse) string {
	t.Helper()
	if start == "heartbeat" {
		return browserAttendanceHeartbeat2305(t, e, script...)
	}
	return browserAttendanceTask2305(t, e, start, script...)
}

func browserAttendanceReceipt2305(t *testing.T, e *step52World, sid, call string) string {
	t.Helper()
	var result string
	require.Eventually(t, func() bool {
		result = e.w.provider.resultForCall(sid, call)
		return result != ""
	}, 25*time.Second, 25*time.Millisecond, "model received browser result for %s", call)
	if !strings.Contains(result, "[UNTRUSTED_CONTENT]") {
		return result
	}
	return talk51Unframed(t, result)
}

func TestNobodyThere_SecondStepShowsNoCard(t *testing.T) {
	for _, start := range []string{"scheduled", "heartbeat", "person"} {
		t.Run(start, func(t *testing.T) {
			e := step52Start(t)
			script := []providers.LLMResponse{
				browserAttendanceOpen2305(e.pages.MainURL("/code")),
				{ToolCalls: []providers.ToolCall{step52AskCode("2305-code", "enter the code the website sent")}},
			}
			if start == "person" {
				script = append(script, browserAttendanceCall2305("2305-submit", "browser_click", `{"selector":"#verify"}`))
			}
			sid := browserAttendanceStart2305(t, e, start, script...)
			if start != "person" {
				want := fmt.Sprintf("%s asks for a second step, and nobody can be asked in this run. A person has to sign in once in a chat with you in the web app. Do not try again; report this.", e.site)
				require.Equal(t, "browser_type: "+want, browserAttendanceReceipt2305(t, e, sid, "2305-code"), "S-66: M-106")
				require.Len(t, e.pages.Of("code-load"), 1, "the real code page was reached")
				require.Empty(t, step52Snapshot(t, e, sid), "nobody was asked to enter a code")
				require.Empty(t, e.pages.Of("code"), "no code reached the site")
				return
			}
			card := step52WaitCard(t, e, sid)
			require.Len(t, e.pages.Of("code-load"), 1, "the real code page was reached once")
			require.Equal(t, "", e.w.provider.resultForCall(sid, "2305-code"), "the same call is still waiting")
			require.Empty(t, e.pages.Of("code"), "the site gets nothing before the answer")
			_, err := step52AnswerCode(e, card, step52Owner(t, e, sid), "481516") // browserpages fixture code
			require.NoError(t, err)
			require.Contains(t, browserAttendanceReceipt2305(t, e, sid, "2305-code"), "filled", "the waiting call resumes")
			browserAttendanceReceipt2305(t, e, sid, "2305-submit")
			submissions := e.pages.Of("code")
			require.Len(t, submissions, 1, "the original turn submits once")
			require.Equal(t, true, submissions[0].Det["ok"], "the fixture website accepts the code")
		})
	}
}

func TestNobodyThere_MissingLoginIsNotAskedFor(t *testing.T) {
	for _, start := range []string{"scheduled", "heartbeat", "person"} {
		t.Run(start, func(t *testing.T) {
			e := step52Start(t)
			script := []providers.LLMResponse{browserAttendanceOpen2305(e.pages.MainURL("/login")),
				browserAttendanceCall2305("2305-type", "browser_type", `{"selector":"#password","saved_login":"password"}`)}
			sid := browserAttendanceStart2305(t, e, start, script...)
			got := browserAttendanceReceipt2305(t, e, sid, "2305-type")
			if start == "person" {
				want := fmt.Sprintf("browser_type: no login is saved for %s, and you can't ask for one here. Say so in your answer: a person can store it in a chat with this agent, if request_secret is allowed in its settings, or an agent that may ask can do this step.", e.site)
				require.Equal(t, want, got, "S-68: M-40b")
			} else {
				require.Equal(t, talk51M75(e.site), got, "S-68: M-75")
			}
			require.Empty(t, step52Snapshot(t, e, sid), "no website card was created")
			require.Empty(t, auditRowsFor(e.readAudit(), audit.EventBrowserPasswordFilled, ""), "no saved password was typed")
		})
	}
}

func TestLogin_NotApproved_OutsideATaskIsRefusedAtOnce(t *testing.T) {
	e := step52Start(t)
	require.NotEmpty(t, e.w.cardLogin(t, e.site), "the real login store contains a login for this site and agent")
	sid := browserAttendanceHeartbeat2305(t, e,
		browserAttendanceOpen2305(e.pages.MainURL("/login")),
		browserAttendanceCall2305("2305-saved", "browser_type", `{"selector":"#password","saved_login":"password"}`),
		browserAttendanceCall2305("2305-continue", "browser_get_text", `{"selector":"#form-title"}`))
	require.Equal(t, talk51M56(e.site), browserAttendanceReceipt2305(t, e, sid, "2305-saved"), "S-69: M-56 exactly")
	require.Contains(t, browserAttendanceReceipt2305(t, e, sid, "2305-continue"), "Sign in", "the next real tool step runs")
	require.Empty(t, step52Snapshot(t, e, sid), "no sign-in card was created")
	require.Empty(t, auditRowsFor(e.readAudit(), audit.EventBrowserPasswordFilled, ""), "nothing was filled")
}

func enableBrowserAttendanceHandover2305(t *testing.T, e *step52World) {
	t.Helper()
	cfg, err := browser.DefaultConfig()
	require.NoError(t, err)
	cfg.Enabled, cfg.LiveViewEnabled, cfg.TakeControlEnabled = true, true, true
	cfg.ProfileDir, cfg.TrustPathChrome, cfg.ExecPath = t.TempDir(), true, parityS022ChromePath(t)
	factory := func(key browser.BrowsingKey) (*browser.BrowserManager, error) {
		m, newErr := browser.NewBrowserManager(cfg, security.NewSSRFChecker([]string{"127.0.0.1", "localhost"}))
		if newErr == nil {
			m.AttachPool(nil, key)
		}
		return m, newErr
	}
	e.w.al.mu.Lock()
	e.w.al.browserFactory = factory
	e.w.al.mu.Unlock()
	key, err := browser.ParseBrowsingKeyString("ws:" + testHarnessWorkspaceMembershipID)
	require.NoError(t, err)
	e.w.al.rewireBrowserManagerForKey(key, factory)
	e.w.allow(t, "browser_handover")
}

func browserAttendanceKnownCaptchaPage2305(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/recaptcha/api2/bframe", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body>reCAPTCHA frame</body></html>`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><div class="g-recaptcha" data-sitekey="6LeIxAcTAAAAAJcZVRqyHh71UMIEGNQ_MXjiZKhI"></div><iframe title="reCAPTCHA" src="/recaptcha/api2/bframe?k=6LeIxAcTAAAAAJcZVRqyHh71UMIEGNQ_MXjiZKhI"></iframe></html>`)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL
}

func TestNobodyThere_CheckIsNotHandedOver(t *testing.T) {
	for _, start := range []string{"scheduled", "heartbeat", "person"} {
		t.Run(start, func(t *testing.T) {
			var mu sync.Mutex
			var notices []browser.HandoverNotice
			browser.SetHandoverNoticeSink(func(n browser.HandoverNotice) error {
				mu.Lock()
				notices = append(notices, n)
				mu.Unlock()
				return nil
			})
			t.Cleanup(func() { browser.SetHandoverNoticeSink(nil) })
			e := step52Start(t)
			enableBrowserAttendanceHandover2305(t, e)
			sid := browserAttendanceStart2305(t, e, start, browserAttendanceOpen2305(browserAttendanceKnownCaptchaPage2305(t)))
			got := browserAttendanceReceipt2305(t, e, sid, "2305-open")
			const prefix = "browser_navigate: this page asks to prove that a person is there (reCAPTCHA). "
			rows := auditRowsFor(e.readAudit(), audit.EventBrowserHandover, "")
			mu.Lock()
			asked := append([]browser.HandoverNotice(nil), notices...)
			mu.Unlock()
			if start == "person" {
				require.Equal(t, prefix+"I stopped and asked the person to answer it in the browser. Conclude your turn: tell them in one short answer what to do and to write to you when it is done, and call no more tools. Notes from Omnipus at the end of the conversation are not a message from them.", got, "S-67: M-34")
				require.Len(t, asked, 1, "the person run asks exactly once")
				require.Equal(t, sid, asked[0].ChatSessionID, "the request belongs to the started task")
				require.Len(t, rows, 1, "one real handover was recorded")
				require.Equal(t, sid, rows[0]["session_id"], "handover belongs to the started task")
			} else {
				require.Equal(t, prefix+"Nobody is there in this run, so I stopped.", got, "S-67: M-35")
				require.Empty(t, asked, "a run with nobody there does not ask")
				require.Empty(t, rows, "no browser handover occurred")
			}
		})
	}
}

// The #2306 S-050 fixture pattern, with a page-owned dialog for each type.
// The page may begin its delayed navigation only after the click returns and
// the provider observes the actual click receipt.
func browserAttendanceDialogPage2305(t *testing.T, kind string, mayLeave *atomic.Bool) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/next", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<html><p id="there">The next page is here.</p></html>`)
	})
	mux.HandleFunc("/may-leave", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if mayLeave.Load() {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><input id="note"><a id="go" href="/next">Go</a><button id="raise">Raise</button><p id="here">Still here</p><script>`)
		if kind == "own" || kind == "beforeunload" {
			fmt.Fprint(w, `window.onbeforeunload=e=>{e.preventDefault();e.returnValue='';};`)
		}
		actions := map[string]string{
			"alert": `alert('page alert')`, "confirm": `confirm('page confirm')`, "prompt": `prompt('page prompt')`,
			"beforeunload": `const leave=async()=>{
					const response=await fetch('/may-leave');
					if(response.status===204) location.href='/next';
					else setTimeout(leave,50);
				}; setTimeout(leave,50);`,
		}
		if action := actions[kind]; action != "" {
			fmt.Fprintf(w, `document.querySelector('#raise').onclick=()=>{%s};`, action)
		}
		fmt.Fprint(w, `</script></html>`)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL
}

func TestNobodyThere_OnlyOwnLeavePageDialogIsAccepted(t *testing.T) {
	for _, start := range []string{"scheduled", "heartbeat"} {
		for _, kind := range []string{"own", "alert", "confirm", "prompt", "beforeunload"} {
			t.Run(start+"/"+kind, func(t *testing.T) {
				e := step52Start(t)
				e.w.allow(t, "browser_handle_dialog")
				inst, ok := e.w.al.GetRegistry().GetAgent("mia")
				require.True(t, ok)
				probe := &dialogModel2305{parityFireScripted: e.w.provider, al: e.w.al, kind: kind}
				inst.Provider = probe
				offerToolLevels(e.w.al.GetConfig(), "browser_handle_dialog")
				url := browserAttendanceDialogPage2305(t, kind, &probe.mayLeave)
				selector := "#raise"
				if kind == "own" {
					selector = "#go"
				}
				script := []providers.LLMResponse{browserAttendanceOpen2305(url),
					browserAttendanceCall2305("2305-note", "browser_type", `{"selector":"#note","text":"fixture draft"}`),
					browserAttendanceCall2305("2305-raise", "browser_click", fmt.Sprintf(`{"selector":%q}`, selector)),
					browserAttendanceCall2305("2305-yes", "browser_handle_dialog", `{"accept":true}`)}
				if kind == "own" {
					sid := browserAttendanceStart2305(t, e, start, append(script, browserAttendanceCall2305("2305-read", "browser_get_text", `{"selector":"#there"}`))...)
					require.Contains(t, browserAttendanceReceipt2305(t, e, sid, "2305-yes"), "Left the page; text that wasn't saved there is lost.", "S-70: M-100")
					require.Contains(t, browserAttendanceReceipt2305(t, e, sid, "2305-read"), "The next page is here.")
					return
				}
				script = append(script, browserAttendanceCall2305("2305-no", "browser_handle_dialog", `{"accept":false}`),
					browserAttendanceCall2305("2305-read", "browser_get_text", `{"selector":"#here"}`))
				sid := browserAttendanceStart2305(t, e, start, script...)
				require.Contains(t, browserAttendanceReceipt2305(t, e, sid, "2305-yes"), "dismiss it instead", "S-71: an accept is refused")
				dismiss := browserAttendanceReceipt2305(t, e, sid, "2305-no")
				require.Contains(t, dismiss, fmt.Sprintf(`"type":%q`, kind), "dismiss found the original dialog, not a null dialog")
				require.Contains(t, dismiss, `"accepted":false`, "dismiss succeeds")
				require.Contains(t, browserAttendanceReceipt2305(t, e, sid, "2305-read"), "Still here", "the page is usable and was not left")
			})
		}
	}
}

// The only wait is at the model edge, after the raising call returns. Like
// the existing S-050 fixture, observe the real Chrome dialog before sending
// an answer instead of betting that the page timer has already fired.
type dialogModel2305 struct {
	*parityFireScripted
	al       *AgentLoop
	kind     string
	mayLeave atomic.Bool
	opened   time.Time // one scripted provider/turn per case
}

func (p *dialogModel2305) Chat(ctx context.Context, messages []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	i := len(messages) - 1
	for i >= 0 && messages[i].Volatile {
		i--
	}
	if i < 0 || messages[i].Role != "tool" {
		return p.parityFireScripted.Chat(ctx, messages, defs, model, opts)
	}
	last := messages[i]
	if p.kind == "beforeunload" && last.ToolCallID == "2305-raise" {
		// Browser tool results cross the real prompt guard before Chat sees
		// them. Decode only the tool's payload; never bypass the guard.
		payload := strings.TrimSpace(last.Content)
		if _, framed, ok := strings.Cut(payload, "[UNTRUSTED_CONTENT]"); ok {
			var closed bool
			payload, _, closed = strings.Cut(framed, "[/UNTRUSTED_CONTENT]")
			if !closed {
				return nil, fmt.Errorf("real click receipt has an unterminated untrusted-content frame")
			}
		}
		var clicked struct {
			Success bool            `json:"success"`
			Dialog  json.RawMessage `json:"dialog"`
		}
		if err := json.Unmarshal([]byte(payload), &clicked); err != nil {
			return nil, fmt.Errorf("real click produced no success receipt: %w", err)
		}
		if !clicked.Success || (len(clicked.Dialog) > 0 && string(clicked.Dialog) != "null") {
			return nil, fmt.Errorf("fixture click must finish successfully before the page asks to leave")
		}
		p.mayLeave.Store(true)
	}
	afterRefusal := p.kind == "beforeunload" && last.ToolCallID == "2305-yes"
	if last.ToolCallID == "2305-raise" || afterRefusal {
		owner, err := browser.TabOwnerSession(tools.ToolTranscriptSessionID(ctx))
		if err != nil {
			return nil, err
		}
		key := "ws:" + testHarnessWorkspaceMembershipID + "/" + owner.String()
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		poll := time.NewTicker(10 * time.Millisecond)
		defer poll.Stop()
		for {
			for _, manager := range p.al.BrowserManagers() {
				dialog := manager.PendingDialogOn(key)
				if dialog == nil {
					continue
				}
				if p.kind == "beforeunload" {
					if dialog.Type != "beforeunload" || dialog.ByAgent || dialog.OpenedAt.IsZero() {
						return nil, fmt.Errorf("fixture expected a real page-owned beforeunload dialog")
					}
					if afterRefusal && !p.opened.Equal(dialog.OpenedAt) {
						return nil, fmt.Errorf("the refused accept did not leave the original dialog pending")
					}
					p.opened = dialog.OpenedAt
				}
				return p.parityFireScripted.Chat(ctx, messages, defs, model, opts)
			}
			if afterRefusal {
				return nil, fmt.Errorf("the refused accept removed the original dialog")
			}
			select {
			case <-deadline.C:
				return nil, fmt.Errorf("fixture did not observe a browser dialog after the raising call")
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-poll.C:
			}
		}
	}
	return p.parityFireScripted.Chat(ctx, messages, defs, model, opts)
}
