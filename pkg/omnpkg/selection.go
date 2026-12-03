package omnpkg

// selection.go — one selection for every entry point (epic #1094 landing 1,
// base S5; Chief Architect ruling F7). Everything, one workspace, Quick
// Export, Backup and a hand-picked list only fill a Selection; one resolver
// turns it into the list of items for the review, the export, the catalog and
// the CLI.
//
// Interface commit: the types and the resolver's signature. The resolver is
// base logic; until then Export and BuildExportPlan read AgentIDs only, as in
// slice B2.

// Export scopes (PackageExportPlanRequest.scope). ScopeAgents is in format.go.
// ScopeWorkspace is a label only: the resolver treats it exactly as ScopePick
// (B6 request R5); the manifest and the audit record it.
const (
	ScopePick       = "pick"
	ScopeWorkspace  = "workspace"
	ScopeEverything = "everything"
)

// Selection limits (S5).
const (
	// MaxSelectionRoots is the most roots (agent_ids plus roots) of a pick or
	// workspace selection, and the most exclude entries.
	MaxSelectionRoots = 500
)

// EverythingDefaultTypes are the include options an Everything selection
// (and so the Backup button) turns on when the request names none. Open
// question Q-BASE-2 (founder): the recommendation is memory, knowledge and
// work files ticked; kept as this one server-side value so either answer is
// a one-line change (Chief Architect base spec check, point 5). Not in the
// contract.
var EverythingDefaultTypes = []string{IncludeMemory, IncludeKnowledge, IncludeFiles}

// Values of details.reason on export_selection_invalid (S5, contract 2.4).
const (
	SelectionReasonNoRoots              = "no_roots"
	SelectionReasonTooManyAgents        = "too_many_agents"
	SelectionReasonDuplicateRoot        = "duplicate_root"
	SelectionReasonTooManyRoots         = "too_many_roots"
	SelectionReasonScopeRootsMismatch   = "scope_roots_mismatch"
	SelectionReasonRootTypeNotExport    = "root_type_not_exportable"
	SelectionReasonExcludeNotInSelected = "exclude_not_in_selection"
	SelectionReasonOwnerMissing         = "owner_missing"
	SelectionReasonBuiltInSkill         = "built_in_skill"
)

// Selection names what to export. A slice-B2 request fills AgentIDs only (1
// to MaxBundleAgents distinct agent IDs, B2A-03) and leaves Scope empty,
// which means ScopeAgents.
type Selection struct {
	Scope    string       // agents (or ""), pick, workspace, everything
	AgentIDs []string     // agent roots
	Roots    []ElementRef // roots of any registered kind (pick, workspace)
	Exclude  []ElementRef // always wins; excluding an owner removes its owned parts
	Types    []string     // include options: memory, knowledge, files
	// TypesGiven says the request carried types (r3 I11): absent means the
	// scope's default (EverythingDefaultTypes for everything, else none);
	// given, including an empty list, means exactly Types.
	TypesGiven bool
}

// ResolvedItem is one item of a resolved selection.
type ResolvedItem struct {
	Ref        ElementRef
	Owner      string   // ref of the owner, for owned parts
	RequiredBy []string // refs of the chosen items that pulled it in
	Root       bool     // chosen by the person (not a dependency or owned part)
}

// ResolvedSelection is the resolver's answer: the items in bundle order
// (agents in B2 order, then kinds by Order, owned parts right after their
// owner) and the items left out by exclude.
type ResolvedSelection struct {
	Scope    string
	AgentIDs []string // the agents of Items, in B2 order
	Items    []ResolvedItem
	Excluded []ElementRef
}

// ResolveSelection turns sel into the list of items (S5): the scope rules,
// dependencies to a fixed point (B6 R1), owned parts by types, exclude
// always wins, the refusals and the order. Used by review, export, catalog
// and CLI. Base logic; the interface commit answers not_built.
func ResolveSelection(h Host, src ExportSource, sel Selection) (*ResolvedSelection, error) {
	return nil, newErr(CodeNotBuilt)
}
