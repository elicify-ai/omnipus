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
	t.Run("agents_0_1_2_49_50_51", func(t *testing.T) {
		// FR-018 max ±1, plus zero and min ±1. At zero the package has no
		// supported element, not an invalid upper-bound refusal.
		for _, n := range []int{0, 1, 2, 49, 50, 51} {
			_, err := omnpkg.Verify(bytes.NewReader(b2Bundle(t, n, 1)))
			switch n {
			case 0:
				b2WantError(t, err, "no_supported_element", nil)
			case 51:
				b2WantError(t, err, "too_many_agents", map[string]string{"count": "51", "limit": "50"})
			default:
				require.NoError(t, err, "B2-S-036: %d agents are within 1–50", n)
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
		for _, n := range []int{(1 << 20) - 1, 1 << 20, (1 << 20) + 1} {
			_, err := omnpkg.Verify(bytes.NewReader(buildPackagePadded(t, m, files, n)))
			if n <= 1<<20 {
				require.NoError(t, err)
			} else {
				b2WantError(t, err, "package_too_large", map[string]string{"limit": "manifest"})
			}
		}
	})
	t.Run("entries_at_limit_and_one_over", func(t *testing.T) {
		// Directory entries are optional and need not be listed; use unique
		// valid directories so no other rule shadows the counter.
		for _, n := range []int{9999, 10000, 10001} {
			entries, doc := b2ArchiveParts(t, 1, 1)
			for len(entries) < n {
				entries = append(entries, tarEntry{Name: fmt.Sprintf("omnipus/d%05d/", len(entries)), Typeflag: tar.TypeDir})
			}
			_, err := omnpkg.Verify(bytes.NewReader(b2RenderArchive(t, entries, doc)))
			if n <= 10000 {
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

// B2-S-041 / D2 row 32: the SHA-256 is checked on the bytes written. The
// first variant is the one that proves the hash comparison: the altered SOUL.md
// has the SAME length as the original, so the tar header size and the
// manifest's recorded size both still match and only the digest differs. The
// second keeps the earlier different-length body, which is also refused with
// the same code (by the size comparison) and so cannot show the hash is checked
// (CHECK F3: with the hash comparison disabled the old test stayed green).
func TestB2ReaderHashWrittenBytes(t *testing.T) {
	t.Run("same_length_altered_bytes", func(t *testing.T) {
		entries, doc := b2ArchiveParts(t, 1, 1)
		_, err := omnpkg.Verify(bytes.NewReader(b2RenderArchive(t, entries, doc)))
		require.NoError(t, err, "B2-S-041 checksum positive control")
		entries[2].Body = b2SameLengthAltered(t, entries[2].Body)
		b2RequireOnlyDigestDiffers(t, doc, entries[2])
		_, err = omnpkg.Verify(bytes.NewReader(b2RenderArchive(t, entries, doc)))
		b2WantError(t, err, "checksum_mismatch", map[string]string{"file": entries[2].Name})
	})
	t.Run("different_length_bytes", func(t *testing.T) {
		entries, doc := b2ArchiveParts(t, 1, 1)
		_, err := omnpkg.Verify(bytes.NewReader(b2RenderArchive(t, entries, doc)))
		require.NoError(t, err, "B2-S-041 checksum positive control")
		entries[2].Body = []byte("not the manifest's SOUL.md bytes")
		_, err = omnpkg.Verify(bytes.NewReader(b2RenderArchive(t, entries, doc)))
		b2WantError(t, err, "checksum_mismatch", map[string]string{"file": entries[2].Name})
	})
}

func TestB2ReaderModes(t *testing.T) {
	t.Run("inspect_accepts_bad_payload_verify_refuses", func(t *testing.T) {
		for _, variant := range []string{"same_length", "different_length"} {
			t.Run(variant, func(t *testing.T) {
				entries, doc := b2ArchiveParts(t, 1, 1)
				if variant == "same_length" {
					entries[2].Body = b2SameLengthAltered(t, entries[2].Body)
					b2RequireOnlyDigestDiffers(t, doc, entries[2])
				} else {
					entries[2].Body = []byte("changed")
				}
				raw := b2RenderArchive(t, entries, doc)
				_, err := omnpkg.Inspect(bytes.NewReader(raw))
				require.NoError(t, err, "B2-S-043: Inspect makes no payload claim")
				_, err = omnpkg.Verify(bytes.NewReader(raw))
				b2WantError(t, err, "checksum_mismatch", map[string]string{"file": entries[2].Name})
			})
		}
	})
	t.Run("inspect_checks_manifest_relationships", func(t *testing.T) {
		entries, doc := b2ArchiveParts(t, 1, 1)
		doc["counts"] = map[string]int{"agent": 2}
		_, err := omnpkg.Inspect(bytes.NewReader(b2RenderArchive(t, entries, doc)))
		b2WantError(t, err, "manifest_mismatch", nil)
	})
}
