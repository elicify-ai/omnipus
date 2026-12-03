package omnpkg

// receipts.go — the ReceiptLog over a run's PrivateStore (epic #1094 landing
// 1, base S4 and S8 W5; interface item I29). One immutable plan file and
// numbered immutable done chunks, never an append and never a nested name.
// Entries are opaque strings: the log stores and returns them unchanged and
// never interprets them; each kind defines its own entries.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// MaxReceiptChunkEntries is the most entries one done chunk holds (S8 W5):
// a kind writes a chunk after at most this many successful additions.
const MaxReceiptChunkEntries = 20

// ErrReceiptChunkDamaged reports a done chunk that cannot be decoded (a crash
// while it was written). Its additions are unrecorded: the caller keeps them
// and reports them as unverified (S8 W5); it never treats them as done.
var ErrReceiptChunkDamaged = errors.New("omnpkg: receipt chunk damaged")

// errReceiptsUnnamed is returned when the item has no receipt log name or the
// run has no private store.
var errReceiptsUnnamed = errors.New("omnpkg: receipt log has no name or no private store")

const (
	receiptPlanSuffix = ".plan"
	receiptDoneInfix  = ".done-"
)

type receiptLog struct {
	store PrivateStore
	base  string
}

func (l receiptLog) ready() error {
	if l.store == nil || l.base == "" || strings.ContainsAny(l.base, `/\`) {
		return errReceiptsUnnamed
	}
	return nil
}

func (l receiptLog) Plan(entries []string) error {
	if err := l.ready(); err != nil {
		return err
	}
	return l.write(l.base+receiptPlanSuffix, entries)
}

func (l receiptLog) Done(entries []string) error {
	if err := l.ready(); err != nil {
		return err
	}
	if len(entries) == 0 || len(entries) > MaxReceiptChunkEntries {
		return fmt.Errorf("omnpkg: receipt chunk of %d entries (1 to %d)", len(entries), MaxReceiptChunkEntries)
	}
	names, err := l.store.List(l.base + receiptDoneInfix)
	if err != nil {
		return fmt.Errorf("omnpkg: list receipt chunks: %w", err)
	}
	return l.write(fmt.Sprintf("%s%s%06d", l.base, receiptDoneInfix, len(names)+1), entries)
}

func (l receiptLog) Planned() ([]string, error) {
	if err := l.ready(); err != nil {
		return nil, err
	}
	names, err := l.store.List(l.base + receiptPlanSuffix)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: list receipt plan: %w", err)
	}
	for _, n := range names {
		if n == l.base+receiptPlanSuffix {
			return l.read(n)
		}
	}
	return nil, nil
}

func (l receiptLog) Completed() ([]string, error) {
	if err := l.ready(); err != nil {
		return nil, err
	}
	names, err := l.store.List(l.base + receiptDoneInfix)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: list receipt chunks: %w", err)
	}
	var out []string
	for _, n := range names {
		entries, err := l.read(n)
		if err != nil {
			return out, err
		}
		out = append(out, entries...)
	}
	return out, nil
}

func (l receiptLog) write(name string, entries []string) error {
	raw, err := json.Marshal(append([]string{}, entries...))
	if err != nil {
		return fmt.Errorf("omnpkg: encode receipts: %w", err)
	}
	w, err := l.store.Create(name)
	if err != nil {
		return fmt.Errorf("omnpkg: create receipt file: %w", err)
	}
	if _, err := w.Write(raw); err != nil {
		_ = w.Close()
		return fmt.Errorf("omnpkg: write receipt file: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("omnpkg: sync receipt file: %w", err)
	}
	return nil
}

func (l receiptLog) read(name string) ([]string, error) {
	r, err := l.store.Open(name)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: open receipt file: %w", err)
	}
	defer r.Close()
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: read receipt file: %w", err)
	}
	var entries []string
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrReceiptChunkDamaged, name)
	}
	return entries, nil
}
