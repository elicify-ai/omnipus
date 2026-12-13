package agent

import (
	"context"
	"fmt"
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
// policy: a name with no exact or wildcard policy entry resolves as any
// uncatalogued tool does, to deny, unless the build registered a default
// layer (tools.RegisterPolicyDefaults), which may answer ask or deny for the
// names this source registered and nothing else holds; a wildcard entry such
// as mcp_* applies
// to a source tool named under it as it does to an MCP tool. Under God Mode
// the global layer allows it, as for any other tool, while per-agent policy
// and always-ask still apply. A build that registers a source therefore
// supplies policy entries for its tools. The tool policy write path accepts
// keys only for catalogued names and for names with the mcp_ prefix, so name
// source tools mcp_<id>_<tool>, with <id> one of AssignableIDs, and implement
// tools.MCPSource with <id> as the server: the policy keys can then be
// written, and the MCP server assignment check applies to the tools. A
// source tool's server id must not be a configured MCP server's name: that
// server's assignment binding and policy keys would cover the source's tools
// too, and removing the server also removes a source *tools.MCPTool that
// carries its server id and shares a name with one of that server's tools.
//
// A tool whose name is reserved (the system. prefix) or belongs to the
// builtin catalog is refused, as an MCP tool with that name is, and the
// refusal is logged once, not on every refresh.
//
// After a full reload the source's tools are registered again once the MCP
// reconcile pass has finished, which can include MCP connect timeouts. Until
// then the rebuilt registries do not hold them. A single-agent rebuild
// (UpsertAgentFast) clears the tool-source names for every agent, so other
// agents' source tools resolve to deny (fail closed) until the next successful
// refresh completes. That refresh normally runs immediately after the rebuild
// publishes; if Tools panics, the deny lasts until a later refresh succeeds.
// No stored policy entry is affected.
//
// A panic in Start, Tools or AssignableIDs is recovered and logged. A panic in
// Start ends the source's goroutine. A panic in Tools skips that refresh and
// leaves the registries as they were. A panic in AssignableIDs counts as no
// assignable ids. A tool whose Name panics is logged and left off every
// agent, and withdrawn if the source had registered it.
// If registering a tool panics on one agent, the policy default for that
// name is withheld on every agent until the next refresh.
type ToolSource interface {
	// Name identifies the source in logs.
	Name() string
	// Start is called once per AgentLoop, in its own goroutine, when that
	// loop's Run starts; a process with two loops calls it twice. The source
	// calls refresh whenever its set of tools changes. refresh calls Tools
	// first, then waits for any MCP reconcile in progress, which can include
	// network connects: never call refresh while holding a lock that Tools
	// takes.
	Start(ctx context.Context, refresh func())
	// Tools returns the complete current set. The engine calls it inside a
	// serialised refresh but with no other engine lock held, so a Tools that
	// blocks stalls every later refresh, including the one a reload or a
	// single-agent rebuild ends with; it never holds up Close or an MCP
	// reconcile. Tools must never call refresh, or wait on anything that does:
	// that deadlocks the refresh. A reload or a rebuild calls it whether or not
	// Start has run, and the binding writers call it too, possibly at the same
	// time, so it must be cheap and safe for concurrent use at any time after
	// RegisterToolSource.
	Tools() []tools.Tool
	// AssignableIDs returns the ids an agent's MCP server binding may name in
	// addition to the configured MCP servers. The binding writers call it when
	// they check a new binding. It must not block, must be safe for concurrent
	// use at any time after RegisterToolSource, and must not return an id that
	// names a configured MCP server: the source keeps its ids apart from those.
	// While a source is registered, a writer also keeps an id the agent is
	// already bound to when it is missing right now, such as one the source
	// cannot reach; with no source registered it refuses one as before.
	AssignableIDs() []string
}

var toolSource ToolSource

// RegisterToolSource installs the tool source. Call it once, from a build's main
// package before the agent loop starts. A nil source or a second call panics.
// Nothing happens unless a build calls RegisterToolSource.
func RegisterToolSource(s ToolSource) {
	if isNilToolSource(s) {
		panic("agent: RegisterToolSource called with a nil source")
	}
	if toolSource != nil {
		panic("agent: RegisterToolSource called twice")
	}
	toolSource = s
}

// isNilToolSource reports whether s is nil, including a typed nil such as a
// nil pointer of a type that implements ToolSource.
func isNilToolSource(s ToolSource) bool {
	if s == nil {
		return true
	}
	v := reflect.ValueOf(s)
	switch v.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan, reflect.Interface:
		return v.IsNil()
	}
	return false
}

type toolSourceState struct {
	once sync.Once
	// refreshMu serialises refreshes, so a list fetched earlier never
	// overwrites a newer one. It is taken before al.mcp.initMu, and Tools runs
	// under it but never under al.mcp.initMu.
	refreshMu sync.Mutex
	owned     map[*tools.ToolRegistry]map[string]tools.Tool // guarded by al.mcp.initMu
	// refused holds the listed names that are refused for the name itself
	// (reserved or a builtin), so each is logged once. Guarded by al.mcp.initMu.
	refused map[string]struct{}
	// namesRegistry is the *AgentRegistry the published tool-source names
	// (tools.SetToolSourceNames) were computed from. Guarded by al.mcp.initMu.
	// reconcileLocked and registerLiveMCPTools clear the names before any MCP
	// tool registration when their captured registry is not this one, so a stale
	// name set never covers a tool another MCP server registered first.
	namesRegistry *AgentRegistry
}

