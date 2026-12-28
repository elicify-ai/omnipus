package images

import (
	"encoding/base64"
	"image/color"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDocumentedDirectImageRequestsTranslateEveryShapeAndQuality(t *testing.T) {
	picture := laneCPNG(t, 1, 1, color.Black)
	start := Input{Data: laneCPNG(t, 1, 1, color.White), MIMEType: "image/png"}
	connections := append([]documentedKeyConnection(nil), documentedKeyConnections...)
	lite := connections[1]
	lite.model = "gemini-3.1-flash-lite-image"
	connections = append(connections, lite)
	for _, c := range connections {
		for _, shape := range []struct{ name, pixels, ratio string }{
			// S-01 fixes the proportions. OpenAI Images documents these three
			// preset sizes, all valid explicit MiniMax H3 dimensions as well.
			{"square", "1024x1024", "1:1"},
			{"landscape", "1536x1024", "3:2"},
			{"portrait", "1024x1536", "2:3"},
		} {
			for _, quality := range []struct{ name, googleSize string }{
				{"low", "1K"}, {"medium", "1K"}, {"high", "2K"},
			} {
				for _, mode := range []string{"create", "change"} {
					t.Run(c.provider+"/"+c.model+"/"+shape.name+"/"+quality.name+"/"+mode, func(t *testing.T) {
						edit := mode == "change"
						req := Request{Model: c.model, Prompt: laneCPrompt, Quality: quality.name, Shape: shape.name, CallID: laneCCallID}
						endpoint := c.createURL
						if edit {
							req.Images = []Input{start}
							endpoint = c.changeURL
						}
						want := wantDocumentedDirectImageBody(c, req, shape.pixels, shape.ratio, quality.googleSize)
						assertDocumentedDirectImageExchange(t, c, req, endpoint, edit, picture, want)
					})
				}
			}
		}
	}
}

// FR-12/13 and T-13: build the documented wire envelope independently of the
// shipping row. Exact equality also excludes unsupported or invented fields.
func wantDocumentedDirectImageBody(c documentedKeyConnection, req Request, pixels, ratio, googleSize string) map[string]any {
	if c.provider == "google" {
		parts := make([]any, 1, 1+len(req.Images))
		parts[0] = map[string]any{"type": "text", "text": req.Prompt}
		for _, source := range req.Images {
			parts = append(parts, map[string]any{"type": "image", "mime_type": source.MIMEType, "data": base64.StdEncoding.EncodeToString(source.Data)})
		}
		format := map[string]any{"type": "image", "aspect_ratio": ratio}
		if c.model != "gemini-3.1-flash-lite-image" {
			format["image_size"] = googleSize
		}
		return map[string]any{"model": req.Model, "input": parts, "response_format": format, "store": false}
	}
	body := map[string]any{"model": req.Model, "prompt": req.Prompt, "size": pixels}
	if c.provider == "openai" {
		body["quality"] = req.Quality
	} else {
		body["response_format"], body["output_format"] = "b64_json", "png"
	}
	if len(req.Images) > 0 {
		inputs := make([]any, 0, len(req.Images))
		for _, source := range req.Images {
			inputs = append(inputs, map[string]any{"image_url": laneCDataURL(source)})
		}
		body["images"] = inputs
	}
	return body
}

func assertDocumentedDirectImageExchange(t *testing.T, c documentedKeyConnection, request Request, endpoint string, edit bool, picture []byte, want map[string]any) {
	t.Helper()
	address, err := url.Parse(endpoint)
	require.NoError(t, err)
	answer, tokens := documentedKeyAnswer(t, c, edit, picture)
	var posts atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		checkDocumentedKeyHeaders(t, c, r)
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, address.RequestURI(), r.URL.RequestURI())
		assert.Equal(t, want, laneCReadObject(t, r), "exact request body including shape, quality and field omissions")
		laneCWrite(t, w, answer)
	}))
	t.Cleanup(peer.Close)
	result, err := laneCCaller(t, laneCConnection(c.provider, int64(len(picture))), peer.URL, laneCGuard).Create(laneCWithGuard(t), request)
	require.EqualValues(t, 1, posts.Load(), "one provider request for this shape and quality")
	laneCResult(t, result, err, picture, tokens)
}
