package omnpkg

import (
	"strings"
	"sync"
)

// Bundle-wide caps (spec-large-files-jobs.md "Caps", proposed numbers of
// Q-LJ-1 A; a change needs the G1 measurement and is one line here). The
// extraction, Verify and the manifest reader use them; format.go's
// MaxDecodedBytes stays only as the bound of the in-memory ReadPackage,
// which has no production caller (DLJ-7).
const (
	CapBundleBytes   int64 = 8 << 30   // bundle file: export result and upload body
	CapDecodedBytes  int64 = 32 << 30  // decoded stream, headers and padding included
	CapEntries             = 250000    // tar entries, manifest included (founder Q3 A, 3 Dec 18:27Z)
	CapManifestBytes int64 = 128 << 20 // manifest.json (CA ruling 36, option A, with the 250,000 entry cap)
)

// CapMemoryFileBytes is the per-file cap of a memory file (B5-08: the memory
// row of this table, M8: 1 MiB today), through the memory kind's
// KindInfo.MaxFileBytes.
const CapMemoryFileBytes int64 = 1 << 20

// CapMemorySummaryBytes is the cap of one end-of-chat summary on import. The
// app writes a summary without a byte limit of its own; the longest answer it
// can ask a model for is 16384 tokens (the top of recap_max_output_tokens),
// at 4 characters a token. A summary goes into the prompt whole, so a file
// may not bring a larger one.
const CapMemorySummaryBytes int64 = 64 << 10

// Values of details.limit used by the per-type rows (requested of the base
// contract: package_too_large gains limit "file" with details.type).
const (
	limitFile = "file"
)

// EntryCap is the per-file cap of one listed file: it may declare and yield
// at most MaxBytes; a refusal names Limit (and Type when Limit is "file").
type EntryCap struct {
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

// decodedCap is the cap of an entry no element of a registered kind lists:
// only the bundle-wide decoded cap bounds it (DLJ-8).
var decodedCap = EntryCap{MaxBytes: CapDecodedBytes, Limit: LimitDecoded}

// testKindCap is a test-only cap row (SetKindCapForTest).
type testKindCap struct {
	typ    string
	prefix string
	cap    EntryCap
}

var (
	testCapMu   sync.RWMutex
	testCapRows []testKindCap
)

// CapForElement is the per-file cap of a file listed by an element of type
// typ (spec-large-files-jobs.md DLJ-8, base S6 "Caps"): the kind's
// KindInfo.MaxFileBytes with limit "file" and the type; the landed agent
// files keep 1 MiB with limit agent_file (CA ruling 4, the named agent
// exception); an unregistered type has no per-file cap beyond the decoded
// stream's. caps.go has no prefix table: the cap follows the listing element.
func CapForElement(typ string) EntryCap {
	testCapMu.RLock()
	for _, r := range testCapRows {
		if r.typ == typ {
			testCapMu.RUnlock()
			return r.cap
		}
	}
	testCapMu.RUnlock()
	if typ == ElementTypeAgent {
		return EntryCap{MaxBytes: MaxAgentFileBytes, Limit: LimitAgentFile, Type: ElementTypeAgent}
	}
	if k, ok := KindOf(typ); ok {
		if mb := k.Info().MaxFileBytes; mb > 0 {
			return EntryCap{MaxBytes: mb, Limit: limitFile, Type: typ}
		}
	}
	return decodedCap
}

// capForPackagePath is the per-file cap a capture of pkgPath gets by default:
// the cap of the kind whose package prefix pkgPath extends (agents under
// AgentsPrefix), else the decoded cap. The export check applies the exact
// cap by listing element afterwards (DLJ-19).
func capForPackagePath(pkgPath string) EntryCap {
	best, bestLen := decodedCap, 0
	consider := func(prefix string, c EntryCap) {
		if prefix != "" && len(pkgPath) > len(prefix) && strings.HasPrefix(pkgPath, prefix) && len(prefix) > bestLen {
			best, bestLen = c, len(prefix)
		}
	}
	testCapMu.RLock()
	for _, r := range testCapRows {
		consider(r.prefix, r.cap)
	}
	testCapMu.RUnlock()
	consider(AgentsPrefix, CapForElement(ElementTypeAgent))
	for _, k := range Kinds() {
		info := k.Info()
		consider(info.Prefix, CapForElement(info.Type))
	}
	return best
}

// SetKindCapForTest adds a test-only kind cap: files listed by elements of
// type typ (and captures under prefix) get maxBytes with limit "file". It
// returns the function that removes the row again. Production code never
// calls it.
func SetKindCapForTest(typ, prefix string, maxBytes int64) (restore func()) {
	row := testKindCap{typ: typ, prefix: prefix, cap: EntryCap{MaxBytes: maxBytes, Limit: limitFile, Type: typ}}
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
