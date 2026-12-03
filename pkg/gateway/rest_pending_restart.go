// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"strings"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// RestartGatedKeys is the authoritative list of config keys that require a
// process restart to take effect. Hot-reload keys (prompt_injection_level,
// rate_limits.*, ssrf.*, tool_policies.*, default_tool_policy) are
// deliberately excluded — changing them is picked up on the next request
// without a restart.
//
// FR-105/FR-106: gateway.users is intentionally excluded. Auth reads
// GetConfig() live on every request (configSnapshotMiddleware, auth.go:133),
// and HandleCompleteOnboarding call refreshConfigAndRewireServices
// immediately after writing config.json — so user additions are hot and never
// require a restart. Including gateway.users caused a spurious restart banner
// on every fresh install (US-3 / SC-104).
//
// Exported so tests and future refactors can reference the canonical list
// without duplicating it.
var RestartGatedKeys = []config.ConfigKey{
	config.SandboxModeKey,
	config.SandboxAuditLog,
	config.SandboxAllowedPaths,
	// O14: sandbox.god_mode / god_mode_allowed are DELIBERATELY NOT listed
	// here, even though a config-only enable needs a restart to take effect.
	// They are the only restart-gated keys that can ALSO apply live (any boot
	// where god mode was already available — legacy --allow-god-mode, or any
	// boot after the first UI grant), and this endpoint diffs against a
	// boot-frozen appliedConfig snapshot that is never refreshed for a live
	// toggle. Listing them would make the generic "restart to apply" banner
	// falsely claim the kernel sandbox is inactive right after a live enable
	// (and the inverse after a live disable) — dangerous misinformation for
	// the highest-blast-radius switch. The dedicated GodModeControl surface
	// owns this signal accurately instead: the POST's restart_required flag
	// opens GatewayRestartModal, and the toggle's own note is availability-
	// driven. See rest_god_mode.go.
	// ADR-068 §6. ExecTool captures restrictToWorkspace at construction and a
	// config reload only swaps the config pointer (AgentLoop.SwapConfig), so a
	// saved change to this guard does not reach a running gateway. Gated so the
	// operator is told, instead of believing a security setting applied when it
	// has not.
	config.SandboxWorkspacePathGuard,
	// session.dm_scope is NOT listed: the global setting is retired
	// (omnipus-system-agent spec FR-148), so a saved value must never reach
	// the restart banner (Settings #1519 follow-up 26).
	// #1519 FR-036: the filesystem model is read when the sandbox policy is
	// built at boot (sandbox_apply.go), and the shell network proxy when the
	// agent loop is built (loop_construct.go) — a saved change to either
	// reaches the running gateway only through a restart.
	config.SandboxFilesystemModel,
	config.ToolsExecEnableProxy,
	// Changing the bind host re-binds the listener (like the port), which can
	// only happen safely on restart — so it is restart-gated like gateway.port.
	config.GatewayHost,
	config.GatewayPort,
	// gateway.public_url drives boot-frozen CORS/CSP/WS-origin fences
	// (CanonicalGatewayOrigin) — it MUST remain restart-gated (ADR-044, FR-007).
	// gateway.preview_enabled is deliberately NOT listed here: /preview/ shares
	// the main listener and preview_enabled is read live, so toggling it never
	// requires a restart (ADR-044, US-6/FR-007).
	config.GatewayPublicURL,
	config.ToolsWebServeWarmup,
	// The omnipus.ai trust anchor (ADR-0008 / ADR-0005 E3).
	//
	// CORRECTION (code-review finding 14): these four are NOT restart-gated
	// in the sense every other entry in this list is. HandlePlatformAuthStart
	// and HandlePlatformAuthCallback (rest_platform_auth.go) read
	// cfg.Security.PlatformAuth off a.agentLoop.GetConfig() — the LIVE
	// config pointer — on every request, not off a.appliedConfig (the
	// boot-frozen snapshot this file diffs against). And the generic config
	// file-watcher (gateway.go, executeReload) hot-reloads and SwapConfig's
	// ANY config.json change, this subtree included; nothing special-cases
	// security.platform_auth out of that path. So a hand-edit to the trust
	// anchor takes effect on the watcher's next poll, with no process
	// restart at all — the opposite of what "restart-gated" promises.
	//
	// These four stay in RestartGatedKeys anyway, for a narrower reason than
	// the one originally written here: it is the only way this endpoint's
	// diff — and the UI's "restart required" banner — notices an edit to the
	// trust anchor at all, since appliedConfig is otherwise never compared
	// against these fields. Read it as "flag this edit for operator
	// attention", not as "this requires a restart to take effect" — it does
	// not, and an operator who restarts believing that is the only way to
	// apply their change is not wrong to restart, but is wrong about why.
	//
	// Whether the live/hot-reload read is itself the right posture for a
	// boot decision this security-sensitive (ADR-0008's own framing) is a
	// real question this comment does not resolve — it lives with whoever
	// owns rest_platform_auth.go and the file-watcher reload path, both
	// outside this file.
	config.SecurityPlatformAuthIssuer,
	config.SecurityPlatformAuthClientID,
	config.SecurityPlatformAuthInstanceID,
	config.SecurityPlatformAuthKeys,
}

