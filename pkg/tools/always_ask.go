package tools

import (
	"encoding/json"
	"errors"
	"sort"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// Always-ask mark (channels-spec-r8, FR-036, FR-038, T-10; founder Q22 B).
// resolveEffectivePolicyWith skips the God Mode floor for a listed tool and
// turns its allow verdict into ask; the agent consent layer never consults or
// records a standing grant for it; the approval endpoint refuses its lasting
// allow action; and the policy writers refuse to store allow for it.

// AlwaysAskTools is the fixed list of tools that always ask for a fresh
// approval, also in God Mode, and whose approvals are never remembered.
var AlwaysAskTools = []string{"set_channel_outbound"}

// GodModeAskToolList is the God Mode list: the tools whose stored settings
// God Mode does not lift. Their stored settings count as without God Mode, so
// Ask asks, Deny refuses and a person's own Allow runs. Unlike AlwaysAskTools
// this list does not refuse a stored Allow, and it does not touch approvals or
// grants of its own; its only effects are the one condition in
// resolveEffectivePolicyWith and the asks_in_god_mode flag the tool registry
// reports.
var GodModeAskToolList = []string{
	"add_mcp_server",
	"connect_channel",
	"connect_mailbox",
	"configure_channel",
	"delete_workspace",
	"enable_channel",
	"remove_mcp_server",
	"remove_secret",
	"reply",
	"select_secret_version",
	"send_email",
	"set_channel_outbound",
}

// GodModeSettingNote is the sentence in the description of every tool on the
// God Mode list. set_channel_outbound has a stricter sentence of its own.
const GodModeSettingNote = " Its stored setting counts in God Mode too."

// AlwaysAskAllowRefusal is the refusal every policy writer and the approval
// endpoint return when asked to store or grant a lasting allow for a listed
// tool (FR-037, FR-038, T-10 rows 15 and 16).
func AlwaysAskAllowRefusal(name string) string {
	return name + " always asks for approval; it can be set to ask or deny, not allow"
}

// IsAlwaysAsk reports whether name is in AlwaysAskTools (exact match, no
// prefix or case folding).
func IsAlwaysAsk(name string) bool {
	for _, listed := range AlwaysAskTools {
		if listed == name {
			return true
		}
	}
	return false
}

// AsksInGodMode reports whether name is on the God Mode list: God Mode does
// not lift its stored settings (exact match, no prefix or case folding).
func AsksInGodMode(name string) bool {
	for _, listed := range GodModeAskToolList {
		if listed == name {
			return true
		}
	}
	return false
}

// GodModeAskTools returns a sorted copy of the God Mode list, for the
// registry's asks_in_god_mode flag and the God Mode note.
func GodModeAskTools() []string {
	out := append([]string(nil), GodModeAskToolList...)
	sort.Strings(out)
	return out
}

// AlwaysAskAllowViolation reports the first always-ask tool (in AlwaysAskTools
// order) that policies would store as allow. Every tool-policy writer refuses
// such a write with AlwaysAskAllowRefusal before saving anything (FR-037).
func AlwaysAskAllowViolation[V ~string](policies map[string]V) (string, bool) {
	for _, name := range AlwaysAskTools {
		if value, ok := policies[name]; ok && string(value) == string(config.ToolPolicyAllow) {
			return name, true
		}
	}
	return "", false
}

// alwaysAskRepairRefusal is the registry's refusal when an always-ask call's
// arguments would need template-token repair after approval (channels
// security S1): approved arguments are never rewritten, so nothing runs and
// nothing is saved. A change tool's refusal carries the FR-030 envelope.
func alwaysAskRepairRefusal(tool Tool, name string) *ToolResult {
	const message = "the arguments contain leaked tool-call template text and would have to be rewritten " +
		"after approval; an always-ask call runs only exactly what was approved, so nothing was saved"
	raw, err := json.Marshal(map[string]any{
		"success": false,
		"error": map[string]any{
			"code":       "INVALID_INPUT",
			"message":    message,
			"suggestion": "Make the call again with clean arguments; it will ask for a new approval",
		},
	})
	if err != nil {
		raw = []byte(`{"success":false,"error":{"code":"INVALID_INPUT"}}`)
	}
	refusal := ErrorResult(string(raw)).WithError(errors.New("always-ask arguments needed repair after approval"))
	if _, isChange := tool.(ChangeTool); isChange {
		refusal = FinalizeChangeResult(name, refusal)
	}
	return refusal
}
