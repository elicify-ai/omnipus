package tools

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/stretchr/testify/assert"
)

// #2305 part one §2/§3: set_channel_outbound stays exactly as in the release.
// It always asks, Allow can't be stored for it, and it is not on the God Mode
// list: God Mode does not lift its stored ask or deny. The card rule still
// offers no timer.
func TestP12305ConnectorPolicyAndExactActionAreIndependent(t *testing.T) {
	const name = "set_channel_outbound"
	for _, row := range []struct {
		name, global, own, want string
		god                     bool
	}{
		{"explicit_allow_without_god_mode", "allow", "", "ask", false},
		{"stored_ask_without_god_mode", "ask", "", "ask", false},
		{"stored_deny_without_god_mode", "deny", "", "deny", false},
		{"god_holds_explicit_allow", "allow", "", "ask", true},
		{"god_holds_installation_ask", "ask", "", "ask", true},
		{"god_holds_installation_deny", "deny", "", "deny", true},
		{"god_holds_agent_deny", "allow", "deny", "deny", true},
	} {
		t.Run(row.name, func(t *testing.T) {
			cfg := &ToolPolicyCfg{GodMode: row.god, GlobalPolicies: map[string]config.ToolPolicy{name: config.ToolPolicy(row.global)}}
			if row.own != "" {
				cfg.Policies = map[string]config.ToolPolicy{name: config.ToolPolicy(row.own)}
			}
			assert.Equal(t, row.want, ResolveEffectivePolicy(cfg, name))
		})
	}
	assert.False(t, security.IsExactActionTool(name), "set_channel_outbound always asks and Allow can't be stored; it is not an exact-action tool")
}

// Keep-green: #2300's ordinary install-wide Deny lift. It isolates the
// God Mode policy from the connector's historically special treatment.
func TestP12305GodModeLiftsOrdinaryInstallationDeny(t *testing.T) {
	cfg := &ToolPolicyCfg{GodMode: true, GlobalPolicies: map[string]config.ToolPolicy{"write_file": config.ToolPolicyDeny}}
	assert.Equal(t, "allow", ResolveEffectivePolicy(cfg, "write_file"))
}
