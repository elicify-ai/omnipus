package skills

import (
	"archive/tar"
	"bytes"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Refusing a malformed name or an outbound link must not create even a
// partial destination entry or change the sentinel outside the destination.
func TestUnpackBeforeImageHostileEntriesLeaveDestinationEmpty(t *testing.T) {
	for _, name := range []string{"nul_name", "outbound_symlink"} {
		t.Run(name, func(t *testing.T) {
			entry := unpackNamesEntry{name: "link", kind: tar.TypeSymlink, linkname: "../marker.txt"}
			if name == "nul_name" {
				// A long single component forces a PAX path record. Start from
				// the existing independently decoded archive fixture, then put
				// NUL in that record's value without changing its byte length.
				entry = unpackNamesEntry{name: "nul-name-" + strings.Repeat("x", 110), kind: tar.TypeReg, body: "not extracted\n"}
			}
			archive, _ := unpackNamesArchive(t, []unpackNamesEntry{entry})
			if name == "nul_name" {
				pathRecord := []byte("path=" + entry.name + "\n")
				require.Equal(t, 1, bytes.Count(archive, pathRecord), "instrument: exactly one PAX path payload")
				nulName := strings.Replace(entry.name, "-", "\x00", 1)
				replacement := []byte("path=" + nulName + "\n")
				require.Equal(t, len(pathRecord), len(replacement), "PAX length and header checksum remain valid")
				archive = bytes.Replace(archive, pathRecord, replacement, 1)
				require.Contains(t, string(archive), "path="+nulName+"\n", "instrument: hostile NUL path reaches the input")
			}
			tr := tar.NewReader(bytes.NewReader(archive))
			hdr, err := tr.Next()
			require.NoError(t, err, "instrument: valid metadata precedes the hostile entry")
			require.Equal(t, ".meta", hdr.Name)
			hdr, err = tr.Next()
			if name == "nul_name" {
				require.ErrorIs(t, err, tar.ErrHeader, "NUL is refused by the tar decoder, not a truncated safe filename")
			} else {
				require.NoError(t, err)
				require.Equal(t, byte(tar.TypeSymlink), hdr.Typeflag)
				require.Equal(t, "../marker.txt", hdr.Linkname, "instrument: link target escapes the destination")
			}

			parent, target, marker, before := unpackNamesParent(t)
			_, err = UnpackBeforeImage(bytes.NewReader(archive), target)
			require.ErrorIs(t, err, ErrBeforeImageCorrupt, "hostile entry is a coded before-image refusal")
			unpackNamesAssertRefusalTree(t, parent, before, nil)
			unpackNamesAssertMarker(t, marker)
			entries, listErr := os.ReadDir(target)
			if listErr == nil {
				require.Empty(t, entries, "refusal leaves the destination listing empty, as it was before extraction")
			} else {
				require.ErrorIs(t, listErr, fs.ErrNotExist, "only absent or empty caller-owned scratch is allowed")
			}
		})
	}
}
