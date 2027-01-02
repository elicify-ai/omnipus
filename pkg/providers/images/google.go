package images

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
)

// Google's own call, the Interactions API:
// https://aistudio.google.com/docs/image-generation.md and
// https://aistudio.google.com/api-reference/interactions-api.md. One address
// creates and changes.

// googleHeaders puts the key into a header, never into the address. The second
// header fixes the form of the answer.
func googleHeaders(h http.Header, key string) {
	h.Set("X-Goog-Api-Key", key)
	h.Set("Api-Revision", "2026-05-20")
}

// googleSize translates the common quality to a picture size. Nothing is sent
// for the two models that have one size only.
func googleSize(model, quality string) (field, value string) {
	switch model {
	case "gemini-3.1-flash-lite-image", "gemini-2.5-flash-image":
		return "", ""
	}
	if quality == "high" {
		return "image_size", "2K"
	}
	return "image_size", "1K"
}

func googleBody(w *row, r Request) map[string]any {
	format := map[string]any{"type": "image", w.shapeField: w.shapes[r.Shape]}
	if field, value := w.quality(r.Model, r.Quality); field != "" {
		format[field] = value
	}
	input := make([]any, 0, len(r.Images)+1)
	input = append(input, map[string]any{"type": "text", "text": r.Prompt})
	for _, in := range r.Images {
		input = append(input, map[string]any{
			"type":      "image",
			"mime_type": in.MIMEType,
			"data":      base64.StdEncoding.EncodeToString(in.Data),
		})
	}
	return map[string]any{
		"model":           r.Model,
		"input":           input,
		"response_format": format,
		"store":           false, // otherwise Google keeps the description and the pictures
	}
}

// googleStates are the documented values of "status". Only they may be named in
// the log.
var googleStates = []string{
	"in_progress", "requires_action", "completed", "failed", "cancelled", "incomplete", "requires_continuation",
}

// readGoogle takes the last image block of the model's output, as Google's own
// libraries do. Pictures of its thinking stand in other steps and don't count.
func readGoogle(answer []byte) (pictureAnswer, error) {
	var a struct {
		Status string `json:"status"`
		Steps  []struct {
			Type    string          `json:"type"`
			Content json.RawMessage `json:"content"`
		} `json:"steps"`
		Errors []json.RawMessage `json:"errors"`
		Usage  json.RawMessage   `json:"usage"`
	}
	if err := decodeAnswer(answer, &a); err != nil {
		return pictureAnswer{}, err
	}
	out := pictureAnswer{usage: a.Usage}
	if len(a.Errors) > 0 {
		out.reason = slices.Concat([]byte(`{"error":`), a.Errors[0], []byte(`}`))
	}
	switch {
	case a.Status == "completed":
	case a.Status == "":
		out.form = "status missing"
		return out, nil
	case slices.Contains(googleStates, a.Status):
		out.form = "status is " + a.Status
		return out, nil
	default:
		out.form = "status is not a documented one"
		return out, nil
	}

	type block struct {
		Type string `json:"type"`
		Data string `json:"data"`
		URI  string `json:"uri"`
	}
	var picture *block
	output, text := false, false
	for _, step := range a.Steps {
		if step.Type != "model_output" {
			continue
		}
		output = true
		var blocks []block
		if len(step.Content) > 0 {
			if err := json.Unmarshal(step.Content, &blocks); err != nil {
				return pictureAnswer{}, err
			}
		}
		for i := range blocks {
			switch blocks[i].Type {
			case "image":
				picture = &blocks[i]
			case "text":
				text = true
			}
		}
	}
	switch {
	case len(a.Steps) == 0:
		out.form = "steps missing or empty"
	case !output:
		out.form = "steps without model_output"
	case picture == nil && text:
		out.form = "model_output has text but no image"
	case picture == nil:
		out.form = "model_output has no image"
	case picture.Data == "" && picture.URI != "":
		out.form = "image has an address (uri) instead of data"
	case picture.Data == "":
		out.form = "image without data"
	default:
		out.data = picture.Data
	}
	return out, nil
}

// googleFailure follows https://aistudio.google.com/docs/api-errors.md.
func googleFailure(status int, e errorAnswer) FailureCase {
	switch e.code {
	case "safety", "prohibited_content", "spii", "blocklist", "recitation", "content_blocked",
		"image_safety", "image_prohibited_content", "image_recitation":
		return CaseContentRules
	case "quota_exceeded": // the quota of the day: waiting a moment doesn't help
		return CaseProviderError
	}
	switch status {
	case http.StatusUnauthorized:
		return CaseKeyRejected
	case http.StatusPaymentRequired:
		return CaseOutOfCredit
	case http.StatusTooManyRequests:
		return CaseTooManyRequests
	default: // also 403, which has many causes: the key's rights, verification or billing
		return CaseProviderError
	}
}
