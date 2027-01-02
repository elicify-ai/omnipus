package agent

// Rule 3 correction (one origin per job): a helper gets a copy of the origin
// at launch. When its lead gives it a new instruction (steer, redirect, answer
// to its question, or resume with text), the origin of the lead's current job
// replaces that copy, in both directions. A resume without text, a status
// change and a notice change nothing. If the instruction is refused, the
// origin stays as it was. A person writing directly in the helper's own chat
// does not change its origin.
//
// Expected values come from the rule 3 correction, never from the code:
// web origin => login count 16, no notice; telegram connector with programs
// off => login count 0, notice naming the telegram connection.
import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rule3Provider is the model edge of the real loop: it records the turn origin
// of every model request, installs a test-provided launch script for the first
// turn of a delegated helper, and can hold that helper inside its live turn so
// the parent can steer or stop it while it runs.
type rule3Provider struct {
	*wu5ScriptedProvider
	parent, work string
	mu           sync.Mutex
	scripted     map[string]bool
	origins      map[string][]joborigin.Value
	launchScript func(sid string) []providers.LLMResponse
	holdPending  bool
	entered      chan string
	release      chan struct{}
	releaseOnce  sync.Once
}

func (p *rule3Provider) releaseTurn() { p.releaseOnce.Do(func() { close(p.release) }) }

func (p *rule3Provider) setLaunchScript(fn func(string) []providers.LLMResponse) {
	p.mu.Lock()
	p.launchScript = fn
	p.mu.Unlock()
}

func (p *rule3Provider) holdNextTurn() {
	p.mu.Lock()
	p.holdPending = true
	p.mu.Unlock()
}

func (p *rule3Provider) Chat(ctx context.Context, messages []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	sid := tools.ToolTranscriptSessionID(ctx)
	p.mu.Lock()
	p.origins[sid] = append(p.origins[sid], tools.ToolJobOrigin(ctx))
	scripted := p.scripted[sid]
	hold := p.holdPending && sid != p.parent
	if hold {
		p.holdPending = false
	}
	launch := p.launchScript
	p.mu.Unlock()
	if sid != p.parent && !scripted && launch != nil {
		p.setScript(sid, launch(sid))
		p.mu.Lock()
		p.scripted[sid] = true
		p.mu.Unlock()
	}
	if hold {
		p.entered <- sid
		select {
		case <-p.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return p.wu5ScriptedProvider.Chat(ctx, messages, defs, model, opts)
}

func (p *rule3Provider) observed(sid string) []joborigin.Value {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]joborigin.Value(nil), p.origins[sid]...)
}

type rule3Fixture struct {
	f        *wu5Fixture
	parent   string
	work     string
	provider *rule3Provider
}

func newRule3Fixture(t *testing.T) *rule3Fixture {
	t.Helper()
	stubMemory(t, false, true)
	f, _ := newProgramsTurnFixtureOwned(t, "tok_valid_12345", func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["delegate"] = "allow"
		cfg.Sandbox.ToolPolicies["message_parent"] = "allow"
		cfg.Performance = config.DefaultConfig().Performance
		cfg.Channels = map[string]config.ChannelInstanceConfig{
			"telegram": {Type: "telegram", WorkspaceID: "sales", Identity: &config.ChannelIdentity{Kind: "agent", ID: "dev"}, ProgramsAllowed: false},
		}
	})
	require.NoError(t, workspace.SaveRecord(f.home, workspace.Workspace{ID: "sales", Name: "Sales", Status: "active", CoreTeam: []string{"dev", "mia"}}))
	require.NoError(t, workspace.SaveDelegation(f.home, "sales", []workspace.DelegationEdge{{FromAgent: "dev", ToAgent: "dev"}}))
	programsWireMessaging(t, f)
	f.al.SetSteerAudienceDeps(NewSteerAudienceResolver(NewSteerRecordClassifier(f.al.GetSessionLifecycleStore(), f.al.GetSessionStore())), steer.NopBoundaryObserver{}, NewSteerUpwardDeliverer())
	f.al.SetSteerSessionLauncher(NewSteerLauncher(f.al))
	parent := f.mainSession("sales", "dev")
	work := filepath.Join(f.home, "workspaces", "sales", "work")
	require.NoError(t, os.MkdirAll(work, 0700))
	p := &rule3Provider{
		wu5ScriptedProvider: f.provider,
		parent:              parent,
		work:                work,
		scripted:            map[string]bool{},
		origins:             map[string][]joborigin.Value{},
		entered:             make(chan string, 1),
		release:             make(chan struct{}),
	}
	t.Cleanup(p.releaseTurn)
	inst, ok := f.al.GetRegistry().GetAgent("dev")
	require.True(t, ok)
	inst.Provider = p
	return &rule3Fixture{f: f, parent: parent, work: work, provider: p}
}

