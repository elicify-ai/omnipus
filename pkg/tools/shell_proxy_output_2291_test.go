//go:build !windows

package tools

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// #2291: an approved request reaches the website from a background command.
func TestShellApprovedBackgroundRequestReachesWebsite2291(t *testing.T) {
	target, proxied, unexpected := proxyOrigin2291(t, proxyBody2291)
	tool, ctx, approval := proxyCommandFixture2291(t)
	done := make(chan *ToolResult, 1)
	start := tool.ExecuteAsync(ctx, map[string]any{
		"action":            "run",
		"command":           "curl -q -fsS --noproxy '' --max-time 10 " + target,
		"run_in_background": true,
		"timeout_seconds":   float64(20),
	}, func(_ context.Context, result *ToolResult) { done <- result })
	require.NotNil(t, start)
	require.False(t, start.IsError, "background command did not start")
	result := waitProxyCommand2291(t, done)
	require.Zero(t, approval.callCount(), "no card under Auto")
	require.Zero(t, unexpected.Load(), "origin received a direct or malformed request")
	require.Equal(t, int32(1), proxied.Load(), "approved background request did not reach the origin through the proxy (command failed: %t)", result.IsError)
	require.False(t, result.IsError, "approved background request failed")
	require.True(t, strings.Contains(result.ContentForLLM(), strings.TrimSpace(proxyBody2291)), "background result omitted the website response")
}

func runProxyCommand2291(t *testing.T, tool *ExecTool, ctx context.Context, command string) *ToolResult {
	t.Helper()
	res := tool.Execute(ctx, map[string]any{"action": "run", "command": command, "timeout_seconds": float64(20)})
	require.NotNil(t, res)
	require.False(t, res.IsError, "foreground fixture command failed")
	return res
}

// #2291 row 1: the proxy address stays visible in foreground output.
func TestShellProxyAddressKeepsAddressButHidesLogin2291(t *testing.T) {
	target, proxied, unexpected := proxyOrigin2291(t, proxyBody2291)
	tool, ctx, approval := proxyCommandFixture2291(t)
	writeProxyFixture2291(t, tool, "show-address.sh", `echo "$http_proxy"`+"\n")
	result := runProxyCommand2291(t, tool, ctx, "sh show-address.sh && "+curl2291+"-o response.txt "+target)
	require.Zero(t, approval.callCount(), "no card under Auto")
	require.Equal(t, int32(1), proxied.Load())
	require.Zero(t, unexpected.Load())
	want := "http://[FILTERED]:run@" + tool.proxy.Addr() + "\n"
	equalProxyOutput2291(t, "foreground result", result.ForLLM, want)
	equalProxyOutput2291(t, "foreground feedback", result.ForUser, want)
}

// T-BC-4 / #2305 FR-009: Auto gives the command a real one-time login, but
// the printed address hides that login from both the model and the person.
func TestShellForegroundAutoMasksObservedOneTimeProxyLogin2291(t *testing.T) {
	target, proxied, unexpected := proxyOrigin2291(t, proxyBody2291)
	tool, ctx, approval := proxyCommandFixture2291(t)
	writeProxyFixture2291(t, tool, "save-and-show-address.sh", `printf '%s\n' "$http_proxy" > address.txt && printf '%s\n' "$http_proxy"`+"\n")
	result := runProxyCommand2291(t, tool, ctx, "sh save-and-show-address.sh && "+curl2291+"-o response.txt "+target)
	require.Zero(t, approval.callCount(), "#2305 FR-009: no card under Auto")
	require.Equal(t, int32(1), proxied.Load(), "exactly one request must reach the origin through the proxy")
	require.Zero(t, unexpected.Load(), "the origin must not see a direct or malformed request")

	address, err := os.ReadFile(filepath.Join(tool.workingDir, "address.txt"))
	require.True(t, err == nil, "the workspace file with the actual proxy address must be readable")
	// Never pass the raw address, parser error, login, or unfiltered output to a failure diagnostic.
	require.False(t, bytes.Contains(address, []byte("[FILTERED]")), "the saved address must not be masked")
	parsed, err := url.Parse(strings.TrimSpace(string(address)))
	require.True(t, err == nil && parsed != nil && parsed.User != nil, "the saved address must be a URL with a login")
	require.True(t, parsed.Scheme == "http" && parsed.Host == tool.proxy.Addr(), "the saved address must point to the fixture proxy")
	password, present := parsed.User.Password()
	require.True(t, present && password == "run", "the child proxy URL must carry the fixed proxy password")
	login := parsed.User.Username()
	require.True(t, regexp.MustCompile(`^once-[0-9a-f]+$`).MatchString(login), "the saved proxy login must be a one-time login")

	want := "http://[FILTERED]:run@" + tool.proxy.Addr() + "\n"
	for _, output := range []struct{ surface, text string }{
		{"foreground model output", result.ForLLM},
		{"foreground user output", result.ForUser},
	} {
		equalProxyOutput2291(t, output.surface, output.text, want)
		require.False(t, strings.Contains(output.text, login), "%s still contains the actual proxy login", output.surface)
	}
}

