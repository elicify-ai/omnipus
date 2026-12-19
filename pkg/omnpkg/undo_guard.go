package omnpkg

// undo_guard.go — the person-undo parts, marks and guard (epic #1094 landing
// 1, base S8 U2a, U2f; interface items I37, I38). One rule, one function:
// every kind and every cleaner compares the live parts of its store with
// CheckUndoParts inside the store's own lock, then marks, then makes the
// destructive call, in one hold.

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// UndoParts maps a footprint part ("store:key", for example
// "memory:<owner>/<file>", "ws:record", "task:<id>") to its hash (U2f). A file
// tree below an owner is one part per top-level entry, hashed as a tree.
type UndoParts map[string]string

// UndoMarks maps a part to the end hashes the guard wrote for it before a
// destructive call (U2f): UndoEndAbsent for a removal, the before-image's
// hash for a restore. A chain of restores keeps every end hash.
type UndoMarks map[string][]string

// UndoEndAbsent is the end hash of a part a call removes.
const UndoEndAbsent = ""

// Named limit L-V (CA 14:38Z): a part list over either cap cannot prove the
// undo's own progress, so the item (or the rest of it) is kept and listed
// with UndoKeptTooManyParts. One constant each.
const (
	MaxUndoPartsPerItem   = 5000
	MaxUndoPartsPerImport = 20000
)

// Why person undo kept an item (JournalItem.KeptReason; the result's
// kept_items[].reason, base S8 U2e and P2).
const (
	UndoKeptChangedSinceImport = "changed_since_import"     // changed after the import (decide pass)
	UndoKeptChangedDuringUndo  = "changed_during_undo"      // ErrChangedSinceApproval at act time (U2c)
	UndoKeptHoldsChangedItem   = "holds_changed_item"       // an owner that holds a kept item (containment, U2c)
	UndoKeptFinalStateMissing  = "final_state_not_recorded" // no Baseline was written (U2g)
	UndoKeptRemovalInterrupted = "removal_interrupted"      // a half-removed item: the rest is kept (U2c, L-V)
	UndoKeptTooManyParts       = "too_many_parts"           // over MaxUndoPartsPerItem or MaxUndoPartsPerImport (L-V)
	UndoKeptNoChangeChecker    = "no_change_check"          // the kind cannot check changes, so it is never destroyed (I30)
	UndoKeptUnverifiedItem     = "unverified_item"          // left in applying without a marker (P2, L-O, Q-BASE-E)
)

// UnverifiedItemLine is the result line for an item kept as unverified
// (P2, Q-BASE-E A, CA 14:38Z): a replace or in-place merge left in applying
// is kept, not restored, and the result says so plainly.
const UnverifiedItemLine = "Kept as it is: the import may have changed it, so it may now be the imported version."

// ErrChangedSinceApproval is returned by the guard when a part differs from
// what the decide pass approved (I38). Nothing was removed. Use errors.Is; the
// error is a *PartChangedError naming the part.
var ErrChangedSinceApproval = errors.New("omnpkg: changed since the undo was approved")

// PartChangedError names the part that differs (I38).
type PartChangedError struct {
	Part string
}

func (e *PartChangedError) Error() string {
	return fmt.Sprintf("%v: %s", ErrChangedSinceApproval, e.Part)
}

// Is makes errors.Is(err, ErrChangedSinceApproval) true.
func (e *PartChangedError) Is(target error) bool { return target == ErrChangedSinceApproval }

// UndoGuard is what a kind's Undo (through RunContext.Guard) and an
// OwnedCleaner (as an argument) receive under UndoPerson (I38). Inside the
// lock of the store it changes, in one hold, the kind (1) checks the live
// parts with CheckUndoParts(Approved, Marks, live, scope), (2) calls Mark for
// exactly the parts the next call changes (a failed Mark means nothing is
// removed and the undo stops as rollback_incomplete), (3) makes the call.
type UndoGuard struct {
	Approved UndoParts
	Marks    UndoMarks
	// Mark persists, synced, the end hash of each part the next call changes
	// (UndoEndAbsent for a removal) into the journal's UndoMarks.
	Mark func(ends map[string]string) error
}

// CheckUndoParts is the one comparison of person undo (U2f). For every part
// in scope (an entry matches a part exactly, or as a prefix when it ends in
// "/" or ":"; a nil scope means every part):
//   - an unmarked part that was approved must be live with its approved hash;
//   - an unmarked part that was not approved must not be live (it was created
//     later);
//   - a marked part may be absent, live with its approved hash, or live with
//     any end hash marked for it.
//
// Anything else returns a *PartChangedError (errors.Is ErrChangedSinceApproval)
// naming the first such part in sorted order.
func CheckUndoParts(approved UndoParts, marks UndoMarks, live UndoParts, scope []string) error {
	parts := map[string]bool{}
	for p := range approved {
		parts[p] = true
	}
	for p := range marks {
		parts[p] = true
	}
	for p := range live {
		parts[p] = true
	}
	names := make([]string, 0, len(parts))
	for p := range parts {
		if inUndoScope(p, scope) {
			names = append(names, p)
		}
	}
	sort.Strings(names)
	for _, p := range names {
		want, wasApproved := approved[p]
		got, isLive := live[p]
		ends, isMarked := marks[p]
		switch {
		case isMarked:
			if !isLive || (wasApproved && got == want) || containsHash(ends, got) {
				continue
			}
		case wasApproved:
			if isLive && got == want {
				continue
			}
		default:
			if !isLive {
				continue
			}
		}
		return &PartChangedError{Part: p}
	}
	return nil
}

func inUndoScope(part string, scope []string) bool {
	if scope == nil {
		return true
	}
	for _, s := range scope {
		if part == s {
			return true
		}
		if (strings.HasSuffix(s, "/") || strings.HasSuffix(s, ":")) && strings.HasPrefix(part, s) {
			return true
		}
	}
	return false
}

func containsHash(ends []string, h string) bool {
	for _, e := range ends {
		if e != UndoEndAbsent && e == h {
			return true
		}
	}
	return false
}
