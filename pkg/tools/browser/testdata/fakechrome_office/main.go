// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// fakechrome is a Chrome test double at the process edge: it speaks the
// Chromium --remote-debugging-pipe protocol (NUL-delimited JSON over fd 3 in
// / fd 4 out — pkg/tools/browser/cdppipe frame.go) well enough for a chromedp
// driver to connect, create a page, navigate, evaluate expressions and capture
// screenshots. It is NOT a mock of any Omnipus package: the code under test
// (the stage-2 preview_document Chrome branch) runs for real and is observed
// through this double's CDP conversation.
//
// Scripting goes through a sibling script file, NOT the environment: the real
// managed launch path scrubs the child environment down to the closed
// allowlist (cdppipe allocator.go: sandbox.ScrubGatewayEnv() + the HOME/XDG
// overrides), so env-var knobs would never reach the double — and an env
// hook that bypassed the scrub would falsify the very path under test. The
// test writes fakechrome.script.json next to the double's executable:
//
//	{
//	  "log":      "<path>",   // append every received CDP method line here
//	  "hostPage": true,       // simulate A1's Office render host page
//	  "format":   "docx",     // which viewer the simulated page drew
//	  "pages":    1           // how many [data-office-page] elements it marks
//	}
//
// In host-page mode the double speaks the render page's protocol
// (src/office-render/protocol.ts, A1 lane) the way a real page would be
// observed over CDP: after the render input is posted
// ({source: "omnipus-office-render", type: "render", format, bytes}) it
// reports "rendered", and the boxes query finds `pages` marked
// [data-office-page] elements — Word ones with data-page-aspect, PowerPoint
// ones without (slides need no stored aspect). It never runs real JavaScript:
// every reply is the scripted protocol answer.
//
// With no script file the double answers every Runtime.evaluate with
// "undefined" — a missing script is a loud failure, never a plausible number.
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
	"path/filepath"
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

// script is the double's behaviour, written by the owning test next to the
// executable (the launch path scrubs the environment — see the package doc).
type script struct {
	Log      string `json:"log"`
	HostPage bool   `json:"hostPage"`
	Format   string `json:"format"`
	Pages    int    `json:"pages"`
	// ValidateZip makes the simulated page judge the handed-over bytes the
	// way a reader of an OOXML package must: a package that is not a whole
	// zip (no end-of-central-directory record, or fewer bytes than the
	// renderer announced) is reported "failed" instead of "rendered".
	ValidateZip bool `json:"validateZip"`
}

// hostPageState is the simulated render page's protocol state.
type hostPageState struct {
	ready   bool   // the page posted "ready" (it is open and listening)
	outcome string // "", "rendered" or "failed" (protocol.ts host messages)
}

const (
	fdRead  = 3 // parent -> browser
	fdWrite = 4 // browser -> parent

	// hostPageRequestID is the paused request for the host page document.
	hostPageRequestID = "fake-request-hostpage"
)

var (
	writeMu sync.Mutex
	out     io.Writer
	logFile *os.File

	screenshot []byte
	scr        script
	page       hostPageState
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		// The resolver executes every candidate binary with --version before
		// trusting it (exec_resolver.go FIX-CRIT-001); answer like Chrome.
		fmt.Println("FakeChrome/131.0.6778.108")
		return
	}
	loadScript()
	if len(screenshot) == 0 {
		screenshot = tinyPNG()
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

// loadScript reads fakechrome.script.json from the double's own folder.
func loadScript() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "fakechrome.script.json"))
	if err != nil {
		return // no script: every evaluate answers undefined
	}
	_ = json.Unmarshal(b, &scr)
	if scr.Pages < 1 {
		scr.Pages = 1
	}
	if p := scr.Log; p != "" {
		if f, openErr := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); openErr == nil {
			logFile = f
		}
	}
}

