//go:build s1seams

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

const (
	loopImageCredRef = "LOOP_IMAGE_FIXTURE_KEY"
	loopImageAgent   = "image-loop-test"
	loopImageChat    = "web"
	loopImageUsage   = `{"prompt_tokens":10,"completion_tokens":20,"total_tokens":30}`
	loopImageWait    = 12 * time.Second // Fixture watchdog; it is not the Stop grace period.
)

type loopImageFixture struct {
	loop     *AgentLoop
	provider *truncationScriptedProvider
	store    *session.UnifiedStore
	media    *media.FileMediaStore
	bus      *bus.MessageBus
	workDir  string
	cred     *credentials.Store
	tool     *AgentInstance

	mu     sync.Mutex
	starts []ToolExecStartPayload
	ends   []ToolExecEndPayload
}

func newLoopImageFixture(t *testing.T, steps ...truncationScriptStep) *loopImageFixture {
	t.Helper()
	return newLoopImageFixtureWithConfig(t, nil, steps...)
}

func newLoopImageFixtureWithConfig(t *testing.T, configure func(*config.Config), steps ...truncationScriptStep) *loopImageFixture {
	t.Helper()
	return newLoopImageFixtureWithProvider(t, configure, nil, steps...)
}

func newLoopImageFixtureWithProvider(t *testing.T, configure func(*config.Config), wrap func(providers.LLMProvider) providers.LLMProvider, steps ...truncationScriptStep) *loopImageFixture {
	t.Helper()
	return newLoopImageFixtureWithCleanup(t, func(_ string, closeResource func()) { t.Cleanup(closeResource) }, configure, wrap, steps...)
}

func newLoopImageFixtureWithCleanup(t *testing.T, cleanup func(string, func()), configure func(*config.Config), wrap func(providers.LLMProvider) providers.LLMProvider, steps ...truncationScriptStep) *loopImageFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home: filepath.Join(home, "agents"), DefaultModel: config.DefaultModel{Model: "scripted-model"},
				MaxTokens: 4096, MaxToolIterations: 8,
				ImageCreationModel: &config.ImageCreationModel{Provider: imagefixture.Provider, Model: imagefixture.Model},
			},
			List: []config.AgentConfig{{ID: loopImageAgent, Name: "Image Loop Test", Type: config.AgentTypeCustom}},
		},
		Providers: []*config.ModelConfig{{
			Provider: imagefixture.Provider, Model: imagefixture.Model,
			AuthMethod: config.AuthMethodAPIKey, APIKeyRef: loopImageCredRef,
		}},
		Sandbox: config.OmnipusSandboxConfig{ToolPolicies: map[string]string{"create_image": "allow"}},
	}
	// These turns exercise execution rather than ToolSearch. The fresh-install
	// first-list test uses untouched shipped levels, not this helper.
	offerToolLevels(cfg, "create_image")
	if configure != nil {
		configure(cfg)
	}
	p := &truncationScriptedProvider{steps: steps}
	var provider providers.LLMProvider = p
	if wrap != nil {
		provider = wrap(provider)
	}
	mb := bus.NewMessageBus()
	cleanup("message bus", mb.Close)
	al := mustNewAgentLoop(t, cfg, mb, provider)
	cleanup("agent loop", al.Close)
	agent, ok := al.GetRegistry().GetAgent(loopImageAgent)
	require.True(t, ok, "fixture: registered agent %s", loopImageAgent)
	registered, found := agent.Tools.Get("create_image")
	if !found {
		t.Fatal("BLOCKED: create_image not registered in the agent loop — required by #2310 T-02, T-26 and T-27")
	}
	require.IsType(t, &tools.CreateImageTool{}, registered, "fixture must never substitute the real picture tool")
	cred := credentials.NewStore(filepath.Join(home, "loop-fixture-credentials.json"))
	require.NoError(t, cred.UnlockWithKey(make([]byte, 32)))
	cleanup("fixture credentials", cred.Close)
	require.NoError(t, cred.Set(loopImageCredRef, "noncredential-test-value"))
	al.SetSysagentDeps(&systools.Deps{CredStore: cred})
	m := media.NewFileMediaStore()
	cleanup("media store", m.Stop)
	al.SetMediaStore(m)
	workDir, err := workspace.SafeWorkDir(home, testHarnessWorkspaceMembershipID)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(workDir, 0o700))
	f := &loopImageFixture{loop: al, provider: p, store: al.GetSessionStore(), media: m,
		bus: mb, workDir: workDir, cred: cred, tool: agent}
	al.SetEventSyncTap(f.capture)
	return f
}

