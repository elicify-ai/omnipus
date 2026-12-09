package omnpkg_test

// B6T-17 / Q3 B part 1. Independent oracles (never observed output):
// O-PLAN: /workspace/logs/1094/be4/q3b-part1-plan.md, producer-side bullets.
// O-66, O-52, O-107: /workspace/omnipus-coordination/decisions/
// 2026-12-03-ca-1094-b3-b5-rulings.md, the respective numbered rulings.
// O-CONTRACT: contracts/components/schemas/PackageItemRow.yaml, overwrites
// and overwrite_count. O-FOUNDER: the Q3 B "but warn" and Q2 A answers in
// /workspace/omnipus-coordination/decisions/2026-12-04-founder-2091-import-q1-q2-q3.md.
// O-RECEIPTS: /workspace/logs/1094/spec-b6-workspace.md, R2-02 as superseded
// by R3-02/R3-06 (private before-image, immutable plan, done-only proof).
//
// Missing interfaces fail loudly instead of preventing this file compiling.
// Person-undo footprint/marks and UI rendering are not part 1. GREEN and
// production mutation probes belong to the separate CHECK instance.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

type oeCase struct {
	h       *fakeHost
	kind    omnpkg.ItemKind
	el      omnpkg.ManifestElement
	payload b6Payload
	folder  string
}

func oeKinds(t *testing.T, run func(*testing.T, string)) {
	t.Helper()
	for _, kind := range []string{omnpkg.ElementTypeWorkFiles, omnpkg.ElementTypeKnowledge} {
		t.Run(kind, func(t *testing.T) { run(t, kind) })
	}
}

// Only the Host/payload edges are faked; the registered kind and target
// filesystem are real. Knowledge paths below are relative to its kb folder,
// not to work/ (O-66: relative to the item's folder).
func oeNew(t *testing.T, kind, mode string, old, incoming map[string]string) oeCase {
	t.Helper()
	h := wiHost(t, "s1")
	h.RunCtx.Mode = mode
	h.RunCtx.Decisions = map[string]omnpkg.Decision{
		"workspace:" + wiSrc: {Action: mode, TargetID: "s1"},
	}
	require.NoError(t, workspace.SaveRecord(h.Home(), workspace.Workspace{ID: "s1", Name: "Studio", Status: "active"}))
	c := oeCase{h: h, kind: wiKind(t, kind)}
	if kind == omnpkg.ElementTypeKnowledge {
		c.folder = "kb/"
		c.el, c.payload = wiKBElement("kb", []string{".obsidian"}, incoming)
		// Preexisting folders isolate file overwrites from directory additions.
		require.NoError(t, os.MkdirAll(filepath.Join(h.Home(), "workspaces", "s1", "work", "kb", ".obsidian"), 0o700))
	} else {
		c.el, c.payload = wiFilesElement(incoming)
		require.NoError(t, os.MkdirAll(filepath.Join(h.Home(), "workspaces", "s1", "work"), 0o700))
	}
	for rel, body := range old {
		wiPut(t, h.Home(), "s1", c.folder+rel, body)
	}
	return c
}

func (c oeCase) path(rel string) string {
	return filepath.Join(c.h.Home(), "workspaces", "s1", "work", filepath.FromSlash(c.folder+rel))
}

func (c oeCase) plan(t *testing.T, preview bool) (omnpkg.JournalItem, omnpkg.ItemRow) {
	t.Helper()
	kp, err := c.kind.Plan(context.Background(), c.h, []omnpkg.ManifestElement{c.el}, c.payload, preview)
	require.NoError(t, err, "O-PLAN: the real file kind must plan the selected mode")
	require.Len(t, kp.Items, 1)
	require.Len(t, kp.Rows, 1)
	return kp.Items[0], kp.Rows[0]
}

func oeRead(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(name)
	require.NoError(t, err)
	return string(raw)
}

// Reflection is a compilation bridge, NOT a mock or a substitute row. When
// BE1 supplies the fields, assertions below read the actual production row.
func oeDisclosure(t *testing.T, row omnpkg.ItemRow) ([]string, int) {
	t.Helper()
	v := reflect.ValueOf(row)
	paths, count := v.FieldByName("Overwrites"), v.FieldByName("OverwriteCount")
	if !paths.IsValid() || !count.IsValid() {
		t.Fatal("BLOCKED: ItemRow.Overwrites and ItemRow.OverwriteCount not implemented — required by O-66/O-107 and O-CONTRACT")
	}
	require.Equal(t, reflect.TypeOf([]string(nil)), paths.Type(), "O-107: Overwrites []string")
	require.Equal(t, reflect.TypeOf(int(0)), count.Type(), "O-107: OverwriteCount int")
	overwrites, ok := paths.Interface().([]string)
	require.True(t, ok, "O-107: actual Overwrites value is []string")
	return overwrites, int(count.Int())
}