func checkVerboseProxyOutput2291(t *testing.T, result *ToolResult, login string) {
	t.Helper()
	for _, output := range []struct{ surface, text string }{
		{"foreground result", result.ForLLM},
		{"foreground feedback", result.ForUser},
	} {
		if !strings.Contains(output.text, "with user '[FILTERED]'\n") {
			t.Errorf("%s did not replace the plain proxy login", output.surface)
		}
		if !strings.Contains(strings.ToLower(output.text), "> proxy-authorization: basic [filtered]\r\n") {
			t.Errorf("%s did not replace the encoded proxy login", output.surface)
		}
		if login != "" && (strings.Contains(output.text, login) || strings.Contains(output.text, encodedProxyLogin2291(login))) {
			t.Errorf("%s still contains a fixture login", output.surface)
		}
	}
}

// #2291 row 2: verbose output hides both spellings of a one-command login.
func TestShellVerboseRequestHidesOneCommandLogin2291(t *testing.T) {
	target, proxied, unexpected := proxyOrigin2291(t, proxyBody2291)
	tool, ctx, approval := proxyCommandFixture2291(t)
	result := runProxyCommand2291(t, tool, ctx, curl2291+"-v "+target)
	require.Zero(t, approval.callCount(), "no card under Auto")
	require.Equal(t, int32(1), proxied.Load())
	require.Zero(t, unexpected.Load())
	checkVerboseProxyOutput2291(t, result, "")
}

func encodedProxyLogin2291(login string) string {
	return base64.StdEncoding.EncodeToString([]byte(login + ":"))
}

func backgroundProxyWrites2291(t *testing.T, tool *ExecTool, ctx context.Context, target, first, ready, second string) (string, *ToolResult) {
	t.Helper()
	live, completion, _ := runProxyWrites2291(t, tool, ctx, target, first, ready, second)
	return live, completion
}

// Emit two fixture writes with a live read between them. The approved request
// is last so live and final masking are testable independently of delivery.
func runProxyWrites2291(t *testing.T, tool *ExecTool, ctx context.Context, target, first, ready, second string) (string, *ToolResult, string) {
	t.Helper()
	const releaseFile = "release.txt"
	writeProxyFixture2291(t, tool, "first.txt", first+"\n")
	writeProxyFixture2291(t, tool, "second.txt", second+"\n")
	writeProxyFixture2291(t, tool, "writes.sh", `IFS= read -r part < first.txt; printf '%s' "$part"; `+
		`while [ ! -f release.txt ]; do sleep 0.02; done; `+
		`IFS= read -r part < second.txt; printf '%s\n' "$part"`+"\n")
	done := make(chan *ToolResult, 1)
	command := "sh writes.sh && curl -q -fs --noproxy '' --max-time 10 -o response.txt " + target
	var start *ToolResult
	withFixedRandom2291(func() {
		start = tool.ExecuteAsync(ctx, map[string]any{
			"action": "run", "command": command, "run_in_background": true, "timeout_seconds": float64(20),
		}, func(_ context.Context, result *ToolResult) { done <- result })
	})
	require.NotNil(t, start)
	require.False(t, start.IsError, "background fixture command did not start")
	var started generated.BashSessionResult
	require.True(t, json.Unmarshal([]byte(start.ForLLM), &started) == nil, "invalid background start response")
	require.NotEmpty(t, started.SessionId)
	release := func() error { return os.WriteFile(filepath.Join(tool.workingDir, releaseFile), nil, 0o600) }
	defer func() {
		if done != nil {
			if err := release(); err != nil {
				t.Error("could not release background fixture command")
			}
			waitProxyCommand2291(t, done)
		}
	}()
	live := readLiveProxyWrite2291(t, tool, ctx, started.SessionId, ready)
	require.NoError(t, release())
	completion := waitProxyCommand2291(t, done)
	done = nil
	return live, completion, started.SessionId
}

