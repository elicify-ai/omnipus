package omnpkg_test

// b6_work_import_test.go — the import side of the two file kinds of a
// workspace, work_files and knowledge (B6: D6-10, D6-12, D6-13, B6W-12,
// B6R-04, B6R-05, scenarios B6R-S-03, B6R-S-06, B6R-S-08, B6R-S-09, B6-S-13).
// Expected values come from the B6 spec and base W5/U2, never from the code
// under test. Every test drives the kind through its ItemKind methods with
// the fake Host.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const wiSrc = "src1" // the bundle's workspace source id

func wiPkg(rel string) string { return "omnipus/workspaces/" + wiSrc + "/work/" + rel }

func wiSHA(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// wiHost is a fake Host whose bundle workspace src1 maps to target.
func wiHost(t *testing.T, target string) *fakeHost {
	t.Helper()
	h := newFakeHost(t)
	h.RunCtx.Op = omnpkg.RunOpApply
	h.RunCtx.UndoPolicy = omnpkg.UndoAutomatic
	h.RunCtx.Targets = fakeTargets{"workspace:" + wiSrc: target}
	return h
}

// wiExisting makes workspace s1 "Studio" with work/notes/a.md (the person's).
func wiExisting(t *testing.T, home string) {
	t.Helper()
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{ID: "s1", Name: "Studio", Status: "active"}))
	wiPut(t, home, "s1", "notes/a.md", "mine")
}

// wiNew reserves the folder of a new workspace the way the workspace kind's
// phase-10 item does (no record).
func wiNew(t *testing.T, home, id string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(home, "workspaces", id), 0o700))
}

func wiPut(t *testing.T, home, ws, rel, body string) {
	t.Helper()
	p := filepath.Join(home, "workspaces", ws, "work", filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
}

func wiRead(t *testing.T, home, ws, rel string) (string, bool) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, "workspaces", ws, "work", filepath.FromSlash(rel)))
	if errors.Is(err, fs.ErrNotExist) {
		return "", false
	}
	require.NoError(t, err)
	return string(raw), true
}

// wiFilesElement is the work_files element of src1 with files (rel → body).
func wiFilesElement(files map[string]string) (omnpkg.ManifestElement, b6Payload) {
	el := omnpkg.ManifestElement{
		Type: omnpkg.ElementTypeWorkFiles, Schema: 1, SourceID: wiSrc + "/work", Name: "Work files",
		Ref: "work_files:" + wiSrc + "/work", Owner: "workspace:" + wiSrc,
	}
	p := b6Payload{}
	rels := make([]string, 0, len(files))
	for rel := range files {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		el.Files = append(el.Files, wiPkg(rel))
		el.Bytes += int64(len(files[rel]))
		p[wiPkg(rel)] = []byte(files[rel])
	}
	return el, p
}

func wiKind(t *testing.T, typ string) omnpkg.ItemKind {
	t.Helper()
	k, ok := omnpkg.KindOf(typ)
	require.True(t, ok, typ)
	return k
}

func wiPlanOne(t *testing.T, h *fakeHost, typ string, el omnpkg.ManifestElement, p omnpkg.PayloadSource, preview bool) (omnpkg.JournalItem, omnpkg.ItemRow) {
	t.Helper()
	kp, err := wiKind(t, typ).Plan(context.Background(), h, []omnpkg.ManifestElement{el}, p, preview)
	require.NoError(t, err)
	require.Len(t, kp.Items, 1)
	require.Len(t, kp.Rows, 1)
	return kp.Items[0], kp.Rows[0]
}

func wiDone(t *testing.T, h *fakeHost, it omnpkg.JournalItem) []string {
	t.Helper()
	done, err := h.Run().Receipts(&it).Completed()
	require.NoError(t, err)
	return done
}

// wiDonePaths returns the file paths of the done entries (any entry that
// names a path ending in the given rel counts; the entry format is the
// kind's own).
func wiDoneMentions(done []string, rel string) bool {
	for _, e := range done {
		if strings.HasSuffix(e, "\t"+rel) || strings.HasSuffix(e, " "+rel) || e == rel {
			return true
		}
	}
	return false
}

// wiUndoLoop keeps the real collector boundary and saves through JSON like the
// journal; the kind remains real and only the Host storage is a test fixture.
func wiUndoLoop(t *testing.T, h *fakeHost, k omnpkg.ItemKind, it omnpkg.JournalItem) *omnpkg.ImportLoop {
	t.Helper()
	return omnpkg.NewImportLoop(h, []omnpkg.ItemKind{k}, nil, []omnpkg.JournalItem{it}, func(items []omnpkg.JournalItem) error {
		raw, err := json.Marshal(items)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(h.Home(), "authorM-undo-items.json"), raw, 0o600)
	})
}

