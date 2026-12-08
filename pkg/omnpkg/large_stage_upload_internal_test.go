package omnpkg

// large_stage_upload_internal_test.go — StageUpload (large files LJ-13,
// DLJ-6, DLJ-20, LJ-12, LJ-19): the declared-length cap and the ledger
// reservation before the first byte, the copy, the package-operation slot
// before the extraction, the manifest-total reservation, and the same
// checks as Verify. Internal: it lowers uploadBodyCap (a test-only seam; the
// production value stays CapBundleBytes) and swaps the kind registry.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// suBundle exports agents a00 and a01 (SOUL.md of 100 bytes each) and
// returns the bundle's bytes and its manifest's file total.
func suBundle(t *testing.T) ([]byte, int64) {
	t.Helper()
	h, src, ids := ecWorld(t, 2, 100)
	got, err := ExportToFile(context.Background(), h, src, Selection{AgentIDs: ids}, t.TempDir(), ExportOptions{})
	require.NoError(t, err)
	raw, err := os.ReadFile(got.Path)
	require.NoError(t, err)
	m, err := ReadManifest(bytes.NewReader(raw))
	require.NoError(t, err)
	total, err := manifestTotal(m)
	require.NoError(t, err)
	return raw, total
}

// suFree sets the free space every admission reads and counts the reads.
func suFree(t *testing.T, free int64) *atomic.Int64 {
	t.Helper()
	var calls atomic.Int64
	t.Cleanup(SetFreeBytesForTest(func(string) (int64, error) {
		calls.Add(1)
		return free, nil
	}))
	return &calls
}

// suFreeOnDisk sets the free space to budget minus the bytes of the regular
// files under dir, read fresh at every admission like a real disk.
func suFreeOnDisk(t *testing.T, budget int64, dir string) {
	t.Helper()
	t.Cleanup(SetFreeBytesForTest(func(string) (int64, error) {
		var used int64
		err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			used += info.Size()
			return nil
		})
		return budget - used, err
	}))
}

func suCode(t *testing.T, err error, code string, kv ...string) {
	t.Helper()
	require.Error(t, err)
	var pe *PackageError
	require.True(t, errors.As(err, &pe), "want a PackageError, got %v", err)
	require.Equal(t, code, pe.Code, "got %v", err)
	for i := 0; i+1 < len(kv); i += 2 {
		require.Equal(t, kv[i+1], pe.Detail[kv[i]], "details.%s", kv[i])
	}
}

