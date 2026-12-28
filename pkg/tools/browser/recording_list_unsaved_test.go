package browser

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The list can't be saved after an action, because a folder stands in its place: the
// action works as always, and its result says once why the recording stopped, where it
// is kept and what is missing. Nothing is recorded afterwards, although the list could
// be saved again by then.
func TestParity_S026_16_ListThatCannotBeSavedEndsTheRecording(t *testing.T) {
	registry, _, home := parityS050Registry(t)
	pages := parityPages(t)
	open := func(page string) map[string]any {
		res := parityExec(t, registry, "browser_navigate", map[string]any{"url": pages.MainURL(page)})
		require.False(t, res.IsError, res.ForLLM)
		var answer map[string]any
		require.NoError(t, json.NewDecoder(strings.NewReader(res.ForLLM)).Decode(&answer), res.ForLLM)
		require.Equal(t, pages.MainURL(page), answer["url"])
		return answer
	}
	started := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start"})
	require.False(t, started.IsError, started.ForLLM)
	require.NotContains(t, open("/a"), "recording", "the list is saved after this one")
	folder, err := filepath.EvalSymlinks(parityS026RecordingsDir(t, home))
	require.NoError(t, err)
	list := filepath.Join(folder, "steps.md")
	require.NoError(t, os.Remove(list))
	require.NoError(t, os.Mkdir(list, 0o755))

	// M-139, followed by M-127.
	require.Regexp(t, `(?s)^the recording stopped: \S.*\. It is kept in `+regexp.QuoteMeta(folder)+
		`\. Part of it is missing: \S.*\.$`, open("/b")["recording"])

	require.NoError(t, os.Remove(list))
	kept := parityListDir(t, folder)
	require.NotEmpty(t, kept)
	require.NotContains(t, open("/a"), "recording", "told once")
	require.Equal(t, kept, parityListDir(t, folder), "nothing is recorded afterwards")
	stopped := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "stop"})
	require.Contains(t, stopped.ForLLM, "no recording is running")
}
