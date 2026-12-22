package omnpkg_test

// Store-edge support for the BASE DONE adapters. The real engine chooses,
// plans, orders, decides and dispatches; these helpers only persist fixture data.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

type baseGateStore struct {
	mu     sync.Mutex
	events []string
}

// Embed, rather than edit, BE1's existing fake Host. The optional checkpoint
// writer is a persistence edge, not a second apply/recovery implementation.
type baseGateHost struct {
	*fakeHost
	store   *baseGateStore
	persist func(*omnpkg.JournalItem) error
}

func (h *baseGateHost) Checkpoint(it *omnpkg.JournalItem) error {
	if err := h.fakeHost.Checkpoint(it); err != nil {
		return err
	}
	if h.persist != nil {
		return h.persist(it)
	}
	return nil
}

func baseGateContent(it omnpkg.JournalItem) []byte {
	return []byte(fmt.Sprintf("%s\npayload:%s\nphase:%d\n", it.Identity, it.Ref, it.Phase))
}

func baseGateRoom(h omnpkg.Host, target string) string {
	return filepath.Join(h.Home(), "base-gate-owned", filepath.FromSlash(target))
}

func baseGatePart(h omnpkg.Host, path string) string {
	rel, err := filepath.Rel(h.Home(), path)
	if err != nil {
		panic(err)
	}
	return "fixture:" + filepath.ToSlash(rel)
}

func baseGatePartTree(h omnpkg.Host, path string) (omnpkg.UndoParts, error) {
	parts := omnpkg.UndoParts{}
	err := filepath.WalkDir(path, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err == nil {
			parts[baseGatePart(h, path)] = baseGateHash(raw)
		}
		return err
	})
	return parts, err
}

func baseGateLiveParts(h omnpkg.Host, it omnpkg.JournalItem) (omnpkg.UndoParts, error) {
	paths := []string{baseGateItemPath(h, it)}
	if it.Kind == baseGatePhase || it.Action == omnpkg.ItemActionMerge {
		paths = []string{filepath.Dir(baseGateItemPath(h, it))}
	}
	if it.Kind == baseGateRoot {
		paths = append(paths, baseGateRoom(h, it.Target), filepath.Join(h.Home(), "base-gate-state", baseGateOwned, filepath.FromSlash(it.Target)))
	}
	out := omnpkg.UndoParts{}
	for _, path := range paths {
		parts, err := baseGatePartTree(h, path)
		if err != nil {
			return nil, err
		}
		for p, sum := range parts {
			out[p] = sum
		}
	}
	return out, nil
}

// Called while the same fixture-store lock is held for comparison and effect.
func baseGateGuard(h omnpkg.Host, g *omnpkg.UndoGuard, paths []string, ends map[string]string) error {
	if g == nil {
		return nil
	}
	live := omnpkg.UndoParts{}
	var scope []string
	for _, path := range paths {
		parts, err := baseGatePartTree(h, path)
		if err != nil {
			return err
		}
		for p, sum := range parts {
			live[p] = sum
		}
		key := baseGatePart(h, path)
		scope = append(scope, key, key+"/")
	}
	if err := omnpkg.CheckUndoParts(g.Approved, g.Marks, live, scope); err != nil {
		return err
	}
	if len(ends) == 0 {
		return nil
	}
	return g.Mark(ends)
}

func baseGatePrivateRead(h omnpkg.Host, name string) ([]byte, error) {
	r, err := h.Run().Private.Open(name)
	if err != nil {
		return nil, err
	}
	raw, readErr := io.ReadAll(r)
	return raw, errors.Join(readErr, r.Close())
}

func baseGatePrivateWrite(h omnpkg.Host, name string, raw []byte) error {
	w, err := h.Run().Private.Create(name)
	if err != nil {
		return err
	}
	_, writeErr := w.Write(raw)
	return errors.Join(writeErr, w.Close())
}

func baseGateExclusive(path string, raw []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(raw)
	return errors.Join(writeErr, f.Sync(), f.Close())
}

