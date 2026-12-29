//go:build s1seams

package agent

import (
	"context"
	"image/color"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestA2CreateImageSeededRolesAndFirstModelList(t *testing.T) {
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	cfg := config.DefaultConfig()
	coreagent.SeedConfig(cfg)
	for _, row := range []struct {
		id   string
		kind config.AgentType
	}{
		{"new-main", config.AgentTypeCustom}, {"new-worker", config.AgentTypeWorker},
	} {
		cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{
			ID: row.id, Name: row.id, Type: row.kind, Tools: coreagent.NewCustomAgentToolsCfg(),
		})
	}
	assert.Equal(t, "allow", cfg.Sandbox.ToolPolicies["create_image"], "FR-02: the fresh-install global ceiling")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "lvt-test-model"}
	p := &lvtProvider{}
	b := bus.NewMessageBus()
	t.Cleanup(b.Close)
	al := mustNewAgentLoop(t, cfg, b, p)
	t.Cleanup(al.Close)
	for _, role := range []struct {
		id      string
		allowed bool
		// System-only agents need not be allowed to start manual chat, so
		// measure their real effective policy without forcing a chat route.
		chat bool
	}{
		{string(coreagent.IDMia), true, true},
		{string(coreagent.IDJim), true, true},
		{string(coreagent.IDPlanner), true, true},
		{string(coreagent.IDResearcher), true, true},
		{string(coreagent.IDWorker), true, true},
		{"new-main", true, true}, {"new-worker", true, true},
		{string(coreagent.IDOmnipus), false, true},
		{string(coreagent.IDJudge), false, false},
		{string(coreagent.IDPlanSupervisor), false, false},
	} {
		t.Run(role.id, func(t *testing.T) {
			inst, ok := al.GetRegistry().GetAgent(role.id)
			require.True(t, ok, "this role must exist after real registration")
			tool, found := inst.Tools.Get("create_image")
			if !found {
				t.Fatal("BLOCKED: create_image supply registration missing — required by #2310 FR-02 / T-02")
			}
			require.IsType(t, &tools.CreateImageTool{}, tool)
			resolved := tools.EffectiveToolPolicy(inst.LoadToolPolicy(), tools.ScopeGeneral, inst.AgentType, "create_image")
			want := "deny"
			if role.allowed {
				want = "allow"
			}
			assert.Equal(t, want, resolved)
			if !role.chat {
				return
			}
			meta, err := al.GetSessionStore().NewSession(session.SessionTypeChat, loopImageChat, role.id)
			require.NoError(t, err)
			ws := testHarnessWorkspaceMembershipID
			require.NoError(t, al.GetSessionStore().SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &ws}))
			start := len(p.reqs)
			_, err = al.ProcessScheduled(context.Background(), role.id, meta.ID, "List the tools you can see.", loopImageChat, meta.ID)
			require.NoError(t, err)
			require.Greater(t, len(p.reqs), start, "the first request must reach the scripted chat provider")
			first := p.reqs[start]
			assert.False(t, lvtHasDef(first.defs, "create_image"), "name and short description is not the full callable definition")
			text, count := lvtListedLine(lvtRequestText(first.msgs), "create_image")
			if role.allowed {
				assert.Equal(t, 1, count)
				assert.True(t, strings.HasPrefix(text, "create_image"), "the name starts its listing line")
				assert.Regexp(t, `(?i)\b(create|make|change)\b.*\bpictures?\b`, strings.TrimPrefix(text, "create_image"), "the first list explains the capability")
			} else {
				assert.Zero(t, count, "an allowed seeded peer populated the same first-list observer; the denied role must not see the tool")
			}
		})
	}
}

type loopImageApprovalObserver struct {
	server *imagefixture.Server
	mu     sync.Mutex
	cards  []PolicyApprovalReq
	before []int
}

func (a *loopImageApprovalObserver) RequestApproval(_ context.Context, req PolicyApprovalReq) (bool, string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cards = append(a.cards, req)
	a.before = append(a.before, len(a.server.Requests()))
	return true, "", false // Model the person's one-time yes, at the approval boundary.
}

func TestA2CreateImagePermissionsControlCardsAndProviderRequests(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{B: 173, A: 255})
	server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	for _, row := range []struct {
		name, global, own    string
		auto, god, scheduled bool
		wantCards, wantCalls int
	}{
		{"ask auto off", "allow", "ask", false, false, false, 1, 1},
		{"ask auto on", "allow", "ask", true, false, false, 0, 1},
		{"ask scheduled auto off", "allow", "ask", false, false, true, 0, 0},
		{"deny auto on", "allow", "deny", true, false, false, 0, 0},
		{"deny auto off", "allow", "deny", false, false, false, 0, 0},
		{"global deny with God Mode", "deny", "allow", false, true, false, 0, 1},
		{"agent deny with God Mode", "allow", "deny", false, true, false, 0, 0},
		{"allow scheduled auto off", "allow", "allow", false, false, true, 0, 1},
		{"allow auto off", "allow", "allow", false, false, false, 0, 1},
		{"allow auto on", "allow", "allow", true, false, false, 0, 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			withGodModeAvailable(t, row.god)
			f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
				cfg.Sandbox.GodMode = row.god
				cfg.Sandbox.AutoApprove = row.auto
				cfg.Sandbox.ToolPolicies = map[string]string{"create_image": row.global}
				cfg.Agents.List[0].Tools = &config.AgentToolsCfg{Builtin: config.AgentBuiltinToolsCfg{
					Policies: map[string]config.ToolPolicy{"create_image": config.ToolPolicy(row.own)},
				}}
			}, loopImageStep(loopImageCall("perm", row.name, "permission.png")), loopImageTerminal())
			approval := &loopImageApprovalObserver{server: server}
			f.loop.SetToolApprover(approval)
			start := len(server.Requests())
			var sid string
			if row.scheduled {
				var done <-chan error
				sid, done = f.start(t, loopImageChat)
				require.NoError(t, loopImageAwait(t, done, "scheduled permission row"))
			} else {
				sid = loopImageAttachmentTurn(t, f)
			}
			approval.mu.Lock()
			cards, before := append([]PolicyApprovalReq(nil), approval.cards...), append([]int(nil), approval.before...)
			approval.mu.Unlock()
			require.Len(t, cards, row.wantCards, "permission requests at the real loop-to-card boundary")
			if row.wantCards == 1 {
				assert.Equal(t, []int{start}, before, "no request before the person's yes")
				assert.Equal(t, "perm", cards[0].ToolCallID)
				assert.Equal(t, "create_image", cards[0].ToolName)
				assert.Equal(t, sid, cards[0].SessionID)
				assert.Equal(t, row.name, cards[0].Args["prompt"])
			}
			requests := server.Requests()[start:]
			require.Len(t, requests, row.wantCalls, "real provider sends for this permission row")
			if row.wantCalls == 1 {
				assert.Equal(t, row.name, requests[0].Fields["prompt"])
				f.assertDisk(t, "permission.png", picture)
			} else {
				f.assertDisk(t, "permission.png", nil)
			}
			f.assertCount(t, sid, row.wantCalls)
		})
	}
}
