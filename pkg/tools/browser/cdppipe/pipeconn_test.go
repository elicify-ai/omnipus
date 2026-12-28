package cdppipe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/cdp/jsonv2"
	"github.com/chromedp/chromedp"
)

// newLinkedPipeConns builds two connections wired to each other through a pair of
// os.Pipe channels, simulating chromedp (client) and Chrome (server) over the
// real NUL-delimited framing without launching a browser.
func newLinkedPipeConns(t *testing.T) (client, server *chromedp.PipeConn, closeAll func()) {
	t.Helper()
	aR, aW, err := os.Pipe() // client -> server
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	bR, bW, err := os.Pipe() // server -> client
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	client = chromedp.NewPipeConn(bR, aW) // writes to server via aW, reads from server via bR
	server = chromedp.NewPipeConn(aR, bW) // writes to client via bW, reads from client via aR
	closeAll = func() {
		client.Close()
		server.Close()
	}
	return client, server, closeAll
}

// TestPipeConn_FramingRoundTrip streams a sequence of representative CDP
// messages — commands, results, an event (no id), a session-scoped message, and
// an error — back-to-back through the pipe and verifies each decodes intact on
// the far end, proving frame boundaries and field fidelity.
func TestPipeConn_FramingRoundTrip(t *testing.T) {
	msgs := []*cdproto.Message{
		{ID: 1, Method: "Page.navigate", Params: jsonv2.Value(`{"url":"https://example.com"}`)},
		{ID: 1, Result: jsonv2.Value(`{"frameId":"F1","loaderId":"L1"}`)},
		// Event: has Method, no ID — the shape a Page.screencastFrame arrives as.
		{Method: "Page.screencastFrame", SessionID: "S1", Params: jsonv2.Value(`{"data":"QUFBQQ==","sessionId":7}`)},
		{
			ID:        42,
			SessionID: "S2",
			Method:    "Input.dispatchMouseEvent",
			Params:    jsonv2.Value(`{"type":"mousePressed","x":10,"y":20}`),
		},
		{ID: 7, Error: &cdproto.Error{Code: -32000, Message: "boom"}},
	}

	client, server, closeAll := newLinkedPipeConns(t)
	defer closeAll()

	go func() {
		for _, m := range msgs {
			if err := client.Write(context.Background(), m); err != nil {
				t.Errorf("write: %v", err)
				return
			}
		}
	}()

	for i, want := range msgs {
		var got cdproto.Message
		if err := server.Read(context.Background(), &got); err != nil {
			t.Fatalf("read msg %d: %v", i, err)
		}
		assertMessageEqual(t, i, want, &got)
	}
}

// TestPipeConn_ConcurrentRequests fires many concurrent request writes at a
// single fake-Chrome responder and confirms each response is matched back to its
// request by id, while interleaved events are dispatched to the event path. This
// exercises the write mutex (frame atomicity under concurrency), request/response
// id matching, and event dispatch — all over the real framing.
func TestPipeConn_ConcurrentRequests(t *testing.T) {
	const n = 64

	client, server, closeAll := newLinkedPipeConns(t)
	defer closeAll()

	var wg sync.WaitGroup

	// Fake Chrome: read each request, echo a result with the same id, and emit
	// an interleaved event after every request.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			var req cdproto.Message
			if err := server.Read(context.Background(), &req); err != nil {
				return // pipe closed at end of test
			}
			if req.ID == 0 {
				continue
			}
			resp := &cdproto.Message{ID: req.ID, Result: jsonv2.Value(fmt.Sprintf(`{"echo":%d}`, req.ID))}
			if err := server.Write(context.Background(), resp); err != nil {
				return
			}
			ev := &cdproto.Message{Method: "Test.tick", Params: jsonv2.Value(`{}`)}
			if err := server.Write(context.Background(), ev); err != nil {
				return
			}
		}
	}()

	// Client demux: single reader routes responses by id and counts events.
	var (
		mu       sync.Mutex
		pending  = make(map[int64]chan *cdproto.Message)
		eventCnt int64
		readerWG sync.WaitGroup
	)
	register := func(id int64) chan *cdproto.Message {
		ch := make(chan *cdproto.Message, 1)
		mu.Lock()
		pending[id] = ch
		mu.Unlock()
		return ch
	}
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		for {
			msg := new(cdproto.Message)
			if err := client.Read(context.Background(), msg); err != nil {
				return
			}
			if msg.ID != 0 {
				mu.Lock()
				ch := pending[msg.ID]
				delete(pending, msg.ID)
				mu.Unlock()
				if ch != nil {
					ch <- msg
				}
				continue
			}
			if msg.Method != "" {
				atomic.AddInt64(&eventCnt, 1)
			}
		}
	}()

	// Concurrent request senders, each with a unique id.
	var reqWG sync.WaitGroup
	errs := make(chan error, n)
	for i := 1; i <= n; i++ {
		reqWG.Add(1)
		go func(id int64) {
			defer reqWG.Done()
			ch := register(id)
			req := &cdproto.Message{ID: id, Method: "Test.echo", Params: jsonv2.Value(`{}`)}
			if err := client.Write(context.Background(), req); err != nil {
				errs <- fmt.Errorf("id %d write: %w", id, err)
				return
			}
			select {
			case resp := <-ch:
				if resp.ID != id {
					errs <- fmt.Errorf("id %d got response id %d", id, resp.ID)
					return
				}
				var body struct {
					Echo int64 `json:"echo"`
				}
				if err := json.Unmarshal(resp.Result, &body); err != nil {
					errs <- fmt.Errorf("id %d bad result %q: %w", id, resp.Result, err)
					return
				}
				if body.Echo != id {
					errs <- fmt.Errorf("id %d echo mismatch: got %d", id, body.Echo)
				}
			case <-time.After(10 * time.Second):
				errs <- fmt.Errorf("id %d timed out waiting for response", id)
			}
		}(int64(i))
	}

	reqWG.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	// Tear down the pipes so the reader + fake-Chrome goroutines exit.
	closeAll()
	readerWG.Wait()
	wg.Wait()

	if got := atomic.LoadInt64(&eventCnt); got == 0 {
		t.Errorf("expected interleaved events to be dispatched, got %d", got)
	}
}