// pendingRestartEntry is an alias for the generated type — same dotted key
// structure, same wire shape, prevents the local type from diverging.
type pendingRestartEntry = gen.PendingRestartEntry

// HandlePendingRestart handles GET /api/v1/config/pending-restart.
//
// Returns a JSON array of restart-required changes: config keys whose
// persisted (disk) value differs from the boot-time applied value. The diff
// is computed over RestartGatedKeys only — hot-reload keys are never included.
//
// A set-then-revert scenario (admin writes X→Y then Y→X before restart)
// correctly produces an empty array, clearing the UI banner without a restart.
//
// Gated by adminWrap (withAuth → RequireNotBypass); dev_mode_bypass returns 503.
func (a *restAPI) HandlePendingRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	// Load the on-disk config through the SAME path boot used to produce
	// appliedConfig, so restart-gated fields that get a computed default at boot
	// but are absent from config.json on disk do NOT surface as phantom diffs on
	// a clean install (regression: session.dm_scope,
	// tools.run_in_workspace.warmup_timeout_seconds).
	//
	// LoadConfig starts from DefaultConfig() (which seeds Session.DMScope =
	// "per-channel-peer") and unmarshals the JSON over it with omitempty tags, so
	// the dm_scope default is already applied here exactly as at boot. The
	// gateway-specific normalization (warmup timeout) is applied separately at
	// boot and is mirrored below. gateway.preview_enabled needs no boot-time
	// normalization — IsPreviewEnabled() resolves the nil-vs-false default live,
	// on every read, so there is nothing to mirror here (ADR-044).
	//
	// LoadConfig (not LoadConfigWithStore) is correct: every RestartGatedKey is a
	// non-secret field. Post-boot the on-disk config is already at CurrentVersion,
	// so LoadConfig takes the `case CurrentVersion` branch and does NOT defer a
	// migration SaveConfig (only the legacy `case 0` path does) — reading is
	// side-effect-free.
	persistedCfg, err := config.LoadConfig(a.configPath())
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "failed to read persisted config")
		return
	}
	// ADR-054 D2/D3: config.LoadConfig strips agents.list on every load
	// (legacy_agents_list.go) — repopulate from the agent store so
	// persistedCfg.Agents.List matches a.appliedConfig.Agents.List's shape
	// (populated the same way at boot) and this diff never reports a phantom
	// agents.list change on every single pending-restart check.
	//
	// SECURITY FIX (RELEASE BLOCKER, F3 follow-up): populateAgentsListFromStore
	// now returns an error (backed by the strict, fail-closed
	// populateAgentsListFromEntityStoreStrict — see its doc comment in
	// gateway.go) instead of silently logging and continuing on a roster-
	// population failure. This handler never swaps a config into the live
	// gateway (persistedCfg is a local, read-only snapshot used purely for the
	// restart-gated-keys diff below, none of which touch Agents.List), so
	// there is no live privilege-escalation path through THIS call site
	// specifically — but failing the request outright on a genuine entity-
	// store error is still correct: proceeding would silently diff against a
	// roster the entity store itself says it could not trust, and a future
	// RestartGatedKeys addition touching agents.* would inherit that same
	// blind spot for free if this were left as a fire-and-forget call.
	if rosterErr := a.populateAgentsListFromStore(persistedCfg); rosterErr != nil {
		slog.Error("HandlePendingRestart: agent roster population failed", "error", rosterErr)
		jsonErr(w, http.StatusInternalServerError, "failed to read persisted agent roster")
		return
	}
	persistedCfg.Tools.ApplyWarmupTimeoutDefault()

	persistedRaw, err := json.Marshal(persistedCfg)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "failed to serialize persisted config")
		return
	}
	var persisted map[string]any
	if err := json.Unmarshal(persistedRaw, &persisted); err != nil {
		jsonErr(w, http.StatusInternalServerError, "failed to parse persisted config")
		return
	}

	var applied map[string]any
	if a.appliedConfig != nil {
		appliedRaw, marshalErr := json.Marshal(a.appliedConfig)
		if marshalErr != nil {
			jsonErr(w, http.StatusInternalServerError, "failed to serialize applied config")
			return
		}
		if err := json.Unmarshal(appliedRaw, &applied); err != nil {
			jsonErr(w, http.StatusInternalServerError, "failed to parse applied config")
			return
		}
	}

	diffs := make([]pendingRestartEntry, 0)
	for _, key := range RestartGatedKeys {
		pv := getAtPath(persisted, string(key))
		av := getAtPath(applied, string(key))
		// S-04: a key that can be absent from config.json while a known
		// value runs is compared by its resolved values.
		pv, av = a.effectiveRestartGatedValues(key, persistedCfg, pv, av)
		if !reflect.DeepEqual(pv, av) {
			diffs = append(diffs, pendingRestartEntry{
				Key:            string(key),
				PersistedValue: pv,
				AppliedValue:   av,
				Reason:         gen.PendingRestartEntryReasonRestartRequired,
			})
		}
	}
	diffs, appendErr := a.appendApplyFailedEntries(diffs, persisted)
	if appendErr != nil {
		jsonErr(w, http.StatusInternalServerError, "failed to read running config")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(diffs); err != nil {
		// Header already written; can only log.
		slog.Error("pending-restart: encode failed", "error", err)
	}
}

