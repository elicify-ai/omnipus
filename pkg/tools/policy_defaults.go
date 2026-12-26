package tools

import (
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// PolicyDefaults answers a tool's policy when no stored entry matches it.
// It must be fast, pure, and deterministic. Return ok=false for no answer.
type PolicyDefaults func(toolName string) (policy config.ToolPolicy, ok bool)

var (
	policyDefaults atomic.Pointer[PolicyDefaults]
	// toolSourceNames holds the names the registered tool source currently
	// has registered (pkg/agent's owned set). Nil until the first refresh.
	toolSourceNames atomic.Pointer[map[string]struct{}]
	// clampedDefaults records the names whose default was clamped to deny,
	// so each is logged once.
	clampedDefaults sync.Map
)

// RegisterPolicyDefaults installs a default policy layer for the registered
// tool source's tools. Call it once, from a build's main package before the
// agent loop starts. A nil layer or a second call panics. The open build
// uses only the stored layers.
//
// The compositor consults the layer only when all of these hold:
//   - neither the global nor the agent policy has an exact or wildcard entry
//     for the tool, so every stored entry wins, a deny included; under God Mode
//     the global layer always has an answer, so the layer is not reached,
//     except for an always-ask tool, which never receives the floor (the
//     only one, set_channel_outbound, is a builtin name, which the engine
//     refuses from a tool source once the builtin registry is wired);
//   - the tool's name is one the registered tool source currently has
//     registered (see SetToolSourceNames): never a builtin, an MCP server's
//     tool or an unknown name.
//
// The layer may answer only ask or deny. Any other answer, allow included, and
// a panic resolve to deny, logged once per name. Panic logs include the tool
// name and panic type. No answer (ok false)
// leaves the tool with no coverage, which resolves to deny as before.
func RegisterPolicyDefaults(layer PolicyDefaults) {
	if layer == nil {
		panic("tools: RegisterPolicyDefaults called with a nil layer")
	}
	if !policyDefaults.CompareAndSwap(nil, &layer) {
		panic("tools: RegisterPolicyDefaults called twice")
	}
}

// SetToolSourceNames is engine plumbing, not an edition API: pkg/agent calls it
// after each tool-source refresh with the names that source registered and
// nothing else holds under the same name. The name set is cleared under
// al.mcp.initMu before any MCP tool registration when the registry the pass
// captured differs from the one used to compute the names, so stale names never
// cover a tool another MCP server registered first. Only those names can reach
// the layer RegisterPolicyDefaults installs. Sharing the name set across the
// process is safe only because production runs one agent loop. With a second
// loop, names published by one loop could give a same-named tool on the other
// loop the default layer's decision (ask or deny). Ask is the case that matters
// because without the layer, a tool with no stored policy resolves to deny.
//
// A registration panic on one agent withholds the policy default for that name
// on every agent until the next refresh.
func SetToolSourceNames(names []string) {
	set := make(map[string]struct{}, len(names))
	for _, n := range names {
		set[n] = struct{}{}
	}
	toolSourceNames.Store(&set)
}

// SetPolicyDefaultsForTest installs layer (nil for none) and an empty name set,
// bypassing RegisterPolicyDefaults' once-only check, and returns a function
// that restores both. It is for tests only. The guard script covers this
// repository only.
func SetPolicyDefaultsForTest(layer PolicyDefaults) (restore func()) {
	oldLayer, oldNames := policyDefaults.Load(), toolSourceNames.Load()
	if layer == nil {
		policyDefaults.Store(nil)
	} else {
		policyDefaults.Store(&layer)
	}
	toolSourceNames.Store(nil)
	return func() {
		policyDefaults.Store(oldLayer)
		toolSourceNames.Store(oldNames)
	}
}

// policyDefault returns the registered layer's answer for a tool no stored
// entry covers, or "" when the layer does not apply or has no answer.
func policyDefault(toolName string) config.ToolPolicy {
	layer := policyDefaults.Load()
	names := toolSourceNames.Load()
	if layer == nil || names == nil {
		return ""
	}
	if _, sourced := (*names)[toolName]; !sourced {
		return ""
	}
	policy, ok, panicType := askPolicyDefaults(*layer, toolName)
	switch {
	case panicType != "":
		logClampedDefault(toolName, "tools: the policy default layer panicked; resolving to deny", "panic_type", panicType)
		return config.ToolPolicyDeny
	case !ok:
		return ""
	case policy == config.ToolPolicyAsk || policy == config.ToolPolicyDeny:
		return policy
	default:
		const msg = "tools: the policy default layer may answer only ask or deny; resolving to deny"
		if policy == config.ToolPolicyAllow {
			logClampedDefault(toolName, msg, "got", "answer allow")
		} else {
			logClampedDefault(toolName, msg, "got", "unknown answer", "answer_bytes", len(policy))
		}
		return config.ToolPolicyDeny
	}
}

// askPolicyDefaults calls layer and reports the type of any panic.
func askPolicyDefaults(layer PolicyDefaults, toolName string) (policy config.ToolPolicy, ok bool, panicType string) {
	defer func() {
		if r := recover(); r != nil {
			policy, ok, panicType = "", false, fmt.Sprintf("%T", r)
		}
	}()
	policy, ok = layer(toolName)
	return policy, ok, ""
}

func logClampedDefault(toolName, msg string, attrs ...any) {
	if _, logged := clampedDefaults.LoadOrStore(toolName, struct{}{}); !logged {
		slog.Error(msg, append([]any{"tool", toolName}, attrs...)...)
	}
}
