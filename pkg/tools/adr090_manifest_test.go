package tools

import (
	"reflect"
	"sort"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
)

// adr090FullTools is the literal set of 37 tools that start at full: the 36
// tools the request pipeline sent as full definitions before Skills & Tools (ADR-090 section 5.4;
// pkg/tools/manifest.go at 4e34afa416, the build Dataset D7 takes its oracle
// from). Dataset D7 row 18 keeps exactly these at the full level on a fresh
// install, plus request_secret, so that an agent always sees the card for a
// login. A transcription here is the oracle and nothing in this package
// may derive it from the production lists.
var adr090FullTools = []string{
	"AskUserQuestion", "Skill", "answer_request", "append_file", "bash", "create_plan", "create_task", "delegate", "edit_file",
	"execute_plan", "fetch_url", "get_workspace", "goal_claim", "grep", "inspect_session", "library_list", "library_read",
	"list_agents", "list_directory", "list_jobs", "list_mounts", "list_tasks", "message_parent", "plan_correct", "read_file",
	"recall_conversation", "recall_memory", "remember", "request_secret", "search_web", "send_file", "send_message", "set_goal", "set_todos",
	"stop_plan", "update_task", "write_file",
}

// staticCatalogAndOracleNames is every name this package can classify: the
// whole static catalog (the set the global ceiling is complete for), the
// general builtin metadata, and the oracle's own literal names, so a name that
// is missing from the catalog still gets a verdict.
func staticCatalogAndOracleNames() []string {
	seen := map[string]bool{"serve_web": true, "ToolSearch": true}
	for _, n := range adr090FullTools {
		seen[n] = true
	}
	for _, n := range coreagent.AllStaticToolNames() {
		seen[n] = true
	}
	for _, tl := range GeneralBuiltinMetadata() {
		seen[tl.Name()] = true
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// TestADR090_GlobalVisibility37 pins Dataset D7 row 18 over the whole static
// catalog: a surface with no stored level starts the 37 tools above at full,
// serve_web at name_and_description and every other static tool at hidden;
// ToolSearch is the one infrastructure tool, locked at full (D7 row 16). The
// fixed lists this test used to read are deleted (C-15); the oracle is the
// literal above, checked in both directions so neither a tool that falls out
// of the 37 nor a tool that slips in goes unseen.
func TestADR090_GlobalVisibility37(t *testing.T) {
	wantFull := append([]string(nil), adr090FullTools...)
	sort.Strings(wantFull)

	var fresh ToolSurface
	var gotFull, gotListed []string
	for _, n := range staticCatalogAndOracleNames() {
		lvl := fresh.LevelOf(n)
		switch {
		case n == "ToolSearch":
			if lvl != config.VisibilityFull {
				t.Errorf("ToolSearch starts at level %q, want %q (locked, D7 row 16)", lvl, config.VisibilityFull)
			}
		case lvl == config.VisibilityFull:
			gotFull = append(gotFull, n)
		case lvl == config.VisibilityNameAndDescription:
			gotListed = append(gotListed, n)
		case lvl != config.VisibilityHidden:
			t.Errorf("static tool %q starts at level %q, want %q (D7 row 18: every other static tool is hidden)", n, lvl, config.VisibilityHidden)
		}
	}
	if !reflect.DeepEqual(gotFull, wantFull) {
		t.Fatalf("tools starting at full = %#v, want the literal 37-tool set %#v", gotFull, wantFull)
	}
	if want := []string{"create_image", "serve_web"}; !reflect.DeepEqual(gotListed, want) {
		t.Fatalf("tools starting at name_and_description = %#v, want %#v", gotListed, want)
	}
	if got := InfraManifestToolNames(); !reflect.DeepEqual(got, []string{"ToolSearch"}) {
		t.Fatalf("infra definitions = %#v, want [ToolSearch]", got)
	}
}