func handle(payload []byte) {
	var msg cdpMessage
	if err := json.Unmarshal(payload, &msg); err != nil {
		return // not a command we can answer; ignore
	}
	logLine("recv " + msg.Method + " sess=" + msg.SessionID)
	switch msg.Method {
	case "Target.getTargets", "Target.getBrowserTargets":
		replyOn(msg.SessionID, msg.ID, map[string]any{"targetInfos": []any{map[string]any{
			"targetId": "fake-page-target", "type": "page", "title": "render",
			"url": "about:blank", "attached": false,
		}}})
	case "Target.createTarget":
		replyOn(msg.SessionID, msg.ID, map[string]any{"targetId": "fake-page-target"})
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
		replyOn(msg.SessionID, msg.ID, map[string]any{"sessionId": "fake-session-page"})
	case "Target.setAutoAttach", "Target.exposeDevToolsProtocol", "Target.setDiscoverTargets":
		replyOn(msg.SessionID, msg.ID, map[string]any{})
	case "Runtime.enable":
		replyOn(msg.SessionID, msg.ID, map[string]any{})
		if scr.HostPage && msg.SessionID != "" {
			// Announce the blank page's top frame. A real Chrome reports the
			// initial about:blank navigation once a driver attaches; chromedp
			// learns the frame id only from Page.frameNavigated
			// (target.go pageEvent sets the target's current frame), and its
			// Navigate reads that frame before it starts listening. Announce
			// HERE, not at Target.attachToTarget: an event emitted with the
			// attach reply races the driver's session registration (the event
			// is read before the reply's goroutine has registered the session,
			// so chromedp drops it) — while the session's first command is
			// proof the registration already happened.
			announceFrame(msg.SessionID, "about:blank")
		}
	case "Page.enable", "Page.disable", "Log.enable",
		"Network.enable", "Emulation.setDeviceMetricsOverride",
		"Emulation.setTouchEmulationEnabled", "Page.setLifecycleEventsEnabled",
		"Runtime.runIfWaitingForDebugger", "Page.addScriptToEvaluateOnNewDocument",
		"Fetch.enable", "Fetch.failRequest":
		replyOn(msg.SessionID, msg.ID, map[string]any{})
	case "Fetch.fulfillRequest":
		replyOn(msg.SessionID, msg.ID, map[string]any{})
		// The host page's script can run (and post "ready") only once its
		// document has been served. A real Chrome cannot report the page
		// ready before the renderer answered the paused request, so neither
		// does the double: without this answer the page never becomes ready
		// and the render times out. (Same rule as testdata/fakechrome.)
		if id, _ := msg.Params["requestId"].(string); scr.HostPage && id == hostPageRequestID {
			page.ready = true
		}
	case "Page.navigate":
		url, _ := msg.Params["url"].(string)
		replyOn(msg.SessionID, msg.ID, map[string]any{"frameId": "fake-frame", "loaderId": "fake-loader"})
		if scr.HostPage {
			// A real Chrome announces the navigation as a full event
			// sequence; chromedp's Navigate blocks until it has seen the
			// request, the "init" lifecycle event and the load event for the
			// frame (chromedp.go responseAction). Emit the same sequence on
			// the same ids. The frame announce comes FIRST: the Navigate
			// wait keys both the "init" lifecycle event and the request off
			// the frame id, and learns it from Page.frameNavigated — emitting
			// the announce after them leaves the wait unable to recognise
			// either one, and Navigate never returns.
			announceFrame(msg.SessionID, url)
			emitOn(msg.SessionID, "Page.frameStartedLoading", map[string]any{"frameId": "fake-frame"})
			emitOn(msg.SessionID, "Page.lifecycleEvent", map[string]any{
				"frameId": "fake-frame", "name": "init", "loaderId": "fake-loader",
			})
			emitOn(msg.SessionID, "Network.requestWillBeSent", map[string]any{
				"requestId": "fake-loader", "loaderId": "fake-loader",
				"frameId": "fake-frame", "type": "Document",
				"request": map[string]any{"url": url, "method": "GET"},
			})
			emitOn(msg.SessionID, "Page.loadEventFired", map[string]any{"timestamp": float64(time.Now().UnixMilli())})
			// The real page fetches the host document over the network; the
			// renderer intercepts every request in process (fetch domain) and
			// answers it from the SPA handler. Surface the same paused request
			// so the real interception code runs against the double too. The
			// page turns ready only when that request is answered (see the
			// Fetch.fulfillRequest case), as in a real Chrome.
			emitOn(msg.SessionID, "Fetch.requestPaused", map[string]any{
				"requestId": hostPageRequestID,
				"request":   map[string]any{"url": url, "method": "GET"},
				"frameId":   "fake-frame",
				"resourceType": func() string {
					if filepath.Base(url) == "office-render.html" {
						return "Document"
					}
					return "Other"
				}(),
			})
		}
	case "Runtime.evaluate":
		expr, _ := msg.Params["expression"].(string)
		replyOn(msg.SessionID, msg.ID, map[string]any{"result": evalResult(expr)})
	case "Page.captureScreenshot":
		replyOn(msg.SessionID, msg.ID, map[string]any{"data": base64.StdEncoding.EncodeToString(screenshot)})
	case "Browser.getVersion":
		replyOn(msg.SessionID, msg.ID, map[string]any{
			"product":         "FakeChrome/131.0.6778.108",
			"revision":        "@fake",
			"userAgent":       "Mozilla/5.0 FakeChrome",
			"jsVersion":       "13.0.0",
			"protocolVersion": "1.3",
		})
	default:
		// Anything else: acknowledge with an empty result so a driver's
		// command sequence can proceed end to end.
		replyOn(msg.SessionID, msg.ID, map[string]any{})
	}
}