func oeWantDisclosure(t *testing.T, row omnpkg.ItemRow, eligible []string) {
	t.Helper()
	got, total := oeDisclosure(t, row)
	want := append([]string(nil), eligible...)
	sort.Strings(want)
	assert.Equal(t, len(want), total, "O-66: full count, not the capped list length")
	if len(want) == 0 {
		assert.Empty(t, got, "O-PLAN: no overwrite means absent/empty disclosure")
	} else if len(want) <= 50 { // O-CONTRACT maxItems: 50.
		assert.Equal(t, want, got, "O-66: exact sorted eligible paths")
	} else {
		require.Len(t, got, 50, "O-66: disclose 50 paths and count all the rest")
		// The oracle does not choose WHICH 50; do not invent a prefix rule.
		for _, p := range got {
			assert.Contains(t, want, p, "O-66: only eligible overwritten files, never content")
		}
	}
	assert.True(t, sort.StringsAreSorted(got), "O-66: sorted disclosure")
	for i, p := range got {
		assert.GreaterOrEqual(t, len(p), 1, "O-CONTRACT minLength: 1")
		assert.LessOrEqual(t, len(p), 512, "O-CONTRACT maxLength: 512; fixtures are ASCII")
		assert.False(t, filepath.IsAbs(p), "O-66: not a host path")
		assert.NotContains(t, p, "\\", "O-66: slash separators")
		for _, component := range strings.Split(p, "/") {
			assert.NotEqual(t, "..", component, "O-66: no parent traversal")
		}
		if i > 0 {
			assert.NotEqual(t, got[i-1], p, "O-PLAN: each actual file listed once")
		}
	}
}

// Regular-file snapshot only; no links or special files are opened here.
func oeTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	require.NoError(t, filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = oeRead(t, name)
		return nil
	}))
	return out
}

func oeRoundTrip(t *testing.T, it omnpkg.JournalItem) omnpkg.JournalItem {
	t.Helper()
	raw, err := json.Marshal(it)
	require.NoError(t, err)
	var disk omnpkg.JournalItem
	require.NoError(t, json.Unmarshal(raw, &disk))
	return disk
}

func oeDirStore(t *testing.T, dir string) (*omnpkg.DirStore, func()) {
	t.Helper()
	s, err := omnpkg.OpenDirStore(dir)
	require.NoError(t, err)
	closed := false
	closeStore := func() {
		if !closed {
			closed = true
			require.NoError(t, s.Close())
		}
	}
	t.Cleanup(closeStore)
	return s, closeStore
}

// DirStore.Close of each writer is the specified sync boundary. Decorators
// inject/observe only this filesystem edge, never the kind's save/restore.
// Receipt names are the real ReceiptLog protocol, not a new before-image codec.
func oeReceipt(name, base string) bool {
	return name == base+".plan" || strings.HasPrefix(name, base+".done-")
}

type oeStore struct {
	omnpkg.PrivateStore
	onCreate func(string) error
	onClose  func(string) error
	onOpen   func(string) error
	closed   map[string]bool
}

func (s *oeStore) Create(name string) (io.WriteCloser, error) {
	if s.onCreate != nil {
		if err := s.onCreate(name); err != nil {
			return nil, err
		}
	}
	w, err := s.PrivateStore.Create(name)
	if err != nil {
		return nil, err
	}
	return &oeWriter{WriteCloser: w, store: s, name: name}, nil
}

func (s *oeStore) Open(name string) (io.ReadCloser, error) {
	if s.onOpen != nil {
		if err := s.onOpen(name); err != nil {
			return nil, err
		}
	}
	return s.PrivateStore.Open(name)
}

type oeWriter struct {
	io.WriteCloser
	store *oeStore
	name  string
}

func (w *oeWriter) Close() error {
	if err := w.WriteCloser.Close(); err != nil {
		return err
	}
	if w.store.onClose != nil {
		if err := w.store.onClose(w.name); err != nil {
			return err
		}
	}
	if w.store.closed == nil {
		w.store.closed = map[string]bool{}
	}
	w.store.closed[w.name] = true
	return nil
}

type oePayload struct {
	b6Payload
	beforeRead func(string)
}

func (p oePayload) Open(name string) (io.ReadCloser, error) {
	r, err := p.b6Payload.Open(name)
	if err != nil {
		return nil, err
	}
	return &oeReader{ReadCloser: r, check: func() { p.beforeRead(name) }}, nil
}

type oeReader struct {
	io.ReadCloser
	check func()
}

func (r *oeReader) Read(b []byte) (int, error) {
	r.check()
	return r.ReadCloser.Read(b)
}

// Oracle: O-PLAN/O-66/O-CONTRACT. Cardinality min/min+1 and max-1/max/max+1;
// zero means neither field needs to be populated. Incoming-only files and
// existing files absent from the bundle never belong in the overwrite list.
func TestB6OverwritePreviewExactSortedCapped(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		for _, n := range []int{0, 1, 2, 49, 50, 51} {
			t.Run(fmt.Sprintf("collisions_%d", n), func(t *testing.T) {
				// Oracle: O-66/O-CONTRACT, maxItems=50; count is not capped.
				old := map[string]string{"untouched.txt": "person only"}
				incoming := map[string]string{"new-only.txt": "bundle only"}
				var names []string
				for i := n - 1; i >= 0; i-- {
					rel := fmt.Sprintf("notes/f%03d.txt", i)
					old[rel], incoming[rel] = "PRIVATE old "+rel, "new "+rel
					names = append(names, rel)
				}
				c := oeNew(t, kind, omnpkg.ItemActionReplace, old, incoming)
				before := oeTree(t, c.h.Home())
				_, row := c.plan(t, true)
				assert.Equal(t, before, oeTree(t, c.h.Home()), "O-PLAN: preview has no target writes")
				assert.Empty(t, c.h.Checkpoints, "O-PLAN: preview does not apply")
				oeWantDisclosure(t, row, names)
			})
		}
	})
}

