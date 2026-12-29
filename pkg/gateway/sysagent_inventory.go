package gateway

import (
	"fmt"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/logger"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// sysagentAgentConfigInventory snapshots installed skills and live connector
// inventory for create_agent/update_agent. Called before agentstore locks.
func sysagentAgentConfigInventory(rc *runContextWithOptions) systools.AgentConfigInventory {
	inv := systools.AgentConfigInventory{
		SkillsListed:  true,
		Skills:        map[string]struct{}{},
		ConfiguredMCP: map[string]struct{}{},
		LiveMCPTools:  map[string]map[string]struct{}{},
	}
	workspace := ""
	if rc.agentLoop != nil {
		if cfg := rc.agentLoop.GetConfig(); cfg != nil {
			workspace = cfg.Agents.Defaults.Home
		}
		for id := range rc.agentLoop.MCPServersSnapshot() {
			inv.ConfiguredMCP[id] = struct{}{}
		}
	}
	addToolSourceInventory(&inv)
	if rc.centralMCPReg != nil {
		for _, entry := range rc.centralMCPReg.Describe() {
			live := inv.LiveMCPTools[entry.ServerID]
			if live == nil {
				live = map[string]struct{}{}
				inv.LiveMCPTools[entry.ServerID] = live
			}
			live[entry.Name] = struct{}{}
			if tool, ok := rc.centralMCPReg.Get(entry.Name); ok {
				for _, name := range systools.CollectLiveMCPNames(tool) {
					live[name] = struct{}{}
				}
			}
		}
	}
	for _, id := range agent.InstalledSkillIDs(workspace) {
		inv.Skills[id] = struct{}{}
	}
	return inv
}

// sysagentToolCatalog reads existing metadata without constructing new tools
// or executing them. Resolve the registries at call time so MCP reconnects
// and the boot-time builtin registry replacement are reflected immediately.
func sysagentToolCatalog(rc *runContextWithOptions) []tools.Tool {
	if rc == nil || rc.centralBuiltinReg == nil {
		return nil
	}
	catalog := rc.centralBuiltinReg.All()
	if len(catalog) == 0 {
		return nil
	}
	if rc.centralMCPReg != nil {
		catalog = append(catalog, rc.centralMCPReg.All()...)
	}
	return catalog
}

func sysagentAgentIsLive(rc *runContextWithOptions, id string) bool {
	if rc.agentLoop == nil {
		return false
	}
	reg := rc.agentLoop.GetRegistry()
	if reg == nil {
		return false
	}
	inst, ok := reg.GetAgent(id)
	return ok && inst != nil
}

func sysagentAgentActiveRevision(agentLoop *agent.AgentLoop, homePath, id string) string {
	if agentLoop == nil {
		return ""
	}
	registry := agentLoop.GetRegistry()
	if registry == nil {
		return ""
	}
	instance, ok := registry.GetAgent(id)
	if !ok || instance == nil {
		return ""
	}
	state, err := agentstore.New(homePath).ReadState(id)
	if err != nil {
		return ""
	}
	if !instance.MatchesSourceConfig(state.Agent) {
		return ""
	}
	return state.Revision
}

// addToolSourceInventory adds the ids a registered tool source makes assignable,
// and each id's live tools (source tools whose MCPSource server is that id), so
// create_agent and update_agent accept and check bindings to them.
func addToolSourceInventory(inv *systools.AgentConfigInventory) {
	if !toolSourceRegistered() {
		return
	}
	inv.KeepUnverifiedBindings = true
	ids := toolSourceAssignableIDs()
	if len(ids) == 0 {
		return
	}
	// An id that names a configured MCP server is not the source's: ToolSource
	// forbids returning one, and skipping it here keeps a source from adding
	// live tools to that server even if it does.
	own := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if _, configured := inv.ConfiguredMCP[id]; id == "" || configured {
			continue
		}
		own[id] = struct{}{}
	}
	for id := range own {
		inv.ConfiguredMCP[id] = struct{}{}
	}
	for i, tool := range toolSourceTools() {
		server, names, ok := sourceToolLiveNames(i, tool)
		// Only the source's own ids: a source tool cannot add live tools to a
		// configured MCP server.
		if _, mine := own[server]; !ok || !mine {
			continue
		}
		live := inv.LiveMCPTools[server]
		if live == nil {
			live = map[string]struct{}{}
			inv.LiveMCPTools[server] = live
		}
		for _, name := range names {
			live[name] = struct{}{}
		}
	}
}

// sourceToolLiveNames returns a source tool's MCP server and its live names.
// ok is false for a tool that is not an MCPSource, or whose MCPSource or Name
// panics, so a faulty source tool cannot break create_agent or update_agent.
// A panic is logged with the tool's index in the source's list, its type and
// the panic value's type; the panic text is left out, since it is the source's
// data and may carry anything the source held.
func sourceToolLiveNames(index int, tool tools.Tool) (server string, names []string, ok bool) {
	defer func() {
		if p := recover(); p != nil {
			logger.WarnCF("gateway", "Tool source tool skipped in the system agent's inventory: it panicked",
				map[string]any{"index": index, "type": fmt.Sprintf("%T", tool), "panic_type": fmt.Sprintf("%T", p)})
			server, names, ok = "", nil, false
		}
	}()
	src, isMCP := tool.(tools.MCPSource)
	if !isMCP {
		return "", nil, false
	}
	server, _ = src.MCPSource()
	return server, systools.CollectLiveMCPNames(tool), true
}
