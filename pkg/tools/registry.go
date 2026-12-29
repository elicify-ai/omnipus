// Package tools implements the Tool interface, the central ToolRegistry, and
// the full catalog of builtin tools available to Omnipus agents — the
// unified bash tool (ADR-036), delegate (agent-to-agent
// delegation, ADR-071 D4), filesystem, session, web, memory, messaging,
// skills, and MCP-backed tools.
// ToolRegistry (this file) is the single registration/dispatch point every
// agent's tool loop calls through; Tool (base.go) is the interface every
// tool implements; the compositor (compositor.go) applies per-agent
// scope/policy filtering on top of the registry's raw tool set.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

type ToolEntry struct {
	Tool   Tool
	IsCore bool
	TTL    int
	// retained keeps an advertised schema executable after discovery TTL expiry.
	// Session membership and live authorization remain agent-loop gates.
	retained bool
}

type ToolRegistry struct {
	tools             map[string]*ToolEntry
	mu                sync.RWMutex
	version           atomic.Uint64 // incremented on Register/RegisterHidden for cache invalidation
	mediaStore        media.MediaStore
	auditLogger       *audit.Logger      // SEC-15: structured audit logging for tool executions
	memoryRateLimiter *MemoryRateLimiter // #155 item 6: rate-limit memory writes
}

type mediaStoreAware interface {
	SetMediaStore(store media.MediaStore)
}

// auditLoggerAware is implemented by tools that need direct access to the
// audit logger for emitting their own specialised audit events (e.g. memory
// tools that must log content_sha256 without relying on the registry's generic
// tool_call entry). The registry propagates the logger on SetAuditLogger.
type auditLoggerAware interface {
	SetAuditLogger(logger *audit.Logger)
}

// memoryRateLimiterAware is implemented by tools that participate in the
// memory-write rate-limit gate (#155 item 6). The registry propagates a
// shared limiter on SetMemoryRateLimiter; tools that do not implement this
// interface are unaffected.
type memoryRateLimiterAware interface {
	SetMemoryRateLimiter(limiter *MemoryRateLimiter)
}

// argsNormalizer is implemented by a tool that needs to correct a specific,
// well-understood near-miss in its OWN arguments before the registry's
// generic validateToolArgs runs against its declared schema — accepting and
// normalising the mistake instead of hard-rejecting the whole call (fix-wave
// GX-B evidence: AskUserQuestionTool lifting a misplaced option-level
// `recommended` onto its question rather than failing a forced first move
// and stalling the turn). NormalizeArgs runs first; its return value is what
// BOTH validateToolArgs and Execute see. A tool that does not implement this
// interface is validated and executed exactly as before — this is an
// opt-in, per-tool seam, not a change to shared validation strictness.
// Precedent: mediaStoreAware/auditLoggerAware/memoryRateLimiterAware above.
type argsNormalizer interface {
	NormalizeArgs(args map[string]any) map[string]any
}

// argumentRefuser is implemented by a tool family that words the refusal of an
// unknown option itself. nil means nothing to refuse; the general check runs
// afterwards either way.
type argumentRefuser interface {
	RefuseArguments(tool Tool, args map[string]any) *ToolResult
}

// toolExecutor is implemented by a tool family that adds something around every
// call of its tools. It calls tool.Execute itself, exactly once.
type toolExecutor interface {
	ExecuteTool(ctx context.Context, tool Tool, args map[string]any) *ToolResult
}

func NewToolRegistry() *ToolRegistry {
	return &ToolRegistry{
		tools: make(map[string]*ToolEntry),
	}
}

// reservedButPrivilegedToolNames is the curated, explicit set of names
// inside the reserved "system." namespace (FR-060) that Omnipus's own
// (never MCP-supplied) code is entitled to register on this per-agent
// registry despite validateReservedToolName's general rejection of the
// prefix. Today this is exactly "system.shutdown" — the privileged control
// operation backing FUNC-36 (graceful shutdown) — reserved here so no
// MCP-supplied tool can ever squat on the name before Omnipus's own
// implementation exists to claim it (the #278 hijack scenario the "system."
// prefix rule exists to prevent in the first place). A name landing in this
// map is still fully subject to the ordinary collision-protection rule in
// registerToolLocked: only the FIRST registration under the name succeeds,
// and any later same-name registration — MCP-supplied or not — is rejected
// exactly like "exec"/"bash". This set is intentionally NOT consulted by
// BuiltinRegistry.ValidateMCPName (builtin_registry.go): the central MCP
// admission path stays unconditionally closed to the entire "system."
// prefix, with no exceptions, because that path exists specifically to
// keep MCP servers out of it.
var reservedButPrivilegedToolNames = map[string]bool{
	"system.shutdown": true,
}

