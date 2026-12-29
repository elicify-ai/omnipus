package browser

// person_input.go: a person and an agent use the same tab at the same time.
//
// What the person does always goes to the page at once. An agent's action waits
// for a moment in which the person does nothing, but not for long. The agent hears
// that they used the browser. An action is refused only when they have put another
// tab in front that the agent hasn't seen yet.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	// personPause is how long the last click, key or turn of the mouse wheel has to
	// be over before an agent's action begins.
	personPause = time.Second
	// personWaitLimit is how long an action waits for that moment at most.
	personWaitLimit = 3 * time.Second
	// personPageWaitLimit is the same for an action that takes the page away under
	// the person's hands: what they go on typing would land in another page.
	personPageWaitLimit = 10 * time.Second
	// heldButtonCheck is how often a mouse button that is held down is looked at.
	heldButtonCheck = 50 * time.Millisecond
	// formSentTime is how long after a person's click or key a request may carry
	// what they typed.
	formSentTime = 10 * time.Second
)

// takesPageAway names the tools that put another page in front of the person.
var takesPageAway = map[string]bool{
	"browser_navigate": true, openTabToolName: true, "browser_switch_tab": true, "browser_close_tab": true,
}

// personInput is what people did in the tabs of one tab set, or in one of its tabs. It
// has no lock: it is also asked where none may be taken.
type personInput struct {
	// acts counts clicks, keys, turns of the wheel, and commands such as "Back".
	acts atomic.Uint64
	// breaks counts the same without the wheel: they end an action with several parts,
	// where scrolling only lets the next action wait.
	breaks atomic.Uint64
	// last is the time of the last one. For a tab set letting go of the mouse button
	// counts too, for a tab the wheel doesn't.
	last atomic.Int64
	// inFront is when an act of a person last put this tab in front, and shown when they
	// chose it themselves: it didn't only move up because they closed another one.
	inFront, shown atomic.Int64
	// seen holds, by agent and chat, the acts in a tab at their last look. For a tab set
	// it holds that look, for every agent that works there.
	seen sync.Map
}

// lastLook is the tab of the last page that an agent was shown, nil before the first
// one, and when that call got its tab.
type lastLook struct {
	tab context.Context
	at  int64
}

// personInputOf returns what people did in a tab set, given its name, or in one tab,
// given its context.
func (m *BrowserManager) personInputOf(where any) *personInput {
	known, _ := m.personInputs.Load(where)
	if p, ok := known.(*personInput); ok {
		return p
	}
	known, loaded := m.personInputs.LoadOrStore(where, &personInput{})
	if tab, ok := where.(context.Context); ok && !loaded {
		context.AfterFunc(tab, func() { m.personInputs.Delete(tab) })
	}
	p, _ := known.(*personInput)
	return p
}

// personActed notes one input of a person in the tab, nil when it was about the tabs
// themselves. The mouse moving alone is none.
func (m *BrowserManager) personActed(tabSet string, tab context.Context, kind string) {
	switch kind {
	case "mouse_move", "key_up":
		return
	}
	p, now := m.personInputOf(tabSet), time.Now().UnixNano()
	p.last.Store(now)
	if kind != "mouse_up" {
		p.acts.Add(1)
		if tab != nil {
			m.personInputOf(tab).acts.Add(1)
		}
	}
	if kind != "mouse_up" && kind != "wheel" {
		p.breaks.Add(1)
		if tab != nil {
			m.personInputOf(tab).last.Store(now)
		}
	}
}

// PersonActedInTabs notes that a person opened, closed or switched a tab.
func (m *BrowserManager) PersonActedInTabs(tabSet string) {
	m.personActed(m.Live().resolveSessionID(tabSet), nil, "tab")
}

// personShows notes that a person chooses the tab. It runs before the tab is the active one:
// no agent finds it there without hearing of the person.
func (m *BrowserManager) personShows(tabSet string, tab context.Context) {
	m.personInputOf(tab).shown.Store(m.movesUp(tabSet, tab))
}

// movesUp notes that the tab comes to the front because of a person, and returns when.
func (m *BrowserManager) movesUp(tabSet string, tab context.Context) int64 {
	m.agentsComeTo(tabSet, tab)
	m.personInputOf(tab).acts.Add(1)
	now := time.Now().UnixNano()
	m.personInputOf(tab).inFront.Store(now)
	return now
}

