package browser

// parity_s027_handover_rows_test.go — S-027.8, the two settings-side
// handover refusals. Oracles: the spec's captcha table ("Nobody is there
// (scheduled run), the live view is off, or this agent may not hand over →
// No handover; M-35. 'Off' means that the live view or taking over is
// switched off in the settings. If it isn't known whether the agent may hand
// over, it may not") and M-35's three reasons — never the handover code's
// own behaviour.
//
// Planted mistake: taking over switched off still hands over, an unknown
// permission hands over, or a refusal that hands over anyway.

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// s027SettingsRegistry isolates the two setting refusals in a fresh profile.
func s027SettingsRegistry(t *testing.T, liveView, takeControl bool) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()

	cfg := BrowserConfig{
		Enabled:            true,
		Headless:           true,
		PageTimeout:        15 * time.Second,
		ProfileDir:         t.TempDir(),
		TrustPathChrome:    true,
		LiveViewEnabled:    liveView,
		TakeControlEnabled: takeControl,
	}
	registry := tools.NewToolRegistry()
	mgr := registerToolsForTestAs(t, registry, cfg,
		security.NewSSRFChecker([]string{"127.0.0.1"}),
		func(m *BrowserManager) ManagerResolver { return newFixedResolver(m) })
	t.Cleanup(mgr.Shutdown)
	return registry, mgr
}

// TestS027_8_TakeOverOff_M35LiveViewOff — S-027.8, first case: the live view
// is on but taking over is switched off. The refusal must say that people
// can only watch and must send no handover.
//
// Planted mistake: the handover goes out although nobody can receive it, or
// the refusal names the wrong reason.
func TestS027_8_TakeOverOff_M35LiveViewOff(t *testing.T) {
	notices := captureHandoverNotices(t)
	skipIfNoBrowser(t)
	registry, mgr := s027SettingsRegistry(t, true, false)
	pages := newS027Pages(t)

	// The row's given state: the live view is ON, so the session HAS a live
	// view that nobody is watching. The registry entry is created directly,
	// the way the existing live-view tests do it — view() only creates the
	// entry and takes no control, so still nobody is there.
	mgr.Live().view(sessionKey(testKey, testOwner))

	// The ordinary agent context: nobody to ask, and the settings decide.
	res := mustGetTool(t, registry, "browser_navigate").Execute(
		testsBaseAgentCtx("s0278a"),
		map[string]any{"url": pages.serveAt(t, "/robot", pages.wholePageRobot())})
	require.True(t, res.IsError, "the check stops the run; got: %s", res.ForLLM)
	require.Equal(t, "browser_navigate: this page asks to prove that a person is there (reCAPTCHA). "+
		"Nobody can do it here: people can only watch the browser on this installation (tools.browser.take_control_enabled is off), so I stopped.",
		res.ForLLM, "M-35 must name the check and the exact take-over setting")
	require.NotContains(t, res.ForLLM, wantAskedToAnswerCheck,
		"no handover happened; got: %s", res.ForLLM)
	requireNoHandoverNotice(t, notices)
}

// TestS027_8_LiveViewOff_M35NamesLiveView tests the other settings refusal.
func TestS027_8_LiveViewOff_M35NamesLiveView(t *testing.T) {
	notices := captureHandoverNotices(t)
	skipIfNoBrowser(t)
	registry, _ := s027SettingsRegistry(t, false, true)
	pages := newS027Pages(t)
	res := mustGetTool(t, registry, "browser_navigate").Execute(
		testsBaseAgentCtx("s0278-live-view-off"),
		map[string]any{"url": pages.serveAt(t, "/robot", pages.wholePageRobot())})
	require.True(t, res.IsError, "the check stops the run; got: %s", res.ForLLM)
	require.Equal(t, "browser_navigate: this page asks to prove that a person is there (reCAPTCHA). The live view is off, so I stopped.", res.ForLLM)
	requireNoHandoverNotice(t, notices)
}

// TestS027_8_PermissionUnknown_M35MayNotHandOver — S-027.8, second case: the
// settings are both on, but it isn't known whether this agent may hand over
// (the permission question is open; if it isn't known, it may not) —
// navigate to /robot → M-35 with "You may not hand over the browser", and no
// handover.
//
// Planted mistake: an open permission question is treated as permission
// given, or the refusal names the settings reason instead.
func TestS027_8_PermissionUnknown_M35MayNotHandOver(t *testing.T) {
	notices := captureHandoverNotices(t)
	skipIfNoBrowser(t)
	registry, mgr := s027Registry(t)
	pages := newS027Pages(t)

	// The row's given state: the settings are both on, so the session HAS a
	// live view that nobody is watching. The registry entry is created
	// directly, the way the existing live-view tests do it — view() only
	// creates the entry and takes no control, so still nobody is there.
	mgr.Live().view(sessionKey(testKey, testOwner))

	// The permission of browser_handover is open: a person would have to be
	// asked, and nobody answers inside this call — so it is not known, and
	// the agent may not hand over.
	ctx := WithToolPermission(testsBaseAgentCtx("s0278b"),
		func(string, map[string]any) ToolPermission { return ToolNeedsApproval })

	res := mustGetTool(t, registry, "browser_navigate").Execute(ctx,
		map[string]any{"url": pages.serveAt(t, "/robot", pages.wholePageRobot())})
	require.True(t, res.IsError, "the check stops the run; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "this page asks to prove that a person is there (reCAPTCHA).",
		"M-35's naming; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "You may not ask a person to do it, so I stopped.",
		"the not-known reason (spec S-027.8); got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, wantAskedToAnswerCheck,
		"no handover happened; got: %s", res.ForLLM)
	requireNoHandoverNotice(t, notices)
}