// registerToolLocked saves a tool entry into the registry. Must be called
// with r.mu held. warnOnOverwrite distinguishes a genuinely unexpected
// name collision (Register/RegisterHidden — rejected outright, see below)
// from an intentional, expected replacement (RegisterReplacing — still
// allowed to overwrite, logged at DEBUG only).
//
// Issue #278 (registry hijack): Register/RegisterHidden have void
// signatures, so no caller can observe a rejected registration via an error
// return — this is why a collision or an invalid name must be handled here,
// as a no-op that preserves whatever is already registered, rather than by
// returning an error a caller would have to opt into checking. This also
// means the fix requires no changes to any of the ~45 existing void-call
// call sites across pkg/agent, pkg/tools/browser, and pkg/sysagent/tools.
//   - A same-name collision on Register/RegisterHidden (warnOnOverwrite
//     true) is rejected: the existing entry is left untouched and the new
//     tool is discarded, logged at WARN. This is the live per-agent MCP
//     path's only backstop — pkg/agent/loop_mcp.go's registerServerTools
//     calls Register/RegisterHidden directly with no collision check of its
//     own, so an MCP-supplied tool named e.g. "read_file", "exec", or
//     "bash" must not be able to silently take over dispatch for that name
//     (privileged names are protected by this same general rule — nothing
//     MCP-supplied is ever allowed to replace an already-registered entry,
//     trusted or not).
//   - A name that fails validateReservedToolName (the "system." prefix,
//     FR-060) is rejected unconditionally, even on first registration with
//     no pre-existing collision — mirrors BuiltinRegistry.ValidateMCPName's
//     check, which only runs on the separate central MCP registry today and
//     is not consulted by this per-agent path at all. The one exception is
//     reservedButPrivilegedToolNames (below): a small, curated set of names
//     Omnipus itself reserves inside the "system." namespace for its own
//     future control operations. A name on that list is NOT exempt from
//     BuiltinRegistry.ValidateMCPName — the central MCP admission path
//     (mcp_registry.go) stays unconditional, so an MCP server can never
//     claim it either — it is only exempt from THIS per-agent registry's
//     blanket prefix rejection, so a genuine first-party registration of a
//     reserved name is not blocked by the very rule meant to protect it,
//     while a same-name collision against it is still caught by the
//     ordinary collision-protection rule immediately below, exactly like
//     "exec"/"bash".
//   - RegisterReplacing (warnOnOverwrite false) is unaffected by the
//     collision rule: it is the deliberate re-registration path (e.g.
//     wirePlanToolsForAgent re-wiring the plan/task tool surface once
//     plan.Store becomes available) and must keep overwriting on every
//     call. It is still subject to the reserved-name check, since nothing
//     legitimate is ever named under the "system." prefix except the
//     curated reservedButPrivilegedToolNames set.
//
// strictReserved (FR-060 audit, 2026-08-20 — closing a #278 re-opening):
// when true, the reservedButPrivilegedToolNames exemption above is not
// consulted at all — ANY name starting with "system." is rejected
// unconditionally, even as a first registration with nothing yet to
// collide against. Register/RegisterHidden/RegisterReplacing pass false,
// preserving the exemption for a genuine first-party claim (required by
// the immutable #278 guard test's own fixture, which registers a "trusted"
// tool under "system.shutdown" via plain Register). RegisterMCP/
// RegisterHiddenMCP (below) pass true: a caller reaching for those methods
// is explicitly asserting the tool is untrusted/MCP-supplied, so the
// "Omnipus's own code may claim this reserved name" exemption must never
// apply — closing the gap where nothing yet holds "system.shutdown" (no
// first-party tool actually registers it — see grep -rn 'system\.shutdown'
// --include='*.go' .) and a hostile MCP tool could otherwise win the name
// outright as the first claimant, with no collision to reject it.
func (r *ToolRegistry) registerToolLocked(tool Tool, isCore bool, warnPrefix, debugLabel string, warnOnOverwrite bool, strictReserved bool) {
	name := tool.Name()

	exempt := !strictReserved && reservedButPrivilegedToolNames[name]
	if err := validateReservedToolName(name); err != nil && !exempt {
		logger.WarnCF("tools", warnPrefix+" rejected: invalid tool name",
			map[string]any{"name": name, "error": err.Error()})
		return
	}

	if existing, exists := r.tools[name]; exists {
		if warnOnOverwrite {
			// #278: never let a same-name collision silently replace an
			// already-registered tool. Keep the incumbent and discard the
			// new registration — this is the only signal a void-returning
			// Register/RegisterHidden call can give a caller that ignores
			// it, but it is the one that matters: dispatch (Execute, via
			// Get) keeps resolving to the trusted tool either way.
			logger.WarnCF("tools", warnPrefix+" rejected: name already registered, keeping existing tool",
				map[string]any{"name": name, "existing_desc": existing.Tool.Description(), "rejected_desc": tool.Description()})
			return
		}
		logger.DebugCF("tools", warnPrefix+" replaced existing tool (expected)",
			map[string]any{"name": name})
	}
	// The setters below run after the insert and may panic. Put back what the
	// name held before, under this same lock, so no caller ever sees a tool
	// that was only partly configured; then let the panic go on.
	previous, hadPrevious := r.tools[name]
	defer func() {
		if p := recover(); p != nil {
			if hadPrevious {
				r.tools[name] = previous
			} else {
				delete(r.tools, name)
			}
			panic(p)
		}
	}()
	r.tools[name] = &ToolEntry{
		Tool:   tool,
		IsCore: isCore,
		TTL:    0,
	}
	if aware, ok := tool.(mediaStoreAware); ok && r.mediaStore != nil {
		aware.SetMediaStore(r.mediaStore)
	}
	if aware, ok := tool.(auditLoggerAware); ok && r.auditLogger != nil {
		aware.SetAuditLogger(r.auditLogger)
	}
	if aware, ok := tool.(memoryRateLimiterAware); ok && r.memoryRateLimiter != nil {
		aware.SetMemoryRateLimiter(r.memoryRateLimiter)
	}
	r.version.Add(1)
	logger.DebugCF("tools", debugLabel, map[string]any{"name": name})
}

func (r *ToolRegistry) Register(tool Tool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.registerToolLocked(tool, true, "Tool registration", "Registered core tool", true, false)
}

// RegisterHidden saves hidden tools (visible only via TTL)
func (r *ToolRegistry) RegisterHidden(tool Tool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.registerToolLocked(tool, false, "Hidden tool registration", "Registered hidden tool", true, false)
}

