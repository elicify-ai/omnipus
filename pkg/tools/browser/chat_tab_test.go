package browser

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/target"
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
	a := c.opens(t, "a")
	c.typesInto(t, "new", person)
	require.Same(t, a, c.front(), "the person's view must not jump")
	c.personChooses(t, a)
	c.refused(t, "new", c.m.errUnseenTab(c.sid).Error())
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
	c.refused(t, "new", "You have no tab yet. Open now: "+a.publicID()+" "+bareAddress(a.url)+", "+b.publicID()+" "+bareAddress(b.url)+
		". Nothing was done. Choose one with browser_switch_tab or open your own with browser_open_tab.")
	c.typesInto(t, "a", a)
}

func TestPopupBehindStaysBehindAndTakesOnlyTheChatThatOpenedIt(t *testing.T) {
	c := newChatsInSharedTabs(t)
	person := c.personOpens(t)
	c.typesInto(t, "shares", person)
	c.typesInto(t, "opener", person) // the last to act there
	front := c.opens(t, "b")
	c.m.writeLeases().tableMu.Lock()
	began := c.m.writeLeases().began
	c.m.writeLeases().tableMu.Unlock()
	require.Empty(t, began, "no lease is taken here, so the person's switch is the last act")
	c.m.personInputOf(person.ctx).last.Store(0) // no click of the person in that tab

	c.m.mu.Lock()
	opener, owner := person.targetID, c.m.sessions[c.sid]
	c.m.mu.Unlock()
	result, err := c.m.adoptOpenedTarget(c.sid, target.ID("popup"), opener, owner)
	require.NoError(t, err)
	require.NotNil(t, result.Adopted)
	require.Same(t, front, c.front(), "the person's view must not jump")
	c.m.mu.Lock()
	popup := owner.tabs[len(owner.tabs)-1]
	c.m.mu.Unlock()
	c.typesInto(t, "opener", popup)
	c.typesInto(t, "shares", person)
	c.typesInto(t, "b", front)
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
