package browser

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
)

// A browser that says nothing about a new tab gets the same treatment as one that
// refuses the question: there is an error for the log, and the tab counts as open.
func TestOpenedTab_BrowserGivesNoInformation(t *testing.T) {
	root, sent := wireChrome(t)
	m, err := NewBrowserManager(BrowserConfig{Enabled: true, Headless: true, PageTimeout: 5 * time.Second, ProfileDir: t.TempDir()},
		security.NewSSRFChecker(nil))
	require.NoError(t, err)
	m.mu.Lock()
	m.allocCtx, m.allocCancel, m.started = root, func() {}, true
	m.mu.Unlock()
	t.Cleanup(m.Shutdown)
	_, err = m.OpenTurnTab(context.Background(), testSessionID)
	require.NoError(t, err)
	require.Positive(t, sent("Target.getTargetInfo"))
	require.Len(t, m.sessions[testSessionID].tabs, 1)

	tab := m.sessions[testSessionID].tabs[0]
	err = errors.New("no such watcher")
	for _, w := range browserWatchers {
		if w.name == "imitated answers in opened tabs" {
			err = w.tabOpened(context.Background(), m, tab.ctx, tab.targetID)
		}
	}
	require.EqualError(t, err, "the browser gave no information about the new tab")
	require.NoError(t, tab.ctx.Err())
}
