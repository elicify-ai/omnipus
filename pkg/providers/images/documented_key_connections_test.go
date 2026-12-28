package images

import (
	"encoding/base64"
	"fmt"
	"image/color"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

type documentedKeyConnection struct {
	provider, model, createURL, changeURL string
}

// Official generation/edit references and the Interactions image guide.
var documentedKeyConnections = []documentedKeyConnection{
	{"openai", "gpt-image-2.6-flare", "https://api.openai.com/v1/images/generations", "https://api.openai.com/v1/images/edits"},
	{"google", "gemini-nano-banana-3", "https://generativelanguage.googleapis.com/v1beta/interactions", "https://generativelanguage.googleapis.com/v1beta/interactions"},
	{"minimax", "MiniMax-H3-Image", "https://api.minimax.io/v1/images/generations", "https://api.minimax.io/v1/images/edits"},
}

func (c documentedKeyConnection) request() Request {
	return Request{Model: c.model, Prompt: laneCPrompt, Quality: "high", Shape: "landscape", CallID: laneCCallID}
}

func checkDocumentedKeyHeaders(t *testing.T, c documentedKeyConnection, r *http.Request) {
	t.Helper()
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		t.Errorf("content type = %q, want application/json: %v", mediaType, err)
	}
	want := map[string][]string{
		"Authorization": {"Bearer " + laneCKey}, "X-Goog-Api-Key": nil, "Api-Revision": nil,
		"Chatgpt-Account-Id": nil, "Originator": nil, "Idempotency-Key": nil,
	}
	if c.provider == "google" {
		want["Authorization"] = nil
		want["X-Goog-Api-Key"] = []string{laneCKey}
		want["Api-Revision"] = []string{"2026-05-20"}
	}
	for name, exp := range want {
		if got := r.Header.Values(name); !reflect.DeepEqual(got, exp) {
			t.Errorf("header %q = %q, want %q using only the fixture credential", name, got, exp)
		}
	}
	if r.URL.RawQuery != "" {
		t.Error("no key or other request parameter belongs in the URL query")
	}
}

func documentedKeyWire(c documentedKeyConnection, request Request, googleSize string) map[string]any {
	body := map[string]any{"model": c.model}
	if c.provider == "google" {
		parts := make([]any, 0, 1+len(request.Images))
		parts = append(parts, map[string]any{"type": "text", "text": laneCPrompt})
		for _, in := range request.Images {
			parts = append(parts, map[string]any{"type": "image", "mime_type": in.MIMEType, "data": base64.StdEncoding.EncodeToString(in.Data)})
		}
		format := map[string]any{"type": "image", "aspect_ratio": "3:2"}
		if googleSize != "" {
			format["image_size"] = googleSize
		}
		body["input"], body["response_format"], body["store"] = parts, format, false
		return body
	}
	body["prompt"], body["size"] = laneCPrompt, "1536x1024"
	if c.provider == "openai" {
		body["quality"] = "high"
	} else {
		// MiniMax uses the synchronous Images interface, requesting inline PNG.
		body["response_format"], body["output_format"] = "b64_json", "png"
	}
	if len(request.Images) != 0 {
		inputs := make([]any, 0, len(request.Images))
		for _, in := range request.Images {
			inputs = append(inputs, map[string]any{"image_url": laneCDataURL(in)})
		}
		body["images"] = inputs
	}
	return body
}

