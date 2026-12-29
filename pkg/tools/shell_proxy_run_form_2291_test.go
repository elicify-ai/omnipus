//go:build !windows

package tools

import (
	"context"
	"encoding/base64"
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
			target, proxied, unexpected := proxyOrigin2291(t, proxyBody2291)
			tool, ctx, approval := proxyCommandFixture2291(t)
			approval.recordGrant = false
			writeProxyFixture2291(t, tool, "printed.txt", printed)
			// The second command never runs; naming the website is what makes
			// this command ask for it and be given a login.
			args := map[string]any{
				"action": "run", "command": "cat printed.txt || " + curl2291 + target,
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
			require.Equal(t, []string{"127.0.0.1"}, approval.lastArg["hosts"], "fixture: the website was not approved")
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
