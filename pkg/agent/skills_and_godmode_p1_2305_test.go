//go:build goolm && stdjson

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/email"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const p12305Skill = "notes-helper"
const p12305SkillBody = "2305-fixture: write the observation in a notebook."

// Ported from #2300 shell_god_mode_agreed_test's installed, granted skill
// fixture. Availability and the saved value are independent inputs.
func p12305SkillLoop(t *testing.T, provider *testutil.ScenarioProvider, auto, saved, active bool, global, own, trust string) (*AgentLoop, *autoRecordingApprover, string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	t.Setenv(config.EnvBuiltinSkills, t.TempDir())
	withGodModeAvailable(t, active)
	root := filepath.Join(home, "skills")
	dir := filepath.Join(root, p12305Skill)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"),
		[]byte("---\nname: notes-helper\ndescription: Notes helper.\n---\n\n"+p12305SkillBody+"\n"), 0o600))
	agentCfg := config.AgentConfig{ID: "mia", Skills: []string{p12305Skill}, Tools: &config.AgentToolsCfg{
		Builtin: config.AgentBuiltinToolsCfg{Policies: map[string]config.ToolPolicy{"bash": config.ToolPolicyAsk}},
	}}
	if own != "" {
		agentCfg.Tools.Skills = &config.AgentSkillsCfg{Policies: map[string]config.ToolPolicy{p12305Skill: config.ToolPolicy(own)}}
	}
	persisted := persistSkillGrantFixture(t, home, agentCfg)
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Home = filepath.Join(home, "workspace")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "scripted-model"}
	cfg.Agents.List = []config.AgentConfig{persisted}
	cfg.Sandbox.AutoApprove, cfg.Sandbox.GodMode = auto, saved
	// The shell Ask in S-09 is the agent's own: this isolates the new
	// active-only lift rather than testing an install-wide floor.
	cfg.Sandbox.ToolPolicies["bash"], cfg.Sandbox.ToolPolicies["Skill"] = "allow", "allow"
	cfg.Sandbox.SkillPolicies = map[string]string{p12305Skill: global}
	cfg.Sandbox.SkillTrust = config.SkillTrustLevel(trust)
	offerToolLevels(cfg, "Skill", "bash")
	mb := bus.NewMessageBus()
	t.Cleanup(mb.Close)
	al := mustNewAgentLoop(t, cfg, mb, provider)
	t.Cleanup(al.Close)
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.ContextBuilder.WithSkillAllowlist(persisted.Skills).WithSkillBindings(persisted.SkillGrants)
	_, granted := inst.ContextBuilder.ResolveSkillFullForWorkspace("", p12305Skill)
	require.True(t, granted, "instrument: the loop can resolve the actual granted skill")
	require.Equal(t, active, GodModeActive(al.GetConfig()), "instrument: activation is not the saved switch")
	verified, rev, err := skills.SkillVerified(root, p12305Skill)
	require.NoError(t, err)
	require.False(t, verified)
	require.NotEmpty(t, rev)
	approver := &autoRecordingApprover{}
	al.SetToolApprover(approver)
	p2305WriteTrustOnApprove(t, approver)
	return al, approver, root, rev
}

func p12305SkillCall(id string) providers.ToolCall {
	return autoToolCall(id, "Skill", `{"name":"notes-helper"}`)
}

func p12305Turn(t *testing.T, al *AgentLoop, key string) {
	t.Helper()
	reply, err := al.processDirectPrimaryForTest(context.Background(), "Use the prescribed fixture tool.", key)
	require.NoError(t, err)
	require.Equal(t, "fixture turn settled", reply, "instrument: the scripted model received the tool result and finished")
}