func readLiveProxyWrite2291(t *testing.T, tool *ExecTool, ctx context.Context, sessionID, ready string) string {
	t.Helper()
	var live strings.Builder
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		result := tool.Execute(ctx, map[string]any{"action": "read", "session_id": sessionID})
		require.NotNil(t, result)
		require.False(t, result.IsError, "live read failed")
		var read generated.BashSessionResult
		require.True(t, json.Unmarshal([]byte(result.ForLLM), &read) == nil, "invalid live read response")
		require.Equal(t, string(StatusRunning), read.Status, "read must occur while the command is still running")
		if read.Output != nil {
			live.WriteString(*read.Output)
		}
		if strings.Contains(live.String(), ready) {
			return live.String()
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("first background write was not available while the command was still running")
	return ""
}

// #2291 row 4: both the live read and the end result hide the login.
func TestShellBackgroundReadAndCompletionHideLogin2291(t *testing.T) {
	target, _, _ := proxyOrigin2291(t, proxyBody2291)
	tool, ctx, _ := proxyCommandFixture2291(t)
	login := madeUpOnceLogin2291
	pair := login + "|" + encodedProxyLogin2291(login)
	const ready = ":live-ready:"
	live, completion := backgroundProxyWrites2291(t, tool, ctx, target,
		"live:"+pair+ready+"........", ready, "end:"+pair+":end-ready:")
	for _, output := range []struct{ surface, text, want string }{
		{"live read", live, "live:[FILTERED]|[FILTERED]" + ready},
		{"completion result", completion.ForLLM, "end:[FILTERED]|[FILTERED]:end-ready:"},
		{"completion feedback", completion.ForUser, "end:[FILTERED]|[FILTERED]:end-ready:"},
	} {
		if !strings.Contains(output.text, output.want) || strings.Contains(output.text, login) || strings.Contains(output.text, encodedProxyLogin2291(login)) {
			t.Errorf("%s did not hide both fixture login spellings", output.surface)
		}
	}
}

// #2291 row 5: two writes still produce one replacement.
func TestShellSplitWritesProduceOneLoginReplacement2291(t *testing.T) {
	target, _, _ := proxyOrigin2291(t, proxyBody2291)
	tool, ctx, _ := proxyCommandFixture2291(t)
	login := madeUpOnceLogin2291
	const split = 6
	const prefix = "split-start:.........."
	const ready = "split-start:"
	const suffix = ":split-end\n"
	require.Greater(t, len(login), split)
	live, completion := backgroundProxyWrites2291(t, tool, ctx, target, prefix+login[:split], ready, login[split:]+strings.TrimSuffix(suffix, "\n"))
	bodyPrefix := strings.SplitN(completion.ForLLM, "\n\n", 2)
	require.Equal(t, 2, len(bodyPrefix), "completion must include the child output")
	equalProxyOutput2291(t, "joined split output", live+bodyPrefix[1], prefix+"[FILTERED]"+suffix)
}

const ordinaryProxyOutput2291 = "  ordinary: http://sample-name:example@unrelated.invalid/item  \n\tsecond line\n"

// #2291 row 6: proxy transport works and unrelated output is byte-identical.
func TestShellApprovedRequestPreservesOrdinaryOutput2291(t *testing.T) {
	target, proxied, unexpected := proxyOrigin2291(t, ordinaryProxyOutput2291)
	tool, ctx, approval := proxyCommandFixture2291(t)
	result := runProxyCommand2291(t, tool, ctx, curl2291+target)
	require.Zero(t, approval.callCount(), "no card under Auto")
	require.Equal(t, int32(1), proxied.Load())
	require.Zero(t, unexpected.Load())
	equalProxyOutput2291(t, "ordinary result", result.ForLLM, ordinaryProxyOutput2291)
	equalProxyOutput2291(t, "ordinary feedback", result.ForUser, ordinaryProxyOutput2291)
}

// #2291 row 7: without a login the proxy URL and ordinary output are unchanged.
func TestShellWithoutProxyLoginLeavesOutputUnchanged2291(t *testing.T) {
	tool, ctx, _ := proxyCommandFixture2291(t)
	writeProxyFixture2291(t, tool, "ordinary.sh", `echo "$http_proxy" && printf '%s' '`+ordinaryProxyOutput2291+"'\n")
	// Ordinary Auto calls now mint a login (FR-009). Exercise real foreground
	// execution with the address configured but no login at the spawn boundary.
	lim, err := sandbox.BuildLimits(tool.workingDir, tool.proxy, 20)
	require.NoError(t, err)
	require.Empty(t, lim.EgressProxyToken)
	result := tool.runForeground(ctx, "sh ordinary.sh", lim, 20, nil, programs.ResolvedPrograms{})
	require.NotNil(t, result)
	require.False(t, result.IsError, "the no-login fixture command must execute")
	want := "http://" + tool.proxy.Addr() + "\n" + ordinaryProxyOutput2291
	equalProxyOutput2291(t, "result without a login", result.ForLLM, want)
	equalProxyOutput2291(t, "feedback without a login", result.ForUser, want)
}

// #2291: successive reads of background output hide both login spellings,
// including the one split at the end of the first write.
func TestShellBackgroundSuccessiveReadsHideSplitLogin2291(t *testing.T) {
	for _, tc := range []struct {
		name         string
		splitEncoded bool
	}{
		{name: "split_plain"},
		{name: "split_encoded", splitEncoded: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target, _, _ := proxyOrigin2291(t, proxyBody2291)
			tool, ctx, _ := proxyCommandFixture2291(t)
			plain := madeUpOnceLogin2291
			whole, split := encodedProxyLogin2291(plain), plain
			if tc.splitEncoded {
				whole, split = split, whole
			}
			const prefix, ready, suffix = "start:", "|next:", ":end"
			mid := len(split) / 2
			first, _, sessionID := runProxyWrites2291(t, tool, ctx, target,
				prefix+whole+ready+split[:mid], ready, split[mid:]+suffix)
			result := tool.Execute(ctx, map[string]any{"action": "read", "session_id": sessionID})
			require.NotNil(t, result)
			require.False(t, result.IsError, "read after completion failed")
			var read generated.BashSessionResult
			require.True(t, json.Unmarshal([]byte(result.ForLLM), &read) == nil, "invalid read after completion")
			require.Equal(t, string(StatusDone), read.Status, "the second read must be after completion")
			require.NotNil(t, read.Output, "the second read must return the remaining output")
			want := prefix + "[FILTERED]" + ready + "[FILTERED]" + suffix + "\n"
			equalProxyOutput2291(t, "joined background reads", first+*read.Output, want)
		})
	}
}

