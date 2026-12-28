//go:build s1seams

package agent

import (
	"image/color"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

// FR-18 and #2310 row 6: a valid saved proxy address with userinfo, not an
// address rejected by the parser, is used when making the picture call.
func TestA2CreateImageUnreachableSavedProxyDoesNotLogUserinfo(t *testing.T) {
	readLog := captureLogFile(t, logger.DEBUG)
	picture := imagefixture.Picture(t, color.NRGBA{B: 87, A: 255})
	server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	f := newLoopImageFixture(t,
		loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
		loopImageStep(loopImageCall("proxy", "proxy turn drawing", "proxy.png")), loopImageTerminal())
	loopImageControl(t, f, server, picture)

	// Allocate an unused local port and close it so the proxy cannot accept
	// the connection. The image server remains available at another port.
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	host := listener.Addr().String()
	require.NoError(t, listener.Close())
	const user, password = "fixture proxy person", "fixture proxy word"
	proxy := url.URL{Scheme: "http", Host: host, User: url.UserPassword(user, password)}
	cfg, err := f.loop.GetConfig().Clone()
	require.NoError(t, err)
	cfg.Providers[0].Proxy = proxy.String()
	f.loop.mu.Lock()
	f.loop.cfg = cfg
	f.loop.mu.Unlock()

	sid, turn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, turn, "picture call with unreachable proxy"))
	assertLoopImageRequests(t, server, "control")
	assertLoopImageFailure(t, f, sid, "proxy", "connection_dropped",
		"I can't reach OpenRouter, so no picture was made. Check your network or proxy.", loopImageNoRequest)
	f.assertDisk(t, "proxy.png", nil)
	captured := readLog()
	control := loopImageLogForCall(t, captured, "control")
	require.Len(t, control, 2, "the available image server produced a complete write and a receipt")
	receipts := loopImageLogForCall(t, captured, "proxy")
	require.Len(t, receipts, 1, "no complete request write; one end receipt for the failed proxy call")
	require.Equal(t, "picture call ended", receipts[0]["message"])
	require.Equal(t, "not_reached", receipts[0]["outcome"])
	require.Equal(t, "connection_dropped", receipts[0]["kind"])
	require.Equal(t, float64(0), receipts[0]["status"])
	for _, spelling := range []string{user, password, url.PathEscape(user), url.PathEscape(password)} {
		if strings.Contains(captured, spelling) {
			t.Error("the log contains a component of the synthetic proxy userinfo")
		}
	}
}

// FR-08/FR-16 and #2310 row 7: a hand-edited choice cannot bypass the
// connection checks, but the provider decides whether its model ID exists.
func TestA2CreateImageRechecksHandEditedProviderButLetsItRefuseUnknownModel(t *testing.T) {
	const unknownModel = "fixture/absent-image-model"
	const vendorDiagnostic = "fixture model id does not exist"
	for _, tc := range []struct{ test, kind, reason, message string }{
		{"non-image-provider", "not_set_up", "I can't make pictures with anthropic: it doesn't offer image models.", loopImageFixSetup},
		{"disconnected-provider", "sign_in_again", "OpenRouter is signed out in Omnipus, so no picture was made. Sign in or enter the key again.", loopImageNoRequest},
		{"unknown-model", "other", "OpenRouter answered with an error. The picture may have been charged, so I didn't try again.", loopImageMayCharge},
	} {
		t.Run(tc.test, func(t *testing.T) {
			picture := imagefixture.Picture(t, color.NRGBA{R: 191, A: 255})
			server := loopImageProvider(t, func(r imagefixture.Request) imagefixture.Reply {
				if r.Fields["model"] == unknownModel {
					return imagefixture.Reply{Status: http.StatusNotFound, Body: []byte(`{"error":{"message":"` + vendorDiagnostic + `"}}`)}
				}
				return loopImageReply(picture)
			})
			f := newLoopImageFixture(t,
				loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
				loopImageStep(loopImageCall("hand-edited", "second picture", "hand-edited.png")), loopImageTerminal())
			loopImageControl(t, f, server, picture)

			// These values are already in the config, not submitted to the
			// Settings writer. Only the hand-edited selection/connection differs.
			cfg, err := f.loop.GetConfig().Clone()
			require.NoError(t, err)
			switch tc.test {
			case "non-image-provider":
				cfg.Providers = append(cfg.Providers, &config.ModelConfig{Provider: "anthropic", Model: "fixture-chat", APIKeyRef: loopImageCredRef, AuthMethod: config.AuthMethodAPIKey})
				cfg.Agents.Defaults.ImageCreationModel = &config.ImageCreationModel{Provider: "anthropic", Model: "fixture-chat"}
			case "disconnected-provider":
				cfg.Providers[0].APIKeyRef = "IMAGE_FIXTURE_WITHOUT_SAVED_KEY"
			case "unknown-model":
				cfg.Agents.Defaults.ImageCreationModel.Model = unknownModel
			}
			f.loop.mu.Lock()
			f.loop.cfg = cfg
			f.loop.mu.Unlock()

			sid, turn := f.start(t, loopImageChat)
			require.NoError(t, loopImageAwait(t, turn, "hand-edited image setting"))
			if tc.test == "unknown-model" {
				requests := server.Requests()
				require.Len(t, requests, 2, "one successful control, then one provider refusal with no retry")
				require.Equal(t, http.MethodPost, requests[1].Method)
				require.Equal(t, "/api/v1/images", requests[1].Path)
				require.Equal(t, unknownModel, requests[1].Fields["model"], "send the ID unchanged")
				require.Equal(t, "second picture", requests[1].Fields["prompt"])
			} else {
				assertLoopImageRequests(t, server, "control")
			}
			for _, text := range assertLoopImageFailure(t, f, sid, "hand-edited", tc.kind, tc.reason, tc.message) {
				assert.NotContains(t, text, vendorDiagnostic, "person and model see the normal failure, not vendor text")
			}
			f.assertDisk(t, "hand-edited.png", nil)
			assert.Empty(t, f.mediaFor(t, sid))
		})
	}
}
