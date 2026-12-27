package images

import (
	"encoding/json"
	"image/color"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type laneCModelRecord struct {
	ID           string                `json:"id"`
	Name         string                `json:"name"`
	Architecture json.RawMessage       `json:"architecture"`
	Params       map[string]laneCParam `json:"supported_parameters"`
}

type laneCParam struct {
	Type   string   `json:"type"`
	Values []any    `json:"values,omitempty"`
	Min    *float64 `json:"min,omitempty"`
	Max    *float64 `json:"max,omitempty"`
}

func laneCRecordedModels(t *testing.T) []laneCModelRecord {
	t.Helper()
	var record struct {
		Data []laneCModelRecord `json:"data"`
	}
	if err := json.Unmarshal([]byte(laneCOpenRouterRecording), &record); err != nil || len(record.Data) != 70 {
		t.Fatalf("recorded model fixture = %d rows, %v; want 70 rows", len(record.Data), err)
	}
	return record.Data
}

func laneCSmallModelList(t *testing.T) map[string]any {
	t.Helper()
	want := map[string]bool{
		"openai/gpt-image-2.6-flare": true, "google/gemini-nano-banana-3": true, "recraft/recraft-v2": true,
		"recraft/remove-background": true, "tencent/hy-world-2.1-panorama": true,
	}
	rows := make([]json.RawMessage, 0, len(want))
	var exact struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(laneCOpenRouterRecording), &exact); err != nil {
		t.Fatal(err)
	}
	for _, row := range exact.Data {
		var id struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(row, &id); err != nil {
			t.Fatal(err)
		}
		if want[id.ID] {
			rows = append(rows, row)
		}
	}
	if len(rows) != len(want) {
		t.Fatalf("small recording has %d rows, want %d", len(rows), len(want))
	}
	return map[string]any{"data": rows}
}

func laneCModelRequest(t *testing.T, r *http.Request) {
	t.Helper()
	if r.Method != http.MethodGet || r.URL.RequestURI() != "/api/v1/images/models" || len(r.Header.Values("Authorization")) != 0 {
		t.Errorf("model list request = %s %s, auth %v; want GET /api/v1/images/models without a key", r.Method, r.URL.RequestURI(), len(r.Header.Values("Authorization")) != 0)
	}
}

// 18:09Z ruling: the exact two filtered ids come from the recording. A
// subsequent changed response must be read afresh, not served from storage.
func TestLaneC2310OpenRouterModelListFiltersRecordedCapabilities(t *testing.T) {
	body := laneCJSON(t, laneCSmallModelList(t))
	changed := []byte(`{"data":[{"id":"fixture/unknown-image-input","name":"Unknown image input","supported_parameters":{"aspect_ratio":{"type":"enum","values":["1:1"]}}},{"id":"fixture/zero-reference-maximum","name":"Zero reference maximum","architecture":{"input_modalities":["text","image"]},"supported_parameters":{"aspect_ratio":{"type":"enum","values":["1:1"]},"input_references":{"type":"range","min":0,"max":0}}}]}`)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		laneCModelRequest(t, r)
		if calls.Add(1) == 1 {
			laneCWrite(t, w, body)
		} else {
			laneCWrite(t, w, changed)
		}
	}))
	t.Cleanup(srv.Close)
	yes, no := true, false
	first, err := openRouterModels(laneCWithGuard(t), "", srv.URL, laneCGuard)
	laneCModelResults(t, first, err, []Model{
		{ID: "google/gemini-nano-banana-3", Name: "Google: Nano Banana 3", CanChange: &yes},
		{ID: "openai/gpt-image-2.6-flare", Name: "OpenAI: GPT Image 2.6 Flare", CanChange: &yes},
		{ID: "recraft/recraft-v2", Name: "Recraft: Recraft V2", CanChange: &no},
	})
	second, err := openRouterModels(laneCWithGuard(t), "", srv.URL, laneCGuard)
	laneCModelResults(t, second, err, []Model{
		{ID: "fixture/unknown-image-input", Name: "Unknown image input"},
		{ID: "fixture/zero-reference-maximum", Name: "Zero reference maximum"},
	})
	if got := calls.Load(); got != 2 {
		t.Errorf("list requests = %d, want 2 for two reads", got)
	}
}

func laneCModelResults(t *testing.T, got []Model, err error, want []Model) {
	t.Helper()
	if err != nil {
		t.Fatalf("read model list: %v", err)
	}
	order := func(a, b Model) int { return strings.Compare(a.ID, b.ID) }
	slices.SortFunc(got, order)
	slices.SortFunc(want, order)
	if len(got) != len(want) {
		t.Fatalf("selected model count = %d, want %d (got %v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i].ID != want[i].ID || got[i].Name != want[i].Name || !reflect.DeepEqual(got[i].CanChange, want[i].CanChange) {
			t.Errorf("model[%d] = %q/%q/%v; want %q/%q/%v", i, got[i].ID, got[i].Name, laneCChange(got[i].CanChange), want[i].ID, want[i].Name, laneCChange(want[i].CanChange))
		}
	}
}

