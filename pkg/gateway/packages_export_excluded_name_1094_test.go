package gateway

// Tests for #1094, docs/internal/specs/export-memory-and-full-backup-spec.md
// FR-5: "The same holds for everything the person left out: the file says that
// something is missing, never what."

import (
	"bytes"
	"io"
	"net/http"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

// excludedNameBytes1094 is every byte of the export file unpacked: all entry
// names and all contents.
func excludedNameBytes1094(t *testing.T, api *restAPI, body string) []byte {
	t.Helper()
	got := callPackageExport(t, api, body)
	require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
	decoder, err := zstd.NewReader(bytes.NewReader(got.Body))
	require.NoError(t, err)
	defer decoder.Close()
	plain, err := io.ReadAll(decoder)
	require.NoError(t, err)
	return bytes.ToLower(plain)
}

func TestPackageExportNeverNamesWhatThePersonLeftOut1094(t *testing.T) {
	for _, tc := range []struct{ kind, id string }{{"skill", reviewSkill}, {"connector", reviewServer}} {
		t.Run(tc.kind, func(t *testing.T) {
			api := reviewFixture(t, false)
			require.Contains(t, string(excludedNameBytes1094(t, api, reviewAgents)), tc.id,
				"control: with nothing left out the file carries the name")

			plain := excludedNameBytes1094(t, api,
				`{"scope":"agents","agent_ids":["review-zulu","review-alpha"],"exclude":[{"type":"`+tc.kind+`","id":"`+tc.id+`"}]}`)

			at := bytes.Index(plain, []byte(tc.id))
			if at >= 0 {
				t.Fatalf("FR-5: the left-out %s %q is named in the file, near: %q", tc.kind, tc.id,
					plain[max(0, at-300):min(len(plain), at+100)])
			}
		})
	}
}
