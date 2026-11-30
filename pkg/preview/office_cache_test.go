//go:build darwin || linux

package preview

// Epic #2034 landing 1 — the office-PDF cache, observed through the spec-named
// Service.ConvertOffice (spec §10 T-1, T-2, T-23; §4.3; FR-012; S-11, S-14,
// S-26; datasets D-16, D-22).
//
// The cache TYPE's name is the implementer's choice (§4.3 pins the file
// office_cache.go, the 64 MiB budget and the behaviour, not a symbol), so
// these tests drive the cache exclusively through the wrapper, whose every
// observable below is spec-derived:
//
//   - T-23 (KeyIsSourceHash): the drift fixture returns DIFFERENT PDF bytes
//     on every run of the same input, so a second open that (a) starts no new
//     conversion and (b) returns the first run's exact bytes can only be a
//     hit keyed on the SOURCE hash — an output-derived key can never hit
//     (addendum point 4; service.go's own page-cache documents the drift).
//   - T-2 (OverwideEntryNotStored): an output above the settled 64 MiB budget
//     (OPEN-1: fixed in code, no setting) must never be stored, so the second
//     open of the same source converts again.
//   - T-1 (PutGetEvictBudgetRespected): three ~30 MiB entries exercise
//     put/get/eviction/budget — the least-recently-used entry is evicted when
//     the budget would be exceeded, the retained pair stays within the
//     budget, and each retained entry still hits.
//
// RED reason: Service.ConvertOffice does not exist (the compile error names
// the spec-named symbol; see office_convert_test.go's header for the assumed
// container shape). The fake converter branches live in
// officeCacheFixtureProcess (this file) and are dispatched from
// fakeOfficeProcess through the package's own --headless init.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// officeCacheFixtureProcess is the fake-converter side of the officecache_*
// behavior branches. It runs inside the REAL launcher and confinement as the
// registered converter; pure Go sleeps and writes only, so it behaves the
// same confined and unconfined.
func officeCacheFixtureProcess(behavior string) int {
	var payload []byte
	// "officecache_slow<millis>" (gate fix, silent-failure finding 2): a
	// BOUNDED stall, then a conversion whose output DRIFTS — the first call
	// holds the single office slot for a fixed, test-chosen time and still
	// succeeds and caches, so the queued second call can only return its
	// bytes from the cache; a re-conversion (the bug under test) would both
	// start again (the hook's counter) and produce different bytes.
	if strings.HasPrefix(behavior, "officecache_slow") {
		ms, err := strconv.Atoi(strings.TrimPrefix(behavior, "officecache_slow"))
		if err != nil || ms <= 0 {
			return 80
		}
		time.Sleep(time.Duration(ms) * time.Millisecond)
		payload = officeCachePaddedPDF(fmt.Sprintf("slow-%d", time.Now().UnixNano()), 1<<10)
	} else {
		switch behavior {
		case "officecache_drift":
			// Different bytes on every run: the source-hash key's oracle.
			payload = officeCachePaddedPDF(fmt.Sprintf("drift-%d", time.Now().UnixNano()), 1<<10)
		case "officecache_big":
			// ~30 MiB: three fit the budget; a fourth evicts the oldest.
			payload = officeCachePaddedPDF("officecache-big", 30<<20)
		case "officecache_huge":
			// ~70 MiB: above the settled 64 MiB budget, so never stored.
			payload = officeCachePaddedPDF("officecache-huge", 70<<20)
		case "officecache_stall":
			// A pure Go stall, no child process: killed by the caller's deadline
			// or cancellation for the classification rows (office_convert_test.go).
			time.Sleep(30 * time.Second)
			return 0
		default:
			return 80
		}
	}
	if err := os.WriteFile(filepath.Join("out", "document.pdf"), payload, 0o600); err != nil {
		return 78
	}
	return 0
}

// officeCachePaddedPDF is a readable conversion output by the acceptance rule
// (starts with the PDF magic, regular, non-empty, within the output cap),
// padded to the requested size.
func officeCachePaddedPDF(label string, size int) []byte {
	head := []byte("%PDF-1.4\n%" + label + "\n")
	if size < len(head) {
		return head
	}
	out := make([]byte, size)
	copy(out, head)
	for i := len(head); i < size; i++ {
		out[i] = byte('0' + i%10)
	}
	return out
}

// officeCacheSource builds a distinct source payload; the cache keys on the
// source's SHA-256, so distinct sources are distinct keys.
func officeCacheSource(name string) []byte {
	return []byte("office-cache source " + name)
}

func TestOfficeCache_KeyIsSourceHash(t *testing.T) {
	// The hook seam fires only on a confined start (confine.go::observedBy
	// returns early when no policy is active), so the test must run confined:
	// on Linux inside the freshly primed child, on darwin in-process.
	if !primeKernelSandbox(t) {
		return
	}
	svc := officeConvertService(t)
	starts := officeHookBehavior(t, "officecache_drift")

	source := officeCacheSource("drift")

	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()
	first, err := svc.ConvertOffice(ctx, nil, source, ".docx")
	require.NoError(t, err)
	require.Equal(t, int64(1), starts.Load(), "instrument: the first open converted")

	second, err := svc.ConvertOffice(ctx, nil, source, ".docx")
	require.NoError(t, err)
	require.Equal(t, int64(1), starts.Load(),
		"the second open of the same SOURCE must be a cache hit even though the converted output differs between runs (FR-012, addendum point 4)")
	require.Equal(t, first.PDF, second.PDF,
		"the hit returns the first run's exact bytes — impossible for an output-derived key against a drifting converter (S-26)")
}