// Oracle: O-66/O-CONTRACT. These are valid, ASCII relative path boundaries;
// components stay below filesystem name limits. A >512 path's refusal versus
// omission is OPEN, not an invented negative-path oracle.
func TestB6OverwritePreviewRelativePathBoundaries(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		for _, size := range []int{1, 2, 511, 512} {
			t.Run(fmt.Sprintf("characters_%d", size), func(t *testing.T) {
				// Oracle: O-CONTRACT minLength=1, maxLength=512.
				rel := strings.Repeat("a", size)
				if size > 200 {
					rel = strings.Repeat("a", 200) + "/" + strings.Repeat("b", 200) + "/" + strings.Repeat("c", size-402)
				}
				require.Len(t, rel, size, "instrument: fixture has the requested path length")
				c := oeNew(t, kind, omnpkg.ItemActionReplace, map[string]string{rel: "old"}, map[string]string{rel: "new"})
				_, row := c.plan(t, true)
				oeWantDisclosure(t, row, []string{rel})
			})
		}
	})
}

// Oracle: O-PLAN/O-FOUNDER. Links, linked ancestors and special files are
// kept, never overwritten or disclosed. The Unix socket is a real special
// file, not a mock regular file, and no test reads from it (no blocking open).
func TestB6OverwriteKeptNonRegular(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		c := oeNew(t, kind, omnpkg.ItemActionReplace,
			map[string]string{"regular.txt": "old regular"},
			map[string]string{"regular.txt": "new regular", "link.txt": "unsafe link write", "linked/inside.txt": "unsafe ancestor write", "socket": "unsafe special write"})
		outside := t.TempDir()
		sentinel := filepath.Join(outside, "inside.txt")
		require.NoError(t, os.WriteFile(sentinel, []byte("OUTSIDE sentinel"), 0o600))
		require.NoError(t, os.Symlink(sentinel, c.path("link.txt")))
		require.NoError(t, os.Symlink(outside, c.path("linked")))
		listener, err := net.Listen("unix", c.path("socket"))
		require.NoError(t, err, "instrument: a real special-file collision is required, never skipped")
		t.Cleanup(func() { require.NoError(t, listener.Close()) })
		original := map[string]fs.FileInfo{}
		for _, rel := range []string{"link.txt", "linked", "socket"} {
			original[rel], err = os.Lstat(c.path(rel))
			require.NoError(t, err)
		}
		require.Equal(t, os.ModeSocket, original["socket"].Mode().Type(), "instrument: not a regular file")
		require.Equal(t, "OUTSIDE sentinel", oeRead(t, c.path("link.txt")), "instrument: link really reaches the sentinel")
		it, row := c.plan(t, false)
		require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload))
		assert.Equal(t, "new regular", oeRead(t, c.path("regular.txt")), "O-PLAN: the ordinary collision is replaced")
		assert.Equal(t, "OUTSIDE sentinel", oeRead(t, sentinel), "O-PLAN: link targets stay unchanged")
		for rel, before := range original {
			after, statErr := os.Lstat(c.path(rel))
			require.NoError(t, statErr)
			assert.Equal(t, before.Mode().Type(), after.Mode().Type(), "O-PLAN: %s keeps its type", rel)
			assert.True(t, os.SameFile(before, after), "O-PLAN: %s is kept, not recreated", rel)
		}
		oeWantDisclosure(t, row, []string{"regular.txt"})
	})
}

// Oracle: O-PLAN/O-FOUNDER Q2 A. Merge remains add-only; this is not a
// characterization of the old Replace behavior.
func TestB6OverwriteMergeAddsOnlyAndDisclosesNone(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		c := oeNew(t, kind, omnpkg.ItemActionMerge, map[string]string{"existing.txt": "person"},
			map[string]string{"existing.txt": "bundle", "new.txt": "new"})
		it, row := c.plan(t, false)
		require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload))
		assert.Equal(t, "person", oeRead(t, c.path("existing.txt")), "Q2 A: Merge never replaces")
		assert.Equal(t, "new", oeRead(t, c.path("new.txt")), "Q2 A: Merge adds missing files")
		oeWantDisclosure(t, row, nil)
	})
}

// Oracle: O-66/O-PLAN. Test both a changed listed file and a changed
// eligible list (a formerly missing candidate now belongs to another writer).
// Either allowed refusal code is exact; unrelated errors do not satisfy it.
func TestB6OverwriteChangedTargetRefusesWithoutWrites(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		for _, change := range []string{"listed_content", "new_collision"} {
			t.Run(change, func(t *testing.T) {
				// Oracle: O-66 permits target_changed or plan_digest_mismatch only.
				c := oeNew(t, kind, omnpkg.ItemActionReplace, map[string]string{"z.txt": "old z"},
					map[string]string{"a.txt": "new a", "z.txt": "new z"})
				it, _ := c.plan(t, true)
				it = oeRoundTrip(t, it)
				rel := "z.txt"
				if change == "new_collision" {
					rel = "a.txt"
				}
				wiPut(t, c.h.Home(), "s1", c.folder+rel, "outside writer after preview")
				before := oeTree(t, c.h.Home())
				err := c.kind.Write(context.Background(), c.h, &it, c.payload)
				var pe *omnpkg.PackageError
				if assert.ErrorAs(t, err, &pe, "O-66: stale reviewed targets must refuse") {
					assert.Contains(t, []string{omnpkg.CodeTargetChanged, omnpkg.CodePlanDigestMismatch}, pe.Code, "O-66: exact allowed refusal codes")
				}
				assert.Equal(t, before, oeTree(t, c.h.Home()), "O-66: refusal writes nothing, including other bundle paths")
			})
		}
	})
}

