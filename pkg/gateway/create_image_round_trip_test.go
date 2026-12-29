//go:build s1seams

package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/color"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/media/mediatest"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

type imageSocketStep struct {
	id, prompt, tool, name string
	description            string // Optional picture description distinct from the call ID.
	path                   string // send_file only; edit/read derive their path from the latest turn's input.
	edit                   bool
	missingAttachment      bool
	followUpMessages       chan<- []byte // Optional snapshot of the request carrying the tool result.
}

type imageSocketObservation struct {
	id, prompt, announced string
	allAnnouncements      []string
}

type imageSocketModel struct {
	steps    []imageSocketStep
	calls    atomic.Int32
	observed chan imageSocketObservation
}

func (*imageSocketModel) GetDefaultModel() string { return "picture-socket-script" }

func (m *imageSocketModel) Chat(_ context.Context, messages []providers.Message, offered []providers.ToolDefinition,
	_ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	idx := int(m.calls.Add(1)) - 1
	if idx/2 >= len(m.steps) {
		return nil, fmt.Errorf("image socket script: unexpected model call %d", idx+1)
	}
	step := m.steps[idx/2]
	usage := &providers.UsageInfo{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}
	if idx%2 == 1 {
		for _, msg := range messages {
			if msg.Role == "tool" && msg.ToolCallID == step.id {
				if step.followUpMessages != nil {
					raw, err := json.Marshal(messages)
					if err != nil {
						return nil, fmt.Errorf("image socket script: capture follow-up: %w", err)
					}
					select {
					case step.followUpMessages <- raw:
					default:
						return nil, fmt.Errorf("image socket script: follow-up capture is full")
					}
				}
				return &providers.LLMResponse{FinishReason: "stop", Content: "I handled the fixture request.", Usage: usage}, nil
			}
		}
		return nil, fmt.Errorf("image socket script: result for %q never reached the chat model", step.id)
	}
	for _, entry := range offered {
		if entry.Function.Name == step.tool {
			return m.request(step, messages, usage)
		}
	}
	return nil, fmt.Errorf("image socket script: %q is not offered to the chat model", step.tool)
}

func (m *imageSocketModel) request(step imageSocketStep, messages []providers.Message, usage *providers.UsageInfo) (*providers.LLMResponse, error) {
	obs := imageSocketObservation{id: step.id}
	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		// S-12 requires the notice and no path, but no particular separator.
		// The missing-file notice can be appended directly after the prompt.
		matchesPrompt := msg.Content == step.prompt || strings.HasPrefix(msg.Content, step.prompt+"\n") ||
			step.missingAttachment && strings.HasPrefix(msg.Content, step.prompt+"[")
		if msg.Role == "user" && !msg.Volatile && matchesPrompt {
			obs.prompt = msg.Content
			for _, line := range strings.Split(msg.Content, "\n") {
				if announcement, found := strings.CutPrefix(line, "[user uploaded: "); found {
					if announcedPath, ok := strings.CutSuffix(announcement, "]"); ok {
						obs.allAnnouncements = append(obs.allAnnouncements, announcedPath)
						obs.announced = announcedPath
					}
				}
			}
			break
		}
	}
	if obs.prompt == "" {
		return nil, fmt.Errorf("image socket script: newest expected person message %q is absent", step.prompt)
	}
	m.observed <- obs
	args := map[string]any{}
	switch step.tool {
	case "create_image":
		args["prompt"], args["name"] = step.id, step.name
		if step.description != "" {
			args["prompt"] = step.description
		}
		if step.edit {
			p := obs.announced
			if p == "" {
				// Run the real edit preflight even for an attachment with no path.
				// Do not omit images: that would silently request a new picture.
				p = "no-such-fixture-starting-picture.png"
			}
			args["images"] = []string{p}
		}
	case "send_file":
		args["path"] = step.path
	case "read_file":
		args["path"] = obs.announced
	default:
		return nil, fmt.Errorf("image socket script: unsupported fixture tool %q", step.tool)
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	call := providers.FunctionCall{Name: step.tool, Arguments: string(encoded)}
	return &providers.LLMResponse{FinishReason: "tool_calls", Usage: usage,
		ToolCalls: []providers.ToolCall{{ID: step.id, Type: "function", Name: step.tool, Function: &call}}}, nil
}

const imageSocketFixtureAPIKey = "noncredential-test-value"

type imageSocketFixture struct {
	*historyD16Harness
	model *imageSocketModel
	peer  *websocket.Conn
	sid   string
	ws    string
	work  string
}

func newImageSocketFixture(t *testing.T, steps ...imageSocketStep) *imageSocketFixture {
	t.Helper()
	return newImageSocketFixtureWithConfig(t, nil, steps...)
}

