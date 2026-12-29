// Omnipus — tool surface classification + manifest builder tests
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"context"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// Skills & Tools C-15 deleted the fixed tier lists (fullManifestToolNames,
// previewedLazyToolNames, ToolManifestTier, ToolManifestVisibility,
// BuildCompressedManifest, SetPreviewAllLazy): one authority, ToolSurface,
// answers from the stored levels. A surface with no stored levels answers with
// the fresh-install starting levels of Dataset D7 row 18, which equal what the
// old fixed lists said. The tests below keep every rule the spec still states
// and ask it of ToolSurface; tests of the deleted functions themselves
// (their sorted/independent-copy contract, their cardinality arithmetic on
// their own literals) are retired with them.

// specLineCap is C-1's cap on the description part of a listed line
// ("name and the first line of its description (at most 140 characters)").
const specLineCap = 140

// --- Fresh-install classification (Dataset D7 row 18) ---

// TestToolSurface_FreshInstall_FullSetExact pins ADR-090 §5.4's 37 ordinary
// full definitions on a surface with no stored levels. ToolSearch is the 38th
// upfront name, classified as infra.
func TestToolSurface_FreshInstall_FullSetExact(t *testing.T) {
	var fresh ToolSurface
	for _, n := range adr090FullTools {
		if got := fresh.TierOf(n); got != ManifestFull {
			t.Errorf("TierOf(%q) = %v, want ManifestFull per ADR-071 D3 §4.1 / Dataset D7 row 18", n, got)
		}
		if got := fresh.LevelOf(n); got != config.VisibilityFull {
			t.Errorf("LevelOf(%q) = %q, want %q (Dataset D7 row 18)", n, got, config.VisibilityFull)
		}
	}
	// Retired names must not resolve to anything meaningful — they no longer exist.
	for _, n := range []string{"hand_off", "return_to_default", "navigate"} {
		if fresh.TierOf(n) == ManifestFull {
			t.Errorf("TierOf(%q) = ManifestFull, but this tool was retired", n)
		}
	}
}

func TestToolSurface_FreshInstall_InfraSet(t *testing.T) {
	var fresh ToolSurface
	// The unified `ToolSearch` tool is the sole infra tool.
	for _, n := range []string{"ToolSearch"} {
		if got := fresh.TierOf(n); got != ManifestInfra {
			t.Errorf("TierOf(%q) = %v, want ManifestInfra", n, got)
		}
	}
	// Old standalone names must be ManifestLazy (no longer infra).
	for _, n := range []string{"search_tools_bm25", "search_tools_regex"} {
		if got := fresh.TierOf(n); got != ManifestLazy {
			t.Errorf("TierOf(%q) = %v, want ManifestLazy (no longer infra)", n, got)
		}
	}
}

// TestInfraManifestToolNames_ContainsRenamedTool pins the D1 rename
// (ADR-071 D1, spec FR-010, W-D1 test 7) at the classifier map key:
// InfraManifestToolNames() must expose "ToolSearch" and must never expose
// the retired "load_tool" name, so a future edit that reverts the map key
// (or reintroduces the old literal alongside it) fails this test rather than
// silently reopening the rename.
func TestInfraManifestToolNames_ContainsRenamedTool(t *testing.T) {
	names := InfraManifestToolNames()
	found := false
	for _, n := range names {
		if n == "ToolSearch" {
			found = true
		}
		if n == "load_tool" {
			t.Errorf("InfraManifestToolNames() contains retired name %q", n)
		}
	}
	if !found {
		t.Errorf("InfraManifestToolNames() = %v, want it to contain \"ToolSearch\"", names)
	}
}

// TestToolSurface_FreshInstall_LazySet: specialist and administrative
// operations start Hidden (ADR-090 leaves them deferred; Dataset D7 row 18):
// lazy, not listed in the "More tools" block, findable through ToolSearch.
func TestToolSurface_FreshInstall_LazySet(t *testing.T) {
	var fresh ToolSurface
	lazySample := []string{
		"create_agent",
		"browser_navigate",
		"send_email",
		"browser_screenshot",
		"install_skill",
		"delete_workspace",
		"configure_provider",
	}
	for _, n := range lazySample {
		if got := fresh.TierOf(n); got != ManifestLazy {
			t.Errorf("TierOf(%q) = %v, want ManifestLazy", n, got)
		}
		if got := fresh.LevelOf(n); got != config.VisibilityHidden {
			t.Errorf("LevelOf(%q) = %q, want %q (Dataset D7 row 18)", n, got, config.VisibilityHidden)
		}
		plan := fresh.Plan(n, "A description.", false)
		if plan.InRequest || plan.ManifestLine != "" || !plan.Searchable {
			t.Errorf("Plan(%q) = %+v, want no definition, no manifest line, findable through ToolSearch", n, plan)
		}
		if !fresh.Searchable(n) {
			t.Errorf("Searchable(%q) = false, want true (every tool below full is findable, C-15)", n)
		}
	}
}