// Oracle: O-66/O-PLAN. A replan of identical input has a stable fingerprint;
// changing the overwrite set must change the item's specified fingerprint,
// even though the incoming payload has not changed.
func TestB6OverwriteFingerprintCoversChangedList(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		c := oeNew(t, kind, omnpkg.ItemActionReplace, map[string]string{"z.txt": "old z"},
			map[string]string{"a.txt": "new a", "z.txt": "new z"})
		first, _ := c.plan(t, true)
		control, _ := c.plan(t, true)
		assert.Equal(t, first.Fingerprint, control.Fingerprint, "instrument: random identity is not a target-change signal")
		wiPut(t, c.h.Home(), "s1", c.folder+"a.txt", "now occupied")
		changed, _ := c.plan(t, true)
		assert.NotEqual(t, first.Fingerprint, changed.Fingerprint, "O-PLAN: overwrite list belongs to the item fingerprint")
	})
}

// O-66 / D8-5: the real kind must bind the overwrite list in TargetRevision,
// which is consumed by the gateway digest. The real HTTP Apply boundary is
// exercised by the same-named companion in pkg/gateway, not mocked here.
func TestB6OverwritePlanDigestApplyBoundary(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		c := oeNew(t, kind, omnpkg.ItemActionReplace, map[string]string{"z.txt": "old z"},
			map[string]string{"a.txt": "new a", "z.txt": "new z"})
		first, row := c.plan(t, true)
		oeWantDisclosure(t, row, []string{"z.txt"})
		require.NotEmpty(t, first.TargetRevision, "the digest needs a real target revision")
		control, _ := c.plan(t, true)
		require.Equal(t, first.TargetRevision, control.TargetRevision, "unchanged overwrite list gives stable consent input")
		wiPut(t, c.h.Home(), "s1", c.folder+"a.txt", "outside file after preview")
		before := oeTree(t, c.h.Home())
		changed, row := c.plan(t, true)
		oeWantDisclosure(t, row, []string{"a.txt", "z.txt"})
		require.NotEqual(t, first.TargetRevision, changed.TargetRevision, "O-66: new overwrite must invalidate the digest input, not only a private fingerprint")
		require.Equal(t, before, oeTree(t, c.h.Home()), "all planning remains read-only")
	})
}

// Oracle: O-PLAN/O-52/O-RECEIPTS. Observe the actual durable PrivateStore
// Close boundary, payload reads, original file identities and done creation.
// This checks ordering, not timestamps, guessed before-image JSON or source text.
func TestB6OverwriteSavesBeforeAtomicReplacementAndModes(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		for _, executable := range []bool{false, true} {
			t.Run(fmt.Sprintf("executable_%t", executable), func(t *testing.T) {
				// Oracle: O-52/O-PLAN. One file per step makes the done-after-
				// rename check exact without prescribing receipt batching.
				old := map[string]string{"run.sh": "old file"}
				incoming := map[string]string{"run.sh": "#!/bin/sh\necho imported\n"}
				c := oeNew(t, kind, omnpkg.ItemActionReplace, old, incoming)
				if executable {
					c.el.Executable = []string{wiPkg(c.folder + "run.sh")}
				}
				it, _ := c.plan(t, false)
				it = oeRoundTrip(t, it)
				private := filepath.Join(t.TempDir(), "private")
				disk, _ := oeDirStore(t, private)
				store := &oeStore{PrivateStore: disk}
				c.h.RunCtx.Private = store
				retained := map[string]*os.File{}
				identities := map[string]fs.FileInfo{}
				for rel := range old {
					f, err := os.Open(c.path(rel))
					require.NoError(t, err)
					t.Cleanup(func() { require.NoError(t, f.Close()) })
					retained[rel] = f
					identities[rel], err = f.Stat()
					require.NoError(t, err)
					control, statErr := os.Stat(c.path(rel))
					require.NoError(t, statErr)
					require.True(t, os.SameFile(identities[rel], control), "instrument: original handle names the target")
				}
				beforeCloses, doneCreates := map[string]int{}, 0
				contentsAtClose := map[string]map[string]string{}
				store.onClose = func(name string) error {
					// O-121/O-LEAD-NARROW: select the named saved copy after
					// Write; its name may be assigned only after its Close.
					beforeCloses[name]++
					contentsAtClose[name] = map[string]string{}
					for rel := range old {
						contentsAtClose[name][rel] = oeRead(t, c.path(rel))
					}
					return nil
				}
				store.onCreate = func(name string) error {
					if strings.HasPrefix(name, it.Receipts+".done-") {
						doneCreates++
						for rel, body := range incoming {
							assert.Equal(t, body, oeRead(t, c.path(rel)), "O-PLAN: done follows placement of %s", rel)
						}
					}
					return nil
				}
				reads := map[string]bool{}
				payload := oePayload{b6Payload: c.payload, beforeRead: func(name string) {
					for rel, body := range old {
						if name != wiPkg(c.folder+rel) {
							continue
						}
						reads[rel] = true
						assert.NotEmpty(t, it.Before, "O-RECEIPTS: saved copy is named in the item")
						assert.True(t, store.closed[it.Before], "O-PLAN: saved copy is synced before replacement payload is copied")
						assert.Equal(t, body, oeRead(t, c.path(rel)), "O-PLAN: copying the temp file has not changed the old target")
					}
				}}
				require.NoError(t, c.kind.Write(context.Background(), c.h, &it, payload))
				require.NotEmpty(t, it.Before, "O-PLAN: every overwrite has a saved old copy")
				assert.Equal(t, 1, beforeCloses[it.Before], "O-RECEIPTS/O-121: one Close of the named saved copy; other private records do not count")
				assert.Equal(t, old, contentsAtClose[it.Before], "O-PLAN: old content still present when the named before-image becomes durable")
				assert.True(t, store.closed[it.Before], "O-PLAN: named before-image was closed durably")
				assert.GreaterOrEqual(t, doneCreates, 1, "O-PLAN: successful replacements have done evidence")
				assert.Equal(t, map[string]bool{"run.sh": true}, reads, "instrument: the replacement payload was actually read")
				for rel, body := range incoming {
					assert.Equal(t, body, oeRead(t, c.path(rel)), "O-PLAN: exact new bytes")
					after, err := os.Stat(c.path(rel))
					require.NoError(t, err)
					assert.False(t, os.SameFile(identities[rel], after), "O-PLAN: temp-and-rename, not in-place truncation")
					retainedBytes, readErr := io.ReadAll(retained[rel])
					require.NoError(t, readErr)
					assert.Equal(t, old[rel], string(retainedBytes), "O-PLAN: the original open inode retains all old bytes")
					if os.PathSeparator == '/' { // Permission bits have POSIX meaning.
						mode := os.FileMode(0o600) // O-52: not listed as executable.
						if executable {
							mode = 0o700 // O-52: manifest-listed executable, owner only.
						}
						assert.Equal(t, mode, after.Mode().Perm(), "O-52: %s", rel)
					}
				}
				beforeInfo, err := os.Stat(filepath.Join(private, it.Before))
				require.NoError(t, err)
				assert.True(t, beforeInfo.Mode().IsRegular(), "O-RECEIPTS: saved bytes are in one private file")
				if os.PathSeparator == '/' {
					assert.Equal(t, os.FileMode(0o600), beforeInfo.Mode().Perm(), "O-RECEIPTS: private saved copy")
				}
			})
		}
	})
}

