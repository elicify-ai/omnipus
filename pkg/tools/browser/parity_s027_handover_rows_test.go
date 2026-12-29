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
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// s027NoTakeOverRegistry is s027Registry with TAKING OVER switched off: the
// live view is on, the settings keep the handover from being received. The
// profile dir is this test's own, like s027Registry's.
func s027NoTakeOverRegistry(t *testing.T) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	profileDir, err := os.MkdirTemp("", "s027-no-takeover-*")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(profileDir) })

	cfg := BrowserConfig{
		Enabled:            true,
		Headless:           true,
		PageTimeout:        15 * time.Second,
		ProfileDir:         profileDir,
		TrustPathChrome:    true,
		LiveViewEnabled:    true,
		TakeControlEnabled: false, // the row's settings: taking over is off
	}
	registry := tools.NewToolRegistry()
	mgr := registerToolsForTestAs(t, registry, cfg,
		security.NewSSRFChecker([]string{"127.0.0.1"}),
		func(m *BrowserManager) ManagerResolver { return newFixedResolver(m) })
	t.Cleanup(mgr.Shutdown)
	return registry, mgr
}

// s027NoHandover asserts the row's no-handover half on the session's set:
// the handover never became pending for a person to receive.
func s027NoHandover(t *testing.T, mgr *BrowserManager, why string) {
	t.Helper()
	lv, ok := mgr.Live().lookup(sessionKey(testKey, testOwner))
	require.True(t, ok, "test setup: the session has a live view (%s)", why)
	lv.mu.Lock()
	pending := lv.handoverPending
	lv.mu.Unlock()
	require.False(t, pending, "no handover happened (%s)", why)
}

// TestS027_8_TakeOverOff_M35LiveViewOff — S-027.8, first case: the live view
// is on but taking over is switched off; navigate to /robot → M-35 with "The
// live view is off" (the settings-off reason), and no handover.
//
// Planted mistake: the handover goes out although nobody can receive it, or
// the refusal names the wrong reason.
func TestS027_8_TakeOverOff_M35LiveViewOff(t *testing.T) {
	skipIfNoBrowser(t)
	registry, mgr := s027NoTakeOverRegistry(t)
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
	require.Contains(t, res.ForLLM, "this page asks to prove that a person is there (reCAPTCHA).",
		"M-35's naming; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "The live view is off, so I stopped.",
		"the settings-off reason (spec S-027.8); got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "handed the browser over",
		"no handover happened; got: %s", res.ForLLM)
	s027NoHandover(t, mgr, "taking over switched off")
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
	require.Contains(t, res.ForLLM, "You may not hand over the browser, so I stopped.",
		"the not-known reason (spec S-027.8); got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "handed the browser over",
		"no handover happened; got: %s", res.ForLLM)
	s027NoHandover(t, mgr, "permission not known")
}