// RegisterMCP is the hardened entry point for registering a tool KNOWN to
// be untrusted/MCP-supplied (FR-060 audit, 2026-08-20). It behaves exactly
// like Register (same collision protection, same visible-core semantics)
// except the reservedButPrivilegedToolNames exemption never applies: a
// name under the reserved "system." prefix is rejected unconditionally,
// even as a first registration with no pre-existing entry to collide
// against. This closes the gap Register alone cannot close — Register must
// stay permissive enough to admit a genuine first-party claim on a
// privileged name (e.g. the #278 guard test's own "system.shutdown"
// fixture), so it cannot by itself distinguish "first party" from
// "MCP-supplied" for an unclaimed reserved name. A caller that knows the
// tool's origin is MCP (e.g. pkg/agent/loop_mcp.go's registerServerTools,
// which wraps every tool in *MCPTool before registering it) should call
// this instead of Register.
func (r *ToolRegistry) RegisterMCP(tool Tool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.registerToolLocked(tool, true, "MCP tool registration", "Registered MCP tool", true, true)
}

// RegisterHiddenMCP is RegisterMCP's RegisterHidden counterpart: the
// hardened entry point for a hidden MCP tool registration (MCP discovery
// on, pkg/agent/loop_mcp.go::registerServerTools). See RegisterMCP for the
// full rationale.
func (r *ToolRegistry) RegisterHiddenMCP(tool Tool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.registerToolLocked(tool, false, "Hidden MCP tool registration", "Registered hidden MCP tool", true, true)
}

// RegisterReplacing saves a core tool entry exactly like Register, except a
// same-name collision is treated as an EXPECTED, intentional replacement —
// logged at DEBUG, not WARN. Use this at a wiring site that legitimately
// re-registers the same tool name more than once as part of normal
// operation (e.g. pkg/agent's wirePlanToolsForAgent/SetPlanStore re-wiring
// the ADR-052 plan/task tool surface for every already-registered agent
// once the real plan.Store becomes available — previously this produced 4
// spurious "Tool registration overwrites existing tool" WARNs per agent on
// every such re-wire, 7-reviewer gate item 5). Register/RegisterHidden
// remain the right choice everywhere a same-name collision is NOT expected
// and should stay loud.
func (r *ToolRegistry) RegisterReplacing(tool Tool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.registerToolLocked(tool, true, "Tool registration", "Registered core tool", false, false)
}

// SetMediaStore injects a MediaStore into all registered tools that can
// consume it, and remembers it for future registrations.
func (r *ToolRegistry) SetMediaStore(store media.MediaStore) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.mediaStore = store
	for _, entry := range r.tools {
		if aware, ok := entry.Tool.(mediaStoreAware); ok {
			aware.SetMediaStore(store)
		}
	}
}

// SetAuditLogger injects an audit Logger into the registry for tool execution
// audit logging (SEC-15). Following the SetMediaStore pattern for dependency injection.
// Also propagates the logger to any registered tools that implement auditLoggerAware
// so per-tool structured audit events (e.g. memory content_sha256) work immediately.
func (r *ToolRegistry) SetAuditLogger(logger *audit.Logger) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.auditLogger = logger
	for _, entry := range r.tools {
		if aware, ok := entry.Tool.(auditLoggerAware); ok {
			aware.SetAuditLogger(logger)
		}
	}
}

// SetMemoryRateLimiter injects a MemoryRateLimiter (#155 item 6) into
// the registry. The limiter is propagated to any registered tools that
// implement memoryRateLimiterAware (currently RememberTool and
// RetrospectiveTool) so their writes are gated.
//
// Pass nil to clear (used by tests and by environments that explicitly
// disable rate limiting). A nil limiter at the tool boundary becomes a
// no-op: Allow returns true unconditionally.
//
// Following the SetMediaStore / SetAuditLogger pattern for dependency
// injection across the registry.
func (r *ToolRegistry) SetMemoryRateLimiter(limiter *MemoryRateLimiter) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.memoryRateLimiter = limiter
	for _, entry := range r.tools {
		if aware, ok := entry.Tool.(memoryRateLimiterAware); ok {
			aware.SetMemoryRateLimiter(limiter)
		}
	}
}

// Unregister removes a tool from the registry. Used by fail-closed paths where
// we need to strip a tool that could not be securely wired.
func (r *ToolRegistry) Unregister(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[name]; !exists {
		return
	}
	delete(r.tools, name)
	r.version.Add(1)
	logger.DebugCF("tools", "Unregistered tool", map[string]any{"name": name})
}

// UnregisterIf removes name only when match accepts the tool registered under
// it. The check and the removal happen under one lock, so a tool that another
// writer put under the name in the meantime is never removed. It reports
// whether it removed the tool. match runs with the registry's write lock held,
// so it must not call this registry and must not block.
func (r *ToolRegistry) UnregisterIf(name string, match func(Tool) bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, exists := r.tools[name]
	if !exists || !match(entry.Tool) {
		return false
	}
	delete(r.tools, name)
	r.version.Add(1)
	logger.DebugCF("tools", "Unregistered tool", map[string]any{"name": name})
	return true
}

// PromoteTools atomically sets the TTL for multiple non-core tools.
// This prevents a concurrent TickTTL from decrementing between promotions.
func (r *ToolRegistry) PromoteTools(names []string, ttl int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	promoted := 0
	for _, name := range names {
		if entry, exists := r.tools[name]; exists {
			if !entry.IsCore {
				entry.TTL = ttl
				promoted++
			}
		}
	}
	logger.DebugCF(
		"tools",
		"PromoteTools completed",
		map[string]any{"requested": len(names), "promoted": promoted, "ttl": ttl},
	)
}

// RetainLoadedTools keeps definitions that a real session advertised available
// beyond the discovery TTL. This is NOT an authorization grant: the loop still
// checks that session's loaded set, policy, assignment and current registration.
func (r *ToolRegistry) RetainLoadedTools(names []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range names {
		if entry := r.tools[name]; entry != nil {
			entry.retained = true
		}
	}
}

// TickTTL decreases TTL only for non-core tools
func (r *ToolRegistry) TickTTL() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, entry := range r.tools {
		if !entry.IsCore && entry.TTL > 0 {
			entry.TTL--
		}
	}
}

// Version returns the current registry version (atomically).
func (r *ToolRegistry) Version() uint64 {
	return r.version.Load()
}

