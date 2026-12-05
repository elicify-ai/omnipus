//go:build goolm && stdjson && linux

package pkgcmd

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// A real PTY slave exercises the actual *os.File terminal branch. An in-memory
// reader would use confirm's injected-reader seam and cannot prove that branch.
// This helper never replaces the process's stdin or acquires a controlling tty.
func cliImportModeTerminal(t *testing.T, answer string) *os.File {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	require.NoError(t, err, "instrument: a real PTY is required for B8-S-39")
	t.Cleanup(func() { assert.NoError(t, master.Close()) })
	require.NoError(t, unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0), "unlock PTY slave")
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	require.NoError(t, err, "obtain the PTY slave number")
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	require.NoError(t, err, "open the real terminal input")
	t.Cleanup(func() { assert.NoError(t, slave.Close()) })
	_, err = unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	require.NoError(t, err, "instrument: the input must actually be a terminal")
	_, err = master.WriteString(answer)
	require.NoError(t, err, "put the consent answer into the terminal input")
	return slave
}

// B8-S-39 (331-334), ruling 69: plan and mode precede the terminal prompt;
// only consent allows exactly one apply with the replan's digest.
func TestCLIImportMode_TerminalConsentFollowsThePlanAndBindsTheDigest(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			g := cliImportModeServer(t, mode)
			in := cliImportModeTerminal(t, "y\n")
			_, stderr, err := cliImportModeRun(t, g, in, "--mode", mode)
			require.NoError(t, err, "B8-S-39: terminal consent imports: %s", stderr)
			reqs := cliImportModeRequests(t, g, cliImportModeUploadPath, cliImportModePreviewPath, cliImportModeApplyPath)
			assert.JSONEq(t, `{"mode":"`+mode+`","decisions":[]}`, string(reqs[1].body))
			body := applyBody(t, reqs[2].body)
			assert.Equal(t, mode, body["mode"])
			assert.Equal(t, cliImportModePlanDigest, body["plan_digest"])
			out := g.beforeApply
			cliImportModeConsequences(t, out, mode)
			prompt := strings.Index(out, "[y/N]")
			require.NotEqual(t, -1, prompt, "ruling 69/addendum: terminal consent question is retained")
			for _, fact := range []string{"Mode: " + mode, "Local notes", "Kept your copy of: private.txt"} {
				pos := strings.Index(out, fact)
				require.NotEqual(t, -1, pos, "required fact was printed before consent: %s", fact)
				assert.Less(t, pos, prompt, "B8-S-39: %s must precede the question", fact)
			}
			if mode == "replace" {
				assert.Less(t, strings.Index(out, "scripts/run.sh"), prompt, "overwrites precede consent")
			}
			assert.Equal(t, 1, strings.Count(out, "[y/N]"), "one consent question, no extra password exchange")
		})
	}
}

// S1 declined scenario (1144-1148), B8R-29 and ruling 69: neither --mode
// itself, a negative answer nor Enter alone can consent to the apply.
func TestCLIImportMode_TerminalDeclineNeverApplies(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		for _, answer := range []string{"n\n", "\n"} {
			name := "no"
			if answer == "\n" {
				name = "enter"
			}
			t.Run(mode+"/"+name, func(t *testing.T) {
				g := cliImportModeServer(t, mode)
				in := cliImportModeTerminal(t, answer)
				stdout, _, err := cliImportModeRun(t, g, in, "--mode", mode)
				assert.Equal(t, 1, exitCodeOf(t, err), "declining consent exits 1")
				cliImportModeRequests(t, g, cliImportModeUploadPath, cliImportModePreviewPath)
				cliImportModeConsequences(t, stdout, mode)
				assert.Equal(t, 1, strings.Count(stdout, "[y/N]"), "ask once, not for a password")
				assert.Contains(t, stdout, "Import cancelled", "S1 declined scenario: cancellation is visible")
			})
		}
	}
}