// ToolSourceRegistered reports whether a build registered a tool source.
func ToolSourceRegistered() bool { return toolSource != nil }

// ToolSourceAssignableIDs returns the registered tool source's AssignableIDs,
// or nil when no source is registered. A panic in AssignableIDs is recovered,
// logged, and counts as no ids.
func ToolSourceAssignableIDs() (ids []string) {
	s := toolSource
	if s == nil {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			logger.ErrorCF("agent", "Tool source panicked in AssignableIDs; no ids assignable",
				map[string]any{"name": toolSourceName(s), "panic_type": fmt.Sprintf("%T", r)})
			ids = nil
		}
	}()
	return s.AssignableIDs()
}

// ToolSourceTools returns the registered tool source's current tools, or nil
// when no source is registered or Tools panicked.
func ToolSourceTools() []tools.Tool {
	s := toolSource
	if s == nil {
		return nil
	}
	list, _ := toolSourceTools(s)
	return list
}

// toolSourceName returns the source's name for logs; a panic in Name yields
// a placeholder.
func toolSourceName(s ToolSource) (name string) {
	defer func() {
		if recover() != nil {
			name = "(name unavailable)"
		}
	}()
	return s.Name()
}

// toolSourceToolName returns the name of the tool at index i of s's list, or
// "" for a nil tool or a Name that panics, which is logged with the source's
// name and the index. The engine reads each name once per refresh for its own
// bookkeeping; RegisterMCP reads it again, and registerSourceTool recovers a
// panic there too.
func toolSourceToolName(s ToolSource, i int, tool tools.Tool) (name string) {
	if tool == nil {
		return ""
	}
	defer func() {
		if r := recover(); r != nil {
			logger.ErrorCF("agent", "Tool source tool panicked in Name; skipped",
				map[string]any{"source": toolSourceName(s), "index": i, "panic_type": fmt.Sprintf("%T", r)})
			name = ""
		}
	}()
	return tool.Name()
}

// registerSourceTool registers tool on reg and returns the value of a panic
// from inside RegisterMCP, or nil. RegisterMCP reads the tool's Name again and,
// after inserting it, calls the optional setters the tool implements, so a
// panic can come before or after the insert. The registry's lock is released
// by RegisterMCP's own deferred unlock as the panic unwinds.
func registerSourceTool(reg *tools.ToolRegistry, tool tools.Tool) (panicked any) {
	defer func() { panicked = recover() }()
	reg.RegisterMCP(tool)
	return nil
}

// toolSourceTools calls Tools; ok is false when it panicked.
func toolSourceTools(s ToolSource) (list []tools.Tool, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			logger.ErrorCF("agent", "Tool source panicked in Tools; refresh skipped",
				map[string]any{"name": toolSourceName(s), "panic_type": fmt.Sprintf("%T", r)})
			list, ok = nil, false
		}
	}()
	return s.Tools(), true
}

func (al *AgentLoop) startToolSource(ctx context.Context) {
	s := toolSource
	if s == nil {
		return
	}
	al.toolSrc.once.Do(func() {
		name := toolSourceName(s)
		logger.InfoCF("agent", "Starting tool source", map[string]any{"name": name})
		go func() {
			defer func() {
				if r := recover(); r != nil {
					logger.ErrorCF("agent", "Tool source panicked in Start; it no longer refreshes",
						map[string]any{"name": name, "panic_type": fmt.Sprintf("%T", r)})
				}
			}()
			s.Start(ctx, al.refreshToolSource)
		}()
	})
}

