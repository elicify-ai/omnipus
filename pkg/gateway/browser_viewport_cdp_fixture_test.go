package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
)

// cdpAnswerHold parks the fixture's ANSWER to the named commands until
// Release, so a test can hold a browser-side flow at a known command instead
// of racing it. Arrival on a held method means the command has been RECEIVED
// and its answer is now parked — whoever sent it sits waiting on the fixture.
// Release lets every parked answer through; t.Cleanup releases and closes the
// endpoint either way.
type cdpAnswerHold struct {
	methods map[string]bool
	mu      sync.Mutex
	arrived map[string]*arrivalSignal
	release chan struct{}
	once    sync.Once
}

// arrivalSignal closes exactly once, on the first received command of its
// method; later commands of the same method only park, never re-signal.
type arrivalSignal struct {
	once sync.Once
	ch   chan struct{}
}

func (a *arrivalSignal) fire()                 { a.once.Do(func() { close(a.ch) }) }
func (a *arrivalSignal) done() <-chan struct{} { return a.ch }

func newCDPAnswerHold(methods ...string) *cdpAnswerHold {
	h := &cdpAnswerHold{
		methods: make(map[string]bool, len(methods)),
		arrived: make(map[string]*arrivalSignal, len(methods)),
		release: make(chan struct{}),
	}
	for _, m := range methods {
		h.methods[m] = true
		h.arrived[m] = &arrivalSignal{ch: make(chan struct{})}
	}
	return h
}

// parks reports whether this command's answer must be held.
func (h *cdpAnswerHold) parks(method string) bool { return h.methods[method] }

// signalArrival marks the first received command of a held method.
func (h *cdpAnswerHold) signalArrival(method string) {
	h.mu.Lock()
	sig := h.arrived[method]
	h.mu.Unlock()
	if sig != nil {
		sig.fire()
	}
}

// Arrived closes when the named held method has been received once and its
// answer is parked. Unknown methods return nil.
func (h *cdpAnswerHold) Arrived(method string) <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	sig := h.arrived[method]
	if sig == nil {
		return nil
	}
	return sig.done()
}

// Release lets every parked answer through. Safe to call more than once.
func (h *cdpAnswerHold) Release() { h.once.Do(func() { close(h.release) }) }

// waitRelease parks the caller until Release or the endpoint's lifetime ends.
func (h *cdpAnswerHold) waitRelease(lifetimeDone <-chan struct{}) bool {
	select {
	case <-h.release:
		return true
	case <-lifetimeDone:
		return false
	}
}

// newViewportCDPEndpoint supplies browser-protocol observations, leaving the
// manager, live view, measured refresh and capture frame machinery real.
//
// It reports two discovery signals. The first, `discovered`, closes on the
// endpoint's FIRST Page.getFrameTree — which chromedp's own session handshake
// sends during manager bootstrap, before any document watch exists; it proves
// the endpoint is up, nothing more. The second, `watchQueried`, closes on the
// SECOND Page.getFrameTree of a session: the attach-time live document watch's
// initialize goroutine queries the frame tree immediately AFTER it has looked
// the panel capture up (program order in initialize), so once this query is
// observed, that lookup has provably run. A fixture that registers its capture
// only after `watchQueried` makes the watch's picture-initialization lookup
// deterministically see no capture, instead of racing the registration by
// microseconds.
func newViewportCDPEndpoint(t *testing.T, pending bool, metricsHooks ...func(int, int, float64)) (string, func(int, int, float64), <-chan struct{}, <-chan struct{}) {
	t.Helper()
	endpoint, observe, discovered, watchQueried, _ := newViewportCDPEndpointWithHolds(t, pending, nil, metricsHooks...)
	return endpoint, observe, discovered, watchQueried
}

