package images

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	laneCKey     = "sk-proj-made-up-picture-test-key"
	laneCToken   = "made-up-picture-test-token"
	laneCAccount = "made-up-picture-test-account"
	laneCPrompt  = "Make the boat blue, without moving the lighthouse."
	laneCCallID  = "lane-c-2310-call-id"
	laneCGuard   = 10 * time.Second // Fixture escape hatch, not the product deadline.
)

type laneCProbe struct {
	provider, model, createPath, editPath string
	// The two probes using the Images interface reported input/output;
	// OpenRouter reported prompt/completion instead.
	inputField, outputField  string
	createTokens, editTokens [3]int
}

// #2310, S-43: independently recorded paths, models and token values.
var laneCProbes = []laneCProbe{
	{"openrouter", "openai/gpt-image-2.6-flare", "/api/v1/images", "/api/v1/images", "prompt_tokens", "completion_tokens", [3]int{20, 1449, 1469}, [3]int{1050, 1449, 2499}},
	{"openai-chatgpt", "gpt-image-2", "/backend-api/codex/images/generations", "/backend-api/codex/images/edits", "input_tokens", "output_tokens", [3]int{20, 343, 363}, [3]int{1562, 601, 2163}},
	{"minimax-coding-plan", "MiniMax-H3-Image", "/v1/images/generations", "/v1/images/edits", "input_tokens", "output_tokens", [3]int{2278, 4096, 6374}, [3]int{5158, 4096, 9254}},
}

func laneCConnection(provider string, maxBytes int64) Connection {
	c := Connection{Provider: provider, MaxPictureBytes: maxBytes, Recheck: func() error { return nil }}
	if provider == "openai-chatgpt" {
		c.SignIn = func() (string, string, error) { return laneCToken, laneCAccount, nil }
	} else {
		c.APIKey = laneCKey
	}
	return c
}

func laneCCaller(t *testing.T, c Connection, base string, limit time.Duration) Caller {
	t.Helper()
	caller, err := newCaller(c, base, limit)
	if err != nil {
		t.Fatalf("newCaller for %s: %v", c.Provider, err)
	}
	if caller == nil {
		t.Fatalf("newCaller for %s returned no Caller", c.Provider)
	}
	return caller
}

func laneCRequest(p laneCProbe) Request {
	return Request{Model: p.model, Prompt: laneCPrompt, Shape: "square", Quality: "medium", CallID: laneCCallID}
}

func laneCPNG(t *testing.T, w, h int, ink color.Color) []byte {
	t.Helper()
	var b bytes.Buffer
	img := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{ink})
	if err := png.Encode(&b, img); err != nil {
		t.Fatalf("encode synthetic PNG: %v", err)
	}
	return b.Bytes()
}

func laneCJPEG(t *testing.T, ink color.Color) []byte {
	t.Helper()
	var b bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, ink)
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatalf("encode synthetic JPEG: %v", err)
	}
	return b.Bytes()
}

func laneCDataURL(picture Input) string {
	return "data:" + picture.MIMEType + ";base64," + base64.StdEncoding.EncodeToString(picture.Data)
}

func laneCJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	return data
}

func laneCAnswer(t *testing.T, imageItem map[string]any, usage map[string]any) []byte {
	t.Helper()
	fields := map[string]any{"data": []any{imageItem}}
	if usage != nil {
		fields["usage"] = usage
	}
	return laneCJSON(t, fields)
}

func laneCRecordedAnswer(t *testing.T, p laneCProbe, picture []byte, tokens [3]int) []byte {
	t.Helper()
	item := map[string]any{"b64_json": base64.StdEncoding.EncodeToString(picture)}
	switch p.provider {
	case "openrouter":
		item["media_type"] = "image/png"
		item["image_edit_details"] = "synthetic edit metadata"
	case "openai-chatgpt":
		item["encrypted_edit_state"] = "synthetic edit metadata"
	case "minimax-coding-plan":
		item["size"] = "1024x1024"
		item["revised_prompt"] = "synthetic description"
	}
	return laneCAnswer(t, item, map[string]any{p.inputField: tokens[0], p.outputField: tokens[1], "total_tokens": tokens[2]})
}

