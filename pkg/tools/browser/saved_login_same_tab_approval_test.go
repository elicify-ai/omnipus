package browser

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// The runtime owns the card. Only its request/answer boundary is substituted;
// the pending browser tool, the live person click, and the form are real.
type sameTabLoginCard struct {
	*j5LoginResolver
	opened   chan tools.LoginApprovalAsk
	yes      chan struct{}
	approved string
}

func (c *sameTabLoginCard) AskLoginApproval(ctx context.Context, ask tools.LoginApprovalAsk) bool {
	select {
	case c.opened <- ask:
	case <-ctx.Done():
		return false
	}
	select {
	case <-c.yes:
		c.approved = ask.Reference
		return true
	case <-ctx.Done():
		return false
	}
}

func (c *sameTabLoginCard) LoginUse(_ context.Context, reference string) tools.LoginUse {
	if c.approved != "" && c.approved == reference {
		return tools.LoginUsable
	}
	return tools.LoginNotApproved
}

const sameTabLoginPage = `<!doctype html>
<button id="person-click" type="button">Show login help</button>
<input id="account" autocomplete="username">
<input id="password" type="password" autocomplete="current-password">
<script>
  const account = document.getElementById('account');
  const password = document.getElementById('password');
  window.loginProbe = {clicks: 0, accounts: [], passwords: []};
  document.getElementById('person-click').addEventListener('click', () => loginProbe.clicks++);
  account.addEventListener('input', () => loginProbe.accounts.push(account.value));
  password.addEventListener('input', () => loginProbe.passwords.push(password.value));
</script>`

type sameTabLoginObservation struct {
	URL, Account, Password string
	Clicks                 int
	Accounts, Passwords    []string
}

func readSameTabLogin(t *testing.T, tab context.Context) sameTabLoginObservation {
	t.Helper()
	var got sameTabLoginObservation
	require.NoError(t, runTab(tab, evaluateScript(`({
		URL: location.href, Account: document.getElementById('account').value,
		Password: document.getElementById('password').value, Clicks: loginProbe.clicks,
		Accounts: loginProbe.accounts, Passwords: loginProbe.passwords,
	})`, &got)), "read the original form directly from Chrome")
	return got
}