// newViewportCDPEndpointWithHolds is newViewportCDPEndpoint with a hold that
// parks the answers of the named methods until hold.Release. Arrival on a held
// method is signalled on hold.Arrived(method) — the sender is parked exactly
// there, so completing other work (a switch-off, a shutdown) before Release
// makes the ordering deterministic instead of timed.
func newViewportCDPEndpointWithHolds(t *testing.T, pending bool, holdMethods []string, metricsHooks ...func(int, int, float64)) (string, func(int, int, float64), <-chan struct{}, <-chan struct{}, *cdpAnswerHold) {
	t.Helper()
	return newViewportCDPEndpointWithInput(t, pending, holdMethods, nil, metricsHooks...)
}

// A hook can leave a single input unanswered or return a CDP error while
// keeping the browser connection available for subsequent release commands.
type fixtureCDPInputHook func(method string, params map[string]json.RawMessage) (skipResponse bool, errorMessage string)

func newViewportCDPEndpointWithInput(t *testing.T, pending bool, holdMethods []string, inputHook fixtureCDPInputHook, metricsHooks ...func(int, int, float64)) (string, func(int, int, float64), <-chan struct{}, <-chan struct{}, *cdpAnswerHold) {
	t.Helper()
	return newViewportCDPEndpointWithTarget(t, pending, holdMethods, inputHook, nil, metricsHooks...)
}

func newViewportCDPEndpointWithTarget(t *testing.T, pending bool, holdMethods []string, inputHook fixtureCDPInputHook, targetID func() string, metricsHooks ...func(int, int, float64)) (string, func(int, int, float64), <-chan struct{}, <-chan struct{}, *cdpAnswerHold) {
	t.Helper()
	return newViewportCDPEndpointWithTraffic(t, pending, holdMethods, inputHook, targetID, nil, metricsHooks...)
}

