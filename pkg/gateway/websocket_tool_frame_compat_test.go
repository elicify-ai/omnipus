package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

func TestWebSocketToolFrameCompatibility(t *testing.T) {
	f := newAttachFixture(t, "tool-compat-turn", "tool-compat-message")
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	hub := f.h.hubs.getOrCreate(f.sid)

	// Inject prospective wire fields into the shared hub without changing any
	// production emitter. Nested fields and existing duration are not gated.
	fixtures := []struct {
		raw, legacy string
	}{
		{`{"type":"tool_call_start","call_id":"c","started_at":"2026-12-30T08:15:00Z","activity_description":"Reading a file","params":{"started_at":"input","activity_description":"input"}}`,
			`{"type":"tool_call_start","call_id":"c","params":{"started_at":"input","activity_description":"input"}}`},
		{`{"type":"tool_call_result","call_id":"c","started_at":"2026-12-30T08:15:00Z","activity_description":"Reading a file","duration_ms":375,"result":{"started_at":"output","activity_description":"output","large_integer":9007199254740993}}`,
			`{"type":"tool_call_result","call_id":"c","duration_ms":375,"result":{"started_at":"output","activity_description":"output","large_integer":9007199254740993}}`},
		{`{ "type":"tool_call_start", "call_id":"old" }`, ""},
		{`{ "type":"token", "started_at":"unrelated", "activity_description":"unrelated" }`, ""},
	}
	type publishedFrame struct {
		seq    uint64
		bytes  []byte
		legacy []byte
	}
	expectedJournal := make(map[uint64]string)
	publish := func() []publishedFrame {
		frames := make([]publishedFrame, 0, len(fixtures))
		for _, fixture := range fixtures {
			seq, raw := hub.publishBytes([]byte(fixture.raw))
			expectedJournal[seq] = string(spliceSeq([]byte(fixture.raw), seq))
			frames = append(frames, publishedFrame{seq, raw, []byte(fixture.legacy)})
		}
		return frames
	}
	check := func(conn *websocket.Conn, frames []publishedFrame, extended bool) {
		t.Helper()
		for _, frame := range frames {
			_, raw, err := conn.ReadMessage()
			require.NoError(t, err)
			if extended || len(frame.legacy) == 0 {
				require.Equal(t, frame.bytes, raw, "seq %d must be byte-identical", frame.seq)
			} else {
				want := spliceSeq(frame.legacy, frame.seq)
				// RawMessage avoids losing precision on large numbers and keeps
				// nested values intact while comparing the top-level shape.
				var wantFields, gotFields map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(want, &wantFields))
				require.NoError(t, json.Unmarshal(raw, &gotFields))
				require.Equal(t, wantFields, gotFields)
			}
		}
	}

	since := int64(hub.snapshotHead())
	tail := publish()
	boot := f.h.hubs.bootID
	type socket struct {
		conn     *websocket.Conn
		extended bool
	}
	cases := []struct {
		query    string
		extended bool
	}{
		{"", false},
		{"?tool_frame_ext=0", false},
		{"?tool_frame_ext=1&tool_frame_ext=0", false},
		{"?tool_frame_ext=1", true},
	}
	sockets := make([]socket, 0, len(cases))
	for _, tc := range cases {
		dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
		conn, resp, err := dialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/chat/ws"+tc.query, nil)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		require.NoError(t, err, "upgrade with query %q", tc.query)
		t.Cleanup(func() { _ = conn.Close() })
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(busDeliveryTimeout)))
		sendWSAuthFrameDevMode(t, conn)
		_, raw, err := conn.ReadMessage()
		require.NoError(t, err)
		requireServerCapabilitiesFirst(t, raw, tc.query)
		require.JSONEq(t, `{"type":"server_capabilities","send_origin":true}`, string(raw))
		_, raw, err = conn.ReadMessage()
		require.NoError(t, err)
		require.Equal(t, "session_state", decodeWire(t, raw).Type)

		require.NoError(t, conn.WriteJSON(generated.AttachSessionFrame{
			Type: string(generated.WsFrameTypeAttachSession), SessionId: f.sid, SinceSeq: &since, BootId: &boot,
		}))
		_, raw, err = conn.ReadMessage()
		require.NoError(t, err)
		require.Equal(t, "session_state", decodeWire(t, raw).Type)
		check(conn, tail, tc.extended)
		_, raw, err = conn.ReadMessage()
		require.NoError(t, err)
		complete := decodeWire(t, raw)
		require.Equal(t, "catch_up_complete", complete.Type)
		require.Equal(t, "incremental", complete.Mode)
		require.NotNil(t, complete.Seq)
		require.Equal(t, int64(tail[len(tail)-1].seq), *complete.Seq)
		sockets = append(sockets, socket{conn, tc.extended})
	}

	live := publish()
	for _, client := range sockets {
		check(client.conn, live, client.extended)
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for _, entry := range hub.journal {
		if want, ok := expectedJournal[entry.seq]; ok {
			require.Equal(t, want, string(entry.bytes), "delivery must not rewrite journal seq %d", entry.seq)
			delete(expectedJournal, entry.seq)
		}
	}
	require.Empty(t, expectedJournal, "all injected entries must remain in the shared journal")
}
