package omnpkg_test

// Ruling-121 RED rows. Independent oracles, never observed output:
// O-121, O-67, O-107: /workspace/omnipus-coordination/decisions/
// 2026-12-03-ca-1094-b3-b5-rulings.md, the numbered rulings. O-D6-12:
// /workspace/logs/1094/spec-b6-workspace.md, D6-12 and R3-02/R3-06.
// Result reads a separate typed write record, never live state. Done paths
// authorize Undo, so kept paths/title/counts must never become done entries.
// No new record codec/location is prescribed. Existing helpers stay untouched.
// GREEN and mutation probes are deferred to an independent CHECK instance.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

func oreModes(t *testing.T, run func(*testing.T, string, string)) {
	t.Helper()
	for _, kind := range []string{omnpkg.ElementTypeWorkFiles, omnpkg.ElementTypeKnowledge} {
		for _, mode := range []string{omnpkg.ItemActionMerge, omnpkg.ItemActionReplace} {
			t.Run(kind+"_"+mode, func(t *testing.T) { run(t, kind, mode) })
		}
	}
}

func oreNew(t *testing.T, kind, mode string, collisions int) oeCase {
	t.Helper()
	old := map[string]string{"unrelated.md": "unrelated person's file"}
	incoming := map[string]string{"added.md": "actual imported addition"}
	for i := 0; i < collisions; i++ {
		rel := fmt.Sprintf("same-%d.md", i)
		old[rel], incoming[rel] = "person's bytes\x00\r\n", "incoming overwrite"
	}
	return oeNew(t, kind, mode, old, incoming)
}

func oreReopen(t *testing.T, c oeCase, dir string, closeStore func()) *fakeHost {
	t.Helper()
	closeStore()
	h := wiHost(t, "s1")
	h.HomeDir = c.h.Home()
	h.RunCtx.Mode, h.RunCtx.Decisions = c.h.RunCtx.Mode, c.h.RunCtx.Decisions
	h.RunCtx.Private, _ = oeDirStore(t, dir)
	return h
}

// The signature is O-67's real optional discovery seam, not a mock Result.
func oreReporter(t *testing.T, kind omnpkg.ItemKind) oeResultReporter {
	t.Helper()
	reporter, ok := kind.(oeResultReporter)
	if !ok {
		t.Fatalf("BLOCKED: %s Result(context.Context, Host, JournalItem) not implemented — required by O-121/O-67", kind.Info().Type)
	}
	return reporter
}

func oreResult(t *testing.T, c oeCase, h *fakeHost, it omnpkg.JournalItem, privateDir string) (omnpkg.ItemRow, error) {
	t.Helper()
	reporter := oreReporter(t, c.kind)
	home, private := oplTake(t, h.Home()), oplTake(t, privateDir)
	checkpoints := len(h.Checkpoints)
	var creates []string
	h.RunCtx.Private = &oeStore{PrivateStore: h.RunCtx.Private, onCreate: func(name string) error {
		creates = append(creates, name)
		return nil
	}}
	row, _, err := reporter.Result(context.Background(), h, it)
	oplUnchanged(t, h.Home(), home)
	oplUnchanged(t, privateDir, private)
	assert.Empty(t, creates, "O-67: Result is read-only, even on an error")
	assert.Len(t, h.Checkpoints, checkpoints, "O-67/O-121: Result never checkpoints an Undo or any write")
	return row, err
}

func oreWant(t *testing.T, row omnpkg.ItemRow, mode string, collisions int) {
	t.Helper()
	assert.Equal(t, "Studio", row.TargetName, "O-121: title recorded when Write targeted the workspace")
	require.Contains(t, row.Counts, "kept_yours", "O-67/O-121: recorded count, not an absent zero-value lookup")
	kept := collisions
	var overwritten []string
	if mode == omnpkg.ItemActionReplace {
		kept = 0
		for i := 0; i < collisions; i++ {
			overwritten = append(overwritten, fmt.Sprintf("same-%d.md", i))
		}
	}
	assert.Equal(t, kept, row.Counts["kept_yours"], "O-121: exact recorded kept count")
	oeWantDisclosure(t, row, overwritten) // O-107: exact listed paths and full overwrite count.
}

