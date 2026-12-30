//go:build !windows

package tools

// Issue #1979: a git clone run by the bash tool under Auto-approve, through
// Omnipus's proxy, works and asks for no password, and nothing the tool returns
// carries the run's proxy login. The child gets the proxy URL from
// sandbox.ChildProxyURL (token as user name, fixed password), and no approval
// card is raised under Auto (#2305).
//
// Everything stays on this machine: the repository is served on 127.0.0.1, and
// git reaches it by the address 0.0.0.0, which the child's NO_PROXY list does
// not hold, so the request goes to the proxy.

import (
	"context"
	"encoding/base64"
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

// proxyLoginHeader1979 returns the Basic Proxy-Authorization value a client
// builds from the URL sandbox.ChildProxyURL makes for credential. The search
// below must look for this new form: the password is no longer empty.
func proxyLoginHeader1979(t *testing.T, credential string) string {
	t.Helper()
	parsed, err := url.Parse(sandbox.ChildProxyURL("proxy.invalid:3128", credential))
	require.NoError(t, err)
	require.NotNil(t, parsed.User)
	user := parsed.User.Username()
	password, set := parsed.User.Password()
	require.True(t, set && password != "", "ChildProxyURL must carry its fixed password")
	return base64.StdEncoding.EncodeToString([]byte(user + ":" + password))
}

// credentialFragmentInText1979 reports whether text carries any eight
// characters of needle in a row, in either letter case.
func credentialFragmentInText1979(text, needle string) bool {
	low, want := strings.ToLower(text), strings.ToLower(needle)
	for i := 0; i+8 <= len(want); i++ {
		if strings.Contains(low, want[i:i+8]) {
			return true
		}
	}
	return false
}

// proxyCredentialInText1979 reports whether text carries part of the raw
// credential or part of the new ChildProxyURL login (the Basic header value
// with the fixed password).
func proxyCredentialInText1979(t *testing.T, text, credential string) bool {
	t.Helper()
	header := proxyLoginHeader1979(t, credential)
	return credentialFragmentInText1979(text, credential) ||
		credentialFragmentInText1979(text, header)
}

// noCredentialInResult1979 fails when text carries part of the credential in
// either the raw token or the new ChildProxyURL proxy-login form.
func noCredentialInResult1979(t *testing.T, what, text, credential string) {
	t.Helper()
	if !proxyCredentialInText1979(t, text, credential) {
		return
	}
	header := proxyLoginHeader1979(t, credential)
	shown := strings.ReplaceAll(text, credential, "<credential>")
	shown = strings.ReplaceAll(shown, header, "<credential header>")
	t.Errorf("%s carries part of the proxy login (raw token or ChildProxyURL login):\n%s", what, shown)
}

// Control: the login search finds the new ChildProxyURL login when it is
// there, and does not match text without it.
func TestProxyLoginSearch_1979_FindsTheChildProxyURLLogin(t *testing.T) {
	header := proxyLoginHeader1979(t, "zzfake-tools-1979-credential")
	if !proxyCredentialInText1979(t, "Proxy-Authorization: Basic "+header+"\n", "zzfake-tools-1979-credential") {
		t.Fatal("the credential search missed the ChildProxyURL login in text that carries it")
	}
	if proxyCredentialInText1979(t, "nothing secret here\n", "zzfake-tools-1979-credential") {
		t.Fatal("the credential search matched text that carries no login")
	}
}

const shellProxyURLFile1979 = "proxy-url.txt"

// shellProxyCapture1979 writes the child's HTTP_PROXY into the work dir before
// running the command, so the test can read the exact ChildProxyURL form the
// child received.
func shellProxyCapture1979(command string) string {
	return `printf '%s' "$HTTP_PROXY" > ` + shellProxyURLFile1979 + ` && ` + command
}

// shellProxyCredential1979 reads the proxy URL the child saw and returns the
// run's credential after checking that the URL is the ChildProxyURL form.
func shellProxyCredential1979(t *testing.T, proxyAddr, workDir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(workDir, shellProxyURLFile1979))
	require.NoError(t, err)
	seen := strings.TrimSpace(string(data))
	parsed, err := url.Parse(seen)
	require.NoError(t, err, "the child's HTTP_PROXY is not a URL: %q", seen)
	require.NotNil(t, parsed.User, "the child's HTTP_PROXY carries no credential: %q", seen)
	credential := parsed.User.Username()
	password, hasPassword := parsed.User.Password()
	require.True(t, hasPassword && password != "", "the child's proxy URL must carry ChildProxyURL's fixed password")
	require.GreaterOrEqual(t, len(credential), 16, "credential too short to check the result for it")
	require.Equal(t, sandbox.ChildProxyURL(proxyAddr, credential), seen,
		"the child's HTTP_PROXY must be the ChildProxyURL form")
	return credential
}

// Under Auto the clone runs with no card, gets the ChildProxyURL login, works
// through the proxy, and returns no part of the credential.
func TestShellGitCloneThroughProxy_1979_NoPasswordNoCredentialInResult(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	remote := newGitProxyRemote1979(t)
	tool, ctx, requester, workDir := permTestFixtureNoSandbox(t, ShellModeAuto, true)
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = proxy.Close() })
	tool.proxy = proxy

	command := shellProxyCapture1979("GIT_TERMINAL_PROMPT=0 GIT_CONFIG_NOSYSTEM=1 git clone " + remote.url + " cloned")
	result := tool.Execute(ctx, map[string]any{"action": "run", "command": command})
	require.NotNil(t, result)
	require.Zero(t, requester.callCount(), "no approval card under Auto")

	credential := shellProxyCredential1979(t, proxy.Addr(), workDir)
	header := proxyLoginHeader1979(t, credential)
	shown := strings.ReplaceAll(result.ForLLM, credential, "<credential>")
	shown = strings.ReplaceAll(shown, header, "<credential header>")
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
