package omnpkg

import (
	"bytes"
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMemoryImportAtLimitPreservesCRLFBodyKeys(t *testing.T) {
	const id = "observatory-note"
	const header = "---\r\nid: " + id + "\r\ntitle: Observatory\r\ntype: fact\r\nstatus: active\r\n"
	const origin = "author: x\r\nborn_in: \"\"\r\n"
	const fence = "---\r\n\r\n"
	const narrative = "author: this line is part of the note\r\n  born_in: so is this line\r\n"
	const marker = "author: imported\r\nborn_in: \"\"\r\n"
	const growth = len(marker) - len(origin)
	const limit = int(CapMemoryFileBytes)

	for _, tc := range []struct {
		name       string
		inputBytes int
		wantOrigin string
	}{
		{"marker_fits_at_limit", limit - growth, marker},
		{"marker_would_exceed_limit_by_one", limit - growth + 1, ""},
		{"input_at_limit", limit, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := narrative + strings.Repeat("x", tc.inputBytes-len(header+origin+fence+narrative)-2) + "\r\n"
			raw := []byte(header + origin + fence + body)
			require.Len(t, raw, tc.inputBytes, "input length controls the origin-marking branch")
			got, err := memoryMarkedNote(raw, id, nil)
			require.NoError(t, err, "an in-limit note can be imported without losing its narrative")
			want := []byte(header + tc.wantOrigin + fence + body)
			require.Len(t, got, len(want), "only origin header bytes may change")
			require.True(t, bytes.Equal(want, got), "kept bytes differ: want sha256 %x, got %x", sha256.Sum256(want), sha256.Sum256(got))
		})
	}
}
