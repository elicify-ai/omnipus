package omnpkg

// large_export_ledger_internal_test.go — the disk ledger on the export side
// (spec-large-files-jobs.md r3 DLJ-20 phases 3 and 4, LJ-36, LJ2-08,
// LJ-S-09c). The review and the export open one capture reservation per run
// with size_estimate_bytes before any capture; before each capture written to
// the private store the sink calls Ensure(claimed + that file's size), so a
// file draws from the estimate and only the part beyond it is a new promise;
// every spilled byte is a counted write. Packing reserves payload bytes plus
// tar overhead before the first bundle byte, after the capture reservation is
// released, and counts what it writes. Every reservation is released when the
// run ends. Internal: it reuses the export capture world (ecWorld) and the
// disk-like free-space seam (suFreeOnDisk).

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// elSpill is the size of the first capture of an ecWorld(t, 10,
// MaxAgentFileBytes) review that goes to the private store: eight SOUL.md
// files of 1 MiB fill the 8 MiB memory budget, so the ninth SOUL.md is the
// first spill. Every capture after it spills too (the budget is full), small
// ones included; elSpills measures them.
const elSpill = int64(MaxAgentFileBytes)

// elSpills runs the review of an ecWorld(t, 10, MaxAgentFileBytes) world
// without a ledger and returns the sizes of the captures it wrote to the
// private store, in the order the sink wrote them (capture-1, capture-2, …).
func elSpills(t *testing.T) []int64 {
	t.Helper()
	h, src, ids := ecWorld(t, 10, MaxAgentFileBytes)
	dir := t.TempDir()
	_, err := ReviewDigest(context.Background(), h, src, Selection{AgentIDs: ids}, dir)
	require.NoError(t, err)
	var sizes []int64
	for i := 1; ; i++ {
		fi, err := os.Stat(filepath.Join(dir, ExportPrivateDir, "capture-"+strconv.Itoa(i)))
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		require.NoError(t, err)
		sizes = append(sizes, fi.Size())
	}
	require.Len(t, sizes, len(elPrivateFiles(t, dir)), "the private store holds only capture-N files")
	require.GreaterOrEqual(t, len(sizes), 2)
	require.Equal(t, elSpill, sizes[0], "the first spill is the ninth SOUL.md")
	return sizes
}

// elCountingFree sets a constant free space and counts the admissions.
func elCountingFree(t *testing.T, free int64) func() int {
	t.Helper()
	var mu sync.Mutex
	n := 0
	t.Cleanup(SetFreeBytesForTest(func(string) (int64, error) {
		mu.Lock()
		defer mu.Unlock()
		n++
		return free, nil
	}))
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		return n
	}
}

// elPrivateFiles lists the regular files left under dir/private.
func elPrivateFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(filepath.Join(dir, ExportPrivateDir), func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			out = append(out, p)
		}
		return nil
	})
	require.NoError(t, err)
	return out
}