// p12305AssertApprovalRequestsSame compares the approval request fields that
// matter across turns. PolicyApprovalReq carries SkillRecheck, a function, so
// comparing whole request structs can never be equal.
func p12305AssertApprovalRequestsSame(t *testing.T, want, got []PolicyApprovalReq, msg string) {
	t.Helper()
	require.Len(t, got, len(want), msg)
	for i := range want {
		w, g := want[i], got[i]
		assert.Equal(t, w.ToolCallID, g.ToolCallID, "%s: request %d tool call id", msg, i)
		assert.Equal(t, w.ToolName, g.ToolName, "%s: request %d tool", msg, i)
		assert.Equal(t, w.Args, g.Args, "%s: request %d arguments", msg, i)
		assert.Equal(t, w.AgentID, g.AgentID, "%s: request %d agent", msg, i)
		assert.Equal(t, w.SessionID, g.SessionID, "%s: request %d session", msg, i)
		require.Equal(t, w.Skill == nil, g.Skill == nil, "%s: request %d skill presence", msg, i)
		if w.Skill != nil {
			assert.Equal(t, w.Skill.Key, g.Skill.Key, "%s: request %d skill key", msg, i)
			assert.Equal(t, w.Skill.Revision, g.Skill.Revision, "%s: request %d skill revision", msg, i)
			assert.Equal(t, w.Skill.OpenChecks, g.Skill.OpenChecks, "%s: request %d skill open checks", msg, i)
		}
	}
}

// Row 4 / S-05, #2305 part one §1.2/§5 FR-005: Auto settles the permission of
// a skill, never an unapproved version. With Auto on an unapproved version
// shows one card in a chat; a yes loads it and approves that version; no yes
// records nothing. A policy Deny still refuses without a card.
func TestP12305SkillVersionAutoRunsWithoutRecordingApproval(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{p12305SkillCall("on")}).WithText("fixture turn settled").
		WithToolCalls([]providers.ToolCall{p12305SkillCall("off")}).WithText("fixture turn settled").
		WithToolCalls([]providers.ToolCall{p12305SkillCall("yes")}).WithText("fixture turn settled").
		WithToolCalls([]providers.ToolCall{p12305SkillCall("after-yes")}).WithText("fixture turn settled").
		WithToolCalls([]providers.ToolCall{p12305SkillCall("trust-deny")}).WithText("fixture turn settled")
	al, approver, root, rev := p12305SkillLoop(t, provider, true, false, false, "allow", "", "ask")
	assertNoRecord := func() {
		t.Helper()
		records, err := skills.TrustApprovalsFor(root, p12305Skill)
		require.NoError(t, err)
		assert.Empty(t, records, "nothing is recorded without a yes")
	}
	assertNoRecord()

	// Auto on, unapproved version: one card. No yes records nothing and does
	// not load the instructions.
	p12305Turn(t, al, "p1-skill-version")
	cards := approver.requests()
	require.Len(t, cards, 1, "S-05: with Auto on the unapproved version still shows one card")
	assert.Equal(t, "on", cards[0].ToolCallID)
	require.NotNil(t, cards[0].Skill)
	assert.Equal(t, p12305Skill, cards[0].Skill.Key)
	assert.Equal(t, rev, cards[0].Skill.Revision)
	assert.Equal(t, []string{"trust"}, cards[0].Skill.OpenChecks)
	declined := toolResultText(t, provider, "on")
	assert.Contains(t, declined, `"error":"permission_denied"`)
	assert.NotContains(t, declined, p12305SkillBody)
	assertNoRecord()

	// Auto off: the same revision gets its own card while nothing was approved.
	require.NoError(t, al.MutateConfig(func(cfg *config.Config) error { cfg.Sandbox.AutoApprove = false; return nil }))
	p12305Turn(t, al, "p1-skill-version")
	cards = approver.requests()
	require.Len(t, cards, 2, "the Auto-off call asks again while nothing was approved")
	last := cards[len(cards)-1]
	require.Equal(t, "off", last.ToolCallID)
	require.NotNil(t, last.Skill)
	assert.Equal(t, p12305Skill, last.Skill.Key)
	assert.Equal(t, rev, last.Skill.Revision)
	assert.Equal(t, []string{"trust"}, last.Skill.OpenChecks)
	offDeclined := toolResultText(t, provider, "off")
	assert.Contains(t, offDeclined, `"error":"permission_denied"`)
	assert.NotContains(t, offDeclined, p12305SkillBody)
	assertNoRecord()

	// A person's yes approves that version: loaded after the yes and recorded.
	approver.approve = true
	require.NoError(t, al.MutateConfig(func(cfg *config.Config) error { cfg.Sandbox.AutoApprove = true; return nil }))
	p12305Turn(t, al, "p1-skill-version")
	cards = approver.requests()
	require.Len(t, cards, 3, "the yes answered one card for this revision")
	yes := cards[len(cards)-1]
	require.Equal(t, "yes", yes.ToolCallID)
	require.NotNil(t, yes.Skill)
	assert.Equal(t, p12305Skill, yes.Skill.Key)
	assert.Equal(t, rev, yes.Skill.Revision)
	assert.Equal(t, []string{"trust"}, yes.Skill.OpenChecks)
	assert.Contains(t, toolResultText(t, provider, "yes"), p12305SkillBody, "the yes loads the instructions")
	records, err := skills.TrustApprovalsFor(root, p12305Skill)
	require.NoError(t, err)
	require.Len(t, records, 1, "the yes approves that version")
	assert.Equal(t, p12305Skill, records[0].Key)
	assert.Equal(t, rev, records[0].Revision)

	// Once the version is approved it loads with no new card.
	approver.approve = false
	p12305Turn(t, al, "p1-skill-version")
	assert.Len(t, approver.requests(), 3, "the approved version loads without another card")
	assert.Contains(t, toolResultText(t, provider, "after-yes"), p12305SkillBody)

	// A person's No to a card and a policy Deny are different outcomes.
	// Exercise the policy reason on the same revision with trust Deny.
	require.NoError(t, al.MutateConfig(func(cfg *config.Config) error { cfg.Sandbox.SkillTrust = "deny"; return nil }))
	p12305Turn(t, al, "p1-skill-version")
	denied := toolResultText(t, provider, "trust-deny")
	assert.Contains(t, denied, `"error":"permission_denied"`)
	assert.Contains(t, denied, `"reason":"skill_load_denied"`, "the trust policy refused the load")
	assert.NotContains(t, denied, p12305SkillBody)
	p12305AssertApprovalRequestsSame(t, cards, approver.requests(), "trust Deny must not create another card")
}

