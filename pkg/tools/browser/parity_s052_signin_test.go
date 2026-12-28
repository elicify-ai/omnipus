package browser

// parity_s052_signin_test.go — FR-052, the second step of a sign-in. This
// file carries the rows that are decidable against the tools alone; the
// rows that drive a card while the call waits (S-052.1 to .15, .21 to .23)
// follow once the tools consume the sign-in card interface, and the sweeps
// (S-052.16 to .20) run after those. The rows about the card server itself
// (S-052.28 to .32) belong to the card's own test area.
//
// Oracles: the spec's FR-052 table, the message table (M-13, M-36, M-107)
// and the rows S-052.24, S-052.26, S-024.23 — never the tool texts.

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// TestParity_S052_26_AskPersonStandsAlone_M13_M36 — FR-052 refuses text,
// saved_login, fields and state "download" with M-13, and a browser_steps
// step with M-36. clear and timeout_ms are ignored: a card is shown, and its
// answer (not either option) decides what happens. Only the person is scripted.
func TestParity_S052_26_AskPersonStandsAlone_M13_M36(t *testing.T) {
	s, cards := newS05226SignIn(t)
	registry := s.registry

	needTool(t, registry, "browser_type", "FR-052/S-052.26")
	words := "Type the code the site sent you"
	wantM13 := func(res *tools.ToolResult, stage string) {
		t.Helper()
		require.NotNil(t, res)
		require.True(t, res.IsError, "%s must be refused (M-13); got: %s", stage, res.ForLLM)
		ref := refusalOf(t, res)
		require.Contains(t, ref, "can't be used together", "%s: M-13; got: %s", stage, ref)
		require.Contains(t, ref, "ask_person", "%s: M-13 names the option; got: %s", stage, ref)
		require.Contains(t, ref, "Nothing was done.", "%s: M-13; got: %s", stage, ref)
	}

	res := parityExec(t, registry, "browser_type", map[string]any{
		"selector": "#code", "ask_person": words, "text": "481516"})
	wantM13(res, "with text")
	res = parityExec(t, registry, "browser_type", map[string]any{
		"selector": "#code", "ask_person": words,
		"saved_login": "password", "login_label": "Main account"})
	wantM13(res, "with saved_login")
	res = parityExec(t, registry, "browser_type", map[string]any{
		"ask_person": words,
		"fields": []any{
			map[string]any{"selector": "#code", "text": "481516"},
		}})
	wantM13(res, "with fields")
	res = parityExec(t, registry, "browser_wait", map[string]any{
		"selector": "#code", "ask_person": words, "state": "download"})
	wantM13(res, "with state download")

	// As a step of browser_steps the whole call is refused with M-36,
	// naming the step: those runs have a time limit of their own.
	steps := []any{
		map[string]any{"tool": "browser_type",
			"arguments": map[string]any{"selector": "#code", "ask_person": words}},
	}
	stepsCtx := WithStepRunner(context.Background(), &a25StepRunner{registry: registry})
	res = parityExecCtx(t, registry, "browser_steps", stepsCtx, map[string]any{"steps": steps})
	require.NotNil(t, res)
	require.True(t, res.IsError, "the steps call is refused (M-36); got: %s", res.ForLLM)
	ref := refusalOf(t, res)
	require.Contains(t, ref, "step 1 (browser_type)",
		"M-36 names the step; got: %s", ref)
	require.Contains(t, ref, "No step was run.",
		"M-36: nothing was done; got: %s", ref)

	// All five prohibited combinations still do nothing and raise no card.
	require.Equal(t, "", formValue(t, registry, "#code"),
		"nothing was typed (spec S-052.26)")
	require.Empty(t, cards.registry.Snapshot(cards.owner, cards.sid), "S-052.26: no refused combination raised a card")
	require.Empty(t, cards.asked, "none of the refused calls reached the card service")

	t.Run("clear_is_ignored_card_then_code_replaces_old_value", func(t *testing.T) {
		require.Equal(t, "old", s.eval(t, "document.getElementById('code').value = 'old'"))
		before := len(cards.asked)
		submitted := make(chan bool, 1)
		cards.onOpen = func(id string) {
			require.True(t, s.eval(t, "document.getElementById('code').value") == "old",
				"FR-052: clear had no effect before the person answered (value withheld)")
			go cards.submit(id, map[string]string{"code": testCode}, submitted)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		result := parityExecCtx(t, registry, "browser_type", ctx, map[string]any{
			"selector": "#code", "ask_person": words, "clear": true,
		})
		require.Len(t, cards.asked, before+1, "FR-052: clear must not prevent the card")
		require.Equal(t, tools.SignInAsk{Site: s.pages.url, Words: words, Field: true}, cards.asked[before])
		require.False(t, result.IsError, "FR-052: clear is ignored, not a refusal")
		require.Equal(t, "filled", decodeJSON(t, result.ForLLM)["state"])
		require.True(t, s.eval(t, "document.getElementById('code').value") == testCode,
			"FR-052: the person's code replaced the old value (value withheld)")
		require.False(t, strings.Contains(result.ForLLM, testCode), "the result never repeats the person's code (value withheld)")
		cards.requireSubmitted(t, submitted)
	})
	t.Run("timeout_ms_is_ignored_card_waits_for_its_own_answer", func(t *testing.T) {
		before := len(cards.asked)
		const option = 100 // deliberately shorter than the person's delay
		const answerAfter = 250 * time.Millisecond
		submitted := make(chan bool, 1)
		cards.onOpen = func(id string) {
			timer := time.AfterFunc(answerAfter, func() { cards.submit(id, map[string]string{}, submitted) })
			t.Cleanup(func() { timer.Stop() })
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		started := time.Now()
		result := parityExecCtx(t, registry, "browser_wait", ctx, map[string]any{
			// An already-present element legitimately skips the card.
			"selector": "#signed-in", "ask_person": words, "timeout_ms": option,
		})
		require.Len(t, cards.asked, before+1, "FR-052: timeout_ms must not prevent the card")
		require.Equal(t, tools.SignInAsk{Site: s.pages.url, Words: words, Field: false}, cards.asked[before])
		require.GreaterOrEqual(t, time.Since(started), answerAfter, "FR-052: the ordinary timeout did not end the card's wait")
		require.False(t, result.IsError, "FR-052: the card's answer settles the call")
		got := decodeJSON(t, result.ForLLM)
		require.Equal(t, false, got["found"], "the page has not shown the sign-in indicator")
		require.Equal(t, "The person says it is done, but the page has not changed yet. Look at the page before you go on.", got["note"],
			"a phone confirmation says what the person did, not that sign-in succeeded")
		cards.requireSubmitted(t, submitted)
	})
}

// Use the real card service so the test observes the durable first ending,
// not the browser tool's sequence of cleanup calls.
type s05226CardResolver struct {
	*j5LoginResolver
	registry   *secretrequest.Registry
	sid, owner string
	asked      []tools.SignInAsk
	latestID   string
	onOpen     func(string)
}

func newS05226SignIn(t *testing.T) (*signInTest, *s05226CardResolver) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	store, err := session.NewUnifiedStore(filepath.Join(home, "sessions"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	const agentID = "mia"
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", agentID)
	require.NoError(t, err)
	owner := "sign-in-test-owner"
	require.NoError(t, store.SetMeta(meta.ID, session.MetaPatch{Owner: &owner}))
	cfg := &config.Config{Agents: config.AgentsConfig{List: []config.AgentConfig{{ID: agentID, Name: "Mia"}}}}
	cards := &s05226CardResolver{sid: meta.ID, owner: owner, registry: secretrequest.NewRegistry(secretrequest.Options{
		Sessions: store, Config: func() *config.Config { return cfg },
	})}
	t.Cleanup(cards.registry.InterruptSignIns)
	s := &signInTest{registry: tools.NewToolRegistry(), pages: a16PageServer(t)}
	s.mgr = registerToolsForTestAs(t, s.registry, parityCfg(t), security.NewSSRFChecker([]string{"127.0.0.1", "localhost"}),
		func(mgr *BrowserManager) ManagerResolver {
			cards.j5LoginResolver = &j5LoginResolver{fixedResolver: newFixedResolver(mgr)}
			return cards
		})
	parityNavigate(t, s.registry, s.pages.serveAt(t, "/step", `<!doctype html><input id="code" autocomplete="one-time-code">`))
	return s, cards
}

func (c *s05226CardResolver) OpenSignInCard(ctx context.Context, ask tools.SignInAsk) (tools.SignInCard, error) {
	c.asked = append(c.asked, ask)
	card, err := c.registry.OpenSignInCard(ctx, secretrequest.SignInRequest{
		SessionID: c.sid, AgentID: "mia", ChatID: "chat",
		Site: ask.Site, Words: ask.Words, Field: ask.Field, Limit: 20 * time.Second,
	})
	if err != nil {
		return nil, err
	}
	for _, rec := range c.registry.Snapshot(c.owner, c.sid) {
		if rec.State == "pending" {
			c.latestID = rec.RequestId
			if c.onOpen != nil {
				c.onOpen(rec.RequestId)
			}
			return card, nil
		}
	}
	return nil, errors.New("the sign-in card was not published as pending")
}

func (c *s05226CardResolver) submit(id string, values map[string]string, done chan<- bool) {
	rec, err := c.registry.Submit(id, c.owner, gen.SecretSubmitRequest{Values: &values})
	done <- err == nil && rec.Card.State == "submitted"
}

func (c *s05226CardResolver) requireSubmitted(t *testing.T, done <-chan bool) {
	t.Helper()
	select {
	case ok := <-done:
		require.True(t, ok, "the real card service accepted the person's answer and returned submitted")
	case <-time.After(10 * time.Second):
		t.Fatal("the real card service did not finish the submission")
	}
	rec, err := c.registry.Get(c.latestID, c.owner)
	require.NoError(t, err)
	require.Equal(t, "submitted", rec.Card.State, "cleanup cannot change the card's final state")
}

// TestParity_S052_24_HandoverRefusedOnPasswordOrCode_M107 — browser_handover
// refuses with M-107 while the page shows a password field or a field for a
// one-time code, naming the way that works instead, and nothing is handed
// over (spec S-052.24; FR-052's "A card before a handover"). RED on a tree
// without the check: there the handover goes out.
func TestParity_S052_24_HandoverRefusedOnPasswordOrCode_M107(t *testing.T) {
	cfg := parityCfg(t)
	cfg.TakeControlEnabled = true // the row needs the handover to reach the page check
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	registry := tools.NewToolRegistry()
	mgr := registerToolsForTestAs(t, registry, cfg, ssrf,
		func(mgr *BrowserManager) ManagerResolver {
			// No M-40b exception: this agent may ask for a stored login.
			return &s052HandoverResolver{fixedResolver: newFixedResolver(mgr), j3LoginAccess: j3LoginAccess{mayAsk: true}}
		})
	pages := parityPages(t)

	wantM107 := func(res *tools.ToolResult, way, stage string) {
		t.Helper()
		require.NotNil(t, res)
		require.True(t, res.IsError, "%s must be refused (M-107); got: %s", stage, res.ForLLM)
		ref := refusalOf(t, res)
		require.Contains(t, ref, "this page asks for a",
			"%s: M-107 names the kind of field; got: %s", stage, ref)
		require.Contains(t, ref, way,
			"%s: M-107 names the way that works instead; got: %s", stage, ref)
		require.Contains(t, ref, "person_asked",
			"%s: M-107 names the way out; got: %s", stage, ref)
	}

	// A password field: the way is the stored login.
	parityNavigate(t, registry, pages.MainURL("/login"))
	res := parityExec(t, registry, "browser_handover", map[string]any{
		"reason": "the person can finish the sign-in"})
	wantM107(res, "request_secret", "the password field")
	require.False(t, mgr.Live().IsStoodDown(testSessionID), "the password refusal did not hand over (S-052.24)")

	// A field for a one-time code: the way is ask_person.
	parityNavigate(t, registry, pages.MainURL("/code"))
	res = parityExec(t, registry, "browser_handover", map[string]any{
		"reason": "the person can give the code"})
	wantM107(res, "ask_person", "the one-time-code field")
	require.False(t, mgr.Live().IsStoodDown(testSessionID), "the code refusal did not hand over (S-052.24)")

	// Nothing was handed over: the tab still works for the agent.
	read := parityExec(t, registry, "browser_get_text", map[string]any{"selector": "#code-title"})
	require.NotNil(t, read)
	require.False(t, read.IsError,
		"nothing was handed over: the tab still answers to the agent; got: %s", read.ForLLM)
	require.Contains(t, read.ForLLM, "Enter the code",
		"the tab is still where it was; got: %s", read.ForLLM)
}

// TestParity_S024_23_TwoPages_SavedLogin_NoCard — a stored login across a
// sign-in that is split over two pages at one address: the user name goes
// in on the first page, "Next" leads to the password at the same address,
// and the sign-in ends signed in. No card is raised (spec S-024.23).
func TestParity_S024_23_TwoPages_SavedLogin_NoCard(t *testing.T) {
	store := credentials.NewStore(t.TempDir() + "/credentials.json")
	key := make([]byte, 32)
	for i := range key {
		key[i] = 0x72
	}
	require.NoError(t, store.UnlockWithKey(key))
	t.Cleanup(store.Close)

	srv := parityPages(t)
	site, err := credentials.WebsiteOf(srv.MainURL("/two-pages"))
	require.NoError(t, err, "fixture: the sign-in page is a website")
	_, err = store.CommitCard("s024-23-req", "s024-23-session", []credentials.CardValue{
		{
			BaseName: "s024_23_login",
			Recipient: credentials.CardRecipient{
				Kind:        credentials.KindWebsiteLogin,
				WorkspaceID: testWorkspaceID,
				Site:        site,
				Label:       "Main account",
				Field:       "password",
			},
			Value:    browserpages.LoginPassword,
			Username: browserpages.LoginUser,
		},
	}, time.Now())
	require.NoError(t, err, "fixture: commit one login with its user name and password")

	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	registry := tools.NewToolRegistry()
	registerToolsForTestAs(t, registry, parityCfg(t), ssrf,
		func(mgr *BrowserManager) ManagerResolver {
			return &j4LoginResolver{fixedResolver: newFixedResolver(mgr), store: store}
		})

	needTool(t, registry, "browser_type", "FR-024/S-024.23")
	parityNavigate(t, registry, srv.MainURL("/two-pages"))

	res := parityExec(t, registry, "browser_type", map[string]any{
		"selector": "#user", "saved_login": "username", "login_label": "Main account"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the user name goes in; got: %s", res.ForLLM)
	require.Equal(t, browserpages.LoginUser, formValue(t, registry, "#user"),
		"the stored user name is in the field (spec S-024.23)")
	require.NotContains(t, res.ForLLM, "card",
		"no card is raised for a stored login; got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_click", map[string]any{"selector": "#next"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "Next leads to the password page; got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_type", map[string]any{
		"selector": "#password", "saved_login": "password", "login_label": "Main account"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the password goes in on the second page; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "card",
		"no card is raised for a stored login; got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_click", map[string]any{"selector": "#signin"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the sign-in goes through; got: %s", res.ForLLM)

	parityNavigate(t, registry, srv.MainURL("/account"))

	// The account page greets, which needs both the cookie and the token:
	// the two-page sign-in really signed the site's markers in.
	require.Eventually(t, func() bool {
		read := parityExec(t, registry, "browser_get_text", map[string]any{"selector": "#greeting"})
		return read != nil && !read.IsError && containsJSONText(t, read.ForLLM, "Hello Mia")
	}, 10*time.Second, 200*time.Millisecond,
		"the account page shows Hello Mia after the two-page sign-in (spec S-024.23)")
}

// containsJSONText reports whether a get_text result's JSON carries text
// with the given part.
func containsJSONText(t *testing.T, forLLM, part string) bool {
	t.Helper()
	m := decodeJSON(t, forLLM)
	text, _ := m["text"].(string)
	return strings.Contains(text, part)
}