func TestLJStageUpload(t *testing.T) {
	ctx := context.Background()

	t.Run("a_valid_bundle_is_copied_unpacked_and_checked", func(t *testing.T) {
		raw, _ := suBundle(t)
		suFree(t, 1<<40)
		led := NewDiskLedger(t.TempDir())
		dir := t.TempDir()
		up, err := StageUpload(ctx, bytes.NewReader(raw), dir, StageOptions{ContentLength: int64(len(raw)), Ledger: led})
		require.NoError(t, err)
		require.Equal(t, filepath.Join(dir, StagedPackageName), up.PackagePath)
		require.Equal(t, filepath.Join(dir, StagedPayloadDir), up.PayloadDir)
		copied, err := os.ReadFile(up.PackagePath)
		require.NoError(t, err)
		require.Equal(t, raw, copied, "the body is copied as sent")
		st, err := os.Stat(up.PackagePath)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), st.Mode().Perm())
		require.Len(t, AgentElements(up.Manifest), 2)
		for _, id := range []string{"a00", "a01"} {
			require.Contains(t, up.Written, agentSoulPath(id))
			_, err := os.Stat(filepath.Join(up.PayloadDir, filepath.FromSlash(agentSoulPath(id))))
			require.NoError(t, err)
		}
		require.Zero(t, led.Reserved(), "the reservation is released when the upload is staged")
	})

	t.Run("declared_length_over_the_cap_is_refused_before_the_ledger_and_the_first_byte", func(t *testing.T) {
		calls := suFree(t, 1<<40)
		dir := t.TempDir()
		body := &suCountingReader{r: bytes.NewReader([]byte("x"))}
		_, err := StageUpload(ctx, body, dir, StageOptions{ContentLength: CapBundleBytes + 1, Ledger: NewDiskLedger(t.TempDir())})
		suCode(t, err, CodePackageTooLarge, "limit", "bundle", "limit_bytes", strconv.FormatInt(CapBundleBytes, 10))
		require.Zero(t, calls.Load(), "no ledger admission")
		require.Zero(t, body.n, "no byte read")
		require.Empty(t, efDirEntries(t, dir))
	})

	t.Run("ledger_refusal_copies_nothing", func(t *testing.T) {
		raw, _ := suBundle(t)
		// One byte short of the declared length plus the margin.
		suFree(t, int64(len(raw))+LedgerMarginBytes-1)
		dir := t.TempDir()
		body := &suCountingReader{r: bytes.NewReader(raw)}
		_, err := StageUpload(ctx, body, dir, StageOptions{ContentLength: int64(len(raw)), Ledger: NewDiskLedger(t.TempDir())})
		suCode(t, err, codeInsufficientDisk)
		require.Zero(t, body.n, "no byte read")
		require.Empty(t, efDirEntries(t, dir))
	})

	t.Run("no_declared_length_reserves_the_bundle_cap", func(t *testing.T) {
		raw, _ := suBundle(t)
		suFree(t, CapBundleBytes+LedgerMarginBytes-1)
		_, err := StageUpload(ctx, bytes.NewReader(raw), t.TempDir(), StageOptions{ContentLength: -1, Ledger: NewDiskLedger(t.TempDir())})
		suCode(t, err, codeInsufficientDisk)
		// The same free space admits the declared (small) length.
		led := NewDiskLedger(t.TempDir())
		_, err = StageUpload(ctx, bytes.NewReader(raw), t.TempDir(), StageOptions{ContentLength: int64(len(raw)), Ledger: led})
		require.NoError(t, err)
	})

	t.Run("a_body_longer_than_the_cap_is_refused", func(t *testing.T) {
		prev := uploadBodyCap
		uploadBodyCap = 1000
		t.Cleanup(func() { uploadBodyCap = prev })
		suFree(t, 1<<40)
		led := NewDiskLedger(t.TempDir())
		_, err := StageUpload(ctx, bytes.NewReader(make([]byte, 1001)), t.TempDir(), StageOptions{ContentLength: -1, Ledger: led})
		suCode(t, err, CodePackageTooLarge, "limit", "bundle", "limit_bytes", "1000")
		require.Zero(t, led.Reserved(), "released on a refusal")
		// Exactly the cap is copied and then checked (not a package).
		_, err = StageUpload(ctx, bytes.NewReader(make([]byte, 1000)), t.TempDir(), StageOptions{ContentLength: -1, Ledger: led})
		require.Error(t, err)
		require.NotEqual(t, CodePackageTooLarge, CodeOf(err), "a body of exactly the cap passes the cap")
	})

	t.Run("the_manifest_total_is_reserved_before_unpacking", func(t *testing.T) {
		raw, total := suBundle(t)
		require.Positive(t, total)
		n := int64(len(raw))
		// The free space is a disk's: the budget minus what the upload has
		// written, so the copied body is out of it when the extraction asks
		// (DLJ-20 r3: the body's counted write leaves nothing outstanding).
		dir := t.TempDir()
		suFreeOnDisk(t, n+total+LedgerMarginBytes-1, dir)
		_, err := StageUpload(ctx, bytes.NewReader(raw), dir, StageOptions{ContentLength: n, Ledger: NewDiskLedger(t.TempDir())})
		suCode(t, err, codeInsufficientDisk)
		ents, err := os.ReadDir(filepath.Join(dir, StagedPayloadDir))
		require.NoError(t, err)
		require.Empty(t, ents, "nothing unpacked")

		dir = t.TempDir()
		suFreeOnDisk(t, n+total+LedgerMarginBytes, dir)
		_, err = StageUpload(ctx, bytes.NewReader(raw), dir, StageOptions{ContentLength: n, Ledger: NewDiskLedger(t.TempDir())})
		require.NoError(t, err)
	})

	t.Run("the_extraction_waits_for_the_package_operation_slot", func(t *testing.T) {
		raw, _ := suBundle(t)
		suFree(t, 1<<40)
		release, err := AcquirePackageOp(ctx)
		require.NoError(t, err)
		dir := t.TempDir()
		done := make(chan error, 1)
		go func() {
			_, serr := StageUpload(ctx, bytes.NewReader(raw), dir, StageOptions{ContentLength: int64(len(raw)), Ledger: NewDiskLedger(t.TempDir())})
			done <- serr
		}()
		require.Eventually(t, func() bool {
			b, rerr := os.ReadFile(filepath.Join(dir, StagedPackageName))
			return rerr == nil && len(b) == len(raw)
		}, 10*time.Second, 10*time.Millisecond, "the body is copied while the slot is busy")
		select {
		case serr := <-done:
			release()
			t.Fatalf("the upload finished while another operation held the slot (err %v)", serr)
		case <-time.After(200 * time.Millisecond):
		}
		_, err = os.Stat(filepath.Join(dir, StagedPayloadDir))
		require.ErrorIs(t, err, os.ErrNotExist, "nothing unpacked while waiting")
		release()
		select {
		case serr := <-done:
			require.NoError(t, serr)
		case <-time.After(10 * time.Second):
			t.Fatal("the upload never took the freed slot")
		}
	})

	t.Run("a_context_ended_while_waiting_stops_with_nothing_unpacked", func(t *testing.T) {
		raw, _ := suBundle(t)
		suFree(t, 1<<40)
		release, err := AcquirePackageOp(ctx)
		require.NoError(t, err)
		defer release()
		cctx, cancel := context.WithCancel(ctx)
		led := NewDiskLedger(t.TempDir())
		dir := t.TempDir()
		done := make(chan error, 1)
		go func() {
			_, serr := StageUpload(cctx, bytes.NewReader(raw), dir, StageOptions{ContentLength: int64(len(raw)), Ledger: led})
			done <- serr
		}()
		require.Eventually(t, func() bool {
			b, rerr := os.ReadFile(filepath.Join(dir, StagedPackageName))
			return rerr == nil && len(b) == len(raw)
		}, 10*time.Second, 10*time.Millisecond)
		cancel()
		select {
		case serr := <-done:
			require.ErrorIs(t, serr, context.Canceled)
		case <-time.After(10 * time.Second):
			t.Fatal("the waiting upload did not stop")
		}
		_, err = os.Stat(filepath.Join(dir, StagedPayloadDir))
		require.ErrorIs(t, err, os.ErrNotExist)
		require.Zero(t, led.Reserved())
	})

	t.Run("a_context_ended_during_the_copy_stops_it", func(t *testing.T) {
		suFree(t, 1<<40)
		cctx, cancel := context.WithCancel(ctx)
		body := &cancelAfterReader{n: 3, cancel: cancel}
		_, err := StageUpload(cctx, body, t.TempDir(), StageOptions{ContentLength: -1, Ledger: NewDiskLedger(t.TempDir())})
		require.ErrorIs(t, err, context.Canceled)
		require.LessOrEqual(t, body.reads, 4, "the copy stops at the first read after the end")
	})

	t.Run("refusals_match_verify", func(t *testing.T) {
		raw, _ := suBundle(t)
		suFree(t, 1<<40)
		// A truncated bundle: StageUpload and VerifyFile give the same code.
		cases := map[string][]byte{"truncated": raw[:len(raw)/2]}
		for name, body := range cases {
			t.Run(name, func(t *testing.T) {
				_, serr := StageUpload(ctx, bytes.NewReader(body), t.TempDir(), StageOptions{ContentLength: int64(len(body)), Ledger: NewDiskLedger(t.TempDir())})
				path := filepath.Join(t.TempDir(), "b.omnpkg")
				require.NoError(t, os.WriteFile(path, body, 0o600))
				_, verr := VerifyFile(ctx, path, t.TempDir())
				require.Error(t, serr)
				require.Equal(t, CodeOf(verr), CodeOf(serr))
				require.NotEmpty(t, CodeOf(serr))
			})
		}
	})

	t.Run("a_registered_kind_check_refuses_like_verify", func(t *testing.T) {
		h, src := efWorld(t, 10)
		sel := Selection{AgentIDs: []string{"a"}, Types: []string{IncludeMemory}, TypesGiven: true}
		got, err := ExportToFile(ctx, h, src, sel, t.TempDir(), ExportOptions{})
		require.NoError(t, err)
		raw, err := os.ReadFile(got.Path)
		require.NoError(t, err)
		// The importing install's memory kind refuses the element.
		withOnlyKinds(t, efKind{info: KindInfo{Type: ElementTypeAgentMemory, Order: OrderAgentMemory, OwnerTypes: []string{ElementTypeAgent}, IncludeOption: IncludeMemory},
			checkErr: newErr(CodeNotAPackage, "reason", "test kind refuses")})
		suFree(t, 1<<40)
		_, serr := StageUpload(ctx, bytes.NewReader(raw), t.TempDir(), StageOptions{ContentLength: int64(len(raw)), Ledger: NewDiskLedger(t.TempDir())})
		suCode(t, serr, CodeNotAPackage, "reason", "test kind refuses")
		_, verr := VerifyFile(ctx, got.Path, t.TempDir())
		suCode(t, verr, CodeNotAPackage, "reason", "test kind refuses")
	})

	t.Run("production_cap_is_the_bundle_cap", func(t *testing.T) {
		require.Equal(t, CapBundleBytes, uploadBodyCap)
	})
}

