package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// Expected values in this file come from the ADR-092 D9 design
// (docs/internal/specs/adr-092-auto-for-other-tools-design.md §2, §3, §9)
// and the founder file /Users/danielpiatkowski/Desktop/auto-approve-choices.json
// (saved 2026-09-23T14:20:18Z), never from the implementation. The two
// lists below are that file's catalog entries, split by "choice".

var founderRunsNames = []string{
	"request_mount",
	"install_skill",
	"environment_setup",
	"serve_web",
	"send_email",
	"reply",
	"set_config",
	"run_doctor",
	"configure_provider",
	"test_provider",
	"enable_channel",
	"disable_channel",
	"configure_channel",
	"test_channel",
	"add_mcp_server",
	"remove_mcp_server",
	"create_agent",
	"update_agent",
	"update_workspace",
	"edit_skill",
	"read_file",
	"list_directory",
	"write_file",
	"edit_file",
	"append_file",
	"grep",
	"library_list",
	"library_read",
	"list_mounts",
	"search_web",
	"fetch_url",
	"find_skills",
	"send_message",
	"send_file",
	"read_inbox",
	"search_email",
	"read_message",
	"delegate",
	"message_parent",
	"list_agents",
	"create_plan",
	"execute_plan",
	"plan_correct",
	"stop_plan",
	"run_task",
	"create_task",
	"update_task",
	"list_tasks",
	"list_jobs",
	"inspect_session",
	"set_goal",
	"goal_claim",
	"set_todos",
	"AskUserQuestion",
	"Skill",
	"ToolSearch",
	"remember",
	"run_retrospective",
	"recall_memory",
	"recall_conversation",
	"knowledge_list",
	"knowledge_describe",
	"knowledge_find",
	"knowledge_read",
	"knowledge_edit",
	"knowledge_base_create",
	"knowledge_restructure",
	"knowledge_configure",
	"browser_navigate",
	"browser_open_tab",
	"browser_click",
	"browser_type",
	"browser_select_option",
	"browser_press_key",
	"browser_hover",
	"browser_handle_dialog",
	"browser_wait",
	"browser_get_text",
	"browser_snapshot",
	"browser_list_tabs",
	"browser_screenshot",
	"browser_switch_tab",
	"browser_close_tab",
	"browser_handover",
	// Browser parity spec #2306 FR-043: upload and page scripts run under
	// Auto-approve (AutoAsks until now), and the two new tools browser_login
	// and browser_steps join as AutoRuns from their first entry.
	"browser_evaluate",
	"browser_upload_file",
	"browser_login",
	"browser_steps",
	"get_config",
	"get_usage",
	"list_providers",
	"list_models",
	"list_channels",
	"list_mcp_servers",
	"get_agent",
	"list_workspaces",
	"get_workspace",
	"create_workspace",
	"list_skills",
	"get_skill", // r15 §10: explicitly AutoRuns, not unknown-name fallback.
}

var founderAsksNames = []string{"delete_agent", "delete_task", "delete_workspace"}