func (f *loopImageFixture) capture(event Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch p := event.Payload.(type) {
	case ToolExecStartPayload:
		f.starts = append(f.starts, p)
	case ToolExecEndPayload:
		f.ends = append(f.ends, p)
	}
}

func loopImageCall(id, prompt, file string) providers.ToolCall {
	return loopFixtureCall(id, "create_image", map[string]any{"prompt": prompt, "name": file})
}

func loopFixtureCall(id, name string, args map[string]any) providers.ToolCall {
	b, err := json.Marshal(args)
	if err != nil {
		panic(err) // Only local, JSON-compatible fixture literals reach this helper.
	}
	return providers.ToolCall{ID: id, Type: "function", Name: name,
		Function: &providers.FunctionCall{Name: name, Arguments: string(b)}}
}

func loopImageStep(calls ...providers.ToolCall) truncationScriptStep {
	return truncationScriptStep{finishReason: "tool_calls", toolCalls: calls}
}

func loopImageTerminal() truncationScriptStep {
	return truncationScriptStep{finishReason: "stop", content: "Completed the requested tool calls."}
}

func (f *loopImageFixture) start(t *testing.T, channel string) (string, <-chan error) {
	t.Helper()
	meta, err := f.store.NewSession(session.SessionTypeChat, channel, loopImageAgent)
	require.NoError(t, err)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, f.store.SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &ws}))
	ctx, cancel := context.WithTimeout(context.Background(), loopImageWait)
	joined := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		select {
		case <-joined:
		case <-time.After(loopImageWait):
			t.Error("fixture: turn still running after cancellation")
		}
	})
	done := make(chan error, 1)
	go func() {
		defer close(joined)
		_, runErr := f.loop.ProcessScheduled(ctx, loopImageAgent, meta.ID, "Make the requested picture.", channel, meta.ID)
		done <- runErr
	}()
	return meta.ID, done
}

func loopImageAwait[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case item := <-ch:
		return item
	case <-time.After(loopImageWait):
		t.Fatalf("fixture: timed out waiting for %s", what)
		var zero T
		return zero
	}
}

func (f *loopImageFixture) stop(t *testing.T, sid string) <-chan string {
	t.Helper()
	stage := make(chan string, 3) // graceful, hard, detached
	ctx, cancel := context.WithTimeout(context.Background(), loopImageWait)
	defer cancel()
	out, err := f.loop.RequestCancel(ctx, CancelScope{SessionID: sid, TurnOnly: true},
		CancelCanceller{UserID: "fixture-person", Channel: "web"},
		CancelHooks{SendStageFrame: func(id, value string) {
			if id == sid {
				stage <- value
			}
		}})
	require.NoError(t, err)
	require.True(t, out.Fired, "Stop must claim the live turn; an armed or duplicate Stop is not evidence")
	require.Equal(t, "graceful", loopImageAwait(t, stage, "accepted Stop stage"))
	return stage
}

func (f *loopImageFixture) mediaFor(t *testing.T, sid string) []bus.OutboundMediaMessage {
	t.Helper()
	var matching []bus.OutboundMediaMessage
	for {
		select {
		case msg := <-f.bus.OutboundMediaChan():
			require.Equal(t, sid, msg.SessionID, "fixture drains each completed turn's media separately")
			matching = append(matching, msg)
		default:
			return matching
		}
	}
}

func (f *loopImageFixture) assertHandedOver(t *testing.T, msg bus.OutboundMediaMessage, id, name string, picture []byte) {
	t.Helper()
	assert.Equal(t, id, msg.ToolCallID, "created picture identity is that of its call, not the turn")
	require.Len(t, msg.Parts, 1, "one image per handover")
	assert.Equal(t, name, msg.Parts[0].Filename)
	assert.Equal(t, "image/png", msg.Parts[0].ContentType)
	path, _, err := f.media.ResolveWithMetaOpts(msg.Parts[0].Ref, media.ResolveOpts{})
	require.NoError(t, err)
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, picture, got, "handover points to the exact saved bytes")
}

