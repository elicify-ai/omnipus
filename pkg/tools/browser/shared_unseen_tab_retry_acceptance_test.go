package browser

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Round 5 §15.6: refusal and reporting are two distinct results. Reading
// the refusal makes a repeat possible without consuming the activity note.
func TestSharedUnseenTabRefusalHappensOnceWithoutConsumingTheNote(t *testing.T) {
	f := newSharedLookFixture(t)
	f.panelSwitch(t, f.bID, f.bURL)
	click := func() *tools.ToolResult { return f.agent(t, "browser_click", sharedLookClickArgs()) }
	refused := click()
	assert.Equal(t, "0", sharedLookClicks(t, f.b), "first action does not reach the page")
	requireSharedLookRefusal(t, "browser_click", f.bURL, refused)
	assert.NotContains(t, refused.ForLLM, "person_acted")
	accepted := sharedSuccessfulResult(t, click())
	assert.Equal(t, "1", sharedLookClicks(t, f.b), "the repeat reaches the page exactly once")
	assert.Equal(t, fmt.Sprintf(sharedPersonNote, f.bURL), accepted["person_acted"])
	next := sharedSuccessfulResult(t, f.agent(t, "browser_get_text", map[string]any{"selector": "#clicks"}))
	assert.Equal(t, "1", next["text"])
	assert.NotContains(t, next, "person_acted", "the following result cannot repeat the note")
}

// Round 5 §15.7: a person may put a different tab in front by closing A
// instead of selecting B. Even an automatic replacement needs a look.
func TestSharedClosingTheAgentsTabDoesNotLetItsClickReachTheReplacement(t *testing.T) {
	for _, only := range []bool{false, true} {
		name := "existing replacement"
		if only {
			name = "first blank replacement"
		}
		t.Run(name, func(t *testing.T) {
			f := newSharedLookFixture(t)
			m := f.w.mgr
			if only {
				tabs, active, err := m.CloseTabContext(context.Background(), f.sid, f.bID)
				require.NoError(t, err)
				m.PersonActedInTabs(f.sid)
				require.Len(t, tabs, 1)
				require.Equal(t, f.aID, tabs[active].ID)
			}
			tabs, active, err := m.CloseTabContext(context.Background(), f.sid, f.aID)
			require.NoError(t, err)
			m.PersonActedInTabs(f.sid)
			require.Len(t, tabs, 1)
			require.NotEqual(t, f.aID, tabs[active].ID)
			replacement := f.w.personTabCtx(t)
			address := sharedTargetAddress(t, replacement)
			if only {
				require.Equal(t, "about:blank", address)
				require.NoError(t, runTab(replacement, evaluateScript(`document.body.innerHTML = '<button id="start" onclick="document.querySelector(\'#clicks\').value=1">Start</button><output id="clicks">0</output>'`, nil)))
			} else {
				require.Equal(t, f.bURL, address)
			}
			require.Equal(t, "0", sharedLookClicks(t, replacement))
			res := f.agent(t, "browser_click", sharedLookClickArgs())
			assert.Equal(t, "0", sharedLookClicks(t, replacement), "the replacement received no click")
			requireSharedLookRefusal(t, "browser_click", address, res)
		})
	}
}

// Round 5 §15.11: it is the calling agent's last look that matters, not
// another agent's last look at the shared tabs.
func TestSharedFirstCallOfAnotherAgentIsNotRefusedAfterThePersonSwitches(t *testing.T) {
	f := newSharedLookFixture(t)
	f.panelSwitch(t, f.bID, f.bURL)
	newAgent := tools.WithAgentID(sharedLookAgentContext(), "new-browser-agent")
	newAgent = tools.WithTranscriptSessionID(newAgent, "new-browser-agent-chat")
	newAgent = tools.WithTurnID(newAgent, "new-browser-agent-turn")
	res := f.w.regAgent.ExecuteWithContext(newAgent, "browser_click", sharedLookClickArgs(), "", "", nil)
	sharedSuccessfulResult(t, res)
	assert.Equal(t, "0", sharedLookClicks(t, f.a))
	assert.Equal(t, "1", sharedLookClicks(t, f.b), "this agent never looked at A and can act in B")
}