func TestAutoApprove_ClassTableMatchesFounderFile(t *testing.T) {
	// Browser parity spec #2306 FR-043 adds browser_login and browser_steps;
	// #2305 §1 leaves exactly the three destructive tools on Ask.
	if len(founderRunsNames) != 100 || len(founderAsksNames) != 3 {
		t.Fatalf("expected class lists: %d runs, %d asks; want exactly 100 runs and the three destructive tools on Ask (#2305 §1, #2306 FR-043)", len(founderRunsNames), len(founderAsksNames))
	}
	for _, n := range founderRunsNames {
		want := AutoRuns
		if got := AutoApproveClassOf(n); got != want {
			t.Errorf("AutoApproveClassOf(%q) = %s, want %s", n, got, want)
		}
	}
	for _, n := range founderAsksNames {
		if got := AutoApproveClassOf(n); got != AutoAsks {
			t.Errorf("AutoApproveClassOf(%q) = %s, want asks", n, got)
		}
	}
	table := AutoApproveClassTable()
	// 109 founder-file tools plus bash (§3.8) plus create_email_draft
	// (D45, 2026-09-26 -- catalog grew after the founder file was saved)
	// plus the three mail attachment tools (ADR-20261001 F3, w4 spec US-3;
	// founder Q4=A, 2026-10-02 -- catalog grew again; total 114). The
	// attachment tools ride the ORDINARY classes, exactly as Q4=A rules:
	// list_email_attachments and read_email_attachment are AutoRuns (like
	// their read peers read_inbox/read_message), download_email_attachment
	// is AutoRuns (#2305 §1), the unconditional class it
	// shares with write_file/send_file, since its destination is always the
	// authorized workspace's mail hierarchy. No attachment-specific
	// mechanism; auto_approve_mail_test.go pins the peer-class equality.
	// plus answer_request (founder gap 5, 2026-10-11): a thin front for
	// send_message's reply_to form, so it rides send_message's class (AutoRuns)
	// -- total 110. Plus the nine omnipus-system-agent §6.5 tools (WU-2,
	// 2026-10-13; #2305 §1 leaves only delete_task of that family on Ask, the
	// rest run) -- total 119.
	// r17 (T8 area 9): get_agent_tools and read_agent_metadata are retired
	// (-2) and the three reads get_task, get_plan and get_goal join as AutoRuns
	// (+3, spec F-5). The expected class lists above cover 103 of the table's
	// entries; the other 22 are tools added after that file (bash, mail and
	// secret tools, answer_request, update_plan, read_conversation and the
	// three new reads). Skills r15 §10 then removes create_skill and
	// remove_skill and adds get_skill (121 - 2 + 1 = 120). Channels FR-032
	// adds set_channel_outbound (+1, now AutoRuns under #2305): 120 + 1 = 121. Read-only
	// preview_document (office-preview AD-13; founder confirmation,
	// 2026-10-30 07:50Z) joins as class runs: 122. Plus show_to_user
	// (chat-links spec test 12, FR-019; AutoRuns): total 123. Browser parity
	// #2306 FR-043 adds browser_login and browser_steps (+2 = 125).
	// #2310 adds +1 create_image (AutoRuns): total 126.
	if len(table) != 126 {
		t.Errorf("table has %d entries, want 126 (104 founder-file tools after DEL-23 removed the four *_in_workspace task tools and U8 removed switch_agent, plus bash plus create_email_draft -- D45, 2026-09-26 -- plus the three mail attachment tools, ADR-20261001 F3 / w4 US-3, founder Q4=A, 2026-10-02 -- plus answer_request, founder gap 5, 2026-10-11 -- plus the nine omnipus-system-agent §6.5 tools, 2026-10-13; r17 and r15 §10 changes as above -- plus show_to_user, chat-links FR-019; +1 set_channel_outbound, channels FR-032; +1 preview_document, office-preview AD-13; +2 browser_login and browser_steps, browser parity #2306 FR-043; +1 create_image (#2310))", len(table))
	}
	if got := table["preview_document"]; got != AutoRuns {
		t.Errorf("preview_document class = %s, want runs (read-only; founder confirmation 2026-10-30)", got)
	}
	if got, peer := AutoApproveClassOf("preview_document"), AutoApproveClassOf("read_file"); got != AutoRuns || got != peer {
		t.Errorf("preview_document class = %s, read_file class = %s; both must run without asking", got, peer)
	}
	if got := table["bash"]; got != AutoShellMode {
		t.Errorf("bash class = %s, want shell_mode (bash keeps its own mechanism, §3.7)", got)
	}
	// answer_request (founder gap 5, 2026-10-11) rides send_message's class
	// because it is a thin front for send_message's reply_to form. The COUNT
	// above cannot catch a wrong class: any other class on this entry keeps the
	// table at 110 while changing whether the tool auto-runs, so the class is
	// pinned by VALUE and against its peer.
	if got := table["answer_request"]; got != AutoRuns {
		t.Errorf("answer_request class = %s, want runs — it is a thin front for send_message's reply_to form (founder gap 5)", got)
	}
	if got, peer := table["answer_request"], table["send_message"]; got != peer {
		t.Errorf("answer_request class = %s but send_message class = %s — the ruling is that answer_request RIDES send_message's class", got, peer)
	}
	for name := range table {
		if strings.HasPrefix(name, "mcp_") {
			t.Errorf("table key %q: MCP tools must never be listed (§4)", name)
		}
	}
	var zero AutoApproveClass
	if zero != AutoAsks {
		t.Error("the zero AutoApproveClass must be AutoAsks (§5.1)")
	}
	if got := AutoApproveClassOf("no_such_tool"); got != AutoAsks {
		t.Errorf("unknown tool class = %s, want asks", got)
	}
	table["delete_task"] = AutoRuns
	if AutoApproveClassOf("delete_task") != AutoAsks {
		t.Error("mutating the AutoApproveClassTable copy changed the live table")
	}
}