func (f *loopImageFixture) assertDisk(t *testing.T, name string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(f.workDir, "images", name))
	if want == nil {
		assert.ErrorIs(t, err, os.ErrNotExist, "file must not be saved: %s", name)
		return
	}
	require.NoError(t, err, "read the file in the turn workspace, not a media-cache copy")
	assert.Equal(t, want, got, "on-disk picture bytes for %s", name)
}

func (f *loopImageFixture) imageRecords(t *testing.T, sid string) []session.TranscriptEntry {
	t.Helper()
	a, err := session.NewArchiveDayStore(f.store.BaseDir(), sid)
	require.NoError(t, err)
	var found []session.TranscriptEntry
	require.NoError(t, a.ScanAll(func(_ session.ArchiveAddress, record session.ArchiveRecord) bool {
		if record.Type == "image_call" {
			found = append(found, record.TranscriptEntry)
		}
		return true
	}))
	return found
}

func (f *loopImageFixture) assertCount(t *testing.T, sid string, want int) {
	t.Helper()
	rows := f.imageRecords(t, sid)
	assert.Len(t, rows, want, "number of durable image_call entries for this turn's session")
	for _, row := range rows {
		assert.Equal(t, loopImageAgent, row.AgentID)
		assert.Equal(t, imagefixture.Provider, row.ProviderID)
		assert.Equal(t, imagefixture.Model, row.ModelID)
		assert.Equal(t, [3]int{10, 20, 30}, [3]int{row.PromptTokens, row.CompletionTokens, row.Tokens})
	}
	meta, err := f.store.GetMeta(sid)
	require.NoError(t, err)
	assert.Equal(t, want, meta.Stats.ByModel[imagefixture.Model].Pictures, "one accounted picture per valid reply")
}

func (f *loopImageFixture) savedCall(t *testing.T, sid, id string) session.ToolCall {
	t.Helper()
	rows, err := f.store.ReadTranscript(sid)
	require.NoError(t, err)
	var calls []session.ToolCall
	for _, row := range rows {
		for _, call := range row.ToolCalls {
			if string(call.ID) == id {
				calls = append(calls, call)
			}
		}
	}
	require.Len(t, calls, 1, "saved chat must contain exactly one terminal record for %s", id)
	return calls[0]
}

func (f *loopImageFixture) liveEnd(t *testing.T, sid, id string) ToolExecEndPayload {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	var end []ToolExecEndPayload
	for _, item := range f.ends {
		if item.SessionID == sid && string(item.ToolCallID) == id {
			end = append(end, item)
		}
	}
	require.Len(t, end, 1, "exactly one live end event for %s", id)
	return end[0]
}

func (f *loopImageFixture) started(sid string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var result []string
	for _, item := range f.starts {
		if item.SessionID == sid {
			result = append(result, string(item.ToolCallID))
		}
	}
	return result
}

func loopImageResult(t *testing.T, text string) generated.CreateImageResult {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		var keys map[string]json.RawMessage
		var result generated.CreateImageResult
		if json.Unmarshal([]byte(line), &keys) != nil || len(keys) < 2 || len(keys) > 4 {
			continue
		}
		decoder := json.NewDecoder(strings.NewReader(line))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&result) == nil && result.Path != "" &&
			(string(keys["shown"]) == "true" || string(keys["shown"]) == "false") {
			return result
		}
	}
	t.Fatal("missing valid CreateImageResult line (path and boolean shown required)")
	return generated.CreateImageResult{}
}

func loopImageProvider(t *testing.T, reply func(imagefixture.Request) imagefixture.Reply) *imagefixture.Server {
	t.Helper()
	s := imagefixture.NewServer(t, reply)
	imagefixture.WithAddress(t, func(_, _ string) string { return s.URL })
	return s
}

func loopImageReply(picture []byte) imagefixture.Reply {
	return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, loopImageUsage)}
}

func assertLoopImageRequests(t *testing.T, s *imagefixture.Server, want ...string) {
	t.Helper()
	got := s.Requests()
	require.Len(t, got, len(want), "request count at the image server, not at a substituted tool")
	for i, prompt := range want {
		assert.Equal(t, "POST", got[i].Method)
		assert.Equal(t, "/api/v1/images", got[i].Path)
		assert.Equal(t, imagefixture.Model, got[i].Fields["model"])
		assert.Equal(t, prompt, got[i].Fields["prompt"], fmt.Sprintf("provider request %d", i+1))
	}
}
