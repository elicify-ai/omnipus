//go:build !windows

package tools

// Issue #1979: a git clone run by the bash tool with network access through
// Omnipus's proxy works and asks for no password, and nothing the tool returns
// carries the run's proxy credential.
//
// Everything stays on this machine: the repository is served on 127.0.0.1, and
// git reaches it by the address 0.0.0.0, which the child's NO_PROXY list does
// not hold, so the request goes to the proxy.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// gitProxyRemote1979 serves a one-commit repository over git's plain HTTP
// protocol and counts the requests that came through a forward proxy (they
// carry X-Forwarded-For) and the ones that did not.
type gitProxyRemote1979 struct {
	url             string
	proxied, direct atomic.Int32
}

// gitProxyRun1979 runs git for the test fixture only, never through the tool.
func gitProxyRun1979(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %s: %s", strings.Join(args, " "), out)
}

func newGitProxyRemote1979(t *testing.T) *gitProxyRemote1979 {
	t.Helper()
	src := t.TempDir()
	gitProxyRun1979(t, src, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(src, "readme.txt"), []byte("one\n"), 0o644))
	gitProxyRun1979(t, src, "add", "readme.txt")
	gitProxyRun1979(t, src, "-c", "user.email=fixture@example.invalid", "-c", "user.name=Fixture",
		"commit", "-q", "-m", "one")
	root := t.TempDir()
	bare := filepath.Join(root, "project.git")
	gitProxyRun1979(t, root, "clone", "-q", "--bare", src, bare)
	gitProxyRun1979(t, bare, "update-server-info")

	remote := &gitProxyRemote1979{}
	files := http.FileServer(http.Dir(root))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Forwarded-For") != "" {
			remote.proxied.Add(1)
		} else {
			remote.direct.Add(1)
		}
		files.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	require.NoError(t, err)
	remote.url = "http://0.0.0.0:" + address.Port() + "/project.git"
	return remote
}

// noCredentialInResult1979 fails when text carries any eight characters of the
// credential in a row, in either letter case.
func noCredentialInResult1979(t *testing.T, what, text, credential string) {
	t.Helper()
	low, cred := strings.ToLower(text), strings.ToLower(credential)
	for i := 0; i+8 <= len(cred); i++ {
		if strings.Contains(low, cred[i:i+8]) {
			t.Errorf("%s carries part of the proxy credential:\n%s", what,
				strings.ReplaceAll(text, credential, "<credential>"))
			return
		}
	}
}

// The person approves the command's network access for the session; the clone
// then works through the proxy with that approval's credential.
func TestShellGitCloneThroughProxy_1979_NoPasswordNoCredentialInResult(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	remote := newGitProxyRemote1979(t)
	tool, ctx, requester, workDir := permTestFixtureNoSandbox(t, ShellModeAuto, true)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = proxy.Close() })
	tool.proxy = proxy

	command := "GIT_TERMINAL_PROMPT=0 GIT_CONFIG_NOSYSTEM=1 git clone " + remote.url + " cloned"
	result := tool.Execute(ctx, map[string]any{"action": "run", "command": command})
	require.NotNil(t, result)

	// The session's one credential is the one this run used.
	require.Equal(t, 1, requester.callCount(), "the network access is asked for once")
	credentials := tool.approvalGrants.NetworkTokensForSession("session-1")
	require.Len(t, credentials, 1, "the approval gives the session one proxy credential")
	credential := credentials[0]
	require.GreaterOrEqual(t, len(credential), 16, "credential too short to check the result for it")

	shown := strings.ReplaceAll(result.ForLLM, credential, "<credential>")
	require.Contains(t, result.ForLLM, "Cloning into", "git did not run:\n%s", shown)
	if result.IsError {
		t.Errorf("git clone through the proxy failed:\n%s", shown)
	}
	if strings.Contains(result.ForLLM, "could not read Password") {
		t.Errorf("git asked for a password for the proxy:\n%s", shown)
	}
	noCredentialInResult1979(t, "the result for the model", result.ForLLM, credential)
	noCredentialInResult1979(t, "the result for the person", result.ForUser, credential)
	if result.Err != nil {
		noCredentialInResult1979(t, "the result error", fmt.Sprint(result.Err), credential)
	}
	got, err := os.ReadFile(filepath.Join(workDir, "cloned", "readme.txt"))
	if err != nil || string(got) != "one\n" {
		t.Errorf("cloned readme.txt = %q, %v; want %q", got, err, "one\n")
	}
	if p, d := remote.proxied.Load(), remote.direct.Load(); p == 0 || d != 0 {
		t.Errorf("repository server saw %d requests through the proxy and %d direct ones; want all through the proxy", p, d)
	}
}
