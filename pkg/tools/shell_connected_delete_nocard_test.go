//go:build linux || darwin

package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

type cdelNoCardScenario struct {
	name      string
	sandboxOn bool
	opts      cdelOptions
}

func TestConnectedFolderDelete_NoCardBeforeRefusal(t *testing.T) {
	scenarios := []cdelNoCardScenario{
		{"auto-on-without-sandbox", false, cdelOptions{mountName: cdelNamePlain, mode: ShellModeAuto}},
		{"auto-on-with-sandbox", true, cdelOptions{mountName: cdelNamePlain, mode: ShellModeAuto}},
		{"auto-off-without-sandbox", false, cdelOptions{mountName: cdelNamePlain, mode: ShellModeAsk}},
		{"auto-off-with-sandbox", true, cdelOptions{mountName: cdelNamePlain, mode: ShellModeAsk}},
		{"god-mode", false, cdelOptions{mountName: cdelNamePlain, mode: ShellModeGod, godMode: true}},
		{"task-run", true, cdelOptions{mountName: cdelNamePlain, mode: ShellModeAuto, task: true}},
	}
	commands := []struct {
		name         string
		withPlainDir bool
		build        func(*cdelWorld) string
	}{
		{"slash", false, func(*cdelWorld) string { return "rm -rf photos/" }},
		{"real-path", false, func(w *cdelWorld) string { return "rm -rf " + cdelQuote(w.host+"/") }},
		{"pattern-star", true, func(*cdelWorld) string { return "rm -rf *" }},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			runConnectedFolderSandbox(t, scenario.sandboxOn, func(t *testing.T) {
				for _, command := range commands {
					t.Run(command.name, func(t *testing.T) {
						opts := scenario.opts
						opts.withPlainDir = command.withPlainDir
						w := cdelNewWorld(t, scenario.sandboxOn, opts)
						expected := cdelSeedHost(t, w.host, false)
						beforeWork := cdelWorkspaceEntries(t, w.work)
						beforeHost := cdelEntries(t, w.host)
						cmd := command.build(w)
						t.Logf("no-card Execute row (%s/%s): %s", scenario.name, command.name, cmd)
						res := w.tool.Execute(w.ctx, cdelToolArgs(cmd, nil))
						require.NotNilf(t, res, "Execute returned no result for %q", cmd)
						require.Equalf(t, 0, w.requester.callCount(),
							"no approval card may be shown before the connected-folder refusal (%s/%s); got: %s",
							scenario.name, command.name, res.ForLLM)
						cdelAssertRefusedIntact(t, w, res, expected, beforeWork)
						require.Equalf(t, beforeHost, cdelEntries(t, w.host),
							"host tree entries must be unchanged (%s/%s)", scenario.name, command.name)
					})
				}
			})
		})
	}
}

func TestConnectedFolderDelete_NoCardCounterCheck(t *testing.T) {
	t.Run("outside-rm-counts-one-card", func(t *testing.T) {
		w := cdelNewWorld(t, false, cdelOptions{mountName: cdelNamePlain, mode: ShellModeAuto})
		outside := filepath.Join(filepath.Dir(w.home), "outside-counter.txt")
		require.NoError(t, os.WriteFile(outside, []byte("made-up outside\n"), 0o644))
		cmd := "rm " + cdelQuote(outside)
		res := w.tool.Execute(w.ctx, cdelToolArgs(cmd, nil))
		require.NotNilf(t, res, "Execute returned no result for %q", cmd)
		require.Equalf(t, 1, w.requester.callCount(),
			"an ordinary rm of a full path outside the workspace must raise exactly one card; got: %s", res.ForLLM)
		require.Falsef(t, res.IsError, "the approved ordinary outside rm must run: %s", res.ForLLM)
		cdelRequireAbsent(t, outside)
	})
}
