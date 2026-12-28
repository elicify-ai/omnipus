package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/media/mediatest"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelChoice2162Row43a_ArchivedInstructionFollowsAssistantAndKeepsImage(t *testing.T) {
	checkArchivedInputRequest2162(t, "assistant", "[scope2162:previous-assistant-answer]")
}

func TestModelChoice2162Row43b_ArchivedInstructionFollowsDifferentUserAndKeepsImage(t *testing.T) {
	checkArchivedInputRequest2162(t, "user", "[scope2162:a-different-person-message]")
}

const archivedInput2162 = "[scope2162:inspect-this-attached-image]"

func checkArchivedInputRequest2162(t *testing.T, otherRole, otherText string) {
	t.Helper()
	peer := newPdf1968Peer(t, pdf1968Step{content: choiceAnswer})
	f := newChoiceExtFixture(t, &choiceExtPeer{})
	f.stopLoop()
	for _, row := range f.cfg.Providers {
		row.APIBase = peer.server.URL + "/v1"
	}
	f.open(t)
	f.al.SetCapabilityCatalog(pdf1968Catalog(t, []pdf1968ProviderRow{pdf1968VisionRow(choiceP1, choiceDefault)}))
	mediaStore := mediatest.NewFileMediaStore(t)
	f.al.SetMediaStore(mediaStore)

	ctx, cancel := context.WithTimeout(t.Context(), choiceWait)
	defer cancel()
	parent := newTestSteeringSessionOwnedBy(t, f.al, testHarnessWorkspaceMembershipID, choiceAgent)
	helper, err := NewSteerLauncher(f.al).Launch(ctx, steer.LaunchRequest{
		SteeringSessionID: parent, TargetAgentID: choiceExtHelper,
		Task: "Prepare the image inspection", Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: "scope2162-row43"},
	})
	require.NoError(t, err, "create a real helper without dispatching it yet")
	sid := helper.SessionID
	if otherRole == "user" {
		require.NoError(t, f.store.AddMessage(sid, "assistant", "Prepared for inspection"))
	}
	require.NoError(t, f.store.AddMessage(sid, otherRole, otherText))

	const width, height = 8, 8
	pic := mustEncodeTestPNG(t, width, height) // solid blue fixture
	ref := pdf1968StorePNG(t, mediaStore, "row43-inspection.png", pic)
	require.NoError(t, f.store.AppendTranscriptStrict(sid, session.TranscriptEntry{
		ID: "scope2162-row43-archive-only", Role: "user", AgentID: choiceExtHelper,
		Content: archivedInput2162, ViewMembership: session.ViewMembershipChat, Timestamp: time.Now().UTC(),
		Attachments: []session.Attachment{{Type: "image", Path: ref, Size: int64(len(pic)), MIMEType: "image/png"}},
	}))
	history := f.store.GetHistory(sid)
	require.NotEmpty(t, history, "fixture must have a nonempty model window")
	require.Equal(t, otherRole, history[len(history)-1].Role, "fixture window's newest role")
	require.Equal(t, otherText, history[len(history)-1].Content, "fixture window must end with the other line")

	rec, err := f.al.GetSessionLifecycleStore().Load(sid)
	require.NoError(t, err)
	ts, err := f.al.reconstructSteeredTurn(rec, nil)
	require.NoError(t, err)
	// Revival writes its new instruction into the model window. Reconstruction
	// can read an archive-only instruction, but does not restore its media.
	// Supply only that ref at native turn entry, before real request assembly.
	ts.media = []string{ref}
	result, err := f.al.runSteeredTurnBody(ctx, rec, ts)
	require.NoError(t, err, "reconstructed native helper turn must reach the provider")
	require.Equal(t, choiceAnswer, result.finalContent)
	require.Equal(t, []string{"/v1/chat/completions"}, peer.Paths(), "one real outbound model request")
	request := peer.Bodies()
	require.Len(t, request, 1)
	assertArchivedInputWire2162(t, request[0], otherRole, otherText, image.Rect(0, 0, width, height))
}

func assertArchivedInputWire2162(t *testing.T, raw, otherRole, otherText string, wantBounds image.Rectangle) {
	t.Helper()
	var req struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	} // not-wire-format: external provider request
	require.NoError(t, json.Unmarshal([]byte(raw), &req))
	var inputCopies, otherCopies, requestImages int
	lastPersonAt, inputAt, otherAt, imageAt := -1, -1, -1, -1
	var imageURL string
	for i, m := range req.Messages {
		text, images := archivedInputContent2162(t, m.Content)
		inputCopies += strings.Count(text, archivedInput2162)
		otherCopies += strings.Count(text, otherText)
		if m.Role == "user" && text == archivedInput2162 {
			inputAt = i
		}
		if m.Role == otherRole && text == otherText {
			otherAt = i
		}
		// The runtime clock note can use the user role, but is not a person's input.
		clockTail := i == len(req.Messages)-1 && len(images) == 0 && strings.Contains(text, "## Current Time\n")
		if m.Role == "user" && !clockTail {
			lastPersonAt = i
		}
		requestImages += len(images)
		if len(images) > 0 {
			imageAt, imageURL = i, images[0]
		}
	}
	assert.Equal(t, 1, inputCopies, "the re-read instruction must occur exactly once in the HTTP request")
	assert.GreaterOrEqual(t, inputAt, 0, "the re-read instruction must be a complete user message, not substituted with the window tail")
	assert.Equal(t, lastPersonAt, inputAt, "the re-read instruction must be the last person input")
	assert.Equal(t, 1, otherCopies, "the earlier line must still occur exactly once in the HTTP request")
	assert.GreaterOrEqual(t, otherAt, 0, "the earlier line must keep its exact text and role in its own message")
	assert.Less(t, otherAt, inputAt, "the earlier line must still precede the current input")
	assert.Equal(t, inputAt, imageAt, "the image must belong to this turn's own user input")
	require.Equal(t, 1, requestImages, "the model must receive one image part, not just an attachment label")
	encoded, ok := strings.CutPrefix(imageURL, "data:image/png;base64,")
	require.True(t, ok, "the outgoing image part must embed PNG bytes")
	data, err := base64.StdEncoding.DecodeString(encoded)
	require.NoError(t, err)
	got, err := png.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	require.Equal(t, wantBounds, got.Bounds())
	for y := wantBounds.Min.Y; y < wantBounds.Max.Y; y++ {
		for x := wantBounds.Min.X; x < wantBounds.Max.X; x++ {
			require.Equal(t, color.NRGBA{B: 255, A: 255}, color.NRGBAModel.Convert(got.At(x, y)), "the sent pixels must be the actual fixture image")
		}
	}
	t.Logf("HTTP request: current input=%d; prior %s line=%d; image parts=%d; last person index=%d", inputCopies, otherRole, otherCopies, requestImages, lastPersonAt)
}

func archivedInputContent2162(t *testing.T, raw json.RawMessage) (string, []string) {
	t.Helper()
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", nil
	}
	if raw[0] == '"' {
		var text string
		require.NoError(t, json.Unmarshal(raw, &text))
		return text, nil
	}
	var parts []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		ImageURL struct {
			URL string `json:"url"`
		} `json:"image_url"`
	} // not-wire-format: external provider request
	require.NoError(t, json.Unmarshal(raw, &parts))
	var text strings.Builder
	var images []string
	for _, part := range parts {
		switch part.Type {
		case "text":
			text.WriteString(part.Text)
		case "image_url":
			images = append(images, part.ImageURL.URL)
		default:
			t.Fatalf("unexpected part type %q in provider request", part.Type)
		}
	}
	return text.String(), images
}
