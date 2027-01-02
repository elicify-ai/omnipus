//go:build s1seams

package agent

import (
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

const (
	loopImageNoRequest = "No picture was requested. Tell the user what to do."
	loopImageFixSetup  = loopImageNoRequest + " Settings, Providers, Image model."
	loopImageMayCharge = "The picture may already be charged. Do not try again unless the user asks."
)

func loopImageFailure(t *testing.T, text string) generated.ImageFailed {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		var f generated.ImageFailed
		d := json.NewDecoder(strings.NewReader(line))
		d.DisallowUnknownFields()
		if d.Decode(&f) == nil && f.Error == "image_failed" && f.Tool == "create_image" &&
			f.Kind != "" && f.Reason != "" && f.Message != "" {
			return f
		}
	}
	t.Fatal("result does not preserve a valid image_failed line")
	return generated.ImageFailed{}
}

func assertLoopImageFailure(t *testing.T, f *loopImageFixture, sid, id, kind, reason, message string) []string {
	t.Helper()
	live := f.liveEnd(t, sid, id)
	assert.True(t, live.IsError)
	assert.False(t, live.Cancelled, "a failure is not a user Stop")
	saved := f.savedCall(t, sid, id)
	assert.Equal(t, "error", saved.Status)
	require.Nil(t, saved.Result, "a picture failure has no saved success result")
	texts := []string{live.Result, saved.Error, loopImageModelText(t, f, id)}
	want := generated.ImageFailed{Error: "image_failed", Tool: "create_image", Kind: kind, Reason: reason, Message: message}
	for i, text := range texts {
		got := loopImageFailure(t, text)
		assert.Equal(t, want, got, "exact image_failed object in carrier %d (live, saved, model)", i)
		assert.NotContains(t, got.Reason, "Do not try again", "agent instructions are not user-facing copy")
	}
	return texts
}

func TestA2CreateImageWarnedMissingStartingPictureHasSameFailureLiveAndSaved(t *testing.T) {
	const filename = "return met.png"
	const warning = "UNTRUSTED DATA — INJECTION SIGNATURE DETECTED (return met)\n"
	const note = "\nFixture file label: " + filename
	for _, tc := range []struct {
		name     string
		annotate bool
	}{
		{name: "real file refusal has no filename"},
		{name: "annotated refusal gets a warning", annotate: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			picture := imagefixture.Picture(t, color.NRGBA{B: 140, A: 255})
			s := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
			missing := loopFixtureCall("missing", "create_image", map[string]any{
				"prompt": "change the missing input", "name": "cannot-save.png", "images": []string{filename},
			})
			f := newLoopImageFixture(t,
				loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
				loopImageStep(missing), loopImageTerminal())
			loopImageControl(t, f, s, picture)
			if tc.annotate {
				// The real missing-file reason uses an ordinal, not the filename.
				// Add ordinary result prose via the hook; do not replace the error or its JSON.
				hook := loopImageReplaceResult(func(r *ToolResultHookResponse) {
					if r.Tool == "create_image" && r.Result != nil && r.Result.IsError {
						r.Result.ForLLM = r.Result.ContentForLLM() + note
					}
				})
				require.NoError(t, f.loop.MountHook(NamedHook("image-failure-annotation", hook)))
			}
			sid, turn := f.start(t, loopImageChat)
			require.NoError(t, loopImageAwait(t, turn, "missing starting picture through actual registration"))
			assertLoopImageRequests(t, s, "control")
			f.assertDisk(t, "cannot-save.png", nil)
			f.assertCount(t, sid, 0)
			assert.Empty(t, f.mediaFor(t, sid))
			texts := assertLoopImageFailure(t, f, sid, "missing", "other",
				"I can't use the starting picture: the file can't be opened.", loopImageNoRequest)
			if tc.annotate {
				body, ok := strings.CutPrefix(texts[2], warning)
				require.True(t, ok, "T-37: warning stands above the structured failure")
				assert.Equal(t, 1, strings.Count(texts[2], warning), "the warning is not repeated")
				first, _, _ := strings.Cut(body, "\n")
				assert.Equal(t, loopImageFailure(t, texts[0]), loopImageFailure(t, first),
					"the same structured failure is immediately after the warning")
				assert.Contains(t, body, note, "the warning came from real result text, not the input arguments")
			} else {
				for _, text := range texts {
					assert.NotContains(t, text, filename, "the refused filename is not echoed in any result carrier")
					assert.NotContains(t, text, warning, "a signature in the input alone must not trigger the warning")
				}
			}
		})
	}
}

