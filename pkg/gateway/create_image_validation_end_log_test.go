//go:build s1seams

package gateway

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestUnusablePictureProducesOneProviderFailureEndLine(t *testing.T) {
	good := imagefixture.Picture(t, color.NRGBA{B: 119, A: 255})
	broken := good[:len(good)/2]
	require.Equal(t, "image/png", http.DetectContentType(broken), "broken fixture still has the PNG signature")
	_, err := png.Decode(bytes.NewReader(broken))
	require.Error(t, err, "the recognizable PNG must not be decodable")
	// The spec's ceiling is 16,777,216 pixels; this valid PNG is just one
	// column wider than the largest allowed 4096-by-4096 square.
	hi := image.NewGray(image.Rect(0, 0, 4097, 4096))
	var big bytes.Buffer
	require.NoError(t, png.Encode(&big, hi))
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"broken", broken}, {"over-limit", big.Bytes()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			readLog := captureImageGatewayDebugLog(t)
			const prompt = "The violet kite with three yellow tails"
			step := imageSocketStep{id: "image-validation-" + tc.name, tool: "create_image", name: "kite.png", prompt: prompt, description: prompt}
			peer := imagefixture.NewServer(t, func(imagefixture.Request) imagefixture.Reply {
				return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(tc.data, `{}`)}
			})
			imagefixture.WithAddress(t, func(_, _ string) string { return peer.URL })
			f := newImageSocketFixture(t, step)
			_, _, result := f.turn(step, "", "")
			require.Equal(t, "error", result.Status)
			require.Len(t, peer.Requests(), 1)
			_, err := os.Stat(filepath.Join(f.work, "images", step.name))
			require.ErrorIs(t, err, os.ErrNotExist, "an unusable picture is never saved")
			captured := readLog()
			require.Len(t, imageGatewayLogFields(t, captured, "picture request written out", "call_id", step.id), 1)
			ended := imageGatewayLogFields(t, captured, "picture call ended", "call_id", step.id)
			require.Len(t, ended, 1, "one end line for the single provider request")
			assert.Equal(t, imagefixture.Provider, ended[0]["connection"])
			assert.Equal(t, imagefixture.Model, ended[0]["model"])
			assert.Equal(t, float64(http.StatusOK), ended[0]["status"])
			assert.Equal(t, "no_usable_picture", ended[0]["outcome"], "provider receipt describes validation failure, not picture received")
			reason, _ := ended[0]["answer_form"].(string)
			assert.NotEmpty(t, reason, "the failure end line includes a safe explanation of the unusable answer")
			assertImageLogHasNoCredentials(t, captured)
			assert.NotContains(t, pictureCallLog(t, captured), prompt)
			assert.NotContains(t, captured, base64.StdEncoding.EncodeToString(tc.data))
		})
	}
}
