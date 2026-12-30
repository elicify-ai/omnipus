package gateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/stretchr/testify/require"
)

func readSharedControlAudit(t *testing.T, dir string) []audit.Record {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	require.NoError(t, err, "read the real audit sink")
	var input []audit.Record
	for _, line := range splitCancelAuditTestLines(data) {
		if len(line) == 0 {
			continue
		}
		var rec audit.Record
		require.NoError(t, json.Unmarshal(line, &rec), "invalid audit JSON")
		if rec.Event == "browser_person_input" {
			input = append(input, rec)
		}
	}
	return input
}

func TestBrowserPersonAudit_OneAllowedOrRefusedRecordPerConnection(t *testing.T) {
	const account = "audit-account"
	click := browser.LiveInput{Kind: "mouse_down", X: 11, Y: 13, HasXY: true, Button: "left"}
	key := browser.LiveInput{Kind: "key_down", Key: "a", Code: "KeyA", KeyCode: 65, Text: "a"}
	wheel := browser.LiveInput{Kind: "wheel", X: 11, Y: 13, HasXY: true, DeltaY: 17}
	// A public IP literal avoids DNS; only the fake CDP endpoint receives the navigation.
	address := browser.LiveInput{Kind: "navigate", URL: "https://8.8.8.8/audit-content-marker"}
	back := browser.LiveInput{Kind: "navigate_back"}
	move := browser.LiveInput{Kind: "mouse_move", X: 11, Y: 13, HasXY: true}
	keyUp := browser.LiveInput{Kind: "key_up", Key: "a", Code: "KeyA", KeyCode: 65}
	mouseUp := browser.LiveInput{Kind: "mouse_up", X: 11, Y: 13, HasXY: true, Button: "left"}

	for _, watchOnly := range []bool{false, true} {
		mode := "allowed"
		if watchOnly {
			mode = "watch-only"
		}
		t.Run(mode, func(t *testing.T) {
			var historyEntry atomic.Int64
			var endpoint string
			if watchOnly {
				endpoint = sharedControlCDP(t, nil)
			} else {
				// Back must have a previous entry to do more than return successfully.
				endpoint, _ = startTabIDCloseCDP(t, historyEntry.Store)
			}
			f, auditDir := newSharedControlPanelAt(t, watchOnly, endpoint)
			a := f.state.commandAttachment()
			tabID := takePanelInputTabID(t, f.conn)
			wantTabSet := f.manager.OperatorSessionID()
			require.Empty(t, readSharedControlAudit(t, auditDir), "attach alone must not write an input record")
			cases := []struct {
				name   string
				in     browser.LiveInput
				action string
			}{
				{name: "click", in: click}, {name: "key", in: key}, {name: "wheel", in: wheel},
				{name: "address", in: address}, {name: "Back", in: back},
				{name: "open tab", action: "open"}, {name: "switch tab", action: "switch"}, {name: "close tab", action: "close"},
			}
			for idx, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					viewer := "connection-" + tc.name
					require.NoError(t, a.mgr.Live().AttachContext(a.ctx, a.panelSessionID, viewer, nil, nil))
					t.Cleanup(func() { a.mgr.Live().Detach(a.panelSessionID, viewer) })
					f.handler.panelPeople.Store(viewer, &browserPanelPerson{user: account})
					t.Cleanup(func() { f.handler.panelPeople.Delete(viewer) })
					send := func(in browser.LiveInput) {
						t.Helper()
						in.TabID = tabID
						err := f.handler.sendPersonInput(a.ctx, a.mgr, a.panelSessionID, viewer, in)
						if watchOnly && in.Kind != "key_up" && in.Kind != "mouse_up" {
							require.ErrorIs(t, err, browser.ErrWatchOnly, "%s", in.Kind)
							return
						}
						require.NoError(t, err, "%s", in.Kind)
					}
					send(move)
					send(keyUp)
					send(mouseUp)
					require.Len(t, readSharedControlAudit(t, auditDir), idx, "move and releases are not audit actions")

					before := time.Now()
					if tc.action != "" {
						checkAuditedTabAction(t, f, viewer, tc.action, watchOnly)
						if !watchOnly {
							tabID = takePanelInputTabID(t, f.conn)
						}
					} else {
						send(tc.in)
					}
					if tc.in.Kind == "navigate_back" && !watchOnly {
						require.Equal(t, auditPreviousHistoryEntry, historyEntry.Load(), "Back must actually ask the browser for the previous history entry")
					}
					rows := readSharedControlAudit(t, auditDir)
					require.Len(t, rows, idx+1, "the first action on this connection must write exactly one record")
					after := time.Now()
					rec := rows[idx]
					at, err := time.Parse(time.RFC3339Nano, rec.Timestamp)
					require.NoError(t, err)
					require.False(t, at.Before(before) || at.After(after), "audit time %v outside [%v, %v]", at, before, after)
					fields := map[string]any{"user": account, "tab_set": wantTabSet}
					wantSeverity := audit.SeverityInfo
					if watchOnly {
						wantSeverity = audit.SeverityWarn
						fields["reason"] = "watch_only"
					}
					require.Equal(t, wantSeverity, rec.Severity)
					require.Equal(t, fields, rec.Fields, "no address, key, text, or other action detail belongs in the record")

					send(wheel)
					send(keyUp)
					send(mouseUp)
					require.Equal(t, rows, readSharedControlAudit(t, auditDir), "the same connection must not write another record")
				})
			}
		})
	}

	t.Run("delivery and tab-set scope", testPersonAuditScope)
}