// HiddenToolSnapshot holds a consistent snapshot of hidden tools and the
// registry version at which it was taken. Used by ToolsTool BM25 engine cache.
type HiddenToolSnapshot struct {
	Docs    []HiddenToolDoc
	Version uint64
}

// HiddenToolDoc is a lightweight representation of a hidden tool for search indexing.
type HiddenToolDoc struct {
	Name        string
	Description string
}

// SnapshotSearchableTools returns all tools that should be included in the
// BM25 search corpus, and the current registry version, under a single
// read-lock.
//
// The corpus includes:
//   - Non-core (hidden/MCP) tools — always loadable on demand.
//   - Core (visible) tools whose manifest tier is ManifestLazy — these are
//     visible in the manifest but may need to be loaded explicitly; they were
//     previously invisible to BM25 search, causing "exact name required" gaps.
//
// Full-tier and infra-tier tools are excluded: they are always callable without
// loading and do not need to be discoverable via search.
//
// Deduplication by name is guaranteed by the registry's map representation.
func (r *ToolRegistry) SnapshotSearchableTools() HiddenToolSnapshot {
	return r.SnapshotSearchableToolsOn(ToolSurface{})
}

// SnapshotSearchableToolsOn is SnapshotSearchableTools for one stored level
// set (C-15): a core tool is searchable when its level is not full and it is
// not ToolSearch.
func (r *ToolRegistry) SnapshotSearchableToolsOn(surface ToolSurface) HiddenToolSnapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()
	docs := make([]HiddenToolDoc, 0, len(r.tools))
	for name, entry := range r.tools {
		if !entry.IsCore {
			// Non-core (hidden/MCP) tools are always included.
			docs = append(docs, HiddenToolDoc{
				Name:        name,
				Description: entry.Tool.Description(),
			})
		} else if surface.Searchable(name) {
			// Core (visible) tools that are lazy-tier: the model must load them
			// explicitly, so they must be discoverable via BM25 search.
			docs = append(docs, HiddenToolDoc{
				Name:        name,
				Description: entry.Tool.Description(),
			})
		}
		// Full-tier and infra-tier core tools are always callable and excluded.
	}
	return HiddenToolSnapshot{
		Docs:    docs,
		Version: r.version.Load(),
	}
}

func (r *ToolRegistry) Get(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.tools[name]
	if !ok {
		return nil, false
	}
	// Hidden tools with expired TTL are not callable.
	if !entry.IsCore && !entry.retained && entry.TTL <= 0 {
		return nil, false
	}
	return entry.Tool, true
}

// IsCoreTool reports whether a registered tool is part of the always-visible
// registry surface. It grants no policy or offered-request authority.
func (r *ToolRegistry) IsCoreTool(name string) bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry := r.tools[name]
	return entry != nil && entry.IsCore
}

// GetIncludingHidden returns the registered tool for name regardless of whether
// it is hidden or its TTL has expired. Unlike Get, it does NOT gate on TTL — it
// exists for policy evaluation (canLoad), where a deferred/hidden MCP tool must
// be resolvable BEFORE it is promoted (the load path promotes it before fetching
// the schema). Returns false only when name is not registered at all.
func (r *ToolRegistry) GetIncludingHidden(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.tools[name]
	if !ok {
		return nil, false
	}
	return entry.Tool, true
}

func (r *ToolRegistry) Execute(ctx context.Context, name string, args map[string]any) *ToolResult {
	return r.ExecuteWithContext(ctx, name, args, "", "", nil)
}

// retiredToolCanonicalNames maps a tool name retired by a rename to its
// current, callable replacement name. It exists SOLELY to give a caller
// (an LLM using a stale/hallucinated name, or an operator's old
// muscle-memory) an actionable "renamed to X" error instead of a bare
// "not found" — it is never registered as a tool, never appears in
// AllStaticToolNames/InfraManifestToolNames/any manifest or policy surface,
// and a call using the retired name still does not execute anything.
//
// This is deliberately NOT a dispatch-time alias (i.e. Get/Execute do not
// silently resolve the old name and run the new tool): ADR-071's
// "Alternatives Considered" §8.D rejected keeping a retired tool name
// permanently callable alongside its replacement ("the permanent-dual-key
// pattern ADR-036 §3.6 explicitly refused... it would leave three tool
// identities for one capability"), and ADR-036 §3.6 itself states "No
// permanent dual-key backward compatibility" as an explicit operator
// decision. Both apply equally to a single retired/replacement pair. The
// SPA's own legacy-name handling (humanizeToolName.ts, toolVisibility.ts)
// is intentionally display-only for the same reason: it makes an
// ALREADY-PERSISTED pre-rename transcript render correctly, it does not
// make a NEW call to the old name succeed.
var retiredToolCanonicalNames = map[string]string{
	// ADR-071 D1: load_tool -> ToolSearch (2026-08-28).
	"load_tool": "ToolSearch",
	// Skills spec r15 §10: a skill is created by writing its SKILL.md and
	// deleted with edit_skill action=delete.
	"create_skill": "write_file",
	"remove_skill": "edit_skill",
	// Tool-parity r17 §7.12.3: get_agent is the single agent reader
	// (fields ["tool_permissions"], ["soul"], ["agent_md"]).
	"get_agent_tools":     "get_agent",
	"read_agent_metadata": "get_agent",
}

// RetiredToolCanonical returns the current replacement of a tool name retired
// by a rename, and whether name is such a retired name. It never makes the
// retired name callable (see retiredToolCanonicalNames).
func RetiredToolCanonical(name string) (canonical string, ok bool) {
	canonical, ok = retiredToolCanonicalNames[name]
	return canonical, ok
}

// RetiredToolMessage is the tool result a call to a retired name gets.
func RetiredToolMessage(name, canonical string) string {
	return fmt.Sprintf("tool %q was renamed to %q — call %q instead", name, canonical, canonical)
}

