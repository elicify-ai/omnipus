package omnpkg_test

// Ruling-118 additions to B6T-17. Independent oracles, not observed output:
// O-118a / O-118b: /workspace/omnipus-coordination/decisions/
// 2026-12-03-ca-1094-b3-b5-rulings.md, ruling 118(a)/(b), 5ed63e53.
// O-118-key: its addendum 2c0ad823 and the revised lead brief: invalid_element,
// reason overwrite_path_too_long, ref item ref, detail present, no path text.
// O-LIMIT: contracts/components/schemas/PackageItemRow.yaml, overwrites
// maxLength 512, relative to the item's folder. Fixtures below are ASCII.
// Existing fixtures and overwrite helpers are reused, never modified.
// GREEN and mutation probes are deferred to a different CHECK instance.

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// Keep each component short: the boundary is the full relative disclosure
// path, not an overlong single filename. 200 + 1 + 200 + 1 + (n-402) = n.
func oplPath(t *testing.T, n int, last string) string {
	t.Helper()
	p := strings.Repeat("z", 200) + "/" + strings.Repeat("b", 200) + "/" + strings.Repeat(last, n-402)
	require.Len(t, p, n, "instrument: exact ASCII boundary")
	for _, part := range strings.Split(p, "/") {
		require.LessOrEqual(t, len(part), 200, "instrument: ordinary filename components")
	}
	return p
}

type oplSnapshot struct {
	files   map[string]string
	entries map[string]fs.FileInfo
}

func oplTake(t *testing.T, dir string) oplSnapshot {
	t.Helper()
	s := oplSnapshot{files: oeTree(t, dir), entries: map[string]fs.FileInfo{}}
	require.NoError(t, filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err == nil {
			s.entries[filepath.ToSlash(rel)] = fi
		}
		return err
	}))
	return s
}

func oplUnchanged(t *testing.T, dir string, before oplSnapshot) {
	t.Helper()
	after := oplTake(t, dir)
	assert.Equal(t, before.files, after.files, "O-118b: no file bytes or files added/removed on refusal")
	assert.Len(t, after.entries, len(before.entries), "O-118b: no new or removed filesystem entries")
	for rel, old := range before.entries {
		if got, ok := after.entries[rel]; assert.True(t, ok, "O-118b: retained entry %s", rel) {
			assert.True(t, os.SameFile(old, got), "O-118b: no replacement of %s", rel)
			assert.Equal(t, old.Mode(), got.Mode(), "O-118b: unchanged mode of %s", rel)
			assert.Equal(t, old.ModTime(), got.ModTime(), "O-118b: no write to %s", rel)
		}
	}
}

// Observe the private-filesystem edge, not any branch inside the kind. The
// real DirStore still performs every Create/Close and persistence operation.
type oplPrivateProbe struct {
	dir     string
	store   *omnpkg.DirStore
	creates []string
}

func oplPrivate(t *testing.T, c oeCase) *oplPrivateProbe {
	t.Helper()
	p := &oplPrivateProbe{dir: t.TempDir()}
	p.store, _ = oeDirStore(t, p.dir)
	c.h.RunCtx.Private = &oeStore{PrivateStore: p.store, onCreate: func(name string) error {
		p.creates = append(p.creates, name)
		return nil
	}}
	names, err := p.store.List("")
	require.NoError(t, err)
	require.Empty(t, names, "instrument: private folder starts empty")
	return p
}