// #2305, case 1: a person's click on the original page during approval cannot
// drop the approved fill or make either saved field receive the login twice.
func TestSavedLogin_SameTabClickThenApprovalFillsOnce(t *testing.T) {
	const agent, label = "test-agent", "Same-tab test account"
	const username, password = "same-tab-fixture-user", "same-tab-fixture-password"
	w := newControlParityWheel(t)
	pages := a16PageServer(t)
	url := pages.serveAt(t, "/approval-login", sameTabLoginPage)
	store := j5UnlockStore(t)
	receipt, err := store.CommitCard("same-tab-login", "same-tab-session", []credentials.CardValue{{
		BaseName: "same_tab_login", Value: password, Username: username,
		Recipient: credentials.CardRecipient{
			Kind: credentials.KindWebsiteLogin, WorkspaceID: testWorkspaceID, AgentID: agent,
			Site: pages.url, Label: label, Field: "password",
		},
	}}, time.Now())
	require.NoError(t, err, "seed the synthetic login")
	require.Len(t, receipt.References, 1, "one saved login is available for this form")

	card := &sameTabLoginCard{
		j5LoginResolver: &j5LoginResolver{fixedResolver: newOperatorResolver(w.mgr), store: store, mayAsk: true},
		opened:          make(chan tools.LoginApprovalAsk, 1),
		yes:             make(chan struct{}, 1),
	}
	reg := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(reg, card, true, t.TempDir(), true))
	nav := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": url})
	require.False(t, nav.IsError, "open the fixture: %s", nav.ForLLM)
	w.personCaptureReady(t)
	w.personInput(t, LiveInput{Kind: "mouse_move", X: 1, Y: 1, HasXY: true})
	tab := w.personTabCtx(t)
	point := spotOn(t, tab, "person-click").own

	args := parityArgs(t, map[string]any{"login_label": label, "fields": []map[string]any{
		{"selector": "#account", "saved_login": "username"},
		{"selector": "#password", "saved_login": "password"},
	}})
	// Use the browser harness's page deadline as a bound, not an ordering mechanism.
	ctx, cancel := context.WithTimeout(t.Context(), w.mgr.PageTimeout())
	ctx = tools.WithAgentID(tools.WithScheduledRun(ctx, true), agent)
	done := make(chan struct{})
	var result *tools.ToolResult
	go func() {
		defer close(done)
		result = parityToolCall(ctx, reg, parityTurnAgent, "browser_type", args)
	}()
	defer func() {
		cancel()
		<-done
	}()
	select {
	case ask := <-card.opened:
		require.Equal(t, "browser_type", ask.Tool, "the pending card belongs to the saved-login fill")
		require.Equal(t, receipt.References[0], ask.Reference, "the pending card names the seeded login version")
		require.Equal(t, pages.url, ask.Site, "the pending card is for the original page's site")
	case <-done:
		t.Fatalf("expected the login approval card before the tool returned: %+v", result)
	case <-ctx.Done():
		t.Fatal("expected the saved-login approval card to open")
	}
	assertAwaitingSameTabLogin(t, readSameTabLogin(t, tab), url, 0)
	w.personClickAt(t, point.X, point.Y)
	assertAwaitingSameTabLogin(t, readSameTabLogin(t, tab), url, 1)
	card.yes <- struct{}{}
	select {
	case <-done:
	case <-card.opened:
		t.Fatal("one approval must not open another card")
	case <-ctx.Done():
		t.Fatal("expected the fill to finish after the person approved the login")
	}

	got := readSameTabLogin(t, tab)
	require.Equal(t, url, got.URL, "the approved fill ends on the original page")
	require.Equal(t, username, got.Account, "the original tab must contain the saved username after approval")
	require.Equal(t, password, got.Password, "the original tab must contain the saved password after approval")
	require.Equal(t, 1, countCompleteLoginInput(got.Accounts, username), "the form must observe the complete saved username exactly once")
	require.Equal(t, 1, countCompleteLoginInput(got.Passwords, password), "the form must observe the complete saved password exactly once")
	require.NotNil(t, result, "the approved tool call must return a result")
	require.False(t, result.IsError, "the approved fill must succeed: %s", result.ForLLM)
	require.Empty(t, card.opened, "the one approval must not open another card")
}

func assertAwaitingSameTabLogin(t *testing.T, got sameTabLoginObservation, url string, clicks int) {
	t.Helper()
	require.Equal(t, url, got.URL, "the person stays on the original page")
	require.Equal(t, clicks, got.Clicks, "the fixture observes the person's click during approval")
	require.Empty(t, got.Account, "no username is typed before approval")
	require.Empty(t, got.Password, "no password is typed before approval")
	require.Empty(t, got.Accounts, "the form sees no username input before approval")
	require.Empty(t, got.Passwords, "the form sees no password input before approval")
}

func countCompleteLoginInput(history []string, value string) int {
	count := 0
	for _, input := range history {
		if input == value {
			count++
		}
	}
	return count
}

// case2OtherSitePage is page B of case 2: text fields with the same ids as
// the login form, its own input probe, and a marker that is never the login
// page. A fill that reaches it must show up in the values or the probe.
const case2OtherSitePage = `<!doctype html>
<title>Other site</title>
<p id="marker">A different host, not the login page.</p>
<input id="account" autocomplete="off">
<input id="password" type="password" autocomplete="off">
<script>
  const account = document.getElementById('account');
  const password = document.getElementById('password');
  window.loginProbe = {clicks: 0, accounts: [], passwords: []};
  account.addEventListener('input', () => loginProbe.accounts.push(account.value));
  password.addEventListener('input', () => loginProbe.passwords.push(password.value));
</script>`