// Keep-green: S-06 and #2300's active God Mode trust-Deny control.
func TestP12305UnapprovedSkillTrustDenyHolds(t *testing.T) {
	for _, mode := range []struct {
		name string
		god  bool
	}{{"auto", false}, {"active_god_mode", true}} {
		t.Run(mode.name, func(t *testing.T) {
			provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{p12305SkillCall("deny")}).WithText("fixture turn settled")
			al, approver, root, _ := p12305SkillLoop(t, provider, true, mode.god, mode.god, "allow", "", "deny")
			p12305Turn(t, al, "p1-skill-deny")
			result := toolResultText(t, provider, "deny")
			assert.Contains(t, result, `"error":"permission_denied"`, "S-06: the tool call was refused")
			assert.Contains(t, result, `"reason":"skill_load_denied"`, "S-06: the trust policy refused the load")
			assert.NotContains(t, result, p12305SkillBody)
			assert.Empty(t, approver.requests())
			records, err := skills.TrustApprovalsFor(root, p12305Skill)
			require.NoError(t, err)
			assert.Empty(t, records)
		})
	}
}

// Row 5 / S-09: replaces the #2300 same-check hypothesis. All four saved-only
// rows are keep-green. The active rows are #2300's new-behaviour controls.
func TestP12305GodModeSkillAndShellFollowActivationRules(t *testing.T) {
	for _, row := range []struct {
		name, global, own, trust string
		active, ask, shell       bool
	}{
		{"saved_only_global_skill_ask_loads", "ask", "", "allow", false, false, false},
		{"saved_only_global_skill_deny_loads", "deny", "", "allow", false, false, false},
		{"saved_only_agent_skill_ask_prompts", "allow", "ask", "allow", false, true, false},
		{"saved_only_agent_bash_ask_prompts", "allow", "", "allow", false, true, true},
		{"active_agent_skill_ask_loads", "allow", "ask", "allow", true, false, false},
		{"active_unapproved_skill_loads", "allow", "", "ask", true, false, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			call, tool := p12305SkillCall("mode"), "Skill"
			if row.shell {
				tool = "bash"
				call = autoToolCall("mode", tool, `{"command":"echo p1-safe-probe"}`)
			}
			provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{call}).WithText("fixture turn settled")
			al, approver, _, _ := p12305SkillLoop(t, provider, false, true, row.active, row.global, row.own, row.trust)
			p12305Turn(t, al, "p1-mode")
			result := toolResultText(t, provider, "mode")
			if row.ask {
				cards := approver.requests()
				require.Len(t, cards, 1, "%s's Ask must not be lifted while God Mode is saved only; result: %s", tool, result)
				assert.Equal(t, tool, cards[0].ToolName)
				if !row.shell {
					require.NotNil(t, cards[0].Skill)
					assert.Equal(t, []string{"permission"}, cards[0].Skill.OpenChecks)
				}
				assert.Contains(t, result, `"error":"permission_denied"`)
				assert.NotContains(t, result, p12305SkillBody)
				return
			}
			assert.Empty(t, approver.requests(), "God Mode skills decision should not ask in this row")
			assert.Contains(t, result, p12305SkillBody)
		})
	}
}

