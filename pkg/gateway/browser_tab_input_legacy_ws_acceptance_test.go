package gateway

import (
	"context"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// §16.7: the genuine WebSocket reader, not a direct dispatch call, accepts an
// older frame envelope before refusing that action and preserving the socket.
func TestBrowserWSLegacyReloadNeedsTheTabButNotAReconnect(t *testing.T) {
	for _, validate := range []bool{false, true} {
		for _, state := range []string{"missing", "empty", "null"} {
			t.Run(fmt.Sprintf("validate_inbound=%t/%s", validate, state), func(t *testing.T) {
				endpoint, _, _, _, cd := newViewportCDPEndpointWithHolds(t, false, []string{"Page.reload"})
				defer cd.Release()
				dir := t.TempDir()
				h, al := newBrowserWSTestHandler(t, func(cfg *config.Config) {
					cfg.Gateway.ValidateInbound = validate
					cfg.Tools.Browser.CDPURL = endpoint
					cfg.Tools.Browser.StartPageURL = "about:blank"
					cfg.Tools.Browser.ExecPath = filepath.Join(dir, "no-local-chrome")
					cfg.Tools.Browser.ProfileDir = filepath.Join(dir, "profile")
				})
				id := primaryChatAgent(al.GetRegistry()).ID
				m, outcome := al.BrowserManagerForAgent(context.Background(), id, "")
				require.Equal(t, agent.BrowserResolveOK, outcome)
				t.Cleanup(m.Shutdown)
				t.Cleanup(h.Wait)
				srv := httptest.NewServer(h)
				t.Cleanup(srv.Close)
				conn := dialBrowserTestWS(t, srv)
				t.Cleanup(func() { _ = conn.Close() })
				sendWSAuthFrameDevMode(t, conn)
				const chat = "tab-id-legacy"
				require.NoError(t, conn.WriteJSON(generated.BrowserAttachFrame{Type: "browser_attach", AgentId: id, SessionId: chat}))
				require.Equal(t, "attached", readBrowserStatusFrame(t, conn, 5*time.Second).State)
				tabs, active, err := m.ListTabs(m.PanelTabSetID(chat))
				require.NoError(t, err)
				require.Len(t, tabs, 1)
				require.Zero(t, active)
				require.NotEmpty(t, tabs[active].ID)

				invalid := map[string]any{"type": "browser_input", "kind": "reload"}
				if state == "empty" {
					invalid["tab_id"] = ""
				} else if state == "null" {
					invalid["tab_id"] = nil
				}
				require.NoError(t, conn.WriteJSON(invalid))
				refused := readBrowserStatusFrame(t, conn, 5*time.Second)
				require.Equal(t, "error", refused.State)
				require.Contains(t, refused.Message, "browser live: the tab changed at that moment", "normal input refusal, not a schema or attachment failure")
				select {
				case <-cd.Arrived("Page.reload"):
					t.Fatal("reload without a tab id reached Chrome")
				default:
				}

				// The compatibility path must not let a separate error through.
				require.NoError(t, conn.WriteJSON(map[string]any{"type": "browser_input", "kind": "not-an-input-kind"}))
				malformed := readBrowserStatusFrame(t, conn, 5*time.Second)
				require.Equal(t, "error", malformed.State)
				if validate {
					require.Contains(t, malformed.Message, "frame schema validation failed (BrowserInputFrame)")
				} else {
					require.Contains(t, malformed.Message, "accepts gestures only on its dedicated input connection")
				}
				require.NoError(t, conn.WriteJSON(generated.BrowserInputFrame{Type: "browser_input", Kind: "reload", TabId: tabs[active].ID}))
				select {
				case <-cd.Arrived("Page.reload"):
				case <-time.After(5 * time.Second):
					t.Fatal("the next valid request did not reach Chrome on the same socket")
				}
			})
		}
	}
}
