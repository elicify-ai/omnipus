// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// fakechrome is a Chrome test double at the process edge: it speaks the
// Chromium --remote-debugging-pipe protocol (NUL-delimited JSON over fd 3 in
// / fd 4 out — pkg/tools/browser/cdppipe frame.go) well enough for a chromedp
// driver to connect, create a page, evaluate expressions and capture
// screenshots. It is NOT a mock of any Omnipus package: the code under test
// (the stage-2 preview_document Chrome branch) runs for real and is observed
// through this double's CDP conversation.
//
// Behaviour is scripted by environment variables so a test stays in control
// of the conversation without editing this file:
//
//	FAKECHROME_PAGES        number of pages the document reports (default 1)
//	FAKECHROME_EVAL         JSON file: [{"match": "<regex over the JS expression>", "reply": <json value>}]
//	FAKECHROME_SCREENSHOT   path of a PNG to answer Page.captureScreenshot with
//	                        (default: a generated 2x2 PNG)
//	FAKECHROME_LOG          file to append every received CDP method line to
//
// Built by the owning test via `go build` (pkg/mcp's stub_mcp_server shape).
package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"regexp"
	"strconv"
	"sync"
	"time"
)

// cdpMessage is one flattened CDP message. Only the fields the double needs
// are modelled; unknown params pass through untouched.
type cdpMessage struct {
	ID     int            `json:"id"`
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
	// SessionID carries the flattened-session id on both commands and events.
	SessionID string `json:"sessionId"`
}

const (
	fdRead  = 3 // parent -> browser
	fdWrite = 4 // browser -> parent
)

var (
	writeMu sync.Mutex
	out     io.Writer
	logFile *os.File

	pages      = 1
	screenshot []byte
	evalRules  []evalRule
)

type evalRule struct {
	Match *regexp.Regexp
	Value any
}

func main() {
	if v := os.Getenv("FAKECHROME_PAGES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			pages = n
		}
	}
	if p := os.Getenv("FAKECHROME_SCREENSHOT"); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			screenshot = b
		}
	}
	if len(screenshot) == 0 {
		screenshot = tinyPNG()
	}
	if p := os.Getenv("FAKECHROME_EVAL"); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			var raw []struct {
				Match string `json:"match"`
				Reply any    `json:"reply"`
			}
			if json.Unmarshal(b, &raw) == nil {
				for _, r := range raw {
					if re, err := regexp.Compile(r.Match); err == nil {
						evalRules = append(evalRules, evalRule{Match: re, Value: r.Reply})
					}
				}
			}
		}
	}
	if p := os.Getenv("FAKECHROME_LOG"); p != "" {
		if f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			logFile = f
		}
	}

	in := os.NewFile(uintptr(fdRead), "cdp-in")
	outW := os.NewFile(uintptr(fdWrite), "cdp-out")
	out = outW

	reader := bufio.NewReader(in)
	for {
		frame, err := reader.ReadBytes(0x00)
		if len(frame) > 0 && frame[len(frame)-1] == 0x00 {
			handle(frame[:len(frame)-1])
			continue
		}
		if err != nil {
			return // pipe closed: clean end
		}
	}
}

