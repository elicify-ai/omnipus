package agent

import (
	"encoding/json"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

// This file holds what the loop does with a result that carries a created
// picture (tools.ToolResult.CreatedPicture, #2310 "How CreateImageResult
// travels"). No function here asks for a tool name: every condition is
// "CreatedPicture is set".

// The last line of the text for the agent says whether the user sees the
// picture, so that the agent never claims more than happened (FR-29, FR-30).
// Only the line for a shown picture asks for a short answer: the person
// already sees the picture, so the agent need not describe it.
const (
	pictureShownText      = "The picture is already shown, answer in one short sentence."
	pictureNotShownText   = "The picture is saved, but it was not shown in this chat."
	pictureMayNotShowText = "The picture is saved. This chat app may not show it, so don't tell the user that it arrived."
	pictureMainText       = "To send it, attach it with answer_request."
)

// pictureNotShown keeps a created picture's success when handing it over
// failed: the result stays as the tool made it, only without media, so the
// saved call can't bring the picture back later. It reports false for every
// other result, which the caller then replaces by the failure as before.
func (ex *agentLoopRunTurnToolsExecute) pictureNotShown() bool {
	if ex.toolResult == nil || ex.toolResult.CreatedPicture == nil {
		return false
	}
	ex.toolResult.Media = nil
	return true
}

// createdPictureCallID is the call id that travels with a created picture, so
// that the live picture and the saved call are one thing for the app. It is ""
// for every other result.
func (ex *agentLoopRunTurnToolsExecute) createdPictureCallID() string {
	if ex.toolResult == nil || ex.toolResult.CreatedPicture == nil {
		return ""
	}
	return ex.toolCallID
}

// pictureHandedOver marks a created picture as shown: it was handed over for
// sending without an error. The apps of neverShows stay at no (FR-30).
func (ex *agentLoopRunTurnToolsExecute) pictureHandedOver() {
	if ex.toolResult == nil || ex.toolResult.CreatedPicture == nil {
		return
	}
	ex.toolResult.CreatedPicture.Shown = !neverShows(ex.rx.rr.rq.ri.rf.rt.ts.channel)
}

// mediaPublished takes the outcome of handing a result's media to the bus. A
// failure is logged for every tool; a created picture is then not shown, and
// shown otherwise.
func (ex *agentLoopRunTurnToolsExecute) mediaPublished(err error) {
	if err == nil {
		ex.pictureHandedOver()
		return
	}
	ts := ex.rx.rr.rq.ri.rf.rt.ts
	logger.WarnCF("agent", "Failed to hand tool media to the bus",
		map[string]any{"agent_id": ts.agent.ID, "tool": ex.toolName, "channel": ts.channel, "error": err.Error()})
	ex.pictureNotShown()
}

// writeCreatedPictureLine puts the object as one JSON line, ended by a line
// break, on top of the text for the agent, and a last line that says whether
// the user sees the picture. It runs after the handing over, which has set
// shown. Nothing happens for a result without CreatedPicture.
func (ex *agentLoopRunTurnToolsExecute) writeCreatedPictureLine() {
	keptInMain := ex.pictureKeptInMain
	ex.pictureKeptInMain = false // the mark of one call never reaches the next
	result := ex.toolResult
	if result == nil || result.CreatedPicture == nil {
		return
	}

	closing := pictureNotShownText
	switch {
	case result.CreatedPicture.Shown:
		closing = pictureShownText
	case len(result.Media) == 0:
		// Not registered for the chat, Stop was accepted, or sending failed.
	case keptInMain:
		// The branch for a Main conversation fed by an app has put its note
		// at the end of the text; this sentence follows it.
		closing = pictureMainText
	case neverShows(ex.rx.rr.rq.ri.rf.rt.ts.channel):
		closing = pictureMayNotShowText
	}

	line, err := json.Marshal(result.CreatedPicture)
	if err != nil {
		// The object holds only strings and one flag; keep the text of the tool.
		logger.ErrorCF("agent", "created picture: result line not written",
			map[string]any{"tool": ex.toolName, "error": err.Error()})
		return
	}
	text := []string{string(line)}
	if result.ForLLM != "" {
		text = append(text, result.ForLLM)
	}
	result.ForLLM = strings.Join(append(text, closing), "\n")
}

// neverShows reports the chat apps that take a picture without an error but
// may not show it: LINE sends a text in its place, WeCom can send a
// placeholder. shown is always no there (FR-30).
func neverShows(channel string) bool {
	channelType, _ := config.ParseInstanceKey(channel)
	return channelType == "line" || channelType == "wecom"
}

// cloneCreatedPicture copies the object with its LibraryRef and SavedAs, so
// that a hook's copy of a result never shares it with the loop.
func cloneCreatedPicture(p *generated.CreateImageResult) *generated.CreateImageResult {
	if p == nil {
		return nil
	}
	cloned := *p
	if p.LibraryRef != nil {
		ref := *p.LibraryRef
		cloned.LibraryRef = &ref
	}
	if p.SavedAs != nil {
		savedAs := *p.SavedAs
		cloned.SavedAs = &savedAs
	}
	return &cloned
}