// Oracle: O-PLAN/O-FOUNDER. If the private save cannot be acknowledged as
// durable, not one original file may be replaced. The error is a specific
// injected storage error, not just any non-nil failure.
func TestB6OverwriteBeforeImageSyncFailureLeavesOriginals(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		c := oeNew(t, kind, omnpkg.ItemActionReplace, map[string]string{"a.txt": "old A", "b.txt": "old B"},
			map[string]string{"a.txt": "new A", "b.txt": "new B"})
		it, _ := c.plan(t, false)
		disk, _ := oeDirStore(t, filepath.Join(t.TempDir(), "private"))
		denied := errors.New("test: before-image durable Close failed")
		failedCloses := 0
		c.h.RunCtx.Private = &oeStore{PrivateStore: disk, onClose: func(name string) error {
			if !oeReceipt(name, it.Receipts) {
				failedCloses++
				return denied
			}
			return nil
		}}
		before := oeTree(t, c.h.Home())
		err := c.kind.Write(context.Background(), c.h, &it, c.payload)
		assert.ErrorIs(t, err, denied, "O-PLAN: before-image sync failure is not swallowed")
		assert.Equal(t, 1, failedCloses, "instrument: failure reached the private saved-copy boundary")
		assert.Equal(t, before, oeTree(t, c.h.Home()), "O-PLAN: save failure writes no target")
	})
}

// This exact optional interface is the CA ruling-67 discovery seam. It
// supplies no expected values; O-PLAN/O-66/O-CONTRACT supply the oracles.
// Use a local structural interface so an unbuilt method is a loud test failure
// rather than a compilation error. Do not add a production interface in RED.
type oeResultReporter interface {
	Result(ctx context.Context, h omnpkg.Host, it omnpkg.JournalItem) (omnpkg.ItemRow, []omnpkg.Warning, error)
}

// Oracle: O-PLAN/O-66/O-CONTRACT. The result names files actually overwritten,
// excludes newly added/unrelated files and is unchanged by later live edits.
func TestB6OverwriteResultReportsActualFiles(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		c := oeNew(t, kind, omnpkg.ItemActionReplace, map[string]string{"z.txt": "old Z", "a.txt": "old A", "untouched.txt": "mine"},
			map[string]string{"z.txt": "new Z", "a.txt": "new A", "new.txt": "addition"})
		it, _ := c.plan(t, false)
		disk, _ := oeDirStore(t, filepath.Join(t.TempDir(), "private"))
		c.h.RunCtx.Private = disk
		require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload))
		reporter, ok := c.kind.(oeResultReporter)
		if !ok {
			t.Fatal("BLOCKED: work_files/knowledge Result reporter not implemented — required by O-PLAN result row and O-66")
		}
		it = oeRoundTrip(t, it)
		wiPut(t, c.h.Home(), "s1", c.folder+"a.txt", "later person edit")
		before := oeTree(t, c.h.Home())
		names, err := disk.List("")
		require.NoError(t, err)
		checkpoints := len(c.h.Checkpoints)
		row, _, err := reporter.Result(context.Background(), c.h, it)
		require.NoError(t, err)
		oeWantDisclosure(t, row, []string{"a.txt", "z.txt"})
		assert.Equal(t, before, oeTree(t, c.h.Home()), "result is read-only")
		afterNames, listErr := disk.List("")
		require.NoError(t, listErr)
		assert.Equal(t, names, afterNames, "result adds no private files")
		assert.Len(t, c.h.Checkpoints, checkpoints, "result writes no checkpoint")
	})
}

