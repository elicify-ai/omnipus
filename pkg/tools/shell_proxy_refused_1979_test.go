//go:build !windows

package tools

// Issue #1979: an address the proxy refuses, reached by a command of the bash
// tool under Auto-approve, still shows the proxy's 403, and nothing the tool
// returns carries the run's proxy login. Under Auto there is no approval card
// (#2305), and the child gets the proxy URL from sandbox.ChildProxyURL.
//
// The command names only a granted server on this machine (by 0.0.0.0, which
// the child's NO_PROXY list does not hold). That server redirects to an
// internal address on 127.0.0.2 that the command line never names. The proxy
// refuses it before a connection, and the internal server sees nothing.

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// internalTarget1979 is an internal address on 127.0.0.2 that the command line
// never names. It counts accepted connections, which must stay zero.
type internalTarget1979 struct {
	hostPort string
	accepted atomic.Int32
}

type countingListener1979 struct {
	net.Listener
	accepted *atomic.Int32
}

func (l countingListener1979) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err == nil {
		l.accepted.Add(1)
	}
	return conn, err
}

func newInternalTarget1979(t *testing.T) *internalTarget1979 {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.2:0")
	require.NoError(t, err, "setup: listen on internal 127.0.0.2")
	target := &internalTarget1979{hostPort: listener.Addr().String()}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("internal target reached"))
	})}
	go func() {
		_ = server.Serve(countingListener1979{Listener: listener, accepted: &target.accepted})
	}()
	t.Cleanup(func() {
		_ = server.Close()
		_ = listener.Close()
	})
	return target
}

// movedRemote1979 sends every request on to the unnamed internal address and
// counts the requests that came through a forward proxy (they carry
// X-Forwarded-For).
type movedRemote1979 struct {
	base     string
	proxied  atomic.Int32
	internal *internalTarget1979
}

func newMovedRemote1979(t *testing.T) *movedRemote1979 {
	t.Helper()
	remote := &movedRemote1979{internal: newInternalTarget1979(t)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Forwarded-For") != "" {
			remote.proxied.Add(1)
		}
		scheme := "http"
		if strings.HasPrefix(r.URL.Path, "/secure/") || r.URL.Path == "/secure" {
			scheme = "https"
		}
		to := url.URL{Scheme: scheme, Host: remote.internal.hostPort, Path: r.URL.Path, RawQuery: r.URL.RawQuery}
		http.Redirect(w, r, to.String(), http.StatusFound)
	}))
	t.Cleanup(server.Close)
	parsed, err := url.Parse(server.URL)
	require.NoError(t, err)
	remote.base = "http://0.0.0.0:" + parsed.Port()
	return remote
}

func TestShellRefusedThroughProxy_1979_ClearRefusalNoCredentialInResult(t *testing.T) {
	for _, c := range []struct {
		name, command string
		want          []string
	}{
		{"git over http to unnamed internal", "GIT_TERMINAL_PROMPT=0 GIT_CONFIG_NOSYSTEM=1 git clone %s/project.git cloned", []string{"403", "Omnipus refused the connection to"}},
		{"git over https to unnamed internal", "GIT_TERMINAL_PROMPT=0 GIT_CONFIG_NOSYSTEM=1 git clone %s/secure/project.git cloned", []string{"403"}},
		{"curl over http to unnamed internal", "curl -sS -f -L %s/project.git/info/refs", []string{"403"}},
		{"curl over https to unnamed internal", "curl -sS -f -L %s/secure/project.git/info/refs", []string{"403"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			remote := newMovedRemote1979(t)
			tool, ctx, requester, workDir := permTestFixtureNoSandbox(t, ShellModeAuto, true)
			proxy, err := sandbox.NewEgressProxy(nil, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = proxy.Close() })
			tool.proxy = proxy

			baseCommand := fmt.Sprintf(c.command, remote.base)
			if strings.Contains(baseCommand, remote.internal.hostPort) || strings.Contains(baseCommand, "127.0.0.2") {
				t.Fatalf("fixture: the command names the internal address it must not name: %s", baseCommand)
			}
			command := shellProxyCapture1979(baseCommand)
			result := tool.Execute(ctx, map[string]any{"action": "run", "command": command})
			require.NotNil(t, result)
			require.Zero(t, requester.callCount(), "no approval card under Auto")

			credential := shellProxyCredential1979(t, proxy.Addr(), workDir)
			header := proxyLoginHeader1979(t, credential)
			shown := strings.ReplaceAll(result.ForLLM, credential, "<credential>")
			shown = strings.ReplaceAll(shown, header, "<credential header>")
			if !result.IsError {
				t.Errorf("the refused command is not reported as failed:\n%s", shown)
			}
			for _, want := range c.want {
				if !strings.Contains(result.ForLLM, want) {
					t.Errorf("the result does not say %q:\n%s", want, shown)
				}
			}
			texts := map[string]string{"the result for the model": result.ForLLM, "the result for the person": result.ForUser}
			if result.Err != nil {
				texts["the result error"] = result.Err.Error()
			}
			for what, text := range texts {
				noCredentialInResult1979(t, what, text, credential)
			}
			if accepted := remote.internal.accepted.Load(); accepted != 0 {
				t.Errorf("the internal server accepted %d connection(s), want none", accepted)
			}
			if remote.proxied.Load() == 0 {
				t.Error("the named server saw no request through the proxy, so nothing was sent on to the refused address")
			}
		})
	}
}