func laneCWrite(t *testing.T, w http.ResponseWriter, data []byte) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if n, err := w.Write(data); err != nil || n != len(data) {
		t.Errorf("fixture write = %d bytes, %v; want %d bytes", n, err, len(data))
	}
}

func laneCResult(t *testing.T, got Result, err error, picture []byte, want [3]*int) {
	t.Helper()
	if err != nil {
		t.Fatalf("Create: %v; want picture", err)
	}
	if !bytes.Equal(got.Data, picture) {
		t.Errorf("returned picture differs from fixture: got %d bytes, want %d bytes byte-for-byte", len(got.Data), len(picture))
	}
	for i, token := range []*int{got.Usage.Input, got.Usage.Output, got.Usage.Total} {
		if !reflect.DeepEqual(token, want[i]) {
			t.Errorf("%s tokens = %v, want %v", []string{"input", "output", "total"}[i], laneCTokenValue(token), laneCTokenValue(want[i]))
		}
	}
}

func laneCTokenValue(n *int) any {
	if n == nil {
		return nil
	}
	return *n
}

func laneCReadObject(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
		t.Errorf("decode wire request: %v, want JSON object", err)
	}
	return got
}

func laneCField(t *testing.T, got map[string]any, key string, want any) {
	t.Helper()
	value, present := got[key]
	if !present || !reflect.DeepEqual(value, want) {
		t.Errorf("request field %s = %#v (present %v), want %#v", key, value, present, want)
	}
}

func laneCAbsent(t *testing.T, got map[string]any, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, present := got[key]; present {
			t.Errorf("unsupported or private request field %s is present, want absent", key)
		}
	}
}

// T-12: sent endpoint and wire shape, not just decoded fixture bytes. The two
// edit inputs also catch accidental drop/reordering of the starting pictures.
func TestLaneC2310CreateAndEditUseRecordedProviderWire(t *testing.T) {
	red := laneCPNG(t, 1, 1, color.RGBA{R: 255, A: 255})
	blue := laneCPNG(t, 1, 1, color.RGBA{B: 255, A: 255})
	second := laneCJPEG(t, color.White)
	for _, p := range laneCProbes {
		t.Run(p.provider, func(t *testing.T) {
			for _, edit := range []bool{false, true} {
				name, path, tokens := "create", p.createPath, p.createTokens
				request := laneCRequest(p)
				if edit {
					name, path, tokens = "edit", p.editPath, p.editTokens
					request.Images = []Input{{Data: red, MIMEType: "image/png"}, {Data: second, MIMEType: "image/jpeg"}}
				}
				t.Run(name, func(t *testing.T) {
					laneCRecordedCall(t, p, request, path, tokens, blue)
				})
			}
		})
	}
}

func laneCRecordedCall(t *testing.T, p laneCProbe, request Request, path string, tokens [3]int, picture []byte) {
	t.Helper()
	response := laneCRecordedAnswer(t, p, picture, tokens)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.RequestURI() != path {
			t.Errorf("request = %s %s, want POST %s", r.Method, r.URL.RequestURI(), path)
		}
		if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
			t.Errorf("request Content-Type = %q (%v), want application/json", r.Header.Get("Content-Type"), err)
		}
		laneCWireAuth(t, p, r)
		body := laneCReadObject(t, r)
		laneCField(t, body, "model", p.model)
		laneCField(t, body, "prompt", laneCPrompt)
		laneCAbsent(t, body, "call_id", "CallID")
		laneCWireImages(t, p, body, request.Images)
		if want := laneCRecordedBody(p.provider, request.Images); want != nil && !reflect.DeepEqual(body, want) {
			t.Errorf("full recorded request body = %#v, want %#v", body, want)
		}
		laneCWrite(t, w, response)
	}))
	t.Cleanup(srv.Close)
	c := laneCConnection(p.provider, int64(len(picture)))
	got, err := laneCCaller(t, c, srv.URL, laneCGuard).Create(t.Context(), request)
	if got := calls.Load(); got != 1 {
		t.Errorf("requests on the selected row = %d, want 1", got)
	}
	laneCResult(t, got, err, picture, [3]*int{&tokens[0], &tokens[1], &tokens[2]})
}

