package sandbox_test

// Issue #1979: a command that Omnipus's network proxy refuses still shows the
// proxy's 403, and nothing a command prints carries any part of the run's proxy
// credential, also when the command fails.
//
// Nothing leaves this machine: the proxy refuses refused.invalid by name before
// any lookup, and the server on the granted host listens on 127.0.0.1 under the
// IPv4-mapped name, which the child's NO_PROXY list does not hold.

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// refusedRemote1979 is a server on the granted host: /moved.git sends the
// client on to refused.invalid, and it holds no repository.
type refusedRemote1979 struct {
	base    string
	proxied atomic.Int32
}

func newRefusedRemote1979(t *testing.T) *refusedRemote1979 {
	t.Helper()
	remote := &refusedRemote1979{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Forwarded-For") != "" {
			remote.proxied.Add(1)
		}
		if rest, moved := strings.CutPrefix(r.URL.Path, "/moved.git"); moved {
			to := url.URL{Scheme: "http", Host: "refused.invalid", Path: "/project.git" + rest, RawQuery: r.URL.RawQuery}
			http.Redirect(w, r, to.String(), http.StatusFound)
			return
		}
		http.NotFound(w, r)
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
		return func(string) []string { return []string{"curl", "-sS", "-f", address} }
	}
	return []refusedCase1979{
		{name: "git, refused address over http", argv: gitList("http://refused.invalid/project.git"),
			want: []string{"403", "not in allow-list"}},
		{name: "git, refused address over https", argv: gitList("https://refused.invalid/project.git"),
			want: []string{"403"}},
		{name: "git, granted address that sends on to a refused one", argv: gitList("{base}/moved.git"),
			want: []string{"403", "not in allow-list"}, reachesHost: true},
		{name: "git, granted address without the repository", argv: gitList("{base}/missing.git"),
			want: []string{"not found"}, reachesHost: true},
		{name: "curl, refused address over http", argv: curl("http://refused.invalid/project.git"),
			want: []string{"403"}},
		{name: "curl, refused address over https", argv: curl("https://refused.invalid/project.git"),
			want: []string{"403"}},
	}
}

// wantRefusedCommand1979 runs one case and checks that the command failed, said why,
// and printed nothing of the credential, neither as text nor as the value of a
// Basic proxy header.
func wantRefusedCommand1979(t *testing.T, c refusedCase1979, remote *refusedRemote1979, lim sandbox.Limits, extraEnv ...string) {
	t.Helper()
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
	res, err := sandbox.Run(context.Background(), c.argv(remote.base), env, lim)
	if err != nil {
		t.Fatalf("sandbox.Run: %v", err)
	}
	output := string(res.Stdout) + string(res.Stderr)
	shown := strings.ReplaceAll(output, cloneToken1979, "<credential>")
	if res.ExitCode == 0 {
		t.Errorf("exit code 0, want a failure; output:\n%s", shown)
	}
	for _, want := range c.want {
		if !strings.Contains(output, want) {
			t.Errorf("the output does not say %q:\n%s", want, shown)
		}
	}
	noCredential1979(t, "the command's output", output, cloneToken1979)
	noCredential1979(t, "the command's output (header value)", output,
		base64.StdEncoding.EncodeToString([]byte(cloneToken1979+":")))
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

// The expectations above can be met: with the credential sent with the first
// request (address and setting written here by hand), every case fails with its
// reason and prints nothing of the credential.
func TestRefusedThroughEgressProxy_1979_CredentialSentFirstMeetsThem(t *testing.T) {
	for _, c := range refusedCases1979() {
		t.Run(c.name, func(t *testing.T) {
			remote, proxy := newRefusedRemote1979(t), cloneProxy1979(t)
			address := (&url.URL{Scheme: "http", User: url.UserPassword(cloneToken1979, ""), Host: proxy.Addr()}).String()
			wantRefusedCommand1979(t, c, remote, sandbox.Limits{}, "GIT_HTTP_PROXY_AUTHMETHOD=basic",
				"http_proxy="+address, "HTTP_PROXY="+address, "https_proxy="+address, "HTTPS_PROXY="+address,
				"no_proxy=127.0.0.1,localhost,::1", "NO_PROXY=127.0.0.1,localhost,::1")
		})
	}
}
