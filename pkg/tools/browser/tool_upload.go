package browser

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// UploadFileTool hands files that the agent may read to a page: into a file field,
// through the file picker that a button opens, or dropped on an element.
type UploadFileTool struct {
	tools.BaseTool
	browserAudit
	res ManagerResolver
	// agentHome and restrict decide, as for read_file, which files the agent may
	// read.
	agentHome string
	restrict  bool
}

func (t *UploadFileTool) Name() string                 { return "browser_upload_file" }
func (t *UploadFileTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *UploadFileTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *UploadFileTool) Parameters() map[string]any {
	props := withRoleNameParams(map[string]any{
		"selector": map[string]any{"type": "string", "description": "CSS selector (:has-text / :text-is may end it)."},
		"text":     map[string]any{"type": "string", "description": "Visible words (case-insensitive)."},
		"path": map[string]any{
			"type":        []string{"string", "array"},
			"items":       map[string]any{"type": "string"},
			"description": "File path, or a list (up to 20), readable like read_file.",
		},
		"drop": map[string]any{
			"type":        "boolean",
			"description": "Drop the files on the element instead of filling a field.",
		},
	})
	return map[string]any{"type": "object", "properties": props, "required": []string{"path"}}
}

func (t *UploadFileTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	paths, _, err := stringOrStringArray(args, "path")
	if err != nil {
		return tools.ErrorResult(t.Name() + ": " + err.Error())
	}
	if len(paths) == 0 {
		return tools.ErrorResult(t.Name() + ": 'path' parameter is required")
	}
	loc, err := parseLocatorArgs(t.Name(), args, true)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	drop, _ := args["drop"].(bool)

	mgr, key, home, owner, sid, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	// The pool never closes a browser in which a call runs.
	defer mgr.EnterCall()()
	deferred, release := leaseWrite(ctx, mgr, key, owner, tools.ToolAgentID(ctx), t.Name())
	if deferred != nil {
		return deferred
	}
	defer release()

	pageOrigin := hostOfChatTab(ctx, mgr, sid)
	t.recordBrowserAction(ctx, key, owner, t.Name(), pageOrigin)

	files, refusal := readableFiles(ctx, t.Name(), fileAccess{agentHome: t.agentHome, restrict: t.restrict}, paths)
	if refusal != nil {
		t.recordUploadDecision(ctx, key, owner, refusal.file, pageOrigin, audit.DecisionDeny, refusal.code, refusal.text)
		return tools.ErrorResult(refusal.text)
	}

	tab, err := mgr.SessionContext(ctx, sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: %s", t.Name(), err))
	}
	c, cancel := startTabCall(mgr, ctx, tab, mgr.PageTimeout())
	defer cancel()

	result := map[string]any{"success": true}
	taken := mgr.personActsAfter(sid)
	want := lookForField
	if drop {
		want = lookToAct
	}
	sent, field, unsure := false, "", ""
	handed := handOvers{mgr: mgr, chat: home, tool: t.Name()}
	err = onElement(c, t.Name(), loc, want, drop, func(el *foundElement) (err error) {
		el.addPlace(result)
		if drop {
			err = dropFiles(el, files, handed, taken, c.change.act)
			unsure = "Whether the page took all of the dropped files can't be checked."
		} else {
			field, unsure, err = putFiles(el, t.Name(), files, handed, taken, c.change.act)
		}
		sent = el.sent
		return err
	})
	if err != nil {
		decision, reason := audit.DecisionDeny, "attach_failed"
		var notHeld *notInFieldError
		var again *uploadRefusedError
		switch {
		case errors.As(err, &notHeld):
			decision, reason = audit.DecisionAllow, "not_in_field" // the page was given all of them
		case errors.As(err, &again):
			reason = again.code // handed over before: nothing was attached this time
		}
		for _, f := range files {
			t.recordUploadDecision(ctx, key, owner, f.resolved, pageOrigin, decision, reason, err.Error())
		}
		if stopped := stoppedByPerson(t.Name(), err); stopped != nil {
			return stopped
		}
		return tools.ErrorResult(c.inputError(sid, t.Name(), "the upload", loc, sent, err))
	}

	attached := make([]map[string]any, len(files))
	for i, f := range files {
		t.recordUploadDecision(ctx, key, owner, f.resolved, pageOrigin, audit.DecisionAllow, "", "")
		attached[i] = map[string]any{"path": f.given, "size_bytes": f.size}
	}
	result["files"] = attached
	if field == "" {
		field = displayLocator(loc)
	}
	result["field"] = field
	note := "Handed to the page; the site may already have received it."
	if unsure != "" {
		note += " " + unsure
	}
	result["note"] = note
	return jsonResult(result)
}

// recordUploadDecision writes an audit event for every
// invocation, allowed or denied — a trail that records only the successes
// cannot answer "did this agent try to exfiltrate anything?", which is the
// question the event exists for.
//
// The event name is the UNDERSCORE form. A dotted name would fail the
// AuditEntry contract's name pattern, and the operator's whole Audit Log view
// blanks on a schema-invalid row rather than skipping it.
func (t *UploadFileTool) recordUploadDecision(
	ctx context.Context,
	key BrowsingKey, owner TabOwner,
	path, pageOrigin string,
	decision string,
	reason, detail string,
) {
	log := t.auditLogger()
	if log == nil {
		return
	}
	details := map[string]any{
		"workspace_id":  key.WorkspaceID(),
		"browsing_key":  key.String(),
		"tab_owner":     owner.String(),
		"resolved_path": path,
		"page_origin":   pageOrigin,
		"fs_op":         "read",
	}
	if reason != "" {
		details["reason"] = reason
	}
	if detail != "" {
		details["detail"] = detail
	}
	entry := &audit.Entry{
		Timestamp: time.Now().UTC(),
		Event:     audit.EventBrowserUploadFile,
		Decision:  decision,
		AgentID:   tools.ToolAgentID(ctx),
		SessionID: tools.ToolTranscriptSessionID(ctx),
		Tool:      "browser_upload_file",
		Details:   details,
	}
	if err := log.Log(entry); err != nil {
		slog.Error("browser audit: upload log write failed",
			"error", err, "tool", "browser_upload_file", "workspace_id", key.WorkspaceID())
	}
}