// Oracle: O-PLAN/O-FOUNDER/O-RECEIPTS. A fresh Host and reopened real private
// store must restore each recorded overwrite, byte-for-byte, including binary
// bytes. No test-generated before-image substitutes for the production save.
func TestB6OverwriteAutomaticUndoRestoresSavedBytes(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		old := map[string]string{"a.txt": "old A\x00\xff\n", "sub/b.txt": "old B\r\n"}
		c := oeNew(t, kind, omnpkg.ItemActionReplace, old,
			map[string]string{"a.txt": "new A", "sub/b.txt": "new B"})
		it, _ := c.plan(t, false)
		private := filepath.Join(t.TempDir(), "private")
		disk, closeDisk := oeDirStore(t, private)
		c.h.RunCtx.Private = disk
		require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload))
		for rel, want := range map[string]string{"a.txt": "new A", "sub/b.txt": "new B"} {
			require.Equal(t, want, oeRead(t, c.path(rel)), "instrument: %s was genuinely overwritten before Undo", rel)
		}
		require.NotEmpty(t, it.Before, "O-PLAN: restore uses the production saved copy")
		it = oeRoundTrip(t, it)
		closeDisk()
		boot := wiHost(t, "s1")
		boot.HomeDir, boot.RunCtx.Op = c.h.Home(), omnpkg.RunOpRecover
		reopened, _ := oeDirStore(t, private)
		boot.RunCtx.Private = reopened
		require.Equal(t, omnpkg.UndoAutomatic, boot.RunCtx.UndoPolicy)
		require.NoError(t, c.kind.Undo(context.Background(), boot, it))
		for rel, want := range old {
			assert.Equal(t, want, oeRead(t, c.path(rel)), "O-FOUNDER: restore exact original bytes of %s", rel)
		}
		require.NotEmpty(t, boot.Checkpoints)
		assert.Equal(t, omnpkg.ItemStateUndone, boot.Checkpoints[len(boot.Checkpoints)-1].State, "O-RECEIPTS: restore completed")
	})
}

// Oracle: O-PLAN. A named old copy that cannot be read is an undo failure,
// never a successful undone checkpoint. The recovery row below checks the
// aggregate outcome through the real startup recovery and import loop.
func TestB6OverwriteUnreadableBeforeImageFailsUndo(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		c := oeNew(t, kind, omnpkg.ItemActionReplace, map[string]string{"a.txt": "old"}, map[string]string{"a.txt": "new"})
		it, _ := c.plan(t, false)
		disk, _ := oeDirStore(t, filepath.Join(t.TempDir(), "private"))
		c.h.RunCtx.Private = disk
		require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload))
		require.NotEmpty(t, it.Before, "O-PLAN: overwritten content must have an old copy")
		denied := fmt.Errorf("test: old copy unreadable: %w", fs.ErrPermission)
		attempts := 0
		c.h.RunCtx.Private = &oeStore{PrivateStore: disk, onOpen: func(name string) error {
			if name == it.Before {
				attempts++
				return denied
			}
			return nil
		}}
		start := len(c.h.Checkpoints)
		err := c.kind.Undo(context.Background(), c.h, oeRoundTrip(t, it))
		assert.ErrorIs(t, err, fs.ErrPermission, "O-PLAN: unreadable saved content is not swallowed")
		assert.GreaterOrEqual(t, attempts, 1, "instrument: unreadable old copy was actually attempted")
		assert.Equal(t, "new", oeRead(t, c.path("a.txt")), "failed restore never deletes the current file")
		for _, checkpoint := range c.h.Checkpoints[start:] {
			assert.NotEqual(t, omnpkg.ItemStateUndone, checkpoint.State, "O-PLAN: unreadable copy cannot be reported undone")
		}
	})
}

type oeRecoveryAudit struct {
	outcome, agents, staging, message string
	leftovers                         []string
}

// Only the Host/private-storage edges are decorated. RecoverImports still
// opens the real DirStore, runs the registered kind and persists its journal.
// A root process cannot reliably simulate ErrPermission using chmod.
type oeRecoveryOps struct {
	*baseGateNoAgentRecoveryOps
	dir          string
	deniedBefore string
	openAttempts int
	audits       []oeRecoveryAudit
}

func (o *oeRecoveryOps) Run() *omnpkg.RunContext {
	run := o.fakeHost.Run()
	if run.Op == omnpkg.RunOpRecover && o.deniedBefore != "" {
		if _, wrapped := run.Private.(*oeStore); !wrapped {
			run.Private = &oeStore{PrivateStore: run.Private, onOpen: func(name string) error {
				if name == o.deniedBefore {
					o.openAttempts++
					return fs.ErrPermission
				}
				return nil
			}}
		}
	}
	return run
}

