package agent

// parity_s024_login_card_test.go — the whole-program rows of FR-024/FR-041
// this run owns (S-024.12, S-024.15, S-024.16) in pkg/agent: the real loop,
// the real browser (Chrome), the real page server, the real card machinery;
// the model is a script (parity_login_fire_fixture_test.go).
//
// Oracle: browser-agent-parity-spec.md —
//
//	S-024.12: "after S-024.2 and .3 | search chat, requests to the model,
//	          logs, audit | MARKER-P1!x nowhere."
//	S-024.15: "the agent met /login in the normal tabs; the card is open; a
//	          person takes the wheel and types in /form | the person saves
//	          the card | One new turn; the wheel stays with the person. A
//	          call in the normal tabs: M-67. The agent opens /login in a tab
//	          of its own and signs in; the server counted one sign-in. The
//	          person's tab, text and cursor are unchanged. When the turn
//	          ends, the agent's tab is gone."
//	S-024.16: "a person drives and types in /form; the agent met /login in a
//	          tab of its own; the card is open | first look at the tabs; then
//	          the person saves the card | The agent's tab is gone with the
//	          pause. Then as in S-024.15, in a tab with a new identity."
//
// The row's password is the spec's own invented value (the oracle's search
// value). It is swept through the conversation, the requests to the model,
// the program log and the audit log, and every leak assertion withholds the
// haystack (a failing assertion can never print the value into the test
// log).

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// parityS024P1Marker is S-024.12's spec-named password (SC-002's search
// value): the person saves it through the card, the fill types it, and it
// must appear in none of the four places.
const parityS024P1Marker = "MARKER-P1!x"

