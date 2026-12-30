package browser

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/target"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// chatsInSharedTabs is the shared tabs of a workspace with several chats, without Chrome.
type chatsInSharedTabs struct {
	m   *BrowserManager
	sid string
}

func newChatsInSharedTabs(t *testing.T) chatsInSharedTabs {
	t.Helper()
	m := newTestManagerWithFakeTabs(t)
	return chatsInSharedTabs{m, sessionKey(testKey, TabOwnerWorkspace())}
}

// call is one call of the tool by the chat.
func (c chatsInSharedTabs) call(t *testing.T, chat, tool string) context.Context {
	t.Helper()
	home, err := TabOwnerSession(chat)
	require.NoError(t, err)
	ctx := tools.WithTranscriptSessionID(tools.WithAgentID(t.Context(), "agent"), chat)
	call := &browserCall{tool: tool, scope: turnScope{mgr: c.m, key: testKey, home: home, owner: TabOwnerWorkspace(), sid: c.sid}}
	return context.WithValue(ctx, currentCallKey{}, call)
}

// opens lets the chat open a tab, which comes to the front.
func (c chatsInSharedTabs) opens(t *testing.T, chat string) *tabEntry {
	t.Helper()
	opened, err := c.m.openTab(c.call(t, chat, openTabToolName), c.sid)
	require.NoError(t, err)
	require.Same(t, opened.entry, c.front())
	return opened.entry
}

// personOpens lets a person open a tab.
func (c chatsInSharedTabs) personOpens(t *testing.T) *tabEntry {
	t.Helper()
	opened, err := c.m.openTab(t.Context(), c.sid)
	require.NoError(t, err)
	c.personChooses(t, opened.entry)
	return opened.entry
}

func (c chatsInSharedTabs) personChooses(t *testing.T, tab *tabEntry) {
	t.Helper()
	_, err := c.m.SwitchTabContext(t.Context(), c.sid, tab.publicID())
	require.NoError(t, err)
	c.m.PersonActedInTabs(c.sid)
}

func (c chatsInSharedTabs) front() *tabEntry {
	c.m.mu.Lock()
	defer c.m.mu.Unlock()
	return c.m.sessions[c.sid].active()
}

// typesInto checks which tab an action of the chat gets that names none.
func (c chatsInSharedTabs) typesInto(t *testing.T, chat string, want *tabEntry) {
	t.Helper()
	got, err := c.m.SessionContext(c.call(t, chat, "browser_type"), c.sid)
	require.NoError(t, err)
	require.True(t, got == want.ctx, "%s must work in its own tab", chat)
}

func (c chatsInSharedTabs) refused(t *testing.T, chat, want string) {
	t.Helper()
	got, err := c.m.SessionContext(c.call(t, chat, "browser_type"), c.sid)
	require.Nil(t, got)
	require.EqualError(t, err, want)
}

func TestEachChatStaysInTheTabItOpened(t *testing.T) {
	c := newChatsInSharedTabs(t)
	c.personOpens(t)
	a, b := c.opens(t, "a"), c.opens(t, "b")
	for range 2 {
		c.typesInto(t, "a", a)
		c.typesInto(t, "b", b)
		require.Same(t, b, c.front(), "the person's view must not jump")
	}
}

func TestChatWhoseTabIsGoneIsRefused(t *testing.T) {
	c := newChatsInSharedTabs(t)
	c.personOpens(t)
	a, b := c.opens(t, "a"), c.opens(t, "b")
	_, _, err := c.m.closeTab(c.call(t, "b", "browser_close_tab"), c.sid, a)
	require.NoError(t, err)
	for range 2 {
		c.refused(t, "a", "That tab is no longer open. List the tabs again.")
	}
	c.typesInto(t, "b", b)
}