func (o *oeRecoveryOps) Checkpoint(it *omnpkg.JournalItem) error {
	if err := o.fakeHost.Checkpoint(it); err != nil {
		return err
	}
	journal, err := omnpkg.ReadJournal(o.dir)
	if err != nil {
		return err
	}
	for i := range journal.Items {
		if journal.Items[i].Ref == it.Ref && journal.Items[i].Phase == it.Phase {
			journal.Items[i] = *it
			return omnpkg.WriteJournal(o.dir, journal)
		}
	}
	return fmt.Errorf("test: checkpoint names an unplanned item %s", it.Ref)
}

func (o *oeRecoveryOps) Audit(outcome, agents, staging, message string, leftovers []string) {
	o.audits = append(o.audits, oeRecoveryAudit{outcome, agents, staging, message, append([]string(nil), leftovers...)})
}

func oeStartRecovery(t *testing.T, c oeCase, dir, stagingID string, it omnpkg.JournalItem) *oeRecoveryOps {
	t.Helper()
	require.NoError(t, omnpkg.WriteJournal(dir, omnpkg.JournalFile{
		Version: omnpkg.JournalVersionItems, State: omnpkg.JournalStarted,
		StagingID: stagingID, Mode: omnpkg.ItemActionReplace,
		UndoPolicy: omnpkg.UndoAutomatic, Items: []omnpkg.JournalItem{oeRoundTrip(t, it)},
	}))
	boot := wiHost(t, "s1")
	boot.HomeDir = c.h.Home()
	return &oeRecoveryOps{baseGateNoAgentRecoveryOps: &baseGateNoAgentRecoveryOps{fakeHost: boot}, dir: dir}
}

// Oracle: O-PLAN, automatic undo ends rollback_incomplete on unreadable copy.
func TestB6OverwriteUnreadableCopyRollbackIncompleteOutcome(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		c := oeNew(t, kind, omnpkg.ItemActionReplace, map[string]string{"a.txt": "old"}, map[string]string{"a.txt": "new"})
		it, _ := c.plan(t, false)
		base := t.TempDir()
		const stagingID = "overwrite-unreadable"
		dir := filepath.Join(base, stagingID)
		disk, closeDisk := oeDirStore(t, filepath.Join(dir, "private"))
		c.h.RunCtx.Private = disk
		require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload))
		require.Equal(t, "new", oeRead(t, c.path("a.txt")), "instrument: overwrite really happened")
		require.NotEmpty(t, it.Before, "instrument: production saved the original bytes")
		require.Equal(t, omnpkg.ItemStateWritten, it.State)
		ops := oeStartRecovery(t, c, dir, stagingID, it)
		ops.deniedBefore = it.Before
		closeDisk()

		report := omnpkg.RecoverImports(context.Background(), base, ops)
		require.Equal(t, []string{stagingID}, report.Failed, "O-PLAN: failed restore remains unfinished")
		require.Empty(t, report.RolledBack)
		require.Empty(t, report.Finished)
		require.Len(t, report.Errors, 1)
		require.ErrorIs(t, report.Errors[0], fs.ErrPermission, "O-PLAN: preserve the saved-copy error")
		require.Positive(t, ops.openAttempts, "instrument: recovery tried opening the saved copy")
		saved, err := omnpkg.ReadJournal(dir)
		require.NoError(t, err)
		require.Equal(t, omnpkg.JournalRollbackIncomplete, saved.State)
		require.Len(t, saved.Items, 1)
		require.Equal(t, omnpkg.ItemStateWritten, saved.Items[0].State, "failed inverse cannot checkpoint undone")
		require.Equal(t, "new", oeRead(t, c.path("a.txt")), "O-PLAN: unreadable old bytes were not restored or deleted")
		for _, cp := range ops.Checkpoints {
			require.NotEqual(t, omnpkg.ItemStateUndone, cp.State, "O-PLAN: no false successful inverse checkpoint")
		}
		require.Empty(t, ops.calls, "item-only recovery touches no agents")
		require.Equal(t, []oeRecoveryAudit{{outcome: "rollback_incomplete", staging: stagingID, message: omnpkg.RecoveryFailedMessage}}, ops.audits)
	})
}