// fakeAutoClassifier is a Tool implementing AutoApproveClassifier with a
// fixed verdict, standing in for an MCP tool (lane L2).
type fakeAutoClassifier struct {
	BaseTool
	name    string
	verdict AutoVerdict
	panics  bool
}

func (f *fakeAutoClassifier) Name() string               { return f.name }
func (f *fakeAutoClassifier) Description() string        { return "fake" }
func (f *fakeAutoClassifier) Parameters() map[string]any { return map[string]any{"type": "object"} }
func (f *fakeAutoClassifier) Scope() ToolScope           { return ScopeGeneral }
func (f *fakeAutoClassifier) Execute(context.Context, map[string]any) *ToolResult {
	return SilentResult("ok")
}
func (f *fakeAutoClassifier) AutoApproveVerdict(context.Context, map[string]any) AutoVerdict {
	if f.panics {
		panic("classifier exploded")
	}
	return f.verdict
}

func TestClassifyAutoApprove_Dispatch(t *testing.T) {
	ctx := context.Background()
	approve := AutoVerdict{Run: true, Class: AutoVerdictClassMCPNotDestructive, Reason: "read-only"}
	cases := []struct {
		name    string
		tool    string
		inst    Tool
		wantRun bool
	}{
		{"unconditional runs tool", "delegate", nil, true},
		{"ask-list tool asks", "delete_task", nil, false},
		{"set_config runs", "set_config", &fakeAutoClassifier{name: "set_config", verdict: approve}, true},
		{"bash asks here: its own mechanism", "bash", nil, false},
		{"unknown non-MCP tool asks", "made_up_tool", &fakeAutoClassifier{name: "made_up_tool", verdict: approve}, false},
		{"write_file runs even with no instance", "write_file", nil, true},
		{"write_file runs without a classifier", "write_file", &plainAutoTool{name: "write_file"}, true},
		{"MCP tool approved by its classifier runs", "mcp_srv_read", &fakeAutoClassifier{name: "mcp_srv_read", verdict: approve}, true},
		{"MCP tool whose classifier asks asks", "mcp_srv_rm", &fakeAutoClassifier{name: "mcp_srv_rm", verdict: AutoVerdict{Reason: "destructive"}}, false},
		{"MCP tool with no classifier asks", "mcp_srv_x", &plainAutoTool{name: "mcp_srv_x"}, false},
		{"panicking classifier asks", "mcp_srv_boom", &fakeAutoClassifier{name: "mcp_srv_boom", verdict: approve, panics: true}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := ClassifyAutoApprove(ctx, tc.tool, tc.inst, map[string]any{})
			if v.Run != tc.wantRun {
				t.Fatalf("Run = %v, want %v (reason %q)", v.Run, tc.wantRun, v.Reason)
			}
			if !v.Run && v.Class != AutoVerdictClassAsks {
				t.Errorf("an asks verdict must carry class %q, got %q", AutoVerdictClassAsks, v.Class)
			}
			if !v.Run && v.Reason == "" {
				t.Error("an asks verdict must say why")
			}
		})
	}
}

// plainAutoTool is a Tool with no AutoApproveClassifier.
type plainAutoTool struct {
	BaseTool
	name string
}

func (p *plainAutoTool) Name() string               { return p.name }
func (p *plainAutoTool) Description() string        { return "plain" }
func (p *plainAutoTool) Parameters() map[string]any { return map[string]any{"type": "object"} }
func (p *plainAutoTool) Scope() ToolScope           { return ScopeGeneral }
func (p *plainAutoTool) Execute(context.Context, map[string]any) *ToolResult {
	return SilentResult("ok")
}

// autoFixture is a workspace (CoreTeam member agent) with one mount named
// "extra", plus a directory outside both — the §2 "Desktop" stand-in.
type autoFixture struct {
	home, work, mount, outside string
	ctx                        context.Context
}