// D6-10, B6W-12: a new workspace's work files are planned as add in phase 10
// with the owner's minted target, an Identity for temp names and a safe
// receipt-log name; the row counts the files.
func TestB6WorkFilesPlan_NewWorkspace(t *testing.T) {
	h := wiHost(t, "wsN")
	el, p := wiFilesElement(map[string]string{"notes/a.md": "A", "b.txt": "BB"})
	it, row := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, true)
	assert.Equal(t, "work_files:src1/work", it.Ref)
	assert.Equal(t, omnpkg.ElementTypeWorkFiles, it.Kind)
	assert.Equal(t, omnpkg.ItemActionAdd, it.Action)
	assert.Equal(t, omnpkg.PhaseBeforeAgents, it.Phase)
	assert.Equal(t, "wsN", it.Target)
	assert.Equal(t, "workspace:src1", it.Owner)
	assert.Equal(t, omnpkg.ItemStatePlanned, it.State)
	assert.NotEmpty(t, it.Identity, "temp names carry a minted Identity (D6-10)")
	assert.NotEmpty(t, it.Fingerprint)
	require.NotEmpty(t, it.Receipts)
	ok, reason := omnpkg.SafeFileName(it.Receipts)
	assert.True(t, ok, reason)
	assert.Equal(t, omnpkg.RowActionAdd, row.Action)
	assert.Equal(t, "workspace:src1", row.Owner)
	assert.Equal(t, 2, row.Counts["files"])
	assert.Equal(t, 2, row.FileCount)
	assert.Equal(t, int64(3), row.Bytes)
	assert.Empty(t, h.Checkpoints, "Plan writes nothing")
}

// B6R-01, B6R-S-03: work files into an existing workspace follow the owner as
// merge; the row says how many are added and how many are kept yours and
// names the target.
func TestB6WorkFilesPlan_ExistingWorkspaceCountsKeptYours(t *testing.T) {
	h := wiHost(t, "s1")
	wiExisting(t, h.Home())
	el, p := wiFilesElement(map[string]string{"notes/a.md": "bundle A", "notes/b.md": "bundle B"})
	it, row := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, true)
	assert.Equal(t, omnpkg.ItemActionMerge, it.Action)
	assert.Equal(t, "s1", it.Target)
	assert.Equal(t, omnpkg.RowActionMerge, row.Action)
	assert.Equal(t, "s1", row.TargetID)
	assert.Equal(t, "Studio", row.TargetName)
	require.NoError(t, omnpkg.CheckRowTargetName(row))
	assert.Equal(t, 1, row.Counts["files_added"])
	assert.Equal(t, 1, row.Counts["kept_yours"])
	assert.Contains(t, row.Details, "1 files added, 1 kept yours")
}

// The owner must be planned first (Order); a work_files element whose owner
// has no target is an error, never a guess.
func TestB6WorkFilesPlan_OwnerNotPlannedIsAnError(t *testing.T) {
	h := wiHost(t, "wsN")
	h.RunCtx.Targets = fakeTargets{}
	el, p := wiFilesElement(map[string]string{"a.md": "A"})
	_, err := wiKind(t, omnpkg.ElementTypeWorkFiles).Plan(context.Background(), h, []omnpkg.ManifestElement{el}, p, true)
	require.Error(t, err)
}

// B6R-04, B6R-S-03: Merge creates only missing files (exclusive), never
// replaces the person's a.md; the item is applying before the first file
// and written after the last done chunk; mode 0600; no temp file is left.
func TestB6WorkFilesWrite_MergeAddsOnlyMissing(t *testing.T) {
	h := wiHost(t, "s1")
	wiExisting(t, h.Home())
	el, p := wiFilesElement(map[string]string{"notes/a.md": "bundle A", "notes/b.md": "bundle B", "deep/x/y.md": "Y"})
	it, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, false)
	require.NoError(t, wiKind(t, omnpkg.ElementTypeWorkFiles).Write(context.Background(), h, &it, p))

	got, _ := wiRead(t, h.Home(), "s1", "notes/a.md")
	assert.Equal(t, "mine", got, "an existing file is kept yours")
	got, ok := wiRead(t, h.Home(), "s1", "notes/b.md")
	require.True(t, ok)
	assert.Equal(t, "bundle B", got)
	got, ok = wiRead(t, h.Home(), "s1", "deep/x/y.md")
	require.True(t, ok)
	assert.Equal(t, "Y", got)
	fi, err := os.Stat(filepath.Join(h.Home(), "workspaces", "s1", "work", "notes", "b.md"))
	require.NoError(t, err)
	if os.PathSeparator == '/' {
		assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	}

	require.GreaterOrEqual(t, len(h.Checkpoints), 2)
	assert.Equal(t, omnpkg.ItemStateApplying, h.Checkpoints[0].State, "applying before the first side effect (W2)")
	assert.Equal(t, omnpkg.ItemStateWritten, it.State)
	assert.Equal(t, omnpkg.ItemStateWritten, h.Checkpoints[len(h.Checkpoints)-1].State)

	done := wiDone(t, h, it)
	assert.True(t, wiDoneMentions(done, "notes/b.md"))
	assert.True(t, wiDoneMentions(done, "deep/x/y.md"))
	assert.False(t, wiDoneMentions(done, "notes/a.md"), "a collision is never recorded (W5)")
	planned, err := h.Run().Receipts(&it).Planned()
	require.NoError(t, err)
	assert.NotEmpty(t, planned, "the plan lists the candidates before any addition")

	_ = filepath.WalkDir(filepath.Join(h.Home(), "workspaces", "s1", "work"), func(p string, d fs.DirEntry, err error) error {
		require.NoError(t, err)
		assert.NotContains(t, d.Name(), "omnipus-", "no temp file is left: %s", p)
		return nil
	})
}

