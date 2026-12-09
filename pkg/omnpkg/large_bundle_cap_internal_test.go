package omnpkg

// large_bundle_cap_internal_test.go — the 8 GiB bundle cap (CapBundleBytes,
// founder Q3 A: unchanged) exercised on purpose and separately from the
// 250,000-entry cap (LJT-18 and the size tests, Lead 3 Dec 2026).
//
// Real-size notes (the founder's live instance, Mac count 3 Dec 2026 20:26Z):
// largest workspace 53,484 files / 2.29 GiB; all 12 workspaces 95,152 files /
// 3.20 GiB; whole data folder 112,089 files / 6.09 GiB; largest single file
// about 139 MiB (2 files over 100 MiB). At four times that, the largest
// workspace is about 214,000 files and 9.2 GiB: under the entry cap, over
// the bundle cap. So both refusals are real paths.
//
// No test here writes gigabytes to disk (DevOps, 3 Dec): the refusal at the
// real cap uses a sparse file, and the proof that big files really produce
// a bundle over 8 GiB streams generated files through the real writer into
// a byte counter.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// sparseFile makes path a sparse file of size bytes and fails the test if it
// took real disk space (more than 1 MiB of allocated blocks).
func sparseFile(t *testing.T, path string, size int64) {
	t.Helper()
	f, err := os.Create(path)
	require.NoError(t, err)
	require.NoError(t, f.Truncate(size))
	require.NoError(t, f.Close())
	st, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, size, st.Size())
	if used, ok := allocatedBytes(st); ok {
		require.LessOrEqual(t, used, int64(1<<20), "the cap file must be sparse, not real disk")
	}
}

// TestLJBundleCapAtTheRealCap: the export check refuses a bundle file one
// byte over CapBundleBytes with export_too_large (limit size, limit_bytes the
// cap) before reading a byte, and lets a file of exactly the cap past the
// size step (it then fails as not a package: the file is zeros).
func TestLJBundleCapAtTheRealCap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("NTFS reserves the space of an extended file; the size step is the same code on every platform")
	}
	require.Equal(t, int64(8)<<30, CapBundleBytes, "the bundle cap stays 8 GiB (founder Q3 A)")
	ctx := context.Background()
	dir := t.TempDir()

	over := filepath.Join(dir, "over.omnpkg")
	sparseFile(t, over, CapBundleBytes+1)
	err := checkExport(ctx, over, nil)
	require.Equal(t, CodeExportTooLarge, CodeOf(err), "got %v", err)
	var pe *PackageError
	require.True(t, errors.As(err, &pe))
	require.Equal(t, "size", pe.Detail["limit"])
	require.Equal(t, strconv.FormatInt(CapBundleBytes, 10), pe.Detail["limit_bytes"])
	require.Equal(t, strconv.FormatInt(CapBundleBytes+1, 10), pe.Detail["count"])

	at := filepath.Join(dir, "at.omnpkg")
	sparseFile(t, at, CapBundleBytes)
	err = checkExport(ctx, at, nil)
	require.Error(t, err)
	require.NotEqual(t, CodeExportTooLarge, CodeOf(err), "exactly the cap passes the size step: %v", err)
}

// genFile is one generated, incompressible work file of size bytes: a
// seeded ChaCha8 stream, hashed once in advance so the writer's own hash
// check runs on the real bytes.
func genFile(t *testing.T, seed uint64, path string, size int64) BundleFile {
	t.Helper()
	open := func() (io.ReadCloser, error) {
		var key [32]byte
		key[0] = byte(seed)
		key[1] = byte(seed >> 8)
		return io.NopCloser(io.LimitReader(rand.NewChaCha8(key), size)), nil
	}
	r, err := open()
	require.NoError(t, err)
	h := sha256.New()
	n, err := io.Copy(h, r)
	require.NoError(t, err)
	require.Equal(t, size, n)
	return BundleFile{Path: path, Mode: 0o644, Size: size, SHA256: hex.EncodeToString(h.Sum(nil)), Open: open}
}

// TestLJBundleCapRealSizeFiles: 28 generated work files of 300 MiB each
// (none near the 2 GiB per-file cap; the founder's largest file is about
// 139 MiB, these are about twice that) make a bundle over CapBundleBytes
// through the real writer, so the export check above is what refuses a real
// large export. Nothing is written to disk. It costs about 8 GiB of
// generation, two hash passes and compression: CPU-heavy, so it runs only
// when OMNPKG_LJ_REAL_SIZE=1 (its own heavy job, never inside a gate).
func TestLJBundleCapRealSizeFiles(t *testing.T) {
	// CA176: CI twin TestLJBundleCapAtTheRealCap exercises checkExport's
	// same size refusal using sparse files, without generating an 8 GiB bundle.
	if os.Getenv("OMNPKG_LJ_REAL_SIZE") != "1" {
		t.Skip("CPU-heavy real-size run; CI twin TestLJBundleCapAtTheRealCap proves checkExport's size refusal with sparse files; set OMNPKG_LJ_REAL_SIZE=1 in its own heavy job")
	}
	withOnlyKinds(t)
	const each = int64(300) << 20
	const count = 28
	el := BundleElement{Element: ManifestElement{Type: ElementTypeWorkFiles, Schema: 1, SourceID: "ws-real-size", Name: "real size"}}
	for i := range count {
		el.Files = append(el.Files, genFile(t, uint64(i+1), fmt.Sprintf("omnipus/workspaces/ws-real-size/files/big-%02d.bin", i), each))
	}
	cw := &countWriter{w: io.Discard}
	require.NoError(t, writeBundle(cw, be2Header(), []BundleElement{el}))
	t.Logf("MEASURE real-size bundle: %d files x %d MiB = %d bytes of files; bundle %d bytes (%.2f GiB); cap %d bytes; over the cap: %v",
		count, each>>20, count*each, cw.n, float64(cw.n)/(1<<30), CapBundleBytes, cw.n > CapBundleBytes)
	require.Greater(t, cw.n, CapBundleBytes, "incompressible big files make a bundle over the 8 GiB cap")
}
