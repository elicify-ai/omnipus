package gateway

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

// The upload route reads the declaration before the body, which can stay a small valid bundle in both cases.
func TestMemoryBackupUploadDeclaredLengthAtAndAbove8GiB(t *testing.T) {
	const limit int64 = 8_589_934_592
	raw := validMainPackage(t)
	require.Less(t, len(raw), 1<<20, "the fixture sends a small body, not the declared size")
	for _, tc := range []struct {
		name     string
		declared int64
		status   int
	}{
		{"at_limit", limit, http.StatusCreated},
		{"one_byte_over", limit + 1, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := packageAPI(t)
			// Reserve against a reported budget so actual disk size cannot mask the length check.
			t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) { return 1 << 40, nil }))
			var read int64
			req := httptest.NewRequestWithContext(packageCtx(t), http.MethodPost, builtInImportRoute, bytes.NewReader(raw))
			req.ContentLength = tc.declared
			req.Body = &countingBody{ReadCloser: req.Body, n: &read}
			req.Header.Set("Content-Type", "application/octet-stream")
			req.Header.Set("Authorization", "Bearer "+packageTestBearer)
			got := serveRegisteredPackage(t, api, req)
			if tc.status == http.StatusCreated {
				require.Equal(t, tc.status, got.Code, "the accepted declaration reaches the actual bundle; body=%s", got.Body)
				var preview gen.PackageImportPreview
				require.NoError(t, json.Unmarshal(got.Body, &preview))
				require.NotEmpty(t, preview.StagingId)
				require.Equal(t, int64(len(raw)), read)
				return
			}
			refusal := requirePackageStatus(t, got, tc.status, "package_too_large")
			require.NotNil(t, refusal.Details)
			require.Equal(t, "bundle", (*refusal.Details)["limit"])
			require.Equal(t, "8589934592", (*refusal.Details)["limit_bytes"])
			require.Zero(t, read, "an oversized declaration is refused before any body bytes are read")
		})
	}
}

func TestMemoryBackupUploadAbove64MiBRestoresAllBytes(t *testing.T) {
	s := newExportMemoryServer(t)
	const id, label = "large-bundle-observatory", "Large bundle observatory"
	seedMemoryBackupWorkspace(t, s, id, label)
	archive, wanted := memoryBackupLargeUploadFixture(t, id, label)
	p := memoryBackupUploadFromFile(t, s, archive)
	result := builtInApply(t, s, builtInReplan(t, s, p.StagingId, "merge"), "merge", nil)
	owner := b8Row(t, result.Items, "workspace:"+id)
	require.NotNil(t, owner.TargetId)
	require.Equal(t, id, *owner.TargetId)
	work := workspace.WorkDir(s.api.homePath, id)
	entries, err := os.ReadDir(work)
	require.NoError(t, err)
	require.Len(t, entries, len(wanted), "every uploaded file was restored")
	for name, info := range wanted {
		func() {
			f, err := os.Open(filepath.Join(work, name))
			require.NoError(t, err)
			defer f.Close()
			h := sha256.New()
			n, err := io.Copy(h, f)
			require.NoError(t, err, "%s can be read after import", name)
			require.Equal(t, info.Size, n, "%s restored length", name)
			require.Equal(t, info.SHA256, hex.EncodeToString(h.Sum(nil)), "%s restored content", name)
		}()
	}
}