func handle(payload []byte) {
	var msg cdpMessage
	if err := json.Unmarshal(payload, &msg); err != nil {
		return // not a command we can answer; ignore
	}
	logLine(msg.Method)
	switch msg.Method {
	case "Target.getTargets", "Target.getBrowserTargets":
		reply(msg.ID, map[string]any{"targetInfos": []any{map[string]any{
			"targetId": "fake-page-target", "type": "page", "title": "render",
			"url": "about:blank", "attached": false,
		}}})
	case "Target.createTarget":
		reply(msg.ID, map[string]any{"targetId": "fake-page-target"})
		// Flat sessions: announce the page target as attached so the driver
		// gets a sessionId to talk to it with.
		emit("Target.attachedToTarget", map[string]any{
			"sessionId": "fake-session-page",
			"targetInfo": map[string]any{
				"targetId": "fake-page-target", "type": "page", "title": "render",
				"url": "about:blank", "attached": true,
			},
			"waitingForDebugger": false,
		})
	case "Target.attachToTarget":
		reply(msg.ID, map[string]any{"sessionId": "fake-session-page"})
	case "Target.setAutoAttach", "Target.exposeDevToolsProtocol", "Target.setDiscoverTargets":
		reply(msg.ID, map[string]any{})
	case "Page.enable", "Page.disable", "Runtime.enable", "Log.enable",
		"Network.enable", "Emulation.setDeviceMetricsOverride",
		"Emulation.setTouchEmulationEnabled", "Page.setLifecycleEventsEnabled",
		"Runtime.runIfWaitingForDebugger":
		reply(msg.ID, map[string]any{})
	case "Page.navigate":
		url, _ := msg.Params["url"].(string)
		reply(msg.ID, map[string]any{"frameId": "fake-frame", "loaderId": "fake-loader"})
		emitOn(msg.SessionID, "Page.frameNavigated", map[string]any{
			"frame": map[string]any{"frameId": "fake-frame", "loaderId": "fake-loader", "url": url, "mimeType": "text/html"},
		})
		emitOn(msg.SessionID, "Page.loadEventFired", map[string]any{"timestamp": float64(time.Now().UnixMilli())})
	case "Runtime.evaluate":
		expr, _ := msg.Params["expression"].(string)
		reply(msg.ID, map[string]any{"result": evalResult(expr)})
	case "Page.captureScreenshot":
		reply(msg.ID, map[string]any{"data": base64.StdEncoding.EncodeToString(screenshot)})
	case "Browser.getVersion":
		reply(msg.ID, map[string]any{
			"product":         "FakeChrome/131.0.6778.108",
			"revision":        "@fake",
			"userAgent":       "Mozilla/5.0 FakeChrome",
			"jsVersion":       "13.0.0",
			"protocolVersion": "1.3",
		})
	default:
		// Anything else: acknowledge with an empty result so a driver's
		// command sequence can proceed end to end.
		reply(msg.ID, map[string]any{})
	}
}

// evalResult answers Runtime.evaluate from the scripted rules; the first
// matching rule wins, and the default answer is the configured page count as
// a JSON number string (drivers commonly parse numbers out of evaluate).
func evalResult(expr string) map[string]any {
	for _, r := range evalRules {
		if r.Match.MatchString(expr) {
			return map[string]any{"type": jsonTypeOf(r.Value), "value": r.Value}
		}
	}
	return map[string]any{"type": "number", "value": pages}
}

func jsonTypeOf(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case float64, int:
		return "number"
	case bool:
		return "boolean"
	default:
		return "object"
	}
}

func reply(id int, result any) {
	b, err := json.Marshal(map[string]any{"id": id, "result": result})
	if err != nil {
		return
	}
	writeFrame(b)
}

func emit(method string, params any) { emitOn("", method, params) }

func emitOn(sessionID, method string, params any) {
	m := map[string]any{"method": method, "params": params}
	if sessionID != "" {
		m["sessionId"] = sessionID
	}
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	writeFrame(b)
}

// writeFrame writes one NUL-delimited CDP frame to fd 4 (cdppipe framing).
func writeFrame(payload []byte) {
	if bytes.IndexByte(payload, 0x00) >= 0 {
		return // refuse to corrupt the stream (frame.go's invariant)
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	_, _ = out.Write(payload)
	_, _ = out.Write([]byte{0x00})
}

func logLine(method string) {
	if logFile == nil {
		return
	}
	fmt.Fprintf(logFile, "%s\n", method)
}

// tinyPNG renders a real 2x2 PNG so consumers can decode it for real.
func tinyPNG() []byte {
	im := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for x := 0; x < 2; x++ {
		for y := 0; y < 2; y++ {
			im.Set(x, y, color.RGBA{R: 200, G: 20, B: 20, A: 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, im)
	return buf.Bytes()
}
