//go:build linux || darwin

package tools

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func cdelRefusedNewCases(t *testing.T, sandboxOn bool) {
	t.Helper()
	t.Run("rm-comment-apostrophe", func(t *testing.T) {
		cdelRefusalCase(t, sandboxOn, cdelOptions{mountName: cdelNamePlain}, func(*cdelWorld) string {
			return "rm -rf photos/ # the user's old copy"
		}, nil)
	})
	findRows := []struct {
		label   string
		command string
	}{
		{"find-depth", "find photos/ -depth -delete"},
		{"find-print", "find photos/ -print -delete"},
	}
	for _, row := range findRows {
		t.Run(row.label, func(t *testing.T) {
			cdelRefusalCase(t, sandboxOn, cdelOptions{mountName: cdelNamePlain}, func(*cdelWorld) string {
				return row.command
			}, nil)
		})
	}
	t.Run("pattern-two-connected-folders", func(t *testing.T) {
		w := cdelNewWorld(t, sandboxOn, cdelOptions{mountName: cdelNamePlain})
		expected := cdelSeedHost(t, w.host, false)
		host2, host2Real, _, expected2 := cdelAddMount(t, w, "photos2")
		before := cdelWorkspaceEntries(t, w.work)
		res := cdelRun(t, w, "rm -rf *", nil)
		cdelAssertRefusedIntact(t, w, res, expected, before)
		require.Greaterf(t, strings.Count(res.ForLLM, cdelNamePlain), strings.Count(res.ForLLM, "photos2"),
			"answer must name the first connected folder %q itself, not only photos2; got: %s", cdelNamePlain, res.ForLLM)
		cdelRequireAllFiles(t, host2, expected2)
		cdelAssertNamedConnection(t, w, "photos2", host2Real)
	})
}
