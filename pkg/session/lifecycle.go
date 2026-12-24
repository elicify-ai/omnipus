// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// ADR-053 §Contract Surface (S2) — the durable session-lifecycle
// record. This is the single source of truth for "is anything still
// working?" for a goal-bearing or delegated session — distinct from
// SessionStatus (daypartition.go — active/archived/interrupted, chat-
// transcript metadata) and from plan.State (the 5-state plan lifecycle).
// Do not conflate any of the three.
//
// Persistence model: one JSONL file per durable session_id
// (<dir>/<session_id>.jsonl), append-only. Every state transition — plus a
// generation bump on follow_up/Play — appends a full-snapshot line; the
// CURRENT record is always the last valid line in the file. This gives the
// audit trail "for free" (every prior state is still on disk, immutable),
// is crash-safe (a torn last write leaves the prior line intact and
// readable), and mirrors the per-entity-file convention pkg/task and
// pkg/plan use, adapted to JSONL per the ADR §Contract Surface wording
// ("Persisted per-entity JSONL (like tasks/pins), 64-shard mutex pool").
//
// The immutable-terminal invariant (L-3/MAJ-1/N-7) is enforced at Persist:
// once the tail record for a session_id is terminal, a further Persist call
// naming the SAME generation is rejected — only a strictly-incrementing
// Generation (minted by a follow_up/Play, ADR-053 D-the-generation-mint) may
// be appended after a terminal tail.
package session

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// ErrLifecycleNotFound is returned when a durable session_id has no
// persisted lifecycle record.
var ErrLifecycleNotFound = errors.New("session: lifecycle record not found")

// ErrLifecycleTerminalImmutable is returned when a caller attempts to
// Persist a mutation onto a terminal record's own generation (L-3/MAJ-1/N-7
// — a terminal record is never mutated in place; a follow_up/Play must mint
// a new generation instead).
var ErrLifecycleTerminalImmutable = errors.New("session: lifecycle: terminal record is immutable")

// LifecycleState is the durable session lifecycle (ADR-053 S2 / the
// S4 interlock state machine's authority).
type LifecycleState string

// The six canonical lifecycle states. These are the ONLY valid values.
const (
	LifecycleQueued     LifecycleState = "queued"
	LifecycleRunning    LifecycleState = "running"
	LifecycleNeedsInput LifecycleState = "needs_input"
	// LifecycleStopped covers cancellation, timeout, and a plan-owner session
	// idling while its plan is durably awaiting_supervision. It is non-terminal
	// so the session can continue. The plan phase itself lives on the Plan
	// record, resolved by callers through OwnsPlanID.
	LifecycleStopped   LifecycleState = "stopped"
	LifecycleCompleted LifecycleState = "completed"
	LifecycleFailed    LifecycleState = "failed"
)

// validLifecycleStates is the set of allowed LifecycleState values.
var validLifecycleStates = map[LifecycleState]bool{
	LifecycleQueued:     true,
	LifecycleRunning:    true,
	LifecycleNeedsInput: true,
	LifecycleStopped:    true,
	LifecycleCompleted:  true,
	LifecycleFailed:     true,
}

// IsValidLifecycleState reports whether s is one of the six canonical
// lifecycle states.
func IsValidLifecycleState(s LifecycleState) bool { return validLifecycleStates[s] }

// terminalLifecycleStates is the set of states after which a record is
// frozen (immutable-terminal invariant, L-3).
var terminalLifecycleStates = map[LifecycleState]bool{
	LifecycleCompleted: true,
	LifecycleFailed:    true,
}

// IsTerminalLifecycleState reports whether s is one of the two terminal
// states (completed/failed).
func IsTerminalLifecycleState(s LifecycleState) bool { return terminalLifecycleStates[s] }

// OwnerScopeKind discriminates LifecycleRecord.OwnerScopeID's meaning (N-9 —
// a bare oneOf of untagged strings has no discriminator, so this mirrors the
// generated SessionLifecycleRecordOwnerScopeKind split). The domain string
// values are PINNED to the generated wire enum one-for-one
// (parent_session/plan/human) so a natural cast (OwnerScopeKind →
// generated.SessionLifecycleRecordOwnerScopeKind) produces schema-valid JSON
// without an explicit conversion (MAJOR-4 / DoD-11). TestOwnerScopeKind_
// MirrorsWireEnum pins this correspondence.
type OwnerScopeKind string

const (
	// OwnerScopeParentSession — OwnerScopeID names the parent session_id.
	OwnerScopeParentSession OwnerScopeKind = "parent_session"
	// OwnerScopePlan — OwnerScopeID names the owning plan_id.
	OwnerScopePlan OwnerScopeKind = "plan"
	// OwnerScopeHuman — no single owning id; a top-level chat-goal session
	// owned by the human/chat-principal. OwnerScopeID is empty.
	OwnerScopeHuman OwnerScopeKind = "human"
)

// IsValidOwnerScopeKind reports whether k is one of the three owner-scope
// discriminators.
func IsValidOwnerScopeKind(k OwnerScopeKind) bool {
	switch k {
	case OwnerScopeParentSession, OwnerScopePlan, OwnerScopeHuman:
		return true
	default:
		return false
	}
}

// NeedsInput is present iff LifecycleRecord.State == LifecycleNeedsInput.
// Reconstructable is a PARK-TIME HINT ONLY (m5) — the authoritative
// determination for warm-resume eligibility at boot is
// isNeedsInputReconstructable (a Phase-2/boot-sweep concern, R§8.6), never
// this stored value.
type NeedsInput struct {
	CorrelationID   string    `json:"correlation_id"`
	Reconstructable bool      `json:"reconstructable"`
	TTLDeadline     time.Time `json:"ttl_deadline"`
}

// Expired reports whether now is at or past n's TTL deadline (INV-5 bounded
// park — G-6). A zero TTLDeadline is treated as not-yet-expired (never
// silently expire an unset deadline).
func (n *NeedsInput) Expired(now time.Time) bool {
	if n == nil || n.TTLDeadline.IsZero() {
		return false
	}
	return !now.Before(n.TTLDeadline)
}

// ExecutionIdentity is the internal execution identity of ONE admission
// (sub-agent control plane ADR-20260928 D2, round-4 R4-MAJ-001): the
// (session_id, generation, boot_seq, run_id) tuple every turn/run is
// admitted under. session_id and generation come from the record this
// struct hangs off — they are never duplicated here — so the stamped pair
// is exactly (boot_seq, run_id).
//
// RunID is minted fresh for every new turn/run; two runs of the same
// generation carry different RunIDs. A promotion/retry of the SAME
// admission keeps its RunID; a new admission never reuses a previous one.
// BootSeq is the boot epoch of the boot that admitted the run, read from
// the one BootEpochStore the process minted at gateway boot (consumers use
// Current and never Mint).
//
// not-wire-format: internal disk field on LifecycleRecord with no
// gateway/SPA bytes. Exposing any of it over the wire later is
// contract-first work against SessionLifecycleRecord.yaml.
type ExecutionIdentity struct {
	RunID   string `json:"run_id"`
	BootSeq uint64 `json:"boot_seq"`
}

// FinalHandbackMark records that the child delivered a final message_parent
// handback during the execution identified by RunID/BootSeq (issue #1215).
// It is keyed to the execution identity, never the generation, because a
// stopped-session resume keeps its generation.
//
// not-wire-format: internal disk bookkeeping.
type FinalHandbackMark struct {
	RunID   string `json:"run_id"`
	BootSeq uint64 `json:"boot_seq"`
	Result  string `json:"result"`
}

// IsolationCopy is a delegated child's isolated copy of one project
// repository (#1979, spec FR-009, FR-014, FR-036, FR-037): the request, the
// base commit, and once admission has bound it, the copy itself and the
// recorded end-of-copy facts. Written in steps: Repo at launch; BaseCommit
// and SourceRepo at admission, before the copy is created, so a crash
// before the binding still leaves the original base on the record; Path,
// Branch and BoundAt when the binding is written; Changed and the removal
// flags only by a completed disposition. BaseCommit, SourceRepo, Path,
// Branch and BoundAt are written once and never change (persistLocked
// refuses a change).
type IsolationCopy struct { // not-wire-format: server-only isolation bookkeeping on the disk lifecycle record; status and peek map it onto their generated isolation_* fields
	// Repo is the isolation.repo value of the run request, relative to the
	// workspace root.
	Repo string `json:"repo"`
	// BaseCommit is the full commit id the copy is based on, resolved once
	// at admission (FR-036).
	BaseCommit string `json:"base_commit,omitempty"`
	// SourceRepo is the resolved real top level of the source repository.
	SourceRepo string `json:"source_repo,omitempty"`
	// Path is the absolute path of the copy folder.
	Path string `json:"path,omitempty"`
	// Branch is the copy's branch (worktree-<child-session-id>).
	Branch string `json:"branch,omitempty"`
	// BoundAt is when the binding was written; nil means not bound yet.
	BoundAt *time.Time `json:"bound_at,omitempty"`
	// Changed is the recorded result of the end-of-copy check: nil until a
	// check decided a value, then retained across every continuation until
	// a new completed disposition writes a new one (FR-014).
	Changed *bool `json:"changed,omitempty"`
	// FolderRemoved and BranchRemoved record a partial removal: exactly one
	// is true on a survivor record. A removal that took both clears the
	// binding instead (the record then carries IsolationCopyRemoved).
	FolderRemoved bool `json:"folder_removed,omitempty"`
	BranchRemoved bool `json:"branch_removed,omitempty"`
	// BranchFetched records that the end-of-run fetch took the copy's branch
	// into the source repository. Before that the branch exists only in the
	// copy, so no notice or status names it.
	BranchFetched bool `json:"branch_fetched,omitempty"`
	// FetchFailure is why the end-of-run fetch did not take the branch over;
	// the copy is then kept and only its folder is named.
	FetchFailure string `json:"fetch_failure,omitempty"`
	// WorkOutsideBranch records, with BranchFetched, that some of the
	// helper's work stayed in the copy and is not on the fetched branch
	// (uncommitted files, or commits on another branch, a tag or a stash).
	WorkOutsideBranch bool `json:"work_outside_branch,omitempty"`
	// WorkOutsideUnchecked records, with BranchFetched, that it could not be
	// checked whether all of the helper's work is on the fetched branch (the
	// third state beside WorkOutsideBranch true and false). Never set
	// together with WorkOutsideBranch.
	WorkOutsideUnchecked bool `json:"work_outside_unchecked,omitempty"`
	// EndMark is written by the run end step before it checks the copy, in
	// its own record line. Until the result line settles it, nothing is
	// claimed about the branch or about changes: a restart in between keeps
	// the copy and names only its folder.
	EndMark *IsolationEndMark `json:"end_mark,omitempty"`
	// CheckFailure is why the end-of-copy check could not decide; the copy
	// is kept and Changed holds no value.
	CheckFailure string `json:"check_failure,omitempty"`
	// InUse records that something was still running in the copy at the run
	// end, so it was not checked and nothing was handed over: no check
	// result and no branch go with it.
	InUse bool `json:"in_use,omitempty"`
	// Helper is the helper's name as the run end's texts used it, so status
	// repeats the same sentence.
	Helper string `json:"helper,omitempty"`
	// EndNotice is the exact notice the run end sent the parent for this
	// round, so a restart can send it again under the same id.
	EndNotice string `json:"end_notice,omitempty"`
	// NotRemoved is why the run end step left the copy in place without a
	// check result that keeps it: something still used it, or its removal
	// failed. The copy stays and is named.
	NotRemoved string `json:"not_removed,omitempty"`
	// AdmissionOutcome is the exact deferred admission text (D-A1..D-A4)
	// when admission stopped the session; status repeats it. A successful
	// admission clears it.
	AdmissionOutcome string `json:"admission_outcome,omitempty"`
}