// Oracle: O-121 safety condition, O-D6-12. Both kinds, one kept collision.
func TestB6OverwriteRecordMergeUndoKeepsPersonsFile(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		c := oreNew(t, kind, omnpkg.ItemActionMerge, 1)
		private := filepath.Join(t.TempDir(), "private")
		disk, closeDisk := oeDirStore(t, private)
		c.h.RunCtx.Private = disk
		it, _ := c.plan(t, false)
		require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload))
		require.Equal(t, "person's bytes\x00\r\n", oeRead(t, c.path("same-0.md")), "instrument: Merge kept the collision")
		require.Equal(t, "actual imported addition", oeRead(t, c.path("added.md")), "instrument: Undo has a real owned addition")
		it = oeRoundTrip(t, it)
		h := oreReopen(t, c, private, closeDisk)
		require.NoError(t, c.kind.Undo(context.Background(), h, it), "O-D6-12: actual automatic Undo")
		assert.Equal(t, "person's bytes\x00\r\n", oeRead(t, c.path("same-0.md")), "O-121: Undo must not delete or change the person's kept collision")
		_, err := os.Lstat(c.path("added.md"))
		assert.ErrorIs(t, err, os.ErrNotExist, "instrument: Undo really removed its own addition")
		assert.Equal(t, "unrelated person's file", oeRead(t, c.path("unrelated.md")), "O-D6-12: unrelated file survives")
	})
}

// Oracle: O-121/O-67/O-107. Both kinds and modes. A later rename is not
// something the import did; the persisted write title/counts remain exact.
func TestB6OverwriteRecordResultRetainsWriteTitleAfterRename(t *testing.T) {
	oreModes(t, func(t *testing.T, kind, mode string) {
		c := oreNew(t, kind, mode, 1)
		private := filepath.Join(t.TempDir(), "private")
		disk, closeDisk := oeDirStore(t, private)
		c.h.RunCtx.Private = disk
		it, _ := c.plan(t, false)
		require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload))
		it = oeRoundTrip(t, it)
		h := oreReopen(t, c, private, closeDisk)
		live, err := workspace.LoadRecord(h.Home(), "s1")
		require.NoError(t, err)
		live.Name = "Renamed after the import wrote"
		require.NoError(t, workspace.SaveRecord(h.Home(), live))
		title, _, ok := workspace.LoadTitle(h.Home(), "s1")
		require.True(t, ok)
		require.Equal(t, "Renamed after the import wrote", title, "instrument: live title really changed")
		row, err := oreResult(t, c, h, it, private)
		require.NoError(t, err, "O-121: complete write has a readable result record")
		oreWant(t, row, mode, 1)
	})
}

// Oracle: O-121/O-67. Two collisions distinguish recorded counts from a
// constant and from rescanning the now-occupied/edited payload paths.
func TestB6OverwriteRecordResultCountsIgnoreLiveFileChanges(t *testing.T) {
	oreModes(t, func(t *testing.T, kind, mode string) {
		c := oreNew(t, kind, mode, 2)
		private := filepath.Join(t.TempDir(), "private")
		disk, closeDisk := oeDirStore(t, private)
		c.h.RunCtx.Private = disk
		it, _ := c.plan(t, false)
		require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload))
		it = oeRoundTrip(t, it)
		h := oreReopen(t, c, private, closeDisk)
		wiPut(t, h.Home(), "s1", c.folder+"same-0.md", "person edited collision after Write")
		wiPut(t, h.Home(), "s1", c.folder+"added.md", "person edited imported addition")
		require.Equal(t, "person edited collision after Write", oeRead(t, c.path("same-0.md")), "instrument: changed live collision")
		require.Equal(t, "person edited imported addition", oeRead(t, c.path("added.md")), "instrument: changed live addition")
		row, err := oreResult(t, c, h, it, private)
		require.NoError(t, err, "O-121: changed live files do not invalidate recorded result counts")
		oreWant(t, row, mode, 2)
	})
}