// --- ToolSurface.BuildManifest ---

// fakeManifestTool is a minimal Tool implementation for manifest builder tests.
type fakeManifestTool struct {
	BaseTool
	name string
	desc string
	cat  ToolCategory
}

func (f *fakeManifestTool) Name() string           { return f.name }
func (f *fakeManifestTool) Description() string    { return f.desc }
func (f *fakeManifestTool) Category() ToolCategory { return f.cat }
func (f *fakeManifestTool) Scope() ToolScope       { return ScopeGeneral }
func (f *fakeManifestTool) Parameters() map[string]any {
	return map[string]any{"type": "object"}
}

func (f *fakeManifestTool) Execute(_ context.Context, _ map[string]any) *ToolResult {
	return NewToolResult("ok")
}

// listedSurface returns a surface whose stored levels list every named tool at
// name_and_description. The tests below exercise the manifest block's
// mechanics (grouping, sorting, cutting) with synthetic tool names; on a
// surface that holds levels, a name with no stored level resolves Hidden (an
// unlisted tool), so each name the block must show is given its level here.
func listedSurface(names ...string) ToolSurface {
	levels := make(map[string]string, len(names))
	for _, n := range names {
		levels[n] = config.VisibilityNameAndDescription
	}
	return ToolSurface{Levels: levels}
}

func TestBuildManifest_Basic(t *testing.T) {
	surface := listedSurface("create_agent", "update_agent", "browser_navigate")
	surface.Levels["read_file"] = config.VisibilityFull
	toolList := []Tool{
		// listed tools in two categories
		&fakeManifestTool{name: "create_agent", desc: "Create a new agent.", cat: CategoryAgents},
		&fakeManifestTool{name: "update_agent", desc: "Update an agent.", cat: CategoryAgents},
		&fakeManifestTool{name: "browser_navigate", desc: "Navigate to a URL.", cat: CategoryBrowser},
		// full tool — must be excluded
		&fakeManifestTool{name: "read_file", desc: "Read a file.", cat: CategoryFilesystem},
		// hidden tool — must be excluded
		&fakeManifestTool{name: "send_email", desc: "Send an email.", cat: CategoryAgents},
		// infra tool — must be excluded
		&fakeManifestTool{name: "ToolSearch", desc: "Discover and load tools.", cat: CategoryToolDiscovery},
	}

	got := surface.BuildManifest(toolList, nil)

	if got == "" {
		t.Fatal("BuildManifest returned empty string, expected manifest content")
	}
	if !strings.Contains(got, "# More tools") {
		t.Error("manifest missing '# More tools' header")
	}
	// S-38: a tool at name_and_description is listed as "<name> — <first line of its description>".
	for _, want := range []string{
		"create_agent — Create a new agent.",
		"update_agent — Update an agent.",
		"browser_navigate — Navigate to a URL.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("manifest missing line %q; got:\n%s", want, got)
		}
	}
	// Full, hidden and infra tools must not appear as manifest ENTRIES (indented bullet lines).
	if strings.Contains(got, "  - read_file") {
		t.Error("manifest must NOT contain full-level tool read_file as an entry")
	}
	if strings.Contains(got, "  - send_email") {
		t.Error("manifest must NOT contain hidden tool send_email as an entry")
	}
	if strings.Contains(got, "  - ToolSearch") {
		t.Error("manifest must NOT contain infra tool 'ToolSearch' as an entry")
	}
	// The manifest header prose uses the new tool name.
	if strings.Contains(got, "action='load'") {
		t.Error("manifest header must NOT mention \"action='load'\" (removed: no action param)")
	}
	if !strings.Contains(got, "ToolSearch") {
		t.Errorf("manifest header must mention 'ToolSearch'; got: %s", got)
	}
	if !strings.Contains(got, "names") || !strings.Contains(got, "query") {
		t.Errorf("manifest header must mention 'names' and 'query' (new param-inferred wording); got: %s", got)
	}
}

