package agent

// parity_s024_login_card_test.go — the whole-program rows of FR-024/FR-041
// covered here (S-024.12, S-024.15, S-024.16) in pkg/agent: the real loop,
// the real browser (Chrome), the real page server, the real card machinery;
// the model is a script (parity_login_fire_fixture_test.go).
//
// Oracle: browser-agent-parity-spec.md —
//
//	S-024.12: "after S-024.2 and .3 | search chat, requests to the model,
//	          logs, audit | MARKER-P1!x nowhere."
// S-024.15 and S-024.16: after a saved card wakes a new turn, the agent signs
// in through normal tabs. The page receives the saved identity exactly once.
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
// The card save starts one continuation that signs in on the existing tab.
func TestParity_S024_15_CardSaveSignsInOnExistingTabOnce(t *testing.T) {
	pages := browserpages.Start(t)
	w := newParityFireLoop(t, true)
	logBuf := parityFireLogCapture(t)
	w.allow(t, "browser_navigate", "browser_type", "browser_click",
		"request_secret")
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

	w.personActsInTab(t, chatSession)

	// The person saves the card. One new turn follows — the save's wake.
	values := map[string]string{"username": browserpages.LoginUser, "password": browserpages.LoginPassword}
	_, err = w.al.SecretRequests().Submit(requestID, ictx.Owner, gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err, "the person saves the card")
	wake := parityS024TakeWake(t, w.bus, requestID)

	// Continue on the existing sign-in page.
	w.provider.setScript(chatSession, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-15-fill", "browser_type",
			`{"fields":[{"selector":"#username","saved_login":"username"},{"selector":"#password","saved_login":"password"}]}`)}},
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-15-send", "browser_click",
			`{"selector":"#signin"}`)}},
		{Content: "s024-15 signed in.", FinishReason: "stop"},
	})
	_, _, err = w.al.processMessage(context.Background(), wake)
	require.NoError(t, err, "the save's continuation is dispatched on the real loop")

	// The sign-in is filled, accepted, and the only one.
	require.Eventually(t, func() bool { return w.provider.resultForCall(chatSession, "s024-15-send") != "" },
		30*time.Second, 50*time.Millisecond, "the sign-in ran on the existing tab")
	fillRes := w.provider.resultForCall(chatSession, "s024-15-fill")
	require.Contains(t, fillRes, "filled", "the fill's result says \"filled\"; got: %s", fillRes)
	require.Eventually(t, func() bool { return len(pages.Of("login")) == 1 },
		30*time.Second, 50*time.Millisecond, "the server counted one sign-in")
	requireS024AcceptedIdentity(t, pages)

	// Exactly one new turn ran: the setup consumed two scripted responses and
	// the continuation three — no other model call happened.
	require.Eventually(t, func() bool { return w.provider.callCount(chatSession) == 5 },
		10*time.Second, 50*time.Millisecond, "exactly one new turn ran after the save (S-024.15)")

	rows := readAudit()
	w.sweepPassword(t, logBuf, rows, browserpages.LoginPassword, "S-024.15")
}

// ---------------------------------------------------------------------------
// Both turns open a normal tab and leave their actions in the audit.
func TestParity_S024_16_CardSaveSignsInAndAuditsBothTurns(t *testing.T) {
	pages := browserpages.Start(t)
	w := newParityFireLoop(t, true)
	logBuf := parityFireLogCapture(t)
	w.allow(t, "browser_navigate", "browser_type", "browser_click",
		"browser_open_tab", "browser_list_tabs", "request_secret")
	readAudit := parityLoginLiveAudit(t, w.al)
	site := parityFireSite(pages)

	// Open a starting page in the chat session.
	w.provider.setDefault([]providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{autoToolCall("s024-16-warm", "browser_navigate",
			fmt.Sprintf(`{"url":%q}`, pages.MainURL("/form")))}},
		{Content: "s024-16 warm-up done.", FinishReason: "stop"},
	})
	warmup := parityFireChatTurn(t, w.al, "look at my browser tabs")
	parityFireWaitTurnSettled(t, w.al, warmup)
	chatSession := warmup

	personTabSet := w.personActsInTab(t, chatSession)
	require.Equal(t, chatSession, personTabSetSessionID(t, personTabSet),
		"activity belongs to the chat session's tab set")

	// Turn A opens the login page, lists the tabs and asks for the card.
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

	look1 := w.provider.resultForCall(chatSession, "s024-16-look1")
	require.Contains(t, look1, pages.MainURL("/login"), "turn A lists the sign-in tab")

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

	// The continuation opens a normal tab and signs in.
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

	require.Eventually(t, func() bool { return w.provider.resultForCall(chatSession, "s024-16-tab2") != "" },
		30*time.Second, 50*time.Millisecond, "the continuation opened its tab")

	// One accepted sign-in, on the new tab.
	require.Eventually(t, func() bool { return w.provider.resultForCall(chatSession, "s024-16-send") != "" },
		30*time.Second, 50*time.Millisecond, "the sign-in ran on the new tab")
	require.Eventually(t, func() bool { return len(pages.Of("login")) == 1 },
		30*time.Second, 50*time.Millisecond, "the server counted one sign-in")
	requireS024AcceptedIdentity(t, pages)

	// Exactly the scripted turns ran: warm-up two responses, turn A three
	// (parks at the ask), the new turn four — nothing else.
	require.Eventually(t, func() bool { return w.provider.callCount(chatSession) == 9 },
		10*time.Second, 50*time.Millisecond, "exactly one new turn ran after the save (S-024.16)")

	// Re-read after the new turn: neither its audit entries nor a late leak
	// can hide behind an earlier snapshot.
	rows := readAudit()
	require.Len(t, auditRowsFor(rows, audit.EventBrowserAction, "browser_open_tab"), 2,
		"both turns' tab opens are in the final audit (S-024.16)")
	require.Len(t, auditRowsFor(rows, audit.EventBrowserPasswordFilled, ""), 1,
		"the new turn's password fill is in the final audit (S-024.16)")
	w.sweepPassword(t, logBuf, rows, browserpages.LoginPassword, "S-024.16")
}

// personTabSetSessionID reads the chat session ID out of its tab-set key.
func personTabSetSessionID(t *testing.T, tabSet string) string {
	t.Helper()
	_, owner, ok := strings.Cut(tabSet, "/")
	require.True(t, ok, "the tab set renders as key/owner; got %q", tabSet)
	require.True(t, strings.HasPrefix(owner, "session:"), "the activity belongs to a session tab set; got %q", owner)
	return strings.TrimPrefix(owner, "session:")
}

func requireS024AcceptedIdentity(t *testing.T, pages *browserpages.Server) {
	t.Helper()
	signIns := pages.Of("login")
	require.Len(t, signIns, 1, "exactly one sign-in reached the page")
	require.Equal(t, true, signIns[0].Det["ok"], "the page accepted the sign-in")
	require.Equal(t, browserpages.LoginUser, signIns[0].Det["username"], "saved username reached the page")
	require.True(t, signIns[0].Det["password"] == browserpages.LoginPassword, "saved password reached the page (value withheld)")
}
