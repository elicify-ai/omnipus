package browser

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// When downloads could not be set up, the agent hears it with every result and
// with a wait, until a new tab has set them up. Browsing goes on.
func TestDownloadSetup_FailureIsNamedUntilItWorks(t *testing.T) {
	ownDataFolder(t)
	registry, mgr, home := parityDownloadRegistry(t)
	srv := parityPages(t)
	const note = "downloads don't work in this browser"

	// A file where the folder should be, so the folder can't be made.
	inTheWay := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(inTheWay, nil, 0o600))
	downloadsOf(mgr).staging = filepath.Join(inTheWay, "staging")

	opened := parityExec(t, registry, "browser_navigate", map[string]any{"url": srv.MainURL("/downloads")})
	require.False(t, opened.IsError, "the page opens all the same; got: %s", opened.ForLLM)
	require.Contains(t, opened.ForLLM, note)
	clicked := parityExec(t, registry, "browser_click", map[string]any{"selector": "#export"})
	require.False(t, clicked.IsError, "the click works all the same; got: %s", clicked.ForLLM)
	require.Contains(t, clicked.ForLLM, note)
	waited := parityExec(t, registry, "browser_wait", map[string]any{"state": "download"})
	wantRefusal(t, waited, "browser_wait", note, "Opening a new tab")
	require.NotContains(t, waited.ForLLM, `"finished"`)

	require.NoError(t, os.Remove(inTheWay))
	tab := parityExec(t, registry, "browser_open_tab", map[string]any{"url": srv.MainURL("/downloads")})
	require.False(t, tab.IsError, tab.ForLLM)
	require.NotContains(t, tab.ForLLM, note, "the new tab has set them up")
	waited = parityClickAndWait(t, registry, srv.MainURL("/downloads"), "#export")
	require.False(t, waited.IsError, waited.ForLLM)
	require.NotContains(t, waited.ForLLM, note)
	require.Equal(t, browserpages.ExportCSVBody,
		string(parityReadFile(t, filepath.Join(home, "downloads", "report.csv"))))
}
