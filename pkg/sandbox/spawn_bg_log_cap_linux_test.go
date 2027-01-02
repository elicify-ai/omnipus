//go:build linux

package sandbox

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Several starts in one folder: what the later starts wrote reaches the
// folder's log, at most 1 MiB of it in all, and it is the end that is kept
// (#2353). The first start's own words are not part of that limit.
func TestPreviewChildLog_KeptOutputOfOtherStartsIsCappedAtOneMiB(t *testing.T) {
	const limit = 1 << 20
	const noteAllowance = 128 // one short line that says output was left out
	dir := t.TempDir()
	start := func(script string) *BackgroundLog {
		t.Helper()
		res := startPreviewSpawnWithTimeout(t, []string{"sh", "-c", script}, dir, dir, 5*time.Second)
		require.NoError(t, res.err)
		finishPreviewSpawn(t, res.cmd, 10*time.Second)
		require.NotNil(t, res.log, "the start's output must be kept")
		t.Cleanup(res.log.Close)
		return res.log
	}
	// 700,000 bytes each: either fits in the limit, both together do not.
	const bulk = `head -c 700000 /dev/zero | tr '\000' `
	const holderWords = "words of the first start\n"

	holder := start(`printf 'words of the first start\n'`)
	second := start(`printf 'SECOND-BEGIN\n'; ` + bulk + `b; printf '\nSECOND-END\n'`)
	third := start(`printf 'THIRD-BEGIN\n'; ` + bulk + `c; printf '\nTHIRD-END\n'`)
	second.Close()
	third.Close()
	holder.Close()

	got, err := os.ReadFile(filepath.Join(dir, backgroundLogName))
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(got, []byte(holderWords)), "the first start's own words must stay first")
	kept := len(got) - len(holderWords)
	require.LessOrEqual(t, kept, limit+noteAllowance, "output kept from the other starts is over 1 MiB")
	require.Greater(t, kept, limit-noteAllowance, "more than 1 MiB was written, so the limit should be filled")
	end := "\nSECOND-END\nTHIRD-BEGIN\n" + string(bytes.Repeat([]byte("c"), 700000)) + "\nTHIRD-END\n"
	require.True(t, bytes.HasSuffix(got, []byte(end)), "the end of the output must be kept")
	require.False(t, bytes.Contains(got, []byte("SECOND-BEGIN")), "the oldest output is the part to leave out")
}
