//go:build s1seams

package agent

import (
	"errors"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestA2CreateImageStopDuringChatGPTRefreshSendsNoPictureRequest(t *testing.T) {
	const provider, model = "openai-chatgpt", "gpt-image-2"
	picture := imagefixture.Picture(t, color.NRGBA{B: 75, A: 255})
	images := imagefixture.NewServer(t, func(imagefixture.Request) imagefixture.Reply {
		return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{"input_tokens":10,"output_tokens":20,"total_tokens":30}`)}
	})
	requests := func() {
		t.Helper()
		got := images.Requests()
		require.Len(t, got, 1, "only the uninterrupted picture reaches the image destination")
		require.Equal(t, http.MethodPost, got[0].Method)
		require.Equal(t, "/backend-api/codex/images/generations", got[0].Path)
		require.Equal(t, "control", got[0].Fields["prompt"])
		require.Equal(t, model, got[0].Fields["model"])
	}
	imagefixture.WithAddress(t, func(_, _ string) string { return images.URL })
	gate := newLoopImageGate()
	var refreshes, correctForm atomic.Int32
	renew := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := refreshes.Add(1)
		if r.Method == http.MethodPost && r.URL.Path == "/oauth/token" && r.ParseForm() == nil &&
			r.PostForm.Get("grant_type") == "refresh_token" && r.PostForm.Get("refresh_token") == "fixture-renewal-input" {
			correctForm.Add(1)
		}
		if n == 2 {
			gate.wait(r.Context())
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, `{"access_token":"fixture-renewal-output","expires_in":3600}`); err != nil {
			t.Errorf("fixture could not return the renewal reply: %v", err)
		}
	}))
	t.Cleanup(renew.Close)
	target, err := url.Parse(renew.URL)
	require.NoError(t, err)
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	previous := http.DefaultTransport
	http.DefaultTransport = a2RenewalTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "auth.openai.com" || r.URL.Path != "/oauth/token" {
			return nil, errors.New("fixture refused an unexpected refresh destination")
		}
		local := r.Clone(r.Context())
		local.URL.Scheme, local.URL.Host, local.Host = target.Scheme, target.Host, target.Host
		return transport.RoundTrip(local)
	})
	t.Cleanup(func() { http.DefaultTransport = previous })

	f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
		cfg.Agents.Defaults.ImageCreationModel = &config.ImageCreationModel{Provider: provider, Model: model}
		cfg.Providers = []*config.ModelConfig{{Provider: provider, Model: model, AuthMethod: config.AuthMethodSignIn}}
	}, loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
		loopImageStep(loopImageCall("refresh-stop", "refresh-stop", "refresh-stop.png")), loopImageTerminal())
	// Release the HTTP boundary before fixture cleanup waits for the turn.
	defer gate.unblock()
	expire := func() {
		t.Helper()
		require.NoError(t, providers.WriteStoreOAuthCredential(provider, f.cred, providers.OAuthCredential{
			AccessToken: "fixture-expired-value", RefreshToken: "fixture-renewal-input",
			AccountID: "fixture-account", ExpiresAt: time.Now().Add(-time.Hour),
		}))
	}
	expire()
	control, controlTurn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, controlTurn, "uninterrupted renewal and picture"))
	requests()
	require.Equal(t, "success", f.savedCall(t, control, "control").Status)
	f.assertDisk(t, "control.png", picture)
	require.Len(t, f.imageRecords(t, control), 1)
	require.Len(t, f.mediaFor(t, control), 1)
	require.Equal(t, int32(1), correctForm.Load(), "the positive turn really renewed before sending")
	expire()
	sid, turn := f.start(t, loopImageChat)
	loopImageAwait(t, gate.arrived, "the second real OAuth request waiting for its reply")
	require.Equal(t, int32(2), correctForm.Load())
	require.Equal(t, []string{"refresh-stop"}, f.started(sid))
	requests()
	f.stop(t, sid)
	gate.unblock()
	require.NoError(t, loopImageAwait(t, turn, "turn stopped during renewal"))
	require.Equal(t, int32(2), refreshes.Load(), "no renewal retry")
	requests()
	f.assertDisk(t, "refresh-stop.png", nil)
	f.assertCount(t, sid, 0)
	require.Empty(t, f.mediaFor(t, sid))
	require.True(t, f.liveEnd(t, sid, "refresh-stop").Cancelled)
	require.Equal(t, "cancelled", f.savedCall(t, sid, "refresh-stop").Status)
}

type a2RenewalTransport func(*http.Request) (*http.Response, error)

func (f a2RenewalTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
