package browser

import (
	"context"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestRememberDeviceRecordsOmnipusTick(t *testing.T) {
	const agent = "browser-audit-agent"
	for _, tc := range []struct {
		name, label, attrs, tool  string
		unread, recorded, checked bool
	}{
		{"code", "Remember this device for 30 days", "", "browser_type", false, true, true},
		{"approval with dialog", "Stay signed in", `disabled onclick="alert('Check your device')"`, "browser_wait", true, true, true},
		{"already checked", "Stay signed in", "checked", "browser_wait", false, false, true},
		{"refused by page", "Remember this device", `onclick="event.preventDefault()"`, "browser_type", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSignInTest(t, `<form>`+rememberCodeField+rememberBox("r", tc.label, tc.attrs)+`</form><p id="approved" hidden>Done</p>`)
			h := newAuditHarness(t)
			s.registry.SetAuditLogger(h.log)
			ctx := tools.WithAgentID(context.Background(), agent)
			s.card.open = answered(tools.SignInAnswered, testCode)
			args := askCode(nil)
			if tc.tool == "browser_wait" {
				filled := parityExecCtx(t, s.registry, "browser_type", ctx, args)
				require.False(t, filled.IsError, filled.ForLLM)
				require.Equal(t, testCode, rememberFixtureValue(t, s, "document.querySelector('#code').value"))
				rememberFixtureValue(t, s, "document.querySelector('#r').disabled = false; 'ready'")
				s.card.open = answered(tools.SignInAnswered, "")
				args = map[string]any{"selector": "#approved", "ask_person": "Approve on your phone"}
			}
			res := parityExecCtx(t, s.registry, tc.tool, ctx, args)
			if tc.unread {
				require.True(t, res.IsError, "the dialog prevents reading the tick result: %s", res.ForLLM)
				require.Contains(t, res.ForLLM, "Check your device")
				require.False(t, parityExecCtx(t, s.registry, "browser_handle_dialog", ctx, map[string]any{"accept": true}).IsError)
			} else {
				require.False(t, res.IsError, res.ForLLM)
			}
			require.Equal(t, strconv.FormatBool(tc.checked), s.eval(t, "String(document.querySelector('#r').checked)"), "checkbox state in Chrome")
			var ticks []map[string]any
			for _, entry := range h.eventsNamed(t, audit.EventBrowserAction) {
				details, ok := entry["details"].(map[string]any)
				require.True(t, ok, "browser action details are present")
				if details["action"] == "omnipus_tick_remember_device" {
					ticks = append(ticks, entry)
				}
			}
			if !tc.recorded {
				require.Empty(t, ticks, "an already-checked box must not produce an action")
				return
			}
			require.Len(t, ticks, 1, "Omnipus's checkbox click must produce one action entry")
			require.Equal(t, agent, ticks[0]["agent_id"])
			require.Equal(t, tc.tool, ticks[0]["tool"])
			details := map[string]any{
				"action": "omnipus_tick_remember_device", "site": s.pages.url,
				"phrase": "remember this device", "result_unread": tc.unread,
			}
			if tc.tool == "browser_wait" {
				details["phrase"] = "stay signed in"
			}
			if !tc.unread {
				details["stayed_ticked"] = true
			}
			actual, ok := ticks[0]["details"].(map[string]any)
			require.True(t, ok, "checkbox action details are present")
			for _, key := range []string{"workspace_id", "browsing_key", "tab_owner", "host"} {
				require.Contains(t, actual, key, "standard browser action metadata is present")
				delete(actual, key)
			}
			require.Equal(t, details, actual, "only the fixed phrase and site belong in the checkbox details")
		})
	}
}

func TestRememberDeviceRecordsUnreadClick(t *testing.T) {
	s := newSignInTest(t, `<form>`+rememberCodeField+rememberBox("r", rememberDeviceName, "")+`</form><script>
	  const box = document.querySelector('#r');
	  const click = box.click.bind(box);
	  box.click = () => { click(); throw new Error('Checkbox reply was lost'); };
	</script>`)
	h := newAuditHarness(t)
	s.registry.SetAuditLogger(h.log)
	got := requireRememberFilled(t, rememberFill(t, s))
	require.Equal(t, "1", s.eval(t, rememberChecked), "the click reached the page before the exception")
	require.Equal(t, testCode, s.eval(t, "document.querySelector('#code').value"))
	requireRememberName(t, got, "")
	require.Equal(t, "Omnipus could not check whether the page offers to remember this device.", got["note"])
	ticks := rememberAuditTicks(t, h)
	require.Len(t, ticks, 1, "the click with no reply still produced one action")
	require.Equal(t, true, ticks[0]["result_unread"])
	require.NotContains(t, ticks[0], "stayed_ticked", "no post-click state was read")
}

func rememberAuditTicks(t *testing.T, h *auditHarness) []map[string]any {
	t.Helper()
	var ticks []map[string]any
	for _, entry := range h.eventsNamed(t, audit.EventBrowserAction) {
		details, ok := entry["details"].(map[string]any)
		require.True(t, ok, "browser action details are present")
		if details["action"] == "omnipus_tick_remember_device" {
			ticks = append(ticks, details)
		}
	}
	return ticks
}
