//go:build linux

package tools

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewStartup_RechecksAfterReadinessBeforePublishing(t *testing.T) {
	for _, tc := range []struct{ cause, want string }{
		{"exit", "ended"},
		{"cancel", "turn was stopped"},
		{"remove", "agent was removed"},
		{"close", "shutting down"},
	} {
		t.Run(tc.cause, func(t *testing.T) {
			_, work, home := cacheToolFixture(t)
			reg := sandbox.NewDevServerRegistry()
			t.Cleanup(reg.Close)
			p := prepareRepairPreview(t, reg, work, home, "self", "before-publish", "serve", "", previewStartupBody)
			hook, ok := any(p.tool).(interface{ SetPreviewBeforePublishHookForTest(fn func()) })
			if !ok {
				t.Fatal("BLOCKED: preview readiness-to-publication gate not implemented — required by repair order row 4b")
			}
			passedProbe, release := make(chan struct{}), make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			defer resume()
			hook.SetPreviewBeforePublishHookForTest(func() {
				close(passedProbe)
				<-release
			})
			p.launch()
			process := p.fixture.Ready("parent")
			awaitPreviewEvent(t, passedProbe, previewprocess.SetupLimit, "startup never reached its successful readiness probe")
			previewprocess.RequireListening(t, p.port, previewStartupBody)
			revokeBeforePreviewReply(t, tc.cause, p, process, reg)
			resume()

			result := p.await(t, 2*previewprocess.SetupLimit+time.Second)
			require.True(t, result.IsError, "a ready port alone must not publish a link: %s", result.ForLLM)
			require.Contains(t, strings.ToLower(result.ForLLM), tc.want)
			require.NotContains(t, result.ForLLM, "/preview/")
			require.True(t, process.Exited(), "no process may be left behind when the start is refused")
			require.NoError(t, previewprocess.BindError(p.port))
		})
	}
}

func revokeBeforePreviewReply(t *testing.T, cause string, p *repairPreviewStart, process *previewprocess.Process, reg *sandbox.DevServerRegistry) {
	t.Helper()
	switch cause {
	case "cancel":
		p.cancel()
		require.ErrorIs(t, p.ctx.Err(), context.Canceled)
		return
	case "exit":
		require.NoError(t, process.Signal(unix.SIGKILL))
	case "remove":
		require.True(t, reg.UnregisterByAgent("self"), "agent removal must revoke its reservation")
	case "close":
		go reg.Close() // The registered test cleanup also joins Close.
	default:
		t.Fatalf("unknown revocation cause %q", cause)
	}
	ctx, cancel := context.WithTimeout(t.Context(), previewprocess.SetupLimit)
	defer cancel()
	require.NoError(t, previewprocess.Until(ctx, process.Exited), "the preview process must have ended before releasing publication")
}

func TestPreviewStartup_AlreadyPublishedLinkIsRevokedWhenAgentIsRemoved(t *testing.T) {
	_, work, home := cacheToolFixture(t)
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	p := prepareRepairPreview(t, reg, work, home, "self", "published", "serve", "", previewStartupBody)
	p.launch()
	started := p.fixture.Ready("parent")
	p.assertServed(t, previewprocess.SetupLimit)
	var link struct {
		Path string `json:"path"`
	}
	require.NoError(t, json.Unmarshal([]byte(p.result.ForLLM), &link))
	parts := strings.Split(strings.Trim(link.Path, "/"), "/")
	require.Len(t, parts, 3)
	require.Equal(t, []string{"preview", "self"}, parts[:2])
	require.NotEmpty(t, parts[2])
	require.NotNil(t, reg.Lookup(parts[2]), "the published link resolves before removal")
	require.True(t, reg.UnregisterByAgent("self"))
	require.Nil(t, reg.Lookup(parts[2]), "the previously published link no longer resolves")
	require.True(t, started.Exited())
	require.NoError(t, previewprocess.BindError(p.port))
}
