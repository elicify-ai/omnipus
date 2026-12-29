package sandbox_test

// Issue #1979: a command that Omnipus's network proxy refuses still shows the
// proxy's 403, and nothing a command prints carries any part of the run's proxy
// login, also when the command fails.
//
// The command names only a granted server on 127.0.0.1 (under the IPv4-mapped
// name, which the child's NO_PROXY list does not hold). That server redirects
// to an internal address on 127.0.0.2 that the command line never names. The
// proxy refuses the internal address, and the internal server sees no
// connection.

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// refusedInternal1979 is an internal address on 127.0.0.2 that the command
// line never names. It counts accepted connections, which must stay zero.
type refusedInternal1979 struct {
	hostPort string
	accepted atomic.Int32
}

type refusedCountListener1979 struct {
	net.Listener
	accepted *atomic.Int32
}

func (l refusedCountListener1979) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err == nil {
		l.accepted.Add(1)
	}
	return conn, err
}

func newRefusedInternal1979(t *testing.T) *refusedInternal1979 {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		t.Fatalf("setup: listen on internal 127.0.0.2: %v", err)
	}
	target := &refusedInternal1979{hostPort: listener.Addr().String()}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, writeErr := w.Write([]byte("internal target reached")); writeErr != nil {
			_ = writeErr
		}
	})}
	go func() {
		if serveErr := server.Serve(refusedCountListener1979{Listener: listener, accepted: &target.accepted}); serveErr != nil {
			_ = serveErr // Shutdown ends Serve with an error.
		}
	}()
	t.Cleanup(func() {
		if closeErr := server.Close(); closeErr != nil {
			_ = closeErr
		}
		if closeErr := listener.Close(); closeErr != nil {
			_ = closeErr // The server may already have closed the listener.
		}
	})
	return target
}

// refusedRemote1979 is a server on the granted host: /moved.git and
// /moved-https.git send the client on to the unnamed internal address, and it
// holds no repository.
type refusedRemote1979 struct {
	base     string
	proxied  atomic.Int32
	internal *refusedInternal1979
}