func (p *oplPrivateProbe) untouched(t *testing.T, allowedPlan ...omnpkg.JournalItem) {
	t.Helper()
	names, err := p.store.List("")
	require.NoError(t, err)
	require.LessOrEqual(t, len(allowedPlan), 1, "instrument: permit at most this item's own plan")
	if len(allowedPlan) == 1 {
		// CA173 addendum 7 O1: only the successful 512 caller permits its
		// W1 plan. Its sole payload path collides; knowledge's folders also
		// pre-exist, so there are exactly zero addition candidates.
		it := allowedPlan[0]
		require.NotEmpty(t, it.Identity, "W1: plan belongs to a minted item")
		require.NotEmpty(t, it.Receipts, "W1: item names its own receipt log")
		require.Contains(t, it.Receipts, it.Identity, "CA173.6: receipt name isolates this Identity")
		name := it.Receipts + ".plan"
		assert.Equal(t, []string{name}, p.creates, "O-118b/CA173 O1: only the own plan Create, never a saved copy or another file")
		assert.Equal(t, []string{name}, names, "O-118b/CA173 O1: exactly the own plan filename")
		assert.Equal(t, map[string]string{name: "[]"}, oeTree(t, p.dir), "O-118b/CA173 O1: only the empty candidate list, no saved-copy or other bytes")
		return
	}
	assert.Empty(t, p.creates, "O-118b: refusal precedes every private Create, including saved copies")
	assert.Empty(t, names, "O-118b: no private saved copy or other file")
	assert.Empty(t, oeTree(t, p.dir), "O-118b: private folder has no file bytes")
}

func oplRefusal(t *testing.T, err error, ref, rel string) {
	t.Helper()
	require.Error(t, err, "O-118b: a 513-character Replace collision must be refused")
	var pe *omnpkg.PackageError
	require.ErrorAs(t, err, &pe, "O-118-key: real coded PackageError")
	assert.Equal(t, omnpkg.CodeInvalidElement, pe.Code, "O-118-key: exact code")
	assert.Equal(t, "overwrite_path_too_long", pe.Detail["reason"], "O-118-key: exact reason")
	assert.Equal(t, ref, pe.Detail["ref"], "O-118-key: item ref, not the path or owner ref")
	assert.Contains(t, pe.Detail, "detail", "O-118-key: existing invalidElement detail member")
	assert.Len(t, pe.Detail, 3, "O-118-key: reason/ref/detail shape; detail wording is unspecified")
	// Marshal every actual error value, not the untagged production struct
	// or an imitation HTTP body. The gateway mapper is outside this boundary.
	raw, marshalErr := json.Marshal([]any{pe.Code, pe.Field, pe.Detail})
	require.NoError(t, marshalErr)
	assert.NotContains(t, string(raw), rel, "O-118-key: no path in serialized error data")
	assert.NotContains(t, err.Error(), rel, "O-118-key: no path in rendered error or wrapper")
}

func oplInvalidCase(t *testing.T, kind string) (oeCase, string) {
	t.Helper()
	rel := oplPath(t, 513, "c") // O-LIMIT maximum + 1, O-118b's ASCII row.
	c := oeNew(t, kind, "replace", map[string]string{
		rel: "old long file", "01-existing.md": "old short file", "unrelated.md": "keep unrelated",
	}, map[string]string{
		rel: "new long file", "00-addition.md": "must not be added", "01-existing.md": "must not replace",
	})
	require.Equal(t, "old long file", oeRead(t, c.path(rel)), "instrument: actual regular-file collision")
	return c, rel
}

// Oracle: O-118b and O-LIMIT. Both registered kinds, exactly 512, allowed.
func TestB6OverwritePathLimit512AllowedAndListed(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		rel := oplPath(t, 512, "c")
		c := oeNew(t, kind, "replace", map[string]string{rel: "old at 512"}, map[string]string{rel: "new at 512"})
		private := oplPrivate(t, c)
		before := oplTake(t, c.h.Home())
		_, preview := c.plan(t, true)
		it, applying := c.plan(t, false)
		oplUnchanged(t, c.h.Home(), before)
		private.untouched(t, it)
		planned, err := c.h.Run().Receipts(&it).Planned()
		require.NoError(t, err)
		require.Equal(t, []string{}, planned, "CA173 O1: the only incoming path already exists, so Plan has no addition candidate")
		require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload), "O-118b: 512 is allowed")
		assert.Equal(t, "new at 512", oeRead(t, c.path(rel)), "O-118b: normal overwrite at the inclusive boundary")
		oeWantDisclosure(t, preview, []string{rel})
		oeWantDisclosure(t, applying, []string{rel})
	})
}