// #2291: when an earlier read drained a replacement, completion explains it.
func TestShellBackgroundCompletionNoteSaysLogin2291(t *testing.T) {
	session := &ProcessSession{outputBuffer: bytes.NewBufferString("[FILTERED]"), programMasked: true}
	require.Equal(t, "[FILTERED]", session.Read(), "the earlier read must drain the replacement")
	session.mu.Lock()
	defer session.mu.Unlock()
	require.Equal(t, "Output read earlier showed [FILTERED] where a login was hidden.", session.completionOutputLocked())
}

// #2291: background Git uses the same proxy login method as foreground Git.
func TestSandboxLimitsEnvBackgroundSetsGitProxyAuthMethod2291(t *testing.T) {
	const key = "GIT_HTTP_PROXY_AUTHMETHOD"
	t.Setenv(key, "")
	authMethods := func(limits sandbox.Limits) []string {
		var methods []string
		for _, entry := range sandboxLimitsEnv(limits) {
			if value, ok := strings.CutPrefix(entry, key+"="); ok {
				methods = append(methods, value)
			}
		}
		return methods
	}

	t.Run("with_proxy_login", func(t *testing.T) {
		limits := sandbox.Limits{EgressProxyAddr: "127.0.0.1:8080", EgressProxyToken: "fixture-login-2291"}
		require.Equal(t, []string{"basic"}, authMethods(limits), "a proxy login needs exactly one Git auth method")
	})
	t.Run("without_proxy", func(t *testing.T) {
		require.Zero(t, len(authMethods(sandbox.Limits{})), "Git proxy auth must be absent without a proxy")
	})
}