// W5: one done chunk after at most 20 additions, also at the end.
func TestB6WorkFilesWrite_DoneChunksOfTwenty(t *testing.T) {
	h := wiHost(t, "wsN")
	wiNew(t, h.Home(), "wsN")
	files := map[string]string{}
	for i := 0; i < 45; i++ {
		files[fmt.Sprintf("f%02d.md", i)] = "x"
	}
	el, p := wiFilesElement(files)
	it, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, false)
	require.NoError(t, wiKind(t, omnpkg.ElementTypeWorkFiles).Write(context.Background(), h, &it, p))
	priv, ok := h.RunCtx.Private.(*fakePrivate)
	require.True(t, ok)
	chunks, err := priv.List(it.Receipts + ".done-")
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(chunks), 3, "45 additions need at least 3 chunks")
	for _, c := range chunks {
		rc, err := priv.Open(c)
		require.NoError(t, err)
		raw, err := io.ReadAll(rc)
		require.NoError(t, err)
		var entries []string
		require.NoError(t, json.Unmarshal(raw, &entries))
		assert.LessOrEqual(t, len(entries), omnpkg.MaxReceiptChunkEntries, c)
		assert.NotEmpty(t, entries, c)
	}
	fileEntries := 0
	for _, e := range wiDone(t, h, it) {
		if strings.HasSuffix(e, ".md") {
			fileEntries++
		}
	}
	assert.Equal(t, 45, fileEntries)
}

// W5: a merge that adds nothing checkpoints unchanged and is complete.
func TestB6WorkFilesWrite_NothingToAddIsUnchanged(t *testing.T) {
	h := wiHost(t, "s1")
	wiExisting(t, h.Home())
	el, p := wiFilesElement(map[string]string{"notes/a.md": "bundle A"})
	it, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, false)
	k := wiKind(t, omnpkg.ElementTypeWorkFiles)
	require.NoError(t, k.Write(context.Background(), h, &it, p))
	assert.Equal(t, omnpkg.ItemStateUnchanged, it.State)
	ok, err := k.Present(context.Background(), h, it)
	require.NoError(t, err)
	assert.True(t, ok)
}

// D6-4, D6-10: a link in the target's work tree is never followed: the file
// below it is kept yours (not written), nothing appears behind the link.
func TestB6WorkFilesWrite_LinkInTargetNeverFollowed(t *testing.T) {
	h := wiHost(t, "s1")
	wiExisting(t, h.Home())
	outside := t.TempDir()
	link := filepath.Join(h.Home(), "workspaces", "s1", "work", "linked")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	el, p := wiFilesElement(map[string]string{"linked/x.md": "X", "ok.md": "OK"})
	it, row := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, false)
	assert.Equal(t, 1, row.Counts["kept_yours"])
	require.NoError(t, wiKind(t, omnpkg.ElementTypeWorkFiles).Write(context.Background(), h, &it, p))
	_, err := os.Stat(filepath.Join(outside, "x.md"))
	assert.True(t, errors.Is(err, fs.ErrNotExist), "nothing is written behind a link")
	got, ok := wiRead(t, h.Home(), "s1", "ok.md")
	assert.True(t, ok)
	assert.Equal(t, "OK", got)
	assert.False(t, wiDoneMentions(wiDone(t, h, it), "linked/x.md"))
}

// I9: a payload that fails while a file is read leaves no file at its final
// name and no temp file; the step fails; the files done before stay recorded.
func TestB6WorkFilesWrite_PayloadFailureLeavesNoPartialFile(t *testing.T) {
	h := wiHost(t, "wsN")
	wiNew(t, h.Home(), "wsN")
	el, p := wiFilesElement(map[string]string{"a.md": "A", "b.md": "BBBB"})
	it, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, false)
	bad := failingPayload{b6Payload: p, fail: wiPkg("b.md")}
	err := wiKind(t, omnpkg.ElementTypeWorkFiles).Write(context.Background(), h, &it, bad)
	require.Error(t, err)
	_, ok := wiRead(t, h.Home(), "wsN", "b.md")
	assert.False(t, ok)
	got, ok := wiRead(t, h.Home(), "wsN", "a.md")
	assert.True(t, ok)
	assert.Equal(t, "A", got)
	assert.True(t, wiDoneMentions(wiDone(t, h, it), "a.md"), "additions that succeeded are recorded before the error returns")
	entries, err := os.ReadDir(filepath.Join(h.Home(), "workspaces", "wsN", "work"))
	require.NoError(t, err)
	for _, e := range entries {
		assert.NotContains(t, e.Name(), "omnipus-", "temp file left")
	}
	assert.NotEqual(t, omnpkg.ItemStateWritten, it.State)
}

// failingPayload fails the read of one path after its first byte (an
// integrity error at end of file, as DiskPayloadSource reports it).
type failingPayload struct {
	b6Payload
	fail string
}

func (p failingPayload) Open(path string) (io.ReadCloser, error) {
	if path != p.fail {
		return p.b6Payload.Open(path)
	}
	raw := p.b6Payload[path]
	return io.NopCloser(io.MultiReader(strings.NewReader(string(raw[:1])), errReader{})), nil
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("payload_changed") }

