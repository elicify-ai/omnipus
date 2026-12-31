package omnpkg

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// JournalState is the journal's on-disk state (E1; Rollback contract,
// revision 7): started → committing → committed → done, or rolling_back →
// rolled_back / rollback_incomplete. done and rolled_back are terminal; the
// rest are unfinished.
type JournalState string

const (
	JournalStarted   JournalState = "started"
	JournalCommitted JournalState = "committed"
	JournalDone      JournalState = "done"
	// JournalCommitting (base S8 W8, I22): every item is complete (Present),
	// written and synced before committed. Recovery completes an import only
	// from committing or committed (K5).
	JournalCommitting JournalState = "committing"
	// JournalRollingBack (base S8 W7, I22): the decision to undo, with every
	// item's state, the undo policy and (under UndoPerson) the decisions and
	// Approved parts, written and synced before the first reverse side
	// effect. It is always continued backwards with the persisted policy.
	JournalRollingBack        JournalState = "rolling_back"
	JournalRolledBack         JournalState = "rolled_back"
	JournalRollbackIncomplete JournalState = "rollback_incomplete"
)

// UndoWindow is how long "Undo this import" is offered after an import
// (founder Q139 A, 3 Dec 2026): one server constant. A finished import keeps
// its journal and private folder for this long; after it the undo and
// readback routes answer import_not_found. PackageImportResult.undo_until is
// the apply time plus UndoWindow.
const UndoWindow = 7 * 24 * time.Hour

// Terminal reports whether the import behind the journal has finished either
// way (done or rolled_back). Any other value, unknown ones included, is
// unfinished and is kept for start-up recovery.
func (s JournalState) Terminal() bool {
	return s == JournalDone || s == JournalRolledBack
}

// JournalName is the journal file inside a staging folder.
const JournalName = "journal.json"

// JournalFile is the journal.json shape inside a staging folder
// ($OMNIPUS_HOME/backups/.staging/<staging_id>/journal.json). It holds no
// secret and no file content.
//
// Slice B2 (B2A-15) extends it from one agent to an ordered list: AgentIDs
// (new_agent_ids) names every agent of the import in manifest order. A
// journal written before B2 carries only new_agent_id (AgentID) and is read
// as a list of one (IDs). A B2 journal of one agent writes both, so the name
// the manual recovery steps tell the owner to look for stays.
type JournalFile struct {
	State    JournalState `json:"state"`
	AgentIDs []string     `json:"new_agent_ids,omitempty"`
	// AgentSources (CA ruling 95) maps each new agent ID to the agent's
	// source ID in the bundle, so GET /packages/import/{staging_id} can read
	// a committed result back after the package itself is gone. Written by
	// the apply with new_agent_ids; absent on journals written before it.
	AgentSources map[string]string `json:"agent_source_ids,omitempty"`
	// AgentWorkspaces records the workspace each new agent joined for result readback.
	// Earlier journals only have the selected WorkspaceID.
	AgentWorkspaces map[string]string `json:"agent_workspace_ids,omitempty"`
	// AgentBaselines (CA ruling 125) holds every agent's undo baseline (U2g
	// for the agents), written after the commit and the imported main chats
	// for every import; part names and hashes only, never content. An agent
	// without an entry, or with no parts, is kept by person undo.
	AgentBaselines []AgentBaseline `json:"agent_baselines,omitempty"`
	AgentID        string          `json:"new_agent_id,omitempty"`
	StagingID      string          `json:"staging_id,omitempty"`
	WorkspaceID    string          `json:"workspace_id,omitempty"`

	// Landing 1 base (S8): a version 2 journal also lists every item of every
	// other kind; agents stay in new_agent_ids. Version is 2 for such a
	// journal (absent on B2 journals); Mode is the import mode.
	Version int           `json:"version,omitempty"`
	Mode    string        `json:"mode,omitempty"`
	Items   []JournalItem `json:"items,omitempty"`

	// UndoPolicy (I31) is UndoAutomatic or UndoPerson, persisted with
	// rolling_back; recovery continues with it, never infers it.
	UndoPolicy string `json:"undo_policy,omitempty"`
	// UndoMarks (I37, U2f) is the import-wide map part → end hashes the
	// person-undo guard writes and syncs before each destructive call
	// (UndoEndAbsent for a removal). The marks are the undo's intent; there
	// is no undoing item state.
	UndoMarks UndoMarks `json:"undo_marks,omitempty"`

	// CommittedAt is when the import was committed (UTC): the apply sets it
	// with the committed write and every later journal write keeps it. Undo
	// is offered until CommittedAt plus UndoWindow (PackageImportResult and
	// PackageImportSummary undo_until; GET /packages/imports). A journal
	// without it (written before landing 1) is not listed there.
	CommittedAt *time.Time `json:"committed_at,omitempty"`
	// CompletedResult is the gateway's completed display result. It contains
	// names and counts, not secret values or imported file contents.
	CompletedResult json.RawMessage `json:"completed_result,omitempty"`
}

