package omnpkg

// kinds.go — the one item interface of the bundle engine (epic #1094 landing
// 1, base S3, S6, S10; Chief Architect ruling F2). Every kind of item other
// than the landed agent path (skills, MCP servers, agent memory, workspace
// settings, work files, knowledge) is one ItemKind in one or two files of its
// own, registered from init(). The engine, the gateway and the CLI loop over
// Kinds() and never name a kind; the element type constants below are the
// only place the names live.
//
// Interface commit: declarations and the registry (S3 is an interface-commit
// piece). The loops that call the kinds are base logic.

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

// Element types of landing 1 (ElementTypeAgent is in format.go). Reserved
// types are constants only; no kind of this build registers them.
const (
	ElementTypeSkill           = "skill"
	ElementTypeConnector       = "connector"
	ElementTypeAgentMemory     = "agent_memory"
	ElementTypeWorkspace       = "workspace"
	ElementTypeWorkFiles       = "work_files"
	ElementTypeKnowledge       = "knowledge"
	ElementTypeWorkspaceMemory = "workspace_memory" // reserved (B6 decides)
	ElementTypeSession         = "session"          // reserved (B9)
)

// Apply phases (base S9). A kind writes in each phase of KindInfo.Phases (or
// WritePhase) and publishes in PublishPhase; agents are the landed path in
// phases 20 (pending records) and 40 (joined and published).
const (
	PhaseBeforeAgents   = 10 // skills, MCP servers; hidden work files and knowledge (B6 R2); the workspace folder reservation item (B6 r4 RQ6)
	PhaseAgentsPending  = 20 // landed createPending, then owned-by-agent kinds per agent
	PhaseWorkspace      = 30 // workspace instructions and record
	PhaseAgentsJoined   = 40 // landed joinAndPublish
	PhaseWorkspaceParts = 50 // workspace parts that need the record (unused by B6 rev 3)
	PhaseLast           = 60 // team extras and delegation lines, last (ADR D-E5.1)
)

// Kind order (KindInfo.Order; base S3, R6): Plan runs in this order after
// the agents, and rows and manifest elements follow it. An owned kind has a
// higher Order than each of its owner kinds (agent_memory is owned by agents
// and workspaces, I36), so its owners' targets are known when it plans.
const (
	OrderSkill       = 10
	OrderConnector   = 20
	OrderWorkspace   = 30
	OrderAgentMemory = 40
	OrderWorkFiles   = 50
	OrderKnowledge   = 60
)

// Include options: the values of the request's types list (base S5).
const (
	IncludeMemory    = "memory"
	IncludeKnowledge = "knowledge"
	IncludeFiles     = "files"
)

