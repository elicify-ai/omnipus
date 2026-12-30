//go:build s1seams

package gateway

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestCreateImageProviderLogMasksQuotedDescriptionButKeepsItsOwnWords(t *testing.T) {
	const description = "Paint dusky whitethorn alabaster moonstone periwinkle beside water"
	const prefix, suffix = "Renderer could not process ", " because the service was busy."
	for _, tc := range []struct{ name, diagnostic, logged string }{
		{"middle half quoted", prefix + "whitethorn alabaster moonstone periwinkle" + suffix, prefix + "[description]" + suffix},
		{"two words in common", prefix + "alabaster moonstone" + suffix, prefix + "alabaster moonstone" + suffix},
	} {
		t.Run(tc.name, func(t *testing.T) {
			readLog := captureImageGatewayDebugLog(t)
			body, err := json.Marshal(map[string]any{"error": map[string]any{"message": tc.diagnostic}})
			require.NoError(t, err)
			peer := imagefixture.NewServer(t, func(imagefixture.Request) imagefixture.Reply {
				return imagefixture.Reply{Status: http.StatusInternalServerError, Body: body}
			})
			imagefixture.WithAddress(t, func(_, _ string) string { return peer.URL })
			step := imageSocketStep{id: "provider-diagnostic", tool: "create_image", name: "picture.png", prompt: description, description: description}
			f := newImageSocketFixture(t, step)
			_, _, result := f.turn(step, "", "")
			requests := peer.Requests()
			require.Len(t, requests, 1)
			require.Equal(t, description, requests[0].Fields["prompt"], "only the log, not the request, masks the quote")
			require.Equal(t, "error", result.Status)
			require.NotNil(t, result.Error)
			require.Equal(t, "OpenRouter answered with an error. The picture may have been charged, so I didn't try again.", *result.Error)
			captured := readLog()
			assertImageLogHasNoCredentials(t, captured)
			ended := imageGatewayLogFields(t, captured, "picture call ended", "call_id", step.id)
			require.Len(t, ended, 1)
			require.Equal(t, float64(http.StatusInternalServerError), ended[0]["status"])
			require.Equal(t, tc.logged, ended[0]["provider_text"], "preserve the provider's own diagnostic around the quotation")
			if tc.diagnostic != tc.logged {
				pictureLog := pictureCallLog(t, captured)
				for _, word := range []string{"whitethorn", "alabaster", "moonstone", "periwinkle"} {
					require.NotContains(t, pictureLog, word, "no picture-call log line exposes any quoted word")
				}
			}
		})
	}
}
