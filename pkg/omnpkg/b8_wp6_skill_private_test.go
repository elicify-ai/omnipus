package omnpkg_test

// Brief8 item7: source /workspace/wt/a-1094-wp6/.wp6-scratch/wp6_q5_test.go; no original artifact removed.
// This is promotion/reconciliation, not a claim of author-observed pre-fix RED.

// WP-6 author scratch for CA ruling 152 Q5 (promoted by the continuing test author, original scratch retained).
// Expected values come from the ruling's condition: (a) the unpacked
// before-image folder backups/.staging/skill-before-* is removed after the
// publish and on every error path of the restore; (b) a leftover
// skill-before-* after a crash is removed by the existing staging sweep.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func b8WP6StagingBase(h *b8WP6Host) string { return filepath.Join(h.home, "backups", ".staging") }

// skillBeforeLeft lists the scratch folders left behind: the old location
// (skill-* under the staging base) and, after CA ruling 154, any folder in
// the run's private folder (scratch-*).
func b8WP6SkillBeforeLeft(t *testing.T, h *b8WP6Host) []string {
	t.Helper()
	var out []string
	for _, loc := range []struct{ dir, prefix string }{
		{b8WP6StagingBase(h), "skill-"},
		{filepath.Join(h.home, "private"), "scratch-"},
	} {
		ents, err := os.ReadDir(loc.dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		require.NoError(t, err)
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), loc.prefix) {
				out = append(out, filepath.Join(loc.dir, e.Name()))
			}
		}
	}
	return out
}

// TestWP6Q5ScratchIsInPrivate: the scratch exists in private/ while in use
// (the person-undo guard runs inside the restore, before the publish).
func TestWP6Q5ScratchIsInPrivate(t *testing.T) {
	h, p, kp, _, _ := b8WP6PlanReplace(t)
	it := &kp.Items[0]
	require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
	g := b8WP6PersonGuard(t, h, *it)
	mark := g.Mark
	var during []string
	g.Mark = func(ends map[string]string) error {
		during = b8WP6SkillBeforeLeft(t, h)
		return mark(ends)
	}
	h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
	require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
	require.Len(t, during, 1)
	require.True(t, strings.HasPrefix(filepath.Base(during[0]), "scratch-skill-before-"), during[0])
	require.Equal(t, filepath.Join(h.home, "private"), filepath.Dir(during[0]))
	require.Empty(t, b8WP6SkillBeforeLeft(t, h))
}

