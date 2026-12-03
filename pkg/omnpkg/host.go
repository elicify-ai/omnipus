package omnpkg

// host.go — the services a kind may use (epic #1094 landing 1, base S4; Chief
// Architect ruling F2). Kinds touch the install only through Host and their
// own store packages. The gateway implements Host once
// (pkg/gateway/rest_packages_host.go), for requests and at boot for
// start-up recovery. Host offers services, never kinds: no method names a
// kind of item.

import (
	"context"
	"errors"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// Host is the install as a kind sees it.
type Host interface {
	// Home is $OMNIPUS_HOME.
	Home() string
	// Actor is the audit actor of the request ("" at boot).
	Actor() string
	// RunningConfig is the running config; it never opens config.json (ADR
	// D-E4 layer 1).
	RunningConfig() *config.Config
	// UpdateConfig changes the config through the gateway's one config
	// writer (safeUpdateConfigJSON under configMu).
	UpdateConfig(fn func(*config.Config) error) error
	// ReconcileMCP applies the MCP server config to the running servers.
	ReconcileMCP() error
	// CredentialNames lists the stored credential names (never values).
	CredentialNames() ([]string, error)
	// DeleteCredentials removes the named credentials.
	DeleteCredentials(names []string) error
	// AgentRecord returns the stored record JSON of agent id (as
	// ExportSource.AgentRecord).
	AgentRecord(id string) ([]byte, error)
	// AgentHomeDir returns the home folder of the stored agent id.
	AgentHomeDir(id string) (string, error)
	// IsBuiltinSkill reports a skill shipped with Omnipus.
	IsBuiltinSkill(slug string) bool
	// IsCoreAgent reports a built-in, system or shipped agent of this
	// install: the landed export rule (ExportSource.IsCoreAgent), never a
	// copy (B6 r4 RQ1).
	IsCoreAgent(id string) bool
	// RemoveSkillGrants removes slug from every agent's skill grants (the
	// existing delete grant editor).
	RemoveSkillGrants(slug string) error
	// Workspaces holds the workspace services only the gateway can run.
	Workspaces() WorkspaceAccess
	// Run is the facts of this request (r3 I1); never nil. The gateway
	// builds one Host per request and one at boot; kinds keep no request
	// state of their own.
	Run() *RunContext
	// Checkpoint persists it in the import journal: the journal file written
	// atomically, the file and its folder synced (r3 I2, write-ahead W4/W6).
	Checkpoint(it *JournalItem) error
}

// Operations a RunContext describes (RunContext.Op).
const (
	RunOpReview  = "review"
	RunOpExport  = "export"
	RunOpCatalog = "catalog"
	RunOpPreview = "preview"
	RunOpReplan  = "replan"
	RunOpApply   = "apply"
	RunOpUndo    = "undo"
	RunOpRecover = "recover"
)

// Undo policies (RunContext.UndoPolicy, S8 U1/U2).
const (
	UndoAutomatic = "automatic" // failure and start-up recovery: every owned item is removed or restored
	UndoPerson    = "person"    // "Undo this import" (founder Q128): the whole import; an owned item edited since the write is kept and listed
)

// RunContext is the facts of one request a kind reads (r3 I1).
type RunContext struct {
	Op         string              // RunOp*
	Selection  *ResolvedSelection  // review and export: after exclusions; nil on the import side
	Mode       string              // import side: new, replace, merge
	Decisions  map[string]Decision // import side: by bundle ref
	Targets    TargetLookup        // import side: every planned item and agent
	UndoPolicy string              // UndoAutomatic or UndoPerson
}

// Decision is the person's choice for one bundle item (PackageImportDecision).
type Decision struct {
	Action   string // add, replace, merge
	TargetID string
}

// TargetLookup answers the new ID or name on this install of a bundle ref:
// agents (their new IDs, minted at prepare) and every planned item (B5
// R-B5-1, B6 R4).
type TargetLookup interface {
	TargetOf(ref string) (id string, ok bool)
}

// Errors of WorkspaceAccess.DeleteWorkspace (B6 r4 RQ2). Either one leaves
// the journal item not undone, so the import ends rollback_incomplete (J3).
var (
	// ErrWorkspaceCleanupIncomplete: a delete stage could not be verified.
	ErrWorkspaceCleanupIncomplete = errors.New("omnpkg: workspace cleanup incomplete")
	// ErrNeedsRunningGateway: the step needs services that run only after
	// the gateway started (boot recovery's first pass).
	ErrNeedsRunningGateway = errors.New("omnpkg: needs running gateway")
)

// WorkspaceDeleteOutcome is what WorkspaceAccess.DeleteWorkspace removed
// (BE4 list). NotFound: the workspace was already gone (not an error).
type WorkspaceDeleteOutcome struct {
	NotFound     bool
	TasksRemoved int
	ChatsRemoved int
}

// WorkspaceAccess is the gateway's workspace services a kind calls (B6
// requests R3 and R8; method list from BE4 report 1). The workspace kinds
// read and write workspace records, instructions, delegation lines and
// folders through pkg/workspace directly; only the steps that need the
// running gateway are here. The audit actor is Host.Actor(). A new method is
// a BE1 base amendment.
type WorkspaceAccess interface {
	// TeamMemberCheck refuses an agent that may not be a team member here
	// (the predicates the workspace team editor uses).
	TeamMemberCheck(agentID string) error
	// IsWorkerAgent reports an agent that works only as a worker.
	IsWorkerAgent(agentID string) bool
	// DelegationDepthCeiling is the install's delegation depth ceiling.
	DelegationDepthCeiling() int
	// ValidateDelegation checks delegation lines against team and the
	// gateway's loop check; it returns the lines kept.
	ValidateDelegation(team map[string]bool, edges []workspace.DelegationEdge) ([]workspace.DelegationEdge, error)
	// DeleteWorkspace removes workspace id with everything made in it, as
	// the REST workspace delete does (its stages in place, not moved), when
	// its revision still equals expectedRevision. Used by the workspace
	// kind's Undo after the record was written.
	//
	// B6 r4 RQ2: it is idempotent. With the record already gone it runs the
	// remaining stages by ID only. It verifies every stage by ID and returns
	// an error wrapping ErrWorkspaceCleanupIncomplete, naming the stages not
	// verified, when any is left. The boot Host (no running services) returns
	// ErrNeedsRunningGateway; start-up recovery then runs one more pass after
	// the gateway's services start and before the HTTP listener accepts
	// requests.
	DeleteWorkspace(ctx context.Context, id, expectedRevision string) (WorkspaceDeleteOutcome, error)
	// WorkspaceCreated runs the gateway's best-effort steps after a
	// workspace is created (knowledge attach, team main chats), as at
	// create. Called after the import's commit point.
	WorkspaceCreated(ctx context.Context, id string) error
}