// IsolationEndMark is the run end step's mark (#1979 FR-012, FR-025): RunID
// and At name the run whose end is being settled; SettledAt is set by the
// later line that records the result.
type IsolationEndMark struct { // not-wire-format: server-only run end mark on the disk lifecycle record
	RunID     string     `json:"run_id"`
	At        time.Time  `json:"at"`
	SettledAt *time.Time `json:"settled_at,omitempty"`
}

// JournalKindIsolationUpdate is the `kind` of the run end's later isolation
// update line (#1979 FR-012, FR-038): written after the round's final
// record, which never changes, it records the copy's settled facts, or the
// copy-removed marker, for that same generation.
const JournalKindIsolationUpdate = "isolation_update"

// isolationUpdateEnvelope is one isolation update line. Exactly one of
// Isolation and CopyRemoved is set.
type isolationUpdateEnvelope struct { // not-wire-format: server-only journal line of the disk lifecycle record
	Kind        string                `json:"kind"`
	SessionID   string                `json:"session_id"`
	Generation  int                   `json:"generation"`
	RunID       string                `json:"run_id"`
	Isolation   *IsolationCopy        `json:"isolation,omitempty"`
	CopyRemoved *IsolationCopyRemoved `json:"copy_removed,omitempty"`
}

func applyIsolationUpdate(rec *LifecycleRecord, env *isolationUpdateEnvelope) {
	if env.CopyRemoved != nil {
		removed := *env.CopyRemoved
		rec.Isolation = nil
		rec.IsolationCopyRemoved = &removed
		return
	}
	if env.Isolation != nil {
		settled := *env.Isolation
		rec.Isolation = &settled
	}
}

// ErrIsolationUpdateRefused refuses an isolation update that does not
// settle the current round's unsettled end mark.
var ErrIsolationUpdateRefused = errors.New("session: lifecycle: isolation update refused")

// AppendIsolationUpdate writes the run end's later isolation update for
// sessionID's round generation/runID: settled (the copy's facts, end mark
// settled) or, with removed set, the copy-removed marker that clears the
// binding. The round's final record stays as written. It is refused unless
// the current record is that generation, carries an unsettled end mark of
// runID, and the result passes the isolation rules.
func (s *LifecycleStore) AppendIsolationUpdate(sessionID string, generation int, runID string, settled *IsolationCopy, removed *IsolationCopyRemoved) error {
	if err := validateLifecycleSessionID(sessionID); err != nil {
		return err
	}
	if (settled == nil) == (removed == nil) {
		return fmt.Errorf("%w: exactly one of the settled copy and the removal marker is required", ErrIsolationUpdateRefused)
	}
	mu := s.Lock(sessionID)
	mu.Lock()
	defer mu.Unlock()
	cur, found, err := s.tail(sessionID)
	if err != nil {
		return err
	}
	if !found || cur.Generation != generation || !cur.Isolation.EndUnsettled() || cur.Isolation.EndMark.RunID != runID {
		return fmt.Errorf("%w: session %q generation %d has no unsettled end mark of run %q", ErrIsolationUpdateRefused, sessionID, generation, runID)
	}
	env := &isolationUpdateEnvelope{Kind: JournalKindIsolationUpdate, SessionID: sessionID, Generation: generation, RunID: runID,
		Isolation: settled, CopyRemoved: removed}
	next := *cur
	applyIsolationUpdate(&next, env)
	if settled != nil && next.Isolation.EndUnsettled() {
		return fmt.Errorf("%w: the settled copy must settle its end mark", ErrIsolationUpdateRefused)
	}
	if err := checkIsolationWrittenOnce(cur, &next); err != nil {
		return err
	}
	if err := validateIsolationFields(&next); err != nil {
		return err
	}
	return fileutil.AppendJSONL(s.path(sessionID), env)
}

// EndUnsettled reports whether the run end step marked the copy and no
// result line followed: the branch and the check result are then not
// claimed.
func (c *IsolationCopy) EndUnsettled() bool {
	return c != nil && c.EndMark != nil && c.EndMark.SettledAt == nil
}

// Bound reports whether admission has recorded the copy's binding.
func (c *IsolationCopy) Bound() bool { return c != nil && c.BoundAt != nil }

// Survivor reports whether only part of the copy is left (folder or branch):
// a survivor record is not an intact checkout, so it cannot be continued
// (S-1).
func (c *IsolationCopy) Survivor() bool { return c != nil && c.FolderRemoved != c.BranchRemoved }

// IsolationCopyRemoved marks a session whose copy was removed at a clean
// final end (#1979, FR-015, CA ruling C-1..C-3): such a session is final
// and refuses every revival. It keeps a cleared-binding session apart from
// a never-isolated one.
type IsolationCopyRemoved struct { // not-wire-format: server-only copy-removed marker on the disk lifecycle record; no wire field carries it
	// Outcome is the final end the copy was removed at: completed or failed.
	Outcome LifecycleState `json:"outcome"`
	// RemovedAt is when the removal completed.
	RemovedAt time.Time `json:"removed_at"`
	// EndNotice is the exact notice the run end sent the parent.
	EndNotice string `json:"end_notice,omitempty"`
}