func TestOfficeCache_OverwideEntryNotStored(t *testing.T) {
	if !primeKernelSandbox(t) {
		return
	}
	svc := officeConvertService(t)
	starts := officeHookBehavior(t, "officecache_huge")

	source := officeCacheSource("huge")

	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()
	first, err := svc.ConvertOffice(ctx, nil, source, ".docx")
	require.NoError(t, err)
	require.Greater(t, len(first.PDF), 64<<20, "instrument: the fixture output really exceeds the 64 MiB budget")

	second, err := svc.ConvertOffice(ctx, nil, source, ".docx")
	require.NoError(t, err)
	require.Equal(t, int64(2), starts.Load(),
		"an entry larger than the budget is never stored — the second open converts again (S-14, §4.3)")
	require.True(t, bytes.Equal(first.PDF, second.PDF), "instrument: the same fixture output, freshly converted")
}

func TestOfficeCache_PutGetEvictBudgetRespected(t *testing.T) {
	if !primeKernelSandbox(t) {
		return
	}
	svc := officeConvertService(t)
	starts := officeHookBehavior(t, "officecache_big")

	a := officeCacheSource("A")
	b := officeCacheSource("B")
	c := officeCacheSource("C")

	ctx, cancel := context.WithTimeout(context.Background(), 2*CallTimeout)
	defer cancel()

	firstA, err := svc.ConvertOffice(ctx, nil, a, ".docx")
	require.NoError(t, err)
	firstB, err := svc.ConvertOffice(ctx, nil, b, ".docx")
	require.NoError(t, err)
	require.Equal(t, int64(2), starts.Load())

	// The third entry exceeds the budget when added to the two held ones: the
	// LEAST-RECENTLY-USED entry (A) must be evicted, not the newest.
	firstC, err := svc.ConvertOffice(ctx, nil, c, ".docx")
	require.NoError(t, err)
	require.Equal(t, int64(3), starts.Load())

	// B was still resident (only A was evicted to make room): a hit.
	againB, err := svc.ConvertOffice(ctx, nil, b, ".docx")
	require.NoError(t, err)
	require.Equal(t, int64(3), starts.Load(),
		"B must survive the eviction that made room for C (LRU order, D-16)")
	require.Equal(t, firstB.PDF, againB.PDF, "the retained entry serves its cached bytes")

	// A was the evicted entry: a fresh conversion.
	againA, err := svc.ConvertOffice(ctx, nil, a, ".docx")
	require.NoError(t, err)
	require.Equal(t, int64(4), starts.Load(),
		"the evicted entry converts anew — the budget is held by dropping the LRU entry (S-14)")
	require.Equal(t, firstA.PDF, againA.PDF, "the fixture output is deterministic, so the fresh conversion matches")

	// A's re-entry had evicted C — once B's hit moved B ahead of it, C was the
	// least-recently-used entry — so C converts anew here. Storing C again
	// exceeds the budget once more, and the entry now unused longest is B
	// (untouched since its hit two steps ago), so B is evicted in turn: the
	// budget stays held at every point.
	againC, err := svc.ConvertOffice(ctx, nil, c, ".docx")
	require.NoError(t, err)
	require.Equal(t, int64(5), starts.Load(),
		"C was the LRU victim of A's re-entry, so it converts anew; its re-entry in turn evicts B, the least-recently-used entry (D-16)")

	// B was the LRU victim of C's re-entry: a fresh conversion. The bytes
	// still match, because the fixture output is deterministic.
	thirdB, err := svc.ConvertOffice(ctx, nil, b, ".docx")
	require.NoError(t, err)
	require.Equal(t, int64(6), starts.Load(),
		"B was the least-recently-used entry when C was re-stored, so B converts anew (D-16's eviction rule)")
	require.Equal(t, firstB.PDF, thirdB.PDF, "the fixture output is deterministic, so the fresh conversion matches")
	require.Equal(t, firstC.PDF, againC.PDF, "instrument: the refetched entry's conversion is byte-identical")

	// B's re-entry evicted A, the entry unused longest: the retained pair is
	// (B, C), and each retained entry still hits — the least-recently-used
	// rule held at every step of the trace (US-3.4, S-14, D-16).
	thirdC, err := svc.ConvertOffice(ctx, nil, c, ".docx")
	require.NoError(t, err)
	require.Equal(t, int64(6), starts.Load(),
		"C stayed resident through B's re-entry: the retained pair is the most-recently-used pair and every retained entry still hits (D-16)")
	require.Equal(t, firstC.PDF, thirdC.PDF)
}