func TestChatHearsOfThePersonsTabAndGoesOnThere(t *testing.T) {
	c := newChatsInSharedTabs(t)
	person := c.personOpens(t)
	c.opens(t, "a")
	c.opens(t, "b")
	c.personChooses(t, person)
	for _, chat := range []string{"a", "b"} {
		_, err := c.m.SessionContext(c.call(t, chat, "browser_type"), c.sid)
		require.ErrorContains(t, err, "A person has switched to another tab since you last looked")
		c.typesInto(t, chat, person)
	}
}

func TestChatWithoutATabBeginsInThePersonsTab(t *testing.T) {
	c := newChatsInSharedTabs(t)
	person := c.personOpens(t)
	c.typesInto(t, "new", person)
	a := c.opens(t, "a")
	c.personChooses(t, a)
	c.typesInto(t, "newer", a)
	c.refused(t, "new", c.m.errUnseenTab(c.sid).Error())
}

// The person looks on at the tab of a chat. Their own older tab is behind it, and a chat
// that begins now has no business there.
func TestChatWithoutATabLeavesThePersonsTabBehindAlone(t *testing.T) {
	c := newChatsInSharedTabs(t)
	person := c.personOpens(t)
	a := c.opens(t, "a")
	c.refused(t, "new", c.noTabText(person, a))
	own := c.navigates(t, "new")
	require.NotNil(t, own, "an address opens a tab of its own")
	c.typesInto(t, "new", own)
	c.typesInto(t, "a", a)
	require.Zero(t, person.inUse, "nobody works in the person's tab")
}

// noTabText is what a chat without a tab reads while these are open.
func (c chatsInSharedTabs) noTabText(open ...*tabEntry) string {
	names := make([]string, 0, len(open))
	for _, tab := range open {
		names = append(names, tab.publicID()+" "+bareAddress(tab.url))
	}
	return "You have no tab yet (open now: " + strings.Join(names, ", ") + "). Nothing was done. " +
		"Choose one with browser_switch_tab or open your own with browser_open_tab."
}

// navigates lets the chat open an address without naming a tab. It returns the tab that was
// opened for it, nil when it had one.
func (c chatsInSharedTabs) navigates(t *testing.T, chat string) *tabEntry {
	t.Helper()
	got, opened, err := c.m.tabForAddress(c.call(t, chat, "browser_navigate"), c.sid)
	require.NoError(t, err)
	require.NotNil(t, got)
	if opened == nil {
		return nil
	}
	tab := c.front()
	require.True(t, got == tab.ctx)
	require.Equal(t, tab.publicID(), opened.ID, "the answer names the new tab")
	return tab
}

func (c chatsInSharedTabs) closes(t *testing.T, chat string, tab *tabEntry) {
	t.Helper()
	_, err := c.m.closeForChat(c.call(t, chat, "browser_close_tab"), c.sid, tab)
	require.NoError(t, err)
}

// chooses lets the chat put a tab in front, as browser_switch_tab does.
func (c chatsInSharedTabs) chooses(t *testing.T, chat string, tab *tabEntry) {
	t.Helper()
	ctx, at := c.call(t, chat, "browser_switch_tab"), time.Now().UnixNano()
	_, err := c.m.switchTab(ctx, c.sid, tab)
	require.NoError(t, err)
	c.m.personInputOf(c.sid).seen.Store(agentInChat(ctx), lastLook{tab.ctx, at})
}

func TestChatThatClosesItsTabGoesBackToTheOneBefore(t *testing.T) {
	t.Run("its own", func(t *testing.T) {
		c := newChatsInSharedTabs(t)
		c.personOpens(t)
		first, second := c.opens(t, "a"), c.opens(t, "a")
		b := c.opens(t, "b")
		c.closes(t, "a", second)
		c.typesInto(t, "a", first)
		require.Same(t, b, c.front(), "the person's view must not jump")
	})
	t.Run("the person's", func(t *testing.T) {
		c := newChatsInSharedTabs(t)
		person := c.personOpens(t)
		c.opens(t, "b")
		c.chooses(t, "a", person)
		own := c.opens(t, "a")
		c.closes(t, "a", own)
		require.Same(t, person, c.front(), "the person sees where the chat goes on")
		c.typesInto(t, "a", person)
	})
	t.Run("the one that its popup came out of", func(t *testing.T) {
		c := newChatsInSharedTabs(t)
		c.personOpens(t)
		a := c.opens(t, "a")
		c.typesInto(t, "a", a)
		c.m.personInputOf(c.sid).last.Store(0) // no person acts here
		popup, _ := c.popsUp(t, a)
		require.Same(t, popup, c.front())
		c.typesInto(t, "a", popup)
		c.closes(t, "a", popup)
		c.typesInto(t, "a", a)
	})
}

