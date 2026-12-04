package agent

import (
	"context"
	"reflect"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// ToolSource supplies agent tools from outside the engine. A build registers at
// most one, with RegisterToolSource, before the agent loop starts. Nothing
// happens unless a build calls RegisterToolSource.
//
// The engine registers the source's tools on every agent when the source calls
// refresh, and again after a full reload or a single-agent rebuild. There is no
// initial refresh: a source must call refresh itself once it has its first set
// of tools, even if that set never changes.
//
// A new definition under a name that is already registered takes effect only
// when the registry is rebuilt. Until then, after a single-agent rebuild,
// different agents can hold different definitions of that name.
//
// Tools should be pointers to types with a non-zero size. The engine removes a
// withdrawn tool only when the registry still holds the exact instance the
// source registered, checked and removed under the registry's own lock; a tool
// it cannot compare, or one that something else has since replaced, stays put.
//
// Registration grants no access. A source's tools go through the normal tool
// policy: a name with no policy entry resolves as any uncatalogued tool does,
// to deny. Under God Mode the global layer allows it, as for any other tool,
// while per-agent policy and always-ask still apply. A build that registers a
// source therefore supplies policy entries for its tools. A source
// tool that should be subject to the MCP server assignment check implements
// tools.MCPSource.
type ToolSource interface {
	// Name identifies the source in logs.
	Name() string
	// Start is called once, in its own goroutine, when AgentLoop.Run starts.
	// The source calls refresh whenever its set of tools changes. refresh
	// waits for any MCP reconcile in progress, which can include network
	// connects, and calls Tools: never call it while holding a lock that Tools
	// takes.
	Start(ctx context.Context, refresh func())
	// Tools returns the complete current set. It must not block: it is called
	// with the engine's MCP registration lock held.
	Tools() []tools.Tool
}

var toolSource ToolSource

// RegisterToolSource installs the tool source. Call it once, from a build's main
// package before the agent loop starts. A nil source or a second call panics.
// Nothing happens unless a build calls RegisterToolSource.
func RegisterToolSource(s ToolSource) {
	if s == nil {
		panic("agent: RegisterToolSource called with a nil source")
	}
	if toolSource != nil {
		panic("agent: RegisterToolSource called twice")
	}
	toolSource = s
}

type toolSourceState struct {
	once  sync.Once
	owned map[*tools.ToolRegistry]map[string]tools.Tool // guarded by al.mcp.initMu
}

func (al *AgentLoop) startToolSource(ctx context.Context) {
	if toolSource == nil {
		return
	}
	al.toolSrc.once.Do(func() {
		logger.InfoCF("agent", "Starting tool source", map[string]any{"name": toolSource.Name()})
		go toolSource.Start(ctx, al.refreshToolSource)
	})
}

// refreshToolSource registers tools supplied from outside the engine and removes
// tools the source withdrew. Callers MUST NOT hold al.mu or al.mcp.initMu.
func (al *AgentLoop) refreshToolSource() {
	if toolSource == nil {
		return
	}
	al.mcp.initMu.Lock()
	defer al.mcp.initMu.Unlock()
	if al.mcp.isClosed() {
		return
	}
	list := toolSource.Tools()
	current := make(map[string]struct{}, len(list))
	for _, tool := range list {
		if tool != nil && tool.Name() != "" {
			current[tool.Name()] = struct{}{}
		}
	}
	registry := al.GetRegistry()
	if registry == nil {
		return
	}
	next := make(map[*tools.ToolRegistry]map[string]tools.Tool)
	for _, id := range registry.ListAgentIDs() {
		agent, ok := registry.GetAgent(id)
		if !ok || agent.Tools == nil {
			continue
		}
		reg := agent.Tools
		owned := al.toolSrc.owned[reg]
		for name, mine := range owned {
			if _, listed := current[name]; listed {
				continue
			}
			// Remove only the instance this source registered: something else
			// may have replaced it since, even between a check and a removal.
			reg.UnregisterIf(name, func(got tools.Tool) bool { return sameTool(got, mine) })
		}
		newOwned := make(map[string]tools.Tool)
		for _, tool := range list {
			if tool == nil || tool.Name() == "" {
				continue
			}
			name := tool.Name()
			// GetIncludingHidden, as registerServerTools uses: Get would report
			// a hidden tool whose TTL ran out as absent.
			if got, present := reg.GetIncludingHidden(name); present {
				if mine, ours := owned[name]; ours && sameTool(got, mine) {
					newOwned[name] = mine
				}
				continue
			}
			reg.RegisterMCP(tool)
			if got, present := reg.GetIncludingHidden(name); present && sameTool(got, tool) {
				newOwned[name] = tool
			}
		}
		next[reg] = newOwned
	}
	// Note: a changed definition under an unchanged name applies at the next
	// registry rebuild. Applying it at once would need a replace-in-place
	// registry call.
	al.toolSrc.owned = next
}

// sameTool reports whether a and b are the same pointer instance. Any other
// kind counts as different, so the engine never removes a tool it cannot prove
// it registered.
func sameTool(a, b tools.Tool) bool {
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	return va.Kind() == reflect.Pointer && vb.Kind() == reflect.Pointer &&
		va.Type() == vb.Type() && va.Pointer() == vb.Pointer()
}