// ChatGPT run2 and MiniMax run1 probe bodies, with synthetic prompt and starting
// bytes. Compare the entire object so an otherwise unmentioned field is red.
func laneCRecordedBody(provider string, inputs []Input) map[string]any {
	var want map[string]any
	switch provider {
	case "openai-chatgpt":
		want = map[string]any{"model": "gpt-image-2", "prompt": laneCPrompt, "size": "1024x1024", "quality": "medium"}
	case "minimax-coding-plan":
		want = map[string]any{"model": "MiniMax-H3-Image", "prompt": laneCPrompt, "size": "1024x1024", "response_format": "b64_json", "output_format": "png"}
	default:
		return nil
	}
	if len(inputs) > 0 {
		images := make([]any, 0, len(inputs))
		for _, input := range inputs {
			images = append(images, map[string]any{"image_url": laneCDataURL(input)})
		}
		want["images"] = images
	}
	return want
}

func laneCWireAuth(t *testing.T, p laneCProbe, r *http.Request) {
	t.Helper()
	wantAuth, wantAccount, wantOrigin := []string{"Bearer " + laneCKey}, []string(nil), []string(nil)
	if p.provider == "openai-chatgpt" {
		wantAuth = []string{"Bearer " + laneCToken}
		wantAccount = []string{laneCAccount}
		wantOrigin = []string{"codex_cli_rs"}
	}
	for k, want := range map[string][]string{"Authorization": wantAuth, "Chatgpt-Account-Id": wantAccount, "Originator": wantOrigin} {
		if got := r.Header.Values(k); !reflect.DeepEqual(got, want) {
			t.Errorf("%s header = %q, want %q", k, got, want)
		}
	}
}

func laneCWireImages(t *testing.T, p laneCProbe, body map[string]any, inputs []Input) {
	t.Helper()
	field := "images"
	if p.provider == "openrouter" {
		field = "input_references"
		laneCAbsent(t, body, "images")
	} else {
		laneCAbsent(t, body, "input_references")
	}
	if len(inputs) == 0 {
		laneCAbsent(t, body, field)
	} else {
		want := make([]any, 0, len(inputs))
		for _, input := range inputs {
			url := laneCDataURL(input)
			if p.provider == "openrouter" {
				want = append(want, map[string]any{"type": "image_url", "image_url": map[string]any{"url": url}})
			} else {
				want = append(want, map[string]any{"image_url": url})
			}
		}
		laneCField(t, body, field, want)
	}
	if p.provider == "minimax-coding-plan" {
		laneCField(t, body, "response_format", "b64_json")
	}
}

// T-13: all 27 combinations, the measured square/medium anchors, and
// invariants for the numeric translations not fixed by the recordings.
func TestLaneC2310ShapeAndQualityKeepUnsupportedFieldsOffWire(t *testing.T) {
	picture := laneCPNG(t, 1, 1, color.Black)
	for _, p := range laneCProbes {
		t.Run(p.provider, func(t *testing.T) {
			shapeValue, qualityValue := map[string]string{}, map[string]string{}
			for _, shape := range []string{"square", "landscape", "portrait"} {
				for _, quality := range []string{"low", "medium", "high"} {
					t.Run(shape+"/"+quality, func(t *testing.T) {
						body := laneCCaptureWire(t, p, picture, shape, quality)
						switch p.provider {
						case "openai-chatgpt":
							// The two probes sent size and quality successfully. The
							// 16:04Z ruling makes omission conditional on the separate
							// prompt-augmentation probe, which is not commissioned.
							laneCAbsent(t, body, "aspect_ratio", "resolution")
							if shape == "square" && quality == "medium" {
								laneCField(t, body, "size", "1024x1024")
								laneCField(t, body, "quality", "medium")
							}
							laneCTranslation(t, body, "size", "x", shape, shapeValue)
							laneCTrackQuality(t, body, quality, qualityValue)
						case "minimax-coding-plan":
							laneCAbsent(t, body, "quality", "resolution", "aspect_ratio")
							if shape == "square" && quality == "medium" {
								laneCField(t, body, "size", "1024x1024")
							}
							laneCTranslation(t, body, "size", "x", shape, shapeValue)
						case "openrouter":
							laneCAbsent(t, body, "size", "resolution")
							if shape == "square" && quality == "medium" {
								laneCField(t, body, "aspect_ratio", "1:1")
								laneCField(t, body, "quality", "medium")
							}
							laneCTranslation(t, body, "aspect_ratio", ":", shape, shapeValue)
							laneCTrackQuality(t, body, quality, qualityValue)
						}
					})
				}
			}
			if p.provider != "minimax-coding-plan" && (len(qualityValue) != 3 || qualityValue["low"] == qualityValue["medium"] ||
				qualityValue["high"] == qualityValue["medium"] || qualityValue["low"] == qualityValue["high"]) {
				t.Errorf("%s quality translations = %v, want three distinct values", p.provider, qualityValue)
			}
		})
	}
}

