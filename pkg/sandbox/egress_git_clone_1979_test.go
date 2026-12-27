package sandbox_test

// Issue #1979: a git clone through Omnipus's network proxy works and asks for
// no password, and git's output never carries the run's proxy credential. The
// credential travels as the user name of the proxy address
// (sandbox.Limits.EgressProxyToken; the proxy reads it back from
// Proxy-Authorization). git asks for a password when a proxy address carries a
// user name without one, and it sends a proxy credential with its first request
// only when told to; otherwise it waits for a 407 challenge.
//
// Everything stays on this machine: the repository is served on 127.0.0.1, and
// git reaches it by the IPv4-mapped name [::ffff:127.0.0.1], which the child's
// NO_PROXY list does not hold, so the request goes to the proxy.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// cloneHost1979 is the name git uses for the local repository server.
const cloneHost1979 = "::ffff:127.0.0.1"

// cloneToken1979 is a recognisable stand-in for a single-run proxy credential.
// It holds no ordinary word, so no eight characters of it can come from a
// folder or test name that git prints.
const cloneToken1979 = "zzfake-q7xv3kd9w-j4mz2hp8ft"

// cloneRemote1979 serves a one-commit repository over git's plain HTTP
// protocol and counts the requests that came through a forward proxy (they
// carry X-Forwarded-For) and the ones that did not.
type cloneRemote1979 struct {
	url             string
	proxied, direct atomic.Int32
}

func newCloneRemote1979(t *testing.T) *cloneRemote1979 {
	t.Helper()
	src := t.TempDir()
	git1979Repo(t, src)
	if err := os.WriteFile(filepath.Join(src, "readme.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git1979(t, src, "add", "readme.txt")
	git1979(t, src, "-c", "user.email=fixture@example.invalid", "-c", "user.name=Fixture", "commit", "-q", "-m", "one")
	root := t.TempDir()
	bare := filepath.Join(root, "project.git")
	git1979(t, root, "clone", "-q", "--bare", src, bare)
	git1979(t, bare, "update-server-info")

	remote := &cloneRemote1979{}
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
	if err != nil {
		t.Fatal(err)
	}
	remote.url = "http://[" + cloneHost1979 + "]:" + address.Port() + "/project.git"
	return remote
}

// cloneProxy1979 starts the product's proxy with an empty allow list: only a
// request carrying cloneToken1979 reaches the repository server.
func cloneProxy1979(t *testing.T) *sandbox.EgressProxy {
	t.Helper()
	proxy, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := proxy.Close(); err != nil {
			t.Logf("close the proxy: %v", err)
		}
	})
	proxy.GrantRunHosts(cloneToken1979, []string{cloneHost1979})
	return proxy
}

// cloneGit1979 runs "git clone <url> <dest>" the way a shell command runs, with
// a clean git configuration and every password prompt turned into a failure.
func cloneGit1979(t *testing.T, remoteURL string, lim sandbox.Limits, extraEnv ...string) (string, sandbox.Result) {
	t.Helper()
	home := t.TempDir()
	dest := filepath.Join(home, "clone")
	env := append([]string{
		"HOME=" + home,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=",
		"SSH_ASKPASS=",
	}, extraEnv...)
	lim.WorkspaceDir, lim.TimeoutSeconds = home, 60
	res, err := sandbox.Run(context.Background(), []string{"git", "clone", remoteURL, dest}, env, lim)
	if err != nil {
		t.Fatalf("sandbox.Run: %v", err)
	}
	return dest, res
}

// noCredential1979 fails when text carries any eight characters of the
// credential in a row, in either letter case.
func noCredential1979(t *testing.T, what, text, credential string) {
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

// wantCloned1979 checks a finished clone: exit 0, the file from the repository,
// no password asked, no credential in the output, and every request through the
// proxy.
func wantCloned1979(t *testing.T, remote *cloneRemote1979, dest string, res sandbox.Result) {
	t.Helper()
	stderr := strings.ReplaceAll(string(res.Stderr), cloneToken1979, "<credential>")
	if res.ExitCode != 0 {
		t.Errorf("git clone exit code = %d, want 0; stderr:\n%s", res.ExitCode, stderr)
	}
	if strings.Contains(stderr, "could not read Password") {
		t.Errorf("git asked for a password for the proxy:\n%s", stderr)
	}
	noCredential1979(t, "git's standard output", string(res.Stdout), cloneToken1979)
	noCredential1979(t, "git's error output", string(res.Stderr), cloneToken1979)
	if got, err := os.ReadFile(filepath.Join(dest, "readme.txt")); err != nil || string(got) != "one\n" {
		t.Errorf("cloned readme.txt = %q, %v; want %q", got, err, "one\n")
	}
	if p, d := remote.proxied.Load(), remote.direct.Load(); p == 0 || d != 0 {
		t.Errorf("repository server saw %d requests through the proxy and %d direct ones; want all through the proxy", p, d)
	}
}

// The product's launch path gives git the proxy address with the run's
// credential; the clone succeeds and git asks for nothing.
func TestGitCloneThroughEgressProxy_1979_RunCredentialAsksNoPassword(t *testing.T) {
	remote, proxy := newCloneRemote1979(t), cloneProxy1979(t)
	dest, res := cloneGit1979(t, remote.url,
		sandbox.Limits{EgressProxyAddr: proxy.Addr(), EgressProxyToken: cloneToken1979})
	wantCloned1979(t, remote, dest, res)
}

// Without the credential the same proxy refuses the clone: the row above passes
// only when git presents the credential to the proxy.
func TestGitCloneThroughEgressProxy_1979_NoCredentialIsRefused(t *testing.T) {
	remote, proxy := newCloneRemote1979(t), cloneProxy1979(t)
	_, res := cloneGit1979(t, remote.url, sandbox.Limits{EgressProxyAddr: proxy.Addr()})
	stderr := string(res.Stderr)
	refused := strings.Contains(stderr, "403") || strings.Contains(stderr, "407")
	if res.ExitCode == 0 || !refused {
		t.Errorf("git clone without the credential: exit code %d, stderr:\n%s\nwant the proxy's refusal", res.ExitCode, stderr)
	}
	if p, d := remote.proxied.Load(), remote.direct.Load(); p != 0 || d != 0 {
		t.Errorf("repository server saw %d proxied and %d direct requests; want none", p, d)
	}
}

// The fixture itself can succeed: when git sends the credential (with an empty
// password) with its first request, the clone goes through the proxy. The
// address and the setting are written here by hand, so this row holds whatever
// the launch path builds.
func TestGitCloneThroughEgressProxy_1979_CredentialSentFirstClones(t *testing.T) {
	remote, proxy := newCloneRemote1979(t), cloneProxy1979(t)
	address := (&url.URL{Scheme: "http", User: url.UserPassword(cloneToken1979, ""), Host: proxy.Addr()}).String()
	dest, res := cloneGit1979(t, remote.url, sandbox.Limits{}, "GIT_HTTP_PROXY_AUTHMETHOD=basic",
		"http_proxy="+address, "HTTP_PROXY="+address,
		"no_proxy=127.0.0.1,localhost,::1", "NO_PROXY=127.0.0.1,localhost,::1")
	wantCloned1979(t, remote, dest, res)
}
