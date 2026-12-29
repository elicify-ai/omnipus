// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

// Starting levels of tools (Skills & Tools C-6, Dataset D7). A fresh install,
// and the self-heal for a tool or server with no stored level, start from
// these rows: the 37 tools below Full, serve_web Name and short description,
// every other static tool and every MCP server Hidden.

// fullStartingLevelTools start at the full level. It is the list the old
// manifest sent in full (ADR-071/ADR-090, pkg/tools/manifest.go at
// 4e34afa416), plus request_secret, so that an agent always sees the card for
// a login.
var fullStartingLevelTools = map[string]struct{}{
	"AskUserQuestion": {}, "Skill": {}, "append_file": {}, "bash": {},
	"create_plan": {}, "create_task": {}, "delegate": {}, "edit_file": {},
	"execute_plan": {}, "fetch_url": {}, "get_workspace": {}, "goal_claim": {},
	"grep": {}, "inspect_session": {}, "library_list": {}, "library_read": {},
	"list_agents": {}, "list_directory": {}, "list_jobs": {}, "list_mounts": {},
	"list_tasks": {}, "message_parent": {}, "plan_correct": {}, "read_file": {},
	"recall_conversation": {}, "recall_memory": {}, "remember": {}, "request_secret": {}, "search_web": {},
	"answer_request": {}, "send_file": {}, "send_message": {}, "set_goal": {}, "set_todos": {},
	"stop_plan": {}, "update_task": {}, "write_file": {},
}

// nameAndDescriptionStartingTools start at Name and short description.
var nameAndDescriptionStartingTools = map[string]struct{}{"serve_web": {}, "create_image": {}}

// staticToolStartingLevel is the starting level of a static tool: a locked
// tool's fixed level, Full for the tools above, Name and short description
// for serve_web, Hidden for the rest.
func staticToolStartingLevel(name string) string {
	if lvl, ok := LockedToolVisibility(name); ok {
		return lvl
	}
	if _, ok := fullStartingLevelTools[name]; ok {
		return VisibilityFull
	}
	if _, ok := nameAndDescriptionStartingTools[name]; ok {
		return VisibilityNameAndDescription
	}
	return VisibilityHidden
}

// ResolveToolVisibility returns the stored level of a tool: a locked tool's
// fixed level, else the exact key, else the most specific wildcard key
// (mcp_<server>_*), else hidden (a tool with no stored level is still
// findable through ToolSearch; the self-heal gives every catalog tool a
// level).
func ResolveToolVisibility(name string, visibility map[string]string) string {
	if lvl, ok := LockedToolVisibility(name); ok {
		return lvl
	}
	if v := string(ResolvePolicyFromMap(name, visibility)); IsModelVisibility(v) {
		return v
	}
	return VisibilityHidden
}

// SkillLoadKey returns the C-23 key whose permission applies to a load of
// slug (C-19): a granted installed skill wins over a same-slug project skill
// (pkg/skills/shelf.go::ResolveSkillName, ADR-072 D4.2); otherwise the
// project skill of projectWorkspace runs, under its own key. "" when nothing
// resolves.
func SkillLoadKey(slug string, grantedInstalled bool, projectWorkspace string) string {
	if grantedInstalled {
		return NormalizeSkillKey(slug)
	}
	if projectWorkspace != "" {
		return ProjectSkillKey(projectWorkspace, slug)
	}
	return ""
}

// FreshInstallToolLevel is the starting level of a static tool with no
// stored level (D7 row 18): Full for the 37 tools above and the locked
// tools, Name and short description for serve_web, Hidden for the rest.
func FreshInstallToolLevel(name string) string {
	return staticToolStartingLevel(name)
}

// FreshInstallServerLevel is the starting level of an MCP server with no
// stored level: Hidden.
func FreshInstallServerLevel() string { return VisibilityHidden }