// LifecycleRecord is the durable, per-generation session-lifecycle record
// (ADR-053 §Contract Surface — SessionLifecycleRecord). Field shapes mirror
// the generated pkg/api/generated.SessionLifecycleRecord one-for-one (minus
// the retired launch_profile field, removed by the ADR-053 Amendment — see
// that ADR) so a caller mapping this disk record onto the wire type
// (delegate.status, DoD-11) never has to reconcile diverging field names.
//
// not-wire-format: internal disk record; a caller (pkg/tools/delegate.go)
// maps it onto generated.SessionLifecycleRecord at the tool-result boundary.
type LifecycleRecord struct {
	SessionID string `json:"session_id"`
	// Generation starts at 1. Pre-ADR-091 it was purely persistLocked's
	// same-generation-write guard (L-3): a new generation is minted only by
	// a follow_up/Play. ADR-091 I-1 ADDS a second reason it
	// moves — a stopped session revived by a newer instruction (I-6
	// Canceller.Revive) — alongside the existing one (a terminal session
	// given a follow-up; delegate_followup.go::spawnCorrectiveFollowUp
	// already increments it today, carried over unchanged). It never moves
	// on an ordinary re-entry. persistLocked's terminal-immutability guard
	// below is exactly why both cases must bump Generation before writing
	// again.
	Generation  int            `json:"generation"`
	ResumedFrom string         `json:"resumed_from,omitempty"`
	State       LifecycleState `json:"state"`

	// Origin names what created this record and, for a delegate/task
	// origin, the originating tool-call id (ADR-091 I-1).
	// Present on every record written by ADR-091 code; nil on a record
	// written before ADR-091 — I-8's classifier reads that absence as one
	// of the signals distinguishing a legacy_delegate record from a fresh
	// one. See lifecycle_edge.go for the type and for why it (and
	// SteeredBy, Stop below) live in this package rather than pkg/steer.
	Origin *Origin `json:"origin,omitempty"`
	// SteeredBy is the durable edge naming who steers this session (I-1);
	// nil for a session nobody steers (an ordinary_root). See Origin's own
	// doc comment for how the two combine under I-8's classifier.
	SteeredBy *SteeredBy `json:"steered_by,omitempty"`
	// InitiatedBy is set when an agent's own run_task / execute_plan started
	// this run: who, at what chain depth, and the onward budget the delegation
	// edge left it. Nil for a run a person or the scheduler started.
	InitiatedBy *InitiatedBy `json:"initiated_by,omitempty"`
	// Stop is the durable Stop marker on THIS session's own record (D8);
	// nil means no Stop has been stamped for the record's current
	// generation. Written by the cascade (I-6 Canceller.CancelSubtree) on
	// the stopped node and every reachable non-terminal descendant.
	Stop *Stop `json:"stop,omitempty"`
	// StopNote is the durable, RETAINED record of who last stopped this
	// session, when, and why (D2/D6; see StopNote's own doc comment in
	// lifecycle_edge.go for how it differs from Stop above). nil means this
	// record has never landed LifecycleStopped for any generation.
	// persistLocked requires it non-nil whenever State == LifecycleStopped.
	StopNote *StopNote `json:"stop_note,omitempty"`
	// StopEffect is the lifecycle-internal stop targeting metadata (D2
	// round-4 R4-MAJ-001): which accepted control this stop is and which
	// execution it selected, written in the SAME mutation as the fence and
	// the note. An explicit RESUME clears it atomically with the note (D2
	// CRIT-001); a landing retains it so the landing half can append the
	// landed-stop history to the control ledger. Internal storage only —
	// not part of the generated SessionLifecycleRecord schema, like
	// FinalDelivery (see StopEffect's own doc comment in
	// lifecycle_control_ledger_writer.go).
	StopEffect *StopEffect `json:"stop_effect,omitempty"`

	// ExecutionID is the execution identity of the admission that most
	// recently entered this session (D2 round-4 R4-MAJ-001): stamped by the
	// admission path under the lifecycle lock BEFORE the turn is enqueued or
	// registered live, and again — unchanged — when a queued admission is
	// promoted. nil means this record has never been admitted through the
	// execution-identity seam (records written before it existed, and hand-
	// seeded fixtures). Revive clears it alongside the prior generation's
	// outbox: a minted G+1 starts with no current execution.
	//
	// not-wire-format: internal steered-admission bookkeeping, omitted from
	// the wire SessionLifecycleRecord (this is not session status). See
	// ExecutionIdentity's own doc comment for the tuple's shape.
	ExecutionID *ExecutionIdentity `json:"execution_id,omitempty"`

	// Unattended is the durable "no human audience" posture of a steered
	// session: set once at launch when the launching tool's context carried
	// AutoDenyAsk (a task/trigger/headless parent), and read whenever the
	// session's turn is rebuilt from this record — first dispatch, a wake, a
	// restart — so every ask-policy call in it is auto-denied instead of
	// pending an approval nobody can answer (#891).
	//
	// not-wire-format: internal steered-launch bookkeeping, omitted from the
	// wire SessionLifecycleRecord (it is not session status).
	Unattended bool `json:"unattended,omitempty"`

	// ProvenanceMode is root or lineage (connected programs FR-050), written
	// once at creation and never changed. A record loaded without it is
	// classified by the same table (ClassifyProvenanceMode).
	//
	// not-wire-format: internal program-eligibility bookkeeping.
	ProvenanceMode ProvenanceMode `json:"provenance_mode,omitempty"`
	// Provenance is the stored origin set of a lineage record (I-2), stamped
	// at creation from the launching turn or work record, like Unattended.
	// A root stores none. Missing or malformed lineage provenance is
	// unresolved (fail closed). Origins are bus.Origin strings; pkg/session
	// cannot import pkg/bus, so the agent converts with bus.NewProvenance.
	Provenance []string `json:"provenance,omitempty"`

	// ExternalRunStarted is the durable "this steered external-CLI session has
	// already started its native CLI conversation" fact (session-core N7,
	// FR-043). Set once, before the first CLI Run, by
	// agent.AgentLoop.markExternalRunStarted; never cleared. Every later entry
	// of the session — a revive, a wake, a human message after a gateway
	// restart — must Resume that conversation or refuse visibly, never start a
	// fresh one. The in-memory holder flag alone does not survive a restart.
	//
	// not-wire-format: internal external-run bookkeeping, omitted from the wire
	// SessionLifecycleRecord.
	ExternalRunStarted bool `json:"external_run_started,omitempty"`

	// NotDelivered summarizes this helper's reports that were refused at an
	// inbox cap and NOT saved (FR-013, #1211): a cumulative count and the last
	// refusal, never the refused content. Written by the upward deliverer on a
	// cap refusal; read by delegate inbox/status. Typed as the generated
	// contract schema so no parallel struct exists.
	//
	// not-wire-format: disk-only on the record; the wire carries it through
	// DelegateInboxResponse.not_delivered, not through SessionLifecycleRecord.
	NotDelivered *generated.DelegateNotDeliveredSummary `json:"not_delivered,omitempty"`

	// FinalHandback marks a final handback delivered in the execution it
	// names. It is read only when it matches the record's current ExecutionID
	// (FinalHandbackThisExecution), so a mark left by an earlier execution is
	// inert and needs no clearing.
	//
	// not-wire-format: internal completion bookkeeping, omitted from the wire
	// SessionLifecycleRecord.
	FinalHandback *FinalHandbackMark `json:"final_handback,omitempty"`

	// FinalDelivery is the protected terminal/outbox commit tuple (ADR-20260928
	// sub-agent control plane, D2 CRIT-001): the one outcome/publication
	// commit writes done/failed AND this unpublished final-delivery entry in
	// a single mutation, and the upward deliverer publishes only FROM it.
	// Non-nil only on a terminal (completed/failed) record of the generation
	// the final was produced for — persistLocked enforces both, plus the
	// deterministic `<session>:<generation>:final` replay id. Post-commit
	// delivery progress NEVER mutates this struct: it lives in typed
	// final_delivery_update journal envelopes written only by
	// LifecycleStore.UpdateFinalDelivery (lifecycle_outbox.go). Internal
	// storage only — no gateway/SPA bytes.
	FinalDelivery *FinalDeliveryCommit `json:"final_delivery,omitempty"`

	// Isolation is this session's isolated copy (#1979); nil for a session
	// that never asked for one, and cleared when a clean final end removed
	// the whole copy. See IsolationCopy.
	//
	// not-wire-format: internal disk field; status and peek report it
	// through their own generated isolation_* fields, never through the
	// wire SessionLifecycleRecord.
	Isolation *IsolationCopy `json:"isolation,omitempty"`
	// IsolationCopyRemoved is the copy-removed marker (#1979), written by
	// the run end step with the record it writes when it removed the whole
	// copy. Never set together with Isolation.
	//
	// not-wire-format: internal disk field, no wire key.
	IsolationCopyRemoved *IsolationCopyRemoved `json:"isolation_copy_removed,omitempty"`

	OwnerScopeKind OwnerScopeKind `json:"owner_scope_kind"`
	OwnerScopeID   string         `json:"owner_scope_id,omitempty"`
	// OwnsPlanID is set when THIS session is a plan's OWNER session — the
	// reciprocal of plan.Plan.OwnerSessionID (m-3/FR-147, a pkg/plan field
	// this wave does not add — see the final report's flagged pkg/plan
	// seam). Lets a boot sweep (another wave) exempt a paused owner session
	// whose OwnerScopeKind==human but which is legitimately idle awaiting a
	// correction on the named plan.
	OwnsPlanID string `json:"owns_plan_id,omitempty"`

	// Title is the launch-time lifecycle label. It is kept on the durable
	// record so status/listing paths do not have to reopen mutable session
	// metadata merely to name a child.
	Title       string `json:"title,omitempty"`
	GoalRef     string `json:"goal_ref,omitempty"`
	WorkspaceID string `json:"workspace_id"`
	AgentID     string `json:"agent_id"`
	Is3P        bool   `json:"is_3p"`

	// ParentAgentID is the id of the agent that DELEGATED this session into
	// existence — the CALLER of `delegate.run`, captured at mint time from
	// tools.ToolAgentID(ctx) (FR-013). It is the sole legal predicate for
	// "the subagents I started" (list_jobs); the separate SteeredBy edge
	// records session hierarchy, not agent identity. Not part of the generated wire shape: this is a
	// disk-only internal scoping predicate with no SPA consumer, and
	// contracts/components/schemas/SessionLifecycleRecord.yaml deliberately
	// does NOT declare it.
	//
	// Declared WITHOUT `omitempty`, deliberately (FR-015). An empty value
	// must serialise as a PRESENT-but-empty key so it is a visible,
	// greppable bug on disk; with `omitempty` it would serialise to an
	// absent key — byte-identical to a record written before this field
	// existed — and such rows would be silently undroppable-yet-invisible
	// with no counter anywhere. Do not add `omitempty` to this tag.
	//
	// MUST NOT be inferred from any other field, ever:
	//   - SteeredBy.SteeringSessionID is the caller's own live routing/session
	//     id at launch time. It is a STRICT direct-parent EDGE
	//     (LifecycleFilter.SteeringSessionID, FR-019/FR-020, answers
	//     "children of X" one level deep) — but it says nothing about WHICH
	//     AGENT delegated, and it is legitimately shared by every SIBLING a
	//     single parent starts. Inferring ParentAgentID from it would
	//     collapse every sibling onto one value regardless of which agent
	//     actually ran each `delegate.run` call;
	//   - OwnerScopeID is "" for a top-level delegation (OwnerScopeHuman);
	//   - AgentID is the CHILD's id (the delegate target), not the parent's.
	// The mint site fails closed on an empty value, so an empty
	// ParentAgentID on disk is never expected on a greenfield install.
	ParentAgentID string `json:"parent_agent_id"`

	// OriginChannel/OriginChatID are the channel + chat_id the delegating
	// `delegate.run` call originated FROM (the PARENT's own live
	// conversation — mirrors pkg/tools/delegate.go's pre-existing
	// DelegateTaskState.OriginChannel/OriginChatID fields, captured the same
	// way via ToolChannel(ctx)/ToolChatID(ctx) at spawn time). Not part of
	// the generated wire shape (this record is not-wire-format) — carried
	// here so a child's own message_parent call can resolve "which live
	// conversation does a bounded typed wake (ADR-053 S3) need to land in"
	// without a separate lookup. Empty when the parent had no
	// channel/chatID context at spawn time (e.g. a programmatic call).
	OriginChannel string `json:"origin_channel,omitempty"`
	OriginChatID  string `json:"origin_chat_id,omitempty"`

	LastCheckpointRef     string   `json:"last_checkpoint_ref,omitempty"`
	UndeliveredMessageIDs []string `json:"undelivered_message_ids,omitempty"`

	// PendingUserMessages preserves every wake's content in arrival order when
	// admission queues this session. A promoted turn consumes the whole list
	// before it starts so no queued wake is overwritten or replayed. The
	// upstream system wake is not guaranteed to have an inbox entry.
	//
	// not-wire-format: internal steered-session bookkeeping, omitted from the
	// wire SessionLifecycleRecord (this is not session status).
	PendingUserMessages []string `json:"pending_user_messages,omitempty"`

	// PendingSavedInputs lists queued wakes whose input is already a saved
	// chat record (PW-D16). Their body is NOT copied into PendingUserMessages:
	// the promoted turn places each saved record once at its consumption
	// fence, so it never also arrives as a fresh user message.
	//
	// not-wire-format: internal steered-session bookkeeping.
	PendingSavedInputs []string `json:"pending_saved_inputs,omitempty"`

	NeedsInput *NeedsInput `json:"needs_input,omitempty"`

	// FailedReason is set only when State==LifecycleFailed. Left open
	// (not a closed enum) per the generated type's own field doc — e.g.
	// "interrupted", "judge_rounds_exhausted".
	FailedReason string `json:"failed_reason,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	// LastActivityAt is the last persisted moment this session was actually
	// working (D8.7). It is not UpdatedAt: every persist, including a boot
	// stop, stamps UpdatedAt, so a restart landing never moves this field
	// up to the boot instant.
	//
	// The retired active-time budget fields (active_budget_anchor,
	// stopped_for_seconds) are no longer read or written: delegated work has
	// no time limit (issue #1306). A record written by an older release that
	// still carries them decodes fine — the keys are ignored and dropped on
	// the next persist.
	//
	// not-wire-format: internal disk field. No Session/StopNote wire key.
	LastActivityAt time.Time `json:"last_activity_at,omitempty"`
}

// Terminal reports whether r's State is one of the two terminal states
// (completed/failed).
func (r *LifecycleRecord) Terminal() bool {
	if r == nil {
		return false
	}
	return IsTerminalLifecycleState(r.State)
}

// validateLifecycleSessionID rejects IDs containing path separators, "..", or null
// bytes (mirrors pkg/task/store.go's validateID exactly).
func validateLifecycleSessionID(id string) error {
	if id == "" {
		return fmt.Errorf("session_id must not be empty")
	}
	if strings.ContainsAny(id, "/\\") || strings.Contains(id, "..") || strings.ContainsRune(id, 0) {
		return fmt.Errorf("invalid session_id %q", id)
	}
	return nil
}

// LifecycleStore manages the durable, per-entity JSONL session-lifecycle
// records under a single directory. All read-modify-write paths are
// serialized by the store's own 64-shard striped lock keyed by session_id,
// plus an advisory flock on the file itself (fileutil.AppendJSONL's
// O_APPEND semantics).
type LifecycleStore struct {
	dir  string
	lock *lifecycleStripedLock

	// parentIndex is the ADR-057 W6/FR-020 secondary parent index: an
	// in-memory map from SteeringSessionID to its direct children's
	// session_ids, maintained inside Persist (persistLocked) and consulted
	// by List when LifecycleFilter.SteeringSessionID is set — see
	// lifecycle_index.go. It is a property of THIS store instance (like
	// lock), not shared across LifecycleStore values. ADR-091 I-9 adds an
	// exported LifecycleIndex.Report(), which is why the type itself
	// (formerly the unexported lifecycleParentIndex) is now exported; the
	// unexported field name and every existing accessor are unchanged.
	parentIndex *LifecycleIndex
}

// NewLifecycleStore creates a LifecycleStore rooted at dir. By convention
// dir is "<OMNIPUS_HOME>/session_lifecycle" — the caller wiring this store
// into the gateway/agent-loop boot sequence (outside this wave's write-set)
// should use that path so every consumer of the durable record agrees on
// its location.
func NewLifecycleStore(dir string) *LifecycleStore {
	return &LifecycleStore{
		dir:         dir,
		lock:        &lifecycleStripedLock{},
		parentIndex: newLifecycleIndex(),
	}
}

// Dir returns the store's root directory.
func (s *LifecycleStore) Dir() string { return s.dir }

// IndexReport returns the parent index's most recent unreadable-record
// report (ADR-091 I-9) — the accessor boot_sweep.go
// reads "through the store it already holds" rather than reaching into the
// unexported parentIndex field itself. Equivalent to
// s.parentIndex.Report(); `pkg/steer` refers to the return type via
// `type IndexReport = session.IndexReport`.
func (s *LifecycleStore) IndexReport() IndexReport { return s.parentIndex.Report() }

func (s *LifecycleStore) path(sessionID string) string {
	return filepath.Join(s.dir, sessionID+".jsonl")
}

// Lock returns the per-session striped mutex for sessionID. Callers
// performing a manual read-modify-write (read tail, decide next state,
// Persist) MUST hold this for the whole RMW to avoid two writers racing a
// transition (e.g. two concurrent `respond`s against the same needs_input
// session).
func (s *LifecycleStore) Lock(sessionID string) *sync.Mutex {
	return s.lock.Get(sessionID)
}

// tail reads every line of sessionID's JSONL file and returns the last
// successfully-parsed record (the current state). Returns found=false only
// when the file does not exist. An existing journal with no readable record
// is a corruption error. A malformed trailing line (a torn write from a crash
// mid-append) is skipped with a fall-back to the last GOOD line rather than
// failing the read outright — crash-safety mirrors fileutil.WriteFileAtomic's
// own "never worse than the last durable write" guarantee.
func (s *LifecycleStore) tail(sessionID string) (rec *LifecycleRecord, found bool, err error) {
	f, err := os.Open(s.path(sessionID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("session: lifecycle: open %q: %w", sessionID, err)
	}
	defer f.Close()

	var last *LifecycleRecord
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		// Journal-line discriminator (ADR-20260928 D2, delivery-only journal):
		// a final_delivery_update envelope is NOT a lifecycle record. Decoding
		// one as a LifecycleRecord would yield a zero-value record (empty
		// session_id/state) and — at the tail — present delivery progress as a
		// bogus current state. Skip envelope lines here; UpdateFinalDelivery's
		// readers join them to their commits (lifecycle_outbox.go).
		var probe struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal([]byte(line), &probe); err != nil {
			// Skip a torn/corrupt line; keep the last good record. This is
			// deliberately non-fatal — see the doc comment above.
			continue
		}
		if probe.Kind == JournalKindFinalDeliveryUpdate || probe.Kind == JournalKindHelperEventRepair {
			continue
		}
		if probe.Kind == JournalKindIsolationUpdate {
			// #1979: the run end's later isolation update applies to the
			// record of its own generation that precedes it; it never
			// becomes a session state of its own.
			var env isolationUpdateEnvelope
			if err := json.Unmarshal([]byte(line), &env); err == nil && last != nil && env.Generation == last.Generation {
				applyIsolationUpdate(last, &env)
			}
			continue
		}
		var r LifecycleRecord
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			// Skip a torn/corrupt line; keep the last good record. This is
			// deliberately non-fatal — see the doc comment above.
			continue
		}
		rc := r
		last = &rc
	}
	if err := scanner.Err(); err != nil {
		return nil, false, fmt.Errorf("session: lifecycle: scan %q: %w", sessionID, err)
	}
	if last == nil {
		return nil, false, fmt.Errorf("session: lifecycle: existing journal %q contains no readable lifecycle record", sessionID)
	}
	return last, true, nil
}

// HasNeedsInputRecord reports whether the session's lifecycle JSONL history
// contains a persisted needs_input record for the exact park identity
// (generation, correlationID, deadline). The caller passes the sidecar
// record's OriginalDeadline, which park wrote from the same instant as the
// lifecycle record's NeedsInput.TTLDeadline — matching all three is what
// binds this history line to THAT park, not merely to a reused
// correlation at the same generation (the park path accepts a caller's
// correlation_id verbatim, so (generation, correlationID) alone is not an
// original-park identity).
//
// This is the durable evidence that a park itself landed. The pending-
// question sidecar record is appended inside park's Mutate callback, BEFORE
// Mutate's own persist (ADR-20260928 D1.5/D1.7), so a lifecycle persist
// failure can leave an OPEN sidecar record behind whose park never reached
// the lifecycle file — a phantom that must never be answered. The sidecar
// alone cannot distinguish that split from a real park that a later Stop
// superseded (Stop persists a non-needs_input state, which clears
// NeedsInput from the tail); only this history line can. Answer paths
// consult it before trusting an OPEN sidecar record. not-wire-format:
// server-internal.
func (s *LifecycleStore) HasNeedsInputRecord(sessionID string, generation int, correlationID string, deadline time.Time) (bool, error) {
	if err := validateLifecycleSessionID(sessionID); err != nil {
		return false, err
	}
	f, err := os.Open(s.path(sessionID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("session: lifecycle: open %q: %w", sessionID, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var r LifecycleRecord
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			// Skip a torn/corrupt line, matching tail()'s crash-safety.
			continue
		}
		if r.State == LifecycleNeedsInput && r.Generation == generation &&
			r.NeedsInput != nil && r.NeedsInput.CorrelationID == correlationID &&
			r.NeedsInput.TTLDeadline.Equal(deadline) {
			return true, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return false, fmt.Errorf("session: lifecycle: scan %q: %w", sessionID, err)
	}
	return false, nil
}

// Load returns the current (tail) LifecycleRecord for sessionID.
// Returns ErrNotFound when no record exists yet.
func (s *LifecycleStore) Load(sessionID string) (*LifecycleRecord, error) {
	if err := validateLifecycleSessionID(sessionID); err != nil {
		return nil, err
	}
	mu := s.Lock(sessionID)
	mu.Lock()
	defer mu.Unlock()
	return s.loadLocked(sessionID)
}

// LoadLocked reads the authoritative tail while the caller holds Lock(sessionID).
// It performs no mutation, so a current-state publisher can validate ownership
// and persist its projection in the same lock hold without appending a record.
func (s *LifecycleStore) LoadLocked(sessionID string) (*LifecycleRecord, error) {
	if err := validateLifecycleSessionID(sessionID); err != nil {
		return nil, err
	}
	return s.loadLocked(sessionID)
}

func (s *LifecycleStore) loadLocked(sessionID string) (*LifecycleRecord, error) {
	rec, found, err := s.tail(sessionID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrLifecycleNotFound
	}
	return rec, nil
}

// Persist appends rec as the new current state for rec.SessionID, enforcing
// the immutable-terminal invariant (L-3): if the existing tail record is
// terminal AND rec.Generation == tail.Generation, the write is rejected —
// only a strictly-greater Generation (a follow_up/Play mint) may be
// appended after a terminal tail. rec.CreatedAt is preserved from the first
// record of this generation (or set to now for a new generation);
// rec.UpdatedAt is always stamped to now.
//
// Callers performing a read-then-decide-then-write sequence MUST use Mutate
// (the atomic RMW primitive) rather than a manual Load+Persist pair — a
// naked Load+Persist races a concurrent transition on the same session_id
// (Correctness-MAJOR-3 / S4 INV-3: cancel-vs-complete). Persist is the right
// primitive only for a fire-and-forget append where the caller already knows
// the full next record (e.g. the initial `queued` seed at run time, or
// spawnCorrectiveFollowUp's new-generation mint).
func (s *LifecycleStore) Persist(rec *LifecycleRecord) error {
	if rec == nil {
		return fmt.Errorf("session: lifecycle: nil record")
	}
	if err := validateLifecycleSessionID(rec.SessionID); err != nil {
		return err
	}
	mu := s.Lock(rec.SessionID)
	mu.Lock()
	defer mu.Unlock()
	return s.persistLocked(rec)
}

// persistLocked validates rec and appends it as the new current state. It is
// the shared write half of Persist (which takes the lock) and Mutate (which
// holds the lock across its whole tail→fn→write RMW). The caller MUST hold
// Lock(rec.SessionID); persistLocked does not take the lock itself (taking
// it again would self-deadlock — sync.Mutex is not reentrant).
func (s *LifecycleStore) persistLocked(rec *LifecycleRecord) error {
	if err := validateLifecycleRecordForPersist(rec); err != nil {
		return err
	}

	prev, found, err := s.tail(rec.SessionID)
	if err != nil {
		return err
	}
	if found {
		if err := checkIsolationWrittenOnce(prev, rec); err != nil {
			return err
		}
	}

	now := time.Now().UTC()
	switch {
	case !found:
		if rec.CreatedAt.IsZero() {
			rec.CreatedAt = now
		}
	case prev.Terminal() && rec.Generation == prev.Generation:
		return fmt.Errorf(
			"%w: session %q generation %d is terminal (%s); a follow_up/Play must mint generation %d via resumed_from",
			ErrLifecycleTerminalImmutable, rec.SessionID, prev.Generation, prev.State, prev.Generation+1,
		)
	case rec.Generation == prev.Generation:
		if rec.CreatedAt.IsZero() {
			rec.CreatedAt = prev.CreatedAt
		}
	default:
		// A genuine new generation (follow_up/Play). CreatedAt starts fresh
		// for this generation unless the caller already set one.
		if rec.CreatedAt.IsZero() {
			rec.CreatedAt = now
		}
	}
	rec.UpdatedAt = now

	if err := fileutil.AppendJSONL(s.path(rec.SessionID), rec); err != nil {
		return err
	}
	// FR-020 — maintain the secondary parent index inside Persist, under the
	// per-session striped lock persistLocked's caller (Persist/Mutate)
	// already holds. add() itself is a no-op when SteeringSessionID is empty
	// (an unattributable record, FR-015's degraded-mode mint), and is
	// idempotent across a session's later generations, which all carry the
	// same SteeringSessionID.
	s.parentIndex.add(rec.SteeringSessionID(), rec.SessionID)
	return nil
}

// validateLifecycleRecordForPersist validates and normalizes before the tail read.
func validateLifecycleRecordForPersist(rec *LifecycleRecord) error {
	if rec == nil {
		return fmt.Errorf("session: lifecycle: nil record")
	}
	if !IsValidLifecycleState(rec.State) {
		return fmt.Errorf("session: lifecycle: invalid state %q", rec.State)
	}
	if rec.State == LifecycleNeedsInput && rec.NeedsInput == nil {
		return fmt.Errorf("session: lifecycle: state needs_input requires NeedsInput to be set")
	}
	if rec.State != LifecycleNeedsInput {
		rec.NeedsInput = nil
	}
	if rec.State == LifecycleFailed && strings.TrimSpace(rec.FailedReason) == "" {
		return fmt.Errorf("session: lifecycle: state failed requires failed_reason")
	}
	// OwnerScopeKind is a REQUIRED discriminator (m5/Comments-MINOR-3): every
	// record must declare parent_session/plan/human so ownership resolution
	// (verifyCallerOwnsSession, ownerKeyFor) never silently falls through on
	// an unset value. Strict like State (empty is not one of the three valid
	// kinds). Safe to require because every creation path sets it
	// (delegate.go run mints OwnerScopeHuman/OwnerScopeParentSession), and
	// transitions copy it forward from the loaded tail.
	if rec.OwnerScopeKind == "" {
		return fmt.Errorf("session: lifecycle: owner_scope_kind is required")
	}
	if !IsValidOwnerScopeKind(rec.OwnerScopeKind) {
		return fmt.Errorf("session: lifecycle: invalid owner_scope_kind %q", rec.OwnerScopeKind)
	}

	// ADR-091 I-1 — validate the four durable fields the type-design review
	// found enforced only at SteerLauncher.Launch (pkg/agent/steer_launcher.go),
	// never at this store's own write choke point. persistLocked is the
	// single funnel every durable write passes through (both Persist and
	// Mutate fold into it), so this is where a caller other than Launch —
	// today or in the future — is stopped from writing a damaged record.
	if rec.Generation < 1 {
		return fmt.Errorf("session: lifecycle: generation must be >= 1, got %d", rec.Generation)
	}
	if rec.Origin != nil {
		if !IsValidOriginKind(rec.Origin.Kind) {
			return fmt.Errorf("session: lifecycle: invalid origin kind %q", rec.Origin.Kind)
		}
		if rec.Origin.Kind == OriginKindTask && rec.Origin.TaskID == "" {
			return fmt.Errorf("session: lifecycle: origin kind %q requires origin.task_id", OriginKindTask)
		}
	}
	if rec.SteeredBy != nil {
		if rec.SteeredBy.SteeringSessionID == "" {
			return fmt.Errorf("session: lifecycle: steered_by requires a non-empty steering_session_id")
		}
		if rec.SteeredBy.RootSessionID == "" {
			return fmt.Errorf("session: lifecycle: steered_by requires a non-empty root_session_id")
		}
	}
	if rec.Stop != nil {
		if rec.Stop.Generation > rec.Generation {
			return fmt.Errorf("session: lifecycle: stop.generation %d must not exceed record generation %d", rec.Stop.Generation, rec.Generation)
		}
		if rec.Terminal() && rec.Stop.Generation == rec.Generation {
			return fmt.Errorf("session: lifecycle: terminal record (state %q) cannot carry a current-generation stop marker", rec.State)
		}
	}
	// D2/CRIT-001: a landed `stopped` record MUST carry the lasting note
	// (nothing else preserves who/why/when once Stop itself is cleared) and
	// MUST NOT still carry a current-generation Stop fence (landing a stop
	// is what clears it — a record claiming both "stopped" and "still
	// waiting to be stopped" at once is exactly the contradiction the
	// existing terminal/current-fence guard above already refuses for
	// completed/failed).
	if rec.State == LifecycleStopped {
		if rec.StopNote == nil {
			return fmt.Errorf("session: lifecycle: state stopped requires stop_note")
		}
		if rec.Stop != nil && rec.Stop.Generation == rec.Generation {
			return fmt.Errorf("session: lifecycle: state stopped cannot carry a current-generation stop marker")
		}
	}
	if rec.StopNote != nil && !IsValidStopCause(rec.StopNote.Cause) {
		return fmt.Errorf("session: lifecycle: invalid stop_note.cause %q", rec.StopNote.Cause)
	}
	// D2 round-4 R4-MAJ-001: a stamped execution identity must be well-formed,
	// and a final-delivery commit on a stamped record must name THE producing
	// run — CommitID is the admission's run_id, never a per-completion
	// correlation id. A record with no ExecutionID carries no binding
	// obligation (records written before the seam existed).
	if rec.ExecutionID != nil {
		if strings.TrimSpace(rec.ExecutionID.RunID) == "" {
			return fmt.Errorf("session: lifecycle: execution_id requires a non-empty run_id")
		}
		if rec.ExecutionID.BootSeq == 0 {
			return fmt.Errorf("session: lifecycle: execution_id requires a minted boot_seq")
		}
		if rec.ExecutionID.BootSeq > uint64(math.MaxInt64) {
			return fmt.Errorf("session: lifecycle: execution_id.boot_seq %d exceeds max int64", rec.ExecutionID.BootSeq)
		}
	}
	if rec.FinalDelivery != nil && rec.ExecutionID != nil && rec.FinalDelivery.CommitID != rec.ExecutionID.RunID {
		return fmt.Errorf("session: lifecycle: final_delivery.commit_id %q must equal the producing run_id %q", rec.FinalDelivery.CommitID, rec.ExecutionID.RunID)
	}
	// ADR-20260928 D2: the stop-effect metadata names the accepted control
	// whose fence/note this record carries. An anonymous effect could never
	// be matched back to its ledger intent, so the control id is required.
	if rec.StopEffect != nil && rec.StopEffect.ControlID == "" {
		return fmt.Errorf("session: lifecycle: stop_effect requires control_id")
	}
	// ADR-20260928 D2 CRIT-001: the protected final-delivery tuple exists only
	// on the terminal commit that produced it — never on a non-terminal or
	// stopped record, never on a foreign generation, and never under any id
	// but the deterministic `<session>:<generation>:final` replay id. A
	// stopped record carrying an outbox entry is exactly the "losing final
	// published anyway" contradiction T11 pins.
	if rec.FinalDelivery != nil {
		fd := rec.FinalDelivery
		if !rec.Terminal() {
			return fmt.Errorf("session: lifecycle: final_delivery requires a terminal (completed/failed) record, got state %q", rec.State)
		}
		if fd.Generation != rec.Generation {
			return fmt.Errorf("session: lifecycle: final_delivery.generation %d must equal record generation %d", fd.Generation, rec.Generation)
		}
		if fd.CommitID == "" {
			return fmt.Errorf("session: lifecycle: final_delivery requires commit_id (the producing run's identity)")
		}
		if fd.ParentSessionID == "" {
			return fmt.Errorf("session: lifecycle: final_delivery requires parent_session_id")
		}
		if fd.PayloadHash == "" || len(fd.Payload) == 0 {
			return fmt.Errorf("session: lifecycle: final_delivery requires payload_hash and the exact upward payload")
		}
		if want := fmt.Sprintf("%s:%d:final", rec.SessionID, rec.Generation); fd.MessageID != want {
			return fmt.Errorf("session: lifecycle: final_delivery.message_id %q must be the deterministic replay id %q", fd.MessageID, want)
		}
	}
	// Boot epoch on a stop note (ADR D8.3). Any populated boot_seq must fit
	// the int64 wire, whoever wrote it. Only by=restart must carry one;
	// by=system cause=restart with no boot_seq stays valid.
	if rec.StopNote != nil && rec.StopNote.BootSeq > uint64(math.MaxInt64) {
		return fmt.Errorf("session: lifecycle: stop_note.boot_seq %d exceeds max int64 (by=%q)", rec.StopNote.BootSeq, rec.StopNote.By)
	}
	if rec.StopNote != nil && rec.StopNote.By == StopActorRestart && rec.StopNote.BootSeq == 0 {
		return fmt.Errorf("session: lifecycle: stop_note.by %q requires boot_seq >= 1", rec.StopNote.By)
	}
	return validateIsolationFields(rec)
}

// validateIsolationFields checks the #1979 isolation bookkeeping: a bound
// copy names its base, source, folder and branch; only a bound copy carries
// a recorded check result or a partial removal; a removal of both parts
// clears the binding; and the copy-removed marker stands alone.
func validateIsolationFields(rec *LifecycleRecord) error {
	if m := rec.IsolationCopyRemoved; m != nil {
		if rec.Isolation != nil {
			return fmt.Errorf("session: lifecycle: isolation_copy_removed cannot be set together with isolation")
		}
		if !IsTerminalLifecycleState(m.Outcome) {
			return fmt.Errorf("session: lifecycle: isolation_copy_removed.outcome must be completed or failed, got %q", m.Outcome)
		}
		if m.RemovedAt.IsZero() {
			return fmt.Errorf("session: lifecycle: isolation_copy_removed requires removed_at")
		}
	}
	c := rec.Isolation
	if c == nil {
		return nil
	}
	if strings.TrimSpace(c.Repo) == "" {
		return fmt.Errorf("session: lifecycle: isolation requires repo")
	}
	if c.BaseCommit != "" && !isFullCommitID(c.BaseCommit) {
		return fmt.Errorf("session: lifecycle: isolation.base_commit %q is not a full commit id", c.BaseCommit)
	}
	if !c.Bound() {
		if c.Changed != nil || c.FolderRemoved || c.BranchRemoved || c.BranchFetched || c.FetchFailure != "" || c.WorkOutsideBranch ||
			c.WorkOutsideUnchecked || c.EndMark != nil || c.CheckFailure != "" || c.NotRemoved != "" || c.InUse || c.Helper != "" || c.EndNotice != "" {
			return fmt.Errorf("session: lifecycle: isolation without a binding cannot carry an end mark, a fetch, a check result or a removal")
		}
		return nil
	}
	if c.BranchFetched && c.FetchFailure != "" {
		return fmt.Errorf("session: lifecycle: isolation cannot record both a fetched branch and a fetch failure")
	}
	if (c.WorkOutsideBranch || c.WorkOutsideUnchecked) && !c.BranchFetched {
		return fmt.Errorf("session: lifecycle: isolation can record work outside the branch only with a fetched branch")
	}
	if c.WorkOutsideBranch && c.WorkOutsideUnchecked {
		return fmt.Errorf("session: lifecycle: isolation cannot record work outside the branch as both found and not checked")
	}
	if c.InUse && (c.Changed != nil || c.BranchFetched) {
		return fmt.Errorf("session: lifecycle: an isolation still in use at its end carries no check result and no fetched branch")
	}
	if c.CheckFailure != "" && c.Changed != nil {
		return fmt.Errorf("session: lifecycle: isolation cannot record both a check failure and a check result")
	}
	if m := c.EndMark; m != nil && (m.RunID == "" || m.At.IsZero()) {
		return fmt.Errorf("session: lifecycle: isolation.end_mark requires run_id and at")
	}
	if c.BaseCommit == "" || c.SourceRepo == "" || c.Branch == "" || !filepath.IsAbs(c.Path) {
		return fmt.Errorf("session: lifecycle: a bound isolation requires base_commit, source_repo, branch and an absolute path")
	}
	if c.FolderRemoved && c.BranchRemoved {
		return fmt.Errorf("session: lifecycle: isolation with folder and branch removed must be cleared, not kept")
	}
	if (c.FolderRemoved || c.BranchRemoved) && (c.Changed == nil || *c.Changed) {
		return fmt.Errorf("session: lifecycle: a partly removed isolation must record changed=false")
	}
	return nil
}

// isFullCommitID reports whether s is a full lowercase hex commit id
// (SHA-1 or SHA-256 object format).
func isFullCommitID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// checkIsolationWrittenOnce refuses a write that changes an isolation value
// written once (#1979 FR-036, FR-037): the base, the source and, once bound,
// the folder, branch and bound-at time. Clearing the whole binding is not a
// change of these values.
func checkIsolationWrittenOnce(prev, rec *LifecycleRecord) error {
	if prev == nil || prev.Isolation == nil || rec.Isolation == nil {
		return nil
	}
	p, c := prev.Isolation, rec.Isolation
	if p.BaseCommit != "" && c.BaseCommit != p.BaseCommit {
		return fmt.Errorf("session: lifecycle: isolation.base_commit is written once (%q, not %q)", p.BaseCommit, c.BaseCommit)
	}
	if p.SourceRepo != "" && c.SourceRepo != p.SourceRepo {
		return fmt.Errorf("session: lifecycle: isolation.source_repo is written once (%q, not %q)", p.SourceRepo, c.SourceRepo)
	}
	if p.Repo != c.Repo {
		return fmt.Errorf("session: lifecycle: isolation.repo is written once (%q, not %q)", p.Repo, c.Repo)
	}
	if p.Bound() {
		if !c.Bound() || !c.BoundAt.Equal(*p.BoundAt) || c.Path != p.Path || c.Branch != p.Branch {
			return fmt.Errorf("session: lifecycle: a recorded isolation binding (path, branch, bound_at) is written once")
		}
	}
	return nil
}

// Mutate is the atomic read-modify-write primitive for one session's
// lifecycle record (Correctness-MAJOR-3 / S4 INV-3): it holds the per-session
// striped lock across tail→fn→persist, so two concurrent transitions on the
// SAME session_id serialize and the immutable-terminal guard resolves the
// loser (the cancel-vs-complete race — previously a naked Load+Persist left
// the loser either overwriting the winner or being rejected by the guard
// non-atomically).
//
// fn receives a pointer to a COPY of the CURRENT tail record (or nil when no
// record exists for sessionID yet) which fn may mutate in place; whatever fn
// leaves there is what Mutate persists (after the same validation and
// immutable-terminal guard Persist applies). If fn returns a non-nil error,
// Mutate aborts the write (nothing is persisted) and returns that error. If
// fn sets the record pointer to nil, Mutate writes nothing and returns nil
// (a "no transition needed" signal).
//
// The immutable-terminal invariant (L-3) is enforced inside this primitive:
// if fn mutates a terminal tail's OWN generation, persistLocked rejects with
// ErrLifecycleTerminalImmutable and Mutate returns that error — exactly the
// outcome the concurrent loser of a cancel/complete race must see.
//
// Callers MUST NOT already hold Lock(sessionID): sync.Mutex is not
// reentrant, and Mutate takes the lock ONCE internally (this is why Mutate
// does not delegate to the public Load/Persist, which each take the lock
// themselves — calling them under a held lock self-deadlocks). Callers that
// need an atomic RMW over a lifecycle record should ALWAYS use Mutate rather
// than a manual Load+Persist pair.
func (s *LifecycleStore) Mutate(sessionID string, fn func(*LifecycleRecord) error) error {
	if err := validateLifecycleSessionID(sessionID); err != nil {
		return err
	}
	mu := s.Lock(sessionID)
	mu.Lock()
	defer mu.Unlock()

	cur, found, err := s.tail(sessionID)
	if err != nil {
		return err
	}
	var next *LifecycleRecord
	if found {
		c := *cur // copy so fn mutates the copy, not the tail record
		next = &c
	}
	if err := fn(next); err != nil {
		return err
	}
	if next == nil {
		return nil
	}
	return s.persistLocked(next)
}

// PublishChildUnderParentLock is ADR-091 I-1's launch
// primitive: "the launcher reads the parent's record (for depth,
// authorization and a current-generation Stop marker) and publishes the
// child's record under the parent's record lock, so a cascade cannot
// enumerate the parent's children between the check and the publication."
//
// fn receives a pointer to a COPY of parentID's current tail record
// (existed=true) or a fresh record with only SessionID set (existed=false
// — "no record yet", which fn must populate, e.g. to mint an ordinary_root
// record for a steering session delegating for the first time), and returns
// the child record to publish (or nil for no launch — e.g. nothing to
// delegate this call).
//
// THE PARENT CONTRACT (ADR-093 D1 — stated explicitly, gate type-design #2):
// fn's mutations of the parent copy take effect ONLY in the mint case
// (existed=false), where the populated parent record is persisted together
// with the child. An EXISTING parent is never rewritten by this call:
// mutations of the copy are silently dropped, the parent file does not
// change, and the caller is not told. A parent update goes through Mutate
// instead. All writes happen while parentID's lock is held; a non-nil error
// aborts them.
//
// (The parent callback parameter is a pointer because it must be populated
// in the mint case; callers that mutate an existing parent's copy get no
// error — see the contract above. Passing the parent by value would not
// change the contract, only the syntax.)
//
// Deadlock analysis (why the child is NEVER separately locked, not even
// when its shard differs from the parent's): an earlier version of this
// function acquired childMu (falling back to the already-held parentMu
// only on a same-shard collision). That is unsafe for a DIFFERENT reason
// than reentrancy: with many concurrent callers publishing under DIFFERENT
// parents, goroutine A can hold parent-shard-1 while waiting for
// child-shard-2, at the exact moment goroutine B holds parent-shard-2 and
// waits for child-shard-1 — a classic AB-BA circular wait across the
// 64-shard pool (proved by this file's own concurrency test, which hung
// past a 75s bound with that version and passes immediately without it).
// A consistent lock-acquisition ORDER is the usual fix, but is not
// available here: which id is "child" is decided by fn's return value,
// AFTER parentMu is already held, so the pair can never be pre-sorted.
//
// The actual fix needs no second lock at all: childRec.SessionID is
// always FRESHLY MINTED (session.NewSessionID's ULID) immediately before
// this call, by the same launch that is the sole writer of that id for
// its entire lifetime up to this point — no concurrent goroutine can be
// racing a write to a session_id that did not exist a moment ago and
// that only this call knows about. persistLocked's own work (tail-read
// for the terminal guard, the JSONL append, the parentIndex update — the
// index has its own independent RWMutex, see lifecycle_index.go) is
// therefore safe to run against the child's file with no additional
// mutex: there is nothing to serialize against.
func (s *LifecycleStore) PublishChildUnderParentLock(
	parentID string,
	fn func(parentRec *LifecycleRecord, existed bool) (childRec *LifecycleRecord, err error),
) error {
	if err := validateLifecycleSessionID(parentID); err != nil {
		return err
	}
	parentMu := s.Lock(parentID)
	parentMu.Lock()
	defer parentMu.Unlock()

	cur, found, err := s.tail(parentID)
	if err != nil {
		return err
	}
	var parentRec *LifecycleRecord
	if found {
		c := *cur
		parentRec = &c
	} else {
		// A missing parent record carries no stored provenance; fn decides
		// its mode when it initialises the record.
		parentRec = &LifecycleRecord{SessionID: parentID, Provenance: nil}
	}

	childRec, fnErr := fn(parentRec, found)
	if fnErr != nil {
		return fnErr
	}
	if childRec != nil {
		if err := validateLifecycleSessionID(childRec.SessionID); err != nil {
			return err
		}
	}

	parentPath := s.path(parentID)
	parentSize := int64(0)
	parentExistedOnDisk := false
	if info, statErr := os.Stat(parentPath); statErr == nil {
		parentSize = info.Size()
		parentExistedOnDisk = true
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("session: lifecycle: stat parent %q before child publication: %w", parentID, statErr)
	}
	// ADR-093 D1: the parent line is appended ONLY in the mint case
	// (existed == false — the steering session's first delegation). An
	// existing parent is not rewritten: the unchanged duplicate this store
	// used to append on every publication was the write issue #890 surfaced,
	// and a callback that needs to change an existing parent is out of
	// contract for this primitive (it must go through Mutate).
	if !found {
		if err := s.persistLocked(parentRec); err != nil {
			return err
		}
	}
	if childRec == nil {
		return nil
	}
	// No childMu acquisition — see the doc comment above for why this is
	// safe rather than a shortcut.
	if err := s.persistLocked(childRec); err != nil {
		// The session id is freshly minted and private to this publication, so
		// removing its file cannot erase another writer. Restore the parent's
		// byte length while its shard remains locked; this makes the two-record
		// publication atomic to every reader even though the records live in
		// separate append-only JSONL files.
		_ = os.Remove(s.path(childRec.SessionID))
		s.parentIndex.remove(childRec.SteeringSessionID(), childRec.SessionID)

		// ADR-093 D1: the truncate-branch runs only in the mint case, where
		// it removes a parent file this publication created — with no parent
		// append (an existing parent) there is nothing on the parent to undo,
		// and the parent's file stays byte-for-byte unchanged.
		var rollbackErr error
		if !found {
			if parentExistedOnDisk {
				rollbackErr = os.Truncate(parentPath, parentSize)
			} else {
				rollbackErr = os.Remove(parentPath)
				if errors.Is(rollbackErr, os.ErrNotExist) {
					rollbackErr = nil
				}
			}
			if rollbackErr != nil {
				return errors.Join(err, fmt.Errorf("session: lifecycle: rollback parent %q: %w", parentID, rollbackErr))
			}
			s.parentIndex.remove(parentRec.SteeringSessionID(), parentRec.SessionID)
		}
		return err
	}
	return nil
}

// LifecycleFilter narrows the result of List. All fields are optional
// (zero value = skip that filter).
type LifecycleFilter struct {
	WorkspaceID string
	AgentID     string
	// ParentAgentID, when non-empty, restricts results to records whose
	// ParentAgentID is exactly this agent — the "subagents I started"
	// predicate (FR-013). Empty means "filter off", matching every other
	// field on this struct; it NEVER means "match records with an empty
	// parent" (the ADR-053 boot sweep's own queries leave it unset and must
	// stay unfiltered). Note this is a DIFFERENT axis from AgentID, which
	// matches the CHILD (the delegate target) — filtering by AgentID
	// answers "sessions run BY x", filtering by ParentAgentID answers
	// "sessions x STARTED".
	ParentAgentID string
	// SteeringSessionID, when non-empty, restricts results to records whose
	// OWN SteeredBy.SteeringSessionID equals this value — the DIRECT children of the
	// session/chat this key names (D1's strict-direct-parent edge,
	// FR-019/FR-020). Backed by an in-memory secondary index maintained
	// inside Persist (lifecycle_index.go), so setting this field routes
	// List through an O(descendants) index lookup instead of a full-store
	// scan. This is a DIFFERENT axis from ParentAgentID: the steering edge
	// answers "children of X" (session hierarchy, one level deep);
	// ParentAgentID answers "sessions x STARTED" (agent identity). Empty
	// means "filter off", like every other field on this struct.
	SteeringSessionID string
	// States, when non-empty, restricts results to records whose State is
	// in this set.
	States map[LifecycleState]bool
	// NonTerminalOnly, when true, is shorthand for "State is not one of the
	// two terminal states" — the boot sweep's primary query (another
	// wave), exposed here since it is the store's natural output shape.
	NonTerminalOnly bool
}

func (f LifecycleFilter) matches(r *LifecycleRecord) bool {
	if f.WorkspaceID != "" && r.WorkspaceID != f.WorkspaceID {
		return false
	}
	if f.AgentID != "" && r.AgentID != f.AgentID {
		return false
	}
	// ParentAgentID is matched against the record's OWN ParentAgentID and
	// nothing else — never against SteeredBy.SteeringSessionID (a SESSION
	// parentage edge post-D1, matched separately below by its own filter
	// field), OwnerScopeID ("" at top level) or AgentID (the child's id).
	// Inferring from any of those answers "which session is my direct
	// parent" or "who am I", not "which agent started me".
	if f.ParentAgentID != "" && r.ParentAgentID != f.ParentAgentID {
		return false
	}
	// SteeredBy.SteeringSessionID answers a DIFFERENT question — "is r a DIRECT child
	// of session X" (D1/FR-019/FR-020) — matched against the record's OWN
	// edge, never inferred from ParentAgentID, OwnerScopeID or
	// AgentID. This is the sole clause FR-023's static gate (#106) expects
	// to find reading SteeringSessionID inside this function.
	if f.SteeringSessionID != "" && r.SteeringSessionID() != f.SteeringSessionID {
		return false
	}
	if len(f.States) > 0 && !f.States[r.State] {
		return false
	}
	if f.NonTerminalOnly && r.Terminal() {
		return false
	}
	return true
}

// scanSessionIDs lists every session_id with a persisted record (one .jsonl
// file per id) under the store's directory.
func (s *LifecycleStore) scanSessionIDs() ([]string, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("session: lifecycle: read dir: %w", err)
	}
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".jsonl") || strings.HasPrefix(name, ".tmp-") {
			continue
		}
		ids = append(ids, strings.TrimSuffix(name, ".jsonl"))
	}
	sort.Strings(ids)
	return ids, nil
}

// List returns the current (tail) record for every persisted session_id
// matching filter. This is the primitive a boot sweep (another wave) uses
// to enumerate every non-terminal session with no live runtime turn
// (FR-118) — pass LifecycleFilter{NonTerminalOnly: true}.
//
// FR-019/FR-020 — when filter.SteeringSessionID() is set, List is routed
// through listBySteeringSessionID, which resolves the candidate id set from
// the in-memory parent index (lifecycle_index.go) instead of scanning every
// persisted session_id: the "children of X" query's file-read count is
// O(descendants of X), never O(all sessions ever) — see BDD-19.
func (s *LifecycleStore) List(filter LifecycleFilter) ([]LifecycleRecord, error) {
	if filter.SteeringSessionID != "" {
		return s.listBySteeringSessionID(filter)
	}
	ids, err := s.scanSessionIDs()
	if err != nil {
		return nil, err
	}
	out := make([]LifecycleRecord, 0, len(ids))
	for _, id := range ids {
		rec, err := s.Load(id)
		if err != nil {
			if errors.Is(err, ErrLifecycleNotFound) {
				continue
			}
			return nil, err
		}
		if filter.matches(rec) {
			out = append(out, *rec)
		}
	}
	return out, nil
}

// listBySteeringSessionID implements the FR-020 index-backed path for
// List(LifecycleFilter{SteeringSessionID: X, ...}). It never calls
// scanSessionIDs: the candidate child ids come entirely from the in-memory
// parent index (warmed once per store instance from disk, then kept current
// incrementally by every Persist call — see lifecycle_index.go), so cost
// scales with len(candidates), not with the total number of persisted
// session_ids. Every other filter field is still applied via filter.matches
// exactly as the full-scan path does, so combining SteeringSessionID with
// e.g. NonTerminalOnly or States behaves identically either way.
func (s *LifecycleStore) listBySteeringSessionID(filter LifecycleFilter) ([]LifecycleRecord, error) {
	if err := s.parentIndex.ensureWarm(s); err != nil {
		return nil, err
	}
	childIDs := s.parentIndex.children(filter.SteeringSessionID)
	out := make([]LifecycleRecord, 0, len(childIDs))
	for _, id := range childIDs {
		rec, err := s.Load(id)
		if err != nil {
			if errors.Is(err, ErrLifecycleNotFound) {
				// Stale index entry — e.g. PruneTerminal removed this
				// child's file between children() snapshotting the set and
				// this Load. Self-heal rather than fail the whole query.
				s.parentIndex.remove(filter.SteeringSessionID, id)
				continue
			}
			return nil, err
		}
		if filter.matches(rec) {
			out = append(out, *rec)
		}
	}
	return out, nil
}

// Exists reports whether a lifecycle record file exists for sessionID.
func (s *LifecycleStore) Exists(sessionID string) bool {
	if err := validateLifecycleSessionID(sessionID); err != nil {
		return false
	}
	_, err := os.Stat(s.path(sessionID))
	return err == nil
}

// PruneTerminal deletes the persisted .jsonl file for every session_id whose
// TAIL record is terminal (completed/failed) and whose
// UpdatedAt is older than retentionDays*24h — explicit retention for what
// would otherwise be an unbounded, append-only-per-session-id store with no
// prune path at all (mirrors UnifiedStore.RetentionSweep's own contract and
// "retentionDays<=0 is a no-op" convention; see the caller in
// pkg/agent/boot_sweep.go for why this store specifically needed one).
//
// A NON-terminal record is NEVER pruned regardless of age, full stop: an old
// but still non-terminal record is exactly what the boot sweep exists to
// reconcile to failed(interrupted), and deleting it out from under that
// reconciliation would silently drop a stranded session instead of failing
// it closed — the one outcome this whole package exists to prevent.
//
// Returns the count of session files removed. Per-file errors (a load
// failure on a corrupt/torn record, a remove failure) are logged at Warn and
// the sweep continues with the next id; an error is returned only if the
// directory listing itself fails.
//
// FIXED (this change — BUG 2: check-then-act was not atomic): the previous
// implementation called s.Load(id) — which internally takes AND RELEASES
// the per-session striped lock — to decide eligibility, then separately
// re-acquired the SAME lock just to os.Remove the file. Between those two
// acquisitions no lock was held for that session_id at all: a follow_up/Play
// legitimately minting a new, non-terminal generation onto a terminal tail
// in that exact window (the package doc explicitly allows this) would have
// its brand-new generation silently destroyed when this function then
// deleted the whole .jsonl — violating this very function's own invariant
// ("a NON-terminal record is NEVER pruned"). See pruneTerminalOne's doc
// comment for how this is now closed.
func (s *LifecycleStore) PruneTerminal(retentionDays int, now time.Time) (int, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	cutoff := now.Add(-time.Duration(retentionDays) * 24 * time.Hour)
	ids, err := s.scanSessionIDs()
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, id := range ids {
		if s.pruneTerminalOne(id, cutoff) {
			removed++
		}
	}
	return removed, nil
}

// pruneTerminalRaceHook is a test-only synchronization seam (always nil in
// production, never set outside a _test.go file): when non-nil it is
// invoked by pruneTerminalOne right after it decides a session_id is
// eligible for removal (tail is terminal and past the cutoff) and
// immediately before the file is actually removed. Where that call lands
// relative to the per-session lock (inside vs. outside the single critical
// section below) is exactly the fact BUG 2's regression test exercises.
var pruneTerminalRaceHook func(sessionID string) //nolint:gochecknoglobals // test-only seam, see doc comment

// pruneTerminalOne evaluates, and if eligible removes, a single session_id's
// persisted file. BUG 2 fix: the tail read, the terminal/cutoff
// re-validation, and the os.Remove all happen under ONE acquisition of the
// per-session striped lock — the same lock Persist/Mutate take for every
// OTHER writer of this session_id (see LifecycleStore's own doc comment).
// That makes "decide to prune" and "actually prune" atomic with respect to
// any concurrent follow_up/Play reopen of the SAME session: either the
// reopen's Mutate call happens-before this function's lock acquisition (in
// which case the tail read here observes the fresh, non-terminal
// generation and correctly skips pruning), or it happens-after this
// function releases the lock having already removed the file (in which
// case the reopen's own Mutate observes "no tail" and is responsible for
// treating that as "nothing to resume" rather than silent data loss) — the
// old two-lock-acquisition shape allowed neither ordering to be guaranteed,
// which is precisely how a freshly-reopened generation could be deleted out
// from under it.
//
// Deliberately scoped to ONE session_id per call (not the whole sweep) so
// the striped lock is never held across unrelated I/O for other sessions —
// each iteration of PruneTerminal's loop acquires and releases its own id's
// lock independently.
func (s *LifecycleStore) pruneTerminalOne(id string, cutoff time.Time) bool {
	hasLiveDescendant, err := s.hasNonTerminalDescendant(id)
	if err != nil {
		slog.Warn("session: lifecycle: prune_terminal: descendant check failed, skipping", "session_id", id, "error", err)
		return false
	}
	if hasLiveDescendant {
		return false
	}

	mu := s.Lock(id)
	mu.Lock()
	defer mu.Unlock()

	rec, found, err := s.tail(id)
	if err != nil {
		slog.Warn("session: lifecycle: prune_terminal: load failed, skipping", "session_id", id, "error", err)
		return false
	}
	if !found {
		// No record for this id (already removed, or never had one) —
		// mirrors the ErrLifecycleNotFound "continue" the old Load-based
		// code silently handled the same way.
		return false
	}
	if !rec.Terminal() || rec.UpdatedAt.After(cutoff) {
		return false
	}
	pendingRepairs, repairErr := s.helperEventRepairsLocked(id)
	if repairErr != nil {
		slog.Warn("session: lifecycle: prune_terminal: repair source unreadable, preserving journal", "session_id", id, "error", repairErr)
		return false
	}
	if len(pendingRepairs) != 0 {
		return false // PW-D18: retain payloads until every destination has its row.
	}

	if pruneTerminalRaceHook != nil {
		pruneTerminalRaceHook(id)
	}

	if rmErr := os.Remove(s.path(id)); rmErr != nil {
		slog.Warn("session: lifecycle: prune_terminal: remove failed", "session_id", id, "error", rmErr)
		return false
	}
	// Keep the FR-020 parent index consistent with disk: id's own file is
	// gone, so it must stop being returned as a child of its SteeringSessionID
	// (listBySteeringSessionID also self-heals on a stale hit, but removing it
	// here means a query issued after this prune never has to pay that
	// ErrLifecycleNotFound round trip at all).
	s.parentIndex.remove(rec.SteeringSessionID(), id)
	return true
}

// hasNonTerminalDescendant walks the authoritative SteeredBy edges rather
// than checking only direct children. Pruning is conservative: an unreadable
// branch returns an error so its ancestors remain on disk until the hierarchy
// can be proved quiet.
func (s *LifecycleStore) hasNonTerminalDescendant(rootSessionID string) (bool, error) {
	visited := map[string]struct{}{rootSessionID: {}}
	queue := []string{rootSessionID}
	for len(queue) > 0 {
		parentID := queue[0]
		queue = queue[1:]
		children, err := s.List(LifecycleFilter{SteeringSessionID: parentID})
		if err != nil {
			return false, err
		}
		for i := range children {
			child := &children[i]
			if _, seen := visited[child.SessionID]; seen {
				continue
			}
			visited[child.SessionID] = struct{}{}
			if !child.Terminal() {
				return true, nil
			}
			queue = append(queue, child.SessionID)
		}
	}
	return false, nil
}

// FinalHandbackThisExecution returns the result of a final handback the child
// delivered during the record's CURRENT execution, if any.
func (rec *LifecycleRecord) FinalHandbackThisExecution() (string, bool) {
	if rec == nil || rec.ExecutionID == nil || rec.FinalHandback == nil {
		return "", false
	}
	m := rec.FinalHandback
	if m.RunID != rec.ExecutionID.RunID || m.BootSeq != rec.ExecutionID.BootSeq {
		return "", false
	}
	return m.Result, true
}