// parityS024TakeWake takes the save's continuation wake from the bus. The
// wake sits on the channel after Submit published it; the poll is bounded so
// a missing wake fails the row instead of hanging it.
func parityS024TakeWake(t *testing.T, msgBus *bus.MessageBus, requestID string) bus.InboundMessage {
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

// ---------------------------------------------------------------------------
// S-024.12 — happy: after S-024.2 and .3 — the card was saved (the person
// typed user name and password into it) and a fields fill typed the saved
// values at the page. Search chat, requests to the model, logs, audit:
// MARKER-P1!x nowhere (SC-002, FR-041).
//
// Planted mistake: any of the four places carries the value — the saved
// conversation, the requests to the model, the program log, the audit log —
// or the fill never really pulled the stored secret (then the page would not
// have received the marker and the sweep would prove nothing).
// ---------------------------------------------------------------------------

func TestParity_S024_12_PasswordNowhere_AfterCardSaveAndFieldsFill(t *testing.T) {
	pages := browserpages.Start(t)
	w := newParityFireLoop(t, true)
	logBuf := parityFireLogCapture(t)
	w.allow(t, "browser_navigate", "browser_type", "browser_click", "request_secret")
	readAudit := parityS022Audit(t, w.al)
	site := parityFireSite(pages)

	// FR-024 flow steps 1–2: the agent meets /login, types saved_login and is
	// refused with M-40 (no login for the site); it asks with request_secret;
	// the turn parks and waits for the person. The asking turn runs on a real
	// chat session the way a chat frame carries a message — a card is asked
	// where a person reads and answers it — and the park is read back below
	// as the pending card with no fourth model call.
	w.provider.setDefault([]providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-12-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, pages.MainURL("/login")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-12-type", "browser_type",
			`{"selector":"#password","saved_login":"password"}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-12-ask", "request_secret",
			fmt.Sprintf(`{"website":%q,"purpose":%q}`, site, talk24CardPurpose))}},
	})
	chatSession := parityFireChatTurn(t, w.al, "sign in to the shop")
	parityFireWaitTurnSettled(t, w.al, chatSession)

	typeRes := w.provider.resultForCall(chatSession, "s024-12-type")
	require.Contains(t, typeRes, "no login is saved for "+site,
		"M-40's fixed part with the exact site; got: %s", typeRes)
	require.Contains(t, typeRes, `Ask for it now with request_secret and website "`+site+`"`,
		"M-40's ask instruction; got: %s", typeRes)

	// The card the agent's own request_secret call raised is pending under the
	// chat session; its owner is the session ancestry's owner, the same
	// derivation the registry itself makes. The request id reads back from
	// the pending card's snapshot: the parked ask's own result never reaches
	// a fourth model call, which the call-count assertion below pins.
	ictx, err := w.al.GetSessionStore().ResolveInteractionContext(chatSession)
	require.NoError(t, err, "the chat session's ancestry resolves")
	states := w.al.SecretRequests().Snapshot(ictx.Owner, chatSession)
	require.Len(t, states, 1, "one pending website card; got %d", len(states))
	require.Equal(t, "pending", states[0].State, "the card is open")
	requestID := states[0].RequestId
	require.Equal(t, 3, w.provider.callCount(chatSession),
		"the ask parked the turn: exactly the three scripted calls ran, nothing beyond the card")

	// The person saves: user name and the spec's marker as the password.
	values := map[string]string{"username": browserpages.LoginUser, "password": parityS024P1Marker}
	submitted, err := w.al.SecretRequests().Submit(requestID, ictx.Owner, gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err, "the person saves the card")
	require.Equal(t, "submitted", submitted.Card.State, "the save landed")
	require.Len(t, submitted.Card.ReferenceNames, 1, "one stored reference")
	value, err := w.store.Get(submitted.Card.ReferenceNames[0])
	require.NoError(t, err, "the stored login is readable under its reference")
	require.True(t, value == parityS024P1Marker, "the saved password is the marker (value withheld)")

	// The save's wake goes on WITHOUT another message from the person
	// (S-024.2's half). The wake carries no value (FR-041).
	wake := parityS024TakeWake(t, w.bus, requestID)
	parityFireNoSecretIn(t, "the save's wake", wake.Content, parityS024P1Marker)

	// The continuation fills both fields from the saved login and signs in
	// (S-024.3's half). Its script is set before the wake is dispatched: the
	// continuation runs on the same session.
	w.provider.setScript(chatSession, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-12-fill", "browser_type",
			`{"fields":[{"selector":"#username","saved_login":"username"},{"selector":"#password","saved_login":"password"}]}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-12-send", "browser_click",
			`{"selector":"#signin"}`)}},
		{Content: "s024-12 fill done.", FinishReason: "stop"},
	})
	_, _, err = w.al.processMessage(context.Background(), wake)
	require.NoError(t, err, "the save's continuation is dispatched on the real loop")

	require.Eventually(t, func() bool { return w.provider.resultForCall(chatSession, "s024-12-fill") != "" },
		30*time.Second, 50*time.Millisecond, "the continuation's fill ran")
	fillRes := w.provider.resultForCall(chatSession, "s024-12-fill")
	require.Contains(t, fillRes, "filled", "the fill's result says \"filled\" (FR-024 step 4); got: %s", fillRes)

	// The page server received the exact saved values (the page records every
	// attempt; the marker is not the page's own password, so the row's oracle
	// is "received", not "accepted").
	require.Eventually(t, func() bool { return len(pages.Of("login")) == 1 },
		30*time.Second, 50*time.Millisecond, "the sign-in attempt reached the page server")
	signIns := pages.Of("login")
	user, _ := signIns[0].Det["username"].(string)
	require.Equal(t, browserpages.LoginUser, user, "the saved user name was typed")
	typed, _ := signIns[0].Det["password"].(string)
	require.True(t, typed == parityS024P1Marker, "the page received the saved password exactly (value withheld)")

	// The oracle: the marker is in no chat, no request to the model, no log
	// entry and no audit row (SC-002, FR-041; the four places the row names).
	rows := readAudit()
	w.sweepPassword(t, logBuf, rows, parityS024P1Marker, "S-024.12")
}

// ---------------------------------------------------------------------------
// S-024.15 — alternate: the agent met /login in the normal tabs; the card is
// open; a person takes the wheel (and types in /form — hands-on); the person
// saves the card.
//
// One new turn; the wheel stays with the person. A call in the normal tabs:
// M-67. The agent opens /login in a tab of its own and signs in; the server
// counted one sign-in. When the turn ends, the agent's tab is gone.
//
// Hands-on remainder (not automatable here): the person's typing in /form,
// their cursor and text untouched by the agent's tab, and the person's tab
// staying in front — the in-product row set carries them with screenshots.
// ---------------------------------------------------------------------------

