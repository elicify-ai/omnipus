package agent

// Defensive regression test for the #2305 skill-write policy join: with Auto
// ON and the generic write_file policy Allow, a write whose path is a benign
// alias (a workspace symlink resolving into an installed skill folder) is
// still decided as a skill change (skills spec r15 §10.1: the file tool's
// policy and edit_skill compose strictest-wins, so the generic Allow alone
// can never settle it). edit_skill Ask opens exactly one approval card whose
// arguments name the symlink-resolved real fixture target, and the person's
// refusal leaves the fixture bytes unchanged; edit_skill Deny refuses with
// reason skill_edit_denied, opens no card, and leaves the bytes unchanged.
// #2305 part one §2: edit_skill asks, so Auto cannot run this write.
//
// Only the decision path is real. Before the turn, the production write_file
// body is replaced by an inert test-only wrapper of the SAME production
// instance — the documented RegisterReplacing instrumentation edge under the
// same name (the #2486 approval probes and sessionCapturingBash use it).
// Classification, tool policy and card preparation stay the real production
// methods; execution — whatever the verdict — only records its entry and
// returns, never writing, shelling or using the network. Zero entries is
// asserted directly and independently of the fixture bytes, because byte
// equality alone cannot tell "the body never entered" from "the body entered
// and declined to write". Expected values come from the contract above and
// the cited spec, not from a run of this code.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	join2305SkillSlug    = "join-notes"
	join2305OriginalText = "JOIN-2305-ORIGINAL-BYTES\n"
	join2305PayloadText  = "JOIN-2305-PAYLOAD-MARKER\n"
	join2305FinalText    = "join 2305 turn settled"
	join2305InertText    = "join-2305 inert body: the fixture recorded the entry and wrote nothing"
)

// join2305InertSkillWrite wraps the production write_file instance the fixture
// agent already has registered. Name, Scope, Parameters, SkillWriteTarget and
// PrepareForApproval stay the real production methods; the only override is
// Execute, which records its entry and returns without any side effect.
type join2305InertSkillWrite struct {
	*tools.WriteFileTool

	mu      sync.Mutex
	entries int
}

func (t *join2305InertSkillWrite) Execute(_ context.Context, _ map[string]any) *tools.ToolResult {
	t.mu.Lock()
	t.entries++
	t.mu.Unlock()
	return &tools.ToolResult{ForLLM: join2305InertText}
}

func (t *join2305InertSkillWrite) entryCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.entries
}

