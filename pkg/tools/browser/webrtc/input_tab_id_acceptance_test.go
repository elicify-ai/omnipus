package webrtc

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

// From docs/internal/browser-input-binary-v2.md, not produced by the codec.
// OBI v2, kind text, bits 10/15/16/17/19/20, text "a", counters 1/0/1/0, ID t1.
const tabInputDocumentedPacket = "4f4249020700841b00010061000000000000f03f0000000000000000000000000000f03f000000000000000002007431"

func TestInputPacketNamesTheTabInTheDocumentedBytes(t *testing.T) {
	sample, err := hex.DecodeString(tabInputDocumentedPacket)
	require.NoError(t, err)
	require.Len(t, sample, 48, "documented packet length")
	wantFrame := func(id string) string {
		return fmt.Sprintf(`{"type":"browser_input","kind":"text","text":"a","input_epoch":1,"control_epoch":0,"reliable_seq":1,"gesture_barrier":0,"tab_id":%q}`, id)
	}
	t.Run("encode", func(t *testing.T) {
		// Parsing the wire fixture into the generated type lets the same test run
		// against the old revision, before that type declared tab_id.
		var frame generated.BrowserInputFrame
		require.NoError(t, json.Unmarshal([]byte(wantFrame("t1")), &frame))
		got, err := EncodeInputPacket(frame)
		require.NoError(t, err)
		require.Equal(t, tabInputDocumentedPacket, hex.EncodeToString(got), "encoding must actually include the independent tab field bytes")
	})
	t.Run("decode", func(t *testing.T) {
		got, err := DecodeInputPacket(sample)
		require.NoError(t, err, "the documented packet is valid, including bit 20")
		raw, err := json.Marshal(got)
		require.NoError(t, err)
		require.JSONEq(t, wantFrame("t1"), string(raw), "decoding must recover every field, not just round-trip the same encoder")
	})
	t.Run("boundaries", func(t *testing.T) {
		// The last field of the known-good prefix is a uint16 byte length plus
		// the ID. Construct both valid and corrupted packets from the format.
		prefix := sample[:len(sample)-4]
		withID := func(value string) []byte {
			packet := binary.LittleEndian.AppendUint16(append([]byte(nil), prefix...), uint16(len(value)))
			return append(packet, value...)
		}
		for _, id := range []string{"_", "A-", strings.Repeat("a", 63), strings.Repeat("Z0_-", 16)} {
			t.Run(fmt.Sprintf("valid-%d", len(id)), func(t *testing.T) {
				got, err := DecodeInputPacket(withID(id))
				require.NoError(t, err)
				wire, err := json.Marshal(got)
				require.NoError(t, err)
				require.JSONEq(t, wantFrame(id), string(wire))
			})
		}
		for _, tc := range []struct{ name, value string }{
			{"empty present field", ""}, {"65 letters", strings.Repeat("A", 65)}, {"space", "A B"},
			{"slash", "a/b"}, {"non-ASCII letter", "é"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := DecodeInputPacket(withID(tc.value))
				require.ErrorIs(t, err, errInputBinary, "a present out-of-contract tab ID is a malformed packet")
			})
		}
		t.Run("absent field is not present-empty", func(t *testing.T) {
			legacy := append([]byte(nil), prefix...)
			legacy[7] &^= 0x10 // bit 20 is in the third byte of the field bitmap.
			got, err := DecodeInputPacket(legacy)
			require.NoError(t, err, "a well-formed legacy packet is decoded for per-input refusal by the gateway")
			require.Equal(t, "text", got.Kind)
			require.NotNil(t, got.Text)
			require.Equal(t, "a", *got.Text)
		})
	})
}