func TestParity_S024_15_PersonDrives_OwnTabSignIn_TabGoneAtTurnEnd(t *testing.T) {
	pages := browserpages.Start(t)
	w := newParityFireLoop(t, true)
	logBuf := parityFireLogCapture(t)
	w.allow(t, "browser_navigate", "browser_type", "browser_click",
		"browser_open_tab", "browser_list_tabs", "request_secret")
	readAudit := parityS022Audit(t, w.al)
	site := parityFireSite(pages)

	// The setup turn: the agent meets /login in the normal tabs and asks; the
	// turn parks with the card open. It runs on a real chat session the way a
	// chat frame carries a message — a card is asked where a person reads and
	// answers it.
	w.provider.setDefault([]providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-15-open", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, pages.MainURL("/login")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-15-ask", "request_secret",
			fmt.Sprintf(`{"website":%q,"purpose":%q}`, site, talk24CardPurpose))}},
	})
	chatSession := parityFireChatTurn(t, w.al, "sign in to the shop")
	parityFireWaitTurnSettled(t, w.al, chatSession)

	// The request id reads back from the pending card's snapshot: the parked
	// ask's own result never reaches a further model call.
	ictx, err := w.al.GetSessionStore().ResolveInteractionContext(chatSession)
	require.NoError(t, err, "the chat session's ancestry resolves")
	states := w.al.SecretRequests().Snapshot(ictx.Owner, chatSession)
	require.Len(t, states, 1, "the card is open")
	requestID := states[0].RequestId

	// The person takes the wheel over the chat session's tab set (the
	// mechanical half of "a person takes the wheel and types in /form").
	personTabSet := w.personTakesWheel(t, chatSession)

	// The person saves the card. One new turn follows — the save's wake.
	values := map[string]string{"username": browserpages.LoginUser, "password": browserpages.LoginPassword}
	_, err = w.al.SecretRequests().Submit(requestID, ictx.Owner, gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err, "the person saves the card")
	wake := parityS024TakeWake(t, w.bus, requestID)

	// The new turn's script: a call in the normal tabs (refused, M-67), then
	// its own tab — open /login there, look at the tabs, fill, sign in.
	w.provider.setScript(chatSession, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-15-type", "browser_type",
			`{"selector":"#password","saved_login":"password"}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-15-tab", "browser_open_tab",
			fmt.Sprintf(`{"url":%q}`, pages.MainURL("/login")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-15-look", "browser_list_tabs", `{}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-15-fill", "browser_type",
			`{"fields":[{"selector":"#username","saved_login":"username"},{"selector":"#password","saved_login":"password"}]}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-15-send", "browser_click",
			`{"selector":"#signin"}`)}},
		{Content: "s024-15 signed in on my own tab.", FinishReason: "stop"},
	})
	_, _, err = w.al.processMessage(context.Background(), wake)
	require.NoError(t, err, "the save's continuation is dispatched on the real loop")

	// The normal-tabs call is refused with M-67, word for word (the message
	// list's M-67; the refusal names browser_open_tab).
	require.Eventually(t, func() bool { return w.provider.resultForCall(chatSession, "s024-15-type") != "" },
		30*time.Second, 50*time.Millisecond, "the new turn's first call ran")
	typeRes := w.provider.resultForCall(chatSession, "s024-15-type")
	require.Contains(t, typeRes, "a person is driving the browser, so nothing was done. "+
		"They have not given it back. Open a tab of your own with browser_open_tab to go on, or wait for the person's message.",
		"M-67 word for word (S-024.15); got: %s", typeRes)

	// The own tab: browser_open_tab acted in the agent's own set.
	require.Eventually(t, func() bool { return w.provider.resultForCall(chatSession, "s024-15-tab") != "" },
		30*time.Second, 50*time.Millisecond, "browser_open_tab ran")
	tabRes := w.provider.resultForCall(chatSession, "s024-15-tab")
	require.Contains(t, tabRes, "agent_tabs", "the tab belongs to the agent's own set; got: %s", tabRes)
	lookRes := w.provider.resultForCall(chatSession, "s024-15-look")
	require.Contains(t, lookRes, "agent_tabs", "the tab listing shows the agent's own tab; got: %s", lookRes)

	// The sign-in on the own tab: filled, accepted, and the only one.
	require.Eventually(t, func() bool { return w.provider.resultForCall(chatSession, "s024-15-send") != "" },
		30*time.Second, 50*time.Millisecond, "the sign-in ran on the agent's own tab")
	fillRes := w.provider.resultForCall(chatSession, "s024-15-fill")
	require.Contains(t, fillRes, "filled", "the fill's result says \"filled\"; got: %s", fillRes)
	require.Eventually(t, func() bool { return len(pages.Of("login")) == 1 },
		30*time.Second, 50*time.Millisecond, "the server counted one sign-in")
	ok, _ := pages.Of("login")[0].Det["ok"].(bool)
	require.True(t, ok, "the sign-in was accepted")

	// Exactly one new turn ran: the setup consumed two scripted responses and
	// the continuation six — no other model call happened.
	require.Eventually(t, func() bool { return w.provider.callCount(chatSession) == 8 },
		10*time.Second, 50*time.Millisecond, "exactly one new turn ran after the save (S-024.15)")

	// The wheel stays with the person through the save and the turn.
	require.True(t, w.al.BrowserManagers()[0].Live().IsStoodDown(personTabSet),
		"the wheel stays with the person (S-024.15)")

	// When the turn ends, the agent's tab is gone: the turn's tab set (named
	// in the open_tab audit row) is no longer open.
	rows := readAudit()
	actions := auditRowsFor(rows, audit.EventBrowserAction, "browser_open_tab")
	require.Len(t, actions, 1, "one open_tab action is audited; got %d", len(actions))
	details, _ := actions[0]["details"].(map[string]any)
	require.NotNil(t, details, "the open_tab row carries its details")
	turnOwner, _ := details["tab_owner"].(string)
	require.True(t, strings.HasPrefix(turnOwner, "turn:"), "the tab set is the agent's own turn set; got %q", turnOwner)
	bkey, _ := details["browsing_key"].(string)
	require.NotEmpty(t, bkey, "the row names the browsing key")
	turnKey := bkey + "/" + turnOwner
	require.Eventually(t, func() bool {
		state, _, _, err := w.al.BrowserManagers()[0].ListTabsState(turnKey)
		return err == nil && state != browser.TabStateOpen
	}, 30*time.Second, 50*time.Millisecond, "the agent's own tab is gone when the turn ends (S-024.15)")

	// The deferral is audited, and no action row exists for the refused call.
	require.Len(t, auditRowsFor(rows, audit.EventBrowserControlDeferred, "browser_type"), 1,
		"the M-67 deferral is audited")
	w.sweepPassword(t, logBuf, rows, browserpages.LoginPassword, "S-024.15")
}

// ---------------------------------------------------------------------------
// S-024.16 — alternate: a person drives (and types in /form — hands-on); the
// agent met /login in a tab of its own; the card is open. First look at the
// tabs; then the person saves the card.
//
// The agent's tab is gone with the pause (the turn's own tabs close when the
// turn parks). Then as in S-024.15, the sign-in happens in a tab with a new
// identity — the new turn's own set, not the closed one.
//
// Hands-on remainder (not automatable here): the person's typing in /form,
// their cursor and text untouched, the person's tab staying in front.
// ---------------------------------------------------------------------------

func TestParity_S024_16_PersonDrives_OldTabGoneWithPause_NewIdentitySignIn(t *testing.T) {
	pages := browserpages.Start(t)
	w := newParityFireLoop(t, true)
	logBuf := parityFireLogCapture(t)
	w.allow(t, "browser_navigate", "browser_type", "browser_click",
		"browser_open_tab", "browser_list_tabs", "request_secret")
	readAudit := parityLoginLiveAudit(t, w.al)
	site := parityFireSite(pages)

	// The warm-up: the person's own page opens in the chat session's tab set
	// ("a person drives and types in /form"), so the fixture can name that set
	// for the wheel take. The person is not driving yet; no setup claim is
	// touched. The turn runs on a real chat session the way a chat frame
	// carries a message.
	w.provider.setDefault([]providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-16-warm", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, pages.MainURL("/form")))}},
		{Content: "s024-16 warm-up done.", FinishReason: "stop"},
	})
	warmup := parityFireChatTurn(t, w.al, "look at my browser tabs")
	parityFireWaitTurnSettled(t, w.al, warmup)
	chatSession := warmup

	// The person takes the wheel (the mechanical half of "a person drives and
	// types in /form").
	personTabSet := w.personTakesWheel(t, chatSession)
	require.Equal(t, chatSession, personTabSetSessionID(t, personTabSet),
		"the wheel holds the chat session's tab set")

	// The agent's turn A, while the person drives: it opens a tab of its own
	// (met /login there), first looks at the tabs, asks; the turn parks with
	// the card open.
	w.provider.setScript(chatSession, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-16-tab1", "browser_open_tab",
			fmt.Sprintf(`{"url":%q}`, pages.MainURL("/login")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-16-look1", "browser_list_tabs", `{}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-16-ask", "request_secret",
			fmt.Sprintf(`{"website":%q,"purpose":%q}`, site, talk24CardPurpose))}},
	})
	// Turn A is the session's SECOND message: the settle wait holds until one
	// MORE answer than the warm-up left is on the record, so turn A runs as
	// its own turn and cannot ride the warm-up's.
	answersAfterWarmup := parityFireAssistantCount(t, w.al, chatSession)
	parityFireDispatchChatTurn(t, w.al, chatSession, "sign in to the shop")
	parityFireWaitTurnSettledAfter(t, w.al, chatSession, answersAfterWarmup)

	// The first look showed the agent's own tab.
	look1 := w.provider.resultForCall(chatSession, "s024-16-look1")
	require.Contains(t, look1, "agent_tabs", "turn A's look shows the agent's own tab; got: %s", look1)

	// The pause (turn A parked): the agent's tab is gone with it.
	turnKeyA := parityS024TurnKey(t, readAudit, "browser_open_tab", 1)
	require.Eventually(t, func() bool {
		state, _, _, err := w.al.BrowserManagers()[0].ListTabsState(turnKeyA)
		return err == nil && state != browser.TabStateOpen
	}, 30*time.Second, 50*time.Millisecond, "the agent's tab is gone with the pause (S-024.16)")

	// The person saves the card; the wake starts the new turn. The request id
	// reads back from the pending card's snapshot: the parked ask's own
	// result never reaches a further model call.
	ictx, err := w.al.GetSessionStore().ResolveInteractionContext(chatSession)
	require.NoError(t, err, "the chat session's ancestry resolves")
	states := w.al.SecretRequests().Snapshot(ictx.Owner, chatSession)
	require.Len(t, states, 1, "the card the ask raised is open; got %d", len(states))
	requestID := states[0].RequestId
	values := map[string]string{"username": browserpages.LoginUser, "password": browserpages.LoginPassword}
	_, err = w.al.SecretRequests().Submit(requestID, ictx.Owner, gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err, "the person saves the card")
	wake := parityS024TakeWake(t, w.bus, requestID)

	// The new turn, as in S-024.15: a tab with a NEW identity, then the
	// sign-in on it.
	w.provider.setScript(chatSession, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-16-tab2", "browser_open_tab",
			fmt.Sprintf(`{"url":%q}`, pages.MainURL("/login")))}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-16-fill", "browser_type",
			`{"fields":[{"selector":"#username","saved_login":"username"},{"selector":"#password","saved_login":"password"}]}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-16-send", "browser_click",
			`{"selector":"#signin"}`)}},
		{Content: "s024-16 signed in on a new tab.", FinishReason: "stop"},
	})
	_, _, err = w.al.processMessage(context.Background(), wake)
	require.NoError(t, err, "the save's continuation is dispatched on the real loop")

	// The new tab is a NEW identity: a different turn set than the closed one.
	require.Eventually(t, func() bool { return w.provider.resultForCall(chatSession, "s024-16-tab2") != "" },
		30*time.Second, 50*time.Millisecond, "the new turn opened its tab")
	tab2 := w.provider.resultForCall(chatSession, "s024-16-tab2")
	require.Contains(t, tab2, "agent_tabs", "the new tab belongs to the agent's own set; got: %s", tab2)
	turnKeyB := parityS024TurnKey(t, readAudit, "browser_open_tab", 2)
	require.NotEqual(t, turnKeyA, turnKeyB, "the sign-in's tab has a new identity (S-024.16)")

	// One accepted sign-in, on the new tab.
	require.Eventually(t, func() bool { return w.provider.resultForCall(chatSession, "s024-16-send") != "" },
		30*time.Second, 50*time.Millisecond, "the sign-in ran on the new tab")
	require.Eventually(t, func() bool { return len(pages.Of("login")) == 1 },
		30*time.Second, 50*time.Millisecond, "the server counted one sign-in")
	ok, _ := pages.Of("login")[0].Det["ok"].(bool)
	require.True(t, ok, "the sign-in was accepted")

	// Exactly the scripted turns ran: warm-up two responses, turn A three
	// (parks at the ask), the new turn four — nothing else.
	require.Eventually(t, func() bool { return w.provider.callCount(chatSession) == 9 },
		10*time.Second, 50*time.Millisecond, "exactly one new turn ran after the save (S-024.16)")

	// The wheel stayed with the person throughout.
	require.True(t, w.al.BrowserManagers()[0].Live().IsStoodDown(personTabSet),
		"the wheel stays with the person (S-024.16)")

	// When the new turn ends, its tab is gone too.
	require.Eventually(t, func() bool {
		state, _, _, err := w.al.BrowserManagers()[0].ListTabsState(turnKeyB)
		return err == nil && state != browser.TabStateOpen
	}, 30*time.Second, 50*time.Millisecond, "the new turn's tab is gone when the turn ends")

	// Re-read after the new turn: neither its audit entries nor a late leak
	// can hide behind the snapshot used to identify the first tab.
	rows := readAudit()
	require.Len(t, auditRowsFor(rows, audit.EventBrowserAction, "browser_open_tab"), 2,
		"both turns' tab opens are in the final audit (S-024.16)")
	require.Len(t, auditRowsFor(rows, audit.EventBrowserPasswordFilled, ""), 1,
		"the new turn's password fill is in the final audit (S-024.16)")
	w.sweepPassword(t, logBuf, rows, browserpages.LoginPassword, "S-024.16")
}

// personTabSetSessionID reads the chat session's id back out of the wheel's
// tab-set key ("<browsingKey>/session:<sessionID>").
func personTabSetSessionID(t *testing.T, tabSet string) string {
	t.Helper()
	_, owner, ok := strings.Cut(tabSet, "/")
	require.True(t, ok, "the tab set renders as key/owner; got %q", tabSet)
	require.True(t, strings.HasPrefix(owner, "session:"), "the wheel holds a session's tab set; got %q", owner)
	return strings.TrimPrefix(owner, "session:")
}

// parityS024TurnKey reads the Nth open_tab action's turn tab-set key out of
// the audit ("<browsingKey>/turn:<turnID>").
func parityS024TurnKey(t *testing.T, readAudit func() []map[string]any, tool string, ordinal int) string {
	t.Helper()
	actions := auditRowsFor(readAudit(), audit.EventBrowserAction, tool)
	require.GreaterOrEqual(t, len(actions), ordinal, "%d open_tab actions audited; got %d", ordinal, len(actions))
	details, _ := actions[ordinal-1]["details"].(map[string]any)
	require.NotNil(t, details, "the open_tab row carries its details")
	turnOwner, _ := details["tab_owner"].(string)
	require.True(t, strings.HasPrefix(turnOwner, "turn:"), "the tab set is a turn set; got %q", turnOwner)
	bkey, _ := details["browsing_key"].(string)
	require.NotEmpty(t, bkey, "the row names the browsing key")
	return bkey + "/" + turnOwner
}