func rule3CountCall(work, label string) (providers.LLMResponse, string, string) {
	path := filepath.Join(work, label+"-count")
	call := "r3-" + label
	command := fmt.Sprintf("printenv GH_TOKEN | wc -c > %q; printf 'RULE3_CHILD_RAN'", path)
	return wu5BashCall(call, command), path, call
}

func rule3CountScript(work, label string) ([]providers.LLMResponse, string, string) {
	callResp, path, call := rule3CountCall(work, label)
	return []providers.LLMResponse{callResp, wu5Stop("rule3 count completed")}, path, call
}

func (x *rule3Fixture) defaultLaunchCount(sid string) []providers.LLMResponse {
	script, _, _ := rule3CountScript(x.work, sid+"-launch")
	return script
}

func (x *rule3Fixture) parentCall(t *testing.T, call string, web bool, args map[string]any) string {
	t.Helper()
	x.f.provider.setScript(x.parent, []providers.LLMResponse{{
		ToolCalls: []providers.ToolCall{{ID: call, Type: "function", Name: "delegate", Arguments: args}},
	}, wu5Stop("rule3 parent action complete")})
	input := programsConnectorInput()
	if web {
		input = programsWebInput()
	}
	input.SessionID, input.ChatID = x.parent, x.parent
	_, _, err := x.f.al.processMessage(context.Background(), input)
	require.NoError(t, err)
	x.f.waitForCalls(x.parent, 2, call+" parent tool response")
	return x.f.provider.resultForCall(x.parent, call)
}

func (x *rule3Fixture) launch(t *testing.T, call string, web bool) string {
	t.Helper()
	raw := x.parentCall(t, call, web, map[string]any{"action": "run", "agent_id": "dev", "task": "run printenv GH_TOKEN | wc -c"})
	var launched gen.DelegateSessionResponse
	require.NoError(t, json.NewDecoder(strings.NewReader(raw)).Decode(&launched), "real delegate launch must succeed: %s", raw)
	require.NotEmpty(t, launched.SessionId)
	require.NotEqual(t, x.parent, launched.SessionId, "instrument: the real helper is a distinct launched session")
	return launched.SessionId
}

func (x *rule3Fixture) record(t *testing.T, sid string) *session.LifecycleRecord {
	t.Helper()
	rec, err := x.f.al.GetSessionLifecycleStore().Load(sid)
	require.NoError(t, err)
	return rec
}

// rule3Expect returns the login count and whether the connection notice must
// appear for an origin, from the rule 3 correction: web 16/no notice;
// telegram-off 0/notice naming telegram.
func rule3Expect(t *testing.T, origin joborigin.Value) (string, bool) {
	t.Helper()
	switch origin {
	case joborigin.Web:
		return "16", false
	case joborigin.Connector("telegram"):
		return "0", true
	default:
		t.Fatalf("rule3Expect: unexpected origin %v", origin)
		return "", false
	}
}

func rule3AssertNotice(t *testing.T, result string, wantNotice bool, what string) {
	t.Helper()
	if wantNotice {
		assert.Contains(t, result, programsTelegramNotice, what)
	} else {
		assert.NotContains(t, result, "Connected programs were not used for this command:", what)
	}
}

func rule3ReadCount(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return strings.TrimSpace(string(raw))
}

func rule3WaitEntered(t *testing.T, x *rule3Fixture) string {
	t.Helper()
	select {
	case sid := <-x.provider.entered:
		return sid
	case <-time.After(10 * time.Second):
		t.Fatal("the real helper never entered its held live turn")
		return ""
	}
}