// ItemKind is one kind of bundle item (CA F2). The engine, the gateway and the
// CLI loop over Kinds() and never name a kind. A kind lives in one or two files
// of its own and registers itself from init().
type ItemKind interface { //nolint:interfacebloat // one registration contract for every bundle kind (CA F2); splitting would hand each kind N interfaces
	Info() KindInfo

	// read (export side)

	// Catalog lists the exportable items of this kind on this install.
	Catalog(h Host) ([]CatalogItem, error)
	// Dependencies lists the optional dependencies of chosen items (skills and
	// MCP servers follow agents; a workspace's team members). I24: chosen is
	// the whole frontier (every ref added in the last round, of any kind,
	// agents included) and every registered kind is asked; a kind answers
	// only for the refs it knows how to consume and ignores the rest. The
	// resolver asks again with the refs returned until nothing new appears
	// (B6 R1, R2 closure).
	Dependencies(h Host, chosen []ElementRef) ([]ElementRef, error)
	// Owned lists the owned parts of owner for the include options in types
	// (memory of an agent; files, knowledge of a workspace).
	Owned(h Host, owner ElementRef, types []string) ([]ElementRef, error)
	// Collect captures refs coherently under the kind's own store boundary:
	// elements, left-out rows, needs_secrets, disclosures and review rows.
	// Every file goes through CaptureFile or CaptureBytes; no BundleFile.Open
	// reads live state. The whole resolved selection (the chosen agents
	// included, B3 R-2) is h.Run().Selection.
	Collect(ctx context.Context, h Host, refs []ElementRef) (KindCapture, error)

	// check (reader, upload)

	// Check checks one element of this kind against its manifest and payload.
	Check(el ManifestElement, m *Manifest, payload PayloadSource) error

	// preview line and plan (upload preview and apply prepare; writes nothing)

	// Plan plans the import of this kind's elements: journal items with
	// Identity, Fingerprint, Target, TargetRevision and Receipts filled in (W1),
	// preview rows, warnings, this kind's part of the rename map and of the
	// join targets, disclosures. It runs after the agents' plan, in Order,
	// and reads h.Run() for Mode, Decisions and TargetOf.
	Plan(ctx context.Context, h Host, els []ManifestElement, payload PayloadSource, preview bool) (KindPlan, error)

	// write, publish, undo, recover (apply, live undo, start-up recovery)

	// Write does one side effect for one journal item (write-ahead W2–W4);
	// it.Phase says which phase (B6 R2). A refusal by the kind's own create
	// rule with nothing written is a *PackageError with code
	// element_not_creatable (B3 R-5); any other error means the step may have
	// written and the import is undone.
	Write(ctx context.Context, h Host, it *JournalItem, payload PayloadSource) error
	// Publish makes the item visible; a no-op when Write already published.
	Publish(ctx context.Context, h Host, it *JournalItem) error
	// Undo is the ONE undo, used live and at start-up; idempotent; it
	// checkpoints undone (W6). It acts only on an item the import owns (S8
	// P1–P4). Under UndoAutomatic (U1) every owned item is removed (add) or
	// restored from its before-image (replace, in-place merge), whatever was
	// edited since; a merge removes only its receipt log's done entries.
	// Under UndoPerson ("Undo this import", founder Q128: the whole import,
	// never one item) the loop has already decided undo or kept (U2), and
	// h.Run().Guard is set: every destructive call runs CheckUndoParts, Mark
	// and the call inside the store's own lock in one hold (U2a); a
	// difference returns ErrChangedSinceApproval with nothing removed. An
	// item the import does not own is never touched (r3 I4).
	Undo(ctx context.Context, h Host, it JournalItem) error
	// Present reports that the item is owned by the import and its step is
	// complete (for a phase item: that phase's result) (r3 I5).
	Present(ctx context.Context, h Host, it JournalItem) (bool, error)
}

// BatchWriter is implemented by a kind that writes all its items of one
// phase in one side effect (r3 I6; the MCP server kind's one config write).
// The loop then calls WriteBatch once per phase instead of Write per item.
type BatchWriter interface {
	WriteBatch(ctx context.Context, h Host, items []*JournalItem, payload PayloadSource) error
}

// OwnedCleaner is implemented by an owned kind that keeps data under its
// owners whether or not an item of it travelled (r3 I7; agent memory). The
// loop calls CleanOwned for every owner the import created whose type is in
// the kind's OwnerTypes, right before that owner is undone; idempotent.
// guard is nil under UndoAutomatic; under UndoPerson the cleaner runs the
// U2a steps with it inside its store's lock before removing anything (I38).
type OwnedCleaner interface {
	CleanOwned(ctx context.Context, h Host, owner ElementRef, ownerTarget string, guard *UndoGuard) error
}

// ChangeChecker is implemented by a kind whose owned items person undo may
// remove (I30). Changed is read-only: it builds the item's current footprint
// parts (U2f) and compares them with the owner's Baseline (U2g). It returns
// the parts it saw, which the decide pass persists as the item's Approved
// (I37), and a plain reason when something changed.
//
// I39: the footprint of an owner (workspace, agent) covers everything the
// real inverse cascade deletes, stores outside the owner's directory included
// (tasks, channel bindings, cron jobs, sessions, mailboxes, profile, media for
// a workspace; sessions, cron jobs, grants for an agent), built from the same
// matcher functions the cascade stages use; a parity test keeps the two in
// step (U2b). A kind without ChangeChecker is kept by person undo, never
// silently destroyed.
type ChangeChecker interface {
	Changed(ctx context.Context, h Host, it JournalItem) (changed bool, reason string, parts UndoParts, err error)
}

// AfterCommitter is implemented by a kind that has a best-effort step after
// the import's commit point (B6 R3: the workspace kind's WorkspaceCreated).
// The loop calls it once per journal item of the kind after the reload; an
// error becomes a result warning, never an undo.
type AfterCommitter interface {
	AfterCommit(ctx context.Context, h Host, it JournalItem) error
}