// unseenTab reports whether an action of the agent is about to go to a tab that a person
// has put in front since the agent's last look. That is said once for each tab. It takes
// no lock.
func (m *BrowserManager) unseenTab(ctx context.Context, tabSet string, tab context.Context) bool {
	call, _ := ctx.Value(currentCallKey{}).(*browserCall)
	set, agent := m.personInputOf(tabSet), agentInChat(ctx)
	known, _ := set.seen.Load(agent)
	look, _ := known.(lastLook)
	if call == nil || tab == nil || look.tab == nil || look.tab == tab || m.personInputOf(tab).inFront.Load() <= look.at {
		return false
	}
	set.seen.Store(agent, lastLook{tab, m.personInputOf(tab).inFront.Load()})
	call.unseenTab, call.buttonHeld = true, false
	return true
}

func (m *BrowserManager) errUnseenTab(tabSet string) error {
	return errors.New("A person has switched to another tab since you last looked" + m.openPage(tabSet) +
		". Nothing was done. Look at this page first, or go back to your tab with its tab_id.")
}

// openPage names the page of the tab that is open now, "" when it isn't known.
func (m *BrowserManager) openPage(tabSet string) string {
	now, err := m.activeTabSnapshot(tabSet)
	if err != nil {
		return ""
	}
	return openNowText(now.URL)
}

func openNowText(address string) string {
	if address == "" {
		return ""
	}
	return fmt.Sprintf(" (open now: %s)", shorten(bareAddress(address), maxShownAddress))
}

// agentsComeTo tells the agents that work in the tab set of the tab that is open now or
// next: what people do in it from here on is news to them. Who knows it keeps their
// last look.
func (m *BrowserManager) agentsComeTo(tabSet string, tab context.Context) {
	here := m.personInputOf(tab)
	m.personInputOf(tabSet).seen.Range(func(agent, _ any) bool {
		here.seen.LoadOrStore(agent, here.acts.Load())
		return true
	})
}

// agentChat is one agent in one chat. The chat is named as its own tabs are.
type agentChat struct {
	agent string
	chat  chatName
}

type chatName struct {
	home    TabOwner
	session string
}

func agentInChat(ctx context.Context) agentChat {
	name := chatName{session: tools.ToolTranscriptSessionID(ctx)}
	if call, _ := ctx.Value(currentCallKey{}).(*browserCall); call != nil {
		name.home = call.scope.home
	}
	return agentChat{tools.ToolAgentID(ctx), name}
}

// lastPersonAct is the time of the person's last act, zero without one.
func (m *BrowserManager) lastPersonAct(tabSet string) time.Time {
	if at := m.personInputOf(tabSet).last.Load(); at != 0 {
		return time.Unix(0, at)
	}
	return time.Time{}
}

// personActedLast reports whether the last to act in these tabs was a person and
// not the agent, so that what the page does now comes from them. It takes no lock of
// the live view: a listener of the browser's events asks it too.
func (m *BrowserManager) personActedLast(tabSet string) bool {
	return m.lastPersonAct(tabSet).After(m.writeLeases().actionBegan(tabSet))
}

// lastPersonActAnywhere is the time of the last act of a person in any tab of this
// browser, in nanoseconds, 0 without one.
func (m *BrowserManager) lastPersonActAnywhere() (last int64) {
	m.personInputs.Range(func(_, known any) bool {
		if p, ok := known.(*personInput); ok {
			last = max(last, p.last.Load())
		}
		return true
	})
	return last
}

// personActsAfter returns a check whether a person has clicked, typed or changed the
// tabs since now. An action with several parts asks it before each part and stops, or
// the rest of it would go where the person works.
func (m *BrowserManager) personActsAfter(tabSet string) func() bool {
	p := m.personInputOf(tabSet)
	before := p.breaks.Load()
	return func() bool { return p.breaks.Load() != before }
}

// personWait is how long an action of the tool waits for a person at most.
func personWait(tool string) time.Duration {
	if takesPageAway[tool] {
		return personPageWaitLimit
	}
	return personWaitLimit
}

// waitForPerson holds an agent's action back while a person holds a mouse button
// or has just done something in these tabs, up to the limit. stillHeld says that the
// limit passed while they held the button.
func (m *BrowserManager) waitForPerson(ctx context.Context, tabSet string, limit time.Duration) (stillHeld bool) {
	over := time.NewTimer(limit)
	defer over.Stop()
	for {
		wait, holds := personPause-time.Since(m.lastPersonAct(tabSet)), m.Live().holdsMouseButton(tabSet)
		if holds {
			wait = heldButtonCheck
		}
		if wait <= 0 {
			return false
		}
		pause := time.NewTimer(wait)
		select {
		case <-pause.C:
		case <-over.C:
			pause.Stop()
			return holds
		case <-ctx.Done():
			pause.Stop()
			return false
		}
	}
}

