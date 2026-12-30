package session

import (
	"path/filepath"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// The pointer identifies the exact image as well as carrying its serialized bytes.
type stagedWindowImage struct {
	meta archiveBackendMeta
	data []byte
}

// Only in-memory changes hold mu. The worker does not acquire the chat gate
// to retire its image, and the gate is never held across confirmation.
type windowSaveState struct {
	mu       sync.Mutex
	staged   *stagedWindowImage
	fallback refusedWindow
}

type refusedWindow struct {
	active   bool
	previous *archiveBackendMeta // disk may already name the refused replacement
	firstRow *int                // first unconfirmed model ordinal, if any
}

func (w *windowSaveState) snapshot() (*stagedWindowImage, refusedWindow) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.staged, w.fallback
}

func (w *windowSaveState) stage(image *stagedWindowImage) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.fallback.active {
		w.staged = image
	}
}

func (w *windowSaveState) confirmed(image *stagedWindowImage) {
	if image == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.staged == image {
		w.staged = nil
	}
}

func (w *windowSaveState) excludeFrom(first int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fallback.firstRow == nil || first < *w.fallback.firstRow {
		w.fallback.firstRow = &first
	}
}

func (w *windowSaveState) refuse(previous *archiveBackendMeta) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.staged = nil
	w.fallback.active = true
	w.fallback.previous = previous
}

type windowRowReader func(from, to int) ([]ordinalRow, error)

func (store *ArchiveDayStore) windowRows(refused refusedWindow) (int, windowRowReader, error) {
	if !refused.active {
		n, err := store.OrdinalCount()
		return n, store.readOrdinalRows, err
	}
	read := func(from, to int) ([]ordinalRow, error) {
		store.mu.Lock()
		defer store.mu.Unlock()
		return store.readOrdinalSpan(from, to)
	}
	if refused.firstRow != nil {
		return *refused.firstRow, read, nil
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	n, err := store.ordinalCountOnDisk()
	return n, read, err
}

func (s *chatSaver) confirmWindow(store *ArchiveDayStore, image *stagedWindowImage) (*archiveBackendMeta, error) {
	// A refusal can happen after rename. Retain what the old name held so
	// reads can still use that image, without restoring or syncing anything.
	previous, err := readWindowMeta(store)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(store.dir(), archiveBackendMetaFile)
	if err := fileutil.WriteFileAtomicConfirmed(path, image.data, 0o600, s.syncFile); err != nil {
		return &previous, err
	}
	return nil, nil
}