func laneCTrackQuality(t *testing.T, body map[string]any, quality string, acrossShapes map[string]string) {
	t.Helper()
	q, ok := body["quality"].(string)
	switch previous, exists := acrossShapes[quality]; {
	case !ok || q == "":
		t.Errorf("quality field for %s = %#v, want nonempty translation", quality, body["quality"])
	case exists && q != previous:
		t.Errorf("quality %s changed with shape: %q, want %q", quality, q, previous)
	default:
		acrossShapes[quality] = q
	}
}

func laneCCaptureWire(t *testing.T, p laneCProbe, picture []byte, shape, quality string) map[string]any {
	t.Helper()
	requests := make(chan map[string]any, 1)
	answer := laneCRecordedAnswer(t, p, picture, p.createTokens)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.provider == "openrouter" && r.Method == http.MethodGet && r.URL.Path == "/api/v1/images/models" {
			laneCModelRequest(t, r)
			laneCWrite(t, w, []byte(laneCOpenRouterRecording))
			return
		}
		body := laneCReadObject(t, r)
		select {
		case requests <- body:
		default:
			t.Error("received more than one outstanding request")
		}
		laneCWrite(t, w, answer)
	}))
	t.Cleanup(srv.Close)
	request := laneCRequest(p)
	request.Shape, request.Quality = shape, quality
	result, err := laneCCaller(t, laneCConnection(p.provider, int64(len(picture))), srv.URL, laneCGuard).Create(t.Context(), request)
	laneCResult(t, result, err, picture, [3]*int{&p.createTokens[0], &p.createTokens[1], &p.createTokens[2]})
	select {
	case body := <-requests:
		return body
	default:
		t.Fatal("Caller returned a picture without sending the recorded request")
		return nil
	}
}

func laneCTranslation(t *testing.T, body map[string]any, field, separator, shape string, otherQuality map[string]string) {
	t.Helper()
	value, ok := body[field].(string)
	a, b, found := strings.Cut(value, separator)
	w, errW := strconv.ParseFloat(a, 64)
	h, errH := strconv.ParseFloat(b, 64)
	validSize := w >= 1 && h >= 1
	if !ok || !found || errW != nil || errH != nil || !validSize {
		t.Fatalf("%s for %s = %#v, want two positive dimensions separated by %q", field, shape, body[field], separator)
	}
	if (shape == "square" && w != h) || (shape == "landscape" && w <= h) || (shape == "portrait" && w >= h) {
		t.Errorf("%s for %s = %s, want dimensions with the requested orientation", field, shape, value)
	}
	if previous, exists := otherQuality[shape]; exists && value != previous {
		t.Errorf("%s for %s changed with quality: %s, want %s", field, shape, value, previous)
	}
	otherQuality[shape] = value
}

func laneCDrain(t *testing.T, r *http.Request) {
	t.Helper()
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		t.Errorf("fixture could not read full request: %v", err)
	}
}

func laneCWithGuard(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), laneCGuard)
	t.Cleanup(cancel)
	return ctx
}
