package images

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/color"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

func laneCLog(t *testing.T) func() string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "image-caller.jsonl")
	if err := logger.EnableFileLogging(path); err != nil {
		t.Fatalf("capture package logger: %v", err)
	}
	level := logger.GetLevel()
	logger.SetLevel(logger.DEBUG)
	t.Cleanup(func() { logger.DisableFileLogging(); logger.SetLevel(level) })
	t.Cleanup(logger.DisableConsole())
	return func() string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read image caller log: %v", err)
		}
		return string(data)
	}
}

func laneCNoLogStrings(t *testing.T, log string, forbidden ...string) {
	t.Helper()
	for _, value := range forbidden {
		if strings.Contains(log, value) {
			t.Errorf("unexpected private fixture value in image caller log: %q", value)
		}
	}
}

func laneCLogLines(log string, tokens ...string) []string {
	var matching []string
	for line := range strings.SplitSeq(log, "\n") {
		matched := true
		for _, token := range tokens {
			if !strings.Contains(line, token) {
				matched = false
				break
			}
		}
		if matched {
			matching = append(matching, line)
		}
	}
	return matching
}

// T-19 / S-25: a picture plus exact token values still arrives with 8 MiB of
// extra fields, and a call-id control proves the log capture was listening.
func TestLaneC2310DropsLargeUntrustedMetadataAndKeepsPictureAndTokens(t *testing.T) {
	p := laneCProbes[0]
	pic := laneCPNG(t, 1, 1, color.Black)
	const marker = "PRIVATE-UNKNOWN-PICTURE-ANSWER-FIELD"
	item := map[string]any{
		"b64_json": base64.StdEncoding.EncodeToString(pic), "media_type": "image/png",
		"image_edit_details": strings.Repeat("x", 8*laneCMiB-len(marker)) + marker,
	}
	body := laneCAnswer(t, item, map[string]any{"prompt_tokens": 9, "completion_tokens": 7, "total_tokens": 17, "price": 99})
	readLog := laneCLog(t)
	srv, count := laneCRespond(t, 200, body)
	got, err := laneCCaller(t, laneCConnection(p.provider, int64(len(pic))), srv.URL, laneCGuard).Create(laneCWithGuard(t), laneCRequest(p))
	in, out, total := 9, 7, 17 // Deliberately non-additive: do not estimate or replace it.
	laneCResult(t, got, err, pic, [3]*int{&in, &out, &total})
	if n := count.Load(); n != 1 {
		t.Errorf("provider requests = %d, want 1", n)
	}
	log := readLog()
	if !strings.Contains(log, laneCCallID) {
		t.Error("image call id control missing from captured log")
	}
	laneCNoLogStrings(t, log, marker, laneCPrompt, laneCKey, base64.StdEncoding.EncodeToString(pic))
}

