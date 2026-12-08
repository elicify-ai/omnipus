package omnpkg

import (
	"bytes"
	"io"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

// FR-008; large-files spec DS-28; CA176 condition 1 and CA204 item 3c:
// the complete decoded stream is accepted at its cap and refused one byte
// over it as package_too_large / decoded. Scale only openBounded's existing
// parameter to 1 MiB; ReadManifest and ExtractPackage use the same path with
// CapDecodedBytes. This is not a substitute for the real-size route run.
func TestOpenBoundedDecodedCapSmallSize(t *testing.T) {
	const capBytes = 1 << 20
	require.Equal(t, "decoded", LimitDecoded, "FR-008 names the decoded-stream refusal")
	for _, tc := range []struct {
		name    string
		decoded int
		over    bool
	}{
		{"one_byte_below_cap", capBytes - 1, false},
		{"exactly_at_cap", capBytes, false},
		{"one_byte_over_cap", capBytes + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := bytes.Repeat([]byte{0x5a}, tc.decoded)
			var compressed bytes.Buffer
			writer, err := zstd.NewWriter(&compressed)
			require.NoError(t, err)
			n, err := writer.Write(want)
			require.NoError(t, err)
			require.Equal(t, len(want), n, "fixture encodes every independently sized byte")
			require.NoError(t, writer.Close())

			stream, err := openBounded(bytes.NewReader(compressed.Bytes()), capBytes)
			require.NoError(t, err)
			defer stream.Close()
			got, err := io.ReadAll(stream)
			if tc.over {
				require.ErrorIs(t, err, errDecodedLimit, "DS-28: one byte over must trip the decoded counter")
				var refusal *PackageError
				require.ErrorAs(t, stream.classify(err), &refusal)
				require.Equal(t, &PackageError{
					Code:   "package_too_large",
					Detail: map[string]string{"limit": LimitDecoded},
				}, refusal, "FR-008: exact decoded refusal, not a decoder-window or format error")
				return
			}
			require.NoError(t, err, "DS-28: at or below the cap is accepted")
			require.Equal(t, want, got, "acceptance returns the whole decoded stream without truncation")
		})
	}
}