// A workspace deleted between plan and write: target_changed, nothing
// written; also when only its record is gone and the folder was left.
func TestB6WorkFilesWrite_ExistingTargetGoneIsTargetChanged(t *testing.T) {
	for _, folderLeft := range []bool{false, true} {
		t.Run(fmt.Sprintf("folder left %v", folderLeft), func(t *testing.T) {
			h := wiHost(t, "s1")
			wiExisting(t, h.Home())
			el, p := wiFilesElement(map[string]string{"new.md": "N"})
			it, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, false)
			if !folderLeft {
				require.NoError(t, os.RemoveAll(filepath.Join(h.Home(), "workspaces", "s1")))
			}
			require.NoError(t, os.Remove(filepath.Join(h.Home(), "workspaces", "s1.json")))
			err := wiKind(t, omnpkg.ElementTypeWorkFiles).Write(context.Background(), h, &it, p)
			var pe *omnpkg.PackageError
			require.ErrorAs(t, err, &pe)
			assert.Equal(t, omnpkg.CodeTargetChanged, pe.Code)
			_, ok := wiRead(t, h.Home(), "s1", "new.md")
			assert.False(t, ok, "nothing written")
			if !folderLeft {
				_, statErr := os.Stat(filepath.Join(h.Home(), "workspaces", "s1"))
				assert.True(t, errors.Is(statErr, fs.ErrNotExist), "nothing recreated")
			}
		})
	}
}

// B6R-S-08, W5: another writer creates a planned path while the import runs
// (while an earlier file is copied, and while that same file is copied,
// after the import's own existence check). The import never replaces it,
// never records it, and undo never removes it, also when its bytes equal
// the bundle's.
func TestB6WorkFilesWrite_OtherWriterDuringImportKeepsTheirs(t *testing.T) {
	for _, theirs := range []string{"their bytes", "bundle B"} {
		t.Run(theirs, func(t *testing.T) {
			h := wiHost(t, "s1")
			wiExisting(t, h.Home())
			el, p := wiFilesElement(map[string]string{"a.md": "bundle A", "b.md": "bundle B", "c.md": "bundle C"})
			it, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, false)
			racing := racingPayload{b6Payload: p, on: map[string]func(){
				wiPkg("a.md"): func() { wiPut(t, h.Home(), "s1", "b.md", theirs) }, // planned path taken before the import tries it
				wiPkg("c.md"): func() { wiPut(t, h.Home(), "s1", "c.md", theirs) }, // taken between the check and the placement
			}}
			k := wiKind(t, omnpkg.ElementTypeWorkFiles)
			require.NoError(t, k.Write(context.Background(), h, &it, racing))
			for _, rel := range []string{"b.md", "c.md"} {
				got, ok := wiRead(t, h.Home(), "s1", rel)
				require.True(t, ok, rel)
				assert.Equal(t, theirs, got, "%s is never replaced", rel)
				assert.False(t, wiDoneMentions(wiDone(t, h, it), rel), "%s is never recorded", rel)
			}
			loop := wiUndoLoop(t, h, k, it)
			require.Empty(t, loop.Undo(context.Background(), undoAll))
			require.Equal(t, []string{
				"unverified_addition:workspace:src1/work/b.md",
				"unverified_addition:workspace:src1/work/c.md",
			}, loop.UnverifiedAdditions(), "ruling 123: competitor paths use the owner form")
			_, ok := wiRead(t, h.Home(), "s1", "a.md")
			assert.False(t, ok, "the import's own file is removed")
			for _, rel := range []string{"b.md", "c.md"} {
				got, ok := wiRead(t, h.Home(), "s1", rel)
				require.True(t, ok, "%s is never removed", rel)
				assert.Equal(t, theirs, got)
			}
		})
	}
}

// racingPayload runs on[path] when path is opened (another writer acting
// while the import copies that file).
type racingPayload struct {
	b6Payload
	on map[string]func()
}

func (p racingPayload) Open(path string) (io.ReadCloser, error) {
	if f := p.on[path]; f != nil {
		f()
	}
	return p.b6Payload.Open(path)
}

// The payload must be the one planned: a different file set refuses the
// step before any write.
func TestB6WorkFilesWrite_PayloadNotThePlannedOneRefused(t *testing.T) {
	h := wiHost(t, "wsN")
	wiNew(t, h.Home(), "wsN")
	el, p := wiFilesElement(map[string]string{"a.md": "A"})
	it, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, false)
	p[wiPkg("extra.md")] = []byte("E")
	require.Error(t, wiKind(t, omnpkg.ElementTypeWorkFiles).Write(context.Background(), h, &it, p))
	_, ok := wiRead(t, h.Home(), "wsN", "a.md")
	assert.False(t, ok)
}

