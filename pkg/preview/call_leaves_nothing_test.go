//go:build darwin || linux

package preview

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// assertRootHoldsNoCalls is the T-101 oracle after finish: the call root
// still exists (§3.4 D2's finish removes call folders, never the root) and
// holds no <id> — no call folder, record or work folder survives. Reading the
// root's entries is what lets a leaked folder or record fail the test; a
// NoDirExists on the root itself would pass on any code that leaves it.
func assertRootHoldsNoCalls(t *testing.T, callRoot string) {
	t.Helper()
	entries, err := os.ReadDir(callRoot)
	require.NoError(t, err, "T-101 §3.4 D2: the call root stays; finish removes call folders, not the root")
	require.Empty(t, entries,
		"T-101 §3.4 D2: a finished call leaves no <id> behind — no folder, record or work folder")
}

// T-101 / §3.4 D2 (B-21, B-22): a normal call leaves NOTHING behind — after
// success, failure and Stop, the call root holds no <id>. Production defers
// c.finish() in the service (pkg/preview/service.go), so the test calls it in
// the body before the oracle — at cleanup time the assertions are long over.
// The oracle checks the call root's entries, not only work/, so a leaked
// record or folder is seen. The live tree's location is proven by the
// converter's own recorded working folder (success/failure) and by the live
// folder during the Stop window — on the pre-amendment layout the call tree
// lives at the old root, which is this test's RED.
func TestPreviewCall_LeavesNothingBehind(t *testing.T) {
	home := t.TempDir()
	callRoot := filepath.Join(home, "tmp", "preview-calls")

	t.Run("success", func(t *testing.T) {
		p, c := fakeRendererCall(t, home, "cwd_valid")
		t.Cleanup(c.finish)
		resp, _, err := p.run(context.Background(), fakeRendererRequest(), previewTestPDF(), nil)
		require.NoError(t, err)
		require.NotNil(t, resp, "instrument: the success call rendered")
		assertCallRanInCallTree(t, c)
		c.finish()
		assertRootHoldsNoCalls(t, callRoot)
	})

	t.Run("failure", func(t *testing.T) {
		p, c := fakeRendererCall(t, home, "cwd_invalid")
		t.Cleanup(c.finish)
		_, _, err := p.run(context.Background(), fakeRendererRequest(), previewTestPDF(), nil)
		require.Error(t, err, "instrument: the failure call really failed")
		assertCallRanInCallTree(t, c)
		c.finish()
		assertRootHoldsNoCalls(t, callRoot)
	})

	t.Run("stop", func(t *testing.T) {
		p, c := fakeRendererCall(t, home, "block")
		t.Cleanup(c.finish)
		ctx, cancel := context.WithCancel(context.Background())
		finished := make(chan struct{})
		var conversionErr error
		go func() {
			defer close(finished)
			_, _, conversionErr = p.run(ctx, fakeRendererRequest(), previewTestPDF(), nil)
		}()
		defer func() { cancel(); <-finished }()

		// While the call is live, its folder exists under the call root —
		// this is where the next startup's recovery would look for it.
		var liveDirs []string
		require.Eventually(t, func() bool {
			liveDirs, _ = filepath.Glob(filepath.Join(callRoot, "*"))
			return len(liveDirs) == 1
		}, 20*time.Second, 10*time.Millisecond,
			"T-101 §3.4 D1: the live call's folder exists at <home>/tmp/preview-calls/<id>")

		cancel()
		select {
		case <-finished:
			require.Error(t, conversionErr, "the stop ends the call")
		case <-time.After(15 * time.Second):
			t.Fatal("T-101: the stop did not end the call")
		}
		c.finish()
		assertRootHoldsNoCalls(t, callRoot)
	})
}

// assertCallRanInCallTree reads the fake renderer's recorded working folder
// and requires it to be <home>/tmp/preview-calls/<id>/work.
func assertCallRanInCallTree(t *testing.T, c *call) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(c.dir, "cwd-receipt.json"))
	require.NoError(t, err, "instrument: the fake renderer recorded its working folder")
	var receipt struct {
		Cwd string `json:"cwd"`
	}
	require.NoError(t, json.Unmarshal(raw, &receipt))
	inCallTree := strings.Contains(receipt.Cwd, filepath.Join("tmp", "preview-calls")+string(filepath.Separator)) &&
		strings.HasSuffix(receipt.Cwd, filepath.Join("work"))
	require.True(t, inCallTree,
		"T-101 §3.4 D1: the call tree lives at <home>/tmp/preview-calls/<id>/work (renderer cwd was %s)", receipt.Cwd)
}

// T-90 case f (kept rule, Stage 3): the end of every call unlinks a link left
// in scratch and never follows it to the outside. A link to an outside folder
// is planted in the scratch folder, finish runs, and the outside tree must be
// byte-identical while the scratch folder is gone.
func TestPreviewCall_FinishUnlinksScratchLinkNeverFollowsIt(t *testing.T) {
	outside := t.TempDir()
	sentinel := filepath.Join(outside, "E5", "S5")
	require.NoError(t, os.MkdirAll(filepath.Dir(sentinel), 0o700))
	require.NoError(t, os.WriteFile(sentinel, []byte("S5: cleanup must not follow the link\n"), 0o600))
	before := scratchOutsideSnapshot(t, outside)

	start, err := processStart(os.Getpid())
	require.NoError(t, err)
	c, err := newCall(t.TempDir(), os.Getpid(), start)
	require.NoError(t, err)
	t.Cleanup(c.finish)
	require.NoError(t, os.Symlink(filepath.Join(outside, "E5"), filepath.Join(c.dir, "cleanup-link")))
	require.NoError(t, os.WriteFile(filepath.Join(c.dir, "ordinary"), []byte("x"), 0o600))

	c.finish()
	require.NoDirExists(t, c.dir, "AD-8: end-of-call cleanup removes the scratch folder itself")
	require.Equal(t, before, scratchOutsideSnapshot(t, outside),
		"T-90: cleanup must unlink links, never traverse their outside targets")
}
