// Omnipus — every catalog tool has one decided starting level (Skills & Tools C-2, C-6, C-15;
// Dataset D7 row 18).
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// This replaces manifest_tier_partition_test.go and manifest_tier_d2_test.go. They tested the
// fixed manifest tier lists of pkg/tools (FullManifestToolNames, PreviewedLazyToolNames,
// ToolManifestTier, ToolManifestVisibility), which C-15 deletes: what a tool shows a model is now
// a stored level, and the only tier-like fact left is the starting level a fresh install gives
// each tool (Dataset D7 row 18: the 36 tools of the old full tier and request_secret Full, `serve_web`
// Name and short description, every other static tool Hidden; ToolSearch is locked Full, C-6).
// `create_image` also starts at Name and short description (image spec FR-02; ADR-20261227 D1).
//
// The two directions that CAN disagree are kept from the tests this replaces:
//
//	catalog -> level   every registered builtin gets a stored starting level from the self-heal,
//	                   and it is the level the starting-level oracle names. A tool the heal does
//	                   not cover has no decided level, and "Hidden by absence" would hide the decision.
//	list -> catalog    every name the starting-level oracle calls Full or Name-and-description is
//	                   a tool that actually exists, so a retired tool cannot leave a dead entry
//	                   behind and a typo cannot silently drop the tool it meant into the Hidden residual.
//
// It lives in pkg/gateway because this is the only package that imports both pkg/tools and the
// browser and sysagent metadata catalogs, so buildKnownBuiltinToolNames, the real
// registered-builtin universe the tool-policy coverage validator is fed, is reachable here only.
// The levels are read from the file the real writer stored (config.UpdateConfigFile with the
// registered self-heal), never from a helper the test calls: a fresh install's file is the
// instrument.

package gateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// d7Row18FullTools are the tools a fresh install starts at Full: the 36 tools of the old fixed full
// tier, which Dataset D7 row 18 names ("the 36 tools in fullManifestToolNames", spec C-6), and
// request_secret, so that an agent always sees the card for a login.
var d7Row18FullTools = []string{
	"AskUserQuestion", "Skill", "append_file", "bash", "create_plan", "create_task", "delegate",
	"edit_file", "execute_plan", "fetch_url", "get_workspace", "goal_claim", "grep",
	"inspect_session", "library_list", "library_read", "list_agents", "list_directory",
	"list_jobs", "list_mounts", "list_tasks", "message_parent", "plan_correct", "read_file",
	"recall_conversation", "recall_memory", "remember", "request_secret", "search_web", "answer_request",
	"send_file", "send_message", "set_goal", "set_todos", "stop_plan", "update_task", "write_file",
}

// d7Row18BrowserTools are the six browser tools the replaced D2 test pinned to the lazy,
// search-only tier. Under D7 row 18 they are "every other static tool": Hidden.
var d7Row18BrowserTools = []string{
	"browser_select_option", "browser_press_key", "browser_hover",
	"browser_snapshot", "browser_upload_file", "browser_handle_dialog",
}

func TestToolLevels_EveryCatalogToolHasADecidedStartingLevel(t *testing.T) {
	catalog := buildKnownBuiltinToolNames()
	require.NotEmpty(t, catalog, "buildKnownBuiltinToolNames() is empty: every assertion below would be vacuous")
	require.Len(t, d7Row18FullTools, 37, "instrument: Dataset D7 row 18 names 36 tools as Full, and request_secret joins them")

	// list -> catalog: no entry of the oracle outlives its tool, and no name is misspelled.
	var unregistered []string
	for _, name := range append(append([]string{"serve_web", "create_image"}, d7Row18FullTools...), d7Row18BrowserTools...) {
		if _, ok := catalog[name]; !ok {
			unregistered = append(unregistered, name)
		}
	}
	sort.Strings(unregistered)
	require.Empty(t, unregistered, "D7 row 18 names these tools but they are not registered builtins: "+
		"a retired tool left its entry behind, or a name is misspelled and the tool it meant "+
		"has fallen into the Hidden residual")

	// A fresh install's file, healed by the real writer: every tool with no stored level gets
	// its starting level (C-2, "a tool with no stored level ... gets its starting level (C-6)").
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte("{}\n"), 0o600))
	_, err := config.UpdateConfigFile(path, nil)
	require.NoError(t, err, "the self-heal runs on a fresh install's config.json")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var document struct {
		Sandbox struct {
			ToolVisibility map[string]string `json:"tool_visibility"`
		} `json:"sandbox"`
	}
	require.NoError(t, json.Unmarshal(raw, &document), "config.json: %s", raw)
	stored := document.Sandbox.ToolVisibility
	require.NotEmpty(t, stored, "the self-heal stored no tool level at all: %s", raw)

	wantFull := map[string]bool{"ToolSearch": true} // locked Full (C-6)
	for _, name := range d7Row18FullTools {
		wantFull[name] = true
	}

	// catalog -> level: every registered builtin has exactly the level D7 row 18 names.
	counts := map[string]int{}
	for name := range catalog {
		want := config.VisibilityHidden
		switch {
		case wantFull[name]:
			want = config.VisibilityFull
		case name == "serve_web" || name == "create_image":
			want = config.VisibilityNameAndDescription
		}
		got, ok := stored[name]
		if !assert.Truef(t, ok, "D7 row 18: the catalog tool %q has no stored starting level after the self-heal", name) {
			continue
		}
		assert.Equalf(t, want, got, "D7 row 18: starting level of %q", name)
		counts[got]++
	}

	// The browser tools are Hidden: a promotion of one of them sends its schema every turn to every
	// agent that holds it, a context-budget change nobody argued for (ADR D1.9b ruling 3).
	for _, name := range d7Row18BrowserTools {
		assert.Equalf(t, config.VisibilityHidden, stored[name], "D7 row 18: browser tool %q starts Hidden", name)
	}

	// Every class is non-empty, which stops the loop above from passing on a build whose heal
	// stored one level for the entire catalog.
	for _, level := range []string{config.VisibilityFull, config.VisibilityNameAndDescription, config.VisibilityHidden} {
		assert.Positivef(t, counts[level], "no registered builtin tool starts at the %q level", level)
	}
	assert.Equal(t, 2, counts[config.VisibilityNameAndDescription], "serve_web and create_image start at Name and short description")
}