func TestLJExportLedgerCaptures(t *testing.T) {
	ctx := context.Background()

	t.Run("the_review_reserves_the_estimate_before_any_capture", func(t *testing.T) {
		h, src, ids := ecWorld(t, 10, MaxAgentFileBytes)
		const estimate = 3 << 30
		elCountingFree(t, estimate+LedgerMarginBytes-1)
		led := NewDiskLedger(t.TempDir())
		dir := t.TempDir()
		_, err := ReviewDigestOpts(ctx, h, src, Selection{AgentIDs: ids}, dir, ReviewOptions{Ledger: led, SizeEstimate: estimate})
		suCode(t, err, CodeInsufficientDisk, "needed_bytes", strconv.FormatInt(estimate+LedgerMarginBytes, 10))
		require.Empty(t, elPrivateFiles(t, dir), "nothing captured before the admission")
		require.Zero(t, led.Reserved())
	})

	t.Run("spilled_captures_draw_from_the_estimate", func(t *testing.T) {
		// The estimate covers every spill: the run makes one admission.
		spills := elSpills(t)
		var total int64
		extensions := 0
		for _, n := range spills {
			total += n
			if n > 0 {
				extensions++ // an empty spill claims nothing
			}
		}
		h, src, ids := ecWorld(t, 10, MaxAgentFileBytes)
		admissions := elCountingFree(t, 1<<40)
		led := NewDiskLedger(t.TempDir())
		_, err := ReviewDigestOpts(ctx, h, src, Selection{AgentIDs: ids}, t.TempDir(), ReviewOptions{Ledger: led, SizeEstimate: total})
		require.NoError(t, err)
		require.Equal(t, 1, admissions(), "every spill draws from the estimate")
		require.Zero(t, led.Reserved(), "released when the review ends")

		// Without an estimate each non-empty spill extends the reservation once.
		h, src, ids = ecWorld(t, 10, MaxAgentFileBytes)
		admissions = elCountingFree(t, 1<<40)
		_, err = ReviewDigestOpts(ctx, h, src, Selection{AgentIDs: ids}, t.TempDir(), ReviewOptions{Ledger: led})
		require.NoError(t, err)
		require.Equal(t, 1+extensions, admissions(), "the run's reservation plus one extension per spilled capture")
		require.Zero(t, led.Reserved())

		// An estimate one byte short of the spills: exactly one extension
		// (the last non-empty spill's shortfall).
		h, src, ids = ecWorld(t, 10, MaxAgentFileBytes)
		admissions = elCountingFree(t, 1<<40)
		_, err = ReviewDigestOpts(ctx, h, src, Selection{AgentIDs: ids}, t.TempDir(), ReviewOptions{Ledger: led, SizeEstimate: total - 1})
		require.NoError(t, err)
		require.Equal(t, 2, admissions(), "only the part beyond the estimate is a new admission")
		require.Zero(t, led.Reserved())
	})

	t.Run("a_spill_is_admitted_before_its_first_byte", func(t *testing.T) {
		// No estimate; room for the margin and one byte less than the first
		// spill: refused with nothing written to the private store.
		h, src, ids := ecWorld(t, 10, MaxAgentFileBytes)
		dir := t.TempDir()
		suFreeOnDisk(t, LedgerMarginBytes+elSpill-1, dir)
		led := NewDiskLedger(t.TempDir())
		_, err := ReviewDigestOpts(ctx, h, src, Selection{AgentIDs: ids}, dir, ReviewOptions{Ledger: led})
		suCode(t, err, CodeInsufficientDisk, "needed_bytes", strconv.FormatInt(elSpill+LedgerMarginBytes, 10))
		require.Empty(t, elPrivateFiles(t, dir), "no byte of the refused capture is written")
		require.Zero(t, led.Reserved())
	})

	t.Run("spilled_bytes_are_counted_writes_exact_boundary", func(t *testing.T) {
		// Room for the margin and every spill exactly: each spill's extension
		// sees the earlier spills' bytes out of the free space and nothing
		// outstanding for them. One byte less refuses the last non-empty
		// spill, with that spill's size + margin needed and one byte less
		// free.
		spills := elSpills(t)
		var total, last int64
		for _, n := range spills {
			total += n
			if n > 0 {
				last = n
			}
		}
		for _, c := range []struct {
			name   string
			budget int64
			ok     bool
		}{
			{"exact", LedgerMarginBytes + total, true},
			{"one_byte_short", LedgerMarginBytes + total - 1, false},
		} {
			t.Run(c.name, func(t *testing.T) {
				h, src, ids := ecWorld(t, 10, MaxAgentFileBytes)
				dir := t.TempDir()
				suFreeOnDisk(t, c.budget, dir)
				led := NewDiskLedger(t.TempDir())
				_, err := ReviewDigestOpts(ctx, h, src, Selection{AgentIDs: ids}, dir, ReviewOptions{Ledger: led})
				if c.ok {
					require.NoError(t, err)
				} else {
					suCode(t, err, CodeInsufficientDisk, "needed_bytes", strconv.FormatInt(last+LedgerMarginBytes, 10),
						"free_bytes", strconv.FormatInt(last-1+LedgerMarginBytes, 10))
				}
				require.Zero(t, led.Reserved())
			})
		}
	})

	t.Run("no_ledger_no_admission", func(t *testing.T) {
		// The CLI path and the landed tests pass no ledger: nothing is admitted.
		h, src, ids := ecWorld(t, 10, MaxAgentFileBytes)
		admissions := elCountingFree(t, 0)
		_, err := ReviewDigest(ctx, h, src, Selection{AgentIDs: ids}, t.TempDir())
		require.NoError(t, err)
		require.Zero(t, admissions())
	})
}