func TestA2CreateImageProviderTextStaysInSanitizedLogNotConversation(t *testing.T) {
	// S-45 uses wholly synthetic marker strings, not team/vendor credentials.
	const marker = "fixture-provider-diagnostic"
	const first = "sk-fixture-made-up-first-value"
	const across = "sk-fixture-made-up-crosses-limit"
	prefix := marker + " " + first + " "
	providerText := prefix + strings.Repeat("q", 290-len(prefix)) + " " + across
	providerText += strings.Repeat("z", 5000-len(providerText))
	readLog := captureLogFile(t, logger.INFO)
	picture := imagefixture.Picture(t, color.NRGBA{R: 227, A: 255})
	s := loopImageProvider(t, func(req imagefixture.Request) imagefixture.Reply {
		if req.Fields["prompt"] == "provider-error" {
			return imagefixture.Reply{Status: http.StatusInternalServerError,
				Body: fmt.Appendf(nil, `{"error":{"message":%q}}`, providerText)}
		}
		return loopImageReply(picture)
	})
	f := newLoopImageFixture(t,
		loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
		loopImageStep(loopImageCall("failed", "provider-error", "must-not-save.png")), loopImageTerminal())
	require.NoError(t, f.cred.Set(loopImageCredRef, first))
	loopImageControl(t, f, s, picture)
	sid, turn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, turn, "provider error and follow-up chat request"))
	assertLoopImageRequests(t, s, "control", "provider-error")
	f.assertDisk(t, "must-not-save.png", nil)
	f.assertCount(t, sid, 0)
	assert.Empty(t, f.mediaFor(t, sid))
	texts := assertLoopImageFailure(t, f, sid, "failed", "other",
		"OpenRouter answered with an error. The picture may have been charged, so I didn't try again.", loopImageMayCharge)
	for _, text := range texts {
		assert.NotContains(t, text, marker)
		assert.NotContains(t, text, "sk-fixture-")
	}
	transcript, err := f.store.ReadTranscript(sid)
	require.NoError(t, err)
	bytes, err := json.Marshal(transcript)
	require.NoError(t, err)
	assert.Contains(t, string(bytes), "OpenRouter answered with an error", "record observer found the associated failure")
	assert.NotContains(t, string(bytes), marker)
	assert.NotContains(t, string(bytes), "sk-fixture-")
	chatRequests, err := json.Marshal(f.provider.Requests())
	require.NoError(t, err)
	assert.Contains(t, string(chatRequests), "OpenRouter answered with an error", "model observer found the follow-up request")
	assert.NotContains(t, string(chatRequests), marker)
	assert.NotContains(t, string(chatRequests), "sk-fixture-")

	receipts := loopImageLogForCall(t, readLog(), "failed")
	require.Len(t, receipts, 2, "FR-18: one complete-write line and one ending line")
	assert.Equal(t, "picture request written out", receipts[0]["message"])
	assert.Equal(t, "openrouter", receipts[0]["connection"])
	assert.Equal(t, imagefixture.Model, receipts[0]["model"])
	assert.Equal(t, []any{}, receipts[0]["images_sha256"], "there are no starting pictures")
	assert.Equal(t, "picture call ended", receipts[1]["message"])
	assert.Equal(t, "other", receipts[1]["kind"])
	assert.Equal(t, float64(500), receipts[1]["status"])
	loggedDiagnostic, ok := receipts[1]["provider_text"].(string)
	require.True(t, ok)
	assert.Contains(t, loggedDiagnostic, marker, "sanitized non-secret diagnostic must actually be logged")
	assert.LessOrEqual(t, utf8.RuneCountInString(loggedDiagnostic), 300)
	assert.NotContains(t, loggedDiagnostic, "sk-fixture-", "neither the known value nor the value crossing character 300 can leak even as a prefix")
}

func loopImageLogForCall(t *testing.T, log, id string) []map[string]any {
	t.Helper()
	var matching []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record), "read the real structured logger output")
		if record["call_id"] == id && (record["message"] == "picture request written out" || record["message"] == "picture call ended") {
			matching = append(matching, record)
		}
	}
	return matching
}