// evalResult answers Runtime.evaluate. In host-page mode the simulated page's
// protocol answers come first; anything unrecognized answers "undefined" so a
// broken script or an unexpected driver query fails loudly instead of
// returning a plausible number nothing derived. Every dispatch decision is
// logged so a hung conversation can be triaged from the double's log alone.
func evalResult(expr string) map[string]any {
	if scr.HostPage {
		switch {
		case has(expr, "postMessage") && has(expr, "omnipus-office-render"):
			// The render input: {source: "omnipus-office-render", type:
			// "render", format, bytes} posted to the parent (protocol.ts
			// parseRenderRequest's shape). Checked FIRST: the expression also
			// carries the byte-slot name below. A real page now draws the file
			// and reports "rendered".
			if scr.ValidateZip && !handedZipIsWhole() {
				logLine("eval:render-input -> failed (not a whole zip package)")
				page.outcome = "failed"
				return numberResult(0)
			}
			logLine("eval:render-input -> rendered")
			page.outcome = "rendered"
			return numberResult(0)
		case has(expr, "__omnipusOfficeRenderBytes"):
			// The byte-chunk shuffling expressions (init, atob chunks, the
			// final delete) — the page code's own plumbing. They end in `0`.
			logLine("eval:bytes-chunk")
			recordByteSlot(expr)
			return numberResult(0)
		case has(expr, "__omnipusOfficeRender"):
			// The recorder-state poll: [ready, outcome] — the two fields the
			// renderer's recorder object tracks (office_render.go).
			logLine("eval:recorder-state ready=" + strconv.FormatBool(page.ready) + " outcome=" + page.outcome)
			return objectResult([]string{strconv.FormatBool(page.ready), page.outcome})
		case has(expr, "data-office-page"):
			// The boxes query: one 10-string row per marked page element, in
			// document order (readOfficeBoxes' contract): x, y, w, h, aspect,
			// sheet name, rows/cols shown, rows/cols total.
			boxes := scriptedBoxes()
			logLine("eval:boxes rows=" + strconv.Itoa(len(boxes)))
			return objectResult(boxes)
		}
		logLine("eval:UNMATCHED expr=" + truncate(expr, 80))
	}
	return map[string]any{"type": "undefined"}
}

