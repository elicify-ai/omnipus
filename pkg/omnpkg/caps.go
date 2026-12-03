package omnpkg

import (
	"strings"
	"sync"
)

// Bundle-wide caps (spec-large-files-jobs.md "Caps", proposed numbers of
// Q-LJ-1 A; a change needs the G1 measurement and is one line here). The
// format.go constants of the same limits stay until the reader moves to this
// table (BE2, after INTERFACE DONE); BE1 then deletes them once.
const (
	CapBundleBytes   int64 = 8 << 30  // bundle file: export result and upload body
	CapDecodedBytes  int64 = 32 << 30 // decoded stream, headers and padding included
	CapEntries             = 50000    // tar entries, manifest included
	CapManifestBytes int64 = 32 << 20 // manifest.json
)

// Values of details.limit used by the per-type rows (requested of the base
// contract: package_too_large gains limit "file" with details.type).
const (
	limitFile = "file"
)

// EntryCap is one row of the per-entry cap table: entries under Prefix may
// declare and yield at most MaxBytes; a refusal names Limit (and Type when
// Limit is "file").
type EntryCap struct {
	Prefix   string
	MaxBytes int64
	Limit    string
	Type     string
}

// refusal is the package_too_large error for an entry over this cap.
func (c EntryCap) refusal() *PackageError {
	if c.Limit == limitFile {
		return newErr(CodePackageTooLarge, "limit", c.Limit, "type", c.Type)
	}
	return tooLarge(c.Limit)
}

// capRows returns the registered per-type rows. Until the item interface
// exists (INTERFACE DONE) only the landed agent row is registered; afterwards
// each kind's KindInfo{Prefix, MaxFileBytes, Type} becomes a row here, so the
// reader never names a kind (CA F2).
var capRows = func() []EntryCap {
	return []EntryCap{{Prefix: AgentsPrefix, MaxBytes: MaxAgentFileBytes, Limit: LimitAgentFile, Type: ElementTypeAgent}}
}

var (
	testCapMu   sync.RWMutex
	testCapRows []EntryCap
)

// EntryCapFor returns the cap for an entry named name: the row with the
// longest prefix that name extends (a name equal to the prefix matches no
// row), else the decoded-stream cap, which no single entry can pass.
func EntryCapFor(name string) EntryCap {
	best := EntryCap{MaxBytes: CapDecodedBytes, Limit: LimitDecoded}
	testCapMu.RLock()
	rows := append(capRows(), testCapRows...)
	testCapMu.RUnlock()
	for _, r := range rows {
		if len(name) > len(r.Prefix) && strings.HasPrefix(name, r.Prefix) && len(r.Prefix) > len(best.Prefix) {
			best = r
		}
	}
	return best
}

// SetEntryCapForTest adds a temporary per-type row (limit "file") for tests
// (DLJ-3's lj_blob type) and returns the function that removes it again.
// Production code never calls it.
func SetEntryCapForTest(prefix string, maxBytes int64, typ string) (restore func()) {
	row := EntryCap{Prefix: prefix, MaxBytes: maxBytes, Limit: limitFile, Type: typ}
	testCapMu.Lock()
	testCapRows = append(testCapRows, row)
	testCapMu.Unlock()
	return func() {
		testCapMu.Lock()
		defer testCapMu.Unlock()
		for i, r := range testCapRows {
			if r == row {
				testCapRows = append(testCapRows[:i:i], testCapRows[i+1:]...)
				return
			}
		}
	}
}

// Capture memory rule (base S6 GBR2-07, spec-large-files-jobs.md DLJ-3 and
// LJ2-04): a capture of at most CaptureMemoryFileMax bytes stays in memory
// only while the run's in-memory captures total at most CaptureMemoryBudget;
// every other capture goes to the run's private store.
const (
	CaptureMemoryFileMax = 1 << 20
	CaptureMemoryBudget  = 8 << 20
)

// Named limit L-V of person undo (base r7 U2f, CA 14:38Z): a part list over
// UndoPartsPerItem parts for one item, or UndoPartsPerImport for the whole
// import, is not removed; the rest is kept and listed. One constant each.
const (
	UndoPartsPerItem   = 5000
	UndoPartsPerImport = 20000
)
