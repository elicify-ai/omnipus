package browser

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestHandoverShippedDefaultsOfferControl(t *testing.T) {
	defaults := config.DefaultConfig().Tools.Browser
	cfg := parityCfg(t)
	cfg.Enabled = defaults.Enabled
	cfg.LiveViewEnabled = defaults.LiveViewEnabled
	cfg.TakeControlEnabled = defaults.TakeControlEnabled

	registry := tools.NewToolRegistry()
	registerToolsForTestAs(t, registry, cfg, security.NewSSRFChecker([]string{"127.0.0.1"}),
		func(mgr *BrowserManager) ManagerResolver { return newFixedResolver(mgr) })
	pages := a16PageServer(t)
	parityNavigate(t, registry, pages.serveAt(t, "/ready", "<!doctype html><title>Ready</title>"))
	notices := captureHandoverNotices(t)
	const reason = "check the page"
	res := parityExec(t, registry, "browser_handover", map[string]any{"reason": reason})
	require.False(t, res.IsError, "the default configuration offers handover: %s", res.ForLLM)
	notice := receiveHandoverNotice(t, notices)
	require.Equal(t, testTranscriptSessionID, notice.ChatSessionID)
	require.Equal(t, reason, notice.Reason)
}
