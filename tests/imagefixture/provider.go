//go:build s1seams

package imagefixture

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	Provider = "openrouter"
	Address  = "https://openrouter.ai/api/v1/images"
	Model    = "openai/gpt-image-2.6-flare"
)

// Request is observed at the HTTP destination, not at the address hook.
// Cookies and authorization headers are deliberately not captured.
type Request struct {
	Method, Path string
	Fields       map[string]any
}

// Reply holds a single HTTP response at its last byte, if Release is set.
// Flushed says the prefix was written; Exited says whether the request context
// was canceled before the handler was allowed to write the last byte.
type Reply struct {
	Status  int
	Body    []byte
	Release <-chan struct{}
	Flushed chan<- error
	Exited  chan<- bool

	// CutShort advertises the full Body length and closes before its last byte.
	CutShort bool
}

type Server struct {
	URL string

	mu   sync.Mutex
	seen []Request
}

func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.seen...)
}

func NewServer(t *testing.T, reply func(Request) Reply) *Server {
	t.Helper()
	s := &Server{}
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var fields map[string]any
		if err := json.NewDecoder(r.Body).Decode(&fields); err != nil {
			http.Error(w, "fixture: expected one JSON image request", http.StatusBadRequest)
			return
		}
		req := Request{Method: r.Method, Path: r.URL.Path, Fields: fields}
		s.mu.Lock()
		s.seen = append(s.seen, req)
		s.mu.Unlock()
		writeReply(w, r, reply(req))
	}))
	s.URL = h.URL
	t.Cleanup(h.Close)
	return s
}

func writeReply(w http.ResponseWriter, r *http.Request, reply Reply) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(reply.Body)))
	if reply.CutShort {
		w.Header().Set("Connection", "close")
		w.WriteHeader(reply.Status)
		_, _ = w.Write(reply.Body[:len(reply.Body)-1])
		return
	}
	w.WriteHeader(reply.Status)
	if reply.Release == nil {
		_, _ = w.Write(reply.Body)
		return
	}
	last := len(reply.Body) - 1
	_, writeErr := w.Write(reply.Body[:last])
	flushErr := http.NewResponseController(w).Flush()
	if writeErr != nil {
		flushErr = writeErr
	}
	reply.Flushed <- flushErr
	select {
	case <-r.Context().Done():
		reply.Exited <- true
	case <-reply.Release:
		_, _ = w.Write(reply.Body[last:])
		reply.Exited <- false
	}
}

// Picture makes distinct, real PNGs without external test data.
func Picture(t *testing.T, ink color.NRGBA) []byte {
	t.Helper()
	pic := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	pic.SetNRGBA(1, 1, ink)
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, pic))
	return b.Bytes()
}

// Answer encodes the OpenRouter recorded response envelope. The usage JSON
// is independently specified by each test and can deliberately omit fields.
func Answer(pngBytes []byte, usage string) []byte {
	return fmt.Appendf(nil, `{"data":[{"b64_json":%q,"media_type":"image/png"}],"usage":%s}`,
		base64.StdEncoding.EncodeToString(pngBytes), usage)
}

func ReadBytes(t *testing.T, r io.Reader) []byte {
	t.Helper()
	b, err := io.ReadAll(r)
	require.NoError(t, err)
	return b
}