// B6R-05, B6R-S-08: undo removes only paths with a done entry; another
// writer's file at a planned path (other bytes, and exactly the bundle's
// bytes) is never removed; created empty folders go, a folder holding
// someone else's file stays.
func TestB6WorkFilesUndo_RemovesOnlyDoneEntries(t *testing.T) {
	for _, otherBytes := range []string{"someone else", "bundle B"} {
		t.Run(otherBytes, func(t *testing.T) {
			h := wiHost(t, "s1")
			wiExisting(t, h.Home())
			wiPut(t, h.Home(), "s1", "notes/b.md", otherBytes) // the other writer, before the import tries b.md
			el, p := wiFilesElement(map[string]string{"notes/b.md": "bundle B", "new/c.md": "C", "notes/d.md": "D"})
			it, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, false)
			k := wiKind(t, omnpkg.ElementTypeWorkFiles)
			require.NoError(t, k.Write(context.Background(), h, &it, p))
			wiPut(t, h.Home(), "s1", "notes/later.md", "person's later file")

			loop := wiUndoLoop(t, h, k, it)
			require.Empty(t, loop.Undo(context.Background(), undoAll))
			require.Empty(t, loop.UnverifiedAdditions(),
				"the competitor existed before Plan: no create was attempted, so there is no unproven addition")
			got, ok := wiRead(t, h.Home(), "s1", "notes/b.md")
			require.True(t, ok, "never removed")
			assert.Equal(t, otherBytes, got)
			_, ok = wiRead(t, h.Home(), "s1", "notes/d.md")
			assert.False(t, ok)
			_, ok = wiRead(t, h.Home(), "s1", "new/c.md")
			assert.False(t, ok)
			_, err := os.Stat(filepath.Join(h.Home(), "workspaces", "s1", "work", "new"))
			assert.True(t, errors.Is(err, fs.ErrNotExist), "the folder the import created is removed when empty")
			_, ok = wiRead(t, h.Home(), "s1", "notes/a.md")
			assert.True(t, ok)
			_, ok = wiRead(t, h.Home(), "s1", "notes/later.md")
			assert.True(t, ok)
			last := h.Checkpoints[len(h.Checkpoints)-1]
			assert.Equal(t, omnpkg.ItemStateUndone, last.State)

			// Idempotent (W6).
			restarted := wiUndoLoop(t, h, k, loop.Items()[0])
			require.Empty(t, restarted.Undo(context.Background(), undoAll), "W6: undo remains idempotent through the loop")
			require.Equal(t, loop.UnverifiedAdditions(), restarted.UnverifiedAdditions(), "the kept listing survives")
		})
	}
}

// B6R-S-08 variant, W5: the import created a file and stopped before its
// done chunk: the file is kept (no content test removes it) and reported as
// an unverified addition by name.
func TestB6WorkFilesUndo_UnrecordedBatchKeptAndReported(t *testing.T) {
	h := wiHost(t, "s1")
	wiExisting(t, h.Home())
	el, p := wiFilesElement(map[string]string{"u1.md": "U1", "u2.md": "U2"})
	it, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, false)
	priv, ok := h.RunCtx.Private.(*fakePrivate)
	require.True(t, ok)
	k := wiKind(t, omnpkg.ElementTypeWorkFiles)
	// The plan file is written first; then every done chunk fails (a crash
	// before the chunk reached the disk).
	failChunks := &chunkFailPrivate{fakePrivate: priv, failPrefix: it.Receipts + ".done-"}
	h.RunCtx.Private = failChunks
	require.Error(t, k.Write(context.Background(), h, &it, p))
	h.RunCtx.Private = priv

	loop := wiUndoLoop(t, h, k, it)
	require.Empty(t, loop.Undo(context.Background(), undoAll))
	require.Equal(t, []string{
		"unverified_addition:workspace:src1/work/u1.md",
		"unverified_addition:workspace:src1/work/u2.md",
	}, loop.UnverifiedAdditions(), "ruling 123: exact owner-form entries, no content")
	for _, rel := range []string{"u1.md", "u2.md"} {
		_, ok := wiRead(t, h.Home(), "s1", rel)
		assert.True(t, ok, "%s is kept: no done entry proves it is the import's", rel)
	}
	raw, err := os.ReadFile(filepath.Join(h.Home(), "authorM-undo-items.json"))
	require.NoError(t, err)
	var saved []omnpkg.JournalItem
	require.NoError(t, json.Unmarshal(raw, &saved))
	require.Len(t, saved, 1)
	assert.ElementsMatch(t, []string{"u1.md", "u2.md"}, saved[0].Unverified,
		"reported as unverified additions by name in the collector's persisted field (ruling 123)")
	assert.Equal(t, omnpkg.ItemStateUndone, saved[0].State, "unverified additions do not make the undo incomplete")
}

// chunkFailPrivate fails Create for names with failPrefix.
type chunkFailPrivate struct {
	*fakePrivate
	failPrefix string
}

func (c *chunkFailPrivate) Create(name string) (io.WriteCloser, error) {
	if strings.HasPrefix(name, c.failPrefix) {
		return nil, errors.New("disk full")
	}
	return c.fakePrivate.Create(name)
}