// (a) every path that unpacks a before-image leaves no skill-before-* folder.
func TestWP6Q5RestoreLeavesNoScratch(t *testing.T) {
	t.Run("write replace (restore check on the unpacked copy)", func(t *testing.T) {
		h, p, kp, _, _ := b8WP6PlanReplace(t)
		require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, &kp.Items[0], p))
		require.Equal(t, omnpkg.ItemStateWritten, kp.Items[0].State)
		require.Empty(t, b8WP6SkillBeforeLeft(t, h))
	})
	t.Run("automatic undo: restore published", func(t *testing.T) {
		h, p, kp, _, r1 := b8WP6PlanReplace(t)
		it := &kp.Items[0]
		require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
		b8WP6Edit(t, h, "notes", b8WP6Md("notes", "edited after"))
		require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
		require.Equal(t, r1, b8WP6Rev(t, h, "notes"))
		require.Empty(t, b8WP6SkillBeforeLeft(t, h))
	})
	t.Run("automatic undo: folder missing, reinstalled", func(t *testing.T) {
		h, p, kp, _, r1 := b8WP6PlanReplace(t)
		it := &kp.Items[0]
		require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
		b8WP6Del(t, h, "notes")
		require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
		require.Equal(t, r1, b8WP6Rev(t, h, "notes"))
		require.Empty(t, b8WP6SkillBeforeLeft(t, h))
	})
	t.Run("automatic undo: already restored", func(t *testing.T) {
		h, p, kp, _, _ := b8WP6PlanReplace(t)
		it := &kp.Items[0]
		require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
		require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
		require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
		require.Empty(t, b8WP6SkillBeforeLeft(t, h))
	})
	t.Run("automatic undo: another generation, skipped", func(t *testing.T) {
		h, p, kp, _, _ := b8WP6PlanReplace(t)
		it := &kp.Items[0]
		require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
		b8WP6Del(t, h, "notes")
		b8WP6Install(t, h, "notes", map[string]string{"SKILL.md": b8WP6Md("notes", "G2")})
		require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
		require.Empty(t, b8WP6SkillBeforeLeft(t, h))
	})
	t.Run("error: corrupt before-image", func(t *testing.T) {
		h, p, kp, _, _ := b8WP6PlanReplace(t)
		it := &kp.Items[0]
		require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
		pr, ok := h.run.Private.(*b8WP6Priv)
		require.True(t, ok, "fixture exposes the before-image store for corruption")
		raw := pr.files[it.Before]
		pr.files[it.Before] = raw[:len(raw)/2]
		require.Error(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
		require.Empty(t, b8WP6SkillBeforeLeft(t, h))
	})
	t.Run("error: before-image of another generation", func(t *testing.T) {
		h, p, kp, _, _ := b8WP6PlanReplace(t)
		it := &kp.Items[0]
		require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
		cp := *it
		cp.Identity = "0000000000000000000000000000000000000000000000000000000000000000"
		err := b8WP6Kind(t).Undo(context.Background(), h, cp)
		require.Error(t, err)
		require.Contains(t, err.Error(), "before_image_missing")
		require.Empty(t, b8WP6SkillBeforeLeft(t, h))
	})
	t.Run("person undo: restored", func(t *testing.T) {
		h, p, kp, _, r1 := b8WP6PlanReplace(t)
		it := &kp.Items[0]
		require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
		g := b8WP6PersonGuard(t, h, *it)
		h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
		require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
		require.Equal(t, r1, b8WP6Rev(t, h, "notes"))
		require.Empty(t, b8WP6SkillBeforeLeft(t, h))
	})
	t.Run("person undo: error, changed since approval", func(t *testing.T) {
		h, p, kp, _, _ := b8WP6PlanReplace(t)
		it := &kp.Items[0]
		require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
		g := b8WP6PersonGuard(t, h, *it)
		b8WP6Edit(t, h, "notes", b8WP6Md("notes", "R2 by a person"))
		h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
		require.ErrorIs(t, b8WP6Kind(t).Undo(context.Background(), h, *it), omnpkg.ErrChangedSinceApproval)
		require.Empty(t, b8WP6SkillBeforeLeft(t, h))
	})
	t.Run("person undo: error, folder missing", func(t *testing.T) {
		h, p, kp, _, _ := b8WP6PlanReplace(t)
		it := &kp.Items[0]
		require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
		g := b8WP6PersonGuard(t, h, *it)
		b8WP6Del(t, h, "notes")
		h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
		require.ErrorIs(t, b8WP6Kind(t).Undo(context.Background(), h, *it), omnpkg.ErrChangedSinceApproval)
		require.Empty(t, b8WP6SkillBeforeLeft(t, h))
	})
}

// (b) a skill-before-* folder left by a crash is removed by the existing
// staging sweep (StagingRegistry.Sweep, journal-less orphan); a staging with
// an unfinished journal next to it is kept (control).
func TestWP6Q5SweepRemovesLeftover(t *testing.T) {
	h := b8WP6NewHost(t, "")
	base := b8WP6StagingBase(h)
	left := filepath.Join(base, "skill-before-123456", "notes")
	require.NoError(t, os.MkdirAll(left, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(left, "SKILL.md"), []byte(b8WP6Md("notes", "leftover")), 0o644))

	keepID := "0b5e7c1a-3f2d-4c8e-9a6b-1d2e3f4a5b6c"
	keepDir := filepath.Join(base, keepID)
	require.NoError(t, os.MkdirAll(keepDir, 0o700))
	j := omnpkg.NewImportJournal(omnpkg.JournalStarted, keepID, "ws-1", []string{"agent-1"})
	require.NoError(t, omnpkg.WriteJournal(keepDir, j))

	reg := omnpkg.NewStagingRegistry(base, time.Now)
	unfinished := reg.Sweep()

	require.Empty(t, b8WP6SkillBeforeLeft(t, h), "the leftover skill-before-* is removed")
	_, err := os.Stat(keepDir)
	require.NoError(t, err, "control: an unfinished import's staging is kept")
	ids := make([]string, 0, len(unfinished))
	for _, u := range unfinished {
		ids = append(ids, u.StagingID)
	}
	require.Equal(t, []string{keepID}, ids)
}
