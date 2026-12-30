//go:build linux

package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

func TestFolderSpellingLinux_AutoWritesConnectedFolderWithoutCardOrSandbox(t *testing.T) {
	for _, name := range []string{spellingBueroNFC, spellingFotosNFC} {
		t.Run(name, func(t *testing.T) {
			w := newSpellingWorldAt(t, t.TempDir(), name, ShellModeAuto, false)
			require.False(t, sandbox.TurnPolicyBaseInstalled(), "the comparison requires no sandbox policy")
			require.Nil(t, sandbox.CurrentLinuxBackend(), "the comparison requires no Linux sandbox backend")
			const contents = "connected-write"
			target := filepath.Join(w.mount, "auto-write")
			spellingMustBeAbsent(t, target)
			spellingAllowed(t, w.exec(t, "printf '%s' "+contents+" > "+spellingQuote(target)), "Auto write in the connected folder")
			require.Zero(t, w.requester.callCount(), "a connected-folder write needs no card under Auto")
			got, err := os.ReadFile(target)
			require.NoError(t, err)
			require.Equal(t, contents, string(got), "the actual special-character path received the write")
		})
	}
}