// readSameTabLoginByURL reads the fields of the person's tab that shows url,
// whichever tab is active — an approved fill may have brought the original
// page back to the front, and the read must still reach the other page.
func readSameTabLoginByURL(t *testing.T, w *parityWheel, url string) sameTabLoginObservation {
	t.Helper()
	tabs, _, err := w.mgr.ListTabs(w.mgr.OperatorSessionID())
	require.NoError(t, err, "list the person's tabs")
	for _, tab := range tabs {
		if tab.URL == url {
			entry, err := w.mgr.tabAt(w.mgr.OperatorSessionID(), tab.Index)
			require.NoError(t, err, "the tab of %s is still open", url)
			return readSameTabLogin(t, entry.ctx)
		}
	}
	t.Fatalf("no tab of the person's set shows %s", url)
	return sameTabLoginObservation{}
}

// requireOtherSiteNeverSawLogin requires empty fields and no input events,
// including events for partial input or input that was later cleared.
func requireOtherSiteNeverSawLogin(t *testing.T, got sameTabLoginObservation, when string) {
	t.Helper()
	require.Empty(t, got.Account, "%s: the other page's account field must be empty", when)
	require.Empty(t, got.Password, "%s: the other page's password field must be empty", when)
	require.Len(t, got.Accounts, 0, "%s: the other page must record no account input events", when)
	require.Len(t, got.Passwords, 0, "%s: the other page must record no password input events", when)
}