// CheckArguments runs the argument checks of ExecuteWithContext without running
// the tool. It returns the refusal the call would get, or nil.
func (r *ToolRegistry) CheckArguments(name string, args map[string]any) *ToolResult {
	tool, ok := r.Get(name)
	if !ok {
		return unknownTool(name)
	}
	if refusal := ToolArgumentRefusal(tool, args); refusal != nil {
		return refusal
	}
	if _, err := RecordArguments(tool, args); err != nil {
		return RedactionRefusal(tool, err)
	}
	_, refusal := prepareArguments(tool, name, args)
	return refusal
}

// unknownTool is the result for a name that is not registered.
func unknownTool(name string) *ToolResult {
	if canonical, retired := retiredToolCanonicalNames[name]; retired {
		logger.WarnCF("tool", "Tool call used a retired name",
			map[string]any{
				"tool":      name,
				"canonical": canonical,
			})
		return ErrorResult(RetiredToolMessage(name, canonical)).
			WithError(fmt.Errorf("tool %q was renamed to %q", name, canonical))
	}
	logger.ErrorCF("tool", "Tool not found",
		map[string]any{
			"tool": name,
		})
	return ErrorResult(fmt.Sprintf("tool %q not found", name)).WithError(fmt.Errorf("tool not found"))
}

// prepareArguments returns the arguments the tool will run with, or the refusal
// that stands in for the run.
func prepareArguments(tool Tool, name string, args map[string]any) (map[string]any, *ToolResult) {
	// Give the tool a chance to normalise a near-miss in its own arguments
	// BEFORE schema validation runs (argsNormalizer, see its doc above) —
	// opt-in per tool, no effect on any tool that does not implement it.
	if normalizer, ok := tool.(argsNormalizer); ok {
		args = normalizer.NormalizeArgs(args)
	}

	// Recover arguments corrupted by a model that leaked its tool-call
	// template control tokens into a string value (A1 — see argrepair.go).
	// Runs before validation so a recoverable call (e.g. op="create_view"
	// with `type` swallowed into op's value) is repaired into the call the
	// model meant, rather than rejected with an unusable enum error. A no-op
	// for every well-formed call: nothing fires unless a value carries BOTH a
	// literal <arg_key>/<arg_value> template tag AND a per-call hex sentinel —
	// the fingerprint of a genuine leak, so a legitimate value that merely
	// mentions the tag is left untouched (A1).
	if repaired, ok := repairLeakedToolArgs(args); ok {
		if name == channelOutboundToolName {
			// The approval card of this tool shows exactly this one setting,
			// so what runs must be what the card showed. A repair here would
			// run a change nobody saw; the model has to make a new,
			// well-formed call.
			logger.WarnCF("tool", "refused repair of a call that runs only exactly as asked",
				map[string]any{"tool": name})
			return nil, exactArgumentsRepairRefusal(tool, name)
		}
		args = repaired
		logger.WarnCF("tool", "repaired leaked tool-call template tokens in arguments",
			map[string]any{"tool": name})
	}

	// A read tool's `fields` argument is checked by the one shared helper
	// before generic schema validation, so the agent sees the §7.13 text
	// (tool-parity spec r17, scenario 20.10) rather than the generic refusal,
	// and the tool's Execute is not reached on a bad selection.
	if selecting, ok := tool.(FieldSelecting); ok {
		if _, refusal := ValidateFieldsArg(args, selecting.FieldSpecFor(args)); refusal != nil {
			return nil, refusal
		}
	}

	if refuser, ok := tool.(argumentRefuser); ok {
		if refusal := refuser.RefuseArguments(tool, args); refusal != nil {
			return nil, refusal
		}
	}

	// Validate arguments against the tool's declared schema.
	if err := validateToolArgs(tool.Parameters(), args); err != nil {
		logger.WarnCF("tool", "Tool argument validation failed",
			map[string]any{"tool": name, "error": err.Error()})
		refusal := ErrorResult(fmt.Sprintf("invalid arguments for tool %q: %s", name, err)).
			WithError(fmt.Errorf("argument validation failed: %w", err))
		if _, isChange := tool.(ChangeTool); isChange {
			// The tool never ran, so nothing was saved: a change tool's refusal
			// carries the FR-030 envelope here too (WU-3 CHECK F01).
			refusal = FinalizeChangeResult(name, refusal)
		}
		return nil, refusal
	}
	return args, nil
}

