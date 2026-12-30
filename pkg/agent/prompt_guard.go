// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// prompt_guard.go — SEC-25 trust classification for tool results.
//
// The guard marks results from outside the agent's trust boundary before they
// reach the model. Each entry says whether High replaces the text (true) or
// marks it as Medium does (false).
var untrustedToolResults = map[string]bool{
	"search_web":            true,
	"fetch_url":             true,
	"read_file":             true,
	"browser_navigate":      true,
	"browser_click":         true,
	"browser_type":          true,
	"browser_press_key":     true,
	"browser_select_option": true,
	"browser_upload_file":   true,
	"browser_handle_dialog": true,
	"browser_get_text":      true,
	"browser_wait":          true,
	"browser_evaluate":      true,
	"browser_snapshot":      false,
	"browser_hover":         false,
	"browser_list_tabs":     false,
	"browser_switch_tab":    false,
	"browser_open_tab":      false,
	"browser_close_tab":     false,
	"browser_handover":      false,
	"browser_login":         false,
	// browser_screenshot keeps its existing treatment for image results.
	// browser_steps carries the individual step results with their own marks.
}

// isUntrustedToolResult returns true when the given tool name produces
// output that should be passed through the prompt guard before being shown
// to the LLM (SEC-25). Returns false for internal tools (bash, delegate, etc.)
// whose output is trusted and must not be mutated.
//
// The check is case-sensitive because tool names in the registry are
// case-sensitive.
func isUntrustedToolResult(toolName string) bool {
	_, ok := untrustedToolResults[toolName]
	return ok
}