// Oracle: O-107/O-RECEIPTS. A failed done creation models the named window:
// the real replacement landed, but no done evidence was made durable. Recovery
// uses the last acknowledged applying checkpoint, not the in-memory item.
func TestB6OverwriteCrashBeforeDoneKeepsRenamedFile(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		c := oeNew(t, kind, omnpkg.ItemActionReplace, map[string]string{"a.txt": "original"}, map[string]string{"a.txt": "renamed import bytes"})
		it, _ := c.plan(t, false)
		stage := t.TempDir()
		private := filepath.Join(stage, "private")
		disk, closeDisk := oeDirStore(t, private)
		crashed := errors.New("test: crash before durable done")
		attempts := 0
		c.h.RunCtx.Private = &oeStore{PrivateStore: disk, onCreate: func(name string) error {
			if strings.HasPrefix(name, it.Receipts+".done-") {
				attempts++
				assert.Equal(t, "renamed import bytes", oeRead(t, c.path("a.txt")), "instrument: rename precedes failed done")
				return crashed
			}
			return nil
		}}
		err := c.kind.Write(context.Background(), c.h, &it, c.payload)
		require.ErrorIs(t, err, crashed, "instrument: the unrecorded-overwrite crash window was reached")
		require.GreaterOrEqual(t, attempts, 1)
		require.NotEmpty(t, c.h.Checkpoints)
		acknowledged := c.h.Checkpoints[len(c.h.Checkpoints)-1]
		require.Equal(t, omnpkg.ItemStateApplying, acknowledged.State, "O-RECEIPTS: no written checkpoint before done")
		require.NotEmpty(t, acknowledged.Before, "instrument: the old copy really exists but is not ownership proof")
		done, doneErr := c.h.RunCtx.Receipts(&acknowledged).Completed()
		require.NoError(t, doneErr)
		require.Empty(t, done, "instrument: no recorded replacement")
		require.NoError(t, omnpkg.WriteJournal(stage, omnpkg.JournalFile{
			Version: omnpkg.JournalVersionItems, State: omnpkg.JournalStarted,
			Mode: omnpkg.ItemActionReplace, UndoPolicy: omnpkg.UndoAutomatic, Items: []omnpkg.JournalItem{acknowledged},
		}))
		closeDisk()
		journal, readErr := omnpkg.ReadJournal(stage)
		require.NoError(t, readErr)
		require.Len(t, journal.Items, 1)
		boot := wiHost(t, "s1")
		boot.HomeDir, boot.RunCtx.Op = c.h.Home(), omnpkg.RunOpRecover
		reopened, _ := oeDirStore(t, private)
		boot.RunCtx.Private = reopened
		require.NoError(t, c.kind.Undo(context.Background(), boot, journal.Items[0]))
		assert.Equal(t, "renamed import bytes", oeRead(t, c.path("a.txt")), "O-107: never restore an unrecorded overwrite from the old copy")
		require.NotEmpty(t, boot.Checkpoints)
		kept := boot.Checkpoints[len(boot.Checkpoints)-1]
		assert.Equal(t, omnpkg.ItemStateKept, kept.State, "O-107: applying overwrite with no durable proof is kept")
		assert.Equal(t, omnpkg.UndoKeptUnverifiedItem, kept.KeptReason, "O-107: exact unverified_item reason")
		assert.Equal(t, it.Ref, kept.Ref, "O-107: preserve the item ref for the leftover report")
	})
}

// Oracle: O-107. Do not manufacture a leftover by formatting a string from
// the test's own fixture; a real generic recovery result must produce it.
func TestB6OverwriteCrashLeftoverReportsUnverifiedItemRef(t *testing.T) {
	oeKinds(t, func(t *testing.T, kind string) {
		c := oeNew(t, kind, omnpkg.ItemActionReplace, map[string]string{"a.txt": "original"}, map[string]string{"a.txt": "renamed import bytes"})
		it, _ := c.plan(t, false)
		base := t.TempDir()
		const stagingID = "overwrite-unrecorded"
		dir := filepath.Join(base, stagingID)
		disk, closeDisk := oeDirStore(t, filepath.Join(dir, "private"))
		crashed := errors.New("test: crash before durable done")
		attempts := 0
		c.h.RunCtx.Private = &oeStore{PrivateStore: disk, onCreate: func(name string) error {
			if strings.HasPrefix(name, it.Receipts+".done-") {
				attempts++
				require.Equal(t, "renamed import bytes", oeRead(t, c.path("a.txt")), "instrument: actual rename before crash")
				return crashed
			}
			return nil
		}}
		require.ErrorIs(t, c.kind.Write(context.Background(), c.h, &it, c.payload), crashed)
		require.Positive(t, attempts, "instrument: done receipt fault was reached")
		require.NotEmpty(t, c.h.Checkpoints)
		acknowledged := c.h.Checkpoints[len(c.h.Checkpoints)-1]
		require.Equal(t, omnpkg.ItemStateApplying, acknowledged.State)
		require.NotEmpty(t, acknowledged.Before)
		done, err := c.h.RunCtx.Receipts(&acknowledged).Completed()
		require.NoError(t, err)
		require.Empty(t, done, "instrument: saved bytes exist without durable overwrite ownership")
		ops := oeStartRecovery(t, c, dir, stagingID, acknowledged)
		closeDisk()

		report := omnpkg.RecoverImports(context.Background(), base, ops)
		require.Equal(t, omnpkg.RecoveryReport{RolledBack: []string{stagingID}}, report)
		require.Equal(t, "renamed import bytes", oeRead(t, c.path("a.txt")), "O-107: recovery keeps the unrecorded overwrite")
		require.NotEmpty(t, ops.Checkpoints, "instrument: real recovery persisted its item outcome")
		kept := ops.Checkpoints[len(ops.Checkpoints)-1]
		require.Equal(t, omnpkg.ItemStateKept, kept.State)
		require.Equal(t, omnpkg.UndoKeptUnverifiedItem, kept.KeptReason)
		require.Equal(t, it.Ref, kept.Ref)
		wantLeftovers := []string{"unverified_item:" + c.el.Ref}
		require.Equal(t, wantLeftovers, omnpkg.RecoveryLeftovers([]omnpkg.JournalItem{kept}), "O-107: exact named leftover from recovered item")
		require.Equal(t, []oeRecoveryAudit{{outcome: "rolled_back", staging: stagingID, message: omnpkg.RecoveryRolledBackMessage, leftovers: wantLeftovers}}, ops.audits, "O-105/O-107: recovery audit carries the same exact leftover")
		require.Empty(t, ops.calls, "item-only recovery touches no agents")
	})
}