func newViewportCDPEndpointWithTraffic(t *testing.T, pending bool, holdMethods []string, inputHook fixtureCDPInputHook, targetID func() string, traffic *offerDocumentCDP, metricsHooks ...func(int, int, float64)) (string, func(int, int, float64), <-chan struct{}, <-chan struct{}, *cdpAnswerHold) {
	t.Helper()
	hold := newCDPAnswerHold(holdMethods...)
	lifetime, cancel := context.WithCancel(context.Background())
	var observationMu sync.Mutex
	width, height, scale := 800, 600, 1.0
	ready := make(chan struct{})
	var readyOnce sync.Once
	discovered := make(chan struct{})
	var discoveryOnce sync.Once
	watchQueried := make(chan struct{})
	var watchOnce sync.Once
	frameTreeQueries := make(map[string]int)
	if !pending {
		readyOnce.Do(func() { close(ready) })
	}
	observe := func(w, h int, dpr float64) {
		observationMu.Lock()
		width, height, scale = w, h, dpr
		observationMu.Unlock()
		readyOnce.Do(func() { close(ready) })
	}
	var mu sync.Mutex
	var connections []*websocket.Conn
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var writeMu sync.Mutex
		writeJSON := func(frame any) error {
			writeMu.Lock()
			defer writeMu.Unlock()
			return conn.WriteJSON(frame)
		}
		mu.Lock()
		connections = append(connections, conn)
		mu.Unlock()
		nextSession := 0
		for {
			var command struct {
				ID      int64                      `json:"id"`
				Method  string                     `json:"method"`
				Session string                     `json:"sessionId"`
				Params  map[string]json.RawMessage `json:"params"`
			}
			if err := conn.ReadJSON(&command); err != nil {
				return
			}
			result := map[string]any{}
			switch command.Method {
			case "Target.createTarget":
				result["targetId"] = "verified-target"
				if targetID != nil {
					result["targetId"] = targetID()
				}
			case "Target.createBrowserContext":
				result["browserContextId"] = "fixture-context"
			case "Target.attachToTarget":
				nextSession++
				result["sessionId"] = fmt.Sprintf("fixture-session-%d", nextSession)
			case "Target.getTargets":
				result["targetInfos"] = []any{}
			case "Target.getTargetInfo":
				var id string
				_ = json.Unmarshal(command.Params["targetId"], &id)
				result["targetInfo"] = map[string]any{"targetId": id, "type": "page", "title": "Fixture", "url": "about:blank", "attached": true}
			case "Page.addScriptToEvaluateOnNewDocument":
				result["identifier"] = "fixture-script"
			case "Page.getFrameTree":
				// Fresh fixture targets need no attach-time frame query. The first
				// query per session is chromedp's own attach handshake; a SECOND
				// query on the same session is the live document watch's initialize
				// probe, which ran its capture lookup right before sending it.
				discoveryOnce.Do(func() { close(discovered) })
				mu.Lock()
				frameTreeQueries[command.Session]++
				second := frameTreeQueries[command.Session] == 2
				mu.Unlock()
				if second {
					if traffic != nil {
						traffic.bind(command.Session, writeJSON)
					}
					watchOnce.Do(func() { close(watchQueried) })
					if traffic != nil && !traffic.waitDiscovery(lifetime) {
						return
					}
				}
				loader := "fixture-loader"
				if traffic != nil {
					loader = traffic.currentLoader()
				}
				result["frameTree"] = map[string]any{"frame": map[string]any{"id": "fixture-frame", "loaderId": loader, "url": "about:blank", "securityOrigin": "://", "mimeType": "text/html"}}
			case "Page.createIsolatedWorld":
				if traffic != nil {
					result["executionContextId"] = 71
				}
			case "DOM.getDocument":
				result["root"] = map[string]any{"nodeId": 1, "backendNodeId": 1, "nodeType": 9, "nodeName": "#document", "localName": "", "nodeValue": ""}
			case "Browser.getWindowForTarget":
				result["windowId"] = 1
				result["bounds"] = map[string]any{"windowState": "normal"}
			case "Browser.setWindowBounds":
				if len(metricsHooks) > 0 {
					var bounds struct {
						Width  int `json:"width"`
						Height int `json:"height"`
					}
					_ = json.Unmarshal(command.Params["bounds"], &bounds)
					observationMu.Lock()
					width, height = bounds.Width, bounds.Height
					observationMu.Unlock()
				}
			case "Emulation.setDeviceMetricsOverride", "Emulation.clearDeviceMetricsOverride":
				if len(metricsHooks) > 0 {
					var w, h int
					dpr := 1.0
					if command.Method == "Emulation.setDeviceMetricsOverride" {
						_ = json.Unmarshal(command.Params["width"], &w)
						_ = json.Unmarshal(command.Params["height"], &h)
						_ = json.Unmarshal(command.Params["deviceScaleFactor"], &dpr)
					}
					observationMu.Lock()
					// CDP zero dimensions disable the size override; they do not resize the page to zero.
					if w > 0 {
						width = w
					}
					if h > 0 {
						height = h
					}
					scale = dpr
					actualW, actualH := width, height
					observationMu.Unlock()
					for _, hook := range metricsHooks {
						hook(actualW, actualH, dpr)
					}
				}
			case "Page.getLayoutMetrics":
				select {
				case <-ready:
				case <-lifetime.Done():
					return
				}
				observationMu.Lock()
				result["cssLayoutViewport"] = map[string]any{"pageX": 0, "pageY": 0, "clientWidth": width, "clientHeight": height}
				observationMu.Unlock()
			case "Runtime.evaluate":
				var expression string
				_ = json.Unmarshal(command.Params["expression"], &expression)
				if traffic != nil && strings.Contains(expression, "requestAnimationFrame(") {
					traffic.observePaint()
				}
				result["result"] = viewportRuntimeEvaluate(expression, func() (int, int, float64) {
					observationMu.Lock()
					defer observationMu.Unlock()
					return width, height, scale
				})
			}
			response := map[string]any{"id": command.ID, "result": result}
			if inputHook != nil && strings.HasPrefix(command.Method, "Input.") {
				skip, failure := inputHook(command.Method, command.Params)
				if skip {
					continue
				}
				if failure != "" {
					response = map[string]any{"id": command.ID, "error": map[string]any{"code": -32000, "message": failure}}
				}
			}
			if command.Session != "" {
				response["sessionId"] = command.Session
			}
			if traffic != nil && command.Method == "Page.getLayoutMetrics" {
				if measured := traffic.measurement.Swap(nil); measured != nil {
					// Park only this answer, leaving later paint and navigation
					// observations free to use the same Chrome connection.
					go func() {
						if measured.waitRelease(lifetime.Done()) {
							_ = writeJSON(response)
						}
					}()
					measured.signalArrival(command.Method)
					continue
				}
			}
			if hold.parks(command.Method) {
				hold.signalArrival(command.Method)
				if !hold.waitRelease(lifetime.Done()) {
					return
				}
			}
			if err := writeJSON(response); err != nil {
				return
			}
			if command.Method == "Target.setDiscoverTargets" && command.Session == "" {
				if err := writeJSON(map[string]any{"method": "Target.targetCreated", "params": map[string]any{"targetInfo": map[string]any{"targetId": "verified-target", "type": "page", "title": "Fixture", "url": "about:blank", "attached": false}}}); err != nil {
					return
				}
			}
		}
	}))
	t.Cleanup(func() {
		cancel()
		mu.Lock()
		for _, conn := range connections {
			_ = conn.Close()
		}
		mu.Unlock()
		server.Close()
	})
	return "ws" + strings.TrimPrefix(server.URL, "http") + "/devtools/browser/viewport-fixture", observe, discovered, watchQueried, hold
}

