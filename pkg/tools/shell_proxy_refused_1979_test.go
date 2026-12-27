//go:build !windows

package tools

// Issue #1979: an address the proxy refuses, reached by a command of the bash
// tool with network access, still shows the proxy's 403, and nothing the tool
// returns carries the run's proxy credential.
//
// The command names a server on this machine (by 0.0.0.0, which the child's
// NO_PROXY list does not hold), so that is the address the approval grants; the
// server sends the command on to refused.invalid, which the proxy refuses by
// name before any lookup.

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// newMovedRemote1979 sends every request on to refused.invalid and counts the
// requests that came through a forward proxy (they carry X-Forwarded-For).
func newMovedRemote1979(t *testing.T) (address string, proxied *atomic.Int32) {
	t.Helper()
	proxied = &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Forwarded-For") != "" {
			proxied.Add(1)
		}
		to := url.URL{Scheme: "http", Host: "refused.invalid", Path: r.URL.Path, RawQuery: r.URL.RawQuery}
		http.Redirect(w, r, to.String(), http.StatusFound)
	}))
	t.Cleanup(server.Close)
	parsed, err := url.Parse(server.URL)
	require.NoError(t, err)
	return "http://0.0.0.0:" + parsed.Port() + "/project.git", proxied
}

func TestShellRefusedThroughProxy_1979_ClearRefusalNoCredentialInResult(t *testing.T) {
	for _, c := range []struct {
		name, command string
		want          []string
	}{
		{"git", "GIT_TERMINAL_PROMPT=0 GIT_CONFIG_NOSYSTEM=1 git clone %s cloned", []string{"403", "not in allow-list"}},
		{"curl", "curl -sS -f -L %s/info/refs", []string{"403"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			address, proxied := newMovedRemote1979(t)
			tool, ctx, requester, _ := permTestFixtureNoSandbox(t, ShellModeAuto, true)
			proxy, err := sandbox.NewEgressProxy(nil, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = proxy.Close() })
			tool.proxy = proxy

			result := tool.Execute(ctx, map[string]any{"action": "run", "command": fmt.Sprintf(c.command, address)})
			require.NotNil(t, result)

			// The session's one credential is the one this run used.
			require.Equal(t, 1, requester.callCount(), "the network access is asked for once")
			credentials := tool.approvalGrants.NetworkTokensForSession("session-1")
			require.Len(t, credentials, 1, "the approval gives the session one proxy credential")
			credential := credentials[0]
			require.GreaterOrEqual(t, len(credential), 16, "credential too short to check the result for it")
			header := base64.StdEncoding.EncodeToString([]byte(credential + ":"))

			shown := strings.ReplaceAll(result.ForLLM, credential, "<credential>")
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
				noCredentialInResult1979(t, what+" (header value)", text, header)
			}
			if proxied.Load() == 0 {
				t.Error("the named server saw no request through the proxy, so nothing was sent on to the refused address")
			}
		})
	}
}
