//go:build !windows

package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// Made-up values. The proxy login rides in the username slot of the proxy
// address; test-user / test-only-value is the fixture repository's own login.
const (
	fakeProxyLogin2291  = "test-only-value"
	fakeOriginUser2291  = "test-user"
	fakeOriginPass2291  = "test-only-value"
	fakeRepoHost2291    = "fixture.invalid"
	fakeOnceLogin2291   = onceEgressTokenPrefix + "test-only-value"
	approvalRefused2291 = http.StatusForbidden
)

// #2291: git in a background command does not hand the proxy login to a
// credential helper. The repository's own login must still reach the helper,
// which shows the helper is wired up and that only the proxy is excluded.
func TestShellBackgroundGitDoesNotStoreProxyLogin2291(t *testing.T) {
	tool, ctx, _ := proxyCommandFixture2291(t)

	wantProxyAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(fakeProxyLogin2291+":"))
	var servedViaProxy atomic.Int32
	// A stand-in proxy that answers for the made-up repository host itself.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != wantProxyAuth || r.URL.Host != fakeRepoHost2291 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if user, pass, ok := r.BasicAuth(); !ok || user != fakeOriginUser2291 || pass != fakeOriginPass2291 {
			w.Header().Set("WWW-Authenticate", `Basic realm="fixture"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		servedViaProxy.Add(1)
		w.Header().Set("Content-Type", "text/plain")
		switch r.URL.Path {
		case "/project.git/info/refs":
			_, _ = io.WriteString(w, "1111111111111111111111111111111111111111\trefs/heads/main\n")
		case "/project.git/HEAD":
			_, _ = io.WriteString(w, "ref: refs/heads/main\n")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(proxy.Close)
	proxyAddr := proxy.Listener.Addr().String()

	// The store helper only appends what git hands it to a file beside it.
	helperDir := t.TempDir()
	record := filepath.Join(helperDir, "record.txt")
	helper := filepath.Join(helperDir, "store.sh")
	require.NoError(t, os.WriteFile(helper,
		[]byte("{ echo \"action=$1\"; cat; echo '--'; } >> '"+record+"'\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(os.Getenv("HOME"), ".gitconfig"),
		[]byte("[credential]\n\thelper = \"!sh '"+helper+"'\"\n"), 0o600))

	// Compose the child environment as a background run does.
	lim := sandbox.Limits{EgressProxyAddr: proxyAddr, EgressProxyToken: fakeProxyLogin2291}
	execEnv := composeExecutionEnv(sandboxLimitsEnv(lim), documentEnvLayer{}, environmentsetup.RuntimeEnv{})
	command := "git ls-remote http://" + fakeOriginUser2291 + ":" + fakeOriginPass2291 + "@" + fakeRepoHost2291 + "/project.git"

	done := make(chan *ToolResult, 1)
	start := tool.runBackground(ctx, command, tool.workingDir, tool.workingDir, 20, lim, execEnv,
		programs.ResolvedPrograms{}, ToolTranscriptSessionID(ctx),
		func(_ context.Context, result *ToolResult) { done <- result })
	require.NotNil(t, start)
	require.False(t, start.IsError, "background git did not start")
	result := waitProxyCommand2291(t, done)
	require.False(t, result.IsError, "background git failed: %s", result.ForLLM)
	require.Contains(t, result.ForLLM, "refs/heads/main", "git did not list the fixture repository")
	require.Positive(t, servedViaProxy.Load(), "git did not go through the stand-in proxy")

	raw, err := os.ReadFile(record)
	require.NoError(t, err, "the store helper was never run")
	var originStored, proxyBlocks int
	for _, block := range strings.Split(string(raw), "--\n") {
		lines := strings.Split(block, "\n")
		has := func(want string) bool {
			for _, line := range lines {
				if line == want {
					return true
				}
			}
			return false
		}
		if has("action=store") && has("host="+fakeRepoHost2291) &&
			has("username="+fakeOriginUser2291) && has("password="+fakeOriginPass2291) {
			originStored++
		}
		if has("host="+proxyAddr) || has("username="+fakeProxyLogin2291) {
			proxyBlocks++
		}
	}
	require.Positive(t, originStored, "positive control: the helper did not receive the repository's own login")
	require.Zero(t, proxyBlocks, "the credential helper was handed the proxy login")
}

// loginProbe2291 sends one request through the built-in proxy with the given
// login and returns the status the proxy answers with.
func loginProbe2291(t *testing.T, proxyAddr, login, target string) int {
	t.Helper()
	transport := &http.Transport{
		Proxy:             http.ProxyURL(&url.URL{Scheme: "http", Host: proxyAddr, User: url.UserPassword(login, "")}),
		DisableKeepAlives: true,
	}
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	resp, err := client.Get(target)
	require.NoError(t, err, "probe request failed")
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode
}

// #2291: a one-time login given to a background command under Auto is
// withdrawn when that command ends.
func TestShellOnceApprovalWithdrawnAfterBackgroundRun2291(t *testing.T) {
	target, proxied, unexpected := proxyOrigin2291(t, proxyBody2291)
	tool, ctx, approval := proxyCommandFixture2291(t)
	approval.recordGrant = false
	writeProxyFixture2291(t, tool, "hold.sh",
		`printf '%s' "$http_proxy" > address.tmp && mv address.tmp address.txt`+"\n"+
			`while [ ! -f release.txt ]; do sleep 0.02; done`+"\n")
	release := func() error { return os.WriteFile(filepath.Join(tool.workingDir, "release.txt"), nil, 0o600) }

	completed := make(chan *ToolResult, 1)
	start := tool.ExecuteAsync(ctx, map[string]any{
		"action": "run", "command": "sh hold.sh && " + curl2291 + "-o response.txt " + target,
		"run_in_background": true, "timeout_seconds": float64(20),
	}, func(_ context.Context, result *ToolResult) { completed <- result })
	require.NotNil(t, start)
	require.False(t, start.IsError, "approved background command did not start")
	var session generated.BashSessionResult
	require.True(t, json.Unmarshal([]byte(start.ForLLM), &session) == nil, "invalid background start response")
	t.Cleanup(func() { _ = release() })

	var address []byte
	require.Eventually(t, func() bool {
		var err error
		address, err = os.ReadFile(filepath.Join(tool.workingDir, "address.txt"))
		return err == nil
	}, 10*time.Second, 20*time.Millisecond, "the command did not record its proxy address")
	parsed, err := url.Parse(string(address))
	require.NoError(t, err)
	require.NotNil(t, parsed.User, "the command was given no login")
	login := parsed.User.Username()
	require.True(t, strings.HasPrefix(login, onceEgressTokenPrefix), "fixture must use a one-time login")

	require.Equal(t, http.StatusOK, loginProbe2291(t, tool.proxy.Addr(), login, target),
		"positive control: the login must work while the command runs")
	require.NoError(t, release())
	result := waitProxyCommand2291(t, completed)
	require.False(t, result.IsError, "the background command failed")
	require.Zero(t, approval.callCount(), "#2305 FR-009: no card under Auto")
	require.Equal(t, int32(2), proxied.Load(), "expected the probe and the command's request")

	// Withdrawal may follow the completion report closely; give it a moment.
	status := loginProbe2291(t, tool.proxy.Addr(), login, target)
	for deadline := time.Now().Add(3 * time.Second); status != approvalRefused2291 && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
		status = loginProbe2291(t, tool.proxy.Addr(), login, target)
	}
	require.Equal(t, approvalRefused2291, status, "the one-time login still works after the command ended")
	require.Zero(t, unexpected.Load())
}

// #2291: a once-approved login given to a background command that fails to
// start is withdrawn. One row per failed start of runBackground that can be
// provoked on Linux.
func TestShellOnceApprovalWithdrawnWhenBackgroundStartFails2291(t *testing.T) {
	type start struct {
		cwd     string
		env     []string
		set     programs.ResolvedPrograms
		godMode bool
		wantErr []string
	}
	// The process start itself fails (a missing working folder).
	noFolder := []string{"failed to start command: fork/exec ", "no such file or directory"}
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, lim sandbox.Limits, workDir string) start
	}{
		{
			// programs.Attach refuses: program variables with no child environment.
			name: "program_attach_fails",
			setup: func(_ *testing.T, _ sandbox.Limits, workDir string) start {
				return start{
					cwd:     workDir,
					set:     programs.ResolvedPrograms{Env: []string{"FIXTURE=1"}},
					wantErr: []string{"failed to start command: " + programs.ErrUnscrubbedCommand.Error()},
				}
			},
		},
		{
			// StartLockedWithPolicy fails: the working folder does not exist.
			name: "confined_start_fails",
			setup: func(_ *testing.T, lim sandbox.Limits, workDir string) start {
				missing := filepath.Join(workDir, "missing-folder")
				return start{cwd: missing, env: sandboxLimitsEnv(lim), wantErr: noFolder}
			},
		},
		{
			// startGodFloorChild returns a start error.
			name: "god_mode_start_fails",
			setup: func(_ *testing.T, _ sandbox.Limits, workDir string) start {
				missing := filepath.Join(workDir, "missing-folder")
				return start{cwd: missing, env: scrubbedEnv(os.Environ()), godMode: true, wantErr: noFolder}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target, proxied, unexpected := proxyOrigin2291(t, proxyBody2291)
			tool, ctx, _ := proxyCommandFixture2291(t)
			tool.proxy.GrantRunHosts(fakeOnceLogin2291, []string{"127.0.0.1"})
			require.Equal(t, http.StatusOK, loginProbe2291(t, tool.proxy.Addr(), fakeOnceLogin2291, target),
				"positive control: the granted login must work before the start")

			lim := sandbox.Limits{EgressProxyAddr: tool.proxy.Addr(), EgressProxyToken: fakeOnceLogin2291}
			s := tc.setup(t, lim, tool.workingDir)
			require.NoDirExists(t, filepath.Join(tool.workingDir, "missing-folder"))
			tool.godMode = s.godMode
			result := tool.runBackground(ctx, "true", s.cwd, tool.workingDir, 20, lim, s.env, s.set,
				ToolTranscriptSessionID(ctx), func(context.Context, *ToolResult) {
					t.Error("a command that did not start must not report completion")
				})
			require.NotNil(t, result)
			require.True(t, result.IsError, "fixture: the start must fail")
			for _, want := range s.wantErr {
				require.Contains(t, result.ForLLM, want, "fixture: the start failed on a different path")
			}

			require.Equal(t, approvalRefused2291, loginProbe2291(t, tool.proxy.Addr(), fakeOnceLogin2291, target),
				"the one-time login still works after the failed start")
			require.Equal(t, int32(1), proxied.Load(), "only the first probe may reach the website")
			require.Zero(t, unexpected.Load())
		})
	}
}