// TestBuildManifest_NameOnlyListsTheNameAlone is Dataset D2 row 4 at the
// builder: a tool at name_only is listed by name, with no description.
func TestBuildManifest_NameOnlyListsTheNameAlone(t *testing.T) {
	surface := ToolSurface{Levels: map[string]string{"create_agent": config.VisibilityNameOnly}}
	got := surface.BuildManifest([]Tool{
		&fakeManifestTool{name: "create_agent", desc: "Create a new agent.", cat: CategoryAgents},
	}, nil)
	if !strings.Contains(got, "  - create_agent\n") {
		t.Errorf("a name_only tool must be listed by its name alone; got:\n%s", got)
	}
	if strings.Contains(got, "Create a new agent.") {
		t.Errorf("a name_only tool must carry no description; got:\n%s", got)
	}
}

func TestBuildManifest_ExcludesLoaded(t *testing.T) {
	surface := listedSurface("create_agent", "update_agent")
	toolList := []Tool{
		&fakeManifestTool{name: "create_agent", desc: "Create a new agent.", cat: CategoryAgents},
		&fakeManifestTool{name: "update_agent", desc: "Update agent.", cat: CategoryAgents},
	}
	loaded := map[string]bool{"create_agent": true}
	got := surface.BuildManifest(toolList, loaded)

	if strings.Contains(got, "create_agent") {
		t.Error("manifest must not include already-loaded tool create_agent")
	}
	if !strings.Contains(got, "update_agent") {
		t.Error("manifest must still include unloaded update_agent")
	}
}

func TestBuildManifest_EmptyWhenAllExcluded(t *testing.T) {
	// Only full, hidden and infra tools — the manifest must be empty. On a
	// fresh-install surface read_file starts Full and create_agent starts
	// Hidden (Dataset D7 row 18).
	toolList := []Tool{
		&fakeManifestTool{name: "read_file", desc: "Read.", cat: CategoryFilesystem},
		&fakeManifestTool{name: "create_agent", desc: "Create.", cat: CategoryAgents},
		&fakeManifestTool{name: "ToolSearch", desc: "Discover and load tools.", cat: CategoryToolDiscovery},
	}
	got := (ToolSurface{}).BuildManifest(toolList, nil)
	if got != "" {
		t.Errorf("BuildManifest should return empty string when no listed tools remain, got: %q", got)
	}
}

func TestBuildManifest_EmptyInput(t *testing.T) {
	got := (ToolSurface{}).BuildManifest(nil, nil)
	if got != "" {
		t.Errorf("BuildManifest(nil, nil) should return \"\", got %q", got)
	}
	got = (ToolSurface{}).BuildManifest([]Tool{}, map[string]bool{})
	if got != "" {
		t.Errorf("BuildManifest([], {}) should return \"\", got %q", got)
	}
}

func TestBuildManifest_GroupsByCategory(t *testing.T) {
	surface := listedSurface("z_agents_tool", "a_browser_tool")
	toolList := []Tool{
		&fakeManifestTool{name: "z_agents_tool", desc: "Agents desc.", cat: CategoryAgents},
		&fakeManifestTool{name: "a_browser_tool", desc: "Browser desc.", cat: CategoryBrowser},
	}
	got := surface.BuildManifest(toolList, nil)

	agentsIdx := strings.Index(got, "## agents")
	browserIdx := strings.Index(got, "## browser")
	if agentsIdx == -1 {
		t.Error("manifest missing ## agents section")
	}
	if browserIdx == -1 {
		t.Error("manifest missing ## browser section")
	}
	// agents < browser lexicographically, so agents section comes first.
	if agentsIdx > browserIdx {
		t.Errorf("categories not sorted: agents index %d > browser index %d", agentsIdx, browserIdx)
	}
}

func TestBuildManifest_SortedNamesWithinCategory(t *testing.T) {
	surface := listedSurface("z_tool", "a_tool", "m_tool")
	toolList := []Tool{
		&fakeManifestTool{name: "z_tool", desc: "Z tool.", cat: CategoryAgents},
		&fakeManifestTool{name: "a_tool", desc: "A tool.", cat: CategoryAgents},
		&fakeManifestTool{name: "m_tool", desc: "M tool.", cat: CategoryAgents},
	}
	got := surface.BuildManifest(toolList, nil)

	aIdx := strings.Index(got, "a_tool")
	mIdx := strings.Index(got, "m_tool")
	zIdx := strings.Index(got, "z_tool")
	if aIdx == -1 || mIdx == -1 || zIdx == -1 {
		t.Fatalf("manifest missing expected tools: %q", got)
	}
	if aIdx >= mIdx || mIdx >= zIdx {
		t.Errorf("tools within category not sorted: a=%d m=%d z=%d in:\n%s", aIdx, mIdx, zIdx, got)
	}
}