// ResultReporter is implemented by a kind whose result row or warnings
// depend on what Write really did, not on the preview (CA ruling 67; B5-17,
// B5-RM-02). The loop calls it once per journal item of the kind after the
// commit point and before the apply answer. It is read-only and reads only
// the item's own write evidence (its ReceiptLog and journal fields), never
// live state. An error becomes a result warning, never an undo. A kind
// without it keeps its preview row. Count key for files left as they were
// on this install: kept_yours.
type ResultReporter interface {
	Result(ctx context.Context, h Host, it JournalItem) (ItemRow, []Warning, error)
}

// KindInfo is the static description of a kind.
type KindInfo struct {
	Type          string
	Schema        int      // highest element schema read
	Prefix        string   // package path prefix, e.g. "omnipus/skills/"
	MaxFileBytes  int64    // per-file cap for the files of an element of this kind (r3 I10; agent files keep 1 MiB)
	MaxPerBundle  int      // most elements of this kind in one bundle; 0 = no own limit (B6 R7; too_many_elements)
	OwnerTypes    []string // non-empty = owned kind (I36: agent_memory is owned by agent and workspace); empty = root-eligible (R1)
	Order         int      // display and manifest order group
	WritePhase    int      // phase of Write (table S9)
	Phases        []int    // B6 R2: every phase Write runs in, one JournalItem per phase with the same Ref; empty = [WritePhase]
	PublishPhase  int      // phase of Publish (equal to WritePhase when Write publishes)
	LabelOne      string   // "skill"
	LabelMany     string   // "Skills"
	IncludeOption string   // "" or the types value that turns this owned kind on ("memory", "files", "knowledge")
	ClaimsLeftOut []string // legacy left_out row types it replaces (K12)
	FreeTextNoun  string   // noun added to free_text_copied when present (K13)
}

// ElementRef names one item: on the export side by this install's ID, on the
// import side by the bundle source_id. Its ref string is "<Type>:<ID>".
type ElementRef struct {
	Type string
	ID   string
}

// CatalogItem is one exportable item of the catalog (base S15; mapped by the
// gateway onto PackageCatalog.items).
type CatalogItem struct {
	Ref        string
	Kind       string
	ID         string
	Name       string
	Exportable bool
	Reason     string   // plain reason when Exportable is false
	AgentKind  string   // agents only
	Requires   []string // refs of the items it uses
	Owner      string   // ref of the owner, for owned parts (never offered as roots)
	// ExcludeEffect is plain, true text saying what happens on the other
	// install when this item is left out (r3 I12).
	ExcludeEffect string
	Bytes         int64 // size when cheap to know; 0 = unknown (r3 I13)
	// EverythingOnly marks an owned part that only a full backup carries:
	// its overview counts it, picking single items does not offer it.
	EverythingOnly bool
}

// OwnedSourceID is the owner-qualified source ID "<ownerID>/<localID>" of an
// owned item whose local ID is unique only inside its owner (work files,
// knowledge) (r3 I14).
func OwnedSourceID(ownerID, localID string) string { return ownerID + "/" + localID }

// KindPlan is one kind's part of an import plan.
type KindPlan struct {
	Items       []JournalItem // planned items with targets and pre-minted fingerprints
	Rows        []ItemRow     // preview rows
	Warnings    []Warning
	Renames     ImportRenames // this kind's part of the rename map
	Disclosures []PlanDisclosure
	// JoinTargets maps a bundle agent ref to the new ID of the workspace it
	// joins in phase 40 (B6 R6); agents not in the map join workspace_id or
	// the default workspace.
	JoinTargets map[string]string
}

// KindCapture is one kind's part of an export capture.
type KindCapture struct {
	Elements    []BundleElement
	LeftOut     []LeftOutItem
	NeedsSecret []NeedsSecret
	Disclosures []PlanDisclosure
	Rows        []ItemRow
}

// ItemRow is the engine form of one generic row (base S10); the gateway maps
// it onto the generated PackageItemRow. Names, counts, sizes and plain text
// only.
type ItemRow struct {
	Ref           string
	Kind          string
	KindLabel     string
	SourceID      string
	Name          string
	Action        string // export, add, replace, merge, skip, removed, restore
	AgentKind     string
	Owner         string
	ProposedName  string
	FinalName     string
	Renamed       bool
	NewID         string
	WorkspaceID   string
	TargetID      string
	TargetName    string // optional in the contract; required by CheckRowTargetName on a replace/merge row with exactly one target
	TargetChoices []ItemTargetChoice
	Bytes         int64
	Files         []PlanFileEntry
	FileCount     int
	Counts        map[string]int
	Details       []string
	RequiredBy    []string
	Requires      []string
	SecretNames   []string
	AddressCheck  bool
	OpenTarget    string // agent, workspace, skills, mcp_servers
	ExcludeEffect string // r3 I12
	// Overwrites lists the files this step writes over (CA rulings 66, 107):
	// at most 50, sorted, relative to the item's folder; the producer caps
	// it. OverwriteCount is the full number, set whenever Overwrites is.
	Overwrites     []string
	OverwriteCount int
}