// suCountingReader counts the bytes read.
type suCountingReader struct {
	r io.Reader
	n int
}

func (c *suCountingReader) Read(p []byte) (int, error) {
	k, err := c.r.Read(p)
	c.n += k
	return k, err
}

// cancelAfterReader yields one byte per read, cancels after n reads and
// ends (EOF) after 64 Ki reads, so a copy that ignored the cancel ends
// quickly instead of writing up to the bundle cap.
type cancelAfterReader struct {
	n, reads int
	cancel   func()
}

func (c *cancelAfterReader) Read(p []byte) (int, error) {
	c.reads++
	if c.reads == c.n {
		c.cancel()
	}
	if c.reads > 1<<16 {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	p[0] = 'x'
	return 1, nil
}

// TestLJStageUploadNeverWritesUnregisteredKinds: CA ruling 49 (DLJ-6,
// DLJ-18). A bundle with an element of a kind this install does not import
// stages; that element's file is hashed and counted but never written, and
// the apply start check (DiskPayloadSource.VerifyAll over the same
// path-to-element map) covers exactly the files the upload wrote and passes.
func TestLJStageUploadNeverWritesUnregisteredKinds(t *testing.T) {
	ctx := context.Background()
	h, src := efWorld(t, 10)
	sel := Selection{AgentIDs: []string{"a"}, Types: []string{IncludeMemory}, TypesGiven: true}
	got, err := ExportToFile(ctx, h, src, sel, t.TempDir(), ExportOptions{})
	require.NoError(t, err)
	raw, err := os.ReadFile(got.Path)
	require.NoError(t, err)
	memFile := "omnipus/test/" + ElementTypeAgentMemory + "/a/data.txt"

	withOnlyKinds(t) // the importing install has no memory kind
	suFree(t, 1<<40)
	up, err := StageUpload(ctx, bytes.NewReader(raw), t.TempDir(), StageOptions{ContentLength: int64(len(raw)), Ledger: NewDiskLedger(t.TempDir())})
	require.NoError(t, err)
	require.Contains(t, up.Manifest.Files, memFile, "the bundle lists the memory file")
	require.NotContains(t, up.Written, memFile)
	_, err = os.Lstat(filepath.Join(up.PayloadDir, filepath.FromSlash(memFile)))
	require.ErrorIs(t, err, os.ErrNotExist, "an unregistered kind's entry never appears on disk")
	require.Contains(t, up.Written, agentSoulPath("a"), "the agent's files are written")

	ps, err := OpenDiskPayload(up.PayloadDir, up.Manifest)
	require.NoError(t, err)
	defer ps.Close()
	require.NoError(t, ps.VerifyAll(ctx), "the apply start check passes")
	require.NotContains(t, ps.Paths(), memFile)
	require.Contains(t, ps.Paths(), agentSoulPath("a"))
	_, err = ps.Open(memFile)
	require.ErrorIs(t, err, fs.ErrNotExist)
	require.Len(t, ps.Paths(), len(up.Written), "VerifyAll checks exactly the files the upload wrote")

	// Verify, the same checker, writes nothing of that kind either and passes.
	_, err = VerifyFile(ctx, got.Path, t.TempDir())
	require.NoError(t, err)
}