func TestBuildManifest_TruncatesMultiLineDescription(t *testing.T) {
	surface := listedSurface("multi_line_tool")
	toolList := []Tool{
		&fakeManifestTool{
			name: "multi_line_tool",
			desc: "First line only.\nThis second line must NOT appear.",
			cat:  CategoryAgents,
		},
	}
	got := surface.BuildManifest(toolList, nil)

	if strings.Contains(got, "second line must NOT appear") {
		t.Error("manifest must truncate multi-line description to first line only")
	}
	if !strings.Contains(got, "First line only.") {
		t.Error("manifest missing first line of description")
	}
}

// TestBuildManifest_TruncatesLongDescription is Dataset D2 row 2 at the
// builder: a 200-character description is cut at the 140-character cap (C-1).
// The spec does not say whether a truncation marker counts inside the 140
// (open question Q-CUT in the Part U report), so the test accepts a cut at 140
// characters or at 137 plus a 3-character marker, with or without the marker,
// and rejects anything else: no cut at all, a cut far too early, or a cut far
// too late.
func TestBuildManifest_TruncatesLongDescription(t *testing.T) {
	long := strings.Repeat("x", 200)
	surface := listedSurface("long_tool")
	toolList := []Tool{
		&fakeManifestTool{name: "long_tool", desc: long, cat: CategoryAgents},
	}
	got := surface.BuildManifest(toolList, nil)

	// Find the entry line.
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "long_tool") {
			parts := strings.SplitN(line, " — ", 2)
			if len(parts) != 2 {
				t.Fatalf("could not split entry line on \" — \": %q", line)
			}
			desc := parts[1]
			if !strings.HasPrefix(desc, strings.Repeat("x", specLineCap-3)) {
				t.Errorf("description cut too early: want at least %d leading characters, got %q", specLineCap-3, desc)
			}
			if strings.Contains(desc, strings.Repeat("x", specLineCap+1)) {
				t.Errorf("description not cut at the %d-character cap: %q", specLineCap, desc)
			}
			// The original 200 'x' characters must not appear unbroken — proves
			// the text was actually cut.
			if strings.Contains(desc, long) {
				t.Error("description was not truncated at all (full 200-char string present)")
			}
			return
		}
	}
	t.Error("long_tool not found in manifest")
}

// TestBuildManifest_TruncationDoesNotSplitMultiByteRune proves the UTF-8
// safety half of the listed-line cut: a description whose 140th character
// boundary falls inside a multi-byte character (an em-dash, common in this
// codebase's descriptions) must not be cut mid-codepoint. A raw byte slice
// would produce invalid UTF-8 here.
func TestBuildManifest_TruncationDoesNotSplitMultiByteRune(t *testing.T) {
	surface := listedSurface("utf8_tool")
	// 139 ASCII runes + an em-dash at rune index 139 (0-based), then more
	// ASCII text — the em-dash straddles byte offset 139 (a 3-byte UTF-8
	// sequence), which is exactly where a byte-slice[:140] would cut it.
	desc := strings.Repeat("x", 139) + "—" + strings.Repeat("y", 50)
	toolList := []Tool{
		&fakeManifestTool{name: "utf8_tool", desc: desc, cat: CategoryAgents},
	}
	got := surface.BuildManifest(toolList, nil)

	if !utf8.ValidString(got) {
		t.Fatal("BuildManifest produced invalid UTF-8")
	}
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "utf8_tool") {
			parts := strings.SplitN(line, " — ", 2)
			if len(parts) != 2 {
				t.Fatalf("could not split entry line on \" — \": %q", line)
			}
			if !utf8.ValidString(parts[1]) {
				t.Errorf("truncated description is invalid UTF-8: %q", parts[1])
			}
			return
		}
	}
	t.Error("utf8_tool not found in manifest")
}