// There is always a tab. The one that takes the place of the only one belongs to the chat.
func TestChatThatClosesTheOnlyTabGoesOnInItsReplacement(t *testing.T) {
	c := newChatsInSharedTabs(t)
	own := c.opens(t, "a")
	c.closes(t, "a", own)
	next := c.front()
	require.NotSame(t, own, next)
	c.typesInto(t, "a", next)
	require.Nil(t, c.navigates(t, "a"), "an address needs no second tab")
	require.Same(t, next, c.front())
}

func TestChatThatClosesItsTabNeverGoesToThatOfAnotherChat(t *testing.T) {
	c := newChatsInSharedTabs(t)
	person := c.personOpens(t)
	b := c.opens(t, "b")
	c.chooses(t, "a", b)
	own := c.opens(t, "a")
	c.closes(t, "a", own)
	require.Same(t, b, c.front())
	c.refused(t, "a", c.noTabText(person, b))
	again := c.navigates(t, "a")
	require.NotNil(t, again, "one step is enough to go on")
	c.typesInto(t, "a", again)
	c.typesInto(t, "b", b)
}

func TestChatWithATabOpensAddressesInIt(t *testing.T) {
	c := newChatsInSharedTabs(t)
	person := c.personOpens(t)
	require.Nil(t, c.navigates(t, "a"), "the person's tab is in front")
	c.typesInto(t, "a", person)
	c.closes(t, "b", person) // another chat takes it away
	_, opened, err := c.m.tabForAddress(c.call(t, "a", "browser_navigate"), c.sid)
	require.Nil(t, opened)
	require.EqualError(t, err, "That tab is no longer open. List the tabs again.")
}

func TestChatWithoutATabIsToldWhenNoneCanBeOpened(t *testing.T) {
	c := newChatsInSharedTabs(t)
	c.personOpens(t)
	a := c.opens(t, "a")
	c.m.memoryPressureFn = func(int) (bool, bool) { return true, true }
	got, opened, err := c.m.tabForAddress(c.call(t, "new", "browser_navigate"), c.sid)
	require.Nil(t, got)
	require.Nil(t, opened)
	require.ErrorIs(t, err, errMemoryPressureTabOpen)
	require.Same(t, a, c.front())
	require.Len(t, c.m.sessions[c.sid].tabs, 2)
}