// refreshToolSource registers tools supplied from outside the engine and removes
// tools the source withdrew. Callers MUST NOT hold al.mu, al.mcp.initMu or
// al.toolSrc.refreshMu. Tools is called before the MCP registration lock is
// taken, so a slow or blocked source never holds up Close or an MCP
// reconcile.
func (al *AgentLoop) refreshToolSource() {
	s := toolSource
	if s == nil {
		return
	}
	al.toolSrc.refreshMu.Lock()
	defer al.toolSrc.refreshMu.Unlock()
	if al.mcp.isClosed() {
		return
	}
	list, ok := toolSourceTools(s)
	if !ok {
		return
	}
	al.mcp.initMu.Lock()
	defer al.mcp.initMu.Unlock()
	if al.mcp.isClosed() {
		return
	}
	// The engine reads each name once here, with recovery, so a tool whose Name
	// panics is skipped instead of taking down the refresh or the reload that
	// runs it. RegisterMCP reads it again; see registerSourceTool.
	names := make([]string, len(list))
	current := make(map[string]struct{}, len(list))
	for i, tool := range list {
		names[i] = toolSourceToolName(s, i, tool)
		if names[i] != "" {
			current[names[i]] = struct{}{}
		}
	}
	registry := al.GetRegistry()
	if registry == nil {
		return
	}
	_, builtins := al.mcp.centralRegistries()
	refused := make(map[string]struct{})
	for name := range al.toolSrc.refused {
		if _, listed := current[name]; listed {
			refused[name] = struct{}{}
		}
	}
	// withdraw removes a name this source holds on reg, for a name refused only
	// now (the builtin catalog was wired after an earlier refresh).
	withdraw := func(reg *tools.ToolRegistry, owned map[string]tools.Tool, name string) {
		if mine, ours := owned[name]; ours {
			reg.UnregisterIf(name, func(got tools.Tool) bool { return sameTool(got, mine) })
		}
	}
	refuse := func(name, reason string) {
		refused[name] = struct{}{}
		if _, logged := al.toolSrc.refused[name]; !logged {
			logger.WarnCF("agent", "Tool source tool refused",
				map[string]any{"name": name, "reason": reason})
		}
	}
	registerPanics := make(map[int]struct{})
	next := make(map[*tools.ToolRegistry]map[string]tools.Tool)
	// held excludes names that another tool holds or could claim after a
	// registration panic.
	held := make(map[string]struct{})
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
		for i, tool := range list {
			name := names[i]
			if name == "" {
				continue
			}
			if _, no := refused[name]; no {
				withdraw(reg, owned, name)
				continue
			}
			if builtins != nil {
				if err := builtins.ValidateMCPName(name); err != nil {
					withdraw(reg, owned, name)
					refuse(name, err.Error())
					continue
				}
			}
			// GetIncludingHidden, as registerServerTools uses. With Get, a
			// hidden tool whose TTL ran out would look absent, and RegisterMCP
			// would then refuse the name and log a warning on every refresh.
			if got, present := reg.GetIncludingHidden(name); present {
				if mine, ours := owned[name]; ours && sameTool(got, mine) {
					newOwned[name] = mine
				} else {
					held[name] = struct{}{}
				}
				continue
			}
			if p := registerSourceTool(reg, tool); p != nil {
				// The panic may have come after the insert, from a setter: withdraw
				// that instance, so a tool skipped for this refresh is never left
				// registered and untracked. Logged once per refresh.
				reg.UnregisterIf(name, func(got tools.Tool) bool { return sameTool(got, tool) })
				// A later claimant on this agent could inherit an ask from
				// the shared layer, whose only answers are ask and deny.
				held[name] = struct{}{}
				if _, logged := registerPanics[i]; !logged {
					registerPanics[i] = struct{}{}
					logger.ErrorCF("agent", "Tool source tool panicked while being registered; skipped",
						map[string]any{"source": toolSourceName(s), "index": i, "panic_type": fmt.Sprintf("%T", p), "default_withheld": true})
				}
				continue
			}
			got, present := reg.GetIncludingHidden(name)
			switch {
			case present && sameTool(got, tool):
				newOwned[name] = tool
			case !present:
				// RegisterMCP refuses an absent name only for the name itself.
				refuse(name, "reserved tool name")
			default:
				held[name] = struct{}{}
			}
		}
		next[reg] = newOwned
	}
	// Note: a changed definition under an unchanged name applies at the next
	// registry rebuild. Applying it at once would need a replace-in-place
	// registry call.
	al.toolSrc.owned = next
	al.toolSrc.refused = refused
	tools.SetToolSourceNames(ownedNames(next, held))
	al.toolSrc.namesRegistry = registry
}

// clearStaleToolSourceNames clears published names when the captured registry
// receiving MCP tools differs from the one those names came from. A rebuild
// can replace the live registry independently. Callers MUST hold al.mcp.initMu.
func (al *AgentLoop) clearStaleToolSourceNames(registry *AgentRegistry) {
	if al.toolSrc.namesRegistry == nil {
		return // nothing recorded (open build, or before the first refresh)
	}
	if registry != al.toolSrc.namesRegistry {
		tools.SetToolSourceNames(nil)
		al.toolSrc.namesRegistry = nil
	}
}

// ownedNames returns the names this source registered on some agent, excluding
// names held by another tool or whose registration panicked on any agent.
func ownedNames(owned map[*tools.ToolRegistry]map[string]tools.Tool, held map[string]struct{}) []string {
	seen := make(map[string]struct{})
	var names []string
	for _, byName := range owned {
		for name := range byName {
			if _, other := held[name]; other {
				continue
			}
			if _, dup := seen[name]; !dup {
				seen[name] = struct{}{}
				names = append(names, name)
			}
		}
	}
	return names
}

// sameTool reports whether a and b are the same pointer instance. Any other
// kind counts as different, so the engine never removes a tool it cannot prove
// it registered.
func sameTool(a, b tools.Tool) bool {
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	return va.Kind() == reflect.Pointer && vb.Kind() == reflect.Pointer &&
		va.Type() == vb.Type() && va.Pointer() == vb.Pointer()
}