// TestVisibility_StartingListedDescriptionsFitWithoutTruncation is the
// contract the cut places on description authors: every tool that STARTS at
// name_and_description on a fresh install (Dataset D7 row 2: serve_web) has a
// Description() first line (the text up to the first '\n', or the whole
// string if there is none) that fits within the 140-character cap WITHOUT
// being cut. A tool that fails this must be given a short, self-contained
// opening line (with the fuller detail moved after a '\n') rather than relying
// on the builder to cut it.
func TestVisibility_StartingListedDescriptionsFitWithoutTruncation(t *testing.T) {
	var fresh ToolSurface
	checked := 0
	for _, tool := range GeneralBuiltinMetadata() {
		name := tool.Name()
		if fresh.LevelOf(name) != config.VisibilityNameAndDescription {
			continue
		}
		checked++
		raw := tool.Description()
		line := raw
		if idx := strings.IndexByte(raw, '\n'); idx >= 0 {
			line = raw[:idx]
		}
		line = strings.TrimSpace(line)
		if n := utf8.RuneCountInString(line); n > specLineCap {
			t.Errorf(
				"tool %q starts at name_and_description and its Description() first line is %d runes (> %d), so it is cut in the manifest; give it a short, self-contained opening line: %q",
				name, n, specLineCap, line,
			)
		}
	}
	// The instrument must be able to see something: D7 row 2 says serve_web
	// starts at name_and_description and the general catalog carries it.
	if checked == 0 {
		t.Fatal("no catalog tool starts at name_and_description, so this check inspected nothing (Dataset D7 row 2 names serve_web)")
	}
}

func TestBuildManifest_Deterministic(t *testing.T) {
	// Same input produces the same output on repeated calls. The surface lists
	// all three names, so the output is not the empty string both times.
	surface := listedSurface("b_tool", "a_tool", "c_tool")
	toolList := []Tool{
		&fakeManifestTool{name: "b_tool", desc: "B.", cat: CategoryBrowser},
		&fakeManifestTool{name: "a_tool", desc: "A.", cat: CategoryAgents},
		&fakeManifestTool{name: "c_tool", desc: "C.", cat: CategoryAgents},
	}
	first := surface.BuildManifest(toolList, nil)
	second := surface.BuildManifest(toolList, nil)
	if first == "" {
		t.Fatal("control: the manifest of three listed tools must not be empty")
	}
	if first != second {
		t.Errorf("BuildManifest is not deterministic:\nfirst:  %q\nsecond: %q", first, second)
	}
}

func TestBuildManifest_AllLoadedReturnsEmpty(t *testing.T) {
	surface := listedSurface("create_agent", "list_agents")
	toolList := []Tool{
		&fakeManifestTool{name: "create_agent", desc: "Create.", cat: CategoryAgents},
		&fakeManifestTool{name: "list_agents", desc: "List.", cat: CategoryAgents},
	}
	// Control: with nothing loaded both tools are listed, so the empty result
	// below is caused by the loaded set and nothing else.
	if surface.BuildManifest(toolList, nil) == "" {
		t.Fatal("control: both tools are listed when nothing is loaded")
	}
	loaded := map[string]bool{"create_agent": true, "list_agents": true}
	got := surface.BuildManifest(toolList, loaded)
	if got != "" {
		t.Errorf("all tools loaded: expected empty manifest, got %q", got)
	}
}

// scopeCoreFullTierTools is the set of tools that are ScopeCore sysagent tools
// registered per-agent via the sysagent layer (pkg/sysagent/tools/), NOT via
// GeneralBuiltinMetadata(). They are absent from the general builtin catalog
// by design — the catalog is a general-purpose capability reference; ScopeCore
// tools are wired into the agent loop via registerCoreAgentSysTools and
// related helpers. Listing them here keeps TestManifestNamesResolveInCatalog
// honest about the distinction without requiring a circular import from
// pkg/tools → pkg/sysagent.
var scopeCoreFullTierTools = map[string]bool{
	"get_workspace": true,
	"grep":          true,
}

// TestManifestNamesResolveInCatalog guards against the silent-rename class of
// regression (the §7 tool-rename bug): if a tool of the 37-tool oracle, or the
// infra tool, is renamed in the catalog without updating the starting levels,
// the renamed tool silently starts Hidden. This test fails loudly when an
// oracle name no longer corresponds to a registered builtin.
//
// ScopeCore tools (e.g. get_workspace) are exempt from the GeneralBuiltinMetadata
// check because they are registered via the sysagent layer, not the general
// builtin catalog. They are listed in scopeCoreFullTierTools above.
func TestManifestNamesResolveInCatalog(t *testing.T) {
	present := make(map[string]bool)
	for _, tool := range GeneralBuiltinMetadata() {
		present[tool.Name()] = true
	}
	for _, name := range adr090FullTools {
		if scopeCoreFullTierTools[name] {
			// ScopeCore tool registered via sysagent layer, not GeneralBuiltinMetadata.
			continue
		}
		if !present[name] {
			t.Errorf(
				"full-level starting tool %q is not a registered builtin (renamed or removed?) — update the starting levels in pkg/config/tool_visibility.go or add to scopeCoreFullTierTools if it is a ScopeCore sysagent tool",
				name,
			)
		}
	}
	for _, name := range InfraManifestToolNames() {
		if !present[name] {
			t.Errorf(
				"infra-tier tool %q is not a registered builtin (renamed or removed?) — update infraManifestToolNames",
				name,
			)
		}
	}
	// ADR-071 D3: the same silent-rename hazard applies to the one tool that
	// starts listed (Dataset D7 row 2: serve_web).
	if !present["serve_web"] {
		t.Error("serve_web (the one tool that starts at name_and_description) is not a registered builtin (renamed or removed?) — update nameAndDescriptionStartingTools in pkg/config/tool_visibility.go")
	}
}