// Package 1, S-07/S-09: distinguish an active override of the agent's Ask
// from the installation's Ask when God Mode was only saved.
func TestP12305BashAskFollowsGodModeActivation(t *testing.T) {
	const callID = "p1-god-bash"
	const command = "echo p1-god-$((20+22))"
	const output = "p1-god-42" // Deliberately absent from the command itself.
	for _, row := range []struct {
		name   string
		active bool
	}{
		{"active_lifts_agent_ask", true},
		{"saved_only_keeps_global_ask", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			withGodModeAvailable(t, row.active)
			provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
				autoToolCall(callID, "bash", `{"command":"`+command+`"}`),
			}).WithText("fixture turn settled")
			al := newAutoTestLoop(t, provider, false, func(cfg *config.Config) {
				cfg.Sandbox.GodMode = true
				cfg.Sandbox.ToolPolicies = map[string]string{"bash": "ask"}
				if row.active {
					cfg.Sandbox.ToolPolicies["bash"] = "allow"
					cfg.Agents.List[0].Tools = &config.AgentToolsCfg{
						Builtin: config.AgentBuiltinToolsCfg{Policies: map[string]config.ToolPolicy{"bash": config.ToolPolicyAsk}},
					}
				}
				offerToolLevels(cfg, "bash")
			})
			require.Equal(t, row.active, GodModeActive(al.GetConfig()), "instrument: God Mode availability differs")
			inst, ok := al.GetRegistry().GetAgent("mia")
			require.True(t, ok)
			policy := inst.LoadToolPolicy()
			require.NotNil(t, policy)
			if row.active {
				require.Equal(t, config.ToolPolicyAllow, policy.GlobalPolicies["bash"])
				require.Equal(t, config.ToolPolicyAsk, policy.Policies["bash"], "instrument: there is a stored agent Ask to lift")
			} else {
				require.Equal(t, config.ToolPolicyAsk, policy.GlobalPolicies["bash"], "instrument: there is a stored global Ask to honor")
				require.NotContains(t, policy.Policies, "bash")
			}
			approver := &autoRecordingApprover{}
			al.SetToolApprover(approver)
			p12305Turn(t, al, "p1-bash-mode")
			result := toolResultText(t, provider, callID)
			if row.active {
				assert.Empty(t, approver.requests(), "active God Mode lifts the agent's own bash Ask")
				assert.Contains(t, result, output, "the real command ran")
				return
			}
			cards := approver.requests()
			require.Len(t, cards, 1, "saved-only God Mode still asks under installation-wide bash Ask")
			assert.Equal(t, callID, cards[0].ToolCallID)
			assert.Equal(t, "bash", cards[0].ToolName)
			assert.Equal(t, command, cards[0].Args["command"])
			assert.Contains(t, result, `"error":"permission_denied"`, "test approver declined this exact call")
			assert.NotContains(t, result, output, "declined command did not run")
		})
	}
}