// Oracle: O-118b and O-118-key. Both kinds refuse during review, not only
// after a person accepted a warning which cannot disclose the path.
func TestB6OverwritePathLimit513PreviewRefusesWithoutWrites(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		c, rel := oplInvalidCase(t, kind)
		private := oplPrivate(t, c)
		before := oplTake(t, c.h.Home())
		_, err := c.kind.Plan(context.Background(), c.h, []omnpkg.ManifestElement{c.el}, c.payload, true)
		// Check side effects before the fatal error-shape assertion.
		oplUnchanged(t, c.h.Home(), before)
		private.untouched(t)
		oplRefusal(t, err, c.el.Ref, rel)
	})
}

// Oracle: O-118b and O-118-key. Apply planning is not exempt from the limit.
func TestB6OverwritePathLimit513ApplyPlanRefusesWithoutWrites(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		c, rel := oplInvalidCase(t, kind)
		private := oplPrivate(t, c)
		before := oplTake(t, c.h.Home())
		_, err := c.kind.Plan(context.Background(), c.h, []omnpkg.ManifestElement{c.el}, c.payload, false)
		oplUnchanged(t, c.h.Home(), before)
		private.untouched(t)
		oplRefusal(t, err, c.el.Ref, rel)
	})
}

// Oracle: O-118b's "again at apply", O-118-key. A valid review of a long
// noncollision must not authorize overwriting a file which arrives later.
func TestB6OverwritePathLimit513WriteRechecksBeforeAnyWrite(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		rel := oplPath(t, 513, "c")
		c := oeNew(t, kind, "replace", map[string]string{"01-existing.md": "old short file"}, map[string]string{
			rel: "incoming long file", "00-addition.md": "must not be added", "01-existing.md": "must not replace",
		})
		private := oplPrivate(t, c)
		it, _ := c.plan(t, true) // O-118b: noncolliding long paths are valid.
		wiPut(t, c.h.Home(), "s1", c.folder+rel, "arrived after preview")
		require.Equal(t, "arrived after preview", oeRead(t, c.path(rel)), "instrument: late collision exists")
		before := oplTake(t, c.h.Home())
		err := c.kind.Write(context.Background(), c.h, &it, c.payload)
		oplUnchanged(t, c.h.Home(), before)
		private.untouched(t)
		oplRefusal(t, err, c.el.Ref, rel)
	})
}

// Oracle: O-118b. A long path with nothing to overwrite is still added.
func TestB6OverwritePathLimit513NoncollidingReplaceAdds(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		rel := oplPath(t, 513, "c")
		c := oeNew(t, kind, "replace", map[string]string{"unrelated.md": "keep unrelated"}, map[string]string{rel: "new long addition"})
		oplPrivate(t, c)
		_, preview := c.plan(t, true)
		it, applying := c.plan(t, false)
		require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload), "O-118b: no blanket length rejection")
		assert.Equal(t, "new long addition", oeRead(t, c.path(rel)), "O-118b: exact added bytes")
		assert.Equal(t, "keep unrelated", oeRead(t, c.path("unrelated.md")), "O-118b: unrelated file retained")
		assert.Empty(t, it.Before, "O-118b: an addition has no overwritten old bytes to save")
		oeWantDisclosure(t, preview, nil)
		oeWantDisclosure(t, applying, nil)
	})
}

