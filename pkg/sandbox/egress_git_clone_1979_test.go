package sandbox_test

// Issue #1979: a git clone through Omnipus's network proxy works and asks for
// no password, and git's output never carries the run's proxy login. The
// child receives the proxy URL from sandbox.ChildProxyURL: the run's credential
// as the user name and a fixed, meaningless password, which some clients
// (Python's urllib among them) need to send a proxy login at all, and which
// the proxy reads back from Proxy-Authorization. git asks for a password when a
// proxy address carries a user name without one, and it sends a proxy login
// with its first request only when told to; otherwise it waits for a 407
// challenge.
//
// Everything stays on this machine: the repository is served on 127.0.0.1, and
// git reaches it by the IPv4-mapped name [::ffff:127.0.0.1], which the child's
// NO_PROXY list does not hold, so the request goes to the proxy.

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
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

// gitNet1979 runs git for the test fixture only, never through the sandbox.
func gitNet1979(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// gitNet1979Repo makes an empty repository at dir.
func gitNet1979Repo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitNet1979(t, dir, "init", "-q", "-b", "main", ".")
}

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
	gitNet1979Repo(t, src)
	if err := os.WriteFile(filepath.Join(src, "readme.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitNet1979(t, src, "add", "readme.txt")
	gitNet1979(t, src, "-c", "user.email=fixture@example.invalid", "-c", "user.name=Fixture", "commit", "-q", "-m", "one")
	root := t.TempDir()
	bare := filepath.Join(root, "project.git")
	gitNet1979(t, root, "clone", "-q", "--bare", src, bare)
	gitNet1979(t, bare, "update-server-info")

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
// request carrying cloneToken1979 reaches the repository server, and under
// Auto the same token carries the outside mark so an unnamed internal address
// reaches the checked dial path and is refused there.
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
	proxy.GrantRunOutside(cloneToken1979)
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

// proxyLoginHeader1979 returns the Basic Proxy-Authorization value a client
// builds from the URL sandbox.ChildProxyURL makes for credential. The search
// in the tests below must look for this new form: the password is no longer
// empty.
func proxyLoginHeader1979(t *testing.T, credential string) string {
	t.Helper()
	parsed, err := url.Parse(sandbox.ChildProxyURL("proxy.invalid:3128", credential))
	if err != nil {
		t.Fatalf("parse ChildProxyURL: %v", err)
	}
	user := parsed.User.Username()
	password, set := parsed.User.Password()
	if !set || password == "" {
		t.Fatalf("ChildProxyURL has no password (set=%v)", set)
	}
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

// noCredential1979 fails when text carries part of the credential in either
// the raw token or the new ChildProxyURL proxy-login form.
func noCredential1979(t *testing.T, what, text, credential string) {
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
	header := proxyLoginHeader1979(t, cloneToken1979)
	if !proxyCredentialInText1979(t, "Proxy-Authorization: Basic "+header+"\n", cloneToken1979) {
		t.Fatal("the credential search missed the ChildProxyURL login in text that carries it")
	}
	if proxyCredentialInText1979(t, "nothing secret here\n", cloneToken1979) {
		t.Fatal("the credential search matched text that carries no login")
	}
}

// wantCloned1979 checks a finished clone: exit 0, the file from the repository,
// no password asked, no credential in the output, and every request through the
// proxy.
func wantCloned1979(t *testing.T, remote *cloneRemote1979, dest string, res sandbox.Result) {
	t.Helper()
	shown := strings.ReplaceAll(string(res.Stderr), cloneToken1979, "<credential>")
	shown = strings.ReplaceAll(shown, proxyLoginHeader1979(t, cloneToken1979), "<credential header>")
	if res.ExitCode != 0 {
		t.Errorf("git clone exit code = %d, want 0; stderr:\n%s", res.ExitCode, shown)
	}
	if strings.Contains(shown, "could not read Password") {
		t.Errorf("git asked for a password for the proxy:\n%s", shown)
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

// The fixture itself can succeed: when git sends the ChildProxyURL login with
// its first request, the clone goes through the proxy. The address and the
// setting are written here by hand, so this row holds whatever the launch path
// builds.
func TestGitCloneThroughEgressProxy_1979_CredentialSentFirstClones(t *testing.T) {
	remote, proxy := newCloneRemote1979(t), cloneProxy1979(t)
	address := sandbox.ChildProxyURL(proxy.Addr(), cloneToken1979)
	dest, res := cloneGit1979(t, remote.url, sandbox.Limits{}, "GIT_HTTP_PROXY_AUTHMETHOD=basic",
		"http_proxy="+address, "HTTP_PROXY="+address,
		"no_proxy=127.0.0.1,localhost,::1", "NO_PROXY=127.0.0.1,localhost,::1")
	wantCloned1979(t, remote, dest, res)
}