func checkAuditedTabAction(t *testing.T, f handlerContextFixture, viewer, action string, watchOnly bool) {
	t.Helper()
	set := f.state.commandAttachment().panelSessionID
	oldTabs, oldActive, err := f.manager.ListTabs(set)
	require.NoError(t, err)
	var tabID string
	if action != "open" {
		require.NotEmpty(t, oldTabs, "the original tab must exist before a switch or close")
		tabID = requirePanelTabID(t, tabsToBrowserTabsWire(oldTabs)[0])
	}
	f.handler.handleTabAction(f.conn, f.state, viewer, marshalTabActionFrame(t, action, tabID))
	tabs, active, err := f.manager.ListTabs(set)
	require.NoError(t, err)
	if watchOnly {
		status := readWCFrame(t, f.conn, 2*time.Second)
		require.Equal(t, "error", status.State)
		require.Equal(t, sharedControlWatchOnly, status.Message)
		require.Equal(t, oldTabs, tabs)
		require.Equal(t, oldActive, active)
		return
	}
	switch action {
	case "open":
		require.Len(t, tabs, len(oldTabs)+1)
		require.Equal(t, len(oldTabs), active)
	case "switch":
		require.Len(t, tabs, len(oldTabs))
		require.Equal(t, 0, active)
	case "close":
		require.Len(t, tabs, len(oldTabs)-1)
	}
}

func testPersonAuditScope(t *testing.T) {
	for _, tc := range []struct {
		name      string
		watchOnly bool
	}{{"allowed", false}, {"watch-only", true}} {
		t.Run(tc.name, func(t *testing.T) {
			var rejectNextClick atomic.Bool
			f, auditDir := newSharedControlPanel(t, tc.watchOnly, func(method string, _ map[string]json.RawMessage) (bool, string) {
				if method == "Input.dispatchMouseEvent" && rejectNextClick.CompareAndSwap(true, false) {
					return false, "fixture did not deliver this click to the page"
				}
				return false, ""
			})
			a := f.state.commandAttachment()
			const viewer = "fixture-viewer"
			firstID := takePanelInputTabID(t, f.conn)
			click := browser.LiveInput{TabID: firstID, Kind: "mouse_down", X: 11, Y: 13, HasXY: true, Button: "left"}
			wheel := browser.LiveInput{Kind: "wheel", X: 11, Y: 13, HasXY: true, DeltaY: 17}
			if !tc.watchOnly {
				f.handler.handleTabAction(f.conn, f.state, viewer, marshalTabActionFrame(t, "switch", "missing"))
				require.Equal(t, "error", readWCFrame(t, f.conn, 2*time.Second).State)
				require.Empty(t, readSharedControlAudit(t, auditDir), "a failed tab command did not reach a tab")
				rejectNextClick.Store(true)
				err := f.handler.sendPersonInput(a.ctx, a.mgr, a.panelSessionID, viewer, click)
				require.ErrorContains(t, err, "fixture did not deliver this click to the page")
				require.False(t, rejectNextClick.Load(), "the fake browser must have refused the actual command")
				require.Empty(t, readSharedControlAudit(t, auditDir), "an undelivered click must not write an audit record")
			}

			other := a.mgr.BrowsingKey().String() + "/session:second-audit-chat"
			_, err := a.mgr.SessionContext(a.ctx, other)
			require.NoError(t, err)
			require.Equal(t, other, a.mgr.PanelTabSetID("second-audit-chat"))
			require.NotEqual(t, a.panelSessionID, other)
			otherID := observePanelInputTabID(t, a.ctx, a.mgr, other, "second-audit-chat", viewer)
			idsBySet := map[string]string{a.panelSessionID: firstID, other: otherID}
			before := time.Now()
			for _, set := range []string{a.panelSessionID, a.panelSessionID, other, other} {
				wheel.TabID = idsBySet[set]
				err := f.handler.sendPersonInput(a.ctx, a.mgr, set, viewer, wheel)
				if tc.watchOnly {
					require.ErrorIs(t, err, browser.ErrWatchOnly)
				} else {
					require.NoError(t, err)
				}
			}
			rows := readSharedControlAudit(t, auditDir)
			if tc.watchOnly {
				require.Len(t, rows, 1, "watch-only refusal is once per connection, not once per tab set")
				require.Equal(t, audit.SeverityWarn, rows[0].Severity)
				require.Equal(t, map[string]any{"user": "fixture-account", "tab_set": a.panelSessionID, "reason": "watch_only"}, rows[0].Fields)
			} else {
				require.Len(t, rows, 1, "changing tab sets on the same connection must not write a second allowed record")
				require.Equal(t, audit.SeverityInfo, rows[0].Severity)
				require.Equal(t, map[string]any{"user": "fixture-account", "tab_set": a.panelSessionID}, rows[0].Fields)
			}
			after := time.Now()
			for _, row := range rows {
				at, err := time.Parse(time.RFC3339Nano, row.Timestamp)
				require.NoError(t, err)
				require.False(t, at.Before(before) || at.After(after), "audit time %v outside [%v, %v]", at, before, after)
			}
		})
	}
}