// Row 3 / S-04: use the installed registry gate and change history, not just
// a mounted directory that happens to be named skills.
func TestP12305AutoInstalledSkillWritePreservesVersion(t *testing.T) {
	const slug = "p1-version-fixture"
	const original = "---\nname: p1-version-fixture\ndescription: Version fixture.\n---\n\nOriginal instructions.\n"
	const revised = "---\nname: p1-version-fixture\ndescription: Version fixture.\n---\n\nRevised instructions.\n"
	withGodModeAvailable(t, false)
	cfg, home := baseLoopDenialTestConfig(t)
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvBuiltinSkills, t.TempDir())
	root := filepath.Join(home, "skills")
	_, err := skills.ApplyChange(root, skills.ChangeRequest{
		Kind: skills.KindCreate, Slug: slug, Content: []byte(original),
		Expect: skills.Expectation{Absent: true}, Actor: skills.ChangeActor{Kind: "person", Tool: "fixture"},
	})
	require.NoError(t, err)
	previous, kind, err := skills.NewestVersion(root, slug)
	require.NoError(t, err)
	require.NotEmpty(t, previous, "instrument: original revision has a real history entry")
	require.Equal(t, string(skills.KindCreate), kind)
	mia := cfg.Agents.List[0]
	mia.Skills = []string{slug}
	cfg.Agents.List[0] = persistSkillGrantFixture(t, home, mia)
	cfg.Sandbox.AutoApprove, cfg.Sandbox.GodMode = true, false
	cfg.Sandbox.SkillTrust = config.SkillTrustAllow
	cfg.Sandbox.SkillPolicies = map[string]string{slug: "allow"}
	cfg.Sandbox.ToolPolicies = config.DefaultConfig().Sandbox.ToolPolicies
	cfg.Sandbox.ToolPolicies["read_file"], cfg.Sandbox.ToolPolicies["write_file"], cfg.Sandbox.ToolPolicies["edit_skill"] = "allow", "ask", "ask"
	offerToolLevels(cfg, "read_file", "write_file", "edit_skill")
	path := filepath.Join(root, slug, "SKILL.md")
	read, err := json.Marshal(map[string]string{"path": path})
	require.NoError(t, err)
	write, err := json.Marshal(map[string]any{"path": path, "content": revised, "overwrite": true})
	require.NoError(t, err)
	provider := testutil.NewScenario().WithToolCall("read_file", string(read)).WithToolCall("write_file", string(write)).WithText("fixture turn settled")
	mb := bus.NewMessageBus()
	t.Cleanup(mb.Close)
	al := mustNewAgentLoop(t, cfg, mb, provider)
	t.Cleanup(al.Close)
	var held []string
	approver := &autoRecordingApprover{approve: true, onRequest: func(PolicyApprovalReq) {
		data, _ := os.ReadFile(path)
		held = append(held, string(data))
	}}
	al.SetToolApprover(approver)
	p12305Turn(t, al, "p1-skill-write")
	require.Contains(t, toolResultText(t, provider, "read_file-0"), "Original instructions.", "instrument: this same turn saw the live revision before editing")
	// #2305 part one S-04: writing into a skill folder follows edit_skill,
	// which asks; Auto cannot settle it. One card, and the earlier version is
	// still on disk before the yes.
	cards := approver.requests()
	require.Len(t, cards, 1, "S-04: one card to write into the skill folder")
	assert.Equal(t, "write_file", cards[0].ToolName)
	assert.Equal(t, []string{original}, held, "the earlier version is still on disk before the yes")
	assert.Contains(t, toolResultText(t, provider, "write_file-0"), "File written:")
	live, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, revised, string(live))
	current, kind, err := skills.NewestVersion(root, slug)
	require.NoError(t, err)
	assert.NotEqual(t, previous, current)
	assert.Equal(t, string(skills.KindEdit), kind)
	history := filepath.Join(skills.SkillHistoryRoot(root), slug)
	manifest, err := os.ReadFile(filepath.Join(history, "versions", previous+".json"))
	require.NoError(t, err, "the previous revision must still exist")
	oldDigest := fmt.Sprintf("%x", sha256.Sum256([]byte(original)))
	assert.Contains(t, string(manifest), oldDigest, "the old manifest must still refer to the original bytes")
	old, err := os.ReadFile(filepath.Join(history, "blobs", oldDigest))
	require.NoError(t, err)
	assert.Equal(t, original, string(old))
}

// Only the SMTP edge is substituted; an actual SendEmailTool builds and
// delivers the request. The fixture never contacts a mailbox or a network.
type p12305Mailbox struct {
	email.Transport
	sent []email.SendRequest
}