// D6-13: Present is the item state only (written or unchanged after the last
// chunk); applying is not complete; no directory or content test.
func TestB6WorkFilesPresent_ItemStateOnly(t *testing.T) {
	h := wiHost(t, "wsN")
	k := wiKind(t, omnpkg.ElementTypeWorkFiles)
	for state, want := range map[string]bool{
		omnpkg.ItemStateWritten: true, omnpkg.ItemStateUnchanged: true,
		omnpkg.ItemStateApplying: false, omnpkg.ItemStatePlanned: false, omnpkg.ItemStateUndone: false,
	} {
		got, err := k.Present(context.Background(), h, omnpkg.JournalItem{Ref: "work_files:src1/work", Kind: omnpkg.ElementTypeWorkFiles, Target: "wsN", State: state})
		require.NoError(t, err)
		assert.Equal(t, want, got, state)
	}
}

// I30, D6-12: person undo decides a file item by its done paths and hashes;
// an edited file keeps the item and names the path.
func TestB6WorkFilesChanged_DonePathsAndHashes(t *testing.T) {
	h := wiHost(t, "s1")
	wiExisting(t, h.Home())
	el, p := wiFilesElement(map[string]string{"n1.md": "one", "n2.md": "two"})
	it, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, false)
	k := wiKind(t, omnpkg.ElementTypeWorkFiles)
	require.NoError(t, k.Write(context.Background(), h, &it, p))
	cc, ok := k.(omnpkg.ChangeChecker)
	require.True(t, ok, "work_files implements ChangeChecker (I30)")

	changed, reason, parts, err := cc.Changed(context.Background(), h, it)
	require.NoError(t, err)
	assert.False(t, changed, reason)
	assert.Len(t, parts, 2)
	hashes := make([]string, 0, len(parts))
	for _, v := range parts {
		hashes = append(hashes, v)
	}
	assert.ElementsMatch(t, []string{wiSHA([]byte("one")), wiSHA([]byte("two"))}, hashes)

	wiPut(t, h.Home(), "s1", "n2.md", "edited")
	changed, reason, _, err = cc.Changed(context.Background(), h, it)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Contains(t, reason, "n2.md")
	assert.NotContains(t, reason, "edited", "names only, never content")
}

// U2a, U2f: under person undo the guard compares with the approved parts
// right before the removal; a change after approval returns
// ErrChangedSinceApproval with nothing removed; the unchanged control marks
// every removed part absent first and removes the files.
func TestB6WorkFilesUndo_PersonGuard(t *testing.T) {
	setup := func(t *testing.T) (*fakeHost, omnpkg.ItemKind, omnpkg.JournalItem, *[]map[string]string) {
		h := wiHost(t, "s1")
		wiExisting(t, h.Home())
		el, p := wiFilesElement(map[string]string{"n1.md": "one", "n2.md": "two"})
		it, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, false)
		k := wiKind(t, omnpkg.ElementTypeWorkFiles)
		require.NoError(t, k.Write(context.Background(), h, &it, p))
		cc, ok := k.(omnpkg.ChangeChecker)
		require.True(t, ok)
		_, _, parts, err := cc.Changed(context.Background(), h, it)
		require.NoError(t, err)
		it.Approved = parts
		var marks []map[string]string
		h.RunCtx.UndoPolicy = omnpkg.UndoPerson
		h.RunCtx.Guard = &omnpkg.UndoGuard{Approved: parts, Marks: omnpkg.UndoMarks{}, Mark: func(ends map[string]string) error {
			marks = append(marks, ends)
			return nil
		}}
		return h, k, it, &marks
	}

	t.Run("changed after approval", func(t *testing.T) {
		h, k, it, marks := setup(t)
		wiPut(t, h.Home(), "s1", "n1.md", "edited later")
		err := k.Undo(context.Background(), h, it)
		require.ErrorIs(t, err, omnpkg.ErrChangedSinceApproval)
		_, ok := wiRead(t, h.Home(), "s1", "n2.md")
		assert.True(t, ok, "nothing removed")
		assert.Empty(t, *marks)
	})
	t.Run("unchanged control", func(t *testing.T) {
		h, k, it, marks := setup(t)
		require.NoError(t, k.Undo(context.Background(), h, it))
		for _, rel := range []string{"n1.md", "n2.md"} {
			_, ok := wiRead(t, h.Home(), "s1", rel)
			assert.False(t, ok, rel)
		}
		require.Len(t, *marks, 1)
		assert.Len(t, (*marks)[0], 2)
		for _, end := range (*marks)[0] {
			assert.Equal(t, omnpkg.UndoEndAbsent, end)
		}
	})
}

// A new workspace whose folder the workspace item already removed: the file
// item's undo has nothing left and runs no guard.
func TestB6WorkFilesUndo_FolderAlreadyGone(t *testing.T) {
	h := wiHost(t, "wsN")
	wiNew(t, h.Home(), "wsN")
	el, p := wiFilesElement(map[string]string{"a.md": "A"})
	it, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, false)
	k := wiKind(t, omnpkg.ElementTypeWorkFiles)
	require.NoError(t, k.Write(context.Background(), h, &it, p))
	require.NoError(t, os.RemoveAll(filepath.Join(h.Home(), "workspaces", "wsN")))
	h.RunCtx.Guard = &omnpkg.UndoGuard{Approved: omnpkg.UndoParts{"x": "y"}, Mark: func(map[string]string) error {
		t.Fatal("no destructive call, no guard")
		return nil
	}}
	require.NoError(t, k.Undo(context.Background(), h, it))
	assert.Equal(t, omnpkg.ItemStateUndone, h.Checkpoints[len(h.Checkpoints)-1].State)
}

