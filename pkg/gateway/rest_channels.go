// rest_channels.go: Connectors — enable, configure, route, and test channel instances

package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/channels"
	whatsappnative "github.com/elicify-ai/omnipus/pkg/channels/whatsapp_native"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/google/uuid"
)

// readChannelConfigRaw reads config.json from disk and returns the raw map for
// the given channel. Both getChannelConfig and testChannel use this to avoid
// reading stale in-memory config after async reloads.
func (a *restAPI) readChannelConfigRaw(channelID string) (map[string]any, error) {
	a.configMu.Lock()
	raw, err := os.ReadFile(a.configPath())
	a.configMu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	channels, _ := m["channels"].(map[string]any)
	if channels == nil {
		return map[string]any{}, nil
	}
	chCfg, _ := channels[channelID].(map[string]any)
	if chCfg == nil {
		return map[string]any{}, nil
	}
	return chCfg, nil
}

// channelBaseTypeMeta is the static presentation metadata for a base channel
// type: the human-readable name, transport label, and description surfaced in
// each ChannelEntry. It is type-level (shared by every instance of the type).
type channelBaseTypeMeta struct {
	name        string
	transport   string
	description string
}

// channelBaseTypes maps base channel type → its presentation metadata. This is
// the single source of truth for the name/transport/description of every
// conversational channel row (both configured instances and the static
// "available but unconfigured" rows). Email is intentionally absent — it is a
// TOOL surface (per-agent mailbox), not a conversational channel.
var channelBaseTypes = map[string]channelBaseTypeMeta{
	"telegram":    {name: "Telegram", transport: "webhook", description: "Telegram Bot API"},
	"discord":     {name: "Discord", transport: "websocket", description: "Discord Gateway"},
	"slack":       {name: "Slack", transport: "websocket", description: "Slack Socket Mode"},
	"whatsapp":    {name: "WhatsApp", transport: "native", description: "WhatsApp (native, whatsmeow)"},
	"feishu":      {name: "Feishu / Lark", transport: "webhook", description: "Feishu (Lark) Bot"},
	"dingtalk":    {name: "DingTalk", transport: "webhook", description: "DingTalk Bot"},
	"wecom":       {name: "WeCom", transport: "webhook", description: "WeCom (WeChat Work) Bot"},
	"weixin":      {name: "Weixin", transport: "webhook", description: "Weixin (WeChat) Official Account"},
	"line":        {name: "LINE", transport: "webhook", description: "LINE Messaging API"},
	"qq":          {name: "QQ", transport: "websocket", description: "QQ via napcat"},
	"irc":         {name: "IRC", transport: "tcp", description: "Internet Relay Chat"},
	"matrix":      {name: "Matrix", transport: "http", description: "Matrix protocol"},
	"google-chat": {name: "Google Chat", transport: "webhook", description: "Google Chat (webhook or service account)"},
}

// channelBaseTypeOrder is the canonical display order for the static
// "available but unconfigured" rows (Go map iteration is randomized, so a fixed
// slice keeps the list stable across requests).
var channelBaseTypeOrder = []string{
	"telegram", "discord", "slack", "whatsapp", "feishu", "dingtalk",
	"wecom", "weixin", "line", "qq", "irc", "matrix", "google-chat",
}

// validChannelIDs is the set of base channel types that can be toggled via the
// API. "webchat" is always enabled and intentionally excluded.
//
// Keyed by plain string literals (base channel type) because ChannelId is now a
// validated pattern (^[a-z0-9-]+(\.[a-z0-9-]+)?$) rather than a closed enum.
// Per-instance IDs like "whatsapp.eu" are accepted by extracting the base type
// via config.ParseInstanceKey before the lookup (ADR-029 Gate 0).
var validChannelIDs = map[string]bool{
	"telegram": true, "discord": true, "slack": true, "whatsapp": true,
	"feishu": true, "dingtalk": true, "wecom": true, "weixin": true,
	"line": true, "qq": true, "irc": true,
	"matrix": true, "google-chat": true,
	// "email" is deliberately absent — email is NOT a channel (M11:
	// config.knownChannelTypes excludes it too). The SPA uses
	// /agents/{id}/mailbox exclusively; /channels/email/* is unknown and 404s.
}

// --- Channels ---