// TestToolSurface_PromotedTools_C2 preserves the former everyday-tool
// regression coverage under ADR-090: all surviving members start Full.
func TestToolSurface_PromotedTools_C2(t *testing.T) {
	var fresh ToolSurface
	for _, name := range []string{"bash", "create_task", "update_task", "list_tasks"} {
		if got := fresh.TierOf(name); got != ManifestFull {
			t.Errorf("ADR-090: TierOf(%q) = %v, want ManifestFull", name, got)
		}
		if got := fresh.LevelOf(name); got != config.VisibilityFull {
			t.Errorf("ADR-090: LevelOf(%q) = %q, want %q", name, got, config.VisibilityFull)
		}
	}

	// The infra loader must be ManifestInfra (not Full, not Lazy).
	if got := fresh.TierOf("ToolSearch"); got != ManifestInfra {
		t.Errorf("C2: TierOf(\"ToolSearch\") = %v, want ManifestInfra", got)
	}

	for _, name := range []string{"bash", "create_task", "update_task", "list_tasks"} {
		if fresh.TierOf(name) == ManifestInfra {
			t.Errorf("C2: TierOf(%q) = ManifestInfra, want otherwise", name)
		}
	}
}

// TestInfraManifestToolNames_Set asserts the infra accessor returns the expected
// sorted set (single source of truth consumed by the loop's force-include).
// The set is just {"ToolSearch"}.
func TestInfraManifestToolNames_Set(t *testing.T) {
	got := InfraManifestToolNames()
	want := []string{"ToolSearch"}
	if len(got) != len(want) {
		t.Fatalf("InfraManifestToolNames() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("InfraManifestToolNames()[%d] = %q, want %q", i, got[i], want[i])
		}
		if (ToolSurface{}).TierOf(got[i]) != ManifestInfra {
			t.Errorf("TierOf(%q) != ManifestInfra", got[i])
		}
	}
}

// ── Starting-level drift tests ──────────────────────────────────────────────
//
// These tests pin the exact starting levels so any future silent change — a
// tool added without a recorded level, a name moved between levels without a
// deliberate decision — is caught at build time (FR-034). The literal name
// lists are transcribed from ADR-071 §4.1 and Dataset D7, never re-derived
// from a count.

// TestToolSurface_FreshInstall_ListedSetIsServeWebOnly: of every tool in the
// catalog, exactly serve_web (Dataset D7 row 2) and create_image (image spec
// FR-02) start listed. Originally 8 previewed names; navigate was retired
// outright, the ADR-071 amendment of 2026-09-14 moved create_plan and
// execute_plan in, and ADR-090 then moved the plan tools to the full set,
// leaving serve_web alone until create_image joined it.
func TestToolSurface_FreshInstall_ListedSetIsServeWebOnly(t *testing.T) {
	var fresh ToolSurface
	var got []string
	for _, tool := range GeneralBuiltinMetadata() {
		if fresh.LevelOf(tool.Name()) == config.VisibilityNameAndDescription {
			got = append(got, tool.Name())
		}
	}
	sort.Strings(got)
	if len(got) != 2 || got[0] != "create_image" || got[1] != "serve_web" {
		t.Fatalf("catalog tools starting at name_and_description = %v, want [create_image serve_web]", got)
	}
	if tier := fresh.TierOf("serve_web"); tier != ManifestLazy {
		t.Errorf("listed name serve_web must be ManifestLazy (loaded on demand), got %v", tier)
	}
	// S-38: the listed line reads "serve_web — <first line of its description>".
	plan := fresh.Plan("serve_web", "Serve a web app.\nSecond line.", false)
	if want := "serve_web — Serve a web app."; plan.ManifestLine != want {
		t.Errorf("Plan(serve_web).ManifestLine = %q, want %q", plan.ManifestLine, want)
	}
	if plan.InRequest {
		t.Error("a listed tool has no definition in the request until a ToolSearch load")
	}
}