// A work file the manifest marks executable is written 0700 and stays
// executable for its owner after the import; every other work file is
// written 0600 (CA ruling 52 on D6-10). The executable paths come from
// omnpkg.ElementExecutables (CA ruling 51 G2) and are stored by the plan:
// the item goes through a JSON round trip, the way the journal keeps it
// between preview and apply, so an in-memory-only copy does not pass.
func TestB6WorkFilesWrite_ExecutableStaysExecutable(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("file mode bits are POSIX")
	}
	h := wiHost(t, "wsN")
	wiNew(t, h.Home(), "wsN")
	el, p := wiFilesElement(map[string]string{"bin/run.sh": "#!/bin/sh\necho hi\n", "notes/plain.md": "P"})
	el.Executable = []string{wiPkg("bin/run.sh")}
	require.True(t, omnpkg.ElementExecutables(el)[wiPkg("bin/run.sh")], "helper of ruling 51 G2")

	planned, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, el, p, false)
	raw, err := json.Marshal(planned)
	require.NoError(t, err)
	var it omnpkg.JournalItem
	require.NoError(t, json.Unmarshal(raw, &it))
	require.NoError(t, wiKind(t, omnpkg.ElementTypeWorkFiles).Write(context.Background(), h, &it, p))

	work := filepath.Join(h.Home(), "workspaces", "wsN", "work")
	fi, err := os.Stat(filepath.Join(work, "bin", "run.sh"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), fi.Mode().Perm(), "the exported script is still executable by its owner")
	fi, err = os.Stat(filepath.Join(work, "notes", "plain.md"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm(), "a file not listed as executable is not")
}

// A hand-made bundle cannot plant a .git folder (a hook would run on the
// next git command) or the installed runtimes folder: Check refuses the
// element; ordinary paths pass (B6W-08 with D6-1's "never").
func TestB6WorkFilesCheck_RefusesHistoryAndRuntimes(t *testing.T) {
	k := wiKind(t, omnpkg.ElementTypeWorkFiles)
	ws := omnpkg.ManifestElement{Type: omnpkg.ElementTypeWorkspace, Schema: 1, SourceID: wiSrc, Ref: "workspace:" + wiSrc}
	for rel, refused := range map[string]bool{
		".git/hooks/pre-commit": true, "sub/.git/config": true, ".omnipus/env/python/bin/x": true,
		"notes/a.md": false, "notes/.gitignore": false, "x/.omnipus/y": false,
	} {
		el, _ := wiFilesElement(map[string]string{rel: "x"})
		m := &omnpkg.Manifest{Elements: []omnpkg.ManifestElement{ws, el}}
		err := k.Check(el, m, nil)
		if refused {
			var pe *omnpkg.PackageError
			require.ErrorAs(t, err, &pe, rel)
			assert.Equal(t, omnpkg.CodeInvalidElement, pe.Code, rel)
		} else {
			assert.NoError(t, err, rel)
		}
	}
}

// ---- knowledge ----

// wiKBElement is the knowledge element of src1/<folder> with its kb.json and,
// when notes is non-nil, its notes (rel to the folder).
func wiKBElement(folder string, markers []string, notes map[string]string) (omnpkg.ManifestElement, b6Payload) {
	el := omnpkg.ManifestElement{
		Type: omnpkg.ElementTypeKnowledge, Schema: 1, SourceID: wiSrc + "/" + folder, Name: folder,
		Ref: "knowledge:" + wiSrc + "/" + folder, Owner: "workspace:" + wiSrc,
	}
	desc := "omnipus/workspaces/" + wiSrc + "/kb/1.json"
	quoted := make([]string, len(markers))
	for i, m := range markers {
		quoted[i] = `"` + m + `"`
	}
	p := b6Payload{desc: []byte(`{"folder":"` + folder + `","markers":[` + strings.Join(quoted, ",") + `]}`)}
	el.Files = append(el.Files, desc)
	rels := make([]string, 0, len(notes))
	for rel := range notes {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		pp := wiPkg(folder + "/" + rel)
		el.Files = append(el.Files, pp)
		p[pp] = []byte(notes[rel])
	}
	return el, p
}

// B6-S-13, D6-3, B6W-12: knowledge creates its folder and each listed marker
// folder (an empty marker arrives) and its notes when they travel with it.
func TestB6KnowledgeWrite_FolderMarkersAndNotes(t *testing.T) {
	h := wiHost(t, "wsN")
	wiNew(t, h.Home(), "wsN")
	el, p := wiKBElement("kb", []string{".obsidian"}, map[string]string{"n1.md": "note 1", "sub/n2.md": "note 2"})
	it, row := wiPlanOne(t, h, omnpkg.ElementTypeKnowledge, el, p, false)
	assert.Equal(t, omnpkg.ItemActionAdd, it.Action)
	assert.Equal(t, omnpkg.PhaseBeforeAgents, it.Phase)
	assert.Equal(t, 2, row.Counts["notes"])
	k := wiKind(t, omnpkg.ElementTypeKnowledge)
	require.NoError(t, k.Write(context.Background(), h, &it, p))
	fi, err := os.Stat(filepath.Join(h.Home(), "workspaces", "wsN", "work", "kb", ".obsidian"))
	require.NoError(t, err)
	assert.True(t, fi.IsDir())
	got, ok := wiRead(t, h.Home(), "wsN", "kb/sub/n2.md")
	assert.True(t, ok)
	assert.Equal(t, "note 2", got)
	assert.Equal(t, omnpkg.ItemStateWritten, it.State)
}

