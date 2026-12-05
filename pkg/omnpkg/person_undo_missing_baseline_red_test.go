package omnpkg_test

// Oracle: spec-base.md S8 U2/U2g (no recorded final baseline => keep,
// never reconstruct it during Undo), U2e (list the reason), B5-18/B5-28
// (a kept owner and its memory must not be reached by destructive calls).
// This replaces the old BLOCKED obligation and the developer seam test.
// Real boundary: ImportLoop, durable journal, guard/marks and filesystem.
// Input boundary only: small file-backed kinds and the existing fake Host;
// this is not production memory-kind or workspace-cascade certification.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// seam1DiskKind supplies genuine file footprints and destructive filesystem
// edges to the generic loop. Empty directories have zero file parts, which
// deliberately exercises the named omitempty / zero-part-owner limit.
// loopKind supplies unused export/plan interface members, not Undo results.
type seam1DiskKind struct {
	*loopKind
	root     string
	written  omnpkg.UndoParts
	checks   *[]string
	removals *[]string
}

func seam1DiskImage(root string) (map[string]string, error) {
	image := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		if d.IsDir() {
			image[name+"/"] = ""
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		image[name] = string(raw)
		return nil
	})
	return image, err
}

func (k *seam1DiskKind) parts() (omnpkg.UndoParts, error) {
	image, err := seam1DiskImage(k.root)
	if err != nil {
		return nil, err
	}
	parts := omnpkg.UndoParts{}
	for name, raw := range image {
		if !strings.HasSuffix(name, "/") {
			parts["fixture:"+k.info.Type+"/"+name] = fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
		}
	}
	return parts, nil
}

func (k *seam1DiskKind) Changed(_ context.Context, _ omnpkg.Host, it omnpkg.JournalItem) (bool, string, omnpkg.UndoParts, error) {
	*k.checks = append(*k.checks, it.Ref)
	live, err := k.parts()
	if err != nil {
		return false, "", nil, err
	}
	changed := len(live) != len(k.written)
	for part, hash := range live {
		if k.written[part] != hash {
			changed = true
		}
	}
	return changed, "", live, nil
}

func (k *seam1DiskKind) remove(g *omnpkg.UndoGuard) error {
	if g == nil {
		return fmt.Errorf("seam1 fixture: person Undo has no execution guard")
	}
	live, err := k.parts()
	if err != nil {
		return err
	}
	if err := omnpkg.CheckUndoParts(g.Approved, g.Marks, live, []string{"fixture:" + k.info.Type + "/"}); err != nil {
		return err
	}
	marks := map[string]string{}
	for part := range live {
		marks[part] = omnpkg.UndoEndAbsent
	}
	if len(marks) != 0 {
		if err := g.Mark(marks); err != nil {
			return err
		}
	}
	return os.RemoveAll(k.root)
}

func (k *seam1DiskKind) Undo(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) error {
	*k.removals = append(*k.removals, "undo "+it.Ref)
	return k.remove(h.Run().Guard)
}

func (k *seam1DiskKind) CleanOwned(_ context.Context, _ omnpkg.Host, owner omnpkg.ElementRef, _ string, g *omnpkg.UndoGuard) error {
	*k.removals = append(*k.removals, "clean "+k.info.Type+" of "+owner.Type+":"+owner.ID)
	return k.remove(g)
}