// T-21: send a real request and capture its complete-write and end lines.
// A provider echo of a made-up key must be masked but harmless text retained.
func TestLaneC2310HTTPErrorLogsCleanReasonKindAndStatusNotInError(t *testing.T) {
	p := laneCProbes[0]
	const marker = "SECRET-TEXT"
	body := laneCJSON(t, map[string]any{"error": map[string]any{"message": marker + " " + laneCKey}})
	readLog := laneCLog(t)
	request := laneCRequest(p)
	pic := laneCPNG(t, 1, 1, color.Black)
	second := laneCJPEG(t, color.White)
	request.Images = []Input{{Data: pic, MIMEType: "image/png"}, {Data: second, MIMEType: "image/jpeg"}}
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		laneCWireImages(t, p, laneCReadObject(t, r), request.Images)
		w.WriteHeader(http.StatusInternalServerError)
		laneCWrite(t, w, body)
	}))
	t.Cleanup(srv.Close)
	got, err := laneCCaller(t, laneCConnection(p.provider, 1024), srv.URL, laneCGuard).Create(laneCWithGuard(t), request)
	if n := count.Load(); n != 1 {
		t.Errorf("provider requests = %d, want 1", n)
	}
	e := laneCFailure(t, got, err, CaseProviderError, "other")
	if e.Error() != "provider_error" || e.Status != 500 {
		t.Errorf("error string/status = %q/%d; want provider_error/500 (status log-only)", e.Error(), e.Status)
	}
	log := readLog()
	laneCNoLogStrings(t, log, laneCPrompt, laneCKey, base64.StdEncoding.EncodeToString(pic))
	if got := laneCLogLines(log, laneCCallID, marker, "500", "other"); len(got) != 1 {
		t.Errorf("end lines with call id, clean reason, status and kind = %d; want 1 (log: %s)", len(got), log)
	}
	lines := laneCLogLines(log, laneCCallID)
	if len(lines) != 2 || !strings.Contains(lines[0], p.provider) || !strings.Contains(lines[0], p.model) || !strings.Contains(lines[1], marker) {
		t.Fatalf("call receipts = %v; want a complete-write line with provider/model followed by the outcome", lines)
	}
	var written struct {
		ImagesSHA256 []string `json:"images_sha256"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &written); err != nil {
		t.Fatalf("decode complete-write receipt: %v", err)
	}
	// The wire assertion above checks unchanged bytes and their order. The
	// lead ruling requires the two lower-case SHA-256 values in that order.
	a, b := sha256.Sum256(pic), sha256.Sum256(second)
	want := []string{hex.EncodeToString(a[:]), hex.EncodeToString(b[:])}
	if !reflect.DeepEqual(written.ImagesSHA256, want) {
		t.Errorf("images_sha256 = %q, want ordered lower-case hashes %q", written.ImagesSHA256, want)
	}
}

// T-21: distinguish a failed preflight and an actual partial write from the
// full-write control above. The TCP reset case must observe an errored write.
func TestLaneC2310NoWriteReceiptForVetoOrPartialWrite(t *testing.T) {
	p := laneCProbes[0]
	for _, partial := range []bool{false, true} {
		name := "pre-send veto"
		if partial {
			name = "partial write"
		}
		t.Run(name, func(t *testing.T) {
			readLog := laneCLog(t)
			var entered atomic.Int32
			var reset atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				entered.Add(1)
				if !partial {
					t.Error("veto reached HTTP server")
					return
				}
				laneCResetDuringWrite(t, w, r, &reset)
			}))
			t.Cleanup(srv.Close)
			c := laneCConnection(p.provider, 1024)
			req := laneCRequest(p)
			wroteRequest := make(chan error, 1)
			ctx := httptrace.WithClientTrace(laneCWithGuard(t), &httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
				select {
				case wroteRequest <- info.Err:
				default:
				}
			}})
			if partial {
				// Exceed TCP buffers so the transport cannot finish the upload
				// before the loopback server reads one byte and resets it.
				req.Prompt = strings.Repeat("x", 12*laneCMiB)
			} else {
				c.Recheck = func() error { return NewError(CaseProviderRemoved, 0, "") }
			}
			res, err := laneCCaller(t, c, srv.URL, laneCGuard).Create(ctx, req)
			if partial {
				select {
				case writeErr := <-wroteRequest:
					if entered.Load() != 1 || !reset.Load() || writeErr == nil {
						t.Errorf("partial-write fixture: count=%d reset=%v write error=%v; want one origin, reset and failed write", entered.Load(), reset.Load(), writeErr)
					}
				case <-ctx.Done():
					t.Error("no client write observation for real partial write")
				}
				laneCFailure(t, res, err, CaseDropped, "connection_dropped")
			} else {
				if entered.Load() != 0 {
					t.Errorf("requests on veto = %d, want 0", entered.Load())
				}
				laneCFailure(t, res, err, CaseProviderRemoved, "not_set_up")
			}
			if lines := laneCLogLines(readLog(), laneCCallID); len(lines) != 1 {
				t.Errorf("call receipts = %v, want exactly one outcome without a complete-write receipt", lines)
			}
		})
	}
}

func laneCResetDuringWrite(t *testing.T, w http.ResponseWriter, r *http.Request, reset *atomic.Bool) {
	t.Helper()
	if _, err := io.ReadFull(r.Body, make([]byte, 1)); err != nil {
		t.Errorf("fixture could not read first uploaded byte: %v", err)
		return
	}
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		t.Errorf("fixture hijack: %v", err)
		return
	}
	if tcp, ok := conn.(*net.TCPConn); !ok {
		t.Errorf("fixture connection = %T, want TCP", conn)
	} else if err := tcp.SetLinger(0); err != nil {
		t.Errorf("fixture could not configure TCP reset: %v", err)
	} else {
		reset.Store(true)
	}
	if err := conn.Close(); err != nil {
		t.Errorf("fixture TCP reset: %v", err)
	}
}

// 18:01Z: an unrelated credential-store failure is still sign_in_ended.
// Recheck runs first and has precedence, retaining the exact original error.
func TestLaneC2310RefreshFailureIsLoggedUnlessRecheckVetoWins(t *testing.T) {
	p := laneCProbes[1]
	const cause = "credential store unreadable"
	for _, veto := range []bool{false, true} {
		name := "refresh failure"
		if veto {
			name = "Recheck wins"
		}
		t.Run(name, func(t *testing.T) {
			readLog := laneCLog(t)
			srv, calls := laneCRespond(t, 500, nil)
			var order []string
			block := errors.New("address changed after sign-in began")
			c := laneCConnection(p.provider, 1024)
			c.SignIn = func() (string, string, error) {
				order = append(order, "signin")
				return "", "", errors.New(cause + " " + laneCKey)
			}
			c.Recheck = func() error {
				order = append(order, "recheck")
				if veto {
					return block
				}
				return nil
			}
			res, err := laneCCaller(t, c, srv.URL, laneCGuard).Create(laneCWithGuard(t), laneCRequest(p))
			if !reflect.DeepEqual(order, []string{"signin", "recheck"}) {
				t.Errorf("auth callback order = %v, want [signin recheck]", order)
			}
			if n := calls.Load(); n != 0 {
				t.Errorf("requests on sign-in failure = %d, want 0", n)
			}
			if veto {
				if err != block || res.Data != nil || res.Usage != (Usage{}) { //nolint:errorlint // FR-16 requires the exact Recheck error even when sign-in failed.
					t.Errorf("veto = %v with %d image bytes, want identical Recheck error and zero Result", err, len(res.Data))
				}
				return
			}
			laneCFailure(t, res, err, CaseSignInEnded, "sign_in_again")
			log := readLog()
			if lines := laneCLogLines(log, laneCCallID, cause); len(lines) != 1 {
				t.Errorf("log lines with call id and sign-in cause = %d, want 1", len(lines))
			}
			laneCNoLogStrings(t, log, laneCKey, laneCToken, laneCAccount)
		})
	}
}

// 18:09Z: a caller deadline is Stop too, unlike the adapter's own timeout.
func TestLaneC2310CallerDeadlineIsStopAndLoggedAsStopped(t *testing.T) {
	p := laneCProbes[0]
	picture := laneCPNG(t, 1, 1, color.White)
	answer := laneCRecordedAnswer(t, p, picture, p.createTokens)
	readLog := laneCLog(t)
	closed := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		laneCDrain(t, r)
		laneCPartial(t, w, answer)
		laneCHoldResponse(t, r)
		closed <- struct{}{}
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	got, err := laneCCaller(t, laneCConnection(p.provider, int64(len(picture))), srv.URL, laneCGuard).Create(ctx, laneCRequest(p))
	if ctx.Err() != context.DeadlineExceeded || !errors.Is(err, context.Canceled) || got.Data != nil || got.Usage != (Usage{}) {
		t.Errorf("caller deadline: ctx=%v Create=%v bytes=%d usage=%v; want context.Canceled, no result", ctx.Err(), err, len(got.Data), got.Usage)
	}
	select {
	case <-closed:
	case <-time.After(laneCGuard):
		t.Fatal("server did not observe interrupted read after caller deadline")
	}
	if lines := laneCLogLines(strings.ToLower(readLog()), laneCCallID, "stopped"); len(lines) != 1 {
		t.Errorf("stopped outcome lines = %d, want 1 for the caller deadline", len(lines))
	}
}

// 18:12Z: constructor-time proxy errors are safe Not reached failures.
func TestLaneC2310InvalidProxyIsNotReachedWithNoCredentialLeak(t *testing.T) {
	readLog := laneCLog(t)
	const password = "invented-proxy-password"
	c := laneCConnection("openrouter", 1024)
	c.Proxy = "http://made-up-user:" + password + "@["
	caller, err := NewCaller(c)
	if caller != nil {
		t.Errorf("invalid proxy created a %T caller, want none", caller)
	}
	e := laneCFailure(t, Result{}, err, CaseNotReached, "connection_dropped")
	if e.Error() != "not_reached" || e.Status != 0 {
		t.Errorf("invalid proxy public error/status = %q/%d, want not_reached/0", e.Error(), e.Status)
	}
	const control = "lane-c proxy log capture control"
	logger.Info(control)
	log := readLog()
	if !strings.Contains(log, control) {
		t.Error("proxy log capture control missing")
	}
	laneCNoLogStrings(t, log, password, c.Proxy)
}
