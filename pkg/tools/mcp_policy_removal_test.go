package tools

import (
	"maps"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/elicify-ai/omnipus/pkg/config"
)

type mcpRemovalPolicies = map[string]config.ToolPolicy

// verdictAfterMCPRemoval removes server from both maps as the removal does
// and resolves tool for an agent, before and after.
func verdictAfterMCPRemoval(global, agent mcpRemovalPolicies, server string, others []string, tool string) (before, after string) {
	verdict := func(g, a mcpRemovalPolicies) string {
		v, covered := ResolveEffectivePolicyIfCovered(&ToolPolicyCfg{GlobalPolicies: g, Policies: a}, tool)
		if !covered {
			return string(config.ToolPolicyDeny)
		}
		return v
	}
	before = verdict(global, agent)
	global, agent = maps.Clone(global), maps.Clone(agent)
	config.DropMCPServerPolicies(global, server, others)
	config.DropMCPServerPolicies(agent, server, others)
	return before, verdict(global, agent)
}

func mcpRemovalToolName(server, tool string) string {
	return NewMCPTool(&MockMCPManager{}, server, &mcp.Tool{Name: tool}).Name()
}

// TestMCPServerRemoval_OverlappingServersVerdict: the permission check
// answers the same for the tools of a server that stays.
func TestMCPServerRemoval_OverlappingServersVerdict(t *testing.T) {
	const allow, ask, deny = config.ToolPolicyAllow, config.ToolPolicyAsk, config.ToolPolicyDeny
	tests := []struct {
		name          string
		global, agent mcpRemovalPolicies
		remove, stays string
		tool          string
		want          config.ToolPolicy
	}{
		{
			name: "google removed, ask", global: mcpRemovalPolicies{"mcp_google_*": ask}, agent: mcpRemovalPolicies{"mcp_google_drive_*": allow},
			remove: "google", stays: "google_drive", tool: "upload", want: ask,
		},
		{
			name: "google removed, deny", global: mcpRemovalPolicies{"mcp_google_*": deny}, agent: mcpRemovalPolicies{"mcp_google_drive_*": allow},
			remove: "google", stays: "google_drive", tool: "upload", want: deny,
		},
		{
			name: "google_drive removed, ask", global: mcpRemovalPolicies{"mcp_google_*": allow, "mcp_google_drive_*": ask},
			remove: "google_drive", stays: "google", tool: "drive_upload", want: ask,
		},
		{
			name: "google removed, allow", global: mcpRemovalPolicies{"mcp_google_*": allow}, agent: nil,
			remove: "google", stays: "google_drive", tool: "upload", want: allow,
		},
		{
			name: "display name stays", global: mcpRemovalPolicies{"mcp_google_*": ask}, agent: mcpRemovalPolicies{"mcp_google_drive_*": allow},
			remove: "Google", stays: "Google Drive", tool: "upload", want: ask,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before, after := verdictAfterMCPRemoval(tt.global, tt.agent, tt.remove, []string{tt.stays}, mcpRemovalToolName(tt.stays, tt.tool))
			if before != string(tt.want) || after != string(tt.want) {
				t.Fatalf("verdict before = %q, after = %q, want %q both times", before, after, tt.want)
			}
		})
	}
}

// TestMCPServerRemoval_OverlappingServersEveryValue tries every value of the
// entries that can decide for the tools of google, google_drive and mail, in
// both layers and both orders. The servers that stay keep their verdicts.
// Only an allow for a part of google's names may go, which is never looser.
func TestMCPServerRemoval_OverlappingServersEveryValue(t *testing.T) {
	rank := map[string]int{"deny": 0, "ask": 1, "allow": 2}
	values := []config.ToolPolicy{"", config.ToolPolicyDeny, config.ToolPolicyAsk, config.ToolPolicyAllow}
	keys := []string{"mcp_*", "mcp_google_*", "mcp_google_drive_*", "mcp_google_drive_upload"}
	combinations := len(values) * len(values) * len(values) * len(values)
	layers := make([]mcpRemovalPolicies, 0, combinations)
	for n := range combinations {
		layer := mcpRemovalPolicies{"mcp_mail_*": config.ToolPolicyAsk}
		for _, key := range keys {
			if v := values[n%len(values)]; v != "" {
				layer[key] = v
			}
			n /= len(values)
		}
		layers = append(layers, layer)
	}
	partAllowed := func(layer mcpRemovalPolicies) bool {
		return layer["mcp_google_drive_*"] == config.ToolPolicyAllow || layer["mcp_google_drive_upload"] == config.ToolPolicyAllow
	}
	for _, tt := range []struct {
		remove, stays string
		tools         []string
	}{
		{"google", "google_drive", []string{"upload", "list"}},
		{"google_drive", "google", []string{"drive_upload", "drive_list", "list"}},
	} {
		t.Run(tt.remove+" removed", func(t *testing.T) {
			names := []string{mcpRemovalToolName("mail", "list")}
			for _, tool := range tt.tools {
				names = append(names, mcpRemovalToolName(tt.stays, tool))
			}
			for _, global := range layers {
				for _, agent := range layers {
					for _, name := range names {
						before, after := verdictAfterMCPRemoval(global, agent, tt.remove, []string{tt.stays, "mail"}, name)
						if after == before {
							continue
						}
						if tt.remove == "google" || rank[after] > rank[before] || (!partAllowed(global) && !partAllowed(agent)) {
							t.Fatalf("global %v, agent %v: %s goes from %s to %s", global, agent, name, before, after)
						}
					}
				}
			}
			for _, layer := range layers {
				left := maps.Clone(layer)
				config.DropMCPServerPolicies(left, tt.remove, []string{tt.stays, "mail"})
				config.DropMCPServerPolicies(left, tt.stays, []string{"mail"})
				want := maps.Clone(layer)
				maps.DeleteFunc(want, func(key string, _ config.ToolPolicy) bool { return key != "mcp_*" && key != "mcp_mail_*" })
				if !maps.Equal(left, want) {
					t.Fatalf("both removed from %v: left %v, want %v", layer, left, want)
				}
			}
		})
	}
}

// TestMCPServerRemoval_OverlappingServersLongNames: the verdict also holds
// for a server that stays and whose name is cut in its tools' names.
func TestMCPServerRemoval_OverlappingServersLongNames(t *testing.T) {
	for _, length := range []int{50, 51, 52, 58, 64, 80} {
		stays := "google_" + strings.Repeat("d", length-len("google_"))
		for _, tool := range []string{"x", "a_tool_with_a_longer_name"} {
			before, after := verdictAfterMCPRemoval(mcpRemovalPolicies{"mcp_google_*": config.ToolPolicyAllow},
				nil, "google", []string{stays}, mcpRemovalToolName(stays, tool))
			// A lost entry would answer deny.
			if before != "allow" || after != "allow" {
				t.Errorf("name of %d characters, tool %s: before = %q, after = %q, want allow both times", length, tool, before, after)
			}
		}
	}
}