func TestB5PersonUndoMissingBaselineKeepsOwner(t *testing.T) {
	for _, emptyBaseline := range []bool{false, true} {
		name := "baseline_never_recorded"
		if emptyBaseline {
			name = "zero_part_baseline_omitted_after_journal_reload"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			h := newFakeHost(t)
			stage := t.TempDir()
			private, err := omnpkg.OpenDirStore(filepath.Join(stage, "private"))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, private.Close()) })
			h.RunCtx = &omnpkg.RunContext{Op: omnpkg.RunOpApply, Private: private}
			var unused, checks, removals []string
			ownerRoot := filepath.Join(h.Home(), "owner")
			roots := []string{ownerRoot, filepath.Join(ownerRoot, "files"), filepath.Join(ownerRoot, ".omnipus"), filepath.Join(h.Home(), "outside-skill")}
			infos := []omnpkg.KindInfo{
				{Type: "workspace", WritePhase: 30, Phases: []int{30, 60}, Order: 30},
				{Type: "work_files", WritePhase: 10, Order: 50, OwnerTypes: []string{"workspace"}},
				{Type: "agent_memory", WritePhase: 20, Order: 40, OwnerTypes: []string{"workspace"}},
				{Type: "skill", WritePhase: 10, Order: 10},
			}
			var kinds []omnpkg.ItemKind
			for i, info := range infos {
				require.NoError(t, os.MkdirAll(roots[i], 0o700))
				if !emptyBaseline || info.Type == "skill" {
					for _, file := range []string{"a", "b"} {
						require.NoError(t, os.WriteFile(filepath.Join(roots[i], file), []byte("seam1 "+info.Type+" "+file+"\n"), 0o600))
					}
				}
				k := &seam1DiskKind{loopKind: &loopKind{info: info, log: &unused}, root: roots[i], checks: &checks, removals: &removals}
				kinds = append(kinds, k)
			}
			// Capture the fixture's own written evidence after all child files
			// exist, so the owner's footprint also includes the owned trees.
			for _, kind := range kinds {
				k := kind.(*seam1DiskKind)
				k.written, err = k.parts()
				require.NoError(t, err)
			}
			j := omnpkg.JournalFile{Version: omnpkg.JournalVersionItems, State: omnpkg.JournalDone, Items: []omnpkg.JournalItem{
				{Ref: "workspace:owner", Kind: "workspace", Target: "owner", Action: omnpkg.ItemActionAdd, State: omnpkg.ItemStatePublished, Phase: 30},
				{Ref: "workspace:owner", Kind: "workspace", Target: "owner", Action: omnpkg.ItemActionAdd, State: omnpkg.ItemStatePublished, Phase: 60},
				{Ref: "work_files:owned", Kind: "work_files", Target: "files", Owner: "workspace:owner", Action: omnpkg.ItemActionAdd, State: omnpkg.ItemStatePublished, Phase: 10},
				{Ref: "agent_memory:owned", Kind: "agent_memory", Target: "memory", Owner: "workspace:owner", Action: omnpkg.ItemActionAdd, State: omnpkg.ItemStatePublished, Phase: 20},
				{Ref: "skill:outside", Kind: "skill", Target: "outside", Action: omnpkg.ItemActionAdd, State: omnpkg.ItemStatePublished, Phase: 10},
			}}
			save := func(items []omnpkg.JournalItem) error {
				j.Items = items
				return omnpkg.WriteJournal(stage, j)
			}
			apply := omnpkg.NewImportLoop(h, kinds, nil, j.Items, save)
			if emptyBaseline {
				require.Empty(t, apply.TakeBaseline(ctx), "U2g: take the actual zero-file-parts baseline")
				require.Len(t, apply.Items()[1].Baseline, 0, "fixture: actual zero-part baseline on the owner's last phase")
			}
			require.NoError(t, save(apply.Items()))
			raw, err := os.ReadFile(filepath.Join(stage, omnpkg.JournalName))
			require.NoError(t, err)
			var encoded map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(raw, &encoded))
			var itemDocs []map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(encoded["items"], &itemDocs))
			for _, doc := range itemDocs {
				require.NotContains(t, doc, "baseline", "fixture: omitempty persists no empty owner baseline")
			}
			j, err = omnpkg.ReadJournal(stage)
			require.NoError(t, err)
			for _, it := range j.Items {
				require.Nil(t, it.Baseline, "fixture: a fresh disk read really has no baseline")
			}
			before, err := seam1DiskImage(ownerRoot)
			require.NoError(t, err)
			h.RunCtx.Op, h.RunCtx.UndoPolicy = omnpkg.RunOpUndo, omnpkg.UndoPerson
			loop := omnpkg.NewImportLoop(h, kinds, nil, j.Items, save)
			loop.SetUndoMarks(j.UndoMarks, func(m omnpkg.UndoMarks) error {
				j.UndoMarks = m
				return omnpkg.WriteJournal(stage, j)
			})
			checks = nil
			require.Empty(t, loop.DecidePerson(ctx), "U2: execute the real read-only decide pass")
			require.Equal(t, omnpkg.ItemStatePublished, loop.Items()[4].State, "U2: unrelated unchanged skill is still eligible for the act pass")
			afterDecide, err := seam1DiskImage(ownerRoot)
			require.NoError(t, err)
			require.Equal(t, before, afterDecide, "U2: decide changes no owner or memory bytes")
			j.State, j.UndoPolicy = omnpkg.JournalRollingBack, omnpkg.UndoPerson
			require.NoError(t, save(loop.Items()), "W7: persist actual decisions before any removal")
			require.Empty(t, loop.UndoPerson(ctx), "U2: execute the actual guarded act pass")
			require.NoDirExists(t, roots[3], "positive control: unrelated unchanged skill really was removed")
			require.DirExists(t, ownerRoot, "U2g: an owner with no baseline must never be removed")
			after, err := seam1DiskImage(ownerRoot)
			require.NoError(t, err)
			require.Equal(t, before, after, "U2g/B5-18/B5-28: kept owner and all owned memory/files remain byte-for-byte, including empty directories")
			require.Equal(t, []string{"skill:outside"}, checks, "missing owner evidence must not be replaced by checking live children")
			require.Equal(t, []string{"undo skill:outside"}, removals, "no owner/owned Undo or CleanOwned is called")
			require.Empty(t, loop.KeptOwners(), "owner is an item of this loop, not an external agent")
			require.NoError(t, save(loop.Items()))
			persisted, err := omnpkg.ReadJournal(stage)
			require.NoError(t, err)
			for _, it := range persisted.Items {
				require.Nil(t, it.Baseline, "U2g: no final-state baseline fabricated at Undo time")
				if it.Ref == "skill:outside" {
					require.Equal(t, omnpkg.ItemStateUndone, it.State)
				} else {
					require.Equal(t, omnpkg.ItemStateKept, it.State, "missing-baseline owner and owned phase %s/%d", it.Ref, it.Phase)
					require.Equal(t, "final_state_not_recorded", it.KeptReason, "U2g/U2e and PackageImportUndoResult.reason")
					require.Nil(t, it.Approved, "no destructive parts approved for a kept item")
				}
			}
		})
	}
}