func baseGateRemove(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Merge's tiny store uses one exclusive file per entry, never an entity write.
func baseGateMergePart(it omnpkg.JournalItem, name string) omnpkg.JournalItem {
	it.Target += "/" + name
	return it
}

func (k baseGateKind) writeMerge(h omnpkg.Host, it *omnpkg.JournalItem) error {
	log := h.Run().Receipts(it)
	candidates, err := log.Planned()
	if err != nil {
		return err
	}
	var done []string
	for _, name := range candidates {
		part := baseGateMergePart(*it, name)
		if err := baseGateExclusive(baseGateItemPath(h, part), []byte("value of "+name)); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return err
		}
		done = append(done, name)
	}
	if len(done) == 0 {
		it.State = omnpkg.ItemStateUnchanged
		return h.Checkpoint(it)
	}
	if err := log.Done(done); err != nil {
		return err
	}
	it.State = omnpkg.ItemStateWritten
	return h.Checkpoint(it)
}

func (k baseGateKind) undoMerge(h omnpkg.Host, it omnpkg.JournalItem) error {
	completed, err := h.Run().Receipts(&it).Completed()
	if err != nil {
		return err
	}
	for _, name := range completed {
		path := baseGateItemPath(h, baseGateMergePart(it, name))
		ends := map[string]string{baseGatePart(h, path): omnpkg.UndoEndAbsent}
		if err := baseGateGuard(h, h.Run().Guard, []string{path}, ends); err != nil {
			return err
		}
		if err := baseGateRemove(path); err != nil {
			return err
		}
	}
	return nil
}

func (k baseGateKind) AfterCommit(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) error {
	if it.Kind != baseGateRoot {
		return nil
	}
	k.store.mu.Lock()
	defer k.store.mu.Unlock()
	k.store.events = append(k.store.events, "after_commit:"+it.Ref)
	return baseGateExclusive(filepath.Join(baseGateRoom(h, it.Target), "initial.txt"), []byte("initialised by AfterCommit"))
}

func baseGateChanged(h omnpkg.Host, it omnpkg.JournalItem) (bool, omnpkg.UndoParts, error) {
	parts, err := baseGateLiveParts(h, it)
	if err != nil {
		return true, nil, err
	}
	if it.Kind == baseGateRoot && it.Baseline != nil {
		return !reflect.DeepEqual(parts, it.Baseline), parts, nil
	}
	if it.Kind == baseGatePhase {
		want := omnpkg.UndoParts{}
		for _, phase := range []int{30, 60} {
			part := it
			part.Phase = phase
			want[baseGatePart(h, baseGateItemPath(h, part))] = baseGateHash(baseGateContent(part))
		}
		return !reflect.DeepEqual(parts, want), parts, nil
	}
	if it.Action == omnpkg.ItemActionMerge {
		// The fixture only owns additions with real done receipts. A candidate
		// collision isn't in this item's inverse footprint.
		want := omnpkg.UndoParts{}
		done, err := h.Run().Receipts(&it).Completed()
		if err != nil {
			return true, nil, err
		}
		for _, name := range done {
			path := baseGateItemPath(h, baseGateMergePart(it, name))
			want[baseGatePart(h, path)] = baseGateHash([]byte("value of " + name))
		}
		live := omnpkg.UndoParts{}
		for p := range want {
			if sum, ok := parts[p]; ok {
				live[p] = sum
			}
		}
		return !reflect.DeepEqual(live, want), live, nil
	}
	return parts[baseGatePart(h, baseGateItemPath(h, it))] != it.WrittenFingerprint, parts, nil
}

func baseGateEventSubset(events []string, prefix string) []string {
	var out []string
	for _, event := range events {
		if len(event) >= len(prefix) && event[:len(prefix)] == prefix {
			out = append(out, event)
		}
	}
	return out
}

func baseGateSortedParts(parts omnpkg.UndoParts) []string {
	out := make([]string, 0, len(parts))
	for p := range parts {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