// #2291: one approval remains valid for a running background command.
func TestShellOnceApprovalRemainsValidDuringBackgroundRun2291(t *testing.T) {
	firstArrived, releaseFirst := make(chan struct{}), make(chan struct{})
	var firstHits, secondHits, unexpected atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.Header.Get("X-Forwarded-For") != "" {
			switch r.URL.RequestURI() {
			case "/first":
				if firstHits.Add(1) == 1 {
					close(firstArrived)
					select {
					case <-releaseFirst:
						_, _ = io.WriteString(w, "first response\n")
					case <-r.Context().Done():
					}
					return
				}
			case "/second":
				secondHits.Add(1)
				_, _ = io.WriteString(w, "second response\n")
				return
			}
		}
		unexpected.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(origin.Close)
	released := false
	defer func() {
		if !released {
			close(releaseFirst)
		}
	}()

	tool, ctx, approval := proxyCommandFixture2291(t)
	completed := make(chan *ToolResult, 1)
	start := tool.ExecuteAsync(ctx, map[string]any{
		"action": "run", "command": curl2291 + origin.URL + "/first " + origin.URL + "/second",
		"run_in_background": true, "timeout_seconds": float64(20),
	}, func(_ context.Context, result *ToolResult) { completed <- result })
	require.NotNil(t, start)
	require.False(t, start.IsError, "approved background command did not start")
	var session generated.BashSessionResult
	require.True(t, json.Unmarshal([]byte(start.ForLLM), &session) == nil, "invalid background start response")
	require.NotEmpty(t, session.SessionId)
	select {
	case <-firstArrived:
	case <-completed:
		t.Fatal("background command ended before the first proxied request")
	case <-time.After(10 * time.Second):
		t.Fatal("the first proxied request did not reach the origin")
	}
	read := tool.Execute(ctx, map[string]any{"action": "read", "session_id": session.SessionId})
	require.NotNil(t, read)
	require.False(t, read.IsError, "could not read background status")
	var running generated.BashSessionResult
	require.True(t, json.Unmarshal([]byte(read.ForLLM), &running) == nil, "invalid background status response")
	require.Equal(t, string(StatusRunning), running.Status, "the first response must be held while the command is still running")
	require.Zero(t, secondHits.Load(), "the second request arrived before the first response was released")
	close(releaseFirst)
	released = true

	result := waitProxyCommand2291(t, completed)
	require.Zero(t, approval.callCount(), "no card under Auto")
	require.Zero(t, unexpected.Load(), "the origin received a direct, repeated or unexpected request")
	require.Equal(t, int32(1), firstHits.Load(), "expected one first request")
	require.Equal(t, int32(1), secondHits.Load(), "approval did not carry over to the second request of the running command")
	require.False(t, result.IsError, "the background command failed")
}
