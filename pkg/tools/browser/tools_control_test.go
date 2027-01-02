package browser

import (
	"testing"
	"time"
)

// controlTestCfg returns a BrowserConfig pointed at an unreachable, local-only
// remote CDP endpoint. NewBrowserManager/RegisterTools never spawn a
// subprocess or touch the network for this config; ensureStarted() takes the
// lazy remote-allocator branch, and the FIRST real chromedp.Run (triggered by
// BrowserManager.Session()) fails immediately with a refused-connection
// error — deterministic and fast, no Chrome binary or network egress
// required.
func controlTestCfg(t *testing.T) BrowserConfig {
	t.Helper()
	return BrowserConfig{
		Enabled:     true,
		Headless:    true,
		PageTimeout: 3 * time.Second,
		ProfileDir:  t.TempDir(),
		CDPURL:      "ws://127.0.0.1:1/unreachable-by-design",
	}
}
