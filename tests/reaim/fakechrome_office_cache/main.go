// A process-edge CDP fixture for the AD-9 noCache transport test. It follows
// fakechrome_office's pipe/navigation pattern but supplies the new third state
// field without editing that original fixture. It does not import Omnipus.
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
	"strings"
	"time"
)

type script struct {
	Fields  int    `json:"fields"`
	NoCache bool   `json:"noCache"`
	Log     string `json:"log"`
}

type message struct {
	ID        int            `json:"id"`
	Method    string         `json:"method"`
	Params    map[string]any `json:"params"`
	SessionID string         `json:"sessionId"`
}

type fixture struct {
	out     io.Writer
	log     *os.File
	script  script
	ready   bool
	outcome string
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println("FakeChrome/131.0.6778.108")
		return
	}
	self, err := os.Executable()
	if err != nil {
		panic(err)
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(self), "cache-chrome.script.json"))
	if err != nil {
		panic(err)
	}
	f := &fixture{out: os.NewFile(4, "cdp-out")}
	if parseErr := json.Unmarshal(data, &f.script); parseErr != nil {
		panic(parseErr)
	}
	f.log, err = os.OpenFile(f.script.Log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		panic(err)
	}
	defer f.log.Close()
	in := bufio.NewReader(os.NewFile(3, "cdp-in"))
	for {
		frame, err := in.ReadBytes(0)
		if err != nil {
			return
		}
		var msg message
		if err := json.Unmarshal(frame[:len(frame)-1], &msg); err != nil {
			panic(err)
		}
		f.handle(msg)
	}
}

func (f *fixture) send(value map[string]any) {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	if _, err := f.out.Write(append(data, 0)); err != nil {
		os.Exit(1)
	}
}

func (f *fixture) reply(msg message, result any) {
	value := map[string]any{"id": msg.ID, "result": result}
	if msg.SessionID != "" {
		value["sessionId"] = msg.SessionID
	}
	f.send(value)
}

func (f *fixture) event(session, method string, params any) {
	value := map[string]any{"method": method, "params": params}
	if session != "" {
		value["sessionId"] = session
	}
	f.send(value)
}

func (f *fixture) frame(session, url string) {
	f.event(session, "Page.frameNavigated", map[string]any{"frame": map[string]any{
		"id": "cache-frame", "loaderId": "cache-loader", "url": url, "mimeType": "text/html",
	}})
}

func (f *fixture) handle(msg message) {
	fmt.Fprintln(f.log, "recv "+msg.Method)
	switch msg.Method {
	case "Target.getTargets", "Target.getBrowserTargets":
		f.reply(msg, map[string]any{"targetInfos": []any{map[string]any{
			"targetId": "cache-target", "type": "page", "title": "cache fixture", "url": "about:blank", "attached": false,
		}}})
	case "Target.createTarget":
		f.reply(msg, map[string]any{"targetId": "cache-target"})
		f.event("", "Target.attachedToTarget", map[string]any{
			"sessionId": "cache-session", "targetInfo": map[string]any{
				"targetId": "cache-target", "type": "page", "title": "cache fixture", "url": "about:blank", "attached": true,
			}, "waitingForDebugger": false,
		})
	case "Target.attachToTarget":
		f.reply(msg, map[string]any{"sessionId": "cache-session"})
	case "Runtime.enable":
		f.reply(msg, map[string]any{})
		if msg.SessionID != "" {
			f.frame(msg.SessionID, "about:blank")
		}
	case "Page.navigate":
		url, _ := msg.Params["url"].(string)
		f.reply(msg, map[string]any{"frameId": "cache-frame", "loaderId": "cache-loader"})
		f.frame(msg.SessionID, url)
		f.event(msg.SessionID, "Page.frameStartedLoading", map[string]any{"frameId": "cache-frame"})
		f.event(msg.SessionID, "Page.lifecycleEvent", map[string]any{"frameId": "cache-frame", "name": "init", "loaderId": "cache-loader"})
		f.event(msg.SessionID, "Network.requestWillBeSent", map[string]any{
			"requestId": "cache-loader", "loaderId": "cache-loader", "frameId": "cache-frame", "type": "Document",
			"request": map[string]any{"url": url, "method": "GET"},
		})
		f.event(msg.SessionID, "Page.loadEventFired", map[string]any{"timestamp": float64(time.Now().UnixMilli())})
		f.ready = true
	case "Runtime.evaluate":
		expression, _ := msg.Params["expression"].(string)
		f.reply(msg, map[string]any{"result": f.evaluate(expression)})
	case "Page.captureScreenshot":
		var picture bytes.Buffer
		im := image.NewRGBA(image.Rect(0, 0, 1, 1))
		im.Set(0, 0, color.RGBA{R: 3, G: 4, B: 5, A: 255})
		if err := png.Encode(&picture, im); err != nil {
			panic(err)
		}
		f.reply(msg, map[string]any{"data": base64.StdEncoding.EncodeToString(picture.Bytes())})
	case "Browser.getVersion":
		f.reply(msg, map[string]any{"product": "FakeChrome/131.0.6778.108", "revision": "@fixture", "protocolVersion": "1.3", "userAgent": "FakeChrome", "jsVersion": "13"})
	default:
		f.reply(msg, map[string]any{})
	}
}

func (f *fixture) evaluate(expression string) map[string]any {
	object := func(value any) map[string]any { return map[string]any{"type": "object", "value": value} }
	switch {
	case strings.Contains(expression, "postMessage") && strings.Contains(expression, "omnipus-office-render"):
		f.outcome = "rendered"
		fmt.Fprintln(f.log, "render-input")
		return map[string]any{"type": "number", "value": 0}
	case strings.Contains(expression, "__omnipusOfficeRenderBytes"):
		return map[string]any{"type": "number", "value": 0}
	case strings.Contains(expression, "__omnipusOfficeRender"):
		state := []string{fmt.Sprint(f.ready), f.outcome}
		if f.script.Fields == 3 {
			state = append(state, fmt.Sprint(f.script.NoCache))
		}
		fmt.Fprintf(f.log, "state=%s\n", strings.Join(state, "/"))
		return object(state)
	case strings.Contains(expression, "data-office-page"):
		return object([][]string{{"0", "0", "960", "540", "", "Sheet1", "2", "3", "2", "3"}})
	default:
		return map[string]any{"type": "undefined"}
	}
}
