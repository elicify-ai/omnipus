//go:build s1seams

package gateway

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestCreateImageReplyFramingDoesNotRetryDuringTheTurn(t *testing.T) {
	const prefix = `{"data":[`
	for _, tc := range []struct {
		name, body, kind, reason string
		cutShort                 bool
	}{
		{"complete unusable answer", prefix, "other",
			"OpenRouter did not send a usable picture. It may have been charged, so I didn't try again.", false},
		{"interrupted transfer", prefix + "]", "connection_dropped",
			"The connection to OpenRouter dropped before the picture arrived. It may have been charged, so I didn't try again.", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := imagefixture.NewServer(t, func(imagefixture.Request) imagefixture.Reply {
				return imagefixture.Reply{Status: http.StatusOK, Body: []byte(tc.body), CutShort: tc.cutShort}
			})
			imagefixture.WithAddress(t, func(_, _ string) string { return provider.URL })
			const prompt = "Draw a yellow kite above a hill."
			step := imageSocketStep{id: "kite-picture", tool: "create_image", name: "kite.png", prompt: prompt, description: prompt}
			f := newImageSocketFixture(t, step)
			mediaFrames := 0
			_, _, result := f.turn(step, "", "", func(kind string, _ []byte) {
				if kind == "media" {
					mediaFrames++
				}
			})
			// The turn is complete, not merely at its first tool result.
			requests := provider.Requests()
			require.Len(t, requests, 1, "neither failure may prompt an automatic second provider request")
			require.Equal(t, http.MethodPost, requests[0].Method)
			require.Equal(t, "/api/v1/images", requests[0].Path)
			require.Equal(t, imagefixture.Model, requests[0].Fields["model"])
			require.Equal(t, prompt, requests[0].Fields["prompt"])
			require.Equal(t, "error", result.Status)
			require.NotNil(t, result.Error)
			require.Equal(t, tc.reason, *result.Error)
			// The public failure kind alone chooses whether Try again is shown.
			require.Equal(t, map[string]any{
				"error": "image_failed", "kind": tc.kind, "reason": tc.reason, "tool": step.tool,
				"message": "The picture may already be charged. Do not try again unless the user asks.",
			}, result.Result)
			require.Zero(t, mediaFrames, "no failed picture is shown")
			_, err := os.Stat(filepath.Join(f.work, "images", step.name))
			require.ErrorIs(t, err, os.ErrNotExist, "no failed picture is saved")
		})
	}
}