func TestLJExportLedgerPacking(t *testing.T) {
	ctx := context.Background()

	t.Run("packing_is_admitted_before_the_first_bundle_byte", func(t *testing.T) {
		// Captures in memory only (two SOUL.md of 100 bytes); the free space
		// is the margin plus the payload, less than payload plus tar
		// overhead: refused with no part file and no bundle.
		h, src, ids := ecWorld(t, 2, 100)
		elCountingFree(t, LedgerMarginBytes+200)
		led := NewDiskLedger(t.TempDir())
		dir := t.TempDir()
		_, err := ExportToFile(ctx, h, src, Selection{AgentIDs: ids}, dir, ExportOptions{Ledger: led})
		suCode(t, err, CodeInsufficientDisk)
		require.Empty(t, efDirEntries(t, dir), "no part file, no bundle")
		require.Zero(t, led.Reserved())
	})

	t.Run("the_capture_reservation_is_released_before_packing", func(t *testing.T) {
		// The estimate (4 GiB) is admitted exactly; if it were still held
		// when packing asks, nothing would be left for the bundle.
		h, src, ids := ecWorld(t, 2, 100)
		const estimate = 4 << 30
		admissions := elCountingFree(t, estimate+LedgerMarginBytes)
		led := NewDiskLedger(t.TempDir())
		got, err := ExportToFile(ctx, h, src, Selection{AgentIDs: ids}, t.TempDir(), ExportOptions{Ledger: led, SizeEstimate: estimate})
		require.NoError(t, err)
		require.FileExists(t, got.Path)
		require.Equal(t, 2, admissions(), "one capture reservation and one packing reservation")
		require.Zero(t, led.Reserved(), "everything released when the export ends")
	})

	t.Run("a_refused_export_releases_its_reservations", func(t *testing.T) {
		h, src, ids := ecWorld(t, 2, 100)
		elCountingFree(t, 1<<40)
		led := NewDiskLedger(t.TempDir())
		_, err := ExportToFile(ctx, h, src, Selection{AgentIDs: ids}, t.TempDir(), ExportOptions{Ledger: led, SizeEstimate: 1 << 20, PlanDigest: "not-the-digest"})
		suCode(t, err, CodePlanStale)
		require.Zero(t, led.Reserved())
	})
}

// TestLJPackBoundCoversTheBundle: the packing reservation is an upper bound
// of the bundle actually written, for incompressible content and many
// files, and every byte written is a counted write on it.
func TestLJPackBoundCoversTheBundle(t *testing.T) {
	ctx := context.Background()
	h, src, ids := ecWorld(t, 12, MaxAgentFileBytes)
	for i, id := range ids {
		noise := make([]byte, MaxAgentFileBytes-i)
		_, err := io.ReadFull(rand.Reader, noise)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(src.homes[id], AgentSoulName), noise, 0o600))
	}
	dir := t.TempDir()
	c, rs, end, err := runExportCapture(ctx, h, src, Selection{AgentIDs: ids}, dir, RunOpExport, captureLedger{})
	require.NoError(t, err)
	defer func() { require.NoError(t, end()) }()

	bound, err := packBound(c.elements)
	require.NoError(t, err)
	var payload int64
	for _, el := range c.elements {
		for _, f := range el.Files {
			payload += f.Size
		}
	}
	require.Greater(t, bound, payload, "the bound includes tar overhead")

	elCountingFree(t, 1<<40)
	led := NewDiskLedger(t.TempDir())
	res, err := led.Reserve(bound)
	require.NoError(t, err)
	header := bundleHeader{scope: rs.Scope, selection: manifestSelection(rs, Selection{AgentIDs: ids}, c.agentIDs), leftOut: c.leftOut, needs: c.needs}
	size, _, err := writeBundleFile(filepath.Join(dir, ExportPartName), header, c.elements, res)
	require.NoError(t, err)
	require.LessOrEqual(t, size, bound, "the bundle fits the packing reservation")
	require.Equal(t, bound-size, res.Outstanding(), "every bundle byte is a counted write")
	require.NoError(t, res.Release(nil))
}
