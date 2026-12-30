package tools

// RED pack (w4 spec §9.1 row 12): the attachment tools' Auto-approve
// classification (US-3.AC-6; founder Q4=A — the ordinary classes, no
// exception, no attachment-specific mechanism).

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// list/read follow the read tools' class; save uses the SAME class as every
// other workspace write (write_file/edit_file/append_file) — a different
// class here would be the forbidden attachment-specific mechanism.
func TestAttachmentToolAutoClassification(t *testing.T) {
	if got := autoApproveClasses["list_email_attachments"]; got != autoApproveClasses["read_inbox"] {
		t.Fatalf("list_email_attachments class = %v, want the read tools' class %v (US-3.AC-6: list/read follow the read tools)", got, autoApproveClasses["read_inbox"])
	}
	if got := autoApproveClasses["read_email_attachment"]; got != autoApproveClasses["read_message"] {
		t.Fatalf("read_email_attachment class = %v, want the read tools' class %v (US-3.AC-6)", got, autoApproveClasses["read_message"])
	}
	if got := autoApproveClasses["download_email_attachment"]; got != AutoRuns {
		t.Fatalf("download_email_attachment class = %v, want runs like other writes (#2305 §1)", got)
	}
	for _, peer := range []string{"write_file", "edit_file", "append_file"} {
		if autoApproveClasses["download_email_attachment"] != autoApproveClasses[peer] {
			t.Fatalf("save class %v differs from workspace-write peer %q (%v) — an attachment-specific mechanism is forbidden (Q4=A)",
				autoApproveClasses["download_email_attachment"], peer, autoApproveClasses[peer])
		}
	}
}

// An unconfigured save tool classifies as runs and refuses explicitly at
// execution; it never succeeds silently.
func TestDownloadAttachmentToolUnconfiguredReportsFailureWithoutCard(t *testing.T) {
	tool := NewDownloadEmailAttachmentTool(nil)
	args := map[string]any{"folder": "inbox", "message_ref": "test-ref", "part_index": float64(0)}
	v := ClassifyAutoApprove(context.Background(), "download_email_attachment", tool, args)
	requireRuns(t, v)
	result := tool.Execute(context.Background(), args)
	if !result.IsError || result.ForLLM != "download_email_attachment: the shared transfer service is not wired for this agent; saving is unavailable" {
		t.Fatalf("an unwired save must refuse explicitly, got %+v", result)
	}
}

// Strictest-wins at these tool names: an agent-level allow can never loosen
// the shipped global ask (US-3.AC-6).
func TestAgentAllowCannotLoosenGlobalAskForSave(t *testing.T) {
	cfg := &ToolPolicyCfg{
		GlobalPolicies: map[string]config.ToolPolicy{"download_email_attachment": "ask"},
		Policies:       map[string]config.ToolPolicy{"download_email_attachment": "allow"},
	}
	if got := EffectiveToolPolicy(cfg, ScopeGeneral, "general", "download_email_attachment"); got != "ask" {
		t.Fatalf("effective policy with global ask × agent allow = %q, want ask (US-3.AC-6: an agent allow never loosens the global ask)", got)
	}
}
