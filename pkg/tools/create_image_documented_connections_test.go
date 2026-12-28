package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
)

const documentedImageMiB int64 = 1 << 20

// Starting pictures use the smaller of the application and connection caps.
// A positive control sends the exact cap; another fixture one byte bigger
// must be refused before constructing the caller, with the old sentence form.
func TestDocumentedCreateImageStartingByteLimitsUseTheSmallerCap(t *testing.T) {
	const mb = documentedImageMiB
	for _, row := range []struct {
		name, provider, model string
		appEach               int64
		atLimit               []int64
		overReason            string
	}{
		{"OpenAI each", "openai", "gpt-image-2.6-flare", 20 * mb, []int64{14 * mb}, "I can't use the starting picture: it is larger than 14 MB."},
		{"OpenAI lower configured each", "openai", "gpt-image-2.6-flare", 10 * mb, []int64{10 * mb}, "I can't use the starting picture: it is larger than 10 MB."},
		{"OpenAI app together", "openai", "gpt-image-2.6-flare", 20 * mb, []int64{14 * mb, 14 * mb, 12 * mb}, "I can't use the starting pictures: together they are larger than 40 MB."},
		{"Google each", "google", "gemini-nano-banana-3", 20 * mb, []int64{14 * mb}, "I can't use the starting picture: it is larger than 14 MB."},
		{"Google lower configured each", "google", "gemini-nano-banana-3", 10 * mb, []int64{10 * mb}, "I can't use the starting picture: it is larger than 10 MB."},
		{"Google together", "google", "gemini-nano-banana-3", 20 * mb, []int64{8 * mb, 6 * mb}, "I can't use the starting pictures: together they are larger than 14 MB."},
		{"MiniMax app each", "minimax", "MiniMax-H3-Image", 20 * mb, []int64{20 * mb}, "I can't use the starting picture: it is larger than 20 MB."},
		{"MiniMax app together", "minimax", "MiniMax-H3-Image", 20 * mb, []int64{15 * mb, 14 * mb, 11 * mb}, "I can't use the starting pictures: together they are larger than 40 MB."},
		{"MiniMax plan app together", "minimax-coding-plan", "MiniMax-H3-Image", 20 * mb, []int64{15 * mb, 14 * mb, 11 * mb}, "I can't use the starting pictures: together they are larger than 40 MB."},
	} {
		t.Run(row.name, func(t *testing.T) {
			for _, boundary := range []struct {
				name  string
				delta int64
			}{{"one byte under", -1}, {"exact", 0}, {"one byte over", 1}} {
				t.Run(boundary.name, func(t *testing.T) {
					a := a1NewRig(t)
					a.choice = &config.ImageCreationModel{Provider: row.provider, Model: row.model}
					a.canChange = new(true)
					a.deps.MaxPictureBytes = row.appEach
					sizes := append([]int64(nil), row.atLimit...)
					sizes[len(sizes)-1] += boundary.delta
					args := a.args()
					args["images"] = documentedSizeInputs(t, a, sizes)
					result := a.run(args)
					if boundary.delta > 0 {
						documentedCreateImageFailure(t, result, images.KindOther, row.overReason, a1Before)
						a.noSend(0, 0)
						a.noSavedFile()
						return
					}
					a.success(result, "images/red-boat.png", "", "Saved as images/red-boat.png.")
					require.Equal(t, 1, a.built)
					require.Equal(t, 1, a.creates)
					require.Len(t, a.requests, 1)
					require.Equal(t, row.model, a.requests[0].Model)
					require.Len(t, a.requests[0].Images, len(sizes))
					for i, input := range a.requests[0].Images {
						require.Equal(t, sizes[i], int64(len(input.Data)), "accepted starting picture %d keeps the exact byte length", i+1)
						require.Equal(t, "image/png", input.MIMEType)
					}
				})
			}
		})
	}
}

func documentedSizeInputs(t *testing.T, a *a1Rig, sizes []int64) []any {
	t.Helper()
	png := a1PNG(t, 1, 1)
	paths := make([]any, 0, len(sizes))
	for i, size := range sizes {
		name := fmt.Sprintf("starting-%d.png", i+1)
		path := filepath.Join(a.workDir(), name)
		a1Write(t, path, png)
		// Write the valid small image, then extend the local fixture with zeroes.
		require.NoError(t, os.Truncate(path, size))
		paths = append(paths, name)
	}
	return paths
}

