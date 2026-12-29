//go:build !windows

package tools

// Carryover of T-BC-9a and T-BC-9c from p8_blind_preflight_test.go (order 15,
// condition 4): the rules-refuse-first and protected-app demands are not about
// the internet and stay here after the old combined-card file goes.
// The human decision is the only fake; rules, the guard and Execute remain real.
import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/stretchr/testify/require"
)

type p8Human struct {
	requests []map[string]any
	approve  bool
	reason   string
	duration time.Duration
}

func (h *p8Human) RequestShellApproval(_ context.Context, _, _, _, _, _ string, args map[string]any) (bool, string, time.Duration) {
	h.requests = append(h.requests, args)
	return h.approve, h.reason, h.duration
}

func p8BlindFixture(t *testing.T, duration time.Duration) (*ExecTool, context.Context, *p8Human) {
	t.Helper()
	tool, ctx, _, _ := permTestFixture(t, ShellModeAuto, true)
	human := &p8Human{approve: true, duration: duration}
	tool.approvalRequester = human
	return tool, WithToolCallID(ctx, "p8-call"), human
}

func p8RulesNoFileOrCommandGrant(t *testing.T, tool *ExecTool, command string) {
	t.Helper()
	store := tool.approvalGrants
	require.Empty(t, store.AllPathGrants(), "an unreadable command can never create a file grant")
	require.False(t, store.IsAllowed("session-1", "agent-1", "bash", map[string]any{"command": command}))
	resolved, err := shellrule.ResolveBinary("ls", os.Getenv("PATH"))
	require.NoError(t, err)
	require.False(t, store.IsPrefixAllowed("session-1", "agent-1", "bash", resolved, []string{"-la"}, false))
}

func TestP8BlindRulesRefusalBeforeCard_TBC9a(t *testing.T) {
	for _, action := range []shellrule.Action{shellrule.ActionDeny, shellrule.ActionAsk} {
		t.Run("T-BC-9a_D3_"+string(action)+"_refuses_before_blind_card", func(t *testing.T) {
			tool, ctx, human := p8BlindFixture(t, time.Hour)
			human.approve = false
			binary, err := shellrule.ResolveBinary("ls", os.Getenv("PATH"))
			require.NoError(t, err)
			tool.commandRules = []shellrule.Rule{{Action: action, Binary: binary}}
			command := `ls "$OMNIPUS_ENV_PREFIX"`
			_, refused := tool.enforceShellPermissionMode(ctx, command)
			require.NotNil(t, refused)
			require.True(t, refused.IsError)
			for _, request := range human.requests {
				require.NotEqual(t, "blind_preflight", request["adr092_kind"])
			}
			if action == shellrule.ActionDeny {
				require.Empty(t, human.requests)
			} else {
				require.Len(t, human.requests, 1)
			}
			p8RulesNoFileOrCommandGrant(t, tool, command)
		})
	}
	t.Run("T-BC-9a_effective_tool_Deny_excludes_execution_before_card", func(t *testing.T) {
		tool, _, human := p8BlindFixture(t, time.Hour)
		// Tool Deny is the real upstream catalog gate, not a fake shell mode.
		filtered, policies := FilterToolsByPolicy([]Tool{tool}, "custom", &ToolPolicyCfg{
			GlobalPolicies: map[string]config.ToolPolicy{"bash": config.ToolPolicyDeny},
			Policies:       map[string]config.ToolPolicy{"bash": config.ToolPolicyAllow},
		})
		require.Empty(t, filtered, "an effective Deny must make this tool unreachable")
		require.NotContains(t, policies, "bash")
		require.Empty(t, human.requests)
		p8RulesNoFileOrCommandGrant(t, tool, `ls "$OMNIPUS_ENV_PREFIX"`)
	})
}

func TestP8BlindProtectedAppRefusalPrecedesCard_TBC9c(t *testing.T) {
	t.Run("T-BC-9c_protected_app_refusal_precedes_any_timed_card", func(t *testing.T) {
		tool, ctx, human := p8BlindFixture(t, time.Hour)
		protected := filepath.Join(os.Getenv("OMNIPUS_HOME"), "credentials.json")
		require.NoError(t, os.WriteFile(protected, []byte("unchanged"), 0600))
		command := `printf '%s' "$X" > ` + protected
		result := tool.Execute(ctx, map[string]any{"command": command})
		require.True(t, result.IsError)
		require.Contains(t, strings.ToLower(result.ForLLM), "protected")
		contents, err := os.ReadFile(protected)
		require.NoError(t, err)
		require.Equal(t, "unchanged", string(contents))
		require.Empty(t, human.requests, "§5.2: the blind card must follow the protected-file app gate, not precede it")
		p8RulesNoFileOrCommandGrant(t, tool, command)
	})
}
