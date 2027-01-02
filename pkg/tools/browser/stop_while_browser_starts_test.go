package browser

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Tools that never wait for the browser to start, each with the reason. A tool
// that is not named here has to wait in the test below, and then end with a Stop.
var toolsThatNeverStartTheBrowser = map[string]string{
	"browser_list_tabs":     "only reads the list of open tabs",
	"browser_handle_dialog": "answers a dialog of a tab that is already open",
	"browser_handover":      "only passes the wheel to the person",
	"browser_steps":         "every step is a call of its own tool",
}

// Tools that act on a tab named by its ID: without a browser there is none,
// so they can only wait for the start of another call.
var toolsThatNeedAnOpenTab = map[string]bool{
	"browser_switch_tab": true,
	"browser_close_tab":  true,
}

type stopTestResolver struct{ *fixedResolver }

func (stopTestResolver) LoginStore() (*credentials.Store, bool, error) { return nil, false, nil }
func (stopTestResolver) LoginUse(context.Context, string) tools.LoginUse {
	return tools.LoginNotApproved
}
func (stopTestResolver) MayAskForLogin(context.Context) bool { return false }

func stopTestTools(t *testing.T, m *BrowserManager) (*tools.ToolRegistry, func(string) map[string]any) {
	t.Helper()
	m.ssrf = security.NewSSRFChecker([]string{"127.0.0.1"})
	home := t.TempDir()
	file := filepath.Join(home, "cv.txt")
	require.NoError(t, os.WriteFile(file, []byte("cv"), 0o600))
	registry := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(registry, stopTestResolver{newOperatorResolver(m)}, true, home, true))
	return registry, func(name string) map[string]any {
		switch name {
		case "browser_upload_file":
			return map[string]any{"selector": "#file", "path": file}
		case "browser_login":
			return map[string]any{"action": "clear"}
		}
		var tabID string
		if toolsThatNeedAnOpenTab[name] {
			tabs, active, err := m.ListTabs(m.OperatorSessionID())
			require.NoError(t, err)
			require.GreaterOrEqual(t, active, 0)
			require.Less(t, active, len(tabs))
			tabID = tabs[active].ID
			require.NotEmpty(t, tabID, "the command names the tab already open in the held set")
		}
		return minimalArgsFor(name, tabID)
	}
}

// requireStopEndsCall starts the tool, waits until it hangs at the start of the
// browser, and stops it.
func requireStopEndsCall(t *testing.T, tool tools.Tool, args map[string]any, hangs func() bool) {
	t.Helper()
	turn, stop := context.WithCancel(context.Background())
	defer stop()
	ended := make(chan *tools.ToolResult, 1)
	go func() { ended <- tool.Execute(turn, args) }()
	for limit := time.Now().Add(5 * time.Second); !hangs(); time.Sleep(5 * time.Millisecond) {
		select {
		case result := <-ended:
			t.Fatalf("the call ended before it waited for the browser: %q", result.ForLLM)
		default:
		}
		require.True(t, time.Now().Before(limit), "the call never came to the start of the browser")
	}
	stop()
	select {
	case result := <-ended:
		require.True(t, result.IsError, "a stopped call must not report success: %q", result.ForLLM)
	case <-time.After(time.Second):
		t.Fatal("the call still ran one second after the Stop")
	}
}

// A Stop ends every browser call within a second, also while the browser is
// still starting. The tools come from the registry, so a new one is checked too.
func TestStopWhileBrowserStarts_EveryToolEndsWithinASecond(t *testing.T) {
	names := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(names, newOperatorResolver(newTestManagerWithFakeTabs(t)), true, t.TempDir(), true))
	all := names.GetAll()
	require.NotEmpty(t, all)
	for _, listed := range all {
		name := listed.Name()
		if toolsThatNeverStartTheBrowser[name] != "" {
			continue
		}
		if !toolsThatNeedAnOpenTab[name] {
			t.Run(name+"/starts the browser itself", func(t *testing.T) {
				m, entered, release, _ := blockedLocalStartupManager(t)
				defer release()
				registry, args := stopTestTools(t, m)
				tool, ok := registry.Get(name)
				require.True(t, ok)
				requireStopEndsCall(t, tool, args(name), func() bool {
					select {
					case <-entered:
						return true
					default:
						return false
					}
				})
			})
		}
		t.Run(name+"/another call starts it", func(t *testing.T) {
			m := newTestManagerWithFakeTabs(t)
			sid := sessionKey(testKey, TabOwnerWorkspace())
			_, err := m.Session(sid)
			require.NoError(t, err)
			registry, args := stopTestTools(t, m)
			tool, ok := registry.Get(name)
			require.True(t, ok)
			release, err := m.acquireLiveTabCommand(context.Background(), sid)
			require.NoError(t, err)
			defer release()
			requireStopEndsCall(t, tool, args(name), func() bool {
				m.mu.Lock()
				defer m.mu.Unlock()
				return m.tabCommands[sid].users > 1
			})
		})
	}
}