// Oracle: O-121 crash rule/O-67. Missing-record classes: before Write,
// applying before copy, and applying with an unrecorded partial copy. No
// unknown result record is deleted or forged to make these crash fixtures.
func TestB6OverwriteRecordMissingRecordErrorsWithoutUndo(t *testing.T) {
	for _, kind := range []string{omnpkg.ElementTypeWorkFiles, omnpkg.ElementTypeKnowledge} {
		for _, phase := range []string{"planned", "applying", "partial_copy"} {
			t.Run(kind+"_"+phase, func(t *testing.T) {
				c := oreNew(t, kind, omnpkg.ItemActionMerge, 1)
				private := filepath.Join(t.TempDir(), "private")
				disk, closeDisk := oeDirStore(t, private)
				c.h.RunCtx.Private = disk
				it, _ := c.plan(t, false)
				if phase != "planned" {
					it.State = omnpkg.ItemStateApplying
				}
				if phase == "partial_copy" {
					wiPut(t, c.h.Home(), "s1", c.folder+"added.md", "unrecorded partial bytes")
				}
				it = oeRoundTrip(t, it)
				h := oreReopen(t, c, private, closeDisk)
				names, err := h.RunCtx.Private.List("")
				require.NoError(t, err)
				// CA173 addendum 7 O2: W1's own candidate plan is not a
				// typed result record. Exclude only this exact filename;
				// every other private file still makes the instrument fail.
				var resultNames []string
				for _, name := range names {
					if name != it.Receipts+".plan" {
						resultNames = append(resultNames, name)
					}
				}
				require.Empty(t, resultNames, "instrument: no write ever saved a typed result record")
				row, err := oreResult(t, c, h, it, private)
				require.Error(t, err, "O-121: missing record is an error, never guessed counts or a successful preview fallback")
				assert.Empty(t, row.TargetName, "O-121: no invented write-time title")
				assert.Empty(t, row.Counts, "O-121: no guessed counts")
				oeWantDisclosure(t, row, nil)
			})
		}
	}
}

// Oracle: O-121 safety condition/O-D6-12. Only actual written file paths
// belong in done; typed title/count evidence must live separately.
func TestB6OverwriteRecordDoneContainsOnlyOwnedPaths(t *testing.T) {
	oreModes(t, func(t *testing.T, kind, mode string) {
		c := oreNew(t, kind, mode, 1)
		private := filepath.Join(t.TempDir(), "private")
		disk, closeDisk := oeDirStore(t, private)
		c.h.RunCtx.Private = disk
		it, _ := c.plan(t, false)
		require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload))
		done := wiDone(t, c.h, it)
		want := []string{c.folder + "added.md"}
		if mode == omnpkg.ItemActionReplace {
			want = append(want, c.folder+"same-0.md")
		}
		paths := make([]string, 0, len(done))
		if len(done) == 0 {
			paths = nil
		}
		for _, entry := range done {
			// Keep the exact tag/hash/path shape. The real Undo below checks
			// the operation's meaning without prescribing a tag's spelling.
			parts := strings.SplitN(entry, "\t", 3)
			require.Len(t, parts, 3, "O-121: title/count metadata is not a done-path entry")
			require.Contains(t, want, parts[2], "O-121: a kept path or title/count is never deletion authority")
			assert.Equal(t, wiSHA(c.payload[wiPkg(parts[2])]), parts[1], "O-D6-12: hash of actual owned file bytes")
			paths = append(paths, parts[2])
		}
		assert.ElementsMatch(t, want, paths, "O-121: exact done paths, no extra title/count/kept entries")

		require.Equal(t, "actual imported addition", oeRead(t, c.path("added.md")), "instrument: Undo has a real owned addition")
		writtenCollision := "person's bytes\x00\r\n"
		if mode == omnpkg.ItemActionReplace {
			writtenCollision = "incoming overwrite"
		}
		require.Equal(t, writtenCollision, oeRead(t, c.path("same-0.md")), "instrument: Replace wrote new bytes; Merge kept old bytes")
		it = oeRoundTrip(t, it)
		h := oreReopen(t, c, private, closeDisk)
		// O-U1: /workspace/logs/1094/spec-base.md, automatic inverse rules.
		require.Equal(t, omnpkg.UndoAutomatic, h.RunCtx.UndoPolicy, "instrument: real automatic Undo, not person's guarded Undo")
		require.NoError(t, c.kind.Undo(context.Background(), h, it), "O-U1/O-D6-12: consume the actual done evidence")
		_, err := os.Lstat(c.path("added.md"))
		assert.ErrorIs(t, err, os.ErrNotExist, "O-U1: Undo removes its own addition")
		assert.Equal(t, "person's bytes\x00\r\n", oeRead(t, c.path("same-0.md")), "O-U1/O-121: Replace restores and Merge retains the exact original bytes")
	})
}