// A deterministic 80 MiB payload that cannot shrink below the old upload guard.
// Only the compressed archive is stored; hashing and tar writing regenerate the same data in bounded buffers.
func memoryBackupLargeUploadFixture(t *testing.T, id, label string) (string, map[string]omnpkg.FileInfo) {
	t.Helper()
	const number, size int64 = 5, 16 << 20
	ws := b8WorkspaceElement(t, id, label, nil)
	work := b8WorkElement(id, nil)
	m := omnpkg.Manifest{
		Format: omnpkg.FormatName, FormatVersion: 3, Scope: "everything", SourceBuild: "v0.1.1-test",
		CreatedAt: time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC),
		Files:     map[string]omnpkg.FileInfo{}, Counts: map[string]int{"workspace": 1, "work_files": 1},
	}
	ws.Element.Schema, ws.Element.Ref = 1, "workspace:"+id
	for name, raw := range ws.Files {
		ws.Element.Files = append(ws.Element.Files, name)
		ws.Element.Bytes += int64(len(raw))
		m.Files[name] = omnpkg.FileInfo{SHA256: sha256hex(raw), Size: int64(len(raw))}
	}
	slices.Sort(ws.Element.Files)
	work.Element.Schema, work.Element.Ref = 1, "work_files:"+work.Element.SourceID
	wanted := make(map[string]omnpkg.FileInfo, number)
	for i := int64(1); i <= number; i++ {
		h := sha256.New()
		n, err := io.CopyN(h, rand.New(rand.NewSource(i)), size)
		require.NoError(t, err)
		require.Equal(t, size, n)
		name := fmt.Sprintf("observation-%02d.bin", i)
		path := "omnipus/workspaces/" + id + "/work/" + name
		wanted[name] = omnpkg.FileInfo{SHA256: hex.EncodeToString(h.Sum(nil)), Size: size}
		m.Files[path] = wanted[name]
		work.Element.Files = append(work.Element.Files, path)
		work.Element.Bytes += size
	}
	m.Elements = []omnpkg.ManifestElement{ws.Element, work.Element}
	path := filepath.Join(t.TempDir(), "large-fixture.omnpkg")
	f, err := os.Create(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.Close() })
	zw, err := zstd.NewWriter(f, zstd.WithEncoderConcurrency(1), zstd.WithWindowSize(1<<20))
	require.NoError(t, err)
	tw := tar.NewWriter(zw)
	writeHeader := func(name string, size int64) {
		t.Helper()
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Size: size, Mode: 0o644, Typeflag: tar.TypeReg, ModTime: m.CreatedAt}))
	}
	manifest := b8JSON(t, m)
	writeHeader(omnpkg.ManifestEntry, int64(len(manifest)))
	_, err = tw.Write(manifest)
	require.NoError(t, err)
	for _, name := range ws.Element.Files {
		raw := ws.Files[name]
		writeHeader(name, int64(len(raw)))
		_, err := tw.Write(raw)
		require.NoError(t, err)
	}
	for i, name := range work.Element.Files {
		writeHeader(name, size)
		n, err := io.CopyN(tw, rand.New(rand.NewSource(int64(i)+1)), size)
		require.NoError(t, err)
		require.Equal(t, size, n)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
	return path, wanted
}

func memoryBackupUploadFromFile(t *testing.T, s exportMemoryServer, path string) gen.PackageImportPreview {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()
	fi, err := f.Stat()
	require.NoError(t, err)
	require.Greater(t, fi.Size(), int64(64<<20), "the actual HTTP body—not just the unpacked content—exceeds 64 MiB")
	req, err := http.NewRequestWithContext(packageCtx(t), http.MethodPost, s.server.URL+builtInImportRoute, f)
	require.NoError(t, err)
	req.ContentLength = fi.Size()
	req.Header.Set("Content-Type", "application/octet-stream")
	req.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: s.cookie})
	req.AddCookie(&http.Cookie{Name: "csrf", Value: "export-memory-csrf"})
	req.Header.Set("X-Csrf-Token", "export-memory-csrf")
	resp, err := s.server.Client().Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		detail, readErr := io.ReadAll(io.LimitReader(resp.Body, 4096))
		require.NoError(t, readErr)
		t.Fatalf("uploading %d bytes: got status %d, want 201; body=%s", fi.Size(), resp.StatusCode, strings.TrimSpace(string(detail)))
	}
	var p gen.PackageImportPreview
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&p))
	require.NotEmpty(t, p.StagingId)
	return p
}