// From the documentation, not recorded. The image bytes are local synthetic
// PNGs replacing documentation placeholders. Google combines its documented
// text response envelope and Image schema. For MiniMax, substitute documented
// b64_json delivery for the URL in the synchronous JSON examples, and keep
// each example's token numbers. OpenAI's two reference examples report zeros.
func documentedKeyAnswer(t *testing.T, c documentedKeyConnection, edit bool, picture []byte) ([]byte, [3]*int) {
	t.Helper()
	data := base64.StdEncoding.EncodeToString(picture)
	switch c.provider {
	case "google":
		return []byte(fmt.Sprintf(`{"status":"completed","steps":[{"type":"model_output","content":[{"type":"image","mime_type":"image/png","data":%q}]}],"usage":{"total_input_tokens":7,"total_output_tokens":23,"total_thought_tokens":49,"total_tokens":79}}`, data)), [3]*int{new(7), new(23), new(79)}
	case "openai":
		return []byte(fmt.Sprintf(`{"created":0,"output_format":"png","data":[{"b64_json":%q}],"usage":{"input_tokens":0,"output_tokens":0,"total_tokens":0}}`, data)), [3]*int{new(0), new(0), new(0)}
	case "minimax":
		if edit {
			return []byte(fmt.Sprintf(`{"created":1792308678,"data":[{"b64_json":%q,"size":"5440x3072"}],"output_format":"png","usage":{"generated_images":1,"input_tokens":23905,"output_tokens":16320,"total_tokens":40225}}`, data)), [3]*int{new(23905), new(16320), new(40225)}
		}
		return []byte(fmt.Sprintf(`{"created":1792308678,"data":[{"b64_json":%q,"size":"2720x1536"},{"error":{"code":"1027","message":"output image failed content safety check"}}],"output_format":"png","usage":{"generated_images":1,"input_tokens":3174,"output_tokens":4080,"total_tokens":7254}}`, data)), [3]*int{new(3174), new(4080), new(7254)}
	default:
		t.Fatalf("no documented answer fixture for %q", c.provider)
		return nil, [3]*int{}
	}
}

func TestDocumentedImageKeyConnectionsSendExactCreateAndChangeRequests(t *testing.T) {
	picture := laneCPNG(t, 1, 1, color.Black)
	inputs := []Input{{Data: laneCPNG(t, 1, 1, color.White), MIMEType: "image/png"}, {Data: laneCJPEG(t, color.Black), MIMEType: "image/jpeg"}}
	for _, tc := range documentedKeyConnections {
		t.Run(tc.provider, func(t *testing.T) {
			// Construct without a URL substitute; inspect but never call the live URL.
			public, err := NewCaller(laneCConnection(tc.provider, 1024))
			require.NoError(t, err)
			actual, ok := public.(*caller)
			require.True(t, ok, "real documented caller must be selected")
			require.Equal(t, tc.createURL, actual.createURL)
			require.Equal(t, tc.changeURL, actual.changeURL)
			for _, edit := range []bool{false, true} {
				name, endpoint := "create", tc.createURL
				request := tc.request()
				if edit {
					name, endpoint, request.Images = "change", tc.changeURL, inputs
				}
				t.Run(name, func(t *testing.T) {
					exerciseDocumentedKeyWire(t, tc, request, endpoint, edit, "2K", picture)
				})
			}
		})
	}
}

func exerciseDocumentedKeyWire(t *testing.T, tc documentedKeyConnection, request Request, endpoint string, edit bool, size string, picture []byte) {
	t.Helper()
	address, err := url.Parse(endpoint)
	require.NoError(t, err)
	answer, tokens := documentedKeyAnswer(t, tc, edit, picture)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		checkDocumentedKeyHeaders(t, tc, r)
		if r.Method != http.MethodPost || r.URL.RequestURI() != address.RequestURI() {
			t.Errorf("request = %s %s, want POST %s", r.Method, r.URL.RequestURI(), address.RequestURI())
		}
		if got, want := laneCReadObject(t, r), documentedKeyWire(tc, request, size); !reflect.DeepEqual(got, want) {
			t.Errorf("request JSON = %#v, want exactly %#v", got, want)
		}
		laneCWrite(t, w, answer)
	}))
	t.Cleanup(srv.Close)
	out, err := laneCCaller(t, laneCConnection(tc.provider, int64(len(picture))), srv.URL, laneCGuard).Create(laneCWithGuard(t), request)
	require.EqualValues(t, 1, requests.Load())
	laneCResult(t, out, err, picture, tokens)
}

func TestDocumentedGoogleImageSizeUsesTheSpecifiedTranslationAndOmissions(t *testing.T) {
	picture := laneCPNG(t, 1, 1, color.Black)
	for _, row := range []struct{ model, quality, wantSize string }{
		{"gemini-nano-banana-3", "low", "1K"}, {"gemini-nano-banana-3", "medium", "1K"},
		{"gemini-3.1-flash-lite-image", "high", ""}, {"gemini-2.5-flash-image", "high", ""},
	} {
		t.Run(row.model+"/"+row.quality, func(t *testing.T) {
			tc := documentedKeyConnections[1]
			tc.model = row.model
			request := tc.request()
			request.Quality = row.quality
			exerciseDocumentedKeyWire(t, tc, request, tc.createURL, false, row.wantSize, picture)
		})
	}
}