// B6-S-13: when Work files carries the notes, the knowledge item writes only
// the folder and markers (each path is written by one element, D6-3).
func TestB6KnowledgeWrite_NotesCarriedByWorkFilesAreNotWrittenTwice(t *testing.T) {
	h := wiHost(t, "wsN")
	wiNew(t, h.Home(), "wsN")
	kbEl, kbP := wiKBElement("kb", []string{".omnipus-vault"}, nil)
	wfEl, wfP := wiFilesElement(map[string]string{"kb/n1.md": "note 1"})
	payload := b6Payload{}
	for k, v := range kbP {
		payload[k] = v
	}
	for k, v := range wfP {
		payload[k] = v
	}
	wfIt, _ := wiPlanOne(t, h, omnpkg.ElementTypeWorkFiles, wfEl, payload, false)
	kbIt, row := wiPlanOne(t, h, omnpkg.ElementTypeKnowledge, kbEl, payload, false)
	assert.Equal(t, 0, row.Counts["notes"])
	require.NoError(t, wiKind(t, omnpkg.ElementTypeWorkFiles).Write(context.Background(), h, &wfIt, payload))
	require.NoError(t, wiKind(t, omnpkg.ElementTypeKnowledge).Write(context.Background(), h, &kbIt, payload))
	assert.False(t, wiDoneMentions(wiDone(t, h, kbIt), "kb/n1.md"), "the note is work_files' addition, not knowledge's")
	_, err := os.Stat(filepath.Join(h.Home(), "workspaces", "wsN", "work", "kb", ".omnipus-vault"))
	require.NoError(t, err)
}

// B6R-05, knowledge row of the table: marker folders created by the import
// are removed by undo only when empty; an existing folder is never removed.
func TestB6KnowledgeUndo_MarkersOnlyWhenEmpty(t *testing.T) {
	h := wiHost(t, "s1")
	wiExisting(t, h.Home())
	el, p := wiKBElement("notes", []string{".obsidian", ".omnipus-vault"}, nil)
	it, row := wiPlanOne(t, h, omnpkg.ElementTypeKnowledge, el, p, false)
	assert.Equal(t, omnpkg.ItemActionMerge, it.Action)
	assert.Equal(t, "Studio", row.TargetName)
	k := wiKind(t, omnpkg.ElementTypeKnowledge)
	require.NoError(t, k.Write(context.Background(), h, &it, p))
	wiPut(t, h.Home(), "s1", "notes/.obsidian/app.json", "person's settings")
	require.NoError(t, k.Undo(context.Background(), h, it))
	_, err := os.Stat(filepath.Join(h.Home(), "workspaces", "s1", "work", "notes", ".omnipus-vault"))
	assert.True(t, errors.Is(err, fs.ErrNotExist), "empty marker the import made is removed")
	_, ok := wiRead(t, h.Home(), "s1", "notes/.obsidian/app.json")
	assert.True(t, ok, "a marker folder holding someone else's file stays")
	_, ok = wiRead(t, h.Home(), "s1", "notes/a.md")
	assert.True(t, ok, "the existing folder and its file stay")
}

// D6-4, D6-10: a knowledge folder that is a link in the target is never
// followed: no marker folder appears behind it, and the import goes on.
func TestB6KnowledgeWrite_LinkedFolderNeverFollowed(t *testing.T) {
	h := wiHost(t, "s1")
	wiExisting(t, h.Home())
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(h.Home(), "workspaces", "s1", "work", "kb")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	el, p := wiKBElement("kb", []string{".obsidian"}, nil)
	it, _ := wiPlanOne(t, h, omnpkg.ElementTypeKnowledge, el, p, false)
	require.NoError(t, wiKind(t, omnpkg.ElementTypeKnowledge).Write(context.Background(), h, &it, p))
	_, err := os.Stat(filepath.Join(outside, ".obsidian"))
	assert.True(t, errors.Is(err, fs.ErrNotExist), "nothing is created behind a link")
	assert.Empty(t, wiDone(t, h, it))
	assert.Equal(t, omnpkg.ItemStateUnchanged, it.State)
}

// The work-folder root as a knowledge base (id "<ws>/.", CA ruling 23 (4)):
// markers land directly in work/, "." is never a path step.
func TestB6KnowledgeWrite_RootBase(t *testing.T) {
	h := wiHost(t, "wsN")
	wiNew(t, h.Home(), "wsN")
	el, p := wiKBElement(".", []string{".obsidian"}, nil)
	it, _ := wiPlanOne(t, h, omnpkg.ElementTypeKnowledge, el, p, false)
	require.NoError(t, wiKind(t, omnpkg.ElementTypeKnowledge).Write(context.Background(), h, &it, p))
	_, err := os.Stat(filepath.Join(h.Home(), "workspaces", "wsN", "work", ".obsidian"))
	require.NoError(t, err)
}
