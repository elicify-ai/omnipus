package browser

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// TestTabs_OperatorTabIsAcquiredByActing is FR-070's behavioural half.
//
// Acting on the operator's workspace-owned tab takes effect, and afterwards the
// tab is STILL workspace-owned: acting on it transfers nothing, announces
// nothing, and leaves nothing for a later call to observe. There is no
// acquisition to represent, so there is no acquisition state to get wrong.
func TestTabs_OperatorTabIsAcquiredByActing(t *testing.T) {
	m := newTestManagerWithFakeTabs(t)
	owner := TabOwnerWorkspace()
	operatorSet := m.OperatorSessionID()

	// The operator opened a tab in the panel.
	_, err := m.Session(operatorSet)
	require.NoError(t, err)
	before, _, err := m.ListTabs(operatorSet)
	require.NoError(t, err)
	require.Len(t, before, 1)

	// An agent acts on it — no acquisition step of any kind.
	res := &fixedResolver{mgr: m, key: testKey, owner: owner}
	openTool := &OpenTabTool{res: res}
	result := openTool.Execute(tools.WithAgentID(context.Background(), "jim"), map[string]any{})
	require.NotNil(t, result)
	require.False(t, result.IsError, "acting on the operator's tab must simply work: %s", result.ForLLM)

	// It took effect...
	after, _, err := m.ListTabs(operatorSet)
	require.NoError(t, err)
	require.Len(t, after, 2, "the agent's action must have taken effect on the operator's tab set")

	// ...and the set is STILL the operator's, with no transfer field in the
	// body and no ownership state anywhere to have changed.
	require.Equal(t, operatorSet, m.OperatorSessionID(),
		"acting on the operator's tab must not move it to the acting agent or session")
	require.True(t, m.sessionExists(operatorSet))
	for _, word := range []string{"acquired", "transfer", "owner", "took_control", "handover"} {
		require.NotContains(t, strings.ToLower(result.ForLLM), word,
			"acquisition is implicit and has NO representation (FR-070); a %q key in the result "+
				"body is a surface, and surfaces get depended on", word)
	}
}

// TestImplicitAcquisition_BlockedWhileHumanControls retains the dialog
// exemption and ownership checks; the former human lock is not a gate.
func TestImplicitAcquisition_BlockedWhileHumanControls(t *testing.T) {
	owner := TabOwnerWorkspace()
	operatorSet := sessionKey(testKey, owner)
	registry := tools.NewToolRegistry()
	mgr := registerToolsForTestAs(t, registry, controlTestCfg(t),
		security.NewSSRFChecker([]string{"127.0.0.1"}),
		func(m *BrowserManager) ManagerResolver { return newOperatorResolver(m) })
	t.Cleanup(mgr.Shutdown)
	mgr.cfg.LeaseWait = 20 * time.Millisecond
	fakeSession(t, mgr, operatorSet)
	seedDialogOnActiveTab(t, mgr, operatorSet, &PendingDialog{Type: "alert", Message: "are you sure?"})
	mgr.personActed(operatorSet, nil, "mouse_down")

	// The agent that triggered the dialog holds this lease until it can finish.
	release, leased, _ := mgr.acquireWrite(context.Background(), testKey, owner, "the-turn-that-wedged-it")
	require.True(t, leased, "test setup: the blocking lease must be held")
	defer release()

	var decisions []bool
	swapDialogSeam(t, func(_ context.Context, accept bool, _ string, _ bool) error {
		decisions = append(decisions, accept)
		return nil
	})
	before := mgr.OperatorSessionID()
	dialog, ok := registry.Get("browser_handle_dialog")
	require.True(t, ok, "browser_handle_dialog must be registered")
	result := dialog.Execute(context.Background(), map[string]any{"accept": false})
	require.NotNil(t, result)
	require.Nil(t, result.Deferred, "dialog recovery may not be deferred behind the action that raised the dialog")
	require.NotContains(t, result.ForLLM, leaseDeferralMarker)
	require.False(t, result.IsError, "%s", result.ForLLM)
	require.Equal(t, []bool{false}, decisions, "the recovery must issue one dismiss despite the competing agent's lease")
	require.Equal(t, before, mgr.OperatorSessionID(), "answering a dialog must not transfer the person's tab set")
}