// HandleChannels handles GET /api/v1/channels, GET /api/v1/channels/{id},
// PUT /api/v1/channels/{id}/enable|disable|configure, POST /api/v1/channels/{id}/test,
// and GET/PUT /api/v1/channels/{id}/routing.
func (a *restAPI) HandleChannels(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	sub := strings.TrimPrefix(path, "/api/v1/channels")
	sub = strings.TrimPrefix(sub, "/")

	if sub != "" {
		parts := strings.SplitN(sub, "/", 2)
		channelID := parts[0]
		// Accept both bare type keys ("whatsapp") and per-instance keys
		// ("whatsapp.eu"): extract the base type and validate against known types.
		// Per-instance existence is validated per-endpoint (ADR-029 Gate 0).
		baseChannelType, _ := config.ParseInstanceKey(channelID)
		if !validChannelIDs[baseChannelType] {
			jsonErr(w, http.StatusNotFound, fmt.Sprintf("channel %q not found", channelID))
			return
		}
		// FR-024 / S-1+S-2: enforce the full ADR-029 instance-key grammar at the
		// write boundary BEFORE any credential or config write reaches disk.
		// ParseInstanceKey only extracts the base type; it does not validate the
		// slug. An attacker with a valid session could otherwise send
		// PUT /channels/whatsapp.BAD/configure with an uppercase or overlong slug,
		// causing safeUpdateConfigJSON to persist the malformed key — which makes
		// LoadConfig abort on next boot (boot-brick) and leaves an orphaned
		// credential under the attacker-chosen key.
		// Return 400 "malformed channel id" (distinct from the 404 "not found"
		// above) so callers can distinguish unknown-type from bad-grammar.
		if err := config.ValidateInstanceKey(channelID); err != nil {
			jsonErr(w, http.StatusBadRequest, "malformed channel id")
			return
		}

		if len(parts) == 1 {
			switch r.Method {
			case http.MethodGet:
				a.getChannelConfig(w, channelID)
			case http.MethodDelete:
				// FINAL-REVIEW MEDIUM: DELETE is a high-blast-radius destructive verb
				// (os.RemoveAll on the instance state dir + credential deletion), so it
				// is gated by the dev-mode-bypass guard. The /channels route is already
				// registered under withAuth, so apply only the authorization layer
				// (RequireNotBypass) here — re-running withAuth would double-authenticate.
				a.requireAdminAuthz(func(w http.ResponseWriter, r *http.Request) {
					a.deleteChannelInstance(w, channelID)
				})(w, r)
			default:
				jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
			}
			return
		}

		a.handleChannelAction(w, r, channelID, parts[1])
		return
	}

	switch r.Method {
	case http.MethodGet:
		// fall through to list logic below
	case http.MethodPost:
		// FINAL-REVIEW MEDIUM: POST creates a channel instance (a destructive,
		// config-mutating action). The /channels route is already registered
		// under withAuth, so apply only the authorization layer (RequireNotBypass),
		// mirroring the other high-blast-radius routes without re-running withAuth.
		a.requireAdminAuthz(a.createChannelInstance)(w, r)
		return
	default:
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	cfg := a.agentLoop.GetConfig()

	// FINAL-REVIEW MAJOR: emit ONE ChannelEntry per configured instance, not one
	// per base type. The previous design collapsed all instances of a type into a
	// single row (byType last-writer-wins), so a second instance (whatsapp.eu +
	// whatsapp.us) was invisible and unmanageable — defeating US-6/US-11.
	//
	// Shape now:
	//   1. webchat (built-in, always first, always enabled, no instance entry).
	//   2. One entry per key in cfg.Channels — id == instance_id == the map key,
	//      with base-type metadata (name/transport/description) looked up from
	//      channelBaseTypes, plus per-instance enabled + identity.
	//   3. One "available but unconfigured" entry per base type that has NO
	//      configured instance (so the operator can still discover + add it).
	channels := []gen.ChannelEntry{
		{Id: "webchat", Name: "Web Chat", Transport: "websocket", Enabled: true, Description: "Built-in browser chat"},
	}

	// Track which base types already have at least one configured instance so we
	// can append the static "unconfigured" rows for the rest.
	configuredTypes := make(map[string]bool, len(cfg.Channels))

	// Deterministic ordering: configured instances sorted by their map key so the
	// list is stable across requests (Go map iteration is randomized).
	instanceKeys := make([]string, 0, len(cfg.Channels))
	for key := range cfg.Channels {
		instanceKeys = append(instanceKeys, key)
	}
	sort.Strings(instanceKeys)

	for _, key := range instanceKeys {
		inst := cfg.Channels[key]
		baseType := strings.ToLower(strings.TrimSpace(inst.Type))
		if baseType == "" {
			baseType, _ = config.ParseInstanceKey(key)
		}
		meta, known := channelBaseTypes[baseType]
		if !known {
			// An unknown/legacy type persisted in config still gets a row so the
			// operator can see and delete it; fall back to sensible defaults.
			meta = channelBaseTypeMeta{name: baseType, transport: "webhook", description: baseType}
		}
		configuredTypes[baseType] = true

		instanceID := key
		entry := gen.ChannelEntry{
			Id:          key,
			InstanceId:  &instanceID,
			Name:        meta.name,
			Transport:   gen.ChannelEntryTransport(meta.transport),
			Enabled:     inst.Enabled,
			Description: meta.description,
		}
		if baseType == "whatsapp" {
			entry.NativeAvailable = boolPtr(whatsappnative.NativeAvailable)
		}
		if ident := identityForInstance(inst.Identity); ident != nil {
			entry.Identity = ident
		}
		channels = append(channels, entry)
	}

	// Append the static "available but unconfigured" rows in the canonical base-type
	// order for every type with no configured instance.
	for _, baseType := range channelBaseTypeOrder {
		if configuredTypes[baseType] {
			continue
		}
		meta := channelBaseTypes[baseType]
		entry := gen.ChannelEntry{
			Id:          baseType,
			Name:        meta.name,
			Transport:   gen.ChannelEntryTransport(meta.transport),
			Enabled:     false,
			Description: meta.description,
		}
		if baseType == "whatsapp" {
			entry.NativeAvailable = boolPtr(whatsappnative.NativeAvailable)
		}
		channels = append(channels, entry)
	}

	// K15 / FR-121: an instance that dropped an inbound message it could not
	// route is degraded with the drop reason until a valid binding clears it
	// (FR-129). Applied first so a construction failure below, the more
	// fundamental fault, wins the reason when both hold.
	applyRoutingDropOverlay(channels, a.agentLoop.RoutingDropFor)

	// Overlay degraded state from the runtime channel manager. Channels that
	// failed to construct at startup are marked degraded=true with the init
	// error as the reason. whatsapp_native failures map to the "whatsapp" entry
	// because both transports share one list entry.
	if mgr := a.agentLoop.GetChannelManager(); mgr != nil {
		failed := mgr.FailedChannels()
		applyDegradedOverlay(channels, failed)
		applyRejectedSendersOverlay(channels, mgr.GetChannel)
		// Warn for any failed channel whose (normalised) base type has no matching
		// entry in the channels list — these are dead channels that would otherwise
		// be silently invisible to operators. Entry ids may now be per-instance
		// keys ("whatsapp.eu"), so match on the base type extracted from each id.
		if len(failed) > 0 {
			entryBaseTypes := make(map[string]struct{}, len(channels))
			for _, e := range channels {
				bt, _ := config.ParseInstanceKey(e.Id)
				entryBaseTypes[bt] = struct{}{}
			}
			for _, f := range failed {
				id := f.Name
				if id == "whatsapp_native" {
					id = "whatsapp"
				}
				if _, matched := entryBaseTypes[id]; !matched {
					slog.Warn(
						"channels: failed channel has no matching entry in channels list",
						"registry_id", f.Name,
						"channel", f.Channel,
						"error", f.Err.Error(),
					)
				}
			}
		}
	}

	jsonOK(w, channels)
}

// handleChannelAction routes /api/v1/channels/{id}/{action} (split from
// HandleChannels to keep that function within its size and complexity budgets).
func (a *restAPI) handleChannelAction(w http.ResponseWriter, r *http.Request, channelID, action string) {
	switch action {
	case "enable":
		if r.Method != http.MethodPut {
			jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		a.enableChannel(w, r, channelID)
	case "disable":
		if r.Method != http.MethodPut {
			jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		a.disableChannel(w, channelID)
	case "configure":
		if r.Method != http.MethodPut {
			jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		a.configureChannel(w, r, channelID)
	case "test":
		if r.Method != http.MethodPost {
			jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		a.testChannel(w, channelID)
	case "routing":
		switch r.Method {
		case http.MethodGet:
			a.getChannelRouting(w, channelID)
		case http.MethodPut:
			a.setChannelRouting(w, r, channelID)
		default:
			jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	case "programs":
		a.handleChannelPrograms(w, r, channelID)
	case "outbound":
		// FR-021 / FR-022: the read is authenticated like the other
		// channel reads; the write is admin-gated (RequireNotBypass).
		switch r.Method {
		case http.MethodGet:
			a.getChannelOutbound(w, channelID)
		case http.MethodPut:
			a.requireAdminAuthz(func(w http.ResponseWriter, r *http.Request) {
				a.putChannelOutbound(w, r, channelID)
			})(w, r)
		default:
			jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	default:
		jsonErr(w, http.StatusNotFound, "unknown channel action")
	}
}

// applyDegradedOverlay marks entries in channelList as degraded when the
// supplied failed list contains a matching entry.  It is a pure function
// extracted from HandleChannels so that it can be unit-tested without a full
// REST stack.
//
// Normalisation rule: "whatsapp_native" maps to the "whatsapp" base type because
// both the bridge and native transports share the WhatsApp channel type.
//
// Matching is by EXACT instance id (#1277, per-instance status): the manager
// records failures under the config map key (the instanceID), which is what
// each configured entry's Id carries. Base-type matching here would smear one
// instance's failure across every sibling of the same type — a healthy
// "line.healthy" must not wear a failed "line"'s credential error, and a
// namespaced failed id ("line.bad") must still reach its own row. Bare-type
// instances (instanceID == type name, e.g. "telegram") match exactly as
// before, so the existing overlay tests keep passing unchanged.
func applyDegradedOverlay(channelList []gen.ChannelEntry, failed []channels.ChannelInitError) {
	if len(failed) == 0 {
		return
	}
	// Build a map of normalised registry-id (instance id) → error reason.
	degradedMap := make(map[string]string, len(failed))
	for _, f := range failed {
		id := f.Name
		if id == "whatsapp_native" {
			id = "whatsapp"
		}
		degradedMap[id] = f.Err.Error()
	}
	for i := range channelList {
		if reason, ok := degradedMap[channelList[i].Id]; ok {
			r := reason
			channelList[i].Degraded = boolPtr(true)
			channelList[i].DegradedReason = &r
		}
	}
}

// applyRoutingDropOverlay marks every entry whose instance has an active
// routing drop as degraded with the drop's reason and time (K15). Entry ids
// are instance keys ("telegram", "whatsapp.eu").
func applyRoutingDropOverlay(channelList []gen.ChannelEntry, dropFor func(string) (agent.RoutingDrop, bool)) {
	for i := range channelList {
		drop, ok := dropFor(channelList[i].Id)
		if !ok {
			continue
		}
		reason := drop.Reason
		at := drop.At
		channelList[i].Degraded = boolPtr(true)
		channelList[i].DegradedReason = &reason
		channelList[i].LastDroppedAt = &at
	}
}

// identityForInstance converts a persisted config.ChannelIdentity into the
// generated ChannelEntry.Identity anonymous-struct pointer, or nil when the
// instance has no identity or a malformed one (a bad persisted identity is
// dropped rather than emitting a schema-invalid entry). Extracted so the
// per-instance list construction stays readable.
func identityForInstance(identity *config.ChannelIdentity) *struct {
	Id   *string                      `json:"id,omitempty"`
	Kind gen.ChannelEntryIdentityKind `json:"kind"`
} {
	if identity == nil {
		return nil
	}
	var entryKind gen.ChannelEntryIdentityKind
	switch strings.ToLower(strings.TrimSpace(identity.Kind)) {
	case "agent":
		entryKind = gen.ChannelEntryIdentityKindAgent
	case "user":
		entryKind = gen.ChannelEntryIdentityKindUser
	default:
		return nil
	}
	ident := &struct { // not-wire-format: pointer to the generated gen.ChannelEntry.Identity anonymous field type — not a parallel wire type
		Id   *string                      `json:"id,omitempty"`
		Kind gen.ChannelEntryIdentityKind `json:"kind"`
	}{
		Kind: entryKind,
	}
	if id := strings.TrimSpace(identity.ID); id != "" {
		idCopy := id
		ident.Id = &idCopy
	}
	return ident
}

// isChannelWildcardRaw reports whether a raw binding match-map represents the
// channel-wildcard entry for channelID. A match is:
//   - match["channel"] equal to channelID (compared case-insensitively)
//   - match["account_id"] == "*"
//   - no "peer", "guild_id", or "team_id" keys present
func isChannelWildcardRaw(matchMap map[string]any, channelID string) bool {
	ch, _ := matchMap["channel"].(string)
	acc, _ := matchMap["account_id"].(string)
	_, hasPeer := matchMap["peer"]
	_, hasGuild := matchMap["guild_id"]
	_, hasTeam := matchMap["team_id"]
	return strings.ToLower(ch) == channelID && acc == "*" && !hasPeer && !hasGuild && !hasTeam
}

// getChannelRouting handles GET /api/v1/channels/{id}/routing.
// A bound instance (workspace + agent identity) reports {workspace_id,
// default_agent_id, bound:true}; anything else reports the truthful unbound
// state — empty ids and bound:false (omnipus-system-agent FR-128, K14). A
// legacy wildcard binding or a bare identity is never reported as a
// destination: neither routes anything any more (FR-121, FR-133). For routing
// endpoints, a well-formed instance id that is not in cfg.Channels returns 404
// "unknown instance" (FR-024/US-11 AC-2).
func (a *restAPI) getChannelRouting(w http.ResponseWriter, channelID string) {
	cfg := a.agentLoop.GetConfig()
	if _, slug := config.ParseInstanceKey(channelID); slug != "" {
		if _, exists := cfg.Channels[channelID]; !exists {
			jsonErr(w, http.StatusNotFound, "unknown instance")
			return
		}
	}
	jsonOK(w, channelRoutingRead(cfg, channelID))
}

// channelRoutingRead is the K14 read shape for one instance, derived from the
// single bound predicate (ChannelInstanceConfig.IsWorkspaceBound).
func channelRoutingRead(cfg *config.Config, channelID string) gen.ChannelRouting {
	inst, ok := cfg.Channels[channelID]
	if !ok || !inst.IsWorkspaceBound() {
		return gen.ChannelRouting{Bound: false, WorkspaceId: "", DefaultAgentId: ""}
	}
	return gen.ChannelRouting{
		Bound:          true,
		WorkspaceId:    strings.TrimSpace(inst.WorkspaceID),
		DefaultAgentId: strings.TrimSpace(inst.Identity.ID),
	}
}

// restAPISetChannelRouting carries the shared state of setChannelRouting across its stages.
type restAPISetChannelRouting struct {
	a           *restAPI
	w           http.ResponseWriter
	r           *http.Request
	channelID   string
	req         gen.SetChannelRoutingJSONRequestBody
	cfg         *config.Config
	workspaceID string
}

// channelBindingRequired is the visible refusal for a routing write that
// does not name both a workspace and its main agent (FR-121, FR-127).
const channelBindingRequired = "bind this channel to an agent in a workspace"

// setChannelRouting handles PUT /api/v1/channels/{id}/routing.
// omnipus-system-agent FR-127 / K14: the only write is a binding — a nonblank
// workspace_id AND default_agent_id (the bound main agent); a missing or
// blank member is a 400 that changes nothing, in both validation modes. The
// legacy unbound mode (global-default / channel-wildcard routing) is gone.
// ADR-029 FR-029: writes cfg.Channels[id].WorkspaceID + Identity and REMOVES
// any stale channel-wildcard binding for id. Rejections: agent ∉
// workspace.CoreTeam → 422; worker → 422; system agent → 400; unknown or
// archived workspace → 404. Emits a routing-change audit event (FR-030) and
// clears the instance's routing degradation (FR-129).
func (a *restAPI) setChannelRouting(w http.ResponseWriter, r *http.Request, channelID string) {
	scr := &restAPISetChannelRouting{a: a, w: w, r: r, channelID: channelID}
	if scr.decodeRequest() {
		return
	}
	scr.handleBound()
}

// decodeRequest decodes the routing request, validates the channel instance, and determines whether the request is bound.
func (scr *restAPISetChannelRouting) decodeRequest() bool {
	validateEnabled := scr.a.agentLoop.GetConfig().Gateway.ValidateInbound
	if !decodeAndValidateStrict(scr.w, scr.r, "ChannelRoutingUpdateRequest", &scr.req, validateEnabled) {
		return true
	}

	// Per-instance existence check for routing endpoints (FR-024).
	scr.cfg = scr.a.agentLoop.GetConfig()
	_, hasSlug := func() (string, bool) {
		_, slug := config.ParseInstanceKey(scr.channelID)
		return slug, slug != ""
	}()
	if hasSlug {
		if _, exists := scr.cfg.Channels[scr.channelID]; !exists {
			jsonErr(scr.w, http.StatusNotFound, "unknown instance")
			return true
		}
	}

	// FR-127: both members required and nonblank — checked here, not only by
	// the schema, so the rule holds with inbound validation off.
	scr.workspaceID = strings.TrimSpace(scr.req.WorkspaceId)
	if scr.workspaceID == "" || strings.TrimSpace(scr.req.DefaultAgentId) == "" {
		jsonErr(scr.w, http.StatusBadRequest, channelBindingRequired)
		return true
	}
	return false
}

// handleBound validates and persists a workspace-bound routing request, updates existing sessions, and returns the bound response.
func (scr *restAPISetChannelRouting) handleBound() bool {
	{
		// S-5: validate workspace_id grammar before building any filesystem path.
		// A workspace_id from the request body is only TrimSpace'd; without a
		// positive-allowlist check, a value such as "../../../etc/passwd" would
		// reach filepath.Join(home, "workspaces", id+".json") and probe outside
		// the data root. validateEntityID is the same traversal guard used by
		// handleWorkspaceGet and all other per-entity FS handlers in this file.
		if err := validateEntityID(scr.workspaceID); err != nil {
			jsonErr(scr.w, http.StatusBadRequest, "malformed workspace_id")
			return true
		}

		agentID := strings.TrimSpace(scr.req.DefaultAgentId)

		// FR-007: unknown or archived workspace → 404.
		ws, err := readWorkspaceFile(scr.a.homePath, scr.workspaceID)
		if err != nil {
			if errors.Is(err, errWorkspaceNotFound) {
				jsonErr(scr.w, http.StatusNotFound, "workspace not found")
				return true
			}
			slog.Error("rest: setChannelRouting: read workspace", "workspace_id", scr.workspaceID, "error", err)
			jsonErr(scr.w, http.StatusInternalServerError, "internal server error")
			return true
		}
		if ws.Status == string(gen.WorkspaceStatusArchived) {
			jsonErr(scr.w, http.StatusNotFound, "workspace not found")
			return true
		}

		// FR-008: worker agent → 422 (MIN-002: was 400, standardized to 422).
		var foundAgent *config.AgentConfig
		for i := range scr.cfg.Agents.List {
			if scr.cfg.Agents.List[i].ID == agentID {
				ac := scr.cfg.Agents.List[i]
				foundAgent = &ac
				break
			}
		}
		if foundAgent == nil {
			jsonErr(scr.w, http.StatusUnprocessableEntity, fmt.Sprintf("agent %q not found", agentID))
			return true
		}
		// ADR-049 D3: System Agents are not valid routing-binding targets (400).
		// Checked before the worker 422 because a System Agent is also a
		// non-chat-target — the spec requires the system-specific 400.
		if foundAgent.IsSystem() {
			jsonErr(scr.w, http.StatusBadRequest,
				"system agents are not chat targets and cannot be a channel's main agent")
			return true
		}
		if foundAgent.IsWorker() {
			jsonErr(
				scr.w,
				http.StatusUnprocessableEntity,
				"workers are not chat targets and cannot be a channel's main agent",
			)
			return true
		}

		// FR-006: agent must be in the workspace's CoreTeam.
		inTeam := false
		for _, memberID := range ws.CoreTeam {
			if memberID == agentID {
				inTeam = true
				break
			}
		}
		if !inTeam {
			jsonErr(scr.w, http.StatusUnprocessableEntity,
				fmt.Sprintf("agent %q is not a member of workspace %q", agentID, scr.workspaceID))
			return true
		}

		// All validations passed — persist the bound representation.
		if err := scr.a.safeUpdateConfigJSON(func(m map[string]any) error {
			// Set cfg.Channels[id].workspace_id and identity.
			channels, _ := m["channels"].(map[string]any)
			if channels == nil {
				channels = map[string]any{}
				m["channels"] = channels
			}
			ch, _ := channels[scr.channelID].(map[string]any)
			if ch == nil {
				ch = map[string]any{}
			}
			// Connected-programs FR-009: binding the connection to another
			// workspace or main agent switches its programs setting off in
			// this same write.
			prevIdentity, _ := ch["identity"].(map[string]any)
			prevAgent, _ := prevIdentity["id"].(string)
			prevWorkspace, _ := ch["workspace_id"].(string)
			if prevWorkspace != scr.workspaceID || prevAgent != agentID {
				delete(ch, "programs_allowed")
			}
			ch["workspace_id"] = scr.workspaceID
			ch["identity"] = map[string]any{
				"kind": "agent",
				"id":   agentID,
			}
			// Persist the type field if not already set (normalizeChannelMap backfills, but
			// be explicit so the on-disk entry is self-describing).
			if _, ok := ch["type"]; !ok {
				baseType, _ := config.ParseInstanceKey(scr.channelID)
				ch["type"] = baseType
			}
			channels[scr.channelID] = ch
			m["channels"] = channels

			// FR-029: remove any stale channel-wildcard binding for this instance.
			rawBindings, _ := m["bindings"].([]any)
			filtered := make([]any, 0, len(rawBindings))
			for _, entry := range rawBindings {
				bMap, ok := entry.(map[string]any)
				if !ok {
					filtered = append(filtered, entry)
					continue
				}
				matchMap, _ := bMap["match"].(map[string]any)
				if matchMap == nil {
					filtered = append(filtered, entry)
					continue
				}
				if isChannelWildcardRaw(matchMap, scr.channelID) {
					continue // drop the stale wildcard
				}
				filtered = append(filtered, entry)
			}
			if len(filtered) == 0 {
				delete(m, "bindings")
			} else {
				m["bindings"] = filtered
			}
			return nil
		}); err != nil {
			logsafeError("rest: save config for channel routing (bound)", "channel_id", scr.channelID, "error", err)
			if writeRequestRefusal(scr.w, err) {
				return true
			}
			jsonServerFailure(scr.w, http.StatusInternalServerError, "could not save config", err)
			return true
		}

		// FR-030: emit routing-change audit event (STRIDE repudiation).
		if scr.a.auditor != nil {
			if err := scr.a.auditor.Log(&audit.Entry{
				Event:    audit.EventChannelRoutingChanged,
				Decision: audit.DecisionAllow,
				Details: map[string]any{
					"channel_id":   scr.channelID,
					"workspace_id": scr.workspaceID,
					"agent_id":     agentID,
					"flow":         "bound",
				},
			}); err != nil {
				slog.Warn("audit write failed", "event", audit.EventChannelRoutingChanged,
					"channel_id", scr.channelID, "flow", "bound", "error", err)
			}
		}

		// Existing conversations keep their original workspace and archive.
		// Connector intake resolves the new pair's conversation; the legacy
		// channel-session lookup creates a fresh scoped session on mismatch.

		// FR-129: a valid binding clears the routing degradation, so the
		// channel's status stops reporting the drop the binding just repaired.
		scr.a.agentLoop.ClearRoutingDrop(scr.channelID)

		jsonOK(scr.w, gen.ChannelRouting{
			Bound:          true,
			WorkspaceId:    scr.workspaceID,
			DefaultAgentId: agentID,
		})
		return true
	}
}

// createChannelInstance handles POST /api/v1/channels (ADR-029 FR-024/FR-025,
// US-6/US-10). Creates a new channel instance with key "<type>.<slug>".
// The instance starts disabled (Enabled=false) and its config entry is written
// via safeUpdateConfigJSON. Rejects on: unknown type (400), malformed slug (400),
// duplicate key (409).
func (a *restAPI) createChannelInstance(w http.ResponseWriter, r *http.Request) {
	validateEnabled := a.agentLoop.GetConfig().Gateway.ValidateInbound
	var req gen.CreateChannelInstanceJSONRequestBody
	if !decodeAndValidate(w, r, "ChannelCreateRequest", &req, validateEnabled) {
		return
	}

	chType := strings.ToLower(strings.TrimSpace(req.Type))
	slug := strings.TrimSpace(req.Slug)

	// Validate the base channel type.
	if !validChannelIDs[chType] {
		jsonErr(w, http.StatusBadRequest, fmt.Sprintf("unknown channel type %q", chType))
		return
	}

	// Build the instance key and validate its full grammar (FR-017).
	instanceKey := chType + "." + slug
	if err := config.ValidateInstanceKey(instanceKey); err != nil {
		jsonErr(w, http.StatusBadRequest, fmt.Sprintf("malformed slug: %v", err))
		return
	}

	// Reject if the instance key already exists (409).
	cfg := a.agentLoop.GetConfig()
	if _, exists := cfg.Channels[instanceKey]; exists {
		jsonErr(w, http.StatusConflict, fmt.Sprintf("channel instance %q already exists", instanceKey))
		return
	}

	// Persist the new entry (disabled by default).
	if err := a.safeUpdateConfigJSON(func(m map[string]any) error {
		channels, _ := m["channels"].(map[string]any)
		if channels == nil {
			channels = map[string]any{}
			m["channels"] = channels
		}
		// Double-check for races — another concurrent request may have inserted it.
		if _, exists := channels[instanceKey]; exists {
			return fmt.Errorf("channel instance %q already exists", instanceKey)
		}
		channels[instanceKey] = map[string]any{
			"type":    chType,
			"enabled": false,
		}
		m["channels"] = channels
		return nil
	}); err != nil {
		// surfaced as 409 when the race guard fires, 500 otherwise
		if strings.Contains(err.Error(), "already exists") {
			jsonErr(w, http.StatusConflict, fmt.Sprintf("channel instance %q already exists", instanceKey))
			return
		}
		logsafeError("rest: create channel instance: save config", "instance", instanceKey, "error", err)
		if writeRequestRefusal(w, err) {
			return
		}
		jsonServerFailure(w, http.StatusInternalServerError, "could not save config", err)
		return
	}

	slog.Info("rest: created channel instance", "id", instanceKey, "type", chType)
	writeJSON(w, http.StatusCreated, gen.ChannelCreateResponse{
		Id:      instanceKey,
		Type:    chType,
		Enabled: false,
	})
}

// channelSensitiveFields maps channel TYPE to their secret/credential field names.
// These are redacted in GET responses (replaced with "[configured]" if set).
// Keyed by base channel TYPE (not instance ID) because field sensitivity is
// type-level knowledge shared across all instances of that type
// (SEC-23 type-vs-instance boundary). Lookups use the base type extracted from
// the instance key via config.ParseInstanceKey (ADR-029 Gate 0).
var channelSensitiveFields = map[string][]string{
	"telegram":    {"token"},
	"discord":     {"token"},
	"slack":       {"bot_token", "app_token"},
	"feishu":      {"app_secret", "encrypt_key", "verification_token"},
	"matrix":      {"access_token", "crypto_passphrase"},
	"line":        {"channel_secret", "channel_access_token"},
	"dingtalk":    {"client_secret"},
	"qq":          {"app_secret"},
	"wecom":       {"secret"},
	"irc":         {"password", "nickserv_password", "sasl_password"},
	"weixin":      {"token"},
	"whatsapp":    {},
	"google-chat": {"webhook_url", "service_account_json"},
	// "email" is deliberately absent — see validChannelIDs.
}

// deleteChannelInstance handles DELETE /api/v1/channels/{id} (ADR-029 FR-025,
// US-10/US-11). Removes the channel instance's config entry, credential refs,
// any stale channel-wildcard binding for the id, and the per-instance state
// directory (e.g. WhatsApp SQLite store).
//
// Teardown order (config removal first so a partial failure never leaves a
// config pointing at a missing store):
//  1. Collect credential ref names from the live config BEFORE writing.
//  2. Remove config entry + stale wildcard binding via safeUpdateConfigJSON.
//  3. Delete credential store entries (best-effort; orphaned blobs not fatal).
//  4. Remove per-instance state directory (best-effort; stale dir not fatal).
func (a *restAPI) deleteChannelInstance(w http.ResponseWriter, channelID string) {
	// Grammar already validated by HandleChannels before we reach here.
	// Existence check: require the instance to be in cfg.Channels.
	cfg := a.agentLoop.GetConfig()
	inst, exists := cfg.Channels[channelID]
	if !exists {
		jsonErr(w, http.StatusNotFound, "unknown instance")
		return
	}
	// Snapshot credential ref names to delete AFTER the config write.
	chBaseType, _ := config.ParseInstanceKey(channelID)
	var credRefs []string
	for _, field := range channelSensitiveFields[chBaseType] {
		credRefs = append(credRefs, channelCredKey(channelID, field))
	}

	// Snapshot the WhatsApp store path (if applicable) before the config write.
	// We derive the default path the same way init.go does: AgentHomeBasePath()/whatsapp/<instanceID>.
	// If SessionStorePath is explicitly set, use that; otherwise use the derived default.
	var stateDir string
	if chBaseType == "whatsapp" {
		storePath := inst.SessionStorePath
		if storePath == "" {
			storePath = filepath.Join(cfg.AgentHomeBasePath(), "whatsapp", channelID)
		}
		stateDir = storePath
	}

	// Step 2: remove config entry and stale wildcard binding atomically.
	var refreshFailure error
	if err := a.safeUpdateConfigWithDeletedChannels(func(m map[string]any) error {
		channels, _ := m["channels"].(map[string]any)
		if channels != nil {
			delete(channels, channelID)
			if len(channels) == 0 {
				delete(m, "channels")
			} else {
				m["channels"] = channels
			}
		}

		// Remove any stale channel-wildcard binding for this instance (FR-029).
		rawBindings, _ := m["bindings"].([]any)
		if len(rawBindings) > 0 {
			filtered := make([]any, 0, len(rawBindings))
			for _, entry := range rawBindings {
				bMap, ok := entry.(map[string]any)
				if !ok {
					filtered = append(filtered, entry)
					continue
				}
				matchMap, _ := bMap["match"].(map[string]any)
				if matchMap == nil {
					filtered = append(filtered, entry)
					continue
				}
				if isChannelWildcardRaw(matchMap, channelID) {
					continue // drop stale wildcard
				}
				filtered = append(filtered, entry)
			}
			if len(filtered) == 0 {
				delete(m, "bindings")
			} else {
				m["bindings"] = filtered
			}
		}
		return nil
	}, channelID); err != nil {
		var refreshErr *configRefreshError
		if !errors.As(err, &refreshErr) {
			logsafeError("rest: delete channel instance: save config", "id", channelID, "error", err)
			if writeRequestRefusal(w, err) {
				return
			}
			jsonServerFailure(w, http.StatusInternalServerError, "could not save config", err)
			return // pre-persistence failure: no accepted deletion to finalize
		}
		// The removal IS durable. Finish this captured deletion's cleanup and
		// finalizer even when its loaded-state publication failed. Returning
		// here would strand an absent entry behind an unreachable exclusion.
		refreshFailure = err
	}
	// The durable local commit already closed admission. Keep that barrier
	// through captured resource/state cleanup; a failed save changed no pairing.
	defer a.agentLoop.EndPairingDelete(channelID, true)

	// Step 2b (FINAL-REVIEW Medium-High — leaked running channel): reload the
	// manager NOW, after the config entry is removed but BEFORE the credential and
	// state-dir teardown. ChannelManager.Reload stops any channel dropped from the
	// config, so a deleted-while-ENABLED instance's goroutine/connection is torn
	// down instead of continuing to process inbound with credentials we are about
	// to delete. Doing it before the cred/state teardown means Stop() still has the
	// live credentials and store files it may need to close cleanly. In the
	// unit-test environment TriggerReload is a no-op (ErrReloadNotConfigured), so
	// this is safe to call unconditionally.
	if a.agentLoop != nil {
		if confirmed, err := a.triggerReloadAndWaitOutcome(); err != nil {
			// A genuine reload failure means the (now config-less) channel may still
			// be running. Log it but continue the teardown — we must still remove the
			// credentials/state the operator asked to delete, and the config entry is
			// already gone so a subsequent reload will converge.
			slog.Error("rest: delete channel instance: reload after config removal failed",
				"id", channelID, "error", err)
		} else if !confirmed {
			slog.Warn("rest: delete channel instance: reload did not confirm within the poll window; "+
				"the now config-less channel instance may still be running", "id", channelID)
		}
	}

	// Step 3: delete credential store entries. An orphaned encrypted secret left
	// behind against the operator's explicit "delete this instance" intent is a
	// security-relevant outcome (the credential remains recoverable at rest), so a
	// real store fault is escalated to Error (with a correlatable errorId) and
	// surfaced in the audit event via cleanup_failed=true. removeStoredCredential
	// returns nil for not-found keys, so only a genuine I/O/store fault trips this.
	cleanupFailed := false
	for _, refName := range credRefs {
		if err := a.removeStoredCredential(refName); err != nil {
			cleanupFailed = true
			errorID := uuid.NewString()
			slog.Error("rest: delete channel instance: remove credential failed — orphaned encrypted secret",
				"id", channelID, "ref", refName, "error", err, "errorId", errorID)
		}
	}

	// Step 4: remove per-instance state directory (best-effort).
	if stateDir != "" {
		if err := os.RemoveAll(stateDir); err != nil {
			slog.Warn("rest: delete channel instance: remove state dir",
				"id", channelID, "dir", stateDir, "error", err)
		}
	}

	// FINAL-REVIEW MEDIUM: emit an audit event for the destructive delete (ADR-029
	// FR-025 / STRIDE repudiation). A channel-instance delete revokes stored
	// credentials and removes state; it MUST leave an audit trail even on the happy
	// path. cleanup_failed=true flags an orphaned encrypted blob for the operator.
	if a.auditor != nil {
		decision := audit.DecisionAllow
		if cleanupFailed {
			decision = audit.DecisionError
		}
		if err := a.auditor.Log(&audit.Entry{
			Event:    audit.EventChannelInstanceDeleted,
			Decision: decision,
			Details: map[string]any{
				"channel_id":     channelID,
				"type":           chBaseType,
				"cleanup_failed": cleanupFailed,
			},
		}); err != nil {
			slog.Warn("audit write failed", "event", audit.EventChannelInstanceDeleted,
				"channel_id", channelID, "error", err)
		}
	}

	slog.Info("rest: deleted channel instance", "id", channelID, "type", chBaseType, "cleanup_failed", cleanupFailed)
	if refreshFailure != nil {
		jsonServerFailure(w, http.StatusInternalServerError,
			fmt.Sprintf("channel %s removal saved, but the running configuration could not be refreshed", channelID), refreshFailure)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *restAPI) setChannelEnabled(w http.ResponseWriter, channelID string, enabled bool) bool {
	if a.applyChannelEnabled(w, channelID, enabled, channelEnableOptions{requireExisting: !enabled}) == enableFailed {
		return false
	}
	jsonOK(w, gen.ChannelEnabledResponse{Id: channelID, Enabled: enabled})
	return true
}

// enableOutcome is applyChannelEnabled's result. enableFailed means the
// refusal or failure response is already written.
type enableOutcome int

const (
	enableFailed enableOutcome = iota
	enableConfirmed
	enableUnconfirmed // saved; the reload did not confirm within its wait
)

// enableSavedHook is a test seam (gate r4 T2-SF-15): it runs after an
// enable/disable local transaction committed and released both locks. Nil in
// production; deferred work must retain that transaction's exact identity.
var enableSavedHook func(channelID string)

// channelEnableOptions shapes applyChannelEnabled.
type channelEnableOptions struct {
	// requireExisting refuses a missing instance with 404 instead of creating
	// it (a disable, a chat Retry — gate r3 M12).
	requireExisting bool
	retryRequest    *http.Request
	requestID       string
	sessionID       string
	attemptID       *string
	// reservedAttempt is an internal continuation's exact earlier admission.
	reservedAttempt string
	// afterCommit is a post-transaction notification, never readiness/revocation.
	afterCommit func(http.ResponseWriter) bool
}

// applyChannelEnabled saves channelID's enabled flag and reloads so the
// channel starts or stops; it writes only refusal and failure responses.
func (a *restAPI) applyChannelEnabled(w http.ResponseWriter, channelID string, enabled bool, opts channelEnableOptions) enableOutcome {
	baseType, _ := config.ParseInstanceKey(channelID)
	if !validChannelIDs[baseType] {
		jsonErr(w, http.StatusNotFound, fmt.Sprintf("channel %q not found", channelID))
		return enableFailed
	}
	if err := a.saveChannelEnabled(w, channelID, baseType, enabled, opts); err != nil {
		if errors.Is(err, errChannelEnableRefused) {
			return enableFailed
		}
		if errors.Is(err, errChannelAbsent) {
			if opts.retryRequest != nil {
				jsonErr(w, http.StatusNotFound, "this WhatsApp connection no longer exists; nothing was enabled")
				return enableFailed
			}
			jsonErr(w, http.StatusNotFound, fmt.Sprintf("channel %q not found", channelID))
			return enableFailed
		}
		logsafeError("rest: set channel enabled", "channel", channelID, "enabled", enabled, "error", err)
		var refreshErr *configRefreshError
		if errors.As(err, &refreshErr) {
			// The setting IS saved on disk; only the running configuration
			// was not refreshed. Never report it as not saved (gate r4
			// R4-A06). Nothing starts from this request.
			jsonServerFailure(w, http.StatusInternalServerError,
				fmt.Sprintf("channel %s setting saved, but the running configuration could not be refreshed", channelID), err)
			return enableFailed
		}
		if writeRequestRefusal(w, err) {
			return enableFailed
		}
		jsonServerFailure(w, http.StatusInternalServerError, "could not save config", err)
		return enableFailed
	}
	// #358: persisting channels.<id>.enabled via safeUpdateConfigJSON only swaps the
	// in-memory config pointer (refreshConfigAndRewireServices → SwapConfig); it does
	// NOT start or stop the channel. Reload so ChannelManager.Reload applies the diff —
	// starting a newly-enabled channel (e.g. whatsapp_native, which then emits its
	// pairing QR over the whatsapp_pairing WS frame) or stopping a disabled one. The
	// Reload path is crash-safe and name-correct as of #313. triggerReloadAndWait treats an
	// unwired reload pipeline (the unit-test environment) as a no-op and only returns an
	// error on a genuine reload failure, which we surface rather than reporting a false
	// success (the flag persisted but the channel did not start).
	if enableSavedHook != nil {
		enableSavedHook(channelID) // test seam: the window after the save
	}
	if opts.attemptID != nil && *opts.attemptID != "" && !a.agentLoop.CommitPairing(channelID, *opts.attemptID) {
		jsonErr(w, http.StatusInternalServerError, pairingCancelledText)
		return enableFailed
	}
	if opts.afterCommit != nil && !opts.afterCommit(w) {
		return enableFailed
	}
	outcome := enableConfirmed
	if a.agentLoop != nil {
		if confirmed, err := a.triggerReloadAndWaitOutcome(); err != nil {
			verb := "start"
			if !enabled {
				verb = "stop"
			}
			slog.Error("rest: channel reload after enable toggle failed",
				"channel", channelID, "enabled", enabled, "error", err)
			jsonErr(w, http.StatusInternalServerError,
				fmt.Sprintf("channel %s saved but failed to %s. Details are in the server log.", channelID, verb))
			return enableFailed
		} else if !confirmed {
			outcome = enableUnconfirmed
			verb := "start"
			if !enabled {
				verb = "stop"
			}
			slog.Warn("rest: channel reload after enable toggle did not confirm within the poll window; "+
				"channel may not yet have finished attempting to "+verb,
				"channel", channelID, "enabled", enabled)
		}
	}
	return outcome
}

// redactChannelConfig returns a copy of cfg with sensitive fields replaced by a
// "[configured]" marker (never the real secret). Post-#289 the secret lives in
// the credential store and config holds only <field>_ref, so the marker is
// driven by the presence of the ref — this preserves the UI's
// secret-already-set indicator (the inline field is no longer present).
func redactChannelConfig(channelID string, cfg map[string]any) map[string]any {
	out := make(map[string]any, len(cfg))
	for k, v := range cfg {
		out[k] = v
	}
	baseType, _ := config.ParseInstanceKey(channelID)
	for _, field := range channelSensitiveFields[baseType] {
		// A set <field>_ref means a credential is stored → mark configured.
		if ref, _ := out[field+"_ref"].(string); strings.TrimSpace(ref) != "" {
			out[field] = "[configured]"
			continue
		}
		// Legacy/pre-scrub inline value (should be transient): mask, never echo.
		if v, ok := out[field]; ok {
			if s, _ := v.(string); s != "" {
				out[field] = "[configured]"
			} else {
				out[field] = ""
			}
		}
	}
	return out
}

// channelEffectiveType is the saved entry's type, or the type taken from the
// instance key when the entry omits it.
func channelEffectiveType(channelID string, entry map[string]any) string {
	if entry != nil {
		if raw, ok := entry["type"].(string); ok {
			if trimmed := strings.TrimSpace(raw); trimmed != "" {
				return trimmed
			}
		}
	}
	base, _ := config.ParseInstanceKey(channelID)
	return base
}

// presentDiscordMentionOnly adjusts a Discord config map for a settings
// answer only. The shown group_trigger.mention_only is on when either that
// nested value or the old flat mention_only is true, the same rule the
// loader uses. The flat key is left out of the answer. The nested map is
// copied before it is changed, so this never alters the map that was just
// written. Other channel types, and a Discord entry that has neither key,
// are unchanged.
func presentDiscordMentionOnly(channelID string, entry map[string]any) {
	if entry == nil || channelEffectiveType(channelID, entry) != "discord" {
		return
	}
	nested, _ := entry["group_trigger"].(map[string]any)
	flatOn, flatSet := entry["mention_only"].(bool)
	nestedOn, nestedSet := false, false
	if nested != nil {
		nestedOn, nestedSet = nested["mention_only"].(bool)
	}
	if !flatSet && !nestedSet {
		return
	}
	shown := map[string]any{}
	for k, v := range nested {
		shown[k] = v
	}
	shown["mention_only"] = flatOn || nestedOn
	entry["group_trigger"] = shown
	delete(entry, "mention_only")
}

// dropDiscordFlatMentionOnly removes the old flat mention_only key from a
// Discord entry after the request has been merged into it. The delete has
// to follow the merge: a request can send the flat key and group_trigger
// together, and deleting first would let the merge write the flat key back.
// A request that does not carry group_trigger leaves the stored key alone.
// When that flat value is true and the request's group_trigger does not name
// mention_only, the nested value is set true first so the setting stays on.
// A group_trigger that sets mention_only to a boolean, in any letter case,
// keeps that value. A JSON null is not a choice.
func dropDiscordFlatMentionOnly(channelID string, entry, updates map[string]any) {
	if _, carried := updates["group_trigger"]; !carried {
		return
	}
	if channelEffectiveType(channelID, entry) != "discord" {
		return
	}
	if flatOn, _ := entry["mention_only"].(bool); flatOn && !groupTriggerNamesMentionOnly(updates) {
		keepFlatMentionOnlyOn(entry)
	}
	delete(entry, "mention_only")
}

// groupTriggerNamesMentionOnly reports whether the request's group_trigger
// object sets mention_only to a boolean. The name match ignores letter case
// the same way the loader does. A JSON null, or any other non-boolean, is
// not a choice.
func groupTriggerNamesMentionOnly(updates map[string]any) bool {
	nested, ok := updates["group_trigger"].(map[string]any)
	if !ok || nested == nil {
		return false
	}
	for _, key := range foldedKeys(nested, "mention_only") {
		if _, isBool := nested[key].(bool); isBool {
			return true
		}
	}
	return false
}

// keepFlatMentionOnlyOn sets group_trigger.mention_only true on the saved
// entry. A JSON null is replaced with that object. Any other non-object is
// left unchanged so the typed save still rejects it.
func keepFlatMentionOnlyOn(entry map[string]any) {
	raw, present := entry["group_trigger"]
	if present && raw == nil {
		entry["group_trigger"] = map[string]any{"mention_only": true}
		return
	}
	nested, ok := raw.(map[string]any)
	if !ok {
		return
	}
	nested["mention_only"] = true
}

// getChannelConfig handles GET /api/v1/channels/{id}.
// Returns the channel's config with credential fields redacted.
func (a *restAPI) getChannelConfig(w http.ResponseWriter, channelID string) {
	chCfg, err := a.readChannelConfigRaw(channelID)
	if err != nil {
		slog.Error("rest: read config for channel get", "channel", channelID, "error", err)
		jsonServerFailure(w, http.StatusInternalServerError, "could not read config", err)
		return
	}
	presentDiscordMentionOnly(channelID, chCfg)
	jsonOK(w, redactChannelConfig(channelID, chCfg))
}

// channelRequiredFields maps channel base TYPE to fields that must be non-empty
// for the channel to work. Keyed by base TYPE for the same reason as
// channelSensitiveFields — required fields are type-level knowledge, not
// instance-specific. Lookups use config.ParseInstanceKey (ADR-029 Gate 0).
var channelRequiredFields = map[string][]string{
	"telegram":    {"token"},
	"discord":     {"token"},
	"slack":       {"bot_token", "app_token"},
	"feishu":      {"app_id", "app_secret"},
	"matrix":      {"homeserver", "user_id", "access_token"},
	"line":        {"channel_secret", "channel_access_token"},
	"dingtalk":    {"client_id", "client_secret"},
	"qq":          {"app_id", "app_secret"},
	"wecom":       {"bot_id", "secret"},
	"irc":         {"server", "nick"},
	"weixin":      {"token"},
	"whatsapp":    {},
	"google-chat": {},
	// "email" is deliberately absent — see validChannelIDs.
}

// validateChannelConfigComplete reports whether the channel config that would
// result from persisting updates — plus prospectiveRefs, the <field>_ref
// values this request's sensitive fields WOULD resolve to once committed — on
// top of existing (the channel's currently-persisted raw config) satisfies
// channelRequiredFields[baseType]. Returns "" when complete, otherwise a
// "missing required fields: ..." message in the same format testChannel uses
// below (the SPA's mapErrorsToHumanLabels parses it).
//
// Stage 1 of the channel-Test redesign: the backend must prevent persisting
// an incomplete channel config, so callers run this BEFORE any
// credential-store write or config write — a rejection must be a true no-op.
// It deliberately checks <field>_ref PRESENCE, not credentialRefResolves — a
// save must not depend on an unlocked credential store; that liveness concern
// belongs to Test/activation (testChannel), not to "did the operator fill in
// the form".
func validateChannelConfigComplete(
	baseType string,
	existing, updates map[string]any,
	prospectiveRefs map[string]string,
) string {
	merged := make(map[string]any, len(existing)+len(updates)+len(prospectiveRefs))
	for k, v := range existing {
		merged[k] = v
	}
	for k, v := range updates {
		merged[k] = v
	}
	for field, ref := range prospectiveRefs {
		merged[field+"_ref"] = ref
	}
	nonEmpty := func(key string) bool {
		s, _ := merged[key].(string)
		return strings.TrimSpace(s) != ""
	}

	// Google Chat's required config is either/or (mirrors testChannel's
	// special-case below): webhook mode needs webhook_url, bot mode needs
	// service_account_json or service_account_file. channelRequiredFields is a
	// flat AND-list and cannot express that.
	if baseType == "google-chat" {
		if nonEmpty("webhook_url_ref") || nonEmpty("service_account_json_ref") || nonEmpty("service_account_file") {
			return ""
		}
		return "missing required fields: configure webhook_url (webhook mode) or service_account_json / service_account_file (bot mode)"
	}

	sensitive := make(map[string]bool, len(channelSensitiveFields[baseType]))
	for _, f := range channelSensitiveFields[baseType] {
		sensitive[f] = true
	}
	var missing []string
	for _, field := range channelRequiredFields[baseType] {
		if sensitive[field] {
			// A secret required field is satisfied by its <field>_ref resolving
			// to a non-empty value — the secret never lives in config.json.
			if !nonEmpty(field + "_ref") {
				missing = append(missing, field)
			}
			continue
		}
		if !nonEmpty(field) {
			missing = append(missing, field)
		}
	}
	if len(missing) == 0 {
		return ""
	}
	return fmt.Sprintf("missing required fields: %s", strings.Join(missing, ", "))
}

// channelFilesystemPathFields is the set of ChannelInstanceConfig JSON keys that
// hold a filesystem path. They must never be settable through PUT
// /channels/{id}/configure: deleteChannelInstance does os.RemoveAll on the
// derived (or persisted) SessionStorePath, so an attacker-persisted path turns a
// later delete into arbitrary-directory deletion. These are deployment/operator
// concerns, not UI config — configureChannel strips them so the derived default
// is always used. Sourced from a grep of config.ChannelInstanceConfig for
// path-typed string fields (session_store_path, crypto_database_path,
// service_account_file). If a new path-typed field is added to that struct, add
// it here too.
var channelFilesystemPathFields = []string{
	"session_store_path",   // WhatsApp
	"crypto_database_path", // Matrix
	"service_account_file", // Google Chat
}

// configureProtectedKeys are the instance fields /configure refuses, with
// their 400 texts, in check order (FR-023, S-34).
var configureProtectedKeys = []struct{ name, refusal string }{
	{"outbound", "outbound cannot be set via configure; use PUT /api/v1/channels/{id}/outbound"},
	{"workspace_id", "workspace_id cannot be set via configure; use PUT /api/v1/channels/{id}/routing"},
	{"identity", "identity cannot be set via configure; use PUT /api/v1/channels/{id}/routing"},
}

// configureProtectedKeyRefusal returns the 400 text for the first protected
// field any key of updates binds to (any letter case, Unicode folding), or "".
func configureProtectedKeyRefusal(updates map[string]any) string {
	for _, protected := range configureProtectedKeys {
		if len(foldedKeys(updates, protected.name)) > 0 {
			return protected.refusal
		}
	}
	return ""
}

// prepareConfigureUpdates checks and rewrites a Configure request before it is
// merged, and returns the 400 text of the first refusal, or "". It refuses a
// protected field (FR-023) and an allowed-sender field set to null (chief
// ruling C: null is not a list of ids); it drops the Configure response's own
// outcome keys, which are never config (FR-023), and saves allowed-sender
// text as a list of ids (U7).
func prepareConfigureUpdates(updates map[string]any, channelID string) string {
	if refusal := configureProtectedKeyRefusal(updates); refusal != "" {
		return refusal
	}
	if refusal := configureNullAllowListRefusal(updates); refusal != "" {
		return refusal
	}
	dropConfigureOutcomeKeys(updates)
	normalizeConfigureAllowLists(updates, channelID)
	return ""
}

// configureChannel handles PUT /api/v1/channels/{id}/configure.
// Merges the request body fields into the channel's config section (does not overwrite absent fields).
// Returns the updated channel config with credential fields redacted.
func (a *restAPI) configureChannel(w http.ResponseWriter, r *http.Request, channelID string) {
	validateEnabled := a.agentLoop.GetConfig().Gateway.ValidateInbound
	var updates map[string]any
	if !decodeAndValidate(w, r, "ChannelConfigureRequest", &updates, validateEnabled) {
		return
	}
	// Remove reserved fields that must not be set here.
	delete(updates, "enabled")
	// instance_id is a URL/addressing hint in the request body; the {id} path
	// segment is the authoritative instance key in v0.1 (cap-1/type). Never
	// persist it as a config field (it is not part of ChannelInstanceConfig).
	delete(updates, "instance_id")

	// SECURITY (FINAL-REVIEW HIGH — membership-bypass): the request body schema is
	// additionalProperties:true and this handler blind-merges every remaining field
	// into the persisted ChannelInstanceConfig below. Two classes of field must
	// NEVER be settable through /configure or the merge becomes an authorization
	// and filesystem-integrity hole:
	//
	//   1. Workspace binding (workspace_id + identity). Persisting these here binds
	//      the instance to an arbitrary agent WITHOUT the FR-006 CoreTeam-membership
	//      check that lives only in setChannelRouting. An attacker could set
	//      workspace_id + identity{kind:agent,id:<non-member>} to route a
	//      workspace's inbound traffic at an agent that is not on its team
	//      (IsWorkspaceBound() would then be true and ResolveRoute would honor it).
	//      Binding MUST go through PUT /channels/{id}/routing, which validates the
	//      workspace, the agent, worker-ness, and CoreTeam membership. Reject
	//      (not silently strip) so a client using the wrong endpoint gets told.
	//
	//   2. Filesystem-path fields (session_store_path, crypto_database_path,
	//      service_account_file). deleteChannelInstance calls os.RemoveAll on the
	//      instance's SessionStorePath; a caller who persists an attacker-chosen
	//      path here turns a later delete into arbitrary-directory deletion. These
	//      paths are operator/deployment concerns, not UI-settable config — strip
	//      them so the derived-default path is always used.
	//
	// FR-023: every spelling encoding/json would bind to a protected field is
	// refused (folded like jsonFoldKey), and so is outbound, which only the
	// dedicated writer PUT /channels/{id}/outbound may change.
	if refusal := prepareConfigureUpdates(updates, channelID); refusal != "" {
		jsonErr(w, http.StatusBadRequest, refusal)
		return
	}
	// Filesystem-path fields (grep of config.ChannelInstanceConfig for path-typed
	// fields: session_store_path [WhatsApp], crypto_database_path [Matrix],
	// service_account_file [Google Chat]). Stripped, not rejected — they are not
	// part of the UI configure surface, so a stray value is silently ignored
	// rather than failing an otherwise-valid save.
	for _, pathField := range channelFilesystemPathFields {
		delete(updates, pathField)
	}

	// SEC-23 / #289: route secret fields into the encrypted credential store and
	// persist only their <field>_ref in config.json. Every channel constructor
	// reads its secret via the *_ref (e.g. token_ref); an inline plaintext secret
	// is both a plaintext-at-rest violation AND unreadable by the constructor —
	// so a UI-configured token-based channel would never start.
	// Sensitive-field lookup uses the base type (ADR-029 Gate 0): per-instance
	// keys like "whatsapp.eu" use the same type-level field set as "whatsapp".
	chBaseType, _ := config.ParseInstanceKey(channelID)

	// Phase A — classify (zero I/O). Every present sensitive field is either a
	// "clear" (empty/whitespace value) or a "store" (non-empty value), recorded
	// as an action plus the prospective <field>_ref it would produce. Nothing
	// is written to the credential store or config.json here, so a rejection in
	// Phase B below leaves the save a true no-op.
	type sensitiveAction struct {
		field   string
		refName string // channelCredKey(channelID, field)
		secret  string // raw value to store; unused when clear
		clear   bool
	}
	var actions []sensitiveAction
	prospectiveRefs := make(map[string]string, len(channelSensitiveFields[chBaseType]))
	for _, field := range channelSensitiveFields[chBaseType] {
		raw, present := updates[field]
		if !present {
			continue
		}
		secret, isStr := raw.(string)
		if !isStr && raw != nil {
			// A non-string, non-null secret (e.g. {"token": 123}) would collapse to
			// "" and be misread as a clear — reject it instead of silently revoking.
			jsonErr(w, http.StatusBadRequest, fmt.Sprintf("%s must be a string", field))
			return
		}
		refName := channelCredKey(channelID, field)
		if strings.TrimSpace(secret) == "" {
			actions = append(actions, sensitiveAction{field: field, refName: refName, clear: true})
			prospectiveRefs[field] = ""
			continue
		}
		actions = append(actions, sensitiveAction{field: field, refName: refName, secret: secret})
		prospectiveRefs[field] = refName
	}

	// Phase B — validate BEFORE any I/O. The backend must prevent persisting an
	// incomplete channel config (Stage 1 of the channel-Test redesign): a save
	// that would leave the channel unable to construct is rejected here, before
	// any credential is stored or config.json is touched. existing is the
	// channel's currently-persisted raw config ({} for a not-yet-configured
	// instance); prospectiveRefs overlays what this request's sensitive fields
	// would resolve to if committed.
	existing, err := a.readChannelConfigRaw(channelID)
	if err != nil {
		slog.Error("rest: read config for channel configure validation", "channel", channelID, "error", err)
		jsonServerFailure(w, http.StatusInternalServerError, "could not read config", err)
		return
	}
	if msg := validateChannelConfigComplete(chBaseType, existing, updates, prospectiveRefs); msg != "" {
		jsonErr(w, http.StatusBadRequest, msg)
		return
	}

	// Phase C — execute. Validation passed: perform the credential-store writes
	// and the config-file merge (unchanged from the pre-restructure behavior).
	//
	// FR-056: every failure below is classified by what this request durably
	// changed — storedCount tracks the credentials already in the store. A
	// stored credential sets the pending-application marker (FR-050 leg 5)
	// right after its store when the saved configuration already selects its
	// reference, otherwise only once the write has made the configuration
	// select it.
	beforeCfg := a.agentLoop.GetConfig()
	var clearedRefs []string // credentials to delete AFTER the config write commits
	storedCount, markAfterWrite := 0, 0
	for _, act := range actions {
		delete(updates, act.field) // never persist the inline plaintext
		refField := act.field + "_ref"
		if act.clear {
			// Clearing: drop the ref now, but delete the stored credential only
			// AFTER the config write commits (below). Deleting first would strand
			// the channel pointing at a missing credential if the config write fails.
			updates[refField] = ""
			clearedRefs = append(clearedRefs, act.refName)
			continue
		}
		if err := configureStoreCredential(a, act.refName, act.secret); err != nil {
			code := gen.ChannelConfigureErrorCodeCouldNotSave
			if storedCount > 0 {
				code = gen.ChannelConfigureErrorCodeCredentialSavedNotSaved
			}
			writeConfigureFailure(w, channelID, code, "could not store the "+act.field+" credential", err)
			return
		}
		storedCount++
		if selected, _ := existing[refField].(string); selected == act.refName {
			a.markCredentialsPending(channelID, 1)
		} else {
			markAfterWrite++
		}
		updates[refField] = act.refName
	}

	var updatedCh map[string]any
	if err := a.safeUpdateConfigJSON(func(m map[string]any) error {
		channels, _ := m["channels"].(map[string]any)
		if channels == nil {
			channels = map[string]any{}
			m["channels"] = channels
		}
		ch, _ := channels[channelID].(map[string]any)
		if ch == nil {
			ch = map[string]any{}
		}
		for k, v := range updates {
			ch[k] = v
		}
		// Persist the type discriminator: for a bare type key ("whatsapp") the
		// base type equals the key; for a namespaced instance key ("whatsapp.eu")
		// the type is the pre-dot segment (ADR-029 Gate 0 / FR-017).
		ch["type"] = chBaseType
		// Invariant (#289/SEC-23): a known secret field is never stored inline in
		// config.json — it lives only in the credential store via its <field>_ref.
		// This also scrubs any stale plaintext left by the pre-#289 blind merge.
		for _, field := range channelSensitiveFields[chBaseType] {
			delete(ch, field)
		}
		dropDiscordFlatMentionOnly(channelID, ch, updates)
		channels[channelID] = ch
		updatedCh = ch
		return nil
	}); err != nil {
		code := configureWriteFailureCode(err, storedCount)
		if code == gen.ChannelConfigureErrorCodeSavedNotRefreshed {
			// The file now selects this request's references (FR-050 (i));
			// no RequestRestart, no reload (T-6b).
			a.markCredentialsPending(channelID, markAfterWrite)
		}
		// §3.4 D9 route 7: a refusal with no credential stored is a plain 400;
		// with one stored, the coded 500 below carries the refusal text.
		if code == gen.ChannelConfigureErrorCodeCouldNotSave && writeRequestRefusal(w, err) {
			return
		}
		writeConfigureFailure(w, channelID, code, "", err)
		return
	}
	a.markCredentialsPending(channelID, markAfterWrite)

	// Config (with cleared refs) is durable now — delete the now-unreferenced
	// credentials. A failure here only leaves an orphaned encrypted blob (the ref
	// is already gone), so log rather than fail the already-committed request.
	credentialCleanupFailed := false
	for _, refName := range clearedRefs {
		if err := a.removeStoredCredential(refName); err != nil {
			credentialCleanupFailed = true
			slog.Error("rest: delete cleared channel credential", "channel", channelID, "ref", refName, "error", err)
		}
	}

	a.auditChannelConfigured(channelID, chBaseType, updates, credentialCleanupFailed)

	// FR-050/FR-052: restart from desired-vs-applied state and report the
	// true outcome (T-6).
	applied := a.applyConfiguredChannel(channelID, beforeCfg, storedCount > 0)
	presentDiscordMentionOnly(channelID, updatedCh)
	jsonOK(w, configureResponse(redactChannelConfig(channelID, updatedCh), applied))
}

// auditChannelConfigured records configureChannel's audit entry.
//
// FINAL-REVIEW HIGH — configureChannel had no audit trail for a mutating,
// credential-touching config write (unlike its sibling deleteChannelInstance,
// which emits EventChannelInstanceDeleted). A configure call can create,
// rotate, or clear stored encrypted secrets and change arbitrary instance
// fields, so it MUST leave an audit trail even on the happy path.
// updates' keys (never values) are logged — secrets have already been
// stripped and replaced with *_ref entries by configureChannel's Phase C.
//
// Cross-cutting interaction (intentional, fail-closed tradeoff — see the
// matching note in pkg/gateway/gateway.go's executeReload, next to
// "Cross-cutting interaction"): configureChannel's safeUpdateConfigJSON write
// triggers an async config reload via the file-watcher (HotReload
// defaults to true, pkg/config/defaults.go). executeReload's credential
// check runs against ALL enabled channels, not just this one, so this
// DecisionAllow audit entry (recorded because THIS handler's own write
// succeeded) can be followed moments later by executeReload rejecting
// the reload — and rolling back this channel's newly-saved config in
// memory — because a DIFFERENT, unrelated enabled channel's credential
// ref fails to resolve. There is no correlation ID between this audit
// entry and that later rejection. This is desired behavior (fail closed
// rather than silently run a channel with a broken credential), not a
// bug: an operator who wants to know whether their save actually "stuck"
// checks GET /health's reloadDegraded-driven 503 (surfaces
// runningServices.reloadError) alongside the gateway logs, not this
// audit event alone.
func (a *restAPI) auditChannelConfigured(channelID, chBaseType string, updates map[string]any, cleanupFailed bool) {
	if a.auditor == nil {
		return
	}
	decision := audit.DecisionAllow
	if cleanupFailed {
		decision = audit.DecisionError
	}
	touchedFields := make([]string, 0, len(updates))
	for k := range updates {
		touchedFields = append(touchedFields, k)
	}
	sort.Strings(touchedFields)
	if err := a.auditor.Log(&audit.Entry{
		Event:    audit.EventChannelInstanceConfigured,
		Decision: decision,
		Details: map[string]any{
			"channel_id":     channelID,
			"type":           chBaseType,
			"fields":         touchedFields,
			"cleanup_failed": cleanupFailed,
		},
	}); err != nil {
		slog.Warn("audit write failed", "event", audit.EventChannelInstanceConfigured, "error", err)
	}
}

// testChannel handles POST /api/v1/channels/{id}/test.
// For v1.0: verifies required credential fields are configured without starting the channel.
func (a *restAPI) testChannel(w http.ResponseWriter, channelID string) {
	chCfg, err := a.readChannelConfigRaw(channelID)
	if err != nil {
		slog.Error("rest: read config for channel test", "channel", channelID, "error", err)
		jsonServerFailure(w, http.StatusInternalServerError, "could not read config", err)
		return
	}

	// Use the base channel type for type-level field lookups (ADR-029 Gate 0).
	testBaseType, _ := config.ParseInstanceKey(channelID)

	// Google Chat's required config is either/or (see NewGoogleChatChannel):
	// webhook mode needs webhook_url, bot mode needs service_account_json or
	// service_account_file. channelRequiredFields is a flat AND-list and
	// cannot express that — leaving it {} let "Test" report success on a
	// completely blank instance. Give it its own branch instead of the
	// generic required-fields loop below.
	if testBaseType == "google-chat" {
		webhookRef, _ := chCfg["webhook_url_ref"].(string)
		hasWebhook, err := a.credentialRefResolves(webhookRef)
		if err != nil {
			slog.Error(
				"rest: channel test credential check",
				"channel",
				channelID,
				"field",
				"webhook_url",
				"error",
				err,
			)
			jsonOK(w, gen.ChannelTestResponse{
				Success: false,
				Message: "credential store unavailable — unlock it (set OMNIPUS_MASTER_KEY) and retry",
			})
			return
		}
		saJSONRef, _ := chCfg["service_account_json_ref"].(string)
		hasSAJSON, err := a.credentialRefResolves(saJSONRef)
		if err != nil {
			slog.Error(
				"rest: channel test credential check",
				"channel",
				channelID,
				"field",
				"service_account_json",
				"error",
				err,
			)
			jsonOK(w, gen.ChannelTestResponse{
				Success: false,
				Message: "credential store unavailable — unlock it (set OMNIPUS_MASTER_KEY) and retry",
			})
			return
		}
		saFile, _ := chCfg["service_account_file"].(string)
		hasSAFile := strings.TrimSpace(saFile) != ""

		if !hasWebhook && !hasSAJSON && !hasSAFile {
			jsonOK(w, gen.ChannelTestResponse{
				Success: false,
				Message: "missing required fields: configure webhook_url (webhook mode) or service_account_json / service_account_file (bot mode)",
			})
			return
		}
		jsonOK(w, gen.ChannelTestResponse{
			Success: true,
			Message: fmt.Sprintf("channel %q is configured", channelID),
		})
		return
	}

	required := channelRequiredFields[testBaseType]
	sensitive := make(map[string]bool, len(channelSensitiveFields[testBaseType]))
	for _, f := range channelSensitiveFields[testBaseType] {
		sensitive[f] = true
	}
	var missing []string
	for _, field := range required {
		if sensitive[field] {
			// #289: a secret required field is satisfied by its <field>_ref
			// resolving in the credential store, NOT by an inline value — the
			// secret never lives in config.json. Checking the inline field here
			// (the old behavior) made "Test" report success for channels that
			// could never activate.
			ref, _ := chCfg[field+"_ref"].(string)
			ok, err := a.credentialRefResolves(ref)
			if err != nil {
				// Store fault (locked / wrong key / I/O) — distinct from a missing
				// secret. Reporting it as "missing" would tell the user to re-enter
				// a credential that is already correct, so surface it as its own state.
				slog.Error("rest: channel test credential check", "channel", channelID, "field", field, "error", err)
				jsonOK(w, gen.ChannelTestResponse{
					Success: false,
					Message: "credential store unavailable — unlock it (set OMNIPUS_MASTER_KEY) and retry",
				})
				return
			}
			if !ok {
				missing = append(missing, field)
			}
			continue
		}
		if v, vOk := chCfg[field].(string); !vOk || v == "" {
			missing = append(missing, field)
		}
	}
	if len(missing) > 0 {
		jsonOK(w, gen.ChannelTestResponse{
			Success: false,
			Message: fmt.Sprintf("missing required fields: %s", strings.Join(missing, ", ")),
		})
		return
	}
	jsonOK(w, gen.ChannelTestResponse{
		Success: true,
		Message: fmt.Sprintf("channel %q is configured", channelID),
	})
}

// countEnabledChannels returns the number of non-webchat channels currently enabled in cfg.
func countEnabledChannels(cfg *config.Config) int {
	count := 0
	for _, inst := range cfg.Channels {
		if inst.Enabled {
			count++
		}
	}
	return count
}
