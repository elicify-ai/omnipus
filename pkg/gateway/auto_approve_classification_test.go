// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// ADR-092 D9 §6 drift guard.
//
// docs/internal/specs/adr-092-auto-for-other-tools-design.md §6 lists seven
// checks the classifier table (pkg/tools/auto_approve.go, lane L1) must
// keep satisfying against the gateway's own real startup catalog
// (buildCentralBuiltinRegistry — the SAME function boot calls, per
// grep_tools_wire_test.go's precedent: assert on the function's OUTPUT, not
// on source containing a call). Each check is a pure function over data so
// it can be run twice: once against the real table (must pass) and once
// against a deliberately mutated copy (must fail) — the mutation self-check
// T13 requires, proving the guard can actually catch the drift it claims to
// catch rather than vacuously passing.
package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

// goldenAskList is a literal, reviewable copy of the 27 catalog tool names
// the founder's ruled choices file
// (/Users/danielpiatkowski/Desktop/auto-approve-choices.json, saved
// 2026-09-23T14:20:18Z) marks "asks" — every non-MCP entry with
// choice=="asks". Moving a tool off this list, or onto it, needs a
// deliberate edit HERE as well as in pkg/tools/auto_approve.go's table
// (§6 point 6): that is the point of the golden copy.
var goldenAskList = []string{
	"add_mcp_server",
	// Browser parity spec #2306 FR-043: browser_evaluate and
	// browser_upload_file leave the ask-list — with Auto-approve on they run,
	// and the new browser_login/browser_steps join as AutoRuns, never here.
	"configure_channel",
	"configure_provider",
	"create_agent",
	"delete_agent",
	"delete_task",
	"delete_workspace",
	"disable_channel",
	"edit_skill",
	"enable_channel",
	"environment_setup",
	"install_skill",
	"remove_mcp_server",
	"reply",
	"request_mount",
	"run_doctor",
	"send_email",
	"serve_web",
	"set_config",
	"test_channel",
	"test_provider",
	"update_agent",
	"update_workspace",
	// omnipus-system-agent FR-021 (2026-10-13): the connection, permission
	// and secret-removal/selection tools join the ask-list — the deliberate
	// two-place edit (this golden copy and pkg/tools/auto_approve.go).
	"connect_channel",
	"set_channel_outbound", // channels FR-032: explicit AutoAsks, never fallback-only.
	"connect_mailbox",
	"remove_secret",
	"select_secret_version",
	"set_agent_permissions",
}

// catalogToolNames returns every name buildCentralBuiltinRegistry(nil) —
// the SAME function the gateway calls at boot for GET /api/v1/tools — puts
// in the process-wide builtin catalog. This is the coverage universe for
// checks 1, 2 and 4.
func catalogToolNames(t *testing.T) []string {
	t.Helper()
	reg, _ := buildCentralBuiltinRegistry(nil)
	all := reg.All()
	names := make([]string, 0, len(all))
	for _, tl := range all {
		names = append(names, tl.Name())
	}
	sort.Strings(names)
	return names
}

// --- Check 1: coverage — every catalog tool has an explicit table entry ---

func checkCoverage(catalogNames []string, table map[string]tools.AutoApproveClass) []string {
	var errs []string
	for _, name := range catalogNames {
		if _, ok := table[name]; !ok {
			errs = append(errs, "tool \""+name+"\" has no explicit Auto-approve classification entry; add an explicit entry; the default is ASKS")
		}
	}
	return errs
}

func TestAutoApproveClassification_CoversEveryCatalogTool(t *testing.T) {
	names := catalogToolNames(t)
	table := tools.AutoApproveClassTable()
	if errs := checkCoverage(names, table); len(errs) > 0 {
		t.Errorf("classification table coverage gap(s):\n%s", strings.Join(errs, "\n"))
	}
}