// ExecuteWithContext executes a tool with channel/chatID context and optional async callback.
// If the tool implements AsyncExecutor and a non-nil callback is provided,
// ExecuteAsync is called instead of Execute — the callback is a parameter,
// never stored as mutable state on the tool.
func (r *ToolRegistry) ExecuteWithContext(
	ctx context.Context,
	name string,
	args map[string]any,
	channel, chatID string,
	asyncCallback AsyncCallback,
) *ToolResult {
	tool, ok := r.Get(name)
	logArgs := args
	if ok {
		// Rejected secret-shaped inputs never enter the args log below.
		if refusal := ToolArgumentRefusal(tool, args); refusal != nil {
			return refusal
		}
		// r17 SR-3: the log carries the record copy; execution keeps args.
		recorded, err := RecordArguments(tool, args)
		if err != nil {
			return RedactionRefusal(tool, err)
		}
		logArgs = recorded
	}
	logArgs, _ = LogArguments(tool, logArgs)
	logger.InfoCF("tool", "Tool execution started",
		map[string]any{
			"tool": name,
			"args": logArgs,
		})

	// Capture the registry's injected dependencies once, under a single read
	// lock, so this execution sees a consistent snapshot and neither field
	// races with its setter (SetAuditLogger / SetMediaStore, which both take
	// the write lock). Deliberately one RLock for both, not one each.
	r.mu.RLock()
	auditLog := r.auditLogger
	mediaStore := r.mediaStore
	r.mu.RUnlock()

	if !ok {
		return unknownTool(name)
	}

	args, refusal := prepareArguments(tool, name, args)
	if refusal != nil {
		return refusal
	}

	// Inject channel/chatID into ctx so tools read them via ToolChannel(ctx)/ToolChatID(ctx).
	// Always inject — tools validate what they require.
	ctx = WithToolContext(ctx, channel, chatID)

	// If tool implements AsyncExecutor and callback is provided, use ExecuteAsync.
	// The callback is a call parameter, not mutable state on the tool instance.
	var result *ToolResult
	invoked := false
	start := time.Now()

	// Use recover to catch any panics during tool execution
	// This prevents tool crashes from killing the entire agent
	func() {
		defer func() {
			if re := recover(); re != nil {
				errMsg := fmt.Sprintf("Tool '%s' crashed with panic: %v", name, re)
				logger.ErrorCF("tool", "Tool execution panic recovered",
					map[string]any{
						"tool":  name,
						"panic": fmt.Sprintf("%v", re),
					})
				result = &ToolResult{
					ForLLM:  errMsg,
					ForUser: errMsg,
					IsError: true,
					Err:     fmt.Errorf("panic: %v", re),
				}
			}
		}()

		if asyncExec, ok := tool.(AsyncExecutor); ok && asyncCallback != nil {
			logger.DebugCF("tool", "Executing async tool via ExecuteAsync",
				map[string]any{
					"tool": name,
				})
			invoked = true
			result = asyncExec.ExecuteAsync(ctx, args, asyncCallback)
		} else if family, ok := tool.(toolExecutor); ok {
			invoked = true
			result = family.ExecuteTool(ctx, tool, args)
		} else {
			invoked = true
			result = tool.Execute(ctx, args)
		}
	}()

	// Handle nil result (should not happen, but defensive)
	if result == nil {
		result = &ToolResult{
			ForLLM:  fmt.Sprintf("Tool '%s' returned nil result unexpectedly", name),
			ForUser: fmt.Sprintf("Tool '%s' returned nil result unexpectedly", name),
			IsError: true,
			Err:     fmt.Errorf("nil result from tool"),
		}
	}

	// Own the per-call live fact rather than mutating a tool's reusable result.
	ownedResult := *result
	ownedResult.invoked = invoked
	result = &ownedResult

	// mediaStore is the snapshot taken at entry, not a fresh r.mediaStore
	// read — see the capture block above.
	result = normalizeToolResult(ctx, result, name, mediaStore, channel, chatID)

	duration := time.Since(start)

	// Log based on result type
	if result.IsError {
		logger.ErrorCF("tool", "Tool execution failed",
			map[string]any{
				"tool":     name,
				"duration": duration.Milliseconds(),
				"error":    result.ForLLM,
			})
	} else if result.Async {
		logger.InfoCF("tool", "Tool started (async)",
			map[string]any{
				"tool":     name,
				"duration": duration.Milliseconds(),
			})
	} else {
		logger.InfoCF("tool", "Tool execution completed",
			map[string]any{
				"tool":          name,
				"duration_ms":   duration.Milliseconds(),
				"result_length": len(result.ContentForLLM()),
			})
	}

	// SEC-15: Write structured audit entry for every tool execution.
	// Audit logging is best-effort — errors are logged via slog but never
	// propagate to the caller. The audit logger handles its own degraded-mode
	// recovery internally.
	if auditLog != nil {
		agentID := ToolAgentID(ctx)
		decision := audit.DecisionAllow
		if result.IsError {
			decision = audit.DecisionError
		}
		// UAT 2026-09-13 D-85: carry WHAT the call acted on (path, id,
		// operation, property — the identifying keys only, never content) and
		// which session it ran in, so an auditor can reconstruct which note
		// changed and how, not merely that a tool ran. audit.SalientToolArgs
		// owns the allowlist.
		details := map[string]any{
			"duration_ms": duration.Milliseconds(),
		}
		if salient := audit.SalientToolArgs(name, args); salient != nil {
			details["args"] = salient
		}
		if err := auditLog.Log(&audit.Entry{
			Event:     audit.EventToolCall,
			Decision:  decision,
			AgentID:   agentID,
			SessionID: ToolTranscriptSessionID(ctx),
			Tool:      name,
			Details:   details,
		}); err != nil {
			slog.Error("SEC-15: audit log write failed for tool execution",
				"tool", name, "agent", agentID, "error", err)
		}
	}

	return result
}

