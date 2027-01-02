package tools

// #2305 part one, section 9 number 8: the table in the guide (docs/security.md)
// against the code. One test function. It holds the title of each line that
// belongs to built-in tools, with its tool names, and compares the three
// columns with the code. It fails when a tool that asks is not in the table.
// Lines about commands, files, connectors and logins keep their own tests and
// are not parsed here.

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type p2305GuideRow struct {
	Title string
	Tools []string
}

var p2305GuideBuiltinRows = []p2305GuideRow{
	{"Connect a new folder", []string{"request_mount"}},
	{"Change files in the workspace and connected folders", []string{"write_file", "edit_file", "append_file", "send_file"}},
	{"Read files anywhere on the computer", []string{"read_file", "list_directory", "grep"}},
	{"Install packages for a script", []string{"environment_setup"}},
	{"Change what an agent may do", []string{"set_agent_permissions"}},
	{"Create an agent", []string{"create_agent"}},
	{"Change an agent", []string{"update_agent"}},
	{"Delete an agent", []string{"delete_agent"}},
	{"Create a workspace", []string{"create_workspace"}},
	{"Change a workspace", []string{"update_workspace"}},
	{"Delete a workspace", []string{"delete_workspace"}},
	{"Give work to another agent or helper", []string{"delegate"}},
	{"Create, change and start tasks and plans", []string{"create_task", "update_task", "run_task", "create_plan", "execute_plan", "update_plan", "stop_plan"}},
	{"Delete a task", []string{"delete_task"}},
	{"Change Omnipus's settings", []string{"set_config"}},
	{"Set up or change a model provider", []string{"configure_provider"}},
	{"Test a connection or check Omnipus for problems", []string{"test_provider", "test_channel", "run_doctor"}},
	{"Connect, change or switch on a channel", []string{"connect_channel", "configure_channel", "enable_channel"}},
	{"Switch off a channel", []string{"disable_channel"}},
	{"Change who agents may write to through a channel", []string{"set_channel_outbound"}},
	{"Send a message through a connected channel", []string{"send_message", "answer_request"}},
	{"Connect a mailbox", []string{"connect_mailbox"}},
	{"Send or answer an email", []string{"send_email", "reply"}},
	{"Read emails, save attachments, write drafts", []string{"read_inbox", "search_email", "read_message", "download_email_attachment", "create_email_draft"}},
	{"Add or remove a connector", []string{"add_mcp_server", "remove_mcp_server"}},
	{"Remove a stored password or key", []string{"remove_secret"}},
	{"Switch to another version of a password or key", []string{"select_secret_version"}},
	{"Install a skill", []string{"install_skill"}},
	{"Change a skill", []string{"edit_skill"}},
	{"Search the web and open pages", []string{"search_web", "fetch_url"}},
	{"Create or change a picture", []string{"create_image"}},
	{"Show you a preview of a web page", []string{"serve_web"}},
}

// p2305NormalizeGuideTitle strips markdown emphasis, the descriptive sentence
// after the title and trailing punctuation.
func p2305NormalizeGuideTitle(cell string) string {
	s := strings.ReplaceAll(cell, "**", "")
	if i := strings.Index(s, "."); i >= 0 {
		s = s[:i]
	}
	return strings.ToLower(strings.TrimSpace(s))
}

// p2305ReadGuideTable reads docs/security.md and returns the table rows
// keyed by normalized title: the three column cells, normalized.
func p2305ReadGuideTable(t *testing.T) map[string][]string {
	t.Helper()
	path := filepath.Join("..", "..", "docs", "security.md")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("BLOCKED: the guide table in docs/security.md cannot be read: %v", err)
	}
	rows := map[string][]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if len(cells) != 4 {
			continue
		}
		title := p2305NormalizeGuideTitle(cells[0])
		if title == "" || strings.HasPrefix(title, "-") || title == "action" || strings.HasPrefix(cells[0], "**") {
			continue
		}
		rows[title] = cells
	}
	if len(rows) == 0 {
		t.Fatalf("BLOCKED: the guide table (Action | Chat with Auto on | Task with Auto on | God Mode) is not in docs/security.md; #2305 part one section 5 requires it there")
	}
	return rows
}

// p2305GuideColumn maps a guide cell to ask / run / ask_in_chat_run_in_task.
func p2305GuideColumn(t *testing.T, cell string) string {
	t.Helper()
	s := strings.ToLower(strings.TrimSpace(cell))
	switch s {
	case "asks":
		return "ask"
	case "runs":
		return "run"
	case "asks in a chat, runs in a task":
		return "ask_in_chat_run_in_task"
	}
	t.Fatalf("unknown guide column value %q", cell)
	return ""
}

func TestP2305Section9_8_GuideTableMatchesCode(t *testing.T) {
	doc := p2305ReadGuideTable(t)
	covered := map[string]bool{}
	for _, row := range p2305GuideBuiltinRows {
		title := p2305NormalizeGuideTitle(row.Title)
		cells, ok := doc[title]
		if !ok {
			t.Errorf("guide table is missing the row %q", row.Title)
			continue
		}
		wantChat, wantTask, wantGod := "", "", ""
		for i, name := range row.Tools {
			covered[name] = true
			class := AutoApproveClassOf(name)
			chat, task := "run", "run"
			switch class {
			case AutoRuns:
			case AutoAsks:
				chat, task = "ask", "ask"
			case AutoAsksInChats:
				chat, task = "ask", "run"
			default:
				t.Errorf("tool %s has class %s, not a table class", name, class)
			}
			god := "run"
			if AsksInGodMode(name) {
				god = "ask"
				if class == AutoAsksInChats {
					god = "ask_in_chat_run_in_task"
				}
			}
			if i == 0 {
				wantChat, wantTask, wantGod = chat, task, god
				continue
			}
			if chat != wantChat || task != wantTask || god != wantGod {
				t.Errorf("row %q mixes tool behaviour: %s gives %s/%s/%s", row.Title, name, chat, task, god)
			}
		}
		gotChat := p2305GuideColumn(t, cells[1])
		gotTask := p2305GuideColumn(t, cells[2])
		gotGod := p2305GuideColumn(t, cells[3])
		if gotChat != wantChat {
			t.Errorf("guide row %q: chat column = %q, code says %q", row.Title, cells[1], wantChat)
		}
		if gotTask != wantTask {
			t.Errorf("guide row %q: task column = %q, code says %q", row.Title, cells[2], wantTask)
		}
		if gotGod != wantGod {
			t.Errorf("guide row %q: God Mode column = %q, code says %q", row.Title, cells[3], wantGod)
		}
	}
	var missing []string
	for name, class := range AutoApproveClassTable() {
		if name == "bash" || class == AutoShellMode || class == AutoRuns {
			continue
		}
		if !covered[name] {
			missing = append(missing, name)
		}
	}
	for _, name := range GodModeAskTools() {
		if !covered[name] {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("tools that ask are not in the guide table: %v", missing)
	}
}