// JournalVersionItems is the journal version that carries items (S8).
const JournalVersionItems = 2

// JournalItem is one planned or done item of an import (base S8). It holds
// no secret and no file content.
type JournalItem struct {
	Ref         string `json:"ref"`                   // bundle ref "<type>:<source_id>"
	Kind        string `json:"kind"`                  // element type
	Target      string `json:"target"`                // final slug / server name / new ID here
	Action      string `json:"action"`                // add | replace | merge
	Fingerprint string `json:"fingerprint,omitempty"` // r3 I3: only the pre-minted fingerprint of the content the import will write (never post-write)
	Before      string `json:"before,omitempty"`      // replace/merge: name of the before-image, ONE file in Run().Private (I23, I29)
	State       string `json:"state"`                 // ItemState*: planned | applying | refused | unchanged | written | published | kept | undone
	// r3 I3 (S8 ownership and write-ahead):
	Identity           string `json:"identity,omitempty"`            // O1 marker that proves the import owns the item (skill generation, minted ID); "" when the store has none
	WrittenFingerprint string `json:"written_fingerprint,omitempty"` // the content right after the write (B8, undo by the person)
	TargetRevision     string `json:"target_revision,omitempty"`     // replace/merge: the expected revision of the target (in the plan_digest)
	// Receipts (I29) is the base name of this item's ReceiptLog in
	// Run().Private: plan = merge candidates (never proof), done = the
	// additions this import really made (any size). It replaces the r3 Added
	// list.
	Receipts string `json:"receipts,omitempty"`
	// Pending lists sub-entries still to clean (B4: credential names), names
	// only.
	Pending []string `json:"pending,omitempty"`
	// Approved (I37) is the footprint parts the person-undo decide pass saw
	// for an item it decided to undo; persisted with rolling_back (W7).
	Approved UndoParts `json:"approved,omitempty"`
	// Baseline (I40) is the owner's footprint parts taken after AfterCommit
	// and before the apply answer (U2g); the decide pass compares with it.
	// It is never recomputed at undo time.
	Baseline UndoParts `json:"baseline,omitempty"`
	// Unverified (CA ruling 78) is the sorted paths, relative to the item's
	// folder, listed through RunContext.KeepUnverified during an undo, or by
	// a refused memory create that added nothing (B5-14, ruling 131):
	// possibly created by the import, never
	// proven, kept and never removed. Saved when listed, so every later
	// start still reports them (unverified_addition:<ref>/<path>).
	Unverified []string `json:"unverified,omitempty"`
	// KeptReason is why person undo kept the item (an UndoKept* value), set
	// together with state kept. It feeds kept_items[].reason.
	KeptReason string `json:"kept_reason,omitempty"`
	// Phase is the apply phase this item is written in (B6 R2: a kind that
	// writes in several phases has one item per phase with the same Ref).
	Phase int `json:"phase,omitempty"`
	// Owner is the bundle ref of the owning element, for owned kinds.
	Owner string `json:"owner,omitempty"`
	// OwnerTarget is the owner's planned Target (its new ID here), filled by
	// the loop before Write (B6 R4).
	OwnerTarget string `json:"owner_target,omitempty"`
	// Executable is the item's paths, relative to its target folder, written
	// as executable files (CA rulings 51 G2 and 52).
	Executable []string `json:"executable,omitempty"`
}

