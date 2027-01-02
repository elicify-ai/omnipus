// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// RequestMountTool lets an agent connect a real folder on the operator's
// machine to its workspace (ADR-063 FR-7.2). Whether the operator is asked
// first is the setting of this tool: Ask asks while Auto-approve is off, Deny
// forbids it.
//
// # Why this is a TOOL rather than a bespoke consent flow
//
// Omnipus already has one consent mechanism: the tool-approval modal, whose
// defaults were designed for exactly this weight of decision — focus lands on
// Deny and Escape denies. Making a mount request an ordinary tool call means the
// operator sees WHY the agent wants the folder (the surrounding conversation)
// and approves it in the place they already approve everything else. A second,
// parallel consent path would be a second thing to get subtly wrong.
//
// # Always Allow is offered only when a folder path is present
//
// Grants are keyed on (session, agent, tool, exact arguments). Always Allow
// therefore means "this folder, this session" — not "any folder". The modal
// hides the button when host_path (or the path alias) is empty, because there
// is nothing safe to remember. Approving once still creates a mount that
// persists until the operator revokes it.
//
// # What this tool deliberately cannot do
//
// It cannot browse. An agent enumerating the operator's disk to find something
// worth asking for inverts the relationship: the operator decides what exists
// to be granted. The agent names a path it already has reason to believe in
// (from the conversation, from a file it was given).
type RequestMountTool struct {
	BaseTool
	// homePath is $OMNIPUS_HOME, needed to enforce the one hard boundary.
	homePath string
}

// NewRequestMountTool builds the tool. It is registered ONCE per agent, like
// every other filesystem tool, and resolves the target workspace from the turn
// context at execution time.
//
// It deliberately does NOT take a workspace: an agent can belong to several
// workspaces, so a workspace captured at registration would be wrong for every
// turn on a different one. An earlier version took it as a constructor
// argument, which made the tool impossible to register at instance
// construction — so it never was, and no agent could call it at all despite it
// appearing in the catalog and in Settings. Resolving from the turn context is
// the same pattern the email tools use (see registerEmailToolsForAgent), and
// it is what makes unconditional registration possible.
func NewRequestMountTool(homePath string) *RequestMountTool {
	return &RequestMountTool{homePath: homePath}
}

func (t *RequestMountTool) Name() string { return "request_mount" }

func (t *RequestMountTool) Description() string {
	return "Connect a folder on the operator's computer to this workspace, so that you can write there. " +
		"Depending on the settings the operator is asked first, or the folder is connected at once. " +
		"It stays connected until the operator unmounts it, so choose the smallest folder that does the job. Use it when a task " +
		"genuinely needs to work in a specific existing folder — name the exact path and say " +
		"why in your message, because the operator sees that reason when they are asked. Everything outside " +
		"your workspace is already readable; use it only when you need to WRITE. The mount name is " +
		"derived automatically from the folder's basename (you do not choose it) and appears at " +
		"work/<name>."
}

func (t *RequestMountTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"host_path": map[string]any{
				"type": "string",
				"description": "Absolute path of the folder on the operator's computer. " +
					"Must already exist and be a directory.",
			},
			"path": map[string]any{
				"type":        "string",
				"description": "Alias for host_path. Use host_path when you can.",
			},
			"reason": map[string]any{
				"type": "string",
				"description": "One sentence on what you need to do there. Shown to the " +
					"operator when they are asked.",
			},
		},
		// host_path is NOT listed here even though it (or its alias, path) is
		// always required in practice: this schema validator's "required" is
		// a flat AND with no way to express "host_path OR path", and path is
		// a genuine, accepted alias (see TestRequestMount_AcceptsPathAlias) —
		// listing host_path alone would reject a path-only call before
		// Execute's own alias-aware presence check ever runs. Execute
		// enforces "one of host_path/path must be present" at runtime
		// instead.
		"required": []string{"reason"},
	}
}

// Scope reports ScopeCore: this is never available to a custom agent unless an
// operator's policy grants it explicitly.
func (t *RequestMountTool) Scope() ToolScope { return ScopeCore }

func (t *RequestMountTool) Category() ToolCategory { return CategoryFilesystem }