// sortedToolNames returns tool names in sorted order for deterministic iteration.
// This is critical for KV cache stability: non-deterministic map iteration would
// produce different system prompts and tool definitions on each call, invalidating
// the LLM's prefix cache even when no tools have changed.
//
// Reads r.tools without locking: MUST be called with r.mu held. All four
// callers today already hold RLock — GetDefinitions, ToProviderDefs, List,
// GetAll.
func (r *ToolRegistry) sortedToolNames() []string {
	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (r *ToolRegistry) GetDefinitions() []map[string]any {
	r.mu.RLock()
	defer r.mu.RUnlock()

	sorted := r.sortedToolNames()
	definitions := make([]map[string]any, 0, len(sorted))
	for _, name := range sorted {
		entry := r.tools[name]

		if !entry.IsCore && !entry.retained && entry.TTL <= 0 {
			continue
		}

		definitions = append(definitions, ToolToSchema(entry.Tool))
	}
	return definitions
}

// ToProviderDefs converts tool definitions to provider-compatible format.
// This is the format expected by LLM provider APIs.
func (r *ToolRegistry) ToProviderDefs() []providers.ToolDefinition {
	r.mu.RLock()
	defer r.mu.RUnlock()

	sorted := r.sortedToolNames()
	definitions := make([]providers.ToolDefinition, 0, len(sorted))
	for _, name := range sorted {
		entry := r.tools[name]

		if !entry.IsCore && !entry.retained && entry.TTL <= 0 {
			continue
		}

		schema := ToolToSchema(entry.Tool)

		// Safely extract nested values with type checks
		fn, ok := schema["function"].(map[string]any)
		if !ok {
			logger.WarnCF(
				"tools",
				"skipping malformed tool schema — missing or invalid \"function\" key",
				map[string]any{"tool": name},
			)
			continue
		}

		name, _ := fn["name"].(string)
		desc, _ := fn["description"].(string)
		params, _ := fn["parameters"].(map[string]any)

		definitions = append(definitions, providers.ToolDefinition{
			Type: "function",
			Function: providers.ToolFunctionDefinition{
				Name:        SanitizeToolName(name),
				Description: desc,
				Parameters:  params,
			},
		})
	}
	return definitions
}

// ToolsToProviderDefs converts a slice of Tool to providers.ToolDefinition without
// requiring a ToolRegistry. Used by the LLM-call assembly path (FR-003, FR-041) to
// convert the policy-filtered tool list to the format expected by LLM providers.
func ToolsToProviderDefs(toolSlice []Tool) []providers.ToolDefinition {
	definitions := make([]providers.ToolDefinition, 0, len(toolSlice))
	for _, t := range toolSlice {
		schema := ToolToSchema(t)
		fn, ok := schema["function"].(map[string]any)
		if !ok {
			logger.WarnCF("tools", "skipping malformed tool schema in ToolsToProviderDefs",
				map[string]any{"tool": t.Name()})
			continue
		}
		name, _ := fn["name"].(string)
		desc, _ := fn["description"].(string)
		params, _ := fn["parameters"].(map[string]any)
		definitions = append(definitions, providers.ToolDefinition{
			Type: "function",
			Function: providers.ToolFunctionDefinition{
				Name:        SanitizeToolName(name),
				Description: desc,
				Parameters:  params,
			},
		})
	}
	return definitions
}

// SanitizeToolName replaces characters invalid for LLM APIs (dots, colons)
// with underscores. Anthropic/Azure require ^[a-zA-Z0-9_-]{1,128}$.
func SanitizeToolName(name string) string {
	return strings.ReplaceAll(name, ".", "_")
}

// UnsanitizeToolName reverses SanitizeToolName — maps LLM tool names back
// to internal names (e.g., "browser_navigate" → "browser.navigate").
// Only applies to known prefixes to avoid false positives.
//
// Takes r.mu for reading. It is called on the hot dispatch path for every
// tool call (pkg/agent/loop.go), concurrently with registration writes from
// the MCP reconcile path — without the read lock this is an unsynchronised
// map read against a map write, which the Go runtime turns into
// `fatal error: concurrent map read and map write`. That is a runtime fatal,
// not a panic: recover() does not catch it and the whole process dies.
// See issue #660.
//
// DO NOT call this from anywhere that already holds r.mu — including
// indirectly. sync.RWMutex is not reentrant, so a second acquisition
// self-deadlocks. The indirect route is real: SetMediaStore (line 256),
// SetAuditLogger (line 272) and SetMemoryRateLimiter (line 294) each iterate
// r.tools and invoke arbitrary Tool methods while holding r.mu.Lock(). A tool
// whose setter called back into UnsanitizeToolName would deadlock the
// registry. Call unsanitizeToolNameLocked instead from any such context.
func (r *ToolRegistry) UnsanitizeToolName(name string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.unsanitizeToolNameLocked(name)
}

// unsanitizeToolNameLocked is the body of UnsanitizeToolName. It reads
// r.tools directly and MUST be called with r.mu held (read or write).
func (r *ToolRegistry) unsanitizeToolNameLocked(name string) string {
	// Try the name as-is first (most tools have no dots).
	if _, ok := r.tools[name]; ok {
		return name
	}
	// Try replacing underscores with dots for known prefixes.
	dotName := strings.ReplaceAll(name, "_", ".")
	if _, ok := r.tools[dotName]; ok {
		return dotName
	}
	// Try just the first underscore → dot (e.g., "browser_navigate" → "browser.navigate").
	if idx := strings.IndexByte(name, '_'); idx > 0 {
		candidate := name[:idx] + "." + name[idx+1:]
		if _, ok := r.tools[candidate]; ok {
			return candidate
		}
	}
	return name // no mapping found — return as-is
}

// List returns a list of all registered tool names.
func (r *ToolRegistry) List() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.sortedToolNames()
}

// cloneEntry returns a shallow copy of a ToolEntry.
// Shared by Clone and CloneExcept so the field list cannot drift between
// the two methods. When a new field is added to ToolEntry, update ONLY this
// function and both Clone + CloneExcept pick up the change automatically.
//
// IMPORTANT: keep this in sync with the ToolEntry struct definition above.
func cloneEntry(e *ToolEntry) *ToolEntry {
	return &ToolEntry{
		Tool:     e.Tool,
		IsCore:   e.IsCore,
		TTL:      e.TTL,
		retained: e.retained,
	}
}

// Clone creates an independent copy of the registry containing the same tool
// entries (shallow copy of each ToolEntry). This is used to give subagents a
// snapshot of the parent agent's tools without sharing the same registry —
// tools registered on the parent after cloning (e.g. delegate) will NOT be
// visible to the clone, preventing recursive subagent spawning.
// The version counter is reset to 0 in the clone as it's a new independent registry.
func (r *ToolRegistry) Clone() *ToolRegistry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	clone := &ToolRegistry{
		tools:             make(map[string]*ToolEntry, len(r.tools)),
		mediaStore:        r.mediaStore,
		auditLogger:       r.auditLogger,
		memoryRateLimiter: r.memoryRateLimiter,
	}
	for name, entry := range r.tools {
		clone.tools[name] = cloneEntry(entry)
	}
	return clone
}

// ExcludedTool is the opaque identifier for a tool name to be excluded from a
// cloned registry. Using a named type prevents accidental mixing with arbitrary
// tool name strings at call sites — the compiler rejects mismatched types without
// an explicit conversion.
type ExcludedTool string

