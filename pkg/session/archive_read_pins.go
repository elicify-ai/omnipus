package session

import (
	"context"
	"errors"
	"fmt"
	"os"
)

// A model read cut keeps the exact row addresses and a handle per selected
// partition, not a second copy of any record. Rollover or retention can move
// or unlink a name while the already selected bytes are being read.
type pinnedModelRows struct {
	rows    []ordinalRow
	files   map[string]*os.File
	observe func(string, ArchiveAddress)
}

// The caller holds the chat gate. Row capture must precede releasing it; no
// model payload is loaded and no callback is made during capture.
func pinModelRows(store *ArchiveDayStore, from, to int) (pinnedModelRows, error) {
	n, err := store.OrdinalCount()
	if err != nil {
		return pinnedModelRows{}, err
	}
	if to >= n {
		return pinnedModelRows{}, fmt.Errorf("archive_backend: archive_range [%d,%d] outside available archive records (%d records)", from, to, n)
	}
	rows, err := store.readOrdinalRows(from, to+1)
	if err != nil {
		return pinnedModelRows{}, err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	cut := pinnedModelRows{rows: rows, files: make(map[string]*os.File), observe: store.onRead}
	for _, row := range rows {
		key := row.content().PartitionKey
		if _, found := cut.files[key]; found {
			continue
		}
		f, openErr := store.openArchivePartitionLocked(key)
		if openErr != nil {
			return pinnedModelRows{}, errors.Join(openErr, cut.close())
		}
		cut.files[key] = f
	}
	return cut, nil
}

func (cut pinnedModelRows) close() error {
	var err error
	for _, f := range cut.files {
		err = errors.Join(err, f.Close())
	}
	return err
}

func (cut pinnedModelRows) read(ctx context.Context, fn func(ModelSlot, []byte) error) (err error) {
	defer func() { err = errors.Join(err, cut.close()) }()
	for _, row := range cut.rows {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		addr := row.content()
		raw, rec, readErr := readPinnedArchiveRecord(cut.files[addr.PartitionKey], addr, cut.observe)
		if readErr != nil {
			return fmt.Errorf("window: read model slot %d: %w", row.Ordinal, readErr)
		}
		slot, decodeErr := decodeModelSlot(row, rec)
		if decodeErr != nil {
			return decodeErr
		}
		if callbackErr := fn(slot, literalModelMessage(raw)); callbackErr != nil {
			return callbackErr
		}
	}
	return nil
}
