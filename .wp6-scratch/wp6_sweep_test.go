package wp6scratch

// WP-6 author scratch for CA ruling 153 (never committed, never deleted).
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

const sweepStagingID = "7c1d2e3f-4a5b-4c6d-8e9f-0a1b2c3d4e5f"

// sweepHost is the scratch host whose checkpoint can run a hook.
type sweepHost struct {
	*host
	onCP func(it *omnpkg.JournalItem)
}

func (s *sweepHost) Checkpoint(it *omnpkg.JournalItem) error {
	if s.onCP != nil {
		s.onCP(it)
	}
	return s.host.Checkpoint(it)
}

// liveImportHost gives h a real import staging folder: a started journal
// (so the sweep keeps it) and its private/ as a DirStore Run().Private.
func liveImportHost(t *testing.T, mode string) (*host, string) {
	t.Helper()
	h := newHost(t, mode)
	dir := filepath.Join(stagingBase(h), sweepStagingID)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, omnpkg.WriteJournal(dir, omnpkg.NewImportJournal(omnpkg.JournalStarted, sweepStagingID, "ws-1", []string{"agent-1"})))
	ds, err := omnpkg.OpenDirStore(filepath.Join(dir, omnpkg.StagingPrivateDir))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ds.Close() })
	h.run.Private = ds
	return h, filepath.Join(dir, omnpkg.StagingPrivateDir)
}

// sweepNow runs the existing staging sweep and returns the scratch folders
// found in private/ right after it (names starting with "scratch-").
func sweepNow(t *testing.T, h *host, private string) []string {
	t.Helper()
	omnpkg.NewStagingRegistry(stagingBase(h), time.Now).Sweep()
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
func noScratchLeft(t *testing.T, h *host, private string) {
	t.Helper()
	ents, err := os.ReadDir(stagingBase(h))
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
		h, private := liveImportHost(t, omnpkg.ItemActionReplace)
		install(t, h, "notes", copyMap(liveFiles))
		p, els := bundle("Notes", map[string]string{"SKILL.md": md("Notes", "bundle"), "ref/b.md": "new b"})
		kp, err := kind(t).Plan(context.Background(), h, els, p, true)
		require.NoError(t, err)
		it := &kp.Items[0]
		require.Equal(t, omnpkg.ItemActionReplace, it.Action)
		var seen []string
		sh := &sweepHost{host: h, onCP: func(c *omnpkg.JournalItem) {
			if c.State == omnpkg.ItemStateApplying {
				seen = sweepNow(t, h, private)
			}
		}}
		require.NoError(t, kind(t).Write(context.Background(), sh, it, p))
		require.Equal(t, omnpkg.ItemStateWritten, it.State)
		require.Equal(t, "new b", read(t, h, "notes", "ref/b.md"))
		require.NotEmpty(t, seen, "the staged copy is inside private/ when the sweep runs")
		noScratchLeft(t, h, private)
	})
	t.Run("add", func(t *testing.T) {
		h, private := liveImportHost(t, omnpkg.ItemActionAdd)
		p, els := bundle("fresh", map[string]string{"SKILL.md": md("fresh", "bundle")})
		kp, err := kind(t).Plan(context.Background(), h, els, p, true)
		require.NoError(t, err)
		it := &kp.Items[0]
		var seen []string
		sh := &sweepHost{host: h, onCP: func(c *omnpkg.JournalItem) {
			if c.State == omnpkg.ItemStateApplying {
				seen = sweepNow(t, h, private)
			}
		}}
		require.NoError(t, kind(t).Write(context.Background(), sh, it, p))
		require.Equal(t, omnpkg.ItemStateWritten, it.State)
		require.NotEmpty(t, seen)
		noScratchLeft(t, h, private)
	})
}

func TestWP6SweepDuringUndo(t *testing.T) {
	h, private := liveImportHost(t, omnpkg.ItemActionReplace)
	install(t, h, "notes", copyMap(liveFiles))
	g1, r1 := gen(t, h, "notes"), rev(t, h, "notes")
	p, els := bundle("Notes", map[string]string{"SKILL.md": md("Notes", "bundle"), "ref/b.md": "new b"})
	kp, err := kind(t).Plan(context.Background(), h, els, p, true)
	require.NoError(t, err)
	it := &kp.Items[0]
	require.NoError(t, kind(t).Write(context.Background(), h, it, p))
	g := personGuard(t, h, *it)
	mark := g.Mark
	var seen []string
	g.Mark = func(ends map[string]string) error {
		// Inside the restore: the before-image is unpacked, not yet published.
		seen = sweepNow(t, h, private)
		return mark(ends)
	}
	h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
	require.NoError(t, kind(t).Undo(context.Background(), h, *it))
	require.Equal(t, r1, rev(t, h, "notes"))
	require.Equal(t, g1, gen(t, h, "notes"))
	require.NotEmpty(t, seen, "the unpacked before-image is inside private/ when the sweep runs")
	noScratchLeft(t, h, private)
}
