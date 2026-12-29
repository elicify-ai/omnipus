package browser

// chat_tab.go: several chats work in the shared tabs of a workspace at the same time.
//
// Each chat stays in the tab that it last opened, chose or used, whatever another chat or
// a page puts in front. A call that names no tab goes there. It never goes to another tab
// because that one is gone: then it is refused. Only when a person puts another tab in
// front, the chat goes on in that one, and hears of it first (see person_input.go).

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/chromedp/cdproto/target"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// maxNamedTabs is how many open tabs a refusal names.
const maxNamedTabs = 10

// inSharedTabs reports whether the call belongs to a chat that works in the shared tabs
// next to others. In the tabs of its own a chat is alone, and a call that comes from the
// workspace itself follows the tab in front.
func inSharedTabs(ctx context.Context, tabSet string) bool {
	call, _ := ctx.Value(currentCallKey{}).(*browserCall)
	return call != nil && call.scope.mgr != nil && !call.scope.home.IsWorkspace() &&
		tabSet == sessionKey(call.scope.key, TabOwnerWorkspace())
}

// lastLookIn is the tab that the chat of ctx stays in, and when it last looked at it. An
// agent that takes over a chat goes on where the one before it was.
func (m *BrowserManager) lastLookIn(ctx context.Context, tabSet string) (last lastLook) {
	chat := agentInChat(ctx).chat
	m.personInputOf(tabSet).seen.Range(func(who, known any) bool {
		look, _ := known.(lastLook)
		if agent, _ := who.(agentChat); agent.chat == chat && look.tab != nil && (last.tab == nil || look.at > last.at) {
			last = look
		}
		return true
	})
	return last
}

// chatTab returns the tab that a call without a tab_id goes to. The error is the refusal
// for the agent when there is none.
func (m *BrowserManager) chatTab(ctx context.Context, tabSet string) (*tabEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	se := m.sessions[tabSet]
	front := se.active()
	if front == nil || front.ctx == nil {
		return nil, ErrNoBrowsingContext
	}
	if !inSharedTabs(ctx, tabSet) {
		return front, nil
	}
	look := m.lastLookIn(ctx, tabSet)
	if look.tab == nil {
		if m.personsTabInFrontLocked(se) {
			return front, nil
		}
		return nil, errNoChatTab(se.tabs)
	}
	tab := se.tabOf(look.tab)
	if tab == nil || tab.ctx.Err() != nil {
		return nil, tabRefusedError(tabGoneText)
	}
	shown := m.personInputOf(front.ctx).shown.Load()
	if shown > look.at && !slices.ContainsFunc(se.tabs, func(t *tabEntry) bool { return m.personInputOf(t.ctx).shown.Load() > shown }) {
		return front, nil // the person's last choice, and not one that another chat went back to
	}
	return tab, nil
}

// personsTabInFrontLocked reports whether the tab in front is the person's: they opened it, or
// it is the one that they used or chose last. A chat that has no tab yet begins there.
func (m *BrowserManager) personsTabInFrontLocked(se *sessionEntry) bool {
	last, latest := (*tabEntry)(nil), int64(0)
	for _, t := range se.tabs {
		used := m.personInputOf(t.ctx)
		if at := max(used.shown.Load(), used.last.Load()); at > latest {
			last, latest = t, at
		}
	}
	return !se.active().byChat || last == se.active()
}

// tabForAddress is the tab that an address is opened in. A chat that has none gets a new one,
// which is named in the answer. It never takes a tab of another chat.
func (m *BrowserManager) tabForAddress(ctx context.Context, tabSet string) (tab context.Context, opened *Tab, err error) {
	tab, err = m.SessionContext(ctx, tabSet)
	if !errors.As(err, new(noChatTabError)) {
		return tab, nil, err
	}
	own, err := m.openTab(ctx, tabSet)
	if err != nil {
		return nil, nil, err
	}
	tab, err = m.SessionContext(ctx, tabSet)
	return tab, &own.Tab, err
}

// tabRefusedError is a whole sentence for the agent.
type tabRefusedError string

func (r tabRefusedError) Error() string { return string(r) }

// noChatTabError refuses an action of a chat that has no tab of its own yet.
type noChatTabError struct{ tabRefusedError }