func newImageSocketFixtureWithConfig(t *testing.T, configure func(*config.Config), steps ...imageSocketStep) *imageSocketFixture {
	t.Helper()
	const credName = "IMAGE_SOCKET_FIXTURE"
	home, cfg := historyD16Config(t)
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "picture-socket-script"}
	cfg.Agents.Defaults.ImageCreationModel = &config.ImageCreationModel{Provider: imagefixture.Provider, Model: imagefixture.Model}
	cfg.Providers = []*config.ModelConfig{{Provider: imagefixture.Provider, Model: imagefixture.Model,
		APIKeyRef: credName, AuthMethod: config.AuthMethodAPIKey}}
	offerToolLevels(cfg, "create_image", "send_file", "read_file")
	cfg.Sandbox.ToolPolicies["create_image"] = "allow"
	cfg.Sandbox.ToolPolicies["send_file"] = "allow"
	cfg.Sandbox.ToolPolicies["read_file"] = "allow"
	if configure != nil {
		configure(cfg)
	}
	cred := credentials.NewStore(filepath.Join(home, "image-socket-fixture-credentials.json"))
	require.NoError(t, cred.UnlockWithKey(make([]byte, 32)))
	t.Cleanup(cred.Close)
	require.NoError(t, cred.Set(credName, imageSocketFixtureAPIKey))
	model := &imageSocketModel{steps: steps, observed: make(chan imageSocketObservation, len(steps))}
	h := newHistoryD16Harness(t, home, cfg, model, false)
	a, ok := h.loop.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	if _, present := a.Tools.Get("create_image"); !present {
		t.Fatal("BLOCKED: create_image not registered in the loop — required by #2310 T-44")
	}
	h.loop.SetSysagentDeps(&systools.Deps{CredStore: cred})
	ms := mediatest.NewFileMediaStore(t)
	ms.SetWorkspaceLibraryProvider(func(id string) (media.WorkspaceLibraryResolver, error) {
		lib := h.loop.GetWorkspaceLibrary(id)
		if lib == nil {
			return nil, fmt.Errorf("workspace Library unavailable for fixture workspace %q", id)
		}
		return lib, nil
	})
	h.loop.SetMediaStore(ms)
	h.handler.home = home
	h.handler.webchatCh = newWebchatChannel(h.handler)
	manager, err := channels.NewManager(cfg, nil, h.bus, ms)
	require.NoError(t, err)
	manager.SetStreamFallback(h.handler)
	manager.RegisterChannel("webchat", h.handler.webchatCh)
	h.loop.SetChannelManager(manager)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		h.shutdown()
		cancel()
		stopCtx, stop := context.WithTimeout(context.Background(), imageHistoryWait)
		defer stop()
		assert.NoError(t, manager.StopAll(stopCtx))
	})
	require.NoError(t, manager.StartAll(ctx))
	h.runDone = make(chan error, 1)
	go func() { h.runDone <- h.loop.Run(ctx) }()
	sid, ws := h.session(), testHarnessWorkspaceMembershipID
	require.NoError(t, h.store.SetMeta(sid, session.MetaPatch{WorkspaceID: &ws}))
	peer := h.connect()
	h.attach(peer, sid)
	return &imageSocketFixture{historyD16Harness: h, model: model, peer: peer, sid: sid, ws: ws, work: workspace.WorkDir(home, ws)}
}

func (f *imageSocketFixture) turn(step imageSocketStep, ref, wantMedia string, observers ...func(string, []byte)) (imageSocketObservation, generated.MediaFrame, generated.ToolCallResultFrame) {
	f.t.Helper()
	var mediaFrame generated.MediaFrame
	var result generated.ToolCallResultFrame
	var attachments []string
	if ref != "" {
		attachments = []string{ref}
	}
	agentID, client := "mia", "person-"+step.id
	require.NoError(f.t, f.peer.WriteJSON(generated.MessageFrame{Type: "message", AgentId: &agentID,
		SessionId: &f.sid, Origin: soChatOrigin(f.sid), ClientMessageId: &client, Content: step.prompt, Media: attachments}))
	var done bool
	f.readUntil(f.peer, func(raw []byte) bool {
		kind := historyD16Type(f.t, raw)
		for _, observe := range observers {
			observe(kind, raw)
		}
		switch kind {
		case "media":
			var maybe generated.MediaFrame
			require.NoError(f.t, json.Unmarshal(raw, &maybe))
			if len(maybe.Parts) == 1 && maybe.Parts[0].Filename == wantMedia {
				mediaFrame = maybe
			}
		case "tool_call_result":
			var maybe generated.ToolCallResultFrame
			require.NoError(f.t, json.Unmarshal(raw, &maybe))
			if maybe.CallId == step.id {
				result = maybe
			}
		case "done":
			var frame generated.DoneFrame
			require.NoError(f.t, json.Unmarshal(raw, &frame))
			done = frame.SessionId == f.sid && frame.Stats != nil && frame.Stats.Tokens != nil
		}
		return done && (wantMedia == "" || len(mediaFrame.Parts) > 0)
	})
	require.Equal(f.t, step.id, result.CallId, "the real loop produced the requested tool result")
	require.Equal(f.t, step.tool, result.Tool)
	if wantMedia != "" {
		require.Equal(f.t, f.sid, mediaFrame.SessionId)
		require.Equal(f.t, wantMedia, mediaFrame.Parts[0].Filename)
		require.Equal(f.t, "image/png", mediaFrame.Parts[0].ContentType)
	}
	obs := imageHistoryAwait(f.t, f.model.observed, "actual person message read by the chat model")
	require.Equal(f.t, step.id, obs.id)
	return obs, mediaFrame, result
}

