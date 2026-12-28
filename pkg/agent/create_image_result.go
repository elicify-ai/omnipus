package agent

import (
	"encoding/json"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/constants"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// This file holds what the loop does with a result that carries a created
// picture (tools.ToolResult.CreatedPicture, #2310 "How CreateImageResult
// travels"). No function here asks for a tool name: every condition is
// "CreatedPicture is set".

// The last line of the text for the agent says whether the user sees the
// picture, so that the agent never claims more than happened (FR-29, FR-30).
const (
	pictureShownText      = "The picture is shown in the chat."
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

// writeCreatedPictureLine fills in shown and puts the object as one JSON line,
// ended by a line break, on top of the text for the agent. It runs after the
// handing over. Nothing happens for a result without CreatedPicture.
func (ex *agentLoopRunTurnToolsExecute) writeCreatedPictureLine() {
	result := ex.toolResult
	if result == nil || result.CreatedPicture == nil {
		return
	}
	ts := ex.rx.rr.rq.ri.rf.rt.ts
	al := ex.rx.rr.rq.ri.rf.rt.al

	closing := pictureNotShownText
	switch {
	case len(result.Media) == 0:
		// Not registered for the chat, Stop was accepted, or sending failed.
	case !al.mediaAudienceIsUser(ex, ts.transcriptSessionID):
		// A steered session keeps its media in its own chat record.
	case al.mainConnectorTurn(ts.channel, ts.transcriptSessionID):
		closing = pictureMainText // the note of that branch is already in the text
	case neverShows(ts.channel):
		closing = pictureMayNotShowText
	case ex.rx.turnChannelManager != nil && ts.channel != "" && !constants.IsInternalChannel(ts.channel),
		al.bus != nil:
		result.CreatedPicture.Shown = true
		closing = pictureShownText
	}

	line, err := json.Marshal(result.CreatedPicture)
	if err != nil {
		// The object holds only strings and one flag; keep the tool's text.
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

// mediaAudienceIsUser reports whether this session's media goes to the user.
// It asks the same resolver as audienceFor, without a second boundary
// observation: deliverToolOutput has already recorded this boundary.
func (al *AgentLoop) mediaAudienceIsUser(ex *agentLoopRunTurnToolsExecute, sessionID string) bool {
	resolver := al.getSteerAudienceResolver()
	if resolver == nil {
		return true
	}
	audience, _, err := resolver.Audience(ex.rx.ctx, sessionID)
	return err == nil && audience == steer.AudienceUser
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