// ItemTargetChoice is one existing item a Replace or Merge row can act on.
type ItemTargetChoice struct {
	ID   string
	Name string
}

// Row actions (PackageItemRow.action).
const (
	RowActionExport  = "export"
	RowActionAdd     = "add"
	RowActionReplace = "replace"
	RowActionMerge   = "merge"
	RowActionRemoved = "removed"
	RowActionRestore = "restore"
)

// CheckRowTargetName enforces the target_name rule (CA ruling, 3 Dec 2026:
// target_name stays optional in the contract): a replace or merge row with
// exactly one target (TargetID set, or exactly one TargetChoices entry)
// always names it, so the page never shows "Will replace" without a name. A
// row with several choices and none chosen yet has no single target. The
// loop calls it on every preview and result row before the answer.
func CheckRowTargetName(r ItemRow) error {
	if r.Action != RowActionReplace && r.Action != RowActionMerge {
		return nil
	}
	if r.TargetID == "" && len(r.TargetChoices) != 1 {
		return nil
	}
	if strings.TrimSpace(r.TargetName) == "" {
		return fmt.Errorf("omnpkg: %s row %s has one target but no target_name", r.Action, r.Ref)
	}
	return nil
}

// BundleElement is one element to write into a bundle with its files (S6).
type BundleElement struct {
	Element ManifestElement
	Files   []BundleFile
}

// BundleFile is one file of a BundleElement, made by CaptureFile or
// CaptureBytes (capture.go). Open is called only while the file is written
// and reads the immutable capture, never live state (r3 I8).
type BundleFile struct {
	Path   string
	Mode   int64 // 0644, 0755 for executable
	Size   int64
	SHA256 string // lowercase hex of the captured bytes
	Open   func() (io.ReadCloser, error)
	// ModTime is the file's own time for its archive entry (memory files:
	// the app orders notes by it). Zero: the time of the export.
	ModTime time.Time
}

// PayloadSource is the read side of a bundle's files (S6). The base
// implements it over the in-memory payload; BE2 replaces the implementation
// with the on-disk extraction without changing the type. Open returns a
// reader that checks the size and SHA-256 against the manifest; a mismatch
// is an error at end of file (payload_changed). A kind reads a file to its
// end before committing what it writes from it (r3 I9).
type PayloadSource interface {
	Open(path string) (io.ReadCloser, error)
	Size(path string) (int64, bool)
	Paths() []string
}

// kindRegistry holds the registered kinds. Kinds register from init(), so
// registration finishes before any request; the mutex keeps a test-only
// registration race-free.
var kindRegistry struct {
	mu     sync.RWMutex
	byType map[string]ItemKind
}

// RegisterKind registers k (base S3, interface commit). It panics on a nil
// kind, an empty Type or a duplicate Type.
func RegisterKind(k ItemKind) {
	if k == nil {
		panic("omnpkg: RegisterKind of a nil kind")
	}
	t := k.Info().Type
	if t == "" {
		panic("omnpkg: RegisterKind of a kind with an empty Type")
	}
	kindRegistry.mu.Lock()
	defer kindRegistry.mu.Unlock()
	if kindRegistry.byType == nil {
		kindRegistry.byType = map[string]ItemKind{}
	}
	if _, dup := kindRegistry.byType[t]; dup {
		panic("omnpkg: kind " + t + " is registered twice")
	}
	kindRegistry.byType[t] = k
}

// Kinds returns the registered kinds in Order, then Type.
func Kinds() []ItemKind {
	kindRegistry.mu.RLock()
	defer kindRegistry.mu.RUnlock()
	out := make([]ItemKind, 0, len(kindRegistry.byType))
	for _, k := range kindRegistry.byType {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Info(), out[j].Info()
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		return a.Type < b.Type
	})
	return out
}

// KindOf returns the registered kind of element type t.
func KindOf(t string) (ItemKind, bool) {
	kindRegistry.mu.RLock()
	defer kindRegistry.mu.RUnlock()
	k, ok := kindRegistry.byType[t]
	return k, ok
}