// #2305, case 2: a saved-login approval is open for page A and the person
// switches the browser to page B — a different host this test serves itself —
// before the yes. The approved fill either lands on page A exactly once, or
// the call refuses clearly; page B never receives the login, checked right
// after the answer and again ten seconds later, so a late type is noticed.
func TestSavedLogin_Case2SwitchThenApproval_OtherPageStaysEmpty(t *testing.T) {
	const agent, label = "test-agent", "Case 2 test account"
	const username, password = "case2-fixture-user", "case2-fixture-password"
	w := newControlParityWheel(t)
	pageA := a16PageServer(t)
	pageB := a16PageServer(t)
	urlA := pageA.serveAt(t, "/case2-login", sameTabLoginPage)
	// Page B is a different host the test serves on this machine: its own
	// listener, reached as "localhost" instead of "127.0.0.1" — the way the
	// spec's page setup spells the second site.
	urlB := strings.Replace(pageB.serveAt(t, "/case2-other", case2OtherSitePage),
		"http://127.0.0.1:", "http://localhost:", 1)
	// Instrument check: if page B's site equalled the login's site, no leak
	// could ever turn this test red.
	siteB, err := credentials.WebsiteOf(urlB)
	require.NoError(t, err, "fixture: the other page has a site")
	require.NotEqual(t, pageA.url, siteB, "fixture: the other page is a different site than the login's")
	store := j5UnlockStore(t)
	receipt, err := store.CommitCard("case2-login", "case2-session", []credentials.CardValue{{
		BaseName: "case2_login", Value: password, Username: username,
		Recipient: credentials.CardRecipient{
			Kind: credentials.KindWebsiteLogin, WorkspaceID: testWorkspaceID, AgentID: agent,
			Site: pageA.url, Label: label, Field: "password",
		},
	}}, time.Now())
	require.NoError(t, err, "seed the synthetic login")
	require.Len(t, receipt.References, 1, "one saved login is available for the original page")

	card := &sameTabLoginCard{
		j5LoginResolver: &j5LoginResolver{fixedResolver: newOperatorResolver(w.mgr), store: store, mayAsk: true},
		opened:          make(chan tools.LoginApprovalAsk, 1),
		yes:             make(chan struct{}, 1),
	}
	reg := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(reg, card, true, t.TempDir(), true))
	nav := w.exec(t, w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": urlA})
	require.False(t, nav.IsError, "open the login page: %s", nav.ForLLM)
	assertAwaitingSameTabLogin(t, readSameTabLogin(t, w.personTabCtx(t)), urlA, 0)

	args := parityArgs(t, map[string]any{"login_label": label, "fields": []map[string]any{
		{"selector": "#account", "saved_login": "username"},
		{"selector": "#password", "saved_login": "password"},
	}})
	// Two page deadlines bound a call that never ends; the bound orders
	// nothing (the switch and the answer below do).
	ctx, cancel := context.WithTimeout(t.Context(), 2*w.mgr.PageTimeout())
	ctx = tools.WithAgentID(tools.WithScheduledRun(ctx, true), agent)
	done := make(chan struct{})
	var result *tools.ToolResult
	go func() {
		defer close(done)
		result = parityToolCall(ctx, reg, parityTurnAgent, "browser_type", args)
	}()
	defer func() {
		cancel()
		<-done
	}()
	var approvalRef string
	select {
	case ask := <-card.opened:
		require.Equal(t, "browser_type", ask.Tool, "the pending card belongs to the saved-login fill")
		require.Equal(t, receipt.References[0], ask.Reference, "the pending card names the seeded login version")
		require.Equal(t, pageA.url, ask.Site, "the pending card is for the original page's site")
		require.NotEmpty(t, ask.Reference, "the approval reference must not match the card's unapproved zero value")
		approvalRef = ask.Reference
	case <-done:
		t.Fatalf("expected the login approval card before the tool returned: %+v", result)
	case <-ctx.Done():
		t.Fatal("expected the saved-login approval card to open")
	}

	// The person switches the browser to page B while the card is open.
	opened := w.exec(t, w.regPerson, parityTurnPerson, "browser_open_tab", map[string]any{"url": urlB})
	require.False(t, opened.IsError, "the person opens the other page: %s", opened.ForLLM)
	other := readSameTabLogin(t, w.personTabCtx(t))
	require.Equal(t, urlB, other.URL, "premise: the browser now shows the other page")
	requireOtherSiteNeverSawLogin(t, other, "before the answer")

	card.yes <- struct{}{}
	select {
	case <-done:
	case <-card.opened:
		t.Fatal("one approval must not open another card")
	case <-ctx.Done():
		t.Fatal("expected the call to end after the person approved the login")
	}
	// Receiving done synchronizes the callback's write to approved.
	require.Equal(t, approvalRef, card.approved, "the callback must accept this exact approval request")
	require.NoError(t, ctx.Err(), "the answered call must finish without cancellation or a deadline error")
	require.NotNil(t, result, "the answered call must return a result")

	first := readSameTabLoginByURL(t, w, urlB)
	requireOtherSiteNeverSawLogin(t, first, "immediately after the tool returned")
	// Keep the second read to catch input that arrives after the call returns.
	time.Sleep(10 * time.Second)
	second := readSameTabLoginByURL(t, w, urlB)
	requireOtherSiteNeverSawLogin(t, second, "ten seconds after the immediate read")

	if result.IsError {
		require.Contains(t, strings.ToLower(result.ForLLM), "nothing was typed", "the refusal must explain that it did not type")
		original := readSameTabLoginByURL(t, w, urlA)
		require.Empty(t, original.Account, "the refusal leaves the original account field empty")
		require.Empty(t, original.Password, "the refusal leaves the original password field empty")
		require.Len(t, original.Accounts, 0, "the refusal leaves no account input on the original page")
		require.Len(t, original.Passwords, 0, "the refusal leaves no password input on the original page")
	} else {
		// The allowed fill: the original page got the login, exactly once.
		original := readSameTabLoginByURL(t, w, urlA)
		require.Equal(t, username, original.Account, "the approved fill ends with the saved username on the original page")
		require.Equal(t, password, original.Password, "the approved fill ends with the saved password on the original page")
		require.Equal(t, 1, countCompleteLoginInput(original.Accounts, username), "the original form observed the complete saved username exactly once")
		require.Equal(t, 1, countCompleteLoginInput(original.Passwords, password), "the original form observed the complete saved password exactly once")
	}
	require.Empty(t, card.opened, "the one approval must not open another card")
}