// Oracle: O-118b. Merge keeps long collisions but still adds missing long
// paths. The two paths are distinct, equal-length ASCII fixtures.
func TestB6OverwritePathLimit513MergeRemainsAddOnly(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		collision, addition := oplPath(t, 513, "c"), oplPath(t, 513, "d")
		c := oeNew(t, kind, "merge", map[string]string{collision: "mine at 513"}, map[string]string{
			collision: "must not overwrite under Merge", addition: "added under Merge",
		})
		oplPrivate(t, c)
		_, preview := c.plan(t, true)
		it, applying := c.plan(t, false)
		require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload), "O-118b: Merge unaffected")
		assert.Equal(t, "mine at 513", oeRead(t, c.path(collision)), "O-118b: Merge retains collision")
		assert.Equal(t, "added under Merge", oeRead(t, c.path(addition)), "O-118b: Merge adds long missing path")
		assert.Empty(t, it.Before, "O-118b: add-only Merge saves no overwritten file")
		oeWantDisclosure(t, preview, nil)
		oeWantDisclosure(t, applying, nil)
	})
}

// Oracle: O-118a. A note named kb.json is not the package descriptor: it is
// replaced, saved, restored by automatic Undo, and disclosed as that note.
func TestB6OverwritePathLimitKnowledgeKBJSONNoteIsOrdinaryNote(t *testing.T) {
	c := oeNew(t, omnpkg.ElementTypeKnowledge, "replace", map[string]string{"kb.json": "old note, not descriptor"}, map[string]string{"kb.json": "new note, not descriptor"})
	descriptor := "omnipus/workspaces/" + wiSrc + "/kb/1.json"
	require.ElementsMatch(t, []string{descriptor, wiPkg("kb/kb.json")}, c.el.Files, "instrument: descriptor and note are distinct payload files")
	oplPrivate(t, c)
	_, preview := c.plan(t, true)
	it, _ := c.plan(t, false)
	require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload))
	require.Equal(t, "new note, not descriptor", oeRead(t, c.path("kb.json")), "O-118a: the named note really is overwritten")
	require.NotEmpty(t, it.Before, "O-118a: overwritten note has a saved old copy")
	require.NoError(t, c.kind.Undo(context.Background(), c.h, it), "O-118a: automatic note restore")
	assert.Equal(t, "old note, not descriptor", oeRead(t, c.path("kb.json")), "O-118a: restored note bytes, not descriptor JSON")
	oeWantDisclosure(t, preview, []string{"kb.json"}) // Exact singleton excludes the descriptor.
}

// Oracle: O-118a/O-121/O-LEAD-NARROW. Descriptor-only control: no target
// overwrite or saved copy; separate typed result evidence is allowed.
func TestB6OverwritePathLimitKnowledgeDescriptorNeverSavedOrListed(t *testing.T) {
	c := oeNew(t, omnpkg.ElementTypeKnowledge, "replace", nil, nil)
	descriptor := "omnipus/workspaces/" + wiSrc + "/kb/1.json"
	require.Equal(t, []string{descriptor}, c.el.Files, "instrument: descriptor only, no notes")
	private := oplPrivate(t, c)
	before := oplTake(t, c.h.Home())
	it, row := c.plan(t, false)
	require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload))
	oplUnchanged(t, c.h.Home(), before)
	assert.Empty(t, it.Before, "O-118a: descriptor has no saved before-image")
	names, err := private.store.List("")
	require.NoError(t, err)
	require.NotEmpty(t, c.payload[descriptor], "instrument: actual descriptor bytes distinguish a private copy")
	for _, name := range append(append([]string(nil), private.creates...), names...) {
		// O-121: a private file may be typed result evidence, not just a
		// receipt or saved copy. No record filename or codec is prescribed.
		assert.NotContains(t, oeRead(t, filepath.Join(private.dir, name)), string(c.payload[descriptor]), "O-118a: private file %q must not contain a saved descriptor copy", name)
	}
	assert.Empty(t, wiDone(t, c.h, it), "O-118a/O-121: descriptor-only item owns no done paths, including title/count metadata")
	oeWantDisclosure(t, row, nil)
}
