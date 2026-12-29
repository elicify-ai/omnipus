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
	"fmt"
	"io"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// Host is the install as a kind sees it.
type Host interface { //nolint:interfacebloat // one registration contract for every bundle kind (CA F2); splitting would hand each kind N interfaces
	// Home is $OMNIPUS_HOME.
	Home() string
	// ConfigPath is the config file that UpdateConfig of this same Host
	// writes. At start-up that is the file Omnipus was started with, which
	// need not be the config.json in Home.
	ConfigPath() string
	// Actor is the audit actor of the request ("" at boot).
	Actor() string
	// RunningConfig is the running config; it never opens config.json (ADR
	// D-E4 layer 1).
	RunningConfig() *config.Config
	// UpdateConfig changes the config through the gateway's one config
	// writer (safeUpdateConfigJSON under configMu). The result says whether
	// the save happened (I29, B4 R8): done when saved even if the in-memory
	// refresh failed, none when the file was left as it was, else unknown.
	// fn runs exactly once per call that reaches the write and is never
	// retried; it runs zero times when config.json cannot be read or parsed,
	// and the answer is then none with the error (CA ruling 113).
	UpdateConfig(fn func(*config.Config) error) (WriteResult, error)
	// ReconcileMCP applies the MCP server config to the running servers.
	ReconcileMCP() error
	// CredentialNames lists the stored credential names (never values). The
	// result is a set: its order is not promised (CA ruling 113).
	CredentialNames() ([]string, error)
	// DeleteCredentials removes the named credentials (I29: Persistence of
	// the credential store write). It makes the names absent and is
	// idempotent (CA ruling 113): a missing name counts as removed without an
	// error, a repeated name is handled once, an empty list writes nothing
	// and answers none with no error, and otherwise the answer is done when
	// every named credential is absent afterwards, even if this call removed
	// none; a program-owned name keeps its ProgramOwnedError. A name that the
	// stored settings use when it would be deleted stays, without an error.
	DeleteCredentials(names []string) (WriteResult, error)
	// CredentialInUse reports whether anything in the config references the
	// credential name (B4 request R4, B4C-29; Chief Architect ruling 51 G1),
	// answered from the names-only enumeration shared with pkg/credentials,
	// never by resolving a value. On an error the caller keeps the
	// credential.
	CredentialInUse(name string) (bool, error)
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
	// existing delete grant editor; I29: Persistence of that config write).
	RemoveSkillGrants(slug string) (WriteResult, error)
	// Workspaces holds the workspace services only the gateway can run.
	Workspaces() WorkspaceAccess
	// Agents holds the agent store and the agent services only the gateway
	// can run (CA rulings 155 Q3, 156; AgentAccess is in kind_agent.go).
	Agents() AgentAccess
	// Run is the facts of this request (r3 I1); never nil. The gateway
	// builds one Host per request and one at boot; kinds keep no request
	// state of their own.
	Run() *RunContext
	// Checkpoint persists it in the import journal: the journal file written
	// atomically, the file and its folder synced (r3 I2, write-ahead W4/W6).
	Checkpoint(it *JournalItem) error
}

// Persistence is what a Host method that writes install state reports about
// its own write (I29; base S4 "write evidence comes from the operation"). A
// kind records it and never reads running state to decide whether its own
// write persisted.
type Persistence string

const (
	PersistenceNone    Persistence = "none"    // nothing was written (E2)
	PersistenceDone    Persistence = "done"    // the write is on disk (E1); a refresh error after the save is still done
	PersistenceUnknown Persistence = "unknown" // the method cannot say (E3)
)

// WriteResult is the outcome of a Host write: its Persistence and the
// revision (or entry hash) the write produced, "" when there is none.
type WriteResult struct {
	Persistence Persistence
	Revision    string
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
	UndoPolicy string              // UndoAutomatic or UndoPerson; on recovery read from the journal (J3)
	// Private is this run's private folder (I23); never nil. Import: the
	// staging folder's private/ (the boot Host reopens it from the journal);
	// review and export: a per-request temp folder the loop removes.
	Private PrivateStore
	// Renames is the merged rename map of every kind's plan (base S7),
	// filled after every kind has planned; the agent kind maps a replaced or
	// merged record with it at Write (CA ruling 156 H3). Empty before that
	// and at undo and recovery, which use the before-image.
	Renames ImportRenames
	// DestinationWorkspaceID is the import's destination workspace, the
	// value the journal records as workspace_id (CA ruling 159 Q2): an
	// agent the agent kind replaces or merges into joins it in phase 40
	// when no bundle workspace names the agent (CA ruling 161 QA; a named
	// one joins through that workspace's team line, see
	// DropBundleJoinedAgentJoins). "" in a replan and at undo and recovery,
	// which join nothing.
	DestinationWorkspaceID string
	// Guard is the person-undo guard (I38, U2a) for the item being undone;
	// nil under UndoAutomatic and outside undo. Undo keeps its signature and
	// reads it here.
	Guard *UndoGuard
	// unverified is the loop's collector for the item being undone (CA
	// ruling 78); nil outside an undo call.
	unverified func(path string) error
}

