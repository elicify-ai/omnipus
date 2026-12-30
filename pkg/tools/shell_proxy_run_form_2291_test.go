//go:build !windows

package tools

import (
	"context"
	"encoding/base64"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// #2291: the login may also be sent with the password "run". Output carrying
// the Basic form of that pair hides it, in the foreground and the background.
func TestShellOutputHidesBasicFormOfLoginWithRunPassword2291(t *testing.T) {
	basic := func(pair string) string { return base64.StdEncoding.EncodeToString([]byte(pair)) }
	// The first two lines are hidden already; they show that the fixture
	// prints the login this very command was given.
	printed := "login: " + madeUpOnceLogin2291 + "\n" +
		"Proxy-Authorization: Basic " + basic(madeUpOnceLogin2291+":") + "\n" +
		"Proxy-Authorization: Basic " + basic(madeUpOnceLogin2291+":run") + "\n"
	const want = "login: [FILTERED]\n" +
		"Proxy-Authorization: Basic [FILTERED]\n" +
		"Proxy-Authorization: Basic [FILTERED]\n"

	for _, background := range []bool{false, true} {
		name := "foreground"
		if background {
			name = "background"
		}
		t.Run(name, func(t *testing.T) {
			_, proxied, unexpected := proxyOrigin2291(t, proxyBody2291)
			tool, ctx, approval := proxyCommandFixture2291(t)
			approval.recordGrant = false
			writeProxyFixture2291(t, tool, "printed.txt", printed)
			// Auto mints without a card. Capture the actual child address in a
			// private fixture file before printing the forms to be masked.
			args := map[string]any{
				"action": "run", "command": `printf '%s' "$http_proxy" > address.txt && cat printed.txt`,
				"run_in_background": background, "timeout_seconds": float64(20),
			}
			completed := make(chan *ToolResult, 1)
			var result *ToolResult
			withFixedRandom2291(func() {
				result = tool.ExecuteAsync(ctx, args, func(_ context.Context, r *ToolResult) { completed <- r })
			})
			require.NotNil(t, result)
			require.False(t, result.IsError, "command did not run")
			if background {
				result = waitProxyCommand2291(t, completed)
				require.False(t, result.IsError, "background command failed")
			}
			require.Zero(t, approval.callCount(), "ordinary Auto makes no card")
			address, err := os.ReadFile(filepath.Join(tool.workingDir, "address.txt"))
			require.True(t, err == nil, "the real child must write its proxy address")
			parsed, err := url.Parse(string(address))
			require.True(t, err == nil && parsed != nil && parsed.User != nil, "the child must receive an authenticated proxy URL")
			password, present := parsed.User.Password()
			require.True(t, present && password == "run" && parsed.Host == tool.proxy.Addr() &&
				parsed.User.Username() == madeUpOnceLogin2291, "fixture: the command did not receive the login whose forms it prints")
			require.Zero(t, proxied.Load(), "the fixture must not use the network")
			require.Zero(t, unexpected.Load())

			for _, output := range []struct{ surface, text string }{
				{"result", result.ForLLM}, {"feedback", result.ForUser},
			} {
				body := output.text
				if background {
					_, after, found := strings.Cut(body, "\n\n")
					require.True(t, found, "completion must carry the command's output")
					body = after
				}
				equalProxyOutput2291(t, name+" "+output.surface, body, want)
			}
		})
	}
}