func newAutoFixture(t *testing.T) *autoFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	const wsID, agentID = "ws-auto", "agent-auto"
	work := seedGrepWorkspace(t, home, wsID, agentID)
	mount := t.TempDir()
	if _, _, err := workspace.CreateMount(home, wsID, "extra", mount); err != nil {
		t.Fatalf("create mount: %v", err)
	}
	return &autoFixture{
		home:    home,
		work:    work,
		mount:   mount,
		outside: t.TempDir(),
		ctx:     WithTurnWorkspaceDir(WithAgentID(context.Background(), agentID), work),
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func realDir(t *testing.T, dir string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("realpath %s: %v", dir, err)
	}
	return r
}

func requireRuns(t *testing.T, v AutoVerdict) {
	t.Helper()
	if !v.Run {
		t.Fatalf("verdict asks (%q), want runs", v.Reason)
	}
	if v.Class != AutoVerdictClassRuns {
		t.Errorf("class = %q, want %q", v.Class, AutoVerdictClassRuns)
	}
}

// T1 (classifier half, §9): write_file on Ask with Auto on — a work-folder
// path runs, a mount path runs, a path outside both asks. A work-folder call
// dispatched under Auto actually writes.
func TestAutoApprove_T1_WriteFile(t *testing.T) {
	f := newAutoFixture(t)
	tool := NewWriteFileTool(f.work, true)
	if err := os.MkdirAll(filepath.Join(f.work, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(f.outside, "a.md")
	for _, row := range []struct {
		path, real string
		runs       bool
	}{
		{"notes/a.md", filepath.Join(f.work, "notes", "a.md"), true},
		{"extra/b.md", filepath.Join(f.mount, "b.md"), true},
		{outside, outside, false},
		{"", "", false},
	} {
		args := map[string]any{"content": "auto-written"}
		if row.path != "" {
			args["path"] = row.path
		}
		requireRuns(t, ClassifyAutoApprove(f.ctx, "write_file", tool, args))
		res := tool.Execute(f.ctx, args)
		if row.runs {
			if res.IsError {
				t.Fatalf("write %q failed: %s", row.path, res.ForLLM)
			}
			if got := mustRead(t, row.real); got != "auto-written" {
				t.Errorf("file content = %q, want %q", got, "auto-written")
			}
		} else if !res.IsError {
			t.Errorf("write %q must be refused by the tool", row.path)
		}
	}
	if _, err := os.Stat(outside); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("outside write must not create a file: stat error %v", err)
	}
}

// T2, rewritten for #920 (read-boundary-consistency-spec.md D3, FR-017,
// FR-018; ADR-092 D9 amendment): read_file is class "runs" — it runs under
// Auto inside the work folder, in a mount, outside both and on /etc/hosts
// alike, with no path-based Auto restriction. A secret-set path is still refused by the
// tool itself (DS-2 row 8). The old J2 "outside asks" rows are superseded.
func TestAutoApprove_T2_ReadFile(t *testing.T) {
	f := newAutoFixture(t)
	tool := NewReadFileTool(f.work, true, 0)
	mustWrite(t, filepath.Join(f.work, "in.txt"), "inside")
	mustWrite(t, filepath.Join(f.mount, "m.csv"), "a,b")
	mustWrite(t, filepath.Join(f.outside, "o.txt"), "outside")
	secret := filepath.Join(f.home, "credentials.json")
	mustWrite(t, secret, "SECRET-CREDENTIALS")

	paths := []string{"in.txt", "extra/m.csv", filepath.Join(f.outside, "o.txt"), secret}
	if _, err := os.Stat("/etc/hosts"); err == nil {
		paths = append(paths, "/etc/hosts")
	}
	for _, p := range paths {
		v := ClassifyAutoApprove(f.ctx, "read_file", tool, map[string]any{"path": p})
		if !v.Run || v.Class != AutoVerdictClassRuns {
			t.Errorf("read_file %q: verdict %+v, want Run=true Class=%q and no path-based Auto restriction (D3)", p, v, AutoVerdictClassRuns)
		}
	}

	res := tool.Execute(f.ctx, map[string]any{"path": secret})
	if !res.IsError || strings.Contains(res.ForLLM, "SECRET-CREDENTIALS") {
		t.Fatalf("secret read must be refused, got IsError=%v: %s", res.IsError, res.ForLLM)
	}
	// An ordinary read outside the workspace returns its content.
	if res := tool.Execute(f.ctx, map[string]any{"path": filepath.Join(f.outside, "o.txt")}); res.IsError ||
		!strings.Contains(res.ForLLM, "outside") {
		t.Fatalf("an Auto-run read outside the workspace must succeed (D3, D8): %s", res.ForLLM)
	}
}

// swapToSymlink replaces path with a symlink to target, skipping the test
// where the platform refuses symlinks.
func swapToSymlink(t *testing.T, path, target string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove %s: %v", path, err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

// T6 (§5.3, §9): the classifier approves a.md; before dispatch a.md becomes
// a symlink to a file outside the workspace; the write tool resolves the path
// at execution and refuses, so nothing is written.
func TestAutoApprove_T6_WriteRefusesSwappedPath(t *testing.T) {
	// #920 (read-boundary-consistency-spec.md D3, FR-018): the read_file
	// subtest is gone. read_file is class "runs" now, so its Auto decision
	// carries no path (D8); a read that follows a symlink outside the
	// workspace is an ordinary permitted read (D1). The write tools below
	// resolve their own path at execution, and send_file / browser_screenshot
	// do the same.
	t.Run("write_file", func(t *testing.T) {
		f := newAutoFixture(t)
		tool := NewWriteFileTool(f.work, true)
		a := filepath.Join(f.work, "a.md")
		mustWrite(t, a, "inside")
		target := filepath.Join(f.outside, "target.md")
		mustWrite(t, target, "untouched")

		v := ClassifyAutoApprove(f.ctx, "write_file", tool, map[string]any{"path": "a.md", "content": "x"})
		requireRuns(t, v)
		swapToSymlink(t, a, target)

		res := tool.Execute(f.ctx, map[string]any{"path": "a.md", "content": "PWNED", "overwrite": true})
		if !res.IsError || !errors.Is(res.Err, ErrOutsideScope) {
			t.Fatalf("write through a swapped symlink must be refused as outside scope, got IsError=%v err=%v: %s",
				res.IsError, res.Err, res.ForLLM)
		}
		if got := mustRead(t, target); got != "untouched" {
			t.Fatalf("outside target was written: %q", got)
		}
	})
}

// T7 (§2, §9): a path grant approved for bash (FR-036 overlay) does not make
// write_file to that path run under Auto, and does not rescue a write whose
// path moved there.
func TestAutoApprove_T7_BashPathGrantDoesNotWiden(t *testing.T) {
	f := newAutoFixture(t)
	const sessionID, agentID = "sess-auto", "agent-auto"
	realOutside := realDir(t, f.outside)
	store := security.NewApprovalGrantStore()
	if !store.RecordPathGrant(sessionID, agentID, fspolicy.PathGrant{
		Path:   realOutside,
		Access: fspolicy.PathGrantAccessRead | fspolicy.PathGrantAccessWrite,
	}) {
		t.Fatal("recording the bash path grant failed")
	}
	ctx := WithTranscriptSessionID(f.ctx, sessionID)
	bashPolicy, err := ResolveTurnFSPolicy(ctx, f.work, true, store.PathGrantsFor(sessionID, agentID))
	if err != nil {
		t.Fatalf("resolve the policy bash would see: %v", err)
	}
	if len(bashPolicy.PathGrants) == 0 {
		t.Fatal("precondition: the bash policy must carry the path grant")
	}
	target := filepath.Join(realOutside, "a.md")
	if _, err := ResolvePath(ctx, bashPolicy, "write_file", "", FSOpWrite, target); !errors.Is(err, ErrOutsideScope) {
		t.Fatalf("a bash path grant must not widen write_file's ResolvePath, got err %v", err)
	}

	tool := NewWriteFileTool(f.work, true)
	requireRuns(t, ClassifyAutoApprove(ctx, "write_file", tool, map[string]any{"path": target, "content": "x"}))
	res := tool.Execute(ctx, map[string]any{"path": target, "content": "x"})
	if !res.IsError || !errors.Is(res.Err, ErrOutsideScope) {
		t.Fatalf("a bash grant must not widen write_file, got %v: %s", res.Err, res.ForLLM)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("write_file must not create the outside file: %v", err)
	}
}

// T10 (§3.2, §9): send_file of a workspace file on a non-web channel runs
// with no prompt and is delivered; a file outside the workspace asks.
func TestAutoApprove_T10_SendFile(t *testing.T) {
	f := newAutoFixture(t)
	store := media.NewFileMediaStore()
	t.Cleanup(store.Stop)
	tool := NewSendFileTool(f.work, true, 0, store)
	ctx := WithToolContext(f.ctx, "telegram", "chat-1")
	mustWrite(t, filepath.Join(f.work, "report.pdf"), "%PDF-1.4 report")
	mustWrite(t, filepath.Join(f.mount, "shared.txt"), "shared")
	mustWrite(t, filepath.Join(f.outside, "private.txt"), "private")

	for _, path := range []string{"report.pdf", "extra/shared.txt", filepath.Join(f.outside, "private.txt"), "  "} {
		args := map[string]any{"path": path}
		requireRuns(t, ClassifyAutoApprove(ctx, "send_file", tool, args))
		result := tool.Execute(ctx, args)
		if strings.TrimSpace(path) == "" {
			if !result.IsError {
				t.Fatal("send_file must reject a blank path")
			}
		} else if result.IsError || len(result.Media) != 1 {
			t.Fatalf("send_file %q must deliver one media ref: %+v", path, result)
		}
	}
	res := tool.Execute(ctx, map[string]any{"path": "report.pdf"})
	if res.IsError || len(res.Media) != 1 {
		t.Fatalf("auto-approved send_file must deliver one media ref, got IsError=%v media=%v: %s",
			res.IsError, res.Media, res.ForLLM)
	}
}

// The remaining file tools (§3.1): list_directory (default path is the work
// folder), edit_file and append_file (read and write access).
func TestAutoApprove_OtherFileToolClassifiers(t *testing.T) {
	f := newAutoFixture(t)
	mustWrite(t, filepath.Join(f.work, "e.md"), "old")
	outsideFile := filepath.Join(f.outside, "e.md")

	// #920 (D3, FR-017): list_directory is class "runs" — it runs under
	// Auto for the work folder, a mount and a folder outside both, with no
	// path-based Auto restriction.
	list := NewListDirTool(f.work, true)
	for _, args := range []map[string]any{{}, {"path": "extra"}, {"path": f.outside}} {
		v := ClassifyAutoApprove(f.ctx, "list_directory", list, args)
		if !v.Run || v.Class != AutoVerdictClassRuns {
			t.Errorf("list_directory %v: verdict %+v, want Run=true Class=%q and no path-based Auto restriction", args, v, AutoVerdictClassRuns)
		}
	}

	edit := NewEditFileTool(f.work, true)
	appendTool := NewAppendFileTool(f.work, true)
	for _, row := range []struct {
		name, path string
		tool       Tool
	}{
		{"edit_file", "e.md", edit}, {"edit_file", outsideFile, edit},
		{"append_file", "log.md", appendTool}, {"append_file", outsideFile, appendTool},
	} {
		requireRuns(t, ClassifyAutoApprove(f.ctx, row.name, row.tool, map[string]any{"path": row.path}))
		if row.path != outsideFile {
			continue
		}
		res := row.tool.Execute(f.ctx, map[string]any{"path": row.path, "content": "x", "old_text": "old", "new_text": "x"})
		if !res.IsError || !errors.Is(res.Err, ErrOutsideScope) {
			t.Fatalf("%s must refuse the outside write: %+v", row.name, res)
		}
	}
	if _, err := os.Stat(outsideFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("outside file was created: %v", err)
	}
	if res := edit.Execute(f.ctx, map[string]any{"path": "e.md", "old_text": "old", "new_text": "new"}); res.IsError {
		t.Fatalf("in-workspace edit failed: %s", res.ForLLM)
	}
	if got := mustRead(t, filepath.Join(f.work, "e.md")); got != "new" {
		t.Errorf("edited content = %q, want %q", got, "new")
	}
}

func TestAutoApprove_WriteScopeIsResolvedAtExecution(t *testing.T) {
	f := newAutoFixture(t)
	writer := NewWriteFileTool(f.work, true)
	outside := filepath.Join(f.outside, "x.md")
	for _, path := range []string{"x.md", outside} {
		args := map[string]any{"path": path, "content": "write probe"}
		requireRuns(t, ClassifyAutoApprove(f.ctx, "write_file", writer, args))
		res := writer.Execute(f.ctx, args)
		if path == outside {
			if !res.IsError || !errors.Is(res.Err, ErrOutsideScope) {
				t.Fatalf("outside write must be refused: %+v", res)
			}
			if _, err := os.Stat(outside); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("outside path must remain absent: %v", err)
			}
		} else if res.IsError || mustRead(t, filepath.Join(f.work, path)) != "write probe" {
			t.Fatalf("inside write must produce the exact content: %+v", res)
		}
	}
}