// appendApplyFailedEntries adds one "apply_failed" entry per hot-reloaded key
// whose last save did not apply since boot (FR-062). persisted_value comes
// from config.json as read for this request; applied_value is the value the
// running config still holds (nil when the path is absent there). A key
// already listed as restart_required is not listed twice.
//
// S2: both values are read from copies redacted by the GET /api/v1/config
// policy (redactConfigForWire), and each key is looked up by its separate
// segments, so a literal dotted member name never addresses a nested value.
func (a *restAPI) appendApplyFailedEntries(diffs []pendingRestartEntry, persisted map[string]any) ([]pendingRestartEntry, error) {
	keys := append(a.applyFailed.keys(), canonicalConfigKeys(a.performancePendingApplyKeys()...)...)
	if len(keys) == 0 {
		return diffs, nil
	}
	persistedView, err := deepCopyJSONMap(persisted)
	if err != nil {
		return diffs, err
	}
	redactConfigForWire(persistedView)
	var running map[string]any
	if a.agentLoop != nil {
		if cfg := a.agentLoop.GetConfig(); cfg != nil {
			raw, err := json.Marshal(cfg)
			if err != nil {
				return diffs, err
			}
			if err := json.Unmarshal(raw, &running); err != nil {
				return diffs, err
			}
			redactConfigForWire(running)
		}
	}
	listed := make(map[string]struct{}, len(diffs))
	for _, d := range diffs {
		listed[d.Key] = struct{}{}
	}
	for _, key := range keys {
		display := key.String()
		if _, dup := listed[display]; dup {
			continue
		}
		diffs = append(diffs, pendingRestartEntry{
			Key:            display,
			PersistedValue: getAtSegments(persistedView, key),
			AppliedValue:   getAtSegments(running, key),
			Reason:         gen.PendingRestartEntryReasonApplyFailed,
		})
		listed[display] = struct{}{}
	}
	return diffs, nil
}

