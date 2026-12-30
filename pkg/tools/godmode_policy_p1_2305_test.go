package tools

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/stretchr/testify/assert"
)

// #2305 §1/§6, adapted from the #2300 resolver pack. The named connector
// permission may be Allow; the separate card rule still offers no timer.
func TestP12305ConnectorPolicyAndExactActionAreIndependent(t *testing.T) {
	const name = "set_channel_outbound"
	for _, row := range []struct {
		name, global, own, want string
		god                     bool
	}{
		{"explicit_allow_without_god_mode", "allow", "", "allow", false},
		{"stored_ask_without_god_mode", "ask", "", "ask", false},
		{"stored_deny_without_god_mode", "deny", "", "deny", false},
		{"god_lifts_installation_ask", "ask", "", "allow", true},
		{"god_lifts_installation_deny", "deny", "", "allow", true},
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
	assert.True(t, security.IsExactActionTool(name), "an Ask card must still have no timed approval")
}

// Keep-green: #2300's ordinary install-wide Deny lift. It isolates the
// God Mode policy from the connector's historically special treatment.
func TestP12305GodModeLiftsOrdinaryInstallationDeny(t *testing.T) {
	cfg := &ToolPolicyCfg{GodMode: true, GlobalPolicies: map[string]config.ToolPolicy{"write_file": config.ToolPolicyDeny}}
	assert.Equal(t, "allow", ResolveEffectivePolicy(cfg, "write_file"))
}