// TestVisibility_SearchOnlyToolsRemainInSearchIndex proves the load-bearing
// property of the lazy tiers: a tool below the full level (hidden or listed)
// remains a member of the BM25 search corpus SnapshotSearchableTools builds,
// because that corpus admits every tool whose level is not full and that is
// not ToolSearch (C-15) — a listed line must never decide search membership,
// or every hidden tool silently vanishes from the only channel by which it is
// reachable. This is a STATIC membership property (FR-031): what the index
// contains, asserted without running a search.
func TestVisibility_SearchOnlyToolsRemainInSearchIndex(t *testing.T) {
	reg := NewToolRegistry()
	deferred := []string{"create_agent", "browser_navigate", "send_email", "delete_workspace"}
	for _, n := range deferred {
		reg.Register(&fakeManifestTool{name: n, desc: "search-only tool " + n, cat: CategorySystem})
	}
	// A listed tool too, as a control — it must ALSO be in the index (it is
	// lazy and findable; only its manifest-block line differs from a hidden one).
	reg.Register(&fakeManifestTool{name: "serve_web", desc: "serve web", cat: CategoryWeb})
	// A full-level tool, as a negative control — must NOT be in the index.
	reg.Register(&fakeManifestTool{name: "delegate", desc: "delegate", cat: CategoryDelegation})

	snap := reg.SnapshotSearchableTools()
	indexed := make(map[string]bool, len(snap.Docs))
	for _, d := range snap.Docs {
		indexed[d.Name] = true
	}

	for _, n := range deferred {
		if !indexed[n] {
			t.Errorf("hidden tool %q is missing from SnapshotSearchableTools' corpus — "+
				"it is now unreachable by ANY channel (not listed, not searchable)", n)
		}
	}
	if !indexed["serve_web"] {
		t.Error("control: listed tool serve_web must also be in the search corpus")
	}
	if indexed["delegate"] {
		t.Error("control: full-level tool \"delegate\" must NOT be in the search corpus")
	}
}

// knowledgeManifestToolNames is ADR-068 D15.3's vault-records family
// (knowledge_describe, knowledge_find, knowledge_read, knowledge_edit,
// knowledge_restructure, knowledge_configure — see
// pkg/agent/knowledge_tools.go's registerKnowledgeTools and
// pkg/coreagent/catalog_count_test.go's currentKnowledgeToolNames, widened by
// knowledge_list and knowledge_base_create). It is a closed list transcribed
// from those ADRs and tests, kept apart from ADR-071 §4.1's transcription
// because that list predates ADR-068 and never mentions these names.
var knowledgeManifestToolNames = []string{
	"knowledge_describe", "knowledge_find", "knowledge_read", "knowledge_list",
	"knowledge_edit", "knowledge_restructure", "knowledge_configure", "knowledge_base_create",
}

// TestVisibility_KnowledgeToolsAreSearchOnly pins the ADR-068 knowledge
// family's starting level: all eight start Hidden (Dataset D7 row 18: every
// static tool outside the 37 and serve_web), deliberately — lazy, unlisted,
// findable through ToolSearch, never full and never listed.
//
// Registration is unconditional for every agent (instance.go's
// registerKnowledgeTools), so the every-turn token cost of these names is
// governed entirely by this starting level: full tools are charged a full JSON
// schema on every turn regardless of whether they were used; hidden tools are
// charged nothing until loaded and cost zero manifest-block text either. A
// tool moved from this set into the 37 or into the listed set would silently
// reintroduce a fixed per-turn cost across every agent; this test exists so
// that move can only ever be deliberate.
func TestVisibility_KnowledgeToolsAreSearchOnly(t *testing.T) {
	var fresh ToolSurface
	for _, name := range knowledgeManifestToolNames {
		if got := fresh.TierOf(name); got != ManifestLazy {
			t.Errorf("TierOf(%q) = %v, want ManifestLazy", name, got)
		}
		if got := fresh.LevelOf(name); got != config.VisibilityHidden {
			t.Errorf("LevelOf(%q) = %q, want %q — knowledge tools must never start Full or listed", name, got, config.VisibilityHidden)
		}
		if plan := fresh.Plan(name, "A knowledge tool.", false); plan.ManifestLine != "" || plan.InRequest || !plan.Searchable {
			t.Errorf("Plan(%q) = %+v, want no definition, no manifest line, findable through ToolSearch", name, plan)
		}
	}
}