func imageSocketRef(t *testing.T, frame generated.MediaFrame) string {
	t.Helper()
	require.Len(t, frame.Parts, 1)
	id, found := strings.CutPrefix(frame.Parts[0].Url, "/api/v1/media/")
	require.True(t, found, "the ref is taken only from the actual outbound frame")
	require.NotEmpty(t, id)
	return "media://" + id
}

func (f *imageSocketFixture) upload(name string, payload []byte, workspaceUpload bool) string {
	f.t.Helper()
	q := url.Values{"session_id": {f.sid}}
	if workspaceUpload {
		q.Set("workspace_id", f.ws)
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", name)
	require.NoError(f.t, err)
	_, err = part.Write(payload)
	require.NoError(f.t, err)
	require.NoError(f.t, form.Close())
	req := httptest.NewRequest(http.MethodPost, "/api/v1/upload?"+q.Encode(), &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	f.api.HandleUpload(w, req)
	require.Equal(f.t, http.StatusCreated, w.Code, w.Body.String())
	var response generated.UploadFilesResponse
	require.NoError(f.t, json.Unmarshal(w.Body.Bytes(), &response))
	require.Len(f.t, response.Files, 1)
	file := response.Files[0]
	require.Equal(f.t, name, file.Name)
	require.EqualValues(f.t, len(payload), file.Size)
	require.NotNil(f.t, file.Ref)
	if workspaceUpload {
		require.True(f.t, strings.HasPrefix(*file.Ref, "media://workspace/"+f.ws+"/"))
	} else {
		require.True(f.t, strings.HasPrefix(*file.Ref, "media://"))
		require.False(f.t, strings.HasPrefix(*file.Ref, "media://workspace/"))
	}
	return *file.Ref
}

func TestA2CreateImageSocketChangesOnlyThePictureSelectedByThePerson(t *testing.T) {
	first := imageSocketStep{id: "create-first", prompt: "Make the first image.", tool: "create_image", name: "first.png"}
	second := imageSocketStep{id: "create-second", prompt: "Make a distinct second image.", tool: "create_image", name: "second.png"}
	edit := imageSocketStep{id: "change-second", prompt: "Change the exact picture I attached.", tool: "create_image", name: "second.png", edit: true}
	send := imageSocketStep{id: "send-ordinary", prompt: "Show the ordinary photo in the chat.", tool: "send_file", path: "sent-photo.png"}
	editSent := imageSocketStep{id: "change-sent", prompt: "Change the ordinary photo I attached.", tool: "create_image", name: "changed-sent.png", edit: true}
	editLibrary := imageSocketStep{id: "change-library", prompt: "Change the Library file I attached.", tool: "create_image", name: "changed-library.png", edit: true}
	dead := imageSocketStep{id: "change-missing", prompt: "The attachment is no longer available.", tool: "create_image", name: "should-not-exist.png", edit: true, missingAttachment: true}
	red := imagefixture.Picture(t, color.NRGBA{R: 220, A: 255})
	blue := imagefixture.Picture(t, color.NRGBA{B: 185, A: 255})
	finished := imagefixture.Picture(t, color.NRGBA{G: 155, A: 255})
	ordinary := imagefixture.Picture(t, color.NRGBA{R: 75, G: 71, A: 255})
	libraryPicture := imagefixture.Picture(t, color.NRGBA{G: 60, B: 82, A: 255})
	require.NotEqual(t, red, blue, "the two originals must be distinguishable at the provider boundary")
	server := imagefixture.NewServer(t, func(req imagefixture.Request) imagefixture.Reply {
		out := finished
		switch req.Fields["prompt"] {
		case first.id:
			out = red
		case second.id:
			out = blue
		}
		return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(out, `{}`)}
	})
	imagefixture.WithAddress(t, func(_, _ string) string { return server.URL })
	f := newImageSocketFixture(t, first, second, edit, send, editSent, editLibrary, dead)
	_, firstFrame, firstResult := f.turn(first, "", first.name)
	_, secondFrame, secondResult := f.turn(second, "", second.name)
	require.Equal(t, "success", firstResult.Status)
	require.Equal(t, "success", secondResult.Status)
	require.Equal(t, 2, len(server.Requests()), "two real picture creates succeeded before the edit")
	require.NotNil(t, firstFrame.ToolCallId)
	require.NotNil(t, secondFrame.ToolCallId)
	require.Equal(t, first.id, *firstFrame.ToolCallId)
	require.Equal(t, second.id, *secondFrame.ToolCallId)
	r1, r2 := imageSocketRef(t, firstFrame), imageSocketRef(t, secondFrame)
	require.NotEqual(t, r1, r2, "outbound identities are distinct")

	obs, _, outcome := f.turn(edit, r2, "second (1).png")
	require.Equal(t, "success", outcome.Status)
	require.Equal(t, []string{"images/second.png"}, obs.allAnnouncements)
	assertImageSocketEdit(t, server, 3, edit.id, blue)
	assertImageSocketFile(t, f.work, "first.png", red)
	assertImageSocketFile(t, f.work, "second.png", blue)
	assertImageSocketFile(t, f.work, "second (1).png", finished)

	require.NoError(t, os.WriteFile(filepath.Join(f.work, send.path), ordinary, 0o600))
	_, sentFrame, sentResult := f.turn(send, "", "sent-photo.png")
	require.Equal(t, "success", sentResult.Status)
	assert.Nil(t, sentFrame.ToolCallId, "ordinary send_file media is positively present but has no picture call ID")
	obs, _, outcome = f.turn(editSent, imageSocketRef(t, sentFrame), editSent.name)
	require.Equal(t, "success", outcome.Status)
	require.Equal(t, []string{send.path}, obs.allAnnouncements)
	assertImageSocketEdit(t, server, 4, editSent.id, ordinary)
	assertImageSocketFile(t, f.work, editSent.name, finished)

	libraryRef := f.upload("from-library.png", libraryPicture, true)
	obs, _, outcome = f.turn(editLibrary, libraryRef, editLibrary.name)
	require.Equal(t, "success", outcome.Status)
	require.Equal(t, []string{".library/from-library.png"}, obs.allAnnouncements)
	assertImageSocketEdit(t, server, 5, editLibrary.id, libraryPicture)
	assertImageSocketFile(t, f.work, editLibrary.name, finished)

	// Preserve the actual file under a different name. The same ref that
	// produced a successful edit now leads to a missing Library file.
	secondPath := filepath.Join(f.work, "images", "second.png")
	require.NoError(t, os.Rename(secondPath, secondPath+".moved"))
	obs, _, outcome = f.turn(dead, r2, "")
	require.Equal(t, "error", outcome.Status)
	assert.Empty(t, obs.allAnnouncements, "this same genuine ref announced a path while its file existed")
	notice, originalPresent := strings.CutPrefix(obs.prompt, dead.prompt)
	require.True(t, originalPresent, "the person's original text reached the model intact")
	assert.Equal(t, "[attached file can't be used: second.png. Ask the user to attach it again.]", strings.TrimSpace(notice), "S-12: the missing file in this workspace gets the attach-again notice")
	assert.Len(t, server.Requests(), 5, "a dead ref contributes zero requests to the same working provider")
	assert.NoFileExists(t, filepath.Join(f.work, "images", dead.name))
}

func assertImageSocketEdit(t *testing.T, server *imagefixture.Server, count int, id string, source []byte) {
	t.Helper()
	requests := server.Requests()
	require.Len(t, requests, count, "exactly one image request for this successful edit")
	last := requests[count-1]
	require.Equal(t, http.MethodPost, last.Method)
	require.Equal(t, id, last.Fields["prompt"])
	want := []any{map[string]any{"type": "image_url", "image_url": map[string]any{
		"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(source),
	}}}
	require.Equal(t, want, last.Fields["input_references"], "provider receives precisely the selected original bytes")
}

func assertImageSocketFile(t *testing.T, work, name string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(work, "images", name))
	require.NoError(t, err)
	require.Equal(t, want, got, "exact durable bytes in %s", name)
}
