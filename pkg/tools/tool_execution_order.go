package tools

import (
	"context"
	"maps"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// ToolExecutionOrder describes scheduling, not permission to use a tool.
type ToolExecutionOrder uint8

const (
	ToolTogether ToolExecutionOrder = iota
	ToolKeyed
	ToolOrdered
)

var toolExecutionOrder = map[string]ToolExecutionOrder{
	"AskUserQuestion":           ToolOrdered,
	"Skill":                     ToolOrdered,
	"ToolSearch":                ToolOrdered,
	"add_mcp_server":            ToolOrdered,
	"answer_request":            ToolOrdered,
	"append_file":               ToolKeyed,
	"bash":                      ToolOrdered,
	"browser_click":             ToolOrdered,
	"browser_close_tab":         ToolOrdered,
	"browser_evaluate":          ToolOrdered,
	"browser_get_text":          ToolOrdered,
	"browser_handle_dialog":     ToolOrdered,
	"browser_handover":          ToolOrdered,
	"browser_hover":             ToolOrdered,
	"browser_list_tabs":         ToolOrdered,
	"browser_login":             ToolOrdered,
	"browser_navigate":          ToolOrdered,
	"browser_open_tab":          ToolOrdered,
	"browser_press_key":         ToolOrdered,
	"browser_screenshot":        ToolOrdered,
	"browser_select_option":     ToolOrdered,
	"browser_snapshot":          ToolOrdered,
	"browser_steps":             ToolOrdered,
	"browser_switch_tab":        ToolOrdered,
	"browser_type":              ToolOrdered,
	"browser_upload_file":       ToolOrdered,
	"browser_wait":              ToolOrdered,
	"configure_channel":         ToolOrdered,
	"configure_provider":        ToolOrdered,
	"connect_channel":           ToolOrdered,
	"create_agent":              ToolOrdered,
	"create_email_draft":        ToolOrdered,
	"create_image":              ToolTogether,
	"create_plan":               ToolOrdered,
	"create_task":               ToolOrdered,
	"create_workspace":          ToolOrdered,
	"delegate":                  ToolOrdered,
	"delete_agent":              ToolOrdered,
	"delete_task":               ToolOrdered,
	"delete_workspace":          ToolOrdered,
	"disable_channel":           ToolOrdered,
	"download_email_attachment": ToolOrdered,
	"edit_file":                 ToolKeyed,
	"edit_skill":                ToolOrdered,
	"enable_channel":            ToolOrdered,
	"environment_setup":         ToolOrdered,
	"execute_plan":              ToolOrdered,
	"fetch_url":                 ToolTogether,
	"find_skills":               ToolTogether,
	"get_agent":                 ToolTogether,
	"get_config":                ToolTogether,
	"get_goal":                  ToolTogether,
	"get_plan":                  ToolTogether,
	"get_skill":                 ToolOrdered,
	"get_task":                  ToolTogether,
	"get_usage":                 ToolTogether,
	"get_workspace":             ToolTogether,
	"goal_claim":                ToolOrdered,
	"grep":                      ToolTogether,
	"inspect_session":           ToolTogether,
	"install_skill":             ToolOrdered,
	"knowledge_base_create":     ToolOrdered,
	"knowledge_configure":       ToolOrdered,
	"knowledge_describe":        ToolTogether,
	"knowledge_edit":            ToolKeyed,
	"knowledge_find":            ToolTogether,
	"knowledge_list":            ToolTogether,
	"knowledge_read":            ToolTogether,
	"knowledge_restructure":     ToolOrdered,
	"library_list":              ToolTogether,
	"library_read":              ToolTogether,
	"list_agents":               ToolTogether,
	"list_channels":             ToolTogether,
	"list_directory":            ToolTogether,
	"list_email_attachments":    ToolTogether,
	"list_jobs":                 ToolTogether,
	"list_mcp_servers":          ToolTogether,
	"list_models":               ToolOrdered,
	"list_mounts":               ToolTogether,
	"list_providers":            ToolTogether,
	"list_secrets":              ToolOrdered,
	"list_skills":               ToolOrdered,
	"list_tasks":                ToolTogether,
	"list_workspaces":           ToolTogether,
	"message_parent":            ToolOrdered,
	"plan_correct":              ToolOrdered,
	"preview_document":          ToolOrdered,
	"read_email_attachment":     ToolTogether,
	"read_file":                 ToolTogether,
	"read_inbox":                ToolTogether,
	"read_message":              ToolOrdered,
	"recall_conversation":       ToolOrdered,
	"recall_memory":             ToolTogether,
	"remember":                  ToolTogether,
	"remove_mcp_server":         ToolOrdered,
	"remove_secret":             ToolOrdered,
	"reply":                     ToolOrdered,
	"request_mount":             ToolOrdered,
	"request_secret":            ToolOrdered,
	"run_doctor":                ToolTogether,
	"run_retrospective":         ToolOrdered,
	"run_task":                  ToolOrdered,
	"search_email":              ToolTogether,
	"search_web":                ToolTogether,
	"select_secret_version":     ToolOrdered,
	"send_email":                ToolOrdered,
	"send_file":                 ToolOrdered,
	"send_message":              ToolOrdered,
	"serve_web":                 ToolOrdered,
	"set_agent_permissions":     ToolOrdered,
	"set_channel_outbound":      ToolOrdered,
	"set_config":                ToolOrdered,
	"set_goal":                  ToolOrdered,
	"set_todos":                 ToolOrdered,
	"show_to_user":              ToolOrdered,
	"stop_plan":                 ToolOrdered,
	"test_channel":              ToolOrdered,
	"test_provider":             ToolOrdered,
	"update_agent":              ToolOrdered,
	"update_plan":               ToolOrdered,
	"update_task":               ToolOrdered,
	"update_workspace":          ToolOrdered,
	"write_file":                ToolKeyed,
}

// ToolExecutionOrderTable returns a copy of the exact-name builtin inventory.
func ToolExecutionOrderTable() map[string]ToolExecutionOrder {
	return maps.Clone(toolExecutionOrder)
}

// ToolExecutionOrderFor resolves the static class and any argument mode.
// A keyed call still needs an authorized target before it can run together.
func ToolExecutionOrderFor(name string, args map[string]any) ToolExecutionOrder {
	order, ok := toolExecutionOrder[name]
	if !ok {
		return ToolOrdered
	}
	if name == "knowledge_edit" {
		op, _ := args["op"].(string)
		if op != "append_section" && op != "replace_body" {
			return ToolOrdered
		}
	}
	return order
}

// FileTargetsForOrdering uses the prepared call's final context and arguments.
// A missing or unauthorized target is a barrier, not a permission decision:
// execution still uses the normal tool, grants, approval pin and path checks.
func (p *PreparedToolExecution) FileTargetsForOrdering() ([]string, bool) {
	path, _ := p.args["path"].(string)
	switch tool := p.tool.(type) {
	case *WriteFileTool:
		return fileChangeOrderingTarget(p.ctx, tool.changePath(path))
	case *EditFileTool:
		return fileChangeOrderingTarget(p.ctx, tool.changePath(path))
	case *AppendFileTool:
		return fileChangeOrderingTarget(p.ctx, tool.changePath(path))
	case *ReadFileTool:
		return readOrderingTarget(p.ctx, tool, path)
	case *LibraryReadTool:
		joined, err := joinLibraryPath(path)
		if err != nil {
			return nil, false
		}
		return readOrderingTarget(p.ctx, tool.inner, joined)
	case interface {
		NotePathForOrdering(ctx context.Context, args map[string]any) (string, bool)
	}:
		abs, ok := tool.NotePathForOrdering(p.ctx, p.args)
		if !ok || abs == "" {
			return nil, false
		}
		return []string{FilePathKey(abs)}, true
	case *CreateImageTool:
		asked, err := parseImageArgs(p.args)
		if err != nil {
			return nil, false
		}
		return imageReadOrderingTargets(p.ctx, tool, asked.paths)
	default:
		return nil, true
	}
}

// PictureFolderForOrdering returns the authorized output folder, if this call
// makes a picture. The filename is selected at settlement, not here.
func (p *PreparedToolExecution) PictureFolderForOrdering() (string, bool) {
	t, picture := p.tool.(*CreateImageTool)
	if !picture {
		return "", true
	}
	policy, err := ResolveTurnFSPolicy(p.ctx, t.deps.AgentHome, t.deps.Restrict)
	if err != nil {
		return "", false
	}
	folder, err := resolveAutoCheckedPath(p.ctx, policy, t.Name(), FSOpWrite, createImageFolder, nil, fspolicy.PathGrantAccessWrite)
	if err != nil {
		return "", false
	}
	realPath, ok := orderingRealPath(folder)
	if !ok {
		return "", false
	}
	return FilePathKey(realPath), true
}

func fileChangeOrderingTarget(ctx context.Context, path fileChangePath) ([]string, bool) {
	if path.path == "" {
		return nil, false
	}
	handle, _, refusal := path.authorize(ctx)
	if refusal != nil {
		return nil, false
	}
	realPath, ok := orderingRealPath(handle)
	if pin, pinned := ApprovalPinFrom(ctx).(fileChangeApprovalPin); pinned && realPath != pin.realPath {
		return nil, false
	}
	if !ok {
		return nil, false
	}
	return []string{FilePathKey(realPath)}, true
}

func readOrderingTarget(ctx context.Context, tool *ReadFileTool, path string) ([]string, bool) {
	if path == "" || tool == nil {
		return nil, false
	}
	policy, err := ResolveTurnFSPolicy(ctx, tool.agentHome, tool.restrict)
	if err != nil || (policy.WorkDir != "" && guardMetadataPath(policy.WorkDir, path, "read") != nil) {
		return nil, false
	}
	handle, err := resolveAutoCheckedPath(ctx, policy, tool.Name(), FSOpRead, path, tool.patterns, fspolicy.PathGrantAccessRead)
	if err != nil {
		return nil, false
	}
	realPath, ok := orderingRealPath(handle)
	if !ok {
		return nil, false
	}
	return []string{FilePathKey(realPath)}, true
}

func imageReadOrderingTargets(ctx context.Context, tool *CreateImageTool, paths []string) ([]string, bool) {
	if len(paths) == 0 {
		return nil, true
	}
	policy, err := ResolveTurnFSPolicy(ctx, tool.deps.AgentHome, tool.deps.Restrict)
	if err != nil {
		return nil, false
	}
	keys := make([]string, 0, len(paths))
	for _, path := range paths {
		handle, err := resolveAutoCheckedPath(ctx, policy, tool.Name(), FSOpSend, path, tool.deps.AllowPaths, fspolicy.PathGrantAccessRead)
		if err != nil {
			return nil, false
		}
		realPath, ok := orderingRealPath(handle)
		if !ok {
			return nil, false
		}
		keys = append(keys, FilePathKey(realPath))
	}
	return keys, true
}

func orderingRealPath(handle *PathHandle) (string, bool) {
	realPath, err := handle.RealPath()
	closeErr := handle.Close()
	return realPath, err == nil && closeErr == nil && realPath != ""
}
