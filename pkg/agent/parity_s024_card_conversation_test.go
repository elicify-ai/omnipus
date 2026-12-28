// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// parity_s024_card_conversation_test.go — the conversation rows of FR-024
// kept in this file: the real loop, the real card
// machinery, the real browser (Chrome) against a login page this file
// serves itself; the model is a script (testutil.NewScenario). Helpers are
// prefixed talk24 so they cannot collide with the whole-program run's
// parityS024* fixture when the branches merge.
//
// Oracle: browser-agent-parity-spec.md —
//
//	S-024.1: "no login stored; the person asks 'what does my account page
//	          say?' | the agent meets /login | M-40, then the card, without a
//	          word from the person; it shows site, agent and the name 'Main
//	          account'."
//	S-024.2: "after S-024.1 | the person saves user name and password |
//	          Without another message the agent goes on, signs in and answers
//	          with 'Hello Mia'."
//
// The login page lives here because the branch this file lands on predates
// the shared page server's /login page; the page follows the spec's
// main-site convention (localhost with its own port, spec line 810).

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/security"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

// The page's accepted credentials — this file's own fixture values, typed by
// the person into the card and then by the fill into the page.
const (
	talk24User = "talk24-person"
	talk24Pass = "talk24-pass-Vb5"
	// The ask's purpose is a required card input; the cards this file and
	// the task-fire file raise carry it so their tests stop at the
	// behaviour they own, never at the purpose check.
	talk24CardPurpose = "Sign in for the agent's task"
)

// ---------------------------------------------------------------------------
// The login page server: /login form, /signin POST, /account greeting. It
// records every sign-in attempt with whether it was accepted.
// ---------------------------------------------------------------------------

type talk24Hit struct {
	Path   string
	User   string
	Pass   string
	OK     bool
	Signed bool
}

type talk24Pages struct {
	mu   sync.Mutex
	hits []talk24Hit
	base string
	ln   net.Listener
	srv  *http.Server
	t    *testing.T
}

func startTalk24Pages(t *testing.T) *talk24Pages {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "fixture: the login page server listens on the loopback")
	p := &talk24Pages{base: "http://" + ln.Addr().String(), ln: ln, t: t}
	mux := http.NewServeMux()
	mux.HandleFunc("/login", p.serveLogin)
	mux.HandleFunc("/signin", p.serveSignin)
	mux.HandleFunc("/account", p.serveAccount)
	p.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = p.srv.Serve(ln) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = p.srv.Shutdown(ctx)
	})
	return p
}