// Execute connects the folder.
//
// Reaching here means the tool's permission let the call through: the operator
// said yes, or the settings ask nobody. The target is checked here in every
// case, against the same rules.
func (t *RequestMountTool) Execute(ctx context.Context, args map[string]any) *ToolResult {
	hostPath := requestMountHostPath(args)
	if hostPath == "" {
		return ErrorResult("request_mount: host_path is required")
	}
	if !filepath.IsAbs(hostPath) {
		return ErrorResult("request_mount: host_path must be an absolute path")
	}
	// Resolved from the turn, never from a model-supplied parameter, so the
	// model cannot aim a grant at another workspace.
	//
	// ToolWorkspaceID alone is NOT sufficient — see list_mounts.go's Execute
	// doc comment (this tool's read-side counterpart) and
	// ResolveTurnFSPolicy's identical fallback in resolvepath.go. A
	// CLI/ProcessDirect turn, a scheduled/heartbeat turn, and (per the
	// UAT-confirmed live repro) an ordinary chat turn whose channel binding
	// never set ts.opts.WorkspaceID all leave ToolWorkspaceID(ctx) empty even
	// though the agent's CoreTeam membership unambiguously determines its
	// workspace — and that same turn's work dir is already re-rooted into
	// that workspace, and list_mounts already reports mounts against it via
	// this exact fallback ("workspace_resolved_from":"agent_membership").
	// Without this fallback, request_mount refused every mount request on
	// such a turn even though list_mounts, ResolveTurnFSPolicy, and every
	// other write-path consumer agreed on the workspace — a discovery/enforce
	// mismatch (a tool that can never succeed) rather than a genuine "no
	// workspace" state. Resolve the SAME way, so the three never disagree.
	workspaceID := ToolWorkspaceID(ctx)
	if workspaceID == "" {
		if wsID, found := workspace.FindForAgentPreferring(t.homePath, ToolAgentID(ctx), ""); found {
			workspaceID = wsID
		}
	}
	if workspaceID == "" {
		return ErrorResult("request_mount: this turn has no workspace to mount into")
	}

	// The one hard boundary, re-checked against the SAME function the REST
	// endpoint and the folder picker use. A second copy of this rule is a
	// second chance for the three to disagree.
	resolved, warning, err := workspace.CheckMountTarget(hostPath, t.homePath)
	if err != nil {
		return mountTargetRefusal(err)
	}

	name := mountNameFromHostPath(resolved)
	if name == "" {
		return ErrorResult("request_mount: that path has no folder name to mount it under")
	}

	mount, _, err := workspace.CreateMount(t.homePath, workspaceID, name, resolved)
	if err != nil {
		return ErrorResult(fmt.Sprintf("request_mount: %v", err))
	}

	msg := fmt.Sprintf("Mounted %q at work/%s — you can now read and write there.",
		mount.HostPath, mount.Name)
	if warning != "" {
		// A broad grant is allowed but must never be quiet, including in the
		// agent's own view of what it just received. The warning itself is
		// worded for the person who picks the folder.
		msg += "\n\nNote: " + mountNoteForAgent(resolved, t.homePath)
	}
	return NewToolResult(msg)
}

// mountNoteForAgent words, for the agent, why the folder it just connected
// needs care. It decides by the checks behind CheckMountTarget's warning, not
// by the text of that warning.
func mountNoteForAgent(resolved, homePath string) string {
	const large = "This folder is large, and you can now change files in all of it. " +
		"Change only what the task needs. If a smaller folder would have been enough, " +
		"tell the user, who can unmount this one."
	switch containsHome := workspace.MountTargetContainsHome(resolved, homePath); {
	case !containsHome:
		return large
	case workspace.IsBroadMountTarget(resolved):
		return large + " It also contains the data folder of Omnipus itself: leave that alone."
	default:
		return "This folder contains the data folder of Omnipus itself: leave that alone. " +
			"Change only what the task needs."
	}
}

// CheckBeforeApproval refuses a folder that can never be connected (Omnipus's
// data and program folders, folders of the operating system) before any
// approval card is shown: asking the person to approve it would only mislead
// them. Every other request goes to approval as usual; Execute re-checks the
// full rule after approval.
func (t *RequestMountTool) CheckBeforeApproval(_ context.Context, args map[string]any) *ToolResult {
	hostPath := requestMountHostPath(args)
	if hostPath == "" || !filepath.IsAbs(hostPath) {
		return nil
	}
	_, _, err := workspace.CheckMountTarget(hostPath, t.homePath)
	if errors.Is(err, workspace.ErrMountRefused) {
		return mountTargetRefusal(err)
	}
	return nil
}

// mountTargetRefusal is the answer for a folder CheckMountTarget does not take.
func mountTargetRefusal(err error) *ToolResult {
	var program *workspace.ProgramFolderError
	if errors.As(err, &program) {
		return ErrorResult(program.Reason())
	}
	return ErrorResult(fmt.Sprintf("request_mount: %v", err))
}

// requestMountHostPath is the requested folder: host_path, or its path alias
// when host_path is empty, trimmed.
func requestMountHostPath(args map[string]any) string {
	hostPath, _ := args["host_path"].(string)
	if strings.TrimSpace(hostPath) == "" {
		hostPath, _ = args["path"].(string)
	}
	return strings.TrimSpace(hostPath)
}

// Mount name limits: characters, and bytes as file systems count them.
const (
	maxMountNameChars = 64
	maxMountNameBytes = 255
)

var (
	mountNameInvisible  = regexp.MustCompile(`[\p{Cf}\p{Zl}\p{Zp}]`)
	mountNameSeparators = regexp.MustCompile(`[/\\\p{Cc}]`)
	mountNameDots       = regexp.MustCompile(`\.{2,}`)
	mountNameEnds       = regexp.MustCompile(`^[\p{Zs}.-]+|\p{Zs}+$`)
)

// mountNameFromHostPath derives the mount's single path segment inside work/
// from the folder's own name.
//
// The agent does not choose this name. Letting it pick one invites a name that
// misrepresents what the folder is ("notes" pointing at a source tree), and the
// operator approved a PATH, not a label.
//
// The name stays the folder's real one, so that a person and the model can type
// it: accents are joined into one character (NFC), invisible characters go, and
// only what cannot be in a name, or would hide it, is changed. The page derives the same name in
// src/components/library/libraryMountName.ts; both follow the examples in
// src/components/library/testdata/mount-names.json.
func mountNameFromHostPath(hostPath string) string {
	base := filepath.Base(filepath.Clean(hostPath))
	if base == "." || base == string(filepath.Separator) {
		return ""
	}
	name := mountNameInvisible.ReplaceAllString(string([]rune(base)), "") // []rune: a byte that is no text becomes U+FFFD, as in JSON
	name = norm.NFC.String(name)
	name = mountNameSeparators.ReplaceAllString(name, "-")
	name = mountNameDots.ReplaceAllString(name, ".")
	name = mountNameEnds.ReplaceAllString(name, "")
	chars := []rune(name)
	chars = chars[:min(len(chars), maxMountNameChars)]
	for len(string(chars)) > maxMountNameBytes {
		chars = chars[:len(chars)-1]
	}
	return mountNameEnds.ReplaceAllString(string(chars), "")
}
