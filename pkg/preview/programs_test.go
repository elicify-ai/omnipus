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

// The process-edge fake (renderer_fake_test.go) stands in for the PDF renderer
// only. The launcher, confinement, scratch, record and protocol code run for
// real in every test below.

// T-07 / FR-011: success messages, junk and silence cannot replace a readable
// answer from the renderer. Each case really started the fake (its receipt
// exists), and each ends in a renderer failure with no response.
func TestPreviewRenderer_RejectsJunkEmptyAndMarkerOnlyOutput(t *testing.T) {
	for _, behavior := range []string{"junk_zero", "junk_nonzero", "empty", "marker"} {
		t.Run(behavior, func(t *testing.T) {
			p, c := fakeRendererCall(t, t.TempDir(), behavior)
			defer c.finish()
			resp, _, err := p.run(context.Background(), fakeRendererRequest(), previewTestPDF(), nil)
			require.Nil(t, resp)
			require.Error(t, err)
			require.True(t, strings.HasPrefix(err.Error(), "PDF renderer failed"), "MV-1 error: %v", err)
			_, statErr := os.Stat(filepath.Join(c.dir, "receipt.json"))
			require.NoError(t, statErr, "the negative-control renderer really executed")
		})
	}
}

func assertPreviewTreeEnd(t *testing.T, home, mode string) {
	t.Helper()
	p, c := fakeRendererCall(t, home, "tree")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	defer c.finish()
	done := make(chan error, 1)
	go func() { _, _, err := p.run(ctx, fakeRendererRequest(), previewTestPDF(), nil); done <- err }()
	var receipt fakeReceipt
	require.Eventually(t, func() bool {
		raw, err := os.ReadFile(filepath.Join(c.dir, "receipt.json"))
		return err == nil && json.Unmarshal(raw, &receipt) == nil
	}, time.Second, 5*time.Millisecond, "renderer and grandchild must reach the running state")
	require.True(t, processAlive(receipt.PID))
	require.True(t, processAlive(receipt.Child), "positive control: grandchild was alive before cancellation")
	// §3.4 D1: the running record is the call folder, one level above work.
	record := readPreviewOwner(t, c)
	require.Equal(t, "running", record.State)
	require.NotNil(t, record.Launcher)
	require.Equal(t, receipt.PID, record.Launcher.PID)
	if mode == "stop" {
		cancel()
	}
	select {
	case err := <-done:
		if mode == "stop" {
			require.EqualError(t, err, "stopped")
		} else {
			require.EqualError(t, err, "timed out after 120 s")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("renderer did not return after cancellation")
	}
	require.Eventually(t, func() bool { return !processAlive(receipt.PID) && !processAlive(receipt.Child) }, 5*time.Second, 10*time.Millisecond, "AD-6: renderer and grandchild must both be gone")
	c.finish()
	_, err := os.Stat(c.dir)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestPreviewRenderer_DeadlineKillsWholeTree(t *testing.T) {
	assertPreviewTreeEnd(t, t.TempDir(), "deadline")
}
func TestPreviewRenderer_StopKillsWholeTree(t *testing.T) {
	assertPreviewTreeEnd(t, t.TempDir(), "stop")
}

// T-13: exactly fifty real child lifecycles, ten deadlines and ten Stops.
// The thirty successes use a process-edge fake, not a real PDF renderer.
func TestPreviewScratch_FiftyRunsLeaveNoFoldersOrProcesses(t *testing.T) {
	home := t.TempDir()
	for i := 0; i < 50; i++ {
		if i < 10 {
			assertPreviewTreeEnd(t, home, "deadline")
			continue
		}
		if i < 20 {
			assertPreviewTreeEnd(t, home, "stop")
			continue
		}
		p, c := fakeRendererCall(t, home, "valid")
		resp, _, err := p.run(context.Background(), fakeRendererRequest(), previewTestPDF(), nil)
		require.NoError(t, err)
		require.Len(t, resp.Text, 1)
		require.Equal(t, "gatefix", resp.Text[0].Text, "the fake renderer's exact text must come back on every run")
		raw, err := os.ReadFile(filepath.Join(c.dir, "receipt.json"))
		require.NoError(t, err)
		var receipt fakeReceipt
		require.NoError(t, json.Unmarshal(raw, &receipt))
		require.False(t, processAlive(receipt.PID))
		c.finish()
	}
	entries, err := os.ReadDir(filepath.Join(home, "tmp", "preview-calls"))
	require.NoError(t, err)
	require.Empty(t, entries)
}