func errNoChatTab(open []*tabEntry) error {
	names := make([]string, 0, len(open))
	for _, t := range open {
		names = append(names, t.publicID()+" "+shorten(bareAddress(t.url), maxShownAddress))
	}
	if more := len(names) - maxNamedTabs; more > 0 {
		names = append(names[:maxNamedTabs], fmt.Sprintf("and %d more", more))
	}
	return noChatTabError{tabRefusedError("You have no tab yet (open now: " + strings.Join(names, ", ") + "). Nothing was done. " +
		"Choose one with browser_switch_tab or open your own with browser_open_tab.")}
}

func (se *sessionEntry) tabOf(tab context.Context) *tabEntry {
	if se != nil {
		for _, t := range se.tabs {
			if t.ctx == tab {
				return t
			}
		}
	}
	return nil
}

// markChatTab marks as active the tab that the next call of the chat goes to: in shared tabs
// another chat can have a tab in front.
func (m *BrowserManager) markChatTab(ctx context.Context, tabSet string, tabs []Tab) []Tab {
	if !inSharedTabs(ctx, tabSet) {
		return tabs
	}
	own := ""
	if tab, err := m.chatTab(ctx, tabSet); err == nil {
		own = tab.publicID()
	}
	marked := slices.Clone(tabs)
	for i := range marked {
		marked[i].Active = marked[i].ID == own
	}
	return marked
}

// chatOpened notes that the call opened the tab: its chat stays there from now on. A tab
// that a person puts in front after at is news to it.
func (m *BrowserManager) chatOpened(ctx context.Context, tabSet string, tab context.Context, at int64) {
	if !inSharedTabs(ctx, tabSet) {
		return
	}
	m.mu.Lock()
	if t := m.sessions[tabSet].tabOf(tab); t != nil {
		t.byChat, t.chat, t.before = true, agentInChat(ctx).chat, m.lastLookIn(ctx, tabSet).tab
	}
	m.mu.Unlock()
	m.personInputOf(tabSet).seen.Store(agentInChat(ctx), lastLook{tab, at})
}

// beginsIn notes the tab of a chat that has none yet: it stays there from its first call on.
func (m *BrowserManager) beginsIn(ctx context.Context, tabSet string, here lastLook) {
	call, _ := ctx.Value(currentCallKey{}).(*browserCall)
	if inSharedTabs(ctx, tabSet) && m.lastLookIn(ctx, tabSet).tab == nil {
		m.personInputOf(tabSet).seen.Store(agentInChat(ctx), here)
	}
	call.before = m.lastLookIn(ctx, tabSet)
}

// closeForChat closes a tab. A chat that was in it goes back to the tab that it was in before,
// if that is its own or a person's, never to that of another chat. Otherwise it has no tab.
func (m *BrowserManager) closeForChat(caller context.Context, tabSet string, closing *tabEntry) ([]Tab, error) {
	if !inSharedTabs(caller, tabSet) {
		tabs, _, err := m.closeTab(caller, tabSet, closing)
		return tabs, err
	}
	chat, to := agentInChat(caller).chat, context.Context(nil)
	in, _ := m.chatTab(caller, tabSet) // a person can have sent it to another tab than its last one
	m.mu.Lock()
	back := m.sessions[tabSet].tabOf(closing.before)
	if back != nil && back.ctx.Err() == nil && (!back.byChat || back.chat == chat) {
		to = back.ctx
	} else {
		back = nil
	}
	m.mu.Unlock()
	tabs, _, err := m.closeTabWhere(caller, tabSet, func() (*sessionEntry, int, error) {
		return m.stillOpenLocked(tabSet, closing)
	}, back)
	if err == nil && (in == closing || m.lastLookIn(caller, tabSet).tab == closing.ctx) {
		m.chatsFollow(tabSet, nil, to, chat)
	}
	return tabs, err
}

// chatsFollow moves a chat from the tab from to the tab to, which came out of it or took
// its place. Without a chat it moves every one that works there, and without from the chat
// wherever it is.
func (m *BrowserManager) chatsFollow(tabSet string, from, to context.Context, chat chatName) {
	seen := &m.personInputOf(tabSet).seen
	seen.Range(func(agent, known any) bool {
		who, _ := agent.(agentChat)
		if look, ok := known.(lastLook); ok && look.tab != nil && (from == nil || look.tab == from) && (chat == chatName{} || who.chat == chat) {
			seen.CompareAndSwap(agent, look, lastLook{to, look.at})
		}
		return true
	})
}

