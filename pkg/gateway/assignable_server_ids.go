package gateway

import (
	"fmt"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// The registered tool source's ids and tools, read through variables so tests
// can stand in for a source; pkg/agent allows one registration per process.
var (
	toolSourceRegistered    = agent.ToolSourceRegistered
	toolSourceAssignableIDs = agent.ToolSourceAssignableIDs
	toolSourceTools         = agent.ToolSourceTools
)

// assignableServerIDs returns the ids an agent's MCP server binding may name:
// the configured MCP servers plus the ids a registered tool source makes
// assignable. In a build that registers no tool source it is exactly the
// configured MCP server ids. configured is a snapshot of the configured
// servers taken under the agent loop's read lock (AgentLoop.MCPServersSnapshot),
// the same accessor the system agent's inventory uses.
func assignableServerIDs(configured map[string]config.MCPServerConfig) map[string]struct{} {
	ids := make(map[string]struct{}, len(configured))
	for id := range configured {
		ids[id] = struct{}{}
	}
	for _, id := range toolSourceAssignableIDs() {
		if id != "" {
			ids[id] = struct{}{}
		}
	}
	return ids
}

// mcpBindingIDAllowed reports whether a binding may name id: the id is
// assignable now, or, while a tool source is registered, the agent's existing
// bindings already name it. So with a source, a binding to an id that is
// missing right now, such as one the source cannot reach, survives a re-save;
// with no source registered a binding to an unconfigured id is refused as
// before.
func mcpBindingIDAllowed(id string, assignable map[string]struct{}, existing []config.AgentMCPServerBinding) bool {
	if _, ok := assignable[id]; ok {
		return true
	}
	if !toolSourceRegistered() {
		return false
	}
	for _, b := range existing {
		if b.ID == id {
			return true
		}
	}
	return false
}

// mcpServerNotAssignableError refuses a binding to an id that is neither
// assignable nor already bound on the agent.
type mcpServerNotAssignableError struct{ id string }

func (e mcpServerNotAssignableError) Error() string {
	return fmt.Sprintf("MCP server %q is not configured", e.id)
}