func newRefusedRemote1979(t *testing.T) *refusedRemote1979 {
	t.Helper()
	remote := &refusedRemote1979{internal: newRefusedInternal1979(t)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Forwarded-For") != "" {
			remote.proxied.Add(1)
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/moved.git"):
			rest := strings.TrimPrefix(r.URL.Path, "/moved.git")
			to := url.URL{Scheme: "http", Host: remote.internal.hostPort, Path: "/project.git" + rest, RawQuery: r.URL.RawQuery}
			http.Redirect(w, r, to.String(), http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/moved-https.git"):
			rest := strings.TrimPrefix(r.URL.Path, "/moved-https.git")
			to := url.URL{Scheme: "https", Host: remote.internal.hostPort, Path: "/project.git" + rest, RawQuery: r.URL.RawQuery}
			http.Redirect(w, r, to.String(), http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	remote.base = "http://[" + cloneHost1979 + "]:" + address.Port()
	return remote
}

// refusedCase1979 is one command that fails; want names what its output must
// say.
type refusedCase1979 struct {
	name        string
	argv        func(base string) []string
	want        []string
	reachesHost bool // the granted host's server must see the request
}

func refusedCases1979() []refusedCase1979 {
	gitList := func(address string) func(string) []string {
		return func(base string) []string {
			return []string{"git", "ls-remote", strings.ReplaceAll(address, "{base}", base)}
		}
	}
	curl := func(address string) func(string) []string {
		return func(base string) []string {
			return []string{"curl", "-sS", "-f", "-L", strings.ReplaceAll(address, "{base}", base)}
		}
	}
	return []refusedCase1979{
		{name: "git, granted address redirecting over http to an unnamed internal one", argv: gitList("{base}/moved.git"),
			want: []string{"403", "Omnipus refused the connection to"}, reachesHost: true},
		{name: "git, granted address redirecting over https to an unnamed internal one", argv: gitList("{base}/moved-https.git"),
			want: []string{"403"}, reachesHost: true},
		{name: "git, granted address without the repository", argv: gitList("{base}/missing.git"),
			want: []string{"not found"}, reachesHost: true},
		{name: "curl, granted address redirecting over http to an unnamed internal one", argv: curl("{base}/moved.git"),
			want: []string{"403"}, reachesHost: true},
		{name: "curl, granted address redirecting over https to an unnamed internal one", argv: curl("{base}/moved-https.git"),
			want: []string{"403"}, reachesHost: true},
	}
}

// wantRefusedCommand1979 runs one case and checks that the command did not
// name the refused internal address, failed, said why, and printed nothing of
// the credential, neither as raw token nor as the new ChildProxyURL login.
func wantRefusedCommand1979(t *testing.T, c refusedCase1979, remote *refusedRemote1979, lim sandbox.Limits, extraEnv ...string) {
	t.Helper()
	argv := c.argv(remote.base)
	command := strings.Join(argv, " ")
	if strings.Contains(command, remote.internal.hostPort) || strings.Contains(command, "127.0.0.2") {
		t.Fatalf("fixture: the command names the internal address it must not name: %s", command)
	}
	home := t.TempDir()
	env := append([]string{
		"HOME=" + home,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=",
		"SSH_ASKPASS=",
	}, extraEnv...)
	lim.WorkspaceDir, lim.TimeoutSeconds = home, 60
	res, err := sandbox.Run(context.Background(), argv, env, lim)
	if err != nil {
		t.Fatalf("sandbox.Run: %v", err)
	}
	output := string(res.Stdout) + string(res.Stderr)
	shown := strings.ReplaceAll(output, cloneToken1979, "<credential>")
	shown = strings.ReplaceAll(shown, proxyLoginHeader1979(t, cloneToken1979), "<credential header>")
	if res.ExitCode == 0 {
		t.Errorf("exit code 0, want a failure; output:\n%s", shown)
	}
	for _, want := range c.want {
		if !strings.Contains(output, want) {
			t.Errorf("the output does not say %q:\n%s", want, shown)
		}
	}
	noCredential1979(t, "the command's output", output, cloneToken1979)
	if accepted := remote.internal.accepted.Load(); accepted != 0 {
		t.Errorf("the internal server accepted %d connection(s), want none", accepted)
	}
	if c.reachesHost && remote.proxied.Load() == 0 {
		t.Error("the granted host's server saw no request through the proxy")
	}
}

// The product's launch path: the proxy address carries the run's credential.
func TestRefusedThroughEgressProxy_1979_ClearRefusalAndNoCredential(t *testing.T) {
	for _, c := range refusedCases1979() {
		t.Run(c.name, func(t *testing.T) {
			remote, proxy := newRefusedRemote1979(t), cloneProxy1979(t)
			wantRefusedCommand1979(t, c, remote,
				sandbox.Limits{EgressProxyAddr: proxy.Addr(), EgressProxyToken: cloneToken1979})
		})
	}
}

// The expectations above can be met: with the ChildProxyURL login sent with
// the first request (address and setting written here by hand), every case
// fails with its reason and prints nothing of the credential.
func TestRefusedThroughEgressProxy_1979_CredentialSentFirstMeetsThem(t *testing.T) {
	for _, c := range refusedCases1979() {
		t.Run(c.name, func(t *testing.T) {
			remote, proxy := newRefusedRemote1979(t), cloneProxy1979(t)
			address := sandbox.ChildProxyURL(proxy.Addr(), cloneToken1979)
			wantRefusedCommand1979(t, c, remote, sandbox.Limits{}, "GIT_HTTP_PROXY_AUTHMETHOD=basic",
				"http_proxy="+address, "HTTP_PROXY="+address, "https_proxy="+address, "HTTPS_PROXY="+address,
				"no_proxy=127.0.0.1,localhost,::1", "NO_PROXY=127.0.0.1,localhost,::1")
		})
	}
}