// viewportRuntimeEvaluate answers only the browser JavaScript queries used by
// the viewport lifecycle, keeping the CDP endpoint's main command loop small.
func viewportRuntimeEvaluate(expression string, metrics func() (int, int, float64)) map[string]any {
	switch expression {
	case "self":
		return map[string]any{"type": "object", "className": "Window"}
	case `({width:window.innerWidth,height:window.innerHeight})`:
		width, height, _ := metrics()
		return map[string]any{
			"type":  "object",
			"value": map[string]any{"width": width, "height": height},
		}
	case "window.devicePixelRatio":
		_, _, scale := metrics()
		return map[string]any{"type": "number", "value": scale}
	case "document.title":
		return map[string]any{"type": "string", "value": "Fixture"}
	case "document.location.href", "window.location.href":
		return map[string]any{"type": "string", "value": "about:blank"}
	}
	return map[string]any{"type": "undefined"}
}

// newViewportCDPEndpointURL returns only the WebSocket URL of a measured CDP
// fixture endpoint. The companion discover / watch signals exist for callers
// that need to await specific lifecycle barriers; this caller does not — the
// fixture's t.Cleanup closes them regardless of whether anyone awaits, and
// the endpoint's internal observation logic is independent of the receive.
// The wrapper keeps the call site free of blank identifiers without changing
// the multi-return contract that newViewportCDPEndpoint uses for tests that
// need the full result.
func newViewportCDPEndpointURL(t *testing.T) string {
	t.Helper()
	endpoint, observe, discovered, watchQueried := newViewportCDPEndpoint(t, false)
	_ = observe
	_ = discovered
	_ = watchQueried
	return endpoint
}

// newViewportCDPEndpointURLWithHolds is newViewportCDPEndpointWithHolds for
// callers that need only the endpoint URL and the hold — the companion
// discover / watch signals exist for callers that await specific lifecycle
// barriers, and the fixture's t.Cleanup closes them regardless.
func newViewportCDPEndpointURLWithHolds(t *testing.T, holdMethods []string) (string, *cdpAnswerHold) {
	t.Helper()
	endpoint, observe, discovered, watchQueried, hold := newViewportCDPEndpointWithHolds(t, false, holdMethods)
	_ = observe
	_ = discovered
	_ = watchQueried
	return endpoint, hold
}

// newViewportCDPEndpointURLWithTarget exposes the URL and hold for tests
// that provide per-tab targets but don't wait on the viewport signals.
func newViewportCDPEndpointURLWithTarget(t *testing.T, holdMethods []string, inputHook fixtureCDPInputHook, targetID func() string) (string, *cdpAnswerHold) {
	t.Helper()
	endpoint, observe, discovered, watchQueried, hold := newViewportCDPEndpointWithTarget(t, false, holdMethods, inputHook, targetID)
	_ = observe
	_ = discovered
	_ = watchQueried
	return endpoint, hold
}