// KeepUnverified lists path (relative to the item's folder, "/"
// separators, no "..") as a file this undo may have created but cannot
// prove it did (B5-RM-03, L-W, CA ruling 78). The file is kept, never
// removed, and the undo is not incomplete because of it. The loop saves the
// listing in the journal before it answers, so it survives every restart;
// a listing that cannot be saved is returned as an error. Outside an undo
// call it returns ErrNoUndoCollector.
func (r *RunContext) KeepUnverified(path string) error {
	if r == nil || r.unverified == nil {
		return ErrNoUndoCollector
	}
	if !safeUnverifiedPath(path) {
		return fmt.Errorf("%w: %q", ErrUnsafeUnverifiedPath, path)
	}
	return r.unverified(path)
}

// maxUnverifiedPath is the longest path KeepUnverified accepts.
const maxUnverifiedPath = 512

func safeUnverifiedPath(p string) bool {
	if p == "" || len(p) > maxUnverifiedPath || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\x00") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// Receipts is the ReceiptLog of it, named by it.Receipts in r.Private (I29).
func (r *RunContext) Receipts(it *JournalItem) ReceiptLog {
	return receiptLog{store: r.Private, base: it.Receipts}
}

// PrivateStore is a run-bound private folder (I23, I29). Names are one safe
// segment (SafeFileName). Its files are never served, logged, audited or put
// into a bundle or a row.
type PrivateStore interface {
	// Create makes a new file, mode 0600, in the run's 0700 folder; it fails
	// when the name exists. Close syncs the file and the folder.
	Create(name string) (io.WriteCloser, error)
	Open(name string) (io.ReadCloser, error)
	// Remove deletes name; a missing name is not an error.
	Remove(name string) error
	// List returns the names that start with prefix, sorted.
	List(prefix string) ([]string, error)
	// TempDir makes a new, empty 0700 folder inside the run's private
	// folder, named prefix followed by random characters (prefix is one
	// safe segment), and returns its absolute path. The caller removes it
	// after use. A folder left by a crash goes with the private folder.
	// Skill import scratch lives here (CA rulings 153, 154): the staging
	// sweep never deletes a live import's folder.
	TempDir(prefix string) (string, error)
}

// ReceiptLog is the one store for anything that grows (I29): an immutable
// plan file and numbered immutable done chunks over PrivateStore, never an
// append. Entries are opaque strings to the log; each kind defines them.
type ReceiptLog interface {
	// Plan writes the plan (merge candidates; never proof) once, at W1, as
	// one immutable file of any size.
	Plan(entries []string) error
	// Done writes one immutable numbered chunk of at most
	// MaxReceiptChunkEntries entries, created AFTER those additions
	// succeeded, so a chunk on disk is proof even with no checkpoint after it.
	Done(entries []string) error
	// Planned returns the plan; nil when no plan was written.
	Planned() ([]string, error)
	// Completed returns every done entry, chunks in order. It lists the
	// store, so a chunk is found even if no checkpoint followed it.
	Completed() ([]string, error)
}

// Decision is the person's choice for one bundle item (PackageImportDecision).
// Ref is the bundle ref the choice is for (CA ruling 147 Q2): the gateway
// copies the wire list into []Decision and CheckDecisions keys it by Ref.
type Decision struct {
	Ref      string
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
	// ErrNoUndoCollector: KeepUnverified was called outside an undo call.
	ErrNoUndoCollector = errors.New("omnpkg: no undo running to list an unverified addition")
	// ErrUnsafeUnverifiedPath: KeepUnverified got an empty, absolute,
	// backslash or dot-segment path.
	ErrUnsafeUnverifiedPath = errors.New("omnpkg: unsafe unverified addition path")
	// ErrUnverifiedRefHasSlash: the item ref contains "/" and cannot be
	// written in the owner form (no Owner, an Owner with "/", or an empty
	// local folder), so its unverified_addition entry would be ambiguous
	// (CA rulings 80, 123).
	ErrUnverifiedRefHasSlash = errors.New("omnpkg: unverified addition ref contains a slash")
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
	// kind's Undo after the record was written. The audit actor is
	// Host.Actor(). expectedRevision is the combined revision
	// (workspace.CombinedRevision of RevisionForState and
	// RevisionForInstructions, pkg/workspace/export_capture.go; never a
	// second formula); "" under UndoAutomatic, where nothing is compared.
	//
	// manifest is the cleanup manifest (B6 D6-12): the plan of the item's
	// ReceiptLog, written once before any delete stage, with the lines
	// "workspace:<id>", "agent:<id>" and "mailbox:<credential key>"; a
	// resumed call passes the same lines (Planned()), never re-derived.
	//
	// guard is nil under UndoAutomatic. Under UndoPerson it is passed into
	// the existing removeRecord stage (base U2h, I41), which calls it inside
	// its own LockID hold, after its revision check and before its first
	// destructive step; a difference returns ErrChangedSinceApproval with
	// nothing removed. The caller never takes LockID around this call.
	//
	// B6 r4 RQ2: it is idempotent. With the record already gone it runs the
	// remaining stages from the manifest. It verifies every stage by ID and
	// returns an error wrapping ErrWorkspaceCleanupIncomplete, naming the
	// stages not verified, when any is left. The boot Host (no running
	// services) returns ErrNeedsRunningGateway; start-up recovery then runs
	// one more pass after the gateway's services start and before the HTTP
	// listener accepts requests.
	DeleteWorkspace(ctx context.Context, id, expectedRevision string, manifest []string, guard *UndoGuard) (WorkspaceDeleteOutcome, error)
	// WorkspaceFootprint returns the WHOLE footprint of workspace id, inside
	// and outside its folder, as UndoParts ("store:key" to content hash; CA
	// ruling 111): ws:record, ws:instructions, ws:graph, file:<path> per
	// top-level entry of workspaces/<id>/ (hashed as a tree), task:<id>,
	// binding:<channel key>, cron:<job id>, session:<id> per main session
	// (transcript and uploads as one tree), mailbox:<key>, cred:<name> per
	// manifest credential key (hash of the name and presence only, never the
	// value; BASE-05), mailstate:<key>, browser:profile (tree), mount:<id>,
	// delegation:<id>, media:<path> per top-level entry (tree). The part list
	// is exactly the B6W-19 verification list. One function serves the decide
	// pass (workspace Changed), the Baseline after AfterCommit (U2g, I40) and
	// the E2 guard inside removeRecord. The boot Host (no running services)
	// returns ErrNeedsRunningGateway.
	WorkspaceFootprint(ctx context.Context, id string, manifest []string) (UndoParts, error)
	// JoinWorkspaceTeam is one phase-40 join of the revision chain (base W9,
	// B6 D6-11, RB-4): inside one LockID(workspaceID) hold it compares the
	// workspace's live combined revision (workspace.CombinedRevision, as for
	// DeleteWorkspace) with prevRevision (the revision the
	// import's previous mutation of this workspace returned) before the join
	// and before the self-row seed, then joins agentID (an agent that is
	// already a member only gets its missing self-row seeded) and returns
	// the post-write combined revision in WriteResult.Revision. A mismatch
	// returns a *PackageError with code target_changed and Persistence none
	// (nothing written).
	JoinWorkspaceTeam(ctx context.Context, workspaceID, agentID, prevRevision string) (WriteResult, error)
	// JoinTeam adds agentID to workspaceID's team and seeds its self-row,
	// as the landed join does, without publishing anything (CA rulings 156
	// H4, 159 Q4). added is decided inside the workspace lock hold: true
	// only when this call put the agent on the team (it was not a member
	// before), false when it already was one. An error with added true means
	// the membership landed but its self-row or confirm failed.
	JoinTeam(workspaceID, agentID string) (added bool, err error)
	// LeaveTeam removes agentID from workspaceID's team and every
	// delegation line with it (the landed leave). Persistence is done when
	// this call removed the membership, none when the agent was not a member
	// or the workspace is gone. guard is nil under UndoAutomatic; under
	// UndoPerson it is checked inside LeaveTeam's own lock hold, after the
	// membership read and before any write, as DeleteWorkspace does (base
	// U2a, CA ruling 159 Q4): a difference returns ErrChangedSinceApproval
	// with nothing removed. The caller never takes the workspace lock.
	LeaveTeam(workspaceID, agentID string, guard *UndoGuard) (WriteResult, error)
	// WorkspaceCreated runs the gateway's best-effort steps after a
	// workspace is created (knowledge attach, team main chats), as at
	// create. Called after the import's commit point.
	WorkspaceCreated(ctx context.Context, id string) error
}