// TestPipeConn_MessageBoundaries covers what ends a message: a clean end of the
// stream after one, a stream that breaks off inside one, and a zero byte in the
// data, which must never reach the pipe as the byte that ends a message.
func TestPipeConn_MessageBoundaries(t *testing.T) {
	t.Run("end of the stream after a message", func(t *testing.T) {
		client, server, closeAll := newLinkedPipeConns(t)
		defer closeAll()
		want := &cdproto.Message{ID: 1}
		if err := client.Write(context.Background(), want); err != nil {
			t.Fatalf("write: %v", err)
		}
		client.Close()
		var got cdproto.Message
		if err := server.Read(context.Background(), &got); err != nil {
			t.Fatalf("read: %v", err)
		}
		assertMessageEqual(t, 0, want, &got)
		if err := server.Read(context.Background(), &got); !errors.Is(err, io.EOF) {
			t.Fatalf("read at the end = %v, want io.EOF", err)
		}
	})

	t.Run("stream breaks off inside a message", func(t *testing.T) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.WriteString(`{"id":9}`); err != nil {
			t.Fatal(err)
		}
		w.Close()
		_, unused, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		conn := chromedp.NewPipeConn(r, unused)
		defer conn.Close()
		var got cdproto.Message
		if err := conn.Read(context.Background(), &got); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("read of half a message = %v, want io.ErrUnexpectedEOF", err)
		}
	})

	t.Run("zero byte in the data", func(t *testing.T) {
		if err := sendOne(t, &cdproto.Message{Method: "A\x00b", Params: jsonv2.Value(`{"k":"\u0000"}`)}); err != nil {
			t.Fatal(err)
		}
		// A raw zero byte is no JSON, so it is refused and nothing is sent.
		if err := sendOne(t, &cdproto.Message{ID: 3, Params: jsonv2.Value("\"a\x00b\"")}); err == nil {
			t.Fatal("a raw zero byte was sent")
		}
	})
}

// TestPipeConn_LargeMessage sends a message many times larger than the buffers
// on the way, like a picture of a page.
func TestPipeConn_LargeMessage(t *testing.T) {
	picture := strings.Repeat("QUJD", 4<<20) // 16 MiB
	if err := sendOne(t, &cdproto.Message{ID: 5, Result: jsonv2.Value(`{"data":"` + picture + `"}`)}); err != nil {
		t.Fatal(err)
	}
}

// sendOne writes the message to a linked pair, reads it on the other side and
// checks that it is the same and that exactly one message arrived. It returns
// the error of the write.
func sendOne(t *testing.T, msg *cdproto.Message) error {
	t.Helper()
	client, server, closeAll := newLinkedPipeConns(t)
	defer closeAll()
	written := make(chan error, 1)
	go func() {
		written <- client.Write(context.Background(), msg)
		client.Close()
	}()
	var got cdproto.Message
	readErr := server.Read(context.Background(), &got)
	if err := <-written; err != nil {
		if !errors.Is(readErr, io.EOF) {
			t.Errorf("a refused message still sent something: %v %+v", readErr, got)
		}
		return err
	}
	if readErr != nil {
		t.Fatalf("read: %v", readErr)
	}
	assertMessageEqual(t, 0, msg, &got)
	if err := server.Read(context.Background(), &got); !errors.Is(err, io.EOF) {
		t.Errorf("after the message = %v, want io.EOF", err)
	}
	return nil
}

func assertMessageEqual(t *testing.T, idx int, want, got *cdproto.Message) {
	t.Helper()
	if got.ID != want.ID {
		t.Errorf("msg %d: ID = %d, want %d", idx, got.ID, want.ID)
	}
	if got.SessionID != want.SessionID {
		t.Errorf("msg %d: SessionID = %q, want %q", idx, got.SessionID, want.SessionID)
	}
	if got.Method != want.Method {
		t.Errorf("msg %d: Method = %q, want %q", idx, got.Method, want.Method)
	}
	if !jsonEqual(t, want.Params, got.Params) {
		t.Errorf("msg %d: Params = %q, want %q", idx, got.Params, want.Params)
	}
	if !jsonEqual(t, want.Result, got.Result) {
		t.Errorf("msg %d: Result = %q, want %q", idx, got.Result, want.Result)
	}
	switch {
	case want.Error == nil && got.Error != nil:
		t.Errorf("msg %d: unexpected Error %+v", idx, got.Error)
	case want.Error != nil && got.Error == nil:
		t.Errorf("msg %d: missing Error, want %+v", idx, want.Error)
	case want.Error != nil && got.Error != nil:
		if got.Error.Code != want.Error.Code || got.Error.Message != want.Error.Message {
			t.Errorf("msg %d: Error = %+v, want %+v", idx, got.Error, want.Error)
		}
	}
}

// jsonEqual compares two raw JSON byte slices for semantic equality (whitespace
// and key order insensitive). Empty on both sides is equal.
func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	var av, bv any
	if len(a) > 0 {
		if err := json.Unmarshal(a, &av); err != nil {
			t.Fatalf("invalid json %q: %v", a, err)
		}
	}
	if len(b) > 0 {
		if err := json.Unmarshal(b, &bv); err != nil {
			t.Fatalf("invalid json %q: %v", b, err)
		}
	}
	return reflect.DeepEqual(av, bv)
}