// The same through the tools, with real pages: what the agents are told, and that no page of
// anybody else changes.
func TestChatWithoutATabGetsOneByOpeningAnAddress(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	keys, form := srv.MainURL("/keys"), srv.MainURL("/form")
	second := secondAgentRegistry(t, w, "second-chat")
	do := func(reg *tools.ToolRegistry, turn, tool string, args map[string]any) map[string]any {
		t.Helper()
		result := boundedParityTabCall(t, reg, turn, tool, args)
		require.False(t, result.IsError, "%s: %s", tool, result.ForLLM)
		return decodeFirstJSON(t, result.ForLLM)
	}
	do(w.regPerson, parityTurnPerson, "browser_navigate", map[string]any{"url": keys})
	first := do(w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": form})
	refused := boundedParityTabCall(t, second, parityTurnHelper, "browser_get_text", map[string]any{"selector": "body"})
	require.True(t, refused.IsError)
	require.Contains(t, refused.ForLLM, "You have no tab yet (open now: ")

	for range 2 { // the second time after it has closed its only tab
		opened := do(second, parityTurnHelper, "browser_navigate", map[string]any{"url": form})
		id, _ := opened["new_tab_id"].(string)
		require.NotEmpty(t, id)
		require.Equal(t, true, opened["opened_new_tab"])
		require.Equal(t, "opened and switched to new tab "+id+": "+form, opened["note"])
		again := do(second, parityTurnHelper, "browser_navigate", map[string]any{"url": keys})
		require.NotContains(t, again, "opened_new_tab", "it has a tab now")
		closed := do(second, parityTurnHelper, "browser_close_tab", map[string]any{"tab_id": id})
		require.NotContains(t, closed, "active_tab_id", "no tab is left for it")
	}

	next := do(w.regAgent, parityTurnAgent, "browser_open_tab", map[string]any{"url": keys})
	closed := do(w.regAgent, parityTurnAgent, "browser_close_tab", map[string]any{"tab_id": next["tab_id"]})
	require.Equal(t, first["tab_id"], closed["active_tab_id"])
	tabs, _, err := w.mgr.ListTabs(w.mgr.OperatorSessionID())
	require.NoError(t, err)
	require.Len(t, tabs, 2)
	require.Equal(t, []string{keys, form}, []string{tabs[0].URL, tabs[1].URL}, "nobody else's page has changed")
}

func TestChatWithoutATabGetsItsOwnAfterAPersonClosesAnotherTab(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	second := secondAgentRegistry(t, w, "second-chat")
	sid := w.mgr.OperatorSessionID()
	keys, form, other := srv.MainURL("/keys"), srv.MainURL("/form"), srv.MainURL("/a")
	chatTabAnswer(t, w.regPerson, parityTurnPerson, "browser_navigate", "url", keys)

	// A person opens and closes a spare tab without clicking in the page.
	w.mgr.PersonActedInTabs(sid)
	spare, err := w.mgr.OpenTabContext(t.Context(), sid)
	require.NoError(t, err)
	w.mgr.PersonActedInTabs(sid)
	_, _, err = w.mgr.CloseTabContext(t.Context(), sid, spare.ID)
	require.NoError(t, err)

	first := chatTabAnswer(t, w.regAgent, parityTurnAgent, "browser_open_tab", "url", form)
	refused := boundedParityTabCall(t, second, parityTurnHelper, "browser_get_text", map[string]any{"selector": "body"})
	assert.True(t, refused.IsError, "reading without a tab must be refused")
	assert.Contains(t, refused.ForLLM, "You have no tab yet")

	opened := chatTabAnswer(t, second, parityTurnHelper, "browser_navigate", "url", other)
	assert.Equal(t, true, opened["opened_new_tab"], "the second chat must open its own tab")
	tabs, _, err := w.mgr.ListTabs(sid)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(tabs), 2)
	assert.Equal(t, first["tab_id"], tabs[1].ID)
	assert.Equal(t, form, tabs[1].URL, "the first chat's address must not change")
	require.Len(t, tabs, 3)
	require.Equal(t, opened["new_tab_id"], tabs[2].ID)
	require.Equal(t, other, tabs[2].URL)
}

