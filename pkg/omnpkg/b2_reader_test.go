package omnpkg_test

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestB2ReaderCaps(t *testing.T) {
	t.Run("agents_0_1_2_499_500_501", func(t *testing.T) {
		// FR-018 max ±1, plus zero and min ±1. At zero the package has no
		// supported element, not an invalid upper-bound refusal.
		for _, n := range []int{0, 1, 2, 499, 500, 501} {
			_, err := omnpkg.Verify(bytes.NewReader(b2Bundle(t, n, 1)))
			switch n {
			case 0:
				b2WantError(t, err, "no_supported_element", nil)
			case 501:
				b2WantError(t, err, "too_many_agents", map[string]string{"count": "501", "limit": "500"})
			default:
				require.NoError(t, err, "B2-S-036: %d agents are within 1–500 (founder Q125)", n)
			}
		}
	})
	t.Run("agent_file_at_limit_and_one_over", func(t *testing.T) {
		for _, size := range []int{(1 << 20) - 1, 1 << 20, (1 << 20) + 1} {
			m, files := validManifest(testSourceID, false)
			m.FormatVersion = 1
			body := bytes.Repeat([]byte("x"), size)
			files[soulPath(testSourceID)] = body
			m.Files[soulPath(testSourceID)] = omnpkg.FileInfo{SHA256: sha256hex(body), Size: int64(size)}
			_, err := omnpkg.Verify(bytes.NewReader(buildPackage(t, m, files)))
			if size <= 1<<20 {
				require.NoError(t, err, "size %d", size)
			} else {
				b2WantError(t, err, "package_too_large", map[string]string{"limit": "agent_file"})
			}
		}
	})
	t.Run("malformed_body_is_not_a_package", func(t *testing.T) {
		m, files := validManifest(testSourceID, false)
		m.FormatVersion = 1
		body := bytes.Repeat([]byte("q"), 1500)
		m.Files[soulPath(testSourceID)] = omnpkg.FileInfo{SHA256: sha256hex(body[:5]), Size: 5}
		block := ustarBlock(t, soulPath(testSourceID), body)
		patchHeader(block, 0, 5)
		_, err := omnpkg.Verify(bytes.NewReader(rawPackage(t, m, files, map[string][]byte{soulPath(testSourceID): block})))
		b2WantError(t, err, "not_a_package", nil)
	})
	t.Run("manifest_at_limit_and_one_over", func(t *testing.T) {
		m, files := validManifest(testSourceID, false)
		m.FormatVersion = 1
		// CA ruling 36 (3 Dec 2026): the manifest cap is 128 MiB.
		for _, n := range []int{(128 << 20) - 1, 128 << 20, (128 << 20) + 1} {
			_, err := omnpkg.Verify(bytes.NewReader(buildPackagePadded(t, m, files, n)))
			if n <= 128<<20 {
				require.NoError(t, err)
			} else {
				b2WantError(t, err, "package_too_large", map[string]string{"limit": "manifest"})
			}
		}
	})
	t.Run("entries_at_limit_and_one_over", func(t *testing.T) {
		// Directory entries are optional and need not be listed; use unique
		// valid directories so no other rule shadows the counter.
		// Founder Q3 A (3 Dec 2026): the entries cap is 250,000.
		for _, n := range []int{249999, 250000, 250001} {
			entries, doc := b2ArchiveParts(t, 1, 1)
			for len(entries) < n {
				entries = append(entries, tarEntry{Name: fmt.Sprintf("omnipus/d%06d/", len(entries)), Typeflag: tar.TypeDir})
			}
			_, err := omnpkg.Verify(bytes.NewReader(b2RenderArchive(t, entries, doc)))
			if n <= 250000 {
				require.NoError(t, err, "D2 row 24 valid at-limit control")
			} else {
				b2WantError(t, err, "package_too_large", map[string]string{"limit": "entries"})
			}
		}
	})
	t.Run("decoded_at_limit_and_one_over", func(t *testing.T) {
		entries, doc := b2ArchiveParts(t, 1, 1)
		man, err := json.Marshal(doc)
		require.NoError(t, err)
		entries[0].Body = man
		raw := rawTar(t, entries)
		for _, n := range []int{(256 << 20) - 1, 256 << 20, (256 << 20) + 1} {
			padded := make([]byte, n)
			copy(padded, raw)
			_, err := omnpkg.Verify(bytes.NewReader(zstdWrap(t, padded)))
			if n <= 256<<20 {
				require.NoError(t, err, "D2 row 25 trailing zero padding")
			} else {
				b2WantError(t, err, "package_too_large", map[string]string{"limit": "decoded"})
			}
		}
	})
	t.Run("window_8MiB_and_16MiB", func(t *testing.T) {
		entries, doc := b2ArchiveParts(t, 1, 1)
		man, err := json.Marshal(doc)
		require.NoError(t, err)
		entries[0].Body = man
		raw := rawTar(t, entries)
		for _, exp := range []int{13, 14} {
			_, err := omnpkg.Verify(bytes.NewReader(zstdWindowFrame(t, exp, 0, raw)))
			if exp == 13 {
				require.NoError(t, err, "valid 8 MiB control")
			} else {
				b2WantError(t, err, "package_too_large", map[string]string{"limit": "window"})
			}
		}
	})
}
