package browser

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// askedStoreResolver reports every look into the login store.
type askedStoreResolver struct {
	*j5LoginResolver
	asked chan struct{}
	err   error
}

func (r *askedStoreResolver) LoginStore() (*credentials.Store, bool, error) {
	r.asked <- struct{}{}
	return r.store, true, r.err
}

var _ LoginAccess = (*askedStoreResolver)(nil)

func loginWheelFixture(t *testing.T, storeErr error) (*BrowserManager, *tools.ToolRegistry, *askedStoreResolver) {
	t.Helper()
	var res *askedStoreResolver
	registry := tools.NewToolRegistry()
	mgr := registerToolsForTestAs(t, registry, controlTestCfg(t), security.NewSSRFChecker([]string{"127.0.0.1"}),
		func(m *BrowserManager) ManagerResolver {
			res = &askedStoreResolver{
				j5LoginResolver: &j5LoginResolver{
					fixedResolver: newOperatorResolver(m), store: credentials.NewStore(t.TempDir() + "/credentials.json"),
					use: tools.LoginUsable, mayAsk: true,
				},
				asked: make(chan struct{}, 8), err: storeErr,
			}
			return res
		})
	t.Cleanup(mgr.Shutdown)
	seedOperatorTabForGateTest(t, mgr, TabOwnerWorkspace())
	return mgr, registry, res
}

// While a person drives, every action is refused before the store is looked at,
// also when the store can't be used.
func TestBrowserLogin_PersonDrives_RefusedBeforeTheStore(t *testing.T) {
	mgr, registry, res := loginWheelFixture(t, credentials.ErrStoreLocked)
	require.True(t, mgr.Live().TakeControl(sessionKey(testKey, TabOwnerWorkspace()), "person"))
	tool, found := registry.Get("browser_login")
	require.True(t, found)

	for _, action := range []string{"save", "load", "list", "clear", "delete"} {
		t.Run(action, func(t *testing.T) {
			result := tool.Execute(context.Background(), map[string]any{"action": action, "name": "shop"})
			require.Contains(t, result.ForLLM, humanControlDeferralMarker)
			require.NotNil(t, result.Deferred)
			require.Empty(t, res.asked, "the store was looked at")
		})
	}
}

// A person takes the wheel while the call waits for another agent's login work.
func TestBrowserLogin_PersonTakesTheWheelDuringTheWait(t *testing.T) {
	mgr, registry, res := loginWheelFixture(t, nil)
	tool, found := registry.Get("browser_login")
	require.True(t, found)
	otherIsDone, err := oneLoginAtATime(context.Background(), testKey)
	require.NoError(t, err)

	answer := make(chan *tools.ToolResult, 1)
	go func() { answer <- tool.Execute(context.Background(), map[string]any{"action": "clear"}) }()
	select {
	case <-res.asked: // past the first check
	case <-time.After(10 * time.Second):
		otherIsDone()
		t.Fatal("the call never got past the first check")
	}
	taken := mgr.Live().TakeControl(sessionKey(testKey, TabOwnerWorkspace()), "person")
	otherIsDone()
	require.True(t, taken)
	select {
	case result := <-answer:
		require.Contains(t, result.ForLLM, humanControlDeferralMarker)
	case <-time.After(10 * time.Second):
		t.Fatal("the call gave no answer")
	}
}