func TestChatWithoutATabUsesTheTabThePersonChose(t *testing.T) {
	srv := parityPages(t)
	w := newParityWheel(t)
	second := secondAgentRegistry(t, w, "second-chat")
	sid := w.mgr.OperatorSessionID()
	keys, form, other := srv.MainURL("/keys"), srv.MainURL("/form"), srv.MainURL("/a")
	chatTabAnswer(t, w.regPerson, parityTurnPerson, "browser_navigate", "url", keys)
	first := chatTabAnswer(t, w.regAgent, parityTurnAgent, "browser_open_tab", "url", form)
	tabs, _, err := w.mgr.ListTabs(sid)
	require.NoError(t, err)
	require.Len(t, tabs, 2)
	require.Equal(t, first["tab_id"], tabs[1].ID)
	for _, tab := range tabs {
		w.mgr.PersonActedInTabs(sid)
		_, err := w.mgr.SwitchTabContext(t.Context(), sid, tab.ID)
		require.NoError(t, err)
	}

	chatTabAnswer(t, second, parityTurnHelper, "browser_get_text", "selector", "body")
	opened := chatTabAnswer(t, second, parityTurnHelper, "browser_navigate", "url", other)
	require.NotContains(t, opened, "opened_new_tab", "the person chose a tab for the chat to use")
	left, active, err := w.mgr.ListTabs(sid)
	require.NoError(t, err)
	require.Len(t, left, 2)
	require.Equal(t, []string{keys, other}, []string{left[0].URL, left[1].URL})
	require.Equal(t, tabs[1].ID, left[active].ID)
}

func chatTabAnswer(t *testing.T, reg *tools.ToolRegistry, turn, tool, key, value string) map[string]any {
	t.Helper()
	result := boundedParityTabCall(t, reg, turn, tool, map[string]any{key: value})
	require.False(t, result.IsError, "%s: %s", tool, result.ForLLM)
	return decodeFirstJSON(t, result.ForLLM)
}

func TestChatWithoutATabNeverTakesThatOfAnotherChat(t *testing.T) {
	c := newChatsInSharedTabs(t)
	person := c.personOpens(t)
	a, b := c.opens(t, "a"), c.opens(t, "b")
	_, _, err := c.m.closeTab(t.Context(), c.sid, person)
	require.NoError(t, err)
	c.m.mu.Lock()
	a.url, b.url = "https://one.example/form?user=1", "https://two.example/"
	c.m.mu.Unlock()
	c.refused(t, "new", c.noTabText(a, b))
	c.typesInto(t, "a", a)
}

func TestPopupBehindStaysBehindAndTakesOnlyTheChatThatOpenedIt(t *testing.T) {
	c := newChatsInSharedTabs(t)
	person := c.personOpens(t)
	_, err := c.m.SessionContext(c.call(t, "shares", "browser_get_text"), c.sid) // it only reads there
	require.NoError(t, err)
	c.typesInto(t, "opener", person)
	front := c.opens(t, "b")
	c.m.writeLeases().tableMu.Lock()
	began := c.m.writeLeases().began
	c.m.writeLeases().tableMu.Unlock()
	require.Empty(t, began, "no lease is taken here, so the person's switch is the last act")
	c.m.personInputOf(person.ctx).last.Store(0) // no click of the person in that tab

	popup, note := c.popsUp(t, person)
	require.Same(t, front, c.front(), "the person's view must not jump")
	require.Equal(t, "opened and switched to new tab "+popup.publicID()+": ", note)
	c.typesInto(t, "opener", popup)
	c.typesInto(t, "shares", person)
	c.typesInto(t, "b", front)
}

// popsUp lets the page in the tab open another one. note is what the agent reads that
// clicked there.
func (c chatsInSharedTabs) popsUp(t *testing.T, from *tabEntry) (popup *tabEntry, note any) {
	t.Helper()
	c.m.mu.Lock()
	owner := c.m.sessions[c.sid]
	c.m.mu.Unlock()
	opened, err := c.m.adoptOpenedTarget(c.sid, target.ID("popup of "+from.publicID()), from.targetID, owner)
	require.NoError(t, err)
	require.NotNil(t, opened.Adopted)
	answer := map[string]any{}
	applyReconcileOutcome(answer, ReconcileOutcome{Adopted: true, NewActive: opened.Adopted})
	c.m.mu.Lock()
	defer c.m.mu.Unlock()
	popup = owner.tabs[len(owner.tabs)-1]
	require.Equal(t, popup.publicID(), answer["new_tab_id"])
	return popup, answer["note"]
}