// holdsMouseButton reports whether a person holds a mouse button down in these tabs.
func (r *LiveViewRegistry) holdsMouseButton(tabSet string) bool {
	return r.heldButtons(tabSet, nil) != 0
}

// heldButtons returns the mouse buttons that people hold down in tab, or in any tab
// of the set when tab is nil.
func (r *LiveViewRegistry) heldButtons(tabSet string, tab context.Context) (buttons int64) {
	lv, ok := r.lookup(tabSet)
	if !ok {
		return 0
	}
	lv.mu.Lock()
	defer lv.mu.Unlock()
	if lv.inputState == nil {
		return 0
	}
	return lv.inputState.peopleHold(tab)
}

func (s *liveInputState) peopleHold(tab context.Context) (buttons int64) {
	for id, held := range s.held {
		if held.Kind == "mouse_down" && (tab == nil || id.target == tab) {
			buttons |= buttonBits(held.Button)
		}
	}
	return buttons
}

// sharedMouse is the one mouse of a tab. An event of the agent names the buttons that
// people hold too, and the other way round, or the page would take them for let go. A
// button that both hold comes up when the last one lets go of it.
type sharedMouse struct {
	views  *LiveViewRegistry
	tabSet string
	tab    context.Context
	call   *browserCall // may be nil
}

func (c tabCall) mouse(tabSet string) sharedMouse {
	call, _ := c.turn.Value(currentCallKey{}).(*browserCall)
	return sharedMouse{c.mgr.Live(), tabSet, c.tab, call}
}

// people returns the mouse buttons that people hold down.
func (m sharedMouse) people() int64 {
	if m.views == nil {
		return 0
	}
	return m.views.heldButtons(m.tabSet, m.tab)
}

// agentHolds notes the button that the agent holds down from now on, 0 for none, and
// returns the buttons that people hold. A button that a person holds is not noted.
func (m sharedMouse) agentHolds(button int64) (people int64) {
	if m.views == nil {
		return 0
	}
	lv, ok := m.views.lookup(m.tabSet)
	if !ok {
		return 0
	}
	lv.mu.Lock()
	defer lv.mu.Unlock()
	state := lv.inputStateLocked()
	people = state.peopleHold(m.tab)
	if button == 0 {
		state.agentLetsGo(m.tab)
	} else if people&button == 0 {
		state.agentHolds[m.tab] = button
	} else if m.call != nil {
		m.call.buttonHeld = false // the refusal says it already
	}
	return people
}

// personActedNote is the name of the line that tells an agent that a person has
// used the browser.
const personActedNote = "person_acted"

// The agent hears once of what a person did since its last look, in the next result
// whatever the call was. It is about the tab that is open for the agent after the call:
// a person clicked or typed in it, or put it there. All that counts is the tab's own
// number of acts.
var _ = noteResults(func(ctx context.Context, scope turnScope) []resultNote {
	call, _ := ctx.Value(currentCallKey{}).(*browserCall)
	// The next look tells what a refusal doesn't, and a group's steps have their own notes.
	if call == nil || call.unseenTab || call.tool == StepsToolName {
		return nil
	}
	if record, _ := call.args["record"].(string); record != "" {
		return nil // starting or ending a recording says nothing about the page
	}
	tabSet := sessionKey(scope.key, scope.mgr.focusedTabSet(scope.home))
	entry, err := scope.mgr.chatTab(ctx, tabSet)
	if err != nil {
		return nil
	}
	tab := entry.ctx
	here := scope.mgr.personInputOf(tab)
	acts, then := here.acts.Load(), ", so look at it again before you go on."
	if call.readsPage() && !call.failed && tab == call.look.tab {
		acts, then = call.personActs, "." // This is that look. What they did during it comes next time.
	}
	look, _ := here.seen.Swap(agentInChat(ctx), acts)
	if before, known := look.(uint64); !known || before >= acts {
		return nil
	}
	return []resultNote{{personActedNote,
		"A person has used the browser since you last looked at the page" + openNowText(scope.mgr.addressOf(entry)) + then}}
})

// An action begins at the latest when its wait is over, whatever the person does.
var _ = noteResults(func(ctx context.Context, _ turnScope) []resultNote {
	if call, _ := ctx.Value(currentCallKey{}).(*browserCall); call == nil || !call.buttonHeld {
		return nil
	}
	return []resultNote{{"person_holds_button", "A person was still holding a mouse button down in this tab when this began, " +
		"so the result may differ. Look at the page before you go on."}}
})
