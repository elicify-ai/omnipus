package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"
	"github.com/stretchr/testify/require"
)

// S-028.4 / FR-028: force an unreadable answer from a real Chrome, at the
// transport edge. The registry, live evaluate tool and result handling stay real.
// A successful control and the original response prove that this is neither a
// broken browser setup nor a substitute for the script's actual execution.
func TestParity_S028_4_UnreadableScriptResult_IsFailedCallNotNull(t *testing.T) {
	registry, mgr := parityRegistry(t)
	fault := &s028UnreadableReply{}
	mgr.pipeLauncherFn = func(ctx context.Context, path string, cfg pipeLaunchConfig) (*pipeLaunchResult, error) {
		return s028LaunchRealChrome(ctx, path, cfg, fault)
	}
	pages := parityPages(t)
	parityNavigate(t, registry, pages.MainURL("/scripted"))
	control := parityExec(t, registry, "browser_evaluate", map[string]any{"js": "2"})
	require.NotNil(t, control)
	require.False(t, control.IsError, "fixture: the same real transport and tool evaluate the control: %s", control.ForLLM)
	var value struct {
		Result int `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(control.ForLLM), &value))
	require.Equal(t, 2, value.Result, "fixture: the control's result reached the real tool unchanged")
	require.False(t, fault.consumed.Load(), "fixture: the control did not consume the fault")

	fault.armed.Store(true)
	result := parityExec(t, registry, "browser_evaluate", map[string]any{"js": "1"})
	require.True(t, fault.originalWasOne.Load(), "fixture: Chrome actually answered 1 before its result was made unreadable")
	require.True(t, fault.consumed.Load(), "fixture: the one fault reached this call's exact response")
	require.NotNil(t, result)
	require.True(t, result.IsError, "S-028.4: an unreadable script result is a failed call, never a successful null: %s", result.ForLLM)
	require.True(t, strings.HasPrefix(result.ForLLM, "browser_evaluate:"), "S-028.4: the error names its tool: %s", result.ForLLM)
	require.NotRegexp(t, `"?result"?\s*:\s*null`, result.ForLLM, "S-028.4: no result:null success substitute")
	// No fixed message is specified. Its meaning must name failed handling of
	// the result, not expose only the browser decoder's raw error.
	words := strings.ToLower(result.ForLLM)
	require.Contains(t, words, "result", "S-028.4: say which part failed")
	require.Regexp(t, `handl|process`, words, "S-028.4: describe handling the result, not only a raw decoder error")
	require.Regexp(t, `failed|could not|couldn't|unable`, words, "S-028.4: say that handling failed")
}

type s028UnreadableReply struct {
	chromedp.Transport
	armed          atomic.Bool
	command        atomic.Int64
	consumed       atomic.Bool
	originalWasOne atomic.Bool
}

func (f *s028UnreadableReply) Write(ctx context.Context, message *cdproto.Message) error {
	if f.armed.Load() && string(message.Method) == "Runtime.evaluate" {
		var args struct {
			Expression string `json:"expression"`
		}
		if err := json.Unmarshal(message.Params, &args); err != nil {
			return fmt.Errorf("fixture: read outgoing evaluate arguments: %w", err)
		}
		if args.Expression == "1" {
			f.command.Store(message.ID)
		}
	}
	return f.Transport.Write(ctx, message)
}

func (f *s028UnreadableReply) Read(ctx context.Context, message *cdproto.Message) error {
	if err := f.Transport.Read(ctx, message); err != nil {
		return err
	}
	id := f.command.Load()
	if id != 0 && message.ID == id && f.consumed.CompareAndSwap(false, true) {
		var original struct {
			Result struct {
				Type  string          `json:"type"`
				Value json.RawMessage `json:"value"`
			} `json:"result"`
		}
		if err := json.Unmarshal(message.Result, &original); err != nil {
			return fmt.Errorf("fixture: read real Chrome response before the fault: %w", err)
		}
		f.originalWasOne.Store(original.Result.Type == "number" && string(original.Result.Value) == "1")
		// Valid transport envelope, but an unreadable runtime result: the type
		// discriminator must be a string, not a boolean.
		message.Result = []byte(`{"result":{"type":false}}`)
	}
	return nil
}

// A private loopback websocket is used only to wrap the real Chrome transport
// on all supported platforms. No production launcher or transport is changed.
func s028LaunchRealChrome(start context.Context, path string, cfg pipeLaunchConfig, fault *s028UnreadableReply) (*pipeLaunchResult, error) {
	root, rootCancel := chromedp.NewContext(context.Background())
	lifetime, stop := context.WithCancel(context.Background())
	args := append([]string(nil), cfg.args...)
	args = append(args, "--remote-debugging-port=0", "--remote-debugging-address=127.0.0.1",
		"--no-first-run", "--no-default-browser-check", "--user-data-dir="+cfg.userDataDir, "about:blank")
	cmd := exec.CommandContext(lifetime, path, args...)
	cmd.Env = append(os.Environ(), cfg.env...)
	if err := cmd.Start(); err != nil {
		rootCancel()
		stop()
		return nil, fmt.Errorf("fixture: start real Chrome: %w", err)
	}
	done := make(chan struct{})
	var waitErr error
	go func() { waitErr = cmd.Wait(); close(done) }()
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			rootCancel()
			stop()
			<-done
		})
	}
	started := false
	defer func() {
		if !started {
			cancel()
		}
	}()
	var address string
	for address == "" {
		raw, err := os.ReadFile(filepath.Join(cfg.userDataDir, "DevToolsActivePort"))
		if err == nil {
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) == 2 && strings.HasPrefix(lines[1], "/devtools/browser/") {
				address = "ws://127.0.0.1:" + strings.TrimSpace(lines[0]) + strings.TrimSpace(lines[1])
				break
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("fixture: read Chrome's private endpoint: %w", err)
		}
		select {
		case <-start.Done():
			return nil, fmt.Errorf("fixture: Chrome endpoint did not become ready: %w", start.Err())
		case <-done:
			return nil, fmt.Errorf("fixture: Chrome ended before its endpoint became ready: %w", waitErr)
		case <-time.After(20 * time.Millisecond):
		}
	}
	conn, err := remote.DialContext(start, address)
	if err != nil {
		return nil, fmt.Errorf("fixture: connect to the real Chrome endpoint: %w", err)
	}
	fault.Transport = conn
	browser, err := chromedp.NewBrowserTransport(root, fault)
	if err != nil {
		closeErr := conn.Close()
		return nil, fmt.Errorf("fixture: attach the real Chrome transport: %w (close: %w)", err, closeErr)
	}
	chromedp.FromContext(root).Browser = browser
	started = true
	return &pipeLaunchResult{rootCtx: root, cancel: cancel, cmd: cmd, browser: browser}, nil
}
