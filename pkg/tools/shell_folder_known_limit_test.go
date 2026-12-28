//go:build linux || darwin

package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Known limit: a source in the working folder that is named through a link is refused. The resolved address works.
func TestFolderSpelling_KnownLimitLinkedWorkSource(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	realRoot := filepath.Join(base, "fixture")
	require.NoError(t, os.Mkdir(realRoot, 0o700))
	linkedRoot := filepath.Join(base, "linked-fixture")
	require.NoError(t, os.Symlink(realRoot, linkedRoot))

	w := newSpellingWorldAt(t, linkedRoot, "connected", ShellModeAsk, false)
	resolvedWork, err := filepath.EvalSymlinks(w.work)
	require.NoError(t, err)
	require.NotEqual(t, w.work, resolvedWork, "the two work-folder addresses must differ")

	for _, op := range []string{"cp", "mv"} {
		t.Run(op, func(t *testing.T) {
			const content = "ordinary workspace file\n"
			name := op + "-source.txt"
			linkedSource := filepath.Join(w.work, name)
			resolvedSource := filepath.Join(resolvedWork, name)
			destination := filepath.Join(w.mount, op+"-destination.txt")
			require.NoError(t, os.WriteFile(resolvedSource, []byte(content), 0o600))
			spellingMustHaveContent(t, linkedSource, content)
			spellingMustBeAbsent(t, destination)

			res := w.exec(t, op+" "+spellingQuote(linkedSource)+" "+spellingQuote(destination))
			spellingRefused(t, res, "linked source for "+op)
			require.Contains(t, res.ForLLM, "path outside working dir")
			require.Contains(t, res.ForLLM, linkedSource, "the guard must identify the refused source, not the destination")
			require.Contains(t, res.ForLLM, "To work in that folder, request a mount for it (request_mount).")
			spellingMustHaveContent(t, resolvedSource, content)
			spellingMustBeAbsent(t, destination)

			res = w.exec(t, op+" "+spellingQuote(resolvedSource)+" "+spellingQuote(destination))
			spellingAllowed(t, res, "resolved source for "+op)
			spellingMustHaveContent(t, destination, content)
			if op == "mv" {
				spellingMustBeAbsent(t, resolvedSource)
			} else {
				spellingMustHaveContent(t, resolvedSource, content)
			}
		})
	}
}