var (
	slotRe  = regexp.MustCompile(`new Uint8Array\((\d+)\)`)
	chunkRe = regexp.MustCompile(`atob\("([^"]*)"\).*b\[(\d+) \+ i\]`)
	// handed is the byte slot as the page would hold it (renderer's
	// postOfficeBytes: init to the full length, then chunks at offsets).
	handed    []byte
	handedLen int
	received  int
)

// recordByteSlot rebuilds the byte slot from the renderer's plumbing
// expressions: the init (announced length) and every base64 chunk.
func recordByteSlot(expr string) {
	if m := slotRe.FindStringSubmatch(expr); m != nil {
		handedLen, _ = strconv.Atoi(m[1])
		handed, received = make([]byte, handedLen), 0
		return
	}
	if m := chunkRe.FindStringSubmatch(expr); m != nil {
		off, _ := strconv.Atoi(m[2])
		raw, err := base64.StdEncoding.DecodeString(m[1])
		if err != nil || off+len(raw) > len(handed) {
			return
		}
		copy(handed[off:], raw)
		received += len(raw)
	}
}

// handedZipIsWhole reports whether the handed bytes are a whole zip: every
// announced byte arrived, and the end-of-central-directory record (PK 05 06)
// sits within its allowed tail window.
func handedZipIsWhole() bool {
	if handedLen == 0 || received != handedLen {
		return false
	}
	tail := handed
	if len(tail) > 22+0xFFFF {
		tail = tail[len(tail)-(22+0xFFFF):]
	}
	return bytes.Contains(tail, []byte{'P', 'K', 5, 6})
}

// truncate cuts s to at most n runes for one log line.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// scriptedBoxes lays out the marked [data-office-page] elements the way the
// host page draws them: full-width pages stacked top to bottom. Word pages
// carry their data-page-aspect (A4 proportion); PowerPoint slides are drawn
// at their slide size with no stored aspect.
func scriptedBoxes() [][]string {
	var boxes [][]string
	y := 0.0
	for i := 0; i < scr.Pages; i++ {
		w, h, aspect := 960.0, 540.0, ""
		if scr.Format == "docx" {
			w, h = 794, 1123 // A4 at 96 dpi
			aspect = strconv.FormatFloat(h/w, 'f', 6, 64)
		}
		boxes = append(boxes, []string{
			fmtNumber(0), fmtNumber(y), fmtNumber(w), fmtNumber(h), aspect,
			"", "", "", "", "",
		})
		y += h + 24 // the page's vertical gap between documents pages
	}
	return boxes
}

func fmtNumber(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func has(s, sub string) bool { return len(s) >= len(sub) && bytes.Contains([]byte(s), []byte(sub)) }

func numberResult(n int) map[string]any {
	return map[string]any{"type": "number", "value": n}
}

func objectResult(v any) map[string]any {
	return map[string]any{"type": "object", "value": v}
}

func reply(id int, result any) {
	b, err := json.Marshal(map[string]any{"id": id, "result": result})
	if err != nil {
		return
	}
	writeFrame(b)
}

// replyOn answers a session-scoped command: the flat protocol routes a reply
// to its target by the sessionId, so a session answer without it never
// reaches the target executor's pending listener (chromedp browser.go routes
// sessionId-tagged messages through the target, bare ones through the
// browser).
func replyOn(sessionID string, id int, result any) {
	m := map[string]any{"id": id, "result": result}
	if sessionID != "" {
		m["sessionId"] = sessionID
	}
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	writeFrame(b)
}

// announceFrame tells the driver the target's top frame is now at url (the
// only event that updates chromedp's current-frame id, Target.pageEvent).
func announceFrame(sessionID, url string) {
	emitOn(sessionID, "Page.frameNavigated", map[string]any{
		"frame": map[string]any{
			"id": "fake-frame", "loaderId": "fake-loader",
			"url": url, "mimeType": "text/html",
		},
	})
}

func emit(method string, params any) { emitOn("", method, params) }

func emitOn(sessionID, method string, params any) {
	logLine("emit " + method + " sess=" + sessionID)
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