// Two chats have acted in the tab, so nobody knows whose popup it is.
func TestPopupOfATabOfTwoChatsMovesNobody(t *testing.T) {
	c := newChatsInSharedTabs(t)
	person := c.personOpens(t)
	c.typesInto(t, "a", person)
	c.typesInto(t, "b", person)
	c.m.personInputOf(c.sid).last.Store(0) // no person acts here
	popup, note := c.popsUp(t, person)
	require.Equal(t, "opened a new tab "+popup.publicID()+": ", note)
	c.typesInto(t, "a", person)
	c.typesInto(t, "b", person)
}

// A person closes the tab of a chat, and that of another chat moves up in its place.
func TestTabThatMovesUpWhenAPersonClosesOneIsNobodysChoice(t *testing.T) {
	c := newChatsInSharedTabs(t)
	person := c.personOpens(t)
	a, next, closed := c.opens(t, "a"), c.opens(t, "next"), c.opens(t, "closed")
	_, _, err := c.m.CloseTabContext(t.Context(), c.sid, closed.publicID())
	require.NoError(t, err)
	c.m.PersonActedInTabs(c.sid)
	require.Same(t, next, c.front())
	for _, tool := range []string{"browser_type", "browser_get_text", "browser_navigate"} {
		got, refused := c.m.SessionContext(c.call(t, "closed", tool), c.sid)
		require.Nil(t, got, tool)
		require.EqualError(t, refused, "That tab is no longer open. List the tabs again.", tool)
	}
	c.typesInto(t, "a", a)
	c.typesInto(t, "next", next)
	c.refused(t, "new", c.noTabText(person, a, next))
}

// Another chat goes back to a tab that the person had chosen earlier. That is no news from
// the person.
func TestOlderChoiceOfThePersonIsNoNews(t *testing.T) {
	c := newChatsInSharedTabs(t)
	first := c.personOpens(t)
	c.typesInto(t, "a", first)
	second := c.personOpens(t)
	c.personChooses(t, first)
	c.chooses(t, "b", second)
	c.typesInto(t, "a", first)
	c.typesInto(t, "b", second)
}

// The dialog of the tab that a popup came out of is only for the chat that acted there last.
func TestDialogOfTheOpenerStaysWithTheChatThatActedThere(t *testing.T) {
	c := newChatsInSharedTabs(t)
	c.personOpens(t)
	a := c.opens(t, "a")
	c.typesInto(t, "a", a)
	c.m.personInputOf(c.sid).last.Store(0) // no person acts here
	popup, _ := c.popsUp(t, a)
	c.typesInto(t, "a", popup)
	asks := func() {
		c.m.mu.Lock()
		defer c.m.mu.Unlock()
		c.m.sessions[c.sid].pendingDialogs = map[target.ID]*PendingDialog{a.targetID: {Type: "confirm", OpenedAt: time.Now()}}
	}
	answers := func(chat string) bool {
		_, _, taken, err := c.m.TakePendingDialog(c.call(t, chat, "browser_handle_dialog"), c.sid, func(*PendingDialog, context.Context) bool { return true })
		require.NoError(t, err)
		return taken
	}
	asks()
	require.True(t, answers("a"), "its own dialog in the tab it came from")
	c.chooses(t, "b", a)
	c.typesInto(t, "b", a)
	asks()
	require.False(t, answers("a"), "this one belongs to the other chat")
	require.True(t, answers("b"))
}

// The listener for new tabs can be faster than the click that opened the popup.
func TestPopupTakenInBeforeTheClickLooksMovesNobodyEither(t *testing.T) {
	c := newChatsInSharedTabs(t)
	person := c.personOpens(t)
	c.typesInto(t, "a", person)
	c.typesInto(t, "b", person)
	c.m.personInputOf(c.sid).last.Store(0) // no person acts here
	popup, _ := c.popsUp(t, person)
	c.m.mu.Lock()
	owner := c.m.sessions[c.sid]
	c.m.mu.Unlock()
	found, err := c.m.completedClickAdoption(c.sid, &clickTabSnapshot{owner: owner}, popup.targetID)
	require.NoError(t, err)
	answer := map[string]any{}
	applyReconcileOutcome(answer, ReconcileOutcome{Adopted: true, NewActive: found.Adopted})
	require.Equal(t, "opened a new tab "+popup.publicID()+": ", answer["note"])
	c.typesInto(t, "a", person)
}

