package agent

// Shared set-up for the parity rows that run direct turns against a loop of
// their own.
//
// Building the loop wires its browsing right away — the manager for the row's
// browsing key already exists by the time the row can install anything, and
// per-key caching means a factory that is only stored is never asked again. The
// install therefore stores the factory AND rebuilds the manager for the same key
// the wiring built, so the first browser call of the turn finds the row's own
// set-up.

import (
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

// installParityLoopBrowser puts a row's own browser set-up on a loop that is
// already built, and returns the browsing key the loop's turns resolve (its
// text form, as the tools see it). The factory is stored on the loop and the
// manager for the row's browsing key is rebuilt from it — the rebuilt manager
// is what every call of the turn then finds.
func installParityLoopBrowser(
	al *AgentLoop,
	factory func(browser.BrowsingKey) (*browser.BrowserManager, error),
) string {
	al.mu.Lock()
	al.browserFactory = factory
	al.mu.Unlock()

	key, err := browser.ResolveBrowsingKeyForAgent(omnipusHome(), testDefaultAgentID, "")
	if err != nil {
		return ""
	}
	al.rewireBrowserManagerForKey(key, factory)
	return key.String()
}
