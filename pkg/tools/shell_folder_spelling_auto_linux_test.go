//go:build linux

package tools

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

func TestFolderSpellingLinux_AutoAsksForConnectedWriteWithoutSandbox(t *testing.T) {
	for _, name := range []string{spellingBueroNFC, spellingFotosNFC} {
		t.Run(name, func(t *testing.T) {
			w := newSpellingWorldAt(t, t.TempDir(), name, ShellModeAuto, false)
			require.False(t, sandbox.TurnPolicyBaseInstalled(), "the comparison requires no sandbox policy")
			require.Nil(t, sandbox.CurrentLinuxBackend(), "the comparison requires no Linux sandbox backend")
			target := filepath.Join(w.mount, "auto-touch")
			spellingMustBeAbsent(t, target)
			spellingAllowed(t, w.exec(t, "touch "+spellingQuote(target)), "approved Auto write in the connected folder")
			require.Equal(t, 1, w.requester.callCount(), "a modifying command must ask once without a sandbox")
			spellingMustExist(t, target)
		})
	}
}
