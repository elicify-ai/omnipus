package omnpkg_test

// Brief8 item7: source /workspace/wt/a-1094-wp6/.wp6-scratch/wp6_sweep_test.go; no original artifact removed.
// This is promotion/reconciliation, not a claim of author-observed pre-fix RED.

// WP-6 author scratch for CA ruling 153 (promoted by the continuing test author, original scratch retained).
// Expected values from the ruling: every skill import scratch folder lives
// inside the import's own Run().Private, so a staging sweep
// (NewStagingRegistry(base).Sweep()) run in the middle of an apply or an
// undo leaves it, and the apply or undo succeeds. Red against 8d6f1983a
// (scratch in backups/.staging, removed by the sweep), green after the fix.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

const b8WP6SweepStagingID = "7c1d2e3f-4a5b-4c6d-8e9f-0a1b2c3d4e5f"

// sweepHost is the scratch host whose checkpoint can run a hook.
type b8WP6SweepHost struct {
	*b8WP6Host
	onCP func(it *omnpkg.JournalItem)
}

func (s *b8WP6SweepHost) Checkpoint(it *omnpkg.JournalItem) error {
	if s.onCP != nil {
		s.onCP(it)
	}
	return s.b8WP6Host.Checkpoint(it)
}

// liveImportHost gives h a real import staging folder: a started journal
// (so the sweep keeps it) and its private/ as a DirStore Run().Private.
func b8WP6LiveImportHost(t *testing.T, mode string) (*b8WP6Host, string) {
	t.Helper()
	h := b8WP6NewHost(t, mode)
	dir := filepath.Join(b8WP6StagingBase(h), b8WP6SweepStagingID)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, omnpkg.WriteJournal(dir, omnpkg.NewImportJournal(omnpkg.JournalStarted, b8WP6SweepStagingID, "ws-1", []string{"agent-1"})))
	ds, err := omnpkg.OpenDirStore(filepath.Join(dir, omnpkg.StagingPrivateDir))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ds.Close() })
	h.run.Private = ds
	return h, filepath.Join(dir, omnpkg.StagingPrivateDir)
}

// sweepNow runs the existing staging sweep and returns the scratch folders
// found in private/ right after it (names starting with "scratch-").
func b8WP6SweepNow(t *testing.T, h *b8WP6Host, private string) []string {
	t.Helper()
	omnpkg.NewStagingRegistry(b8WP6StagingBase(h), time.Now).Sweep()
	ents, err := os.ReadDir(private)
	require.NoError(t, err)
	var out []string
	for _, e := range ents {
		if e.IsDir() && strings.HasPrefix(e.Name(), "scratch-") {
			out = append(out, e.Name())
		}
	}
	return out
}

// noScratchLeft: neither the old location nor private/ keeps a scratch folder.
func b8WP6NoScratchLeft(t *testing.T, h *b8WP6Host, private string) {
	t.Helper()
	ents, err := os.ReadDir(b8WP6StagingBase(h))
	require.NoError(t, err)
	for _, e := range ents {
		require.False(t, strings.HasPrefix(e.Name(), "skill-"), "scratch in backups/.staging: %s", e.Name())
	}
	pents, err := os.ReadDir(private)
	require.NoError(t, err)
	for _, e := range pents {
		require.False(t, e.IsDir(), "scratch folder left in private/: %s", e.Name())
	}
}

func TestWP6SweepDuringApply(t *testing.T) {
	t.Run("replace", func(t *testing.T) {
		h, private := b8WP6LiveImportHost(t, omnpkg.ItemActionReplace)
		b8WP6Install(t, h, "notes", b8WP6CopyMap(b8WP6LiveFiles))
		p, els := b8WP6Bundle("Notes", map[string]string{"SKILL.md": b8WP6Md("Notes", "bundle"), "ref/b.md": "new b"})
		kp, err := b8WP6Kind(t).Plan(context.Background(), h, els, p, true)
		require.NoError(t, err)
		it := &kp.Items[0]
		require.Equal(t, omnpkg.ItemActionReplace, it.Action)
		var seen []string
		sh := &b8WP6SweepHost{b8WP6Host: h, onCP: func(c *omnpkg.JournalItem) {
			if c.State == omnpkg.ItemStateApplying {
				seen = b8WP6SweepNow(t, h, private)
			}
		}}
		require.NoError(t, b8WP6Kind(t).Write(context.Background(), sh, it, p))
		require.Equal(t, omnpkg.ItemStateWritten, it.State)
		require.Equal(t, "new b", b8WP6Read(t, h, "notes", "ref/b.md"))
		require.NotEmpty(t, seen, "the staged copy is inside private/ when the sweep runs")
		b8WP6NoScratchLeft(t, h, private)
	})
	t.Run("add", func(t *testing.T) {
		h, private := b8WP6LiveImportHost(t, omnpkg.ItemActionAdd)
		p, els := b8WP6Bundle("fresh", map[string]string{"SKILL.md": b8WP6Md("fresh", "bundle")})
		kp, err := b8WP6Kind(t).Plan(context.Background(), h, els, p, true)
		require.NoError(t, err)
		it := &kp.Items[0]
		var seen []string
		sh := &b8WP6SweepHost{b8WP6Host: h, onCP: func(c *omnpkg.JournalItem) {
			if c.State == omnpkg.ItemStateApplying {
				seen = b8WP6SweepNow(t, h, private)
			}
		}}
		require.NoError(t, b8WP6Kind(t).Write(context.Background(), sh, it, p))
		require.Equal(t, omnpkg.ItemStateWritten, it.State)
		require.NotEmpty(t, seen)
		b8WP6NoScratchLeft(t, h, private)
	})
}

func TestWP6SweepDuringUndo(t *testing.T) {
	h, private := b8WP6LiveImportHost(t, omnpkg.ItemActionReplace)
	b8WP6Install(t, h, "notes", b8WP6CopyMap(b8WP6LiveFiles))
	g1, r1 := b8WP6Gen(t, h, "notes"), b8WP6Rev(t, h, "notes")
	p, els := b8WP6Bundle("Notes", map[string]string{"SKILL.md": b8WP6Md("Notes", "bundle"), "ref/b.md": "new b"})
	kp, err := b8WP6Kind(t).Plan(context.Background(), h, els, p, true)
	require.NoError(t, err)
	it := &kp.Items[0]
	require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
	g := b8WP6PersonGuard(t, h, *it)
	mark := g.Mark
	var seen []string
	g.Mark = func(ends map[string]string) error {
		// Inside the restore: the before-image is unpacked, not yet published.
		seen = b8WP6SweepNow(t, h, private)
		return mark(ends)
	}
	h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
	require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
	require.Equal(t, r1, b8WP6Rev(t, h, "notes"))
	require.Equal(t, g1, b8WP6Gen(t, h, "notes"))
	require.NotEmpty(t, seen, "the unpacked before-image is inside private/ when the sweep runs")
	b8WP6NoScratchLeft(t, h, private)
}