const (
	// ExcludedDelegate is the unified delegation tool (DelegateTool — ADR-036
	// merge of the former spawn/run_subagent/check_spawn_status trio). Prior to
	// the merge this was two separate names, ExcludedSpawn ("spawn") and
	// ExcludedSubagent ("run_subagent") — both collapsed into this one entry
	// since both tools are now the same "delegate" registration.
	//
	// REVERSED (ADR-040, 2026-07-12): this constant is no longer applied when
	// a steered child session is launched — the child's registry is built from
	// the record's own exclusions (LaunchRequest.ToolExclusions) rather than a
	// blanket CloneExcept. FR-H-006's registry-level "one level only for general
	// subagents" block pre-empted the per-workspace delegation trust-graph
	// (ADR-037) from ever running for nested delegation, silently overriding
	// an operator's explicit, wired, unrestricted trust edge. Nested
	// delegation is now governed exclusively by that trust-graph/mode/depth
	// gate (DelegateTool.Execute's deny-checker, `resolveEffectiveDelegationDepth`),
	// which is fail-closed on its own and does not depend on this exclusion.
	// ExcludedDelegate itself is NOT deleted — it remains a valid CloneExcept
	// primitive, still exercised by tests, for any future caller that
	// legitimately needs to omit `delegate` from a cloned registry; it is
	// simply no longer applied unconditionally to every steered child session.
	ExcludedDelegate ExcludedTool = "delegate"
)

// CloneExcept creates an independent copy of the registry omitting the named tools.
// It is used to construct child sub-turn registries that must not have access to
// certain tools. The version counter is reset to 0 in the clone as it is a new
// independent registry.
//
// Production does not construct a child registry through a wholesale,
// unconditional CloneExcept applied to every steered child: a steered child's
// tool exclusion is carried on LaunchRequest.ToolExclusions
// (req.ToolExclusions -> LifecycleRecord.SteeredBy.ToolExclusions,
// steer_launcher.go) and applied ONE call at reconstruction —
// pkg/agent/steer_reconstruct.go's agentInstanceWithToolExclusions, called
// from reconstructSteeredTurn whenever SteeredBy.ToolExclusions is
// non-empty. A child CAN delegate onward to a grandchild, governed by the
// per-workspace delegation trust-graph's mode/depth gate (ADR-040,
// docs/internal/architecture/ADR-040-fr-h-006-nested-delegation-reversal.md).
// ExcludedDelegate is unaffected as a CloneExcept primitive — see its own
// doc comment above.
//
// Existence check: each ExcludedTool name is validated against the base registry.
// If a named tool is absent, slog.Warn is emitted and processing continues — this
// is a production-safe guard that does not panic on typos. The check prevents
// silent no-ops (e.g., a renamed tool that should still be excluded).
//
// IMPORTANT: keep field list in sync with Clone() and ToolEntry. A new field on
// ToolEntry must also be copied here (via cloneEntry), or the child registry will
// silently forget it. Add the field to cloneEntry above — not inline here.
func (r *ToolRegistry) CloneExcept(tools ...ExcludedTool) *ToolRegistry {
	excluded := make(map[string]struct{}, len(tools))
	for _, t := range tools {
		excluded[string(t)] = struct{}{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	// Existence check: warn if any excluded name is not in the base registry.
	// Non-fatal so production never crashes on a typo.
	for name := range excluded {
		if _, exists := r.tools[name]; !exists {
			slog.Warn("CloneExcept: tool not in base registry",
				"tool", name,
				"hint", "check for renamed or unregistered tool",
			)
		}
	}
	clone := &ToolRegistry{
		tools:             make(map[string]*ToolEntry, len(r.tools)),
		mediaStore:        r.mediaStore,
		auditLogger:       r.auditLogger,
		memoryRateLimiter: r.memoryRateLimiter,
	}
	for name, entry := range r.tools {
		if _, skip := excluded[name]; skip {
			continue
		}
		clone.tools[name] = cloneEntry(entry)
	}
	return clone
}

// Count returns the number of registered tools.
func (r *ToolRegistry) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.tools)
}

// GetAll returns all registered tools (both core and non-core with TTL > 0).
// Used by SubTurn to inherit parent's tool set.
func (r *ToolRegistry) GetAll() []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()

	sorted := r.sortedToolNames()
	tools := make([]Tool, 0, len(sorted))
	for _, name := range sorted {
		entry := r.tools[name]

		// Include core tools and non-core tools with active TTL
		if entry.IsCore || entry.retained || entry.TTL > 0 {
			tools = append(tools, entry.Tool)
		}
	}
	return tools
}

// channelOutboundToolName is the one tool whose damaged arguments are refused
// instead of repaired (prepareArguments).
const channelOutboundToolName = "set_channel_outbound"

// exactArgumentsRepairRefusal is the refusal of a call that runs only exactly
// as asked when its arguments would need template-token repair: nothing runs
// and nothing is saved. A change tool's refusal carries the outcome envelope.
func exactArgumentsRepairRefusal(tool Tool, name string) *ToolResult {
	const message = "the arguments contain leaked tool-call template text and would have to be rewritten " +
		"before it runs; this tool runs only exactly what was asked for, so nothing was saved"
	raw, err := json.Marshal(map[string]any{
		"success": false,
		"error": map[string]any{
			"code":       "INVALID_INPUT",
			"message":    message,
			"suggestion": "Make the call again with clean arguments",
		},
	})
	if err != nil {
		raw = []byte(`{"success":false,"error":{"code":"INVALID_INPUT"}}`)
	}
	refusal := ErrorResult(string(raw)).WithError(errors.New("arguments of an exact call needed repair"))
	if _, isChange := tool.(ChangeTool); isChange {
		refusal = FinalizeChangeResult(name, refusal)
	}
	return refusal
}