func TestAutoApproveClassification_MutationSelfCheck_CoverageCatchesRemoval(t *testing.T) {
	names := catalogToolNames(t)
	table := tools.AutoApproveClassTable()
	if errs := checkCoverage(names, table); len(errs) != 0 {
		t.Fatalf("precondition failed: the real table already fails coverage: %v", errs)
	}
	mutated := make(map[string]tools.AutoApproveClass, len(table))
	for k, v := range table {
		mutated[k] = v
	}
	delete(mutated, "grep") // grep is a real catalog tool (TestCentralBuiltinRegistry_CarriesGrep)
	if errs := checkCoverage(names, mutated); len(errs) == 0 {
		t.Fatal("mutation self-check failed: deleting the \"grep\" entry did not make the coverage check fail")
	}
}

// --- Check 2: no stale entries — every table key is a real catalog tool, or bash ---

func checkNoStaleEntries(catalogNames []string, table map[string]tools.AutoApproveClass) []string {
	known := make(map[string]bool, len(catalogNames)+1)
	for _, n := range catalogNames {
		known[n] = true
	}
	known["bash"] = true // §3.7: bash keeps its own mechanism, and IS in the catalog too.
	var errs []string
	for name := range table {
		if !known[name] {
			errs = append(errs, "table entry \""+name+"\" names no tool in the gateway's builtin catalog and is not \"bash\"")
		}
	}
	sort.Strings(errs)
	return errs
}

// pendingBuiltinClassificationNames is the explicit future-tool inventory in
// omnipus-system-agent-spec §6.5 / §15: WU-4/5/6/7 and landing 2. These names
// may be classified before implementation, but may NOT excuse a catalogue
// entry with no implementation. In particular, the implemented FR-024 tool
// set_agent_permissions is not an exception. Never union all static names.
// Browser parity #2306 FR-043: browser_login and browser_steps join here —
// FR-043 classifies them before their tools exist; both names come off this
// list when their tools register.
var pendingBuiltinClassificationNames = []string{
	"request_secret", "list_secrets", "remove_secret", "select_secret_version",
	"connect_channel", "connect_mailbox", "read_conversation", "list_mailboxes",
	"browser_login", "browser_steps", // #2306 FR-043, until the tools exist
}

func classifiedNames(t *testing.T) []string {
	t.Helper()
	return append(catalogToolNames(t), pendingBuiltinClassificationNames...)
}