func laneCChange(p *bool) any {
	if p == nil {
		return nil
	}
	return *p
}

// 18:09Z ruling: failures must be errors (not an apparently loaded empty
// result); use a real target to observe and reject a redirect follow.
func TestLaneC2310OpenRouterModelListRejectsBadReplies(t *testing.T) {
	good := laneCJSON(t, laneCSmallModelList(t))
	for _, fault := range []string{"renamed data", "renamed capability", "empty after filter", "oversized", "late", "cut off", "401", "503", "redirect"} {
		t.Run(fault, func(t *testing.T) {
			target, redirected := laneCTarget(t)
			var origins atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				origins.Add(1)
				laneCModelRequest(t, r)
				laneCBadListReply(t, w, r, fault, good, target.URL)
			}))
			t.Cleanup(srv.Close)
			limit := laneCGuard
			if fault == "late" {
				limit = time.Second
			}
			got, err := openRouterModels(laneCWithGuard(t), "", srv.URL, limit)
			if err == nil || len(got) != 0 {
				t.Errorf("%s list = %d models, %v; want error and no list", fault, len(got), err)
			}
			if a, b := origins.Load(), redirected.Load(); a != 1 || b != 0 {
				t.Errorf("%s origin/redirect target count = %d/%d, want 1/0", fault, a, b)
			}
		})
	}
}

func laneCBadListReply(t *testing.T, w http.ResponseWriter, r *http.Request, fault string, good []byte, target string) {
	t.Helper()
	switch fault {
	case "renamed data":
		laneCWrite(t, w, []byte(strings.Replace(string(good), `"data"`, `"models"`, 1)))
	case "renamed capability":
		laneCWrite(t, w, []byte(strings.ReplaceAll(string(good), `"supported_parameters"`, `"parameters"`)))
	case "empty after filter":
		laneCWrite(t, w, []byte(`{"data":[{"id":"recraft/remove-background","name":"Recraft: Remove Background","supported_parameters":{"input_references":{"type":"range","min":1,"max":1}}}]}`))
	case "oversized":
		// Prepend valid JSON whitespace, so a parser with no bound sees the
		// exact same model list. The ruling does not set the numeric bound.
		payload := append([]byte(strings.Repeat(" ", 32*laneCMiB)), good...)
		// A caller that detects the limit may close while the fixture writes.
		_, _ = w.Write(payload)
	case "late":
		laneCHoldResponse(t, r)
	case "cut off":
		laneCDrop(t, w, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"data\":[")
	case "401":
		w.WriteHeader(http.StatusUnauthorized)
		laneCWrite(t, w, good)
	case "503":
		w.WriteHeader(http.StatusServiceUnavailable)
		laneCWrite(t, w, good)
	case "redirect":
		w.Header().Set("Location", target+"/not-openrouter")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}
}

// T-13, 18:12Z and 18:17Z rulings. Assert every outgoing field and value
// against the model's recording; send n=1 exactly where n is supported.
func TestLaneC2310OpenRouterSendsOnlyEachRecordedModelsSupportedValues(t *testing.T) {
	models := laneCRecordedModels(t)
	picture := laneCPNG(t, 1, 1, color.Black)
	tested := 0
	for _, m := range models {
		if _, ok := m.Params["aspect_ratio"]; !ok {
			continue
		}
		tested++
		t.Run(m.ID, func(t *testing.T) {
			p := laneCProbes[0]
			p.model = m.ID
			for _, shape := range []string{"square", "landscape", "portrait"} {
				for _, quality := range []string{"low", "medium", "high"} {
					t.Run(shape+"/"+quality, func(t *testing.T) {
						body := laneCCaptureWire(t, p, picture, shape, quality)
						laneCField(t, body, "model", m.ID)
						laneCField(t, body, "prompt", laneCPrompt)
						if _, supported := m.Params["n"]; supported {
							laneCField(t, body, "n", float64(1))
						} else {
							laneCAbsent(t, body, "n")
						}
						laneCTranslation(t, body, "aspect_ratio", ":", shape, map[string]string{})
						for key, value := range body {
							if key == "model" || key == "prompt" {
								continue
							}
							if parameter, ok := m.Params[key]; !ok || !laneCValueSupported(parameter, value) {
								t.Errorf("%s sends %s=%v, not in this model's supported_parameters (%+v)", m.ID, key, value, parameter)
							}
						}
					})
				}
			}
		})
	}
	if tested != 68 {
		t.Errorf("eligible recorded model count = %d, want 68 of 70", tested)
	}
}

func laneCValueSupported(p laneCParam, v any) bool {
	switch p.Type {
	case "enum":
		return slices.ContainsFunc(p.Values, func(value any) bool { return reflect.DeepEqual(value, v) })
	case "range":
		n, ok := v.(float64)
		return ok && n == math.Trunc(n) && (p.Min == nil || n >= *p.Min) && (p.Max == nil || n <= *p.Max)
	case "boolean":
		_, ok := v.(bool)
		return ok
	}
	return false
}
