//go:build !windows

package tools

import (
	"context"
	cryptorand "crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// Helpers shared by the #2291 proxy test files, extracted unchanged from
// shell_proxy_output_2291_test.go and shell_proxy_withdrawal_2291_test.go
// when those two files were left out for the lead (their removed chat-login
// demand no longer fits #2305 J7). Every helper is defined exactly once.

const proxyBody2291 = "fixture origin response\n"

func proxyOrigin2291(t *testing.T, body string) (string, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	const path = "/fixture"
	proxied, unexpected := new(atomic.Int32), new(atomic.Int32)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != path || r.Header.Get("X-Forwarded-For") == "" {
			unexpected.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		proxied.Add(1)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(origin.Close)
	return origin.URL + path, proxied, unexpected
}

func proxyCommandFixture2291(t *testing.T) (*ExecTool, context.Context, *fakeShellApprovalRequester) {
	t.Helper()
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	tool, ctx, approval, _ := permTestFixtureNoSandbox(t, ShellModeAuto, true)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = proxy.Close() })
	tool.proxy = proxy
	return tool, ctx, approval
}

func waitProxyCommand2291(t *testing.T, done <-chan *ToolResult) *ToolResult {
	t.Helper()
	select {
	case result := <-done:
		require.NotNil(t, result)
		return result
	case <-time.After(25 * time.Second):
		t.Fatal("background command did not complete")
		return nil
	}
}

const curl2291 = "curl -q -fsS --noproxy '' --max-time 10 "

func equalProxyOutput2291(t *testing.T, surface, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s did not match expected output (got %d bytes, want %d)", surface, len(got), len(want))
	}
}

func writeProxyFixture2291(t *testing.T, tool *ExecTool, name, contents string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(tool.workingDir, name), []byte(contents), 0o600))
}

type fixedRandom2291 struct{}

func (fixedRandom2291) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0x5a
	}
	return len(p), nil
}

// withFixedRandom2291 makes the logins minted inside fn made-up, known values:
// sixteen 0x5a bytes. Not for parallel tests.
func withFixedRandom2291(fn func()) {
	saved := cryptorand.Reader
	cryptorand.Reader = fixedRandom2291{}
	defer func() { cryptorand.Reader = saved }()
	fn()
}

var (
	madeUpHex2291       = strings.Repeat("5a", 16)
	madeUpOnceLogin2291 = onceEgressTokenPrefix + madeUpHex2291
)

// requireLoginKeepsWorking2291 probes for as long as the withdrawal rows allow
// a withdrawal to take.
func requireLoginKeepsWorking2291(t *testing.T, tool *ExecTool, login, target string) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		require.Equal(t, http.StatusOK, loginProbe2291(t, tool.proxy.Addr(), login, target),
			"the chat-wide login was withdrawn")
		if !time.Now().Before(deadline) {
			return
		}
	}
}