func TestSlowReadDoesNotTakeTheChatBackToItsOldTab(t *testing.T) {
	c := newChatsInSharedTabs(t)
	c.personOpens(t)
	c.opens(t, "a")
	reading := c.call(t, "a", "browser_get_text")
	_, err := c.m.SessionContext(reading, c.sid)
	require.NoError(t, err)
	next := c.opens(t, "a") // another call of the same chat
	c.opens(t, "b")
	call, _ := reading.Value(currentCallKey{}).(*browserCall)
	c.m.looked(reading, c.sid, call)
	c.typesInto(t, "a", next)
}

// The chat stays in its tab, whichever agent is at work in it.
func TestAnotherAgentOfTheChatGoesOnInItsTab(t *testing.T) {
	c := newChatsInSharedTabs(t)
	c.personOpens(t)
	a := c.opens(t, "a")
	b := c.opens(t, "b")
	for _, agent := range []string{"second", "third"} {
		ctx := tools.WithAgentID(c.call(t, "a", "browser_type"), agent)
		got, err := c.m.SessionContext(ctx, c.sid)
		require.NoError(t, err)
		require.True(t, got == a.ctx, "%s must work in the tab of its chat", agent)
		call, _ := ctx.Value(currentCallKey{}).(*browserCall)
		c.m.looked(ctx, c.sid, call)
	}
	next := c.opens(t, "a")
	c.typesInto(t, "a", next)
	c.typesInto(t, "b", b)
}

// A tab behind draws and takes input only while a call works in it.
func TestTabBehindIsAwakeOnlyDuringACall(t *testing.T) {
	c := newChatsInSharedTabs(t)
	c.personOpens(t)
	a, b := c.opens(t, "a"), c.opens(t, "b")
	var changed []context.Context
	c.m.tabFocusFn = func(tab context.Context, _ ...tabAction) error {
		changed = append(changed, tab)
		return nil
	}
	ctx := c.call(t, "a", "browser_type")
	_, err := c.m.SessionContext(ctx, c.sid)
	require.NoError(t, err)
	require.Equal(t, 1, a.inUse)
	require.True(t, c.m.staysAwake(c.sid, a.ctx))
	require.Len(t, changed, 1)
	require.True(t, changed[0] == a.ctx, "only the tab of the call may change")
	call, _ := ctx.Value(currentCallKey{}).(*browserCall)
	for _, end := range call.atEnd {
		end()
	}
	require.False(t, c.m.staysAwake(c.sid, a.ctx))
	require.Len(t, changed, 2)
	require.True(t, changed[1] == a.ctx)
	require.Same(t, b, c.front())
}

// In the tabs of its own a chat has no tab noted before its first look.
func TestFirstLookInTheTabsOfItsOwnIsNoted(t *testing.T) {
	c := newChatsInSharedTabs(t)
	ctx := c.call(t, "a", "browser_get_text")
	call, _ := ctx.Value(currentCallKey{}).(*browserCall)
	call.scope.sid = sessionKey(testKey, call.scope.home)
	_, err := c.m.SessionContext(ctx, call.scope.sid)
	require.NoError(t, err)
	noted := make(chan struct{})
	go func() {
		defer close(noted)
		c.m.looked(ctx, call.scope.sid, call)
	}()
	select {
	case <-noted:
	case <-time.After(5 * time.Second):
		t.Fatal("the look was never noted")
	}
	require.Equal(t, call.look, c.m.lastLookIn(ctx, call.scope.sid))
}