// looked notes what the call was shown. It is no longer true when the chat has gone to
// another tab since the call got its own.
func (m *BrowserManager) looked(ctx context.Context, tabSet string, call *browserCall) {
	seen, agent := &m.personInputOf(tabSet).seen, agentInChat(ctx)
	for {
		known, _ := seen.Load(agent)
		look, _ := known.(lastLook)
		now := m.lastLookIn(ctx, tabSet)
		if look.tab == call.look.tab && look.at >= call.look.at || now.tab != call.look.tab && now != call.before {
			return
		}
		if known == nil {
			if _, meanwhile := seen.LoadOrStore(agent, call.look); !meanwhile {
				return
			}
		} else if seen.CompareAndSwap(agent, known, call.look) {
			return
		}
	}
}

// useTab lets a tab draw and take input while a call works in it, also behind the one that
// the person sees. The person's view stays as it is.
func (m *BrowserManager) useTab(ctx context.Context, tabSet string, tab context.Context) {
	call, _ := ctx.Value(currentCallKey{}).(*browserCall)
	if call == nil || slices.Contains(call.inUse, tab) {
		return
	}
	m.mu.Lock()
	se := m.sessions[tabSet]
	entry := se.tabOf(tab)
	if entry == nil {
		m.mu.Unlock()
		return
	}
	entry.inUse++
	if chat := agentInChat(ctx).chat; writeClassBrowserTools[call.tool] {
		entry.several = entry.several || entry.actor != chatName{} && entry.actor != chat
		entry.actor = chat
	}
	behind := se.active() != entry
	m.mu.Unlock()
	call.inUse = append(call.inUse, tab)
	atCallEnd(ctx, func() { m.leaveTab(tabSet, entry) })
	if behind {
		m.wakeTab(tabSet, tab)
	}
}

func (m *BrowserManager) wakeTab(tabSet string, tab context.Context) {
	if err := m.runTabFocusCDP(tab, focusedTabActions()...); err != nil {
		logger.WarnCF("browser", "A tab behind the one in front could not be made to draw",
			map[string]any{"session_id": tabSet, "error": err.Error()})
	}
}

func (m *BrowserManager) leaveTab(tabSet string, entry *tabEntry) {
	m.mu.Lock()
	entry.inUse--
	m.mu.Unlock()
	if m.staysAwake(tabSet, entry.ctx) {
		return
	}
	m.releaseTabFocusInChrome(entry.ctx, tabSet)
	if m.staysAwake(tabSet, entry.ctx) { // somebody came to it meanwhile
		m.wakeTab(tabSet, entry.ctx)
	}
}

// staysAwake reports whether the tab must go on drawing: it is in front, or a call works
// in it.
func (m *BrowserManager) staysAwake(tabSet string, tab context.Context) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	se := m.sessions[tabSet]
	entry := se.tabOf(tab)
	return entry != nil && (entry == se.active() || entry.inUse > 0)
}

// showChatTab brings the tab of the chat to the front, because a person is asked to do
// something in it.
func (m *BrowserManager) showChatTab(ctx context.Context, tabSet string) error {
	tab, err := m.chatTab(ctx, tabSet)
	if errors.Is(err, ErrNoBrowsingContext) {
		return nil // nothing is open yet
	}
	if err != nil {
		return err
	}
	if front, _, noTab := m.activeTargetSnapshot(tabSet); noTab == nil && front == tab.ctx {
		return nil
	}
	_, err = m.switchTab(ctx, tabSet, tab)
	return err
}

// adoptedBehind reports whether a new tab came out of one that isn't in front, and returns
// the one that it came out of, nil when that isn't known. Then it stays behind, too.
func (se *sessionEntry) adoptedBehind(opener target.ID) (from *tabEntry, behind bool) {
	if at := se.indexOfTarget(opener); at >= 0 {
		from = se.tabs[at]
	}
	return from, from != nil && from != se.active()
}