// implementedBuiltinToolNames deliberately reads the EXECUTABLE registries,
// not buildCentralBuiltinRegistry, any metadata factory, the static-name list
// or the Auto table. NewAgentInstance/registerSharedTools and WireSysagentDeps
// populate these independently of the central catalogue (§6.5). Union every
// native role so role-specific registration is covered without policy filtering.
func implementedBuiltinToolNames(t *testing.T) []string {
	t.Helper()
	api := l1WU2WiredPermissionAPI(t)
	// gateway_boot::setupAndStartServices supplies serve_web after loop
	// construction. Run its real registration path, not a metadata substitute.
	served := agent.NewServedSubdirs()
	t.Cleanup(served.Stop)
	api.agentLoop.WireTier13Deps(agent.Tier13Deps{ServedSubdirs: served})
	api.agentLoop.WireSysagentDeps(&systools.Deps{})
	registry := api.agentLoop.GetRegistry()
	if _, ok := registry.GetAgent("omnipus"); !ok {
		t.Fatal("implementation census has no Omnipus native agent")
	}
	implemented := make(map[string]bool)
	for _, id := range registry.ListAgentIDs() {
		instance, ok := registry.GetAgent(id)
		if !ok || instance == nil || instance.Tools == nil {
			t.Fatalf("implementation census has no executable registry for agent %q", id)
		}
		for _, name := range instance.Tools.List() {
			implemented[name] = true
		}
	}
	// FR-029: browser_upload_file has a concrete implementation but is held
	// out of RegisterTools. Construct that type directly; do NOT read its name
	// from BrowserBuiltinMetadata, which is part of the catalogue under test.
	heldUpload := &browser.UploadFileTool{}
	implemented[heldUpload.Name()] = true
	// §6.5 names these independent family controls. An empty/partial census
	// is a broken instrument, not evidence that the catalogue is complete.
	for _, name := range []string{"create_agent", "set_agent_permissions", "write_file", "grep", "knowledge_read", "ToolSearch"} {
		if !implemented[name] {
			t.Fatalf("implementation census is missing required control %q", name)
		}
	}
	names := make([]string, 0, len(implemented))
	for name := range implemented {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func checkCatalogImplementations(catalogNames, implementedNames []string) []string {
	catalog := make(map[string]bool, len(catalogNames))
	for _, name := range catalogNames {
		catalog[name] = true
	}
	implemented := make(map[string]bool, len(implementedNames))
	var errs []string
	for _, name := range implementedNames {
		implemented[name] = true
		if !catalog[name] {
			errs = append(errs, "implemented tool \""+name+"\" is missing from the central builtin catalogue")
		}
	}
	for _, name := range catalogNames {
		if !implemented[name] {
			errs = append(errs, "central builtin catalogue entry \""+name+"\" has no independent implementation")
		}
	}
	sort.Strings(errs)
	return errs
}

func TestAutoApproveClassification_NoStaleTableEntries(t *testing.T) {
	catalogNames := catalogToolNames(t)
	implementedNames := implementedBuiltinToolNames(t)
	if errs := checkCatalogImplementations(catalogNames, implementedNames); len(errs) > 0 {
		t.Errorf("builtin catalogue/implementation mismatch:\n%s", strings.Join(errs, "\n"))
	}
	names := append(catalogNames, pendingBuiltinClassificationNames...)
	table := tools.AutoApproveClassTable()
	if errs := checkNoStaleEntries(names, table); len(errs) > 0 {
		t.Errorf("stale classification table entries:\n%s", strings.Join(errs, "\n"))
	}
}

func TestAutoApproveClassification_MutationSelfCheck_NoStaleEntriesCatchesGhostEntry(t *testing.T) {
	names := classifiedNames(t)
	table := tools.AutoApproveClassTable()
	if errs := checkNoStaleEntries(names, table); len(errs) != 0 {
		t.Fatalf("precondition failed: the real table already has stale entries: %v", errs)
	}
	mutated := make(map[string]tools.AutoApproveClass, len(table)+1)
	for k, v := range table {
		mutated[k] = v
	}
	mutated["no_such_tool_ever_registered"] = tools.AutoRuns
	if errs := checkNoStaleEntries(names, mutated); len(errs) == 0 {
		t.Fatal("mutation self-check failed: a ghost table entry did not make the no-stale-entries check fail")
	}
}

// --- Check 3: every key in the global policy ceiling has an entry ---

func checkCeilingCoverage(ceilingNames []string, table map[string]tools.AutoApproveClass) []string {
	var errs []string
	for _, name := range ceilingNames {
		if _, ok := table[name]; !ok {
			errs = append(errs, "sandbox.tool_policies ceiling key \""+name+"\" has no Auto-approve classification entry")
		}
	}
	return errs
}

func ceilingToolNames() []string {
	ceiling := config.DefaultToolPolicyCeiling()
	names := make([]string, 0, len(ceiling))
	for name := range ceiling {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func TestAutoApproveClassification_CoversEveryGlobalCeilingKey(t *testing.T) {
	names := ceilingToolNames()
	if len(names) == 0 {
		t.Fatal("config.DefaultToolPolicyCeiling() returned no keys — the ceiling seed is broken, not that there is nothing to check")
	}
	table := tools.AutoApproveClassTable()
	if errs := checkCeilingCoverage(names, table); len(errs) > 0 {
		t.Errorf("global tool-policy ceiling keys missing an Auto-approve entry:\n%s", strings.Join(errs, "\n"))
	}
}

func TestAutoApproveClassification_MutationSelfCheck_CeilingCoverageCatchesRemoval(t *testing.T) {
	names := ceilingToolNames()
	table := tools.AutoApproveClassTable()
	if errs := checkCeilingCoverage(names, table); len(errs) != 0 {
		t.Fatalf("precondition failed: the real table already fails ceiling coverage: %v", errs)
	}
	mutated := make(map[string]tools.AutoApproveClass, len(table))
	for k, v := range table {
		mutated[k] = v
	}
	delete(mutated, names[0])
	if errs := checkCeilingCoverage(names, mutated); len(errs) == 0 {
		t.Fatalf("mutation self-check failed: deleting ceiling key %q did not make the ceiling-coverage check fail", names[0])
	}
}

// --- Check 4: every AutoRunsIfArgs tool's live catalog instance implements the classifier ---

func checkClassifiersExist(instances map[string]tools.Tool, table map[string]tools.AutoApproveClass) []string {
	var errs []string
	names := make([]string, 0, len(table))
	for name, class := range table {
		if class == tools.AutoRunsIfArgs {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		inst, ok := instances[name]
		if !ok {
			errs = append(errs, "AutoRunsIfArgs tool \""+name+"\" has no live catalog instance to check")
			continue
		}
		if _, ok := inst.(tools.AutoApproveClassifier); !ok {
			errs = append(errs, "AutoRunsIfArgs tool \""+name+"\"'s live instance does not implement tools.AutoApproveClassifier")
		}
	}
	return errs
}

func catalogInstancesByName(t *testing.T) map[string]tools.Tool {
	t.Helper()
	reg, _ := buildCentralBuiltinRegistry(nil)
	out := make(map[string]tools.Tool, len(reg.All()))
	for _, tl := range reg.All() {
		out[tl.Name()] = tl
	}
	return out
}

func TestAutoApproveClassification_RunsIfArgsToolsImplementClassifier(t *testing.T) {
	instances := catalogInstancesByName(t)
	table := tools.AutoApproveClassTable()
	if errs := checkClassifiersExist(instances, table); len(errs) > 0 {
		t.Errorf("AutoRunsIfArgs classifier gap(s):\n%s", strings.Join(errs, "\n"))
	}
}

func TestAutoApproveClassification_MutationSelfCheck_ClassifiersExistCatchesMissingImpl(t *testing.T) {
	instances := catalogInstancesByName(t)
	table := tools.AutoApproveClassTable()
	if errs := checkClassifiersExist(instances, table); len(errs) != 0 {
		t.Skipf("precondition not met: a real AutoRunsIfArgs tool does not implement the classifier yet (expected until every lane lands): %v", errs)
	}
	mutated := make(map[string]tools.Tool, len(instances))
	for k, v := range instances {
		mutated[k] = v
	}
	// #920 (read-boundary-consistency-spec.md, Regression Test Requirements:
	// "tally update; check 4 still passes after classifier deletion"):
	// read_file is class runs now and carries no classifier, so the mutation
	// targets write_file, which stays runs_if_args (MV-5).
	mutated["write_file"] = stubNonClassifierTool{name: "write_file"}
	if errs := checkClassifiersExist(mutated, table); len(errs) == 0 {
		t.Fatal("mutation self-check failed: substituting a non-classifier stub for write_file did not make the classifiers-exist check fail")
	}
}

// stubNonClassifierTool is a minimal tools.Tool that deliberately does NOT
// implement tools.AutoApproveClassifier, for the check-4 mutation self-check.
type stubNonClassifierTool struct{ name string }

func (s stubNonClassifierTool) Name() string                 { return s.name }
func (s stubNonClassifierTool) Description() string          { return "stub" }
func (s stubNonClassifierTool) Parameters() map[string]any   { return map[string]any{} }
func (s stubNonClassifierTool) Scope() tools.ToolScope       { return tools.ScopeGeneral }
func (s stubNonClassifierTool) Category() tools.ToolCategory { return tools.CategoryFilesystem }
func (s stubNonClassifierTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	return tools.ErrorResult("stub: not callable")
}

// --- Check 5: safe default — an unknown name asks, and AutoAsks is the zero value ---

func TestAutoApproveClassification_UnknownToolDefaultsToAsks(t *testing.T) {
	if got := tools.AutoApproveClassOf("no_such_tool"); got != tools.AutoAsks {
		t.Errorf("AutoApproveClassOf(\"no_such_tool\") = %v, want AutoAsks", got)
	}
	if tools.AutoApproveClass(0) != tools.AutoAsks {
		t.Fatalf("AutoAsks is no longer the zero value of AutoApproveClass — an unclassified tool would silently stop asking")
	}
}

func TestAutoApproveClassification_MutationSelfCheck_SafeDefaultCatchesWrongExpectation(t *testing.T) {
	// A check written to expect the WRONG class for an unknown tool would
	// itself never fire — this proves such a check function CAN fail, i.e.
	// the assertion in the test above is not vacuously true.
	checkExpectsRuns := func() bool { return tools.AutoApproveClassOf("no_such_tool") == tools.AutoRuns }
	if checkExpectsRuns() {
		t.Fatal("mutation self-check failed: an unknown tool classified as AutoRuns would have gone undetected")
	}
}

// --- Check 6: ask-list lock — the golden 27 names equal the table's AutoAsks set exactly ---

func checkAskListLock(table map[string]tools.AutoApproveClass, golden []string) []string {
	goldenSet := make(map[string]bool, len(golden))
	for _, n := range golden {
		goldenSet[n] = true
	}
	tableAsks := make(map[string]bool)
	for name, class := range table {
		if class == tools.AutoAsks {
			tableAsks[name] = true
		}
	}
	var errs []string
	for n := range goldenSet {
		if !tableAsks[n] {
			errs = append(errs, "golden ask-list name \""+n+"\" is missing from the table's ASKS set")
		}
	}
	for n := range tableAsks {
		if !goldenSet[n] {
			errs = append(errs, "table ASKS tool \""+n+"\" is not on the golden ask-list")
		}
	}
	sort.Strings(errs)
	return errs
}

func TestAutoApproveClassification_AskListMatchesGoldenCopy(t *testing.T) {
	// Browser parity spec #2306 FR-043: 29 (31 - browser_evaluate -
	// browser_upload_file, which run under Auto-approve now).
	if len(goldenAskList) != 29 {
		t.Fatalf("goldenAskList has %d names, want 29 (+1 set_channel_outbound; 27 historical asks plus five FR-021, minus two r15 retired skill tools, minus browser_evaluate and browser_upload_file per browser parity #2306 FR-043)", len(goldenAskList))
	}
	table := tools.AutoApproveClassTable()
	if errs := checkAskListLock(table, goldenAskList); len(errs) > 0 {
		t.Errorf("ask-list drift against the founder-file golden copy:\n%s", strings.Join(errs, "\n"))
	}
}

func TestAutoApproveClassification_MutationSelfCheck_AskListLockCatchesMovedTool(t *testing.T) {
	table := tools.AutoApproveClassTable()
	if errs := checkAskListLock(table, goldenAskList); len(errs) != 0 {
		t.Fatalf("precondition failed: the real table already drifts from the golden ask-list: %v", errs)
	}
	// Move "delete_task" off the ask-list without touching the golden copy —
	// simulates someone flipping the table without the deliberate two-place edit.
	mutated := make(map[string]tools.AutoApproveClass, len(table))
	for k, v := range table {
		mutated[k] = v
	}
	if mutated["delete_task"] != tools.AutoAsks {
		t.Fatal("test fixture assumption broken: delete_task is not classified AutoAsks in the real table")
	}
	mutated["delete_task"] = tools.AutoRuns
	if errs := checkAskListLock(mutated, goldenAskList); len(errs) == 0 {
		t.Fatal("mutation self-check failed: moving delete_task off ASKS did not make the ask-list-lock check fail")
	}
}

// --- Check 7: no MCP names in the table ---

func checkNoMCPNames(table map[string]tools.AutoApproveClass) []string {
	var errs []string
	for name := range table {
		if strings.HasPrefix(name, "mcp_") {
			errs = append(errs, "table entry \""+name+"\" starts with \"mcp_\"; MCP tools are classified by annotation (§4), never listed here")
		}
	}
	sort.Strings(errs)
	return errs
}

func TestAutoApproveClassification_NoMCPNamesInTable(t *testing.T) {
	table := tools.AutoApproveClassTable()
	if errs := checkNoMCPNames(table); len(errs) > 0 {
		t.Errorf("MCP-prefixed names found in the static table:\n%s", strings.Join(errs, "\n"))
	}
}

func TestAutoApproveClassification_MutationSelfCheck_NoMCPNamesCatchesLeakedEntry(t *testing.T) {
	table := tools.AutoApproveClassTable()
	if errs := checkNoMCPNames(table); len(errs) != 0 {
		t.Fatalf("precondition failed: the real table already has MCP-prefixed entries: %v", errs)
	}
	mutated := make(map[string]tools.AutoApproveClass, len(table)+1)
	for k, v := range table {
		mutated[k] = v
	}
	mutated["mcp_github-mcp_create_issue"] = tools.AutoRuns
	if errs := checkNoMCPNames(mutated); len(errs) == 0 {
		t.Fatal("mutation self-check failed: an mcp_-prefixed table entry did not make the no-MCP-names check fail")
	}
}

// sysToolsSanity guards against catalogToolNames silently returning an
// empty/near-empty set (e.g. a nil systools.Deps causing every system tool
// constructor to bail) making every check above vacuously pass.
func TestAutoApproveClassification_CatalogSanity(t *testing.T) {
	names := catalogToolNames(t)
	if len(names) < 100 {
		t.Fatalf("buildCentralBuiltinRegistry(nil) only produced %d tool names; the ADR-092 D9 founder file classifies 110 catalog tools plus bash — this suite would pass vacuously against a near-empty catalog", len(names))
	}
	// Sanity that the system family specifically is present (it carries most
	// of the 27-name ask-list).
	sysNames := make(map[string]bool)
	for _, tl := range systools.AllTools(nil) {
		sysNames[tl.Name()] = true
	}
	if !sysNames["set_config"] {
		t.Fatal("systools.AllTools(nil) is missing \"set_config\" — the system family the ask-list golden copy depends on is not what this test assumed")
	}
}

// --- T16: GET /api/v1/tools carries auto_approve for every entry ---

// TestGetTools_CarriesAutoApproveForEveryEntry wires the SAME registry
// buildCentralBuiltinRegistry(nil) produces (the function boot itself calls
// — same precedent as catalogToolNames above) into a restAPI, then asserts
// every response entry other than "bash" carries a valid auto_approve
// value, and "bash" carries none at all — the contract's "never appears
// with this field set" (§7/J14), proved over the wire response, not just
// the Go struct.
func TestGetTools_CarriesAutoApproveForEveryEntry(t *testing.T) {
	api := newTestRestAPIWithHome(t)

	reg, _ := buildCentralBuiltinRegistry(nil)
	api.builtinRegistry = reg

	r := httptest.NewRequest(http.MethodGet, "/api/v1/tools", nil)
	r = withAdminRole(r)
	w := httptest.NewRecorder()
	api.HandleToolsRegistry(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/tools = %d, want 200: %s", w.Code, w.Body)
	}

	var entries []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &entries); err != nil {
		t.Fatalf("response did not unmarshal as a JSON array: %v", err)
	}
	if len(entries) < 100 {
		t.Fatalf("only %d entries in GET /api/v1/tools with the combined registry wired — the fixture is not building the catalog this test assumed", len(entries))
	}

	validValues := map[string]bool{"runs": true, "runs_if_args": true, "asks": true}
	checked := 0
	for _, entry := range entries {
		name, _ := entry["name"].(string)
		if entry["source"] != "builtin" {
			continue // MCP entries are covered by rest_tool_registry_mcp_test.go's own fixtures.
		}
		raw, present := entry["auto_approve"]
		if name == "bash" {
			if present {
				t.Errorf("bash entry carries auto_approve=%v; the contract says it never appears with this field set", raw)
			}
			continue
		}
		if !present {
			t.Errorf("tool %q has no auto_approve field in the GET /api/v1/tools response", name)
			continue
		}
		str, ok := raw.(string)
		if !ok || !validValues[str] {
			t.Errorf("tool %q auto_approve = %v, want one of runs|runs_if_args|asks", name, raw)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no non-bash builtin entries were checked — the fixture produced no usable entries")
	}
}

// TestGetTools_MCPAutoApproveMapsFromAnnotations proves the coordinator's
// L1/L2 integration note end to end: an MCP tool's wire auto_approve value
// comes from tools.ClassifyAutoApprove's Run boolean, not from inspecting
// AutoVerdict.Class — so AutoVerdictClassMCPNotDestructive (the Class an
// annotated-safe MCP tool's verdict carries, per
// pkg/tools/mcp_tool.go::MCPTool.AutoApproveVerdict) correctly surfaces as
// "runs" on the wire, and an unannotated tool correctly surfaces as "asks".
func TestGetTools_MCPAutoApproveMapsFromAnnotations(t *testing.T) {
	api := newTestRestAPIWithHome(t)

	mcpReg := tools.NewMCPRegistry()
	builtins := tools.NewBuiltinRegistry()
	readOnlyTool := tools.NewMCPTool(nil, "uat", &mcp.Tool{
		Name:        "safe_read",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	})
	unannotatedTool := tools.NewMCPTool(nil, "uat", &mcp.Tool{
		Name: "unlabelled_write",
	})
	collisions := mcpReg.RegisterServerTools("uat", []tools.Tool{readOnlyTool, unannotatedTool}, builtins)
	if len(collisions) != 0 {
		t.Fatalf("unexpected MCP registration collisions: %v", collisions)
	}
	api.mcpRegistry = mcpReg
	api.builtinRegistry = builtins // FR-125: listings read the central registry

	r := httptest.NewRequest(http.MethodGet, "/api/v1/tools", nil)
	r = withAdminRole(r)
	w := httptest.NewRecorder()
	api.HandleToolsRegistry(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/tools = %d, want 200: %s", w.Code, w.Body)
	}

	var entries []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &entries); err != nil {
		t.Fatalf("response did not unmarshal as a JSON array: %v", err)
	}
	byName := make(map[string]map[string]any, len(entries))
	for _, e := range entries {
		if name, ok := e["name"].(string); ok {
			byName[name] = e
		}
	}

	readOnlyEntry, ok := byName[readOnlyTool.Name()]
	if !ok {
		t.Fatalf("response is missing the read-only MCP tool %q", readOnlyTool.Name())
	}
	if got := readOnlyEntry["auto_approve"]; got != "runs" {
		t.Errorf("read-only-annotated MCP tool auto_approve = %v, want \"runs\" (verdict.Class was %q, mapped via Run, not Class)", got, tools.AutoVerdictClassMCPNotDestructive)
	}

	unannotatedEntry, ok := byName[unannotatedTool.Name()]
	if !ok {
		t.Fatalf("response is missing the unannotated MCP tool %q", unannotatedTool.Name())
	}
	if got := unannotatedEntry["auto_approve"]; got != "asks" {
		t.Errorf("unannotated MCP tool auto_approve = %v, want \"asks\"", got)
	}
}

// TestGetTools_ReadToolsServeAutoRuns is the gateway half of #920's US-6
// AS-3 / S-6.3 / FR-027 (read-boundary-consistency-spec.md): GET
// /api/v1/tools — the payload the Tools & Permissions marker renders —
// serves auto_approve "runs" for read_file, list_directory and grep, and
// keeps "runs_if_args" for the write/send tools (MV-5). Same wiring as
// TestGetTools_CarriesAutoApproveForEveryEntry.
func TestGetTools_ReadToolsServeAutoRuns(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	reg, _ := buildCentralBuiltinRegistry(nil)
	api.builtinRegistry = reg

	r := httptest.NewRequest(http.MethodGet, "/api/v1/tools", nil)
	r = withAdminRole(r)
	w := httptest.NewRecorder()
	api.HandleToolsRegistry(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/tools = %d, want 200: %s", w.Code, w.Body)
	}
	var entries []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &entries); err != nil {
		t.Fatalf("response did not unmarshal as a JSON array: %v", err)
	}
	got := map[string]any{}
	for _, e := range entries {
		if e["source"] != "builtin" {
			continue
		}
		name, _ := e["name"].(string)
		got[name] = e["auto_approve"]
	}
	want := map[string]string{
		"read_file": "runs", "list_directory": "runs", "grep": "runs",
		"write_file": "runs_if_args", "edit_file": "runs_if_args", "append_file": "runs_if_args", "send_file": "runs_if_args",
	}
	for name, wantClass := range want {
		if got[name] != wantClass {
			t.Errorf("GET /api/v1/tools %s auto_approve = %v, want %q (MV-5, FR-027)", name, got[name], wantClass)
		}
	}
}