// A later open failure takes precedence over an earlier size check.
func TestDocumentedCreateImageOpensAllStartingPicturesBeforeSizing(t *testing.T) {
	a := a1NewRig(t)
	a.choice = &config.ImageCreationModel{Provider: "google", Model: "gemini-nano-banana-3"}
	args := a.args()
	args["images"] = append(documentedSizeInputs(t, a, []int64{14*documentedImageMiB + 1}), "fixture-missing.png")
	result := a.run(args)
	documentedCreateImageFailure(t, result, images.KindOther, "I can't use starting picture 2: the file can't be opened.", a1Before)
	a.noSend(0, 0)
	a.noSavedFile()
}

func documentedCreateImageFailure(t *testing.T, result *ToolResult, kind images.FailureKind, reason, instruction string) {
	t.Helper()
	var failure *ImageFailure
	require.True(t, result.IsError)
	require.ErrorAs(t, result.Err, &failure)
	require.Equal(t, &ImageFailure{Kind: kind, Reason: reason, Message: instruction}, failure)
	require.Equal(t, reason, failure.Error())
	require.Nil(t, result.CreatedPicture)
	require.Empty(t, result.Media)
	var payload generated.ImageFailed
	require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &payload))
	require.Equal(t, generated.ImageFailed{Error: "image_failed", Tool: "create_image", Kind: string(kind), Reason: reason, Message: instruction}, payload)
}

// The caller's typed no-picture outcome reaches the person and agent unchanged;
// a half PNG that passed initial validation must fail at the full decode too.
// Neither produces a saved file, attachment or usage record.
func TestDocumentedCreateImageWarnsWithoutSavingOrCountingUnusablePictures(t *testing.T) {
	for _, row := range []struct{ provider, model, name string }{
		{"openai", "gpt-image-2.6-flare", "OpenAI"},
		{"google", "gemini-nano-banana-3", "Google"},
		{"minimax", "MiniMax-H3-Image", "MiniMax"},
		{"minimax-coding-plan", "MiniMax-H3-Image", "MiniMax"},
	} {
		t.Run(row.provider, func(t *testing.T) {
			reason := row.name + " did not send a usable picture. It may have been charged, so I didn't try again."
			t.Run("unexpected answer", func(t *testing.T) {
				a := a1NewRig(t)
				a.choice = &config.ImageCreationModel{Provider: row.provider, Model: row.model}
				a.reply = func(context.Context) (images.Result, error) {
					return images.Result{}, images.NewError(images.CaseNoUsablePicture, http.StatusOK, "private upstream fixture detail")
				}
				documentedRefuseAfterOneRequest(t, a, images.KindOther, reason)
			})
			t.Run("incomplete pixels", func(t *testing.T) {
				a := a1NewRig(t)
				a.choice = &config.ImageCreationModel{Provider: row.provider, Model: row.model}
				a.output = a.output[:len(a.output)/2]
				documentedRefuseAfterOneRequest(t, a, images.KindOther, reason)
			})
		})
	}
}

func TestDocumentedCreateImageUsesShortMiniMaxNameForContentRefusals(t *testing.T) {
	for _, provider := range []string{"minimax", "minimax-coding-plan"} {
		t.Run(provider, func(t *testing.T) {
			a := a1NewRig(t)
			a.choice = &config.ImageCreationModel{Provider: provider, Model: "MiniMax-H3-Image"}
			a.reply = func(context.Context) (images.Result, error) {
				return images.Result{}, images.NewError(images.CaseContentRules, http.StatusUnprocessableEntity, "private upstream fixture detail")
			}
			documentedRefuseAfterOneRequest(t, a, images.KindRefused,
				"MiniMax declined this picture because of its content rules. Describe it differently and ask again.")
		})
	}
}

func documentedRefuseAfterOneRequest(t *testing.T, a *a1Rig, kind images.FailureKind, reason string) {
	t.Helper()
	documentedCreateImageFailure(t, a.run(a.args()), kind, reason, a1After)
	require.Equal(t, 1, a.built)
	require.Equal(t, 1, a.creates)
	require.Len(t, a.requests, 1)
	require.Equal(t, a.choice.Model, a.requests[0].Model)
	require.Empty(t, a.records)
	a.noSavedFile()
}