// TestVisibility_GrepIsUpfront pins the ADR-081 D11 / ADR-090 ruling for the
// "grep" agent tool (unified-search-and-grep-spec.md MV-7): grep is one of the
// 37 tools that start Full (Dataset D7 row 18) and is never listed as a lazy
// line.
func TestVisibility_GrepIsUpfront(t *testing.T) {
	const name = "grep"
	var fresh ToolSurface

	if got := fresh.TierOf(name); got != ManifestFull {
		t.Errorf("TierOf(%q) = %v, want ManifestFull", name, got)
	}
	if got := fresh.LevelOf(name); got != config.VisibilityFull {
		t.Errorf("LevelOf(%q) = %q, want %q", name, got, config.VisibilityFull)
	}
	if plan := fresh.Plan(name, "Search file contents.", false); !plan.InRequest || plan.ManifestLine != "" {
		t.Errorf("Plan(%q) = %+v, want a definition in the request and no manifest line", name, plan)
	}
}

// TestVisibility_EveryCatalogNameHasRecordedLevel: every name
// GeneralBuiltinMetadata() returns must start at one of the four valid levels
// and its tier must follow from that level, never silently fall through.
// Concretely: a full level is ManifestFull, every other level is ManifestLazy,
// and no catalog tool other than ToolSearch resolves ManifestInfra.
func TestVisibility_EveryCatalogNameHasRecordedLevel(t *testing.T) {
	validLevels := map[string]bool{
		config.VisibilityHidden:             true,
		config.VisibilityNameOnly:           true,
		config.VisibilityNameAndDescription: true,
		config.VisibilityFull:               true,
	}
	var fresh ToolSurface
	seen := 0
	for _, tool := range GeneralBuiltinMetadata() {
		name := tool.Name()
		if name == "ToolSearch" {
			continue // infra, not subject to level classification
		}
		seen++
		lvl := fresh.LevelOf(name)
		if !validLevels[lvl] {
			t.Errorf("catalog tool %q starts at invalid level %q", name, lvl)
		}
		switch tier := fresh.TierOf(name); tier {
		case ManifestFull:
			if lvl != config.VisibilityFull {
				t.Errorf("catalog tool %q resolves ManifestFull but its level is %q", name, lvl)
			}
		case ManifestLazy:
			if lvl == config.VisibilityFull {
				t.Errorf("catalog tool %q resolves ManifestLazy but its level is full", name)
			}
		case ManifestInfra:
			// Should not happen for a non-ToolSearch name; flag it if it does.
			t.Errorf("catalog tool %q unexpectedly resolves ManifestInfra", name)
		}
	}
	if seen == 0 {
		t.Fatal("the general builtin catalog is empty, so this check inspected nothing")
	}
}

// TestManifest_RenderedBlockContainsOnlyServeWebPreview proves FR-033's
// rendered line count for the one listed tool a fresh install has: serve_web
// in the web category, a 2-line header, one blank line, one category line and
// one tool line (5 lines). The tool list also carries three hidden tools, so
// the absence of their lines is not vacuous.
func TestManifest_RenderedBlockContainsOnlyServeWebPreview(t *testing.T) {
	toolList := []Tool{
		&fakeManifestTool{name: "serve_web", desc: "Serve web.", cat: CategoryWeb},
		&fakeManifestTool{name: "create_agent", desc: "Create an agent.", cat: CategoryAgents},
		&fakeManifestTool{name: "browser_navigate", desc: "Navigate.", cat: CategoryBrowser},
		&fakeManifestTool{name: "send_email", desc: "Send an email.", cat: CategoryAgents},
	}
	got := (ToolSurface{}).BuildManifest(toolList, nil)
	if got == "" {
		t.Fatal("BuildManifest returned empty string for the serve_web line")
	}
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	if len(lines) != 5 {
		t.Errorf("rendered manifest block has %d lines, want 5 (header, help, spacer, category, tool):\n%s", len(lines), got)
	}
	if !strings.Contains(got, "  - serve_web — Serve web.") {
		t.Errorf("the block must list serve_web as \"name — description\"; got:\n%s", got)
	}
	// Non-vacuous: the hidden tools were in the list and must not be listed.
	for _, n := range []string{"create_agent", "browser_navigate", "send_email"} {
		if strings.Contains(got, "  - "+n) {
			t.Errorf("a fresh-install block must not contain hidden tool %q", n)
		}
	}
}
