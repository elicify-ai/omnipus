package mcp

// calltool_arguments_test.go — issue #2339: Manager.CallTool forwarded a nil
// arguments map into CallToolParams, and the SDK put JSON null on the wire
// ("arguments":null). Strict servers reject null where their input schema
// requires an object, so a tool call without arguments fails against them.
// The manager must send an empty JSON object when the caller passes no
// arguments, and leave provided arguments untouched.
//
// The assertion is on the RAW JSON body the server received — captured at the
// net/http layer before any Go decoding — not on a decoded Go value.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// rawArgsCapture is a minimal MCP Streamable-HTTP server (same shape as
// fakeStreamableHTTPServer in ingest_bound_test.go) that additionally records
// the raw body of every tools/call request it receives.
type rawArgsCapture struct {
	mu     sync.Mutex
	bodies []string
}

type rawCallReq struct {
	Method string `json:"method"`
	Params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"params"`
}

// lastToolsCall parses the most recent tools/call body and returns the raw
// arguments JSON exactly as it arrived on the wire.
func (c *rawArgsCapture) lastToolsCall(t *testing.T) (toolName, rawArgs string) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := len(c.bodies) - 1; i >= 0; i-- {
		var req rawCallReq
		if err := json.Unmarshal([]byte(c.bodies[i]), &req); err != nil {
			continue
		}
		if req.Method == "tools/call" {
			return req.Params.Name, string(req.Params.Arguments)
		}
	}
	t.Fatalf("no tools/call request captured; bodies seen: %d", len(c.bodies))
	return "", ""
}

func TestCallTool_NilArgumentsGoOutAsEmptyObject(t *testing.T) {
	capture := &rawArgsCapture{}
	result := func(id json.RawMessage, res any) []byte {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": res})
		return b
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req rawCallReq
		if err := json.Unmarshal(body, &req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var id json.RawMessage
		var envelope struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(body, &envelope); err == nil {
			id = envelope.ID
		}
		if len(id) == 0 || string(id) == "null" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "raw-args-session")
			_, _ = w.Write(result(id, map[string]any{
				"protocolVersion": "2025-03-26",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "raw-args", "version": "0"},
			}))
		case "tools/list":
			_, _ = w.Write(result(id, map[string]any{
				"tools": []map[string]any{{
					"name":        "echo",
					"description": "echoes its arguments back",
					"inputSchema": map[string]any{"type": "object"},
				}},
			}))
		case "tools/call":
			capture.mu.Lock()
			capture.bodies = append(capture.bodies, string(body))
			capture.mu.Unlock()
			_, _ = w.Write(result(id, map[string]any{
				"content": []map[string]any{{"type": "text", "text": "ok"}},
			}))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	mgr := NewManager()
	t.Cleanup(func() { _ = mgr.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := mgr.ConnectServer(ctx, "raw", config.MCPServerConfig{
		Type: "http", URL: srv.URL, Enabled: true,
	}); err != nil {
		t.Fatalf("ConnectServer: %v", err)
	}

	t.Run("no arguments: the wire must carry an empty object", func(t *testing.T) {
		if _, err := mgr.CallTool(ctx, "raw", "echo", nil); err != nil {
			t.Fatalf("CallTool with nil arguments: %v", err)
		}
		name, rawArgs := capture.lastToolsCall(t)
		if name != "echo" {
			t.Fatalf("tools/call reached the server for tool %q, want echo", name)
		}
		if rawArgs == "" {
			t.Fatalf("server received NO arguments field at all; a strict server that requires an object still refuses this")
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, []byte(rawArgs)); err != nil {
			t.Fatalf("arguments on the wire is not valid JSON: %q (%v)", rawArgs, err)
		}
		if compact.String() != "{}" {
			t.Fatalf("server received raw arguments %s, want {} — strict servers reject this", compact.String())
		}
	})

	t.Run("provided arguments are unchanged", func(t *testing.T) {
		if _, err := mgr.CallTool(ctx, "raw", "echo", map[string]any{"k": "v"}); err != nil {
			t.Fatalf("CallTool with arguments: %v", err)
		}
		_, rawArgs := capture.lastToolsCall(t)
		var compact bytes.Buffer
		if err := json.Compact(&compact, []byte(rawArgs)); err != nil {
			t.Fatalf("arguments on the wire is not valid JSON: %q (%v)", rawArgs, err)
		}
		if compact.String() != `{"k":"v"}` {
			t.Fatalf("server received raw arguments %s, want {\"k\":\"v\"}", compact.String())
		}
	})
}