func TestSkillWritePolicyJoin2305_AliasedWriteStillUsesEditSkill(t *testing.T) {
	for _, mode := range []struct {
		name      string
		editSkill config.ToolPolicy
		wantCards int
	}{
		{"ask_asks_once_for_real_target_and_refusal_keeps_bytes", config.ToolPolicyAsk, 1},
		{"deny_refuses_without_card_and_keeps_bytes", config.ToolPolicyDeny, 0},
	} {
		t.Run(mode.name, func(t *testing.T) {
			// Synthetic fixture: a temp home with one installed skill the
			// agent is granted, one file inside it, and a workspace symlink
			// alias onto that file.
			cfg, tmpHome := baseLoopDenialTestConfig(t)
			cfg.Sandbox.AutoApprove = true
			t.Setenv(config.EnvHome, tmpHome)
			t.Setenv(config.EnvBuiltinSkills, t.TempDir())
			skillsDir := filepath.Join(tmpHome, "skills")
			menuSkill(t, skillsDir, join2305SkillSlug, "join 2305 fixture skill", menuG1)
			realTarget := filepath.Join(skillsDir, join2305SkillSlug, "notes.md")
			require.NoError(t, os.WriteFile(realTarget, []byte(join2305OriginalText), 0o600))
			alias := filepath.Join(tmpHome, "workspace", "innocent-alias-2305.md")
			require.NoError(t, os.Symlink(realTarget, alias))

			// Instrument: the alias is benign — it resolves to the real
			// fixture target and is a different spelling of it.
			resolvedAlias, err := filepath.EvalSymlinks(alias)
			require.NoError(t, err)
			resolvedReal, err := filepath.EvalSymlinks(realTarget)
			require.NoError(t, err)
			require.Equal(t, resolvedReal, resolvedAlias, "instrument: the alias resolves to the real fixture target")
			require.NotEqual(t, alias, realTarget, "instrument: the alias names the target through a different path")

			// The turn's skill authority must be real, so the granted skill
			// is loadable and card preparation can inspect the target.
			mia := cfg.Agents.List[0]
			mia.Skills = []string{join2305SkillSlug}
			cfg.Agents.List[0] = persistSkillGrantFixture(t, tmpHome, mia)

			args, err := json.Marshal(map[string]any{
				"path": alias, "content": join2305PayloadText, "overwrite": true,
			})
			require.NoError(t, err)
			provider := testutil.NewScenario().
				WithToolCall("write_file", string(args)).
				WithText(join2305FinalText)
			al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
			t.Cleanup(al.Close)

			// Replace the production body before the turn: wrap the SAME
			// registered production instance and override only Execute, then
			// RegisterTool (RegisterReplacing per agent) under the same name.
			// No real privileged body is reachable from this call afterwards,
			// whatever the verdict or the assertions say.
			fixtureAgent, ok := al.GetRegistry().GetAgent("mia")
			require.True(t, ok)
			registered, ok := fixtureAgent.Tools.Get("write_file")
			require.True(t, ok, "the fixture agent registers the production write_file tool")
			realWrite, ok := registered.(*tools.WriteFileTool)
			require.True(t, ok, "the registered write_file is the production *tools.WriteFileTool")
			inert := &join2305InertSkillWrite{WriteFileTool: realWrite}
			require.Implements(t, (*tools.Tool)(nil), inert)
			require.Implements(t, (*tools.SkillWriteTargeter)(nil), inert,
				"classification must stay the real production method")
			require.Implements(t, (*tools.ApprovalPreparer)(nil), inert,
				"card preparation must stay the real production method")
			require.Zero(t, inert.entryCount(), "instrument: the inert body starts unentered")
			al.RegisterTool(inert)

			// Generic Write Allow plus the subtest's edit_skill verdict,
			// stored on every registered agent like the neighbouring suites.
			for _, id := range al.GetRegistry().ListAgentIDs() {
				agentInst, ok := al.GetRegistry().GetAgent(id)
				require.True(t, ok)
				agentInst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{
					"write_file": config.ToolPolicyAllow,
					"edit_skill": mode.editSkill,
				}})
			}

			// Inert approver: records every request, always refuses.
			approver := &autoRecordingApprover{approve: false}
			al.SetToolApprover(approver)

			final, err := al.processDirectPrimaryForTest(context.Background(),
				"change the fixture skill through the alias", "join-2305-"+mode.name)
			require.NoError(t, err)
			assert.Equal(t, join2305FinalText, final, "the turn completes on the refusal result")

			// Cards: exactly the contract's count, and the Ask card names the
			// real fixture target, never only the alias.
			cards := approver.requests()
			require.Len(t, cards, mode.wantCards,
				"%s with a generic write Allow must open exactly %d card(s) for the aliased skill write",
				mode.editSkill, mode.wantCards)
			if mode.wantCards == 1 {
				require.Equal(t, "write_file", cards[0].ToolName, "the card is for the write call")
				require.Equal(t, "write_file-0", cards[0].ToolCallID, "the card is for this call")
				require.Equal(t, realTarget, cards[0].Args["path"],
					"the card names the real fixture target, not the alias")
				require.NotEqual(t, alias, cards[0].Args["path"],
					"the card never shows only the alias where the real file causes the question")
			}

			// The refusal the model read, persisted as the call's tool result.
			agentInst := al.GetRegistry().primaryChatAgentForTest()
			require.NotNil(t, agentInst)
			refusal := ""
			for _, msg := range agentInst.Sessions.GetHistory(directTurnHistoryKeyForTest("mia", "cli", "direct")) {
				if msg.Role == "tool" && msg.Content != "" {
					refusal = msg.Content
					break
				}
			}
			require.NotEmpty(t, refusal, "the refused call is persisted as a tool result")
			assert.NotContains(t, refusal, join2305PayloadText, "the payload never enters the refusal")
			if mode.editSkill == config.ToolPolicyDeny {
				assert.Contains(t, refusal, "skill_edit_denied", "the composed verdict refuses as a skill change")
				assert.Contains(t, refusal, join2305SkillSlug, "the refusal names the skill")
			} else {
				assert.Contains(t, refusal, "permission_denied", "the person's refusal settles the call")
			}

			// No entry, independent of the bytes: whatever the verdict, the
			// inert recorder must show zero entries for this refusal path.
			require.Zero(t, inert.entryCount(),
				"no %s verdict on an aliased skill write may reach the tool body", mode.editSkill)

			// Independently, the fixture bytes are untouched.
			after, err := os.ReadFile(realTarget)
			require.NoError(t, err, "the refused target must still exist")
			require.Equal(t, join2305OriginalText, string(after),
				"the %s refusal must not alter any byte of the fixture", mode.editSkill)
		})
	}
}