// Journal item actions and states (S8).
const (
	ItemActionAdd     = "add"
	ItemActionReplace = "replace"
	ItemActionMerge   = "merge"

	ItemStatePlanned = "planned" // nothing done
	// ItemStateApplying (I22): the side effect has started or is about to;
	// it may or may not have happened (E3). Owned only through a minted
	// Identity marker (P2); otherwise kept and listed as unverified_item.
	ItemStateApplying = "applying"
	// ItemStateRefused (I22): the step was refused with no effect (E2:
	// "exists", a changed target, Persistence none). Never owned (P3).
	ItemStateRefused = "refused"
	// ItemStateUnchanged (I22): a merge had nothing to add. Complete, never
	// owned.
	ItemStateUnchanged = "unchanged"
	ItemStateWritten   = "written"
	ItemStatePublished = "published"
	// ItemStateKept (I22): person undo decided to keep the item; persisted
	// before any removal and never touched by that undo.
	ItemStateKept   = "kept"
	ItemStateUndone = "undone"
)

// AgentBaseline is one agent's undo baseline in the journal (CA ruling 125):
// its IDs and name for the answer rows and the footprint parts (part name to
// hash) taken after the commit. Parts nil means no baseline: person undo
// keeps the agent (final_state_not_recorded).
type AgentBaseline struct {
	NewID    string    `json:"new_id"`
	SourceID string    `json:"source_id"`
	Name     string    `json:"name"`
	Parts    UndoParts `json:"parts,omitempty"`
}

// NewImportJournal is the B2 journal of an import of ids (manifest order) into
// workspace wsID.
func NewImportJournal(state JournalState, stagingID, wsID string, ids []string) JournalFile {
	j := JournalFile{State: state, AgentIDs: append([]string(nil), ids...), StagingID: stagingID, WorkspaceID: wsID}
	if len(ids) == 1 {
		j.AgentID = ids[0]
	}
	return j
}

// IDs is the ordered list of the import's new agent IDs; a pre-B2 journal is
// a list of one (B2A-15).
func (j JournalFile) IDs() []string {
	if len(j.AgentIDs) > 0 {
		return append([]string(nil), j.AgentIDs...)
	}
	if j.AgentID != "" {
		return []string{j.AgentID}
	}
	return nil
}

// Legacy reports a journal written before B2 (one new_agent_id, no list). It
// is recovered exactly as S1a recovers it (B2A-17).
func (j JournalFile) Legacy() bool { return len(j.AgentIDs) == 0 }

// WriteJournal writes dir/journal.json atomically and synced (temp file,
// fsync, rename, directory sync), so a journal state is durable before the
// next import step writes anything (E1).
func WriteJournal(dir string, j JournalFile) error {
	raw, err := json.Marshal(j)
	if err != nil {
		return fmt.Errorf("omnpkg: encode journal: %w", err)
	}
	if err := fileutil.WriteFileAtomicSyncDir(filepath.Join(dir, JournalName), raw, 0o600); err != nil {
		return fmt.Errorf("omnpkg: write journal: %w", err)
	}
	return nil
}

// ReadJournal reads dir/journal.json. A missing journal returns an error that
// satisfies errors.Is(err, fs.ErrNotExist).
func ReadJournal(dir string) (JournalFile, error) {
	var j JournalFile
	raw, err := os.ReadFile(filepath.Join(dir, JournalName))
	if err != nil {
		return j, fmt.Errorf("omnpkg: read journal: %w", err)
	}
	if err := json.Unmarshal(raw, &j); err != nil {
		return j, fmt.Errorf("omnpkg: decode journal: %w", err)
	}
	return j, nil
}