// getAtSegments extracts the value at path from a nested map[string]any, one
// map member per segment (a segment is never split). Returns nil when a
// segment is missing or a non-map intermediate value is encountered.
func getAtSegments(m map[string]any, path configKeyPath) any {
	if len(path) == 0 {
		return nil
	}
	var cur any = m
	for _, seg := range path {
		node, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		if cur, ok = node[seg]; !ok {
			return nil
		}
	}
	return cur
}

// deepCopyConfig returns a deep copy of cfg via JSON round-trip. It is called
// exactly once at boot to produce the appliedConfig snapshot; the original cfg
// may be mutated by hot-reload afterward without affecting the snapshot.
// cfg must be non-nil — callers check for a nil cfg themselves (see
// mustDeepCopyConfig) since "no snapshot" and "round-trip failed" are
// different outcomes that must not collapse into an ambiguous (nil, nil).
// Returns a non-nil error when the JSON round-trip fails — callers must abort
// boot on error, otherwise the pending-restart diff compares persisted config
// against an empty map and incorrectly reports every gated key as pending.
func deepCopyConfig(cfg *config.Config) (*config.Config, error) {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("pending-restart: failed to marshal boot config: %w", err)
	}
	var snapshot config.Config
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return nil, fmt.Errorf("pending-restart: failed to unmarshal boot config snapshot: %w", err)
	}
	// Agents.Defaults.RestrictToWorkspace is json:"-" (config.go), so the
	// round-trip above drops it to false. It is the resolved value of the
	// restart-gated sandbox.workspace_path_guard (environment > saved >
	// default true) that effectiveRestartGatedValues compares, so it is
	// carried over by hand. Without this the snapshot always says false: an
	// install running with the guard on (the default) listed the key as
	// waiting for a restart from the first boot, and every restart listed it
	// again (Settings #1519, lane B backend item 3).
	snapshot.Agents.Defaults.RestrictToWorkspace = cfg.Agents.Defaults.RestrictToWorkspace
	return &snapshot, nil
}

// mustDeepCopyConfig is the boot-time wrapper for deepCopyConfig. It panics
// when the JSON round-trip fails, aborting boot. This is intentional: a
// corrupted appliedConfig snapshot would cause every restart-gated key to
// appear pending immediately after boot, which is misleading and would
// prevent the admin from ever clearing the restart banner.
func mustDeepCopyConfig(cfg *config.Config) *config.Config {
	if cfg == nil {
		return nil
	}
	snap, err := deepCopyConfig(cfg)
	if err != nil {
		// Panic here causes cmd/omnipus/main.go's recovery to write the
		// error to gateway_panic.log and exit non-zero.
		panic(fmt.Sprintf("pending-restart: boot snapshot failed: %v", err))
	}
	return snap
}

// getAtPath extracts a value from a nested map[string]any using a dotted path
// such as "sandbox.mode" or "gateway.port". Returns nil when any path segment
// is missing or a non-map intermediate value is encountered.
func getAtPath(m map[string]any, dotted string) any {
	segments := strings.SplitN(dotted, ".", 2)
	if len(segments) == 0 {
		return nil
	}
	val, ok := m[segments[0]]
	if !ok {
		return nil
	}
	if len(segments) == 1 {
		return val
	}
	nested, ok := val.(map[string]any)
	if !ok {
		return nil
	}
	return getAtPath(nested, segments[1])
}