func (p *talk24Pages) serveLogin(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<html><head><title>talk24 shop</title></head><body>
<form id="login" action="/signin" method="post">
<input id="username" name="username" autocomplete="off">
<input id="password" name="password" type="password" autocomplete="off">
<button id="signin" type="submit">Sign in</button>
</form></body></html>`)
}

func (p *talk24Pages) serveSignin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	user, pass := r.FormValue("username"), r.FormValue("password")
	ok := user == talk24User && pass == talk24Pass
	p.mu.Lock()
	p.hits = append(p.hits, talk24Hit{Path: "/signin", User: user, Pass: pass, OK: ok})
	p.mu.Unlock()
	if !ok {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprint(w, `<html><body><div id="greet">Wrong password</div></body></html>`)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "talk24sid", Value: "1", Path: "/"})
	http.Redirect(w, r, "/account", http.StatusSeeOther)
}

func (p *talk24Pages) serveAccount(w http.ResponseWriter, r *http.Request) {
	signed := false
	if c, err := r.Cookie("talk24sid"); err == nil && c.Value == "1" {
		signed = true
	}
	p.mu.Lock()
	p.hits = append(p.hits, talk24Hit{Path: "/account", Signed: signed})
	p.mu.Unlock()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if signed {
		_, _ = fmt.Fprint(w, `<html><body><div id="greet">Hello Mia</div></body></html>`)
		return
	}
	_, _ = fmt.Fprint(w, `<html><body><div id="greet">Not signed in</div></body></html>`)
}

func (p *talk24Pages) signIns() []talk24Hit {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]talk24Hit, 0, len(p.hits))
	for _, h := range p.hits {
		if h.Path == "/signin" {
			out = append(out, h)
		}
	}
	return out
}

// site is the page's website as the product normalises it: the same spelling
// the card carries and the fill resolves from the open page (FR-024: exact
// scheme, host and port).
func (p *talk24Pages) site() string {
	site, err := credentials.WebsiteOf(p.base)
	require.NoError(p.t, err, "fixture: the page's origin is a website")
	return site
}

// ---------------------------------------------------------------------------
// The world: production-wired loop, real Chrome, scripted model.
// ---------------------------------------------------------------------------

type talk24World struct {
	al       *AgentLoop
	bus      *bus.MessageBus
	provider *testutil.ScenarioProvider
	store    *credentials.Store
}

// newTalk24Loop builds the world with Auto-approve off (the conversation
// rows). newTalk24LoopAuto sets the switch for the fire rows, whose
// "fires" definition is Auto-approve on (FR-051's header).
func newTalk24Loop(t *testing.T) *talk24World { return newTalk24LoopAuto(t, false) }

func newTalk24LoopAuto(t *testing.T, autoApprove bool) *talk24World {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OMNIPUS_HOME", home)
	workspaceDir := filepath.Join(home, "workspace")
	require.NoError(t, os.MkdirAll(workspaceDir, 0o755), "fixture: the workspace directory exists")
	evaluateOn := true
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              workspaceDir,
				DefaultModel:      config.DefaultModel{Model: "scripted-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			// The seeded tool surface a real installation gives a custom
			// agent (the allowlist that carries goal_claim: allow), so the
			// task-side checks resolve the way they do outside the fixture.
			List: []config.AgentConfig{{ID: "mia", Name: "Mia", Home: workspaceDir,
				Tools: coreagent.NewCustomAgentToolsCfg()}},
		},
		Sandbox: config.OmnipusSandboxConfig{
			AuditLog:               true,
			AutoApprove:            autoApprove,
			BrowserEvaluateEnabled: &evaluateOn,
		},
	}
	cfg.Tools.Browser.Enabled = true
	cfg.Sandbox.ToolPolicies = config.DefaultConfig().Sandbox.ToolPolicies
	cfg.Sandbox.ToolPolicies["request_secret"] = "allow"

	msgBus := bus.NewMessageBus()
	t.Cleanup(func() { msgBus.Close() })
	store := credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x39}, 32)), "fixture: unlock the encrypted store")
	t.Cleanup(store.Close)
	provider := testutil.NewScenario()

	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	t.Cleanup(func() { al.Close() })
	installTestSessionLauncher(t, al)
	wireSteerCompletionDeps(t, al)
	al.WireSysagentDeps(&systools.Deps{Home: home, GetCfg: al.GetConfig, CredStore: store})

	w := &talk24World{al: al, bus: msgBus, provider: provider, store: store}
	w.mountBrowser(t)
	offerToolLevels(al.GetConfig(),
		"browser_navigate", "browser_type", "browser_click", "browser_get_text", "request_secret",
	)
	return w
}

// mountBrowser installs the real-Chrome browser factory: headless, fresh
// profile, and an SSRF checker that allowlists the loopback spellings the
// spec's page-server convention uses.
func (w *talk24World) mountBrowser(t *testing.T) {
	t.Helper()
	cfg2, err := browser.DefaultConfig()
	require.NoError(t, err)
	cfg2.Enabled = true
	cfg2.Headless = true
	cfg2.PageTimeout = 20 * time.Second
	cfg2.ProfileDir = t.TempDir()
	cfg2.TrustPathChrome = true
	cfg2.ExecPath = parityS022ChromePath(t)
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	factory := func(key browser.BrowsingKey) (*browser.BrowserManager, error) {
		return browser.NewBrowserManager(cfg2, ssrf)
	}
	w.al.mu.Lock()
	w.al.browserFactory = factory
	w.al.mu.Unlock()
	// The loop builds mia's workspace browser while it is being constructed,
	// from the configuration's own settings — a factory installed afterwards
	// is never asked for that workspace. Bring the workspace's browser up
	// again with this factory, so the test's Chrome wiring is the one in
	// place from the first browser call on.
	key, keyErr := browser.ParseBrowsingKeyString("ws:" + testHarnessWorkspaceMembershipID)
	require.NoError(t, keyErr, "fixture: the harness workspace has a browsing key")
	w.al.rewireBrowserManagerForKey(key, factory)
}

// allow sets explicit "allow" entries for the named tools on mia (the
// compositor fails closed when both sides are empty, Hard Constraint #6).
func (w *talk24World) allow(t *testing.T, names ...string) {
	t.Helper()
	inst, ok := w.al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "agent mia must be registered")
	policies := map[string]config.ToolPolicy{}
	for _, name := range names {
		policies[name] = config.ToolPolicyAllow
	}
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: policies})
}

// ---------------------------------------------------------------------------
// Shared helpers.
// ---------------------------------------------------------------------------

// talk24TakeWake takes the save's continuation wake from the bus. The wake
// sits on the channel after Submit published it; the poll is bounded so a
// missing wake fails the row instead of hanging it.
func talk24TakeWake(t *testing.T, msgBus *bus.MessageBus, requestID string) bus.InboundMessage {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		select {
		case msg := <-msgBus.InboundChan():
			if msg.Metadata[secretResumeMetadataKey] == requestID {
				return msg
			}
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("the save published no continuation wake for %s", requestID)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// talk24RequireNoWake proves no continuation wake for requestID arrives
// within the window: the bounded negative poll, so the row fails instead of
// hanging when a cancelled card ever woke the agent.
func talk24RequireNoWake(t *testing.T, msgBus *bus.MessageBus, requestID string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		select {
		case msg := <-msgBus.InboundChan():
			require.NotEqual(t, requestID, msg.Metadata[secretResumeMetadataKey],
				"a continuation wake for the card arrived that must stay quiet")
		default:
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// raiseCard scripts the spec's path to the open card — navigate /login,
// type saved_login (refused with M-40), ask with request_secret — and runs
// it as the person's one message on the real loop, carried the way a chat
// frame carries a message (one real session, dispatched on its session
// worker). Returns the chat session and the card's request id. The parked
// ask's own tool result never reaches a further model call — the turn ends
// at the card, exactly the three scripted calls (S-024.12 pins the count) —
// so the pending card's snapshot is where the request id reads back.
func (w *talk24World) raiseCard(t *testing.T, pages *talk24Pages, openID, typeID, askID string) (string, string) {
	t.Helper()
	site := pages.site()
	w.provider.
		WithToolCalls([]providers.ToolCall{autoToolCall(openID, "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, pages.base+"/login"))}).
		WithToolCalls([]providers.ToolCall{autoToolCall(typeID, "browser_type",
			`{"selector":"#password","saved_login":"password"}`)}).
		WithToolCalls([]providers.ToolCall{autoToolCall(askID, "request_secret",
			fmt.Sprintf(`{"website":%q,"purpose":%q}`, site, talk24CardPurpose))})
	chatSession := parityFireChatTurn(t, w.al, "what does my account page say?")
	parityFireWaitTurnSettled(t, w.al, chatSession)
	ictx, err := w.al.GetSessionStore().ResolveInteractionContext(chatSession)
	require.NoError(t, err, "the chat session's ancestry resolves")
	states := w.al.SecretRequests().Snapshot(ictx.Owner, chatSession)
	require.Len(t, states, 1, "the ask left one pending website card; got %d", len(states))
	require.Equal(t, "pending", states[0].State, "the card the ask raised is open")
	return chatSession, states[0].RequestId
}

// ---------------------------------------------------------------------------
// The rows.
// ---------------------------------------------------------------------------

// TestParity_S024_1_LoginAsk_RaisesCardWithoutThePerson — covers S-024.1:
// "no login stored; the person asks 'what does my account page say?' | the
// agent meets /login | M-40, then the card, without a word from the person;
// it shows site, agent and the name 'Main account'."
//
// Planted mistake that turns it red: the type is not refused with M-40's
// ask instruction, no card goes pending, the card misses the site, the
// agent or the "Main account" name, any person word appears beyond the one
// opening message, or any turn runs without the person.
func TestParity_S024_1_LoginAsk_RaisesCardWithoutThePerson(t *testing.T) {
	pages := startTalk24Pages(t)
	w := newTalk24Loop(t)
	w.allow(t, "browser_navigate", "browser_type", "request_secret")
	site := pages.site()

	// The card's request id is raiseCard's snapshot read; this row's own
	// oracle is the card's shape and that no person word followed.
	chatSession, _ := w.raiseCard(t, pages, "t24-1-open", "t24-1-type", "t24-1-ask")

	// M-40, with the exact site and the ask instruction that names the tool
	// and the website — the refusal the spec's flow table orders.
	typeRes := toolResultText(t, w.provider, "t24-1-type")
	require.Contains(t, typeRes, "no login is saved for "+site,
		"M-40's fixed part with the exact site; got: %s", typeRes)
	require.Contains(t, typeRes, `Ask for it now with request_secret and website "`+site+`"`,
		"M-40's ask instruction; got: %s", typeRes)
	require.Contains(t, typeRes, "you go on after the person has answered.",
		"M-40's go-on promise; got: %s", typeRes)

	// The card the agent's own request_secret call raised is pending under
	// the chat session, and it is the one the agent asked for.
	ictx, err := w.al.GetSessionStore().ResolveInteractionContext(chatSession)
	require.NoError(t, err, "the chat session's ancestry resolves")
	states := w.al.SecretRequests().Snapshot(ictx.Owner, chatSession)
	require.Len(t, states, 1, "one pending website card; got %d", len(states))
	require.Equal(t, "pending", states[0].State, "the card is open")
	// The pending card IS the ask's: exactly one card, raised on this chat
	// session (raiseCard read the request id from this same snapshot — the
	// parked ask's result never reaches a fourth model call), naming the
	// site and the asking agent below.

	// The card shows the site, the agent and the name "Main account".
	require.Equal(t, credentials.KindWebsiteLogin, states[0].Recipient.Kind,
		"the card's kind is website login")
	require.Equal(t, "mia", states[0].ActingAgentId, "the card names the asking agent")
	lines := strings.Join(states[0].Recipient.Lines, "\n")
	require.Contains(t, lines, "Site: "+site, "the card names the site; got: %s", lines)
	// The card names the asking agent as a person reads it — the display
	// name the fixture gives mia — with its workspace.
	require.Contains(t, lines, "Agent: Mia, workspace ", "the card names the agent and its workspace")
	require.Contains(t, lines, "Name: Main account", "without a label the login is \"Main account\"")

	// The card asks for the two website fields: user name (plain) and
	// password.
	require.Len(t, states[0].Fields, 2, "the website card has two fields")
	require.Equal(t, "username", states[0].Fields[0].Key, "the first field is the user name")
	require.NotNil(t, states[0].Fields[0].Plain, "the user name field is marked plain")
	require.True(t, *states[0].Fields[0].Plain, "the user name shows while it is typed")
	require.Equal(t, "password", states[0].Fields[1].Key, "the second field is the password")
	require.Nil(t, states[0].Fields[1].Plain, "the password is an ordinary secret field")

	// Without a word from the person: the conversation carries exactly one
	// person message (the opener), no ask_user question is raised anywhere,
	// and no turn ran beyond the agent's own three steps.
	entries, err := w.al.GetSessionStore().ReadTranscript(chatSession)
	require.NoError(t, err, "the conversation reads back")
	personWords := 0
	for _, e := range entries {
		if e.Role == "user" {
			personWords++
		}
		require.NotContains(t, e.Content, "ask_user_question",
			"the ask is the card, never an ask_user question")
	}
	require.Equal(t, 1, personWords, "only the opening message came from the person; got %d", personWords)
	require.Equal(t, 3, w.provider.CallCount(),
		"exactly the agent's three steps ran; no turn without the person")
}

// TestParity_S024_2_CardSave_ContinuesSignsInAnswersHelloMia — covers S-024.2:
// "after S-024.1 | the person saves user name and password | Without another
// message the agent goes on, signs in and answers with 'Hello Mia'."
//
// Planted mistake that turns it red: the save stores nothing, the save
// waits for another person message, the continuation is not exactly one
// turn, the typed values miss the page or the server refuses them, or the
// account page never shows the greeting the spec names.
func TestParity_S024_2_CardSave_ContinuesSignsInAnswersHelloMia(t *testing.T) {
	pages := startTalk24Pages(t)
	w := newTalk24Loop(t)
	w.allow(t, "browser_navigate", "browser_type", "browser_click", "browser_get_text", "request_secret")

	chatSession, requestID := w.raiseCard(t, pages, "t24-2-open", "t24-2-type", "t24-2-ask")
	ictx, err := w.al.GetSessionStore().ResolveInteractionContext(chatSession)
	require.NoError(t, err, "the chat session's ancestry resolves")

	// The person saves user name and password in the card — the page's
	// accepted values, keyed by the card's own field keys.
	values := map[string]string{"username": talk24User, "password": talk24Pass}
	submitted, err := w.al.SecretRequests().Submit(requestID, ictx.Owner, gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err, "the person saves the card")
	require.Equal(t, "submitted", submitted.Card.State, "the save landed")
	require.Len(t, submitted.Card.ReferenceNames, 1, "one stored reference")
	stored, err := w.store.Get(submitted.Card.ReferenceNames[0])
	require.NoError(t, err, "the stored login is readable under its reference")
	require.Equal(t, talk24Pass, stored, "the saved password is stored under its reference")

	// Without another message: the save itself publishes the continuation
	// wake, and the wake carries no value (FR-041).
	wake := talk24TakeWake(t, w.bus, requestID)
	require.NotContains(t, wake.Content, talk24Pass, "FR-041: the wake never carries a value")
	require.NotContains(t, wake.Content, talk24User, "the user name is not for the wake")

	// The continuation's script is set before the wake is dispatched: fill
	// both fields from the saved login, sign in, then read the account page.
	w.provider.
		WithToolCalls([]providers.ToolCall{autoToolCall("t24-2-fill", "browser_type",
			`{"fields":[{"selector":"#username","saved_login":"username"},{"selector":"#password","saved_login":"password"}]}`)}).
		WithToolCalls([]providers.ToolCall{autoToolCall("t24-2-send", "browser_click",
			`{"selector":"#signin"}`)}).
		WithToolCalls([]providers.ToolCall{autoToolCall("t24-2-nav", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, pages.base+"/account"))}).
		WithToolCalls([]providers.ToolCall{autoToolCall("t24-2-read", "browser_get_text",
			`{"selector":"body"}`)}).
		WithText("The account page greeting is read.")
	_, _, err = w.al.processMessage(context.Background(), wake)
	require.NoError(t, err, "the save's continuation is dispatched on the real loop")
	require.Eventually(t, func() bool { return w.provider.CallCount() == 8 },
		30*time.Second, 50*time.Millisecond,
		"the continuation runs its whole script (3 asking steps + 5 continuation steps)")

	// The page server received the exact saved values and accepted them,
	// exactly once.
	require.Eventually(t, func() bool { return len(pages.signIns()) == 1 },
		30*time.Second, 50*time.Millisecond, "exactly one sign-in attempt reached the page server")
	attempt := pages.signIns()[0]
	require.True(t, attempt.OK, "the saved credentials are accepted by the page")
	require.Equal(t, talk24User, attempt.User, "the saved user name was typed")
	require.Equal(t, talk24Pass, attempt.Pass, "the saved password was typed")

	// The account page answers with the greeting the spec names — the
	// greeting only renders for a signed-in cookie, so this proves the
	// sign-in worked end to end.
	readRes := toolResultText(t, w.provider, "t24-2-read")
	require.Contains(t, readRes, "Hello Mia", "the account page says \"Hello Mia\"; got: %s", readRes)

	// Exactly one continuation: no second wake, and no turn beyond the
	// scripted five steps (the CallCount check above already fixed the
	// count; the negative wake poll closes the loop).
	talk24RequireNoWake(t, w.bus, requestID, 1500*time.Millisecond)
}