func (m *p12305Mailbox) Send(_ context.Context, req email.SendRequest) error {
	m.sent = append(m.sent, req)
	return nil
}

// S-01 / FR-027 runtime audit; S-07 #2300's active own-Ask case, using the
// spec's send_email rather than executing a shell command; #2305 part one §2
// and section 9 number 2: send_email asks in a chat with Auto on and in God
// Mode, and runs in a task with Auto on. Only the SMTP edge is substituted;
// the loop, the permission decisions and the audit log are real.
func TestP12305AskEmailRunsUnderAutoAndGodMode(t *testing.T) {
	const mailArgs = `{"to":["recipient@example.invalid"],"subject":"Fixture","body":"Fixture body"}`
	wantSent := []email.SendRequest{{To: "recipient@example.invalid", Subject: "Fixture", Body: "Fixture body"}}
	for _, row := range []struct {
		name     string
		god      bool
		task     bool
		wantCard int
	}{
		{"chat_auto_asks", false, false, 1},
		{"chat_active_god_mode_asks", true, false, 1},
		{"task_auto_runs", false, true, 0},
	} {
		t.Run(row.name, func(t *testing.T) {
			withGodModeAvailable(t, row.god)
			scenario := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
				autoToolCall("mail", "send_email", mailArgs),
			})
			if row.task {
				scenario = scenario.WithToolCalls([]providers.ToolCall{
					autoToolCall("claim", "goal_claim", `{"status":"met","evidence":"the fixture email was sent"}`),
				})
			}
			provider := scenario.WithText("fixture turn settled")
			al := newAutoTestLoop(t, provider, !row.god, func(cfg *config.Config) {
				if row.task {
					cfg.Agents.List = append(cfg.Agents.List, judgeAgentConfigForTaskTests(t))
				}
				cfg.Sandbox.GodMode = row.god
				cfg.Sandbox.ToolPolicies = config.DefaultConfig().Sandbox.ToolPolicies
				cfg.Sandbox.ToolPolicies["send_email"] = "allow"
				cfg.Agents.List[0].Tools = &config.AgentToolsCfg{Builtin: config.AgentBuiltinToolsCfg{Policies: map[string]config.ToolPolicy{"send_email": config.ToolPolicyAsk}}}
				offerToolLevels(cfg, "send_email")
			})
			inst, ok := al.GetRegistry().GetAgent("mia")
			require.True(t, ok)
			mailbox := &p12305Mailbox{}
			inst.Tools.Unregister("send_email")
			inst.Tools.Register(tools.NewSendEmailTool(tools.EmailTransports{testHarnessWorkspaceMembershipID: mailbox}))
			approver := &autoRecordingApprover{}
			al.SetToolApprover(approver)
			readAudit := swapAuditLogger(t, al)
			if row.task {
				final := p2305RunTaskOnce(t, al, "p2305-email-task", false, "Send the fixture email.")
				require.Equal(t, task.StatusDone, final.Status, "the task finished: %s", final.Result)
			} else {
				p12305Turn(t, al, "p1-mail")
			}
			cards := approver.requests()
			require.Len(t, cards, row.wantCard, "cards for send_email (%s)", row.name)
			rows := readAudit()
			if row.wantCard == 0 {
				require.Equal(t, wantSent, mailbox.sent,
					"real send_email must send exactly one request with the given recipient and message")
				assert.Contains(t, p2305TaskResult(t, provider, "mail"), `"sent":true`)
				got := auditRowsFor(rows, audit.EventToolAutoApproved, "send_email")
				require.Len(t, got, 1, "FR-027: exactly one Auto audit entry for the task-run email")
				details, _ := got[0]["details"].(map[string]any)
				assert.Equal(t, "asks_in_chats", details["class"], "the third class is recorded on the audit row")
				return
			}
			assert.Equal(t, "send_email", cards[0].ToolName)
			assert.Empty(t, mailbox.sent, "a declined card sends nothing")
			assert.Contains(t, toolResultText(t, provider, "mail"), `"error":"permission_denied"`)
			assert.Empty(t, auditRowsFor(rows, audit.EventToolAutoApproved, "send_email"),
				"a prompted call writes no auto-approved row")
		})
	}
}
