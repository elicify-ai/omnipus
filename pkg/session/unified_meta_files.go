// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// ADR-057 U5 (Wave C) — W23 (FR-053...FR-060, FR-084), the session store's
// meta.json → four-file split, plus the FR-103 read seam.
//
// THE PROBLEM THIS CLOSES. Before this file, writeMetaLocked rewrote ONE
// whole-document meta.json on every mutation — including every streamed
// transcript line (AppendTranscript), every `/loop` tick, and every `/goal`
// judge round — because SessionMeta commingles identity/lifecycle (~11
// fields), SessionStats (9 fields), the 9 Goal* fields and the 9 Loop*
// fields in one struct. A loop tick rewrote goal state it never touched; a
// transcript append rewrote goal/loop state it never touched. FR-053 splits
// the ON-DISK representation into four independently-writable files —
// meta.json (identity/lifecycle/Type/ParentSessionID), stats.json,
// goal.json, loop.json — while FR-057 keeps the IN-MEMORY UnifiedMeta/
// SessionMeta shape (and therefore every wire payload) byte-identical: this
// is a persistence-layer change only, never a contracts/ change.
//
// Ownership Rule 6 (`[grill m-4]`): U2 creates pkg/session/unified_api.go in
// this SAME package in this SAME wave, so every unexported package-level
// identifier this file introduces is prefixed u5 to rule out a silent
// redeclaration collision that neither unit would see until integration.
//
// ADR-086 GOAL-FR-005 addendum (wave S2, 2026-09): a FIFTH group joined the
// four above — pending_ask.json (pkg/session/pending_ask.go). PendingAskJSON
// used to ride inside this file's goal.json group; it moved to its own file
// ahead of this wave — it is session-scoped interaction state, not goal
// state. See pending_ask.go's package doc comment for the full rationale.
//
// ADR-086 GOAL-FR-005 addendum (wave S6, 2026-09, "the deletion half"): the
// goal.json group itself — the Goal* fields, u5GoalFile, u5ReadGoalFile,
// u5WriteGoalLocked — is RETIRED. The goal is now its own stored entity
// (pkg/goal.Store); nothing about it belongs on a session anymore. This
// file now splits the ON-DISK representation into THREE independently-
// writable files — meta.json, stats.json, loop.json — plus S2's
// pending_ask.json (four total, none of them goal.json).
package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// --- FR-053: the four on-disk group shapes ---

// u5IdentityFile is meta.json's on-disk shape: identity + lifecycle + Type +
// ParentSessionID (FR-053). Deliberately excludes Stats and every Goal*/
// Loop* field — including them here (even as a zero-valued, non-omitempty
// "stats" key) would violate AC-21(a)'s "each file contains only its own
// group's fields", since encoding/json's omitempty never omits a non-empty
// STRUCT type regardless of its field values. Field tags are verbatim
// copies of SessionMeta's own tags so u5ComposeUnifiedMeta's round-trip
// reproduces byte-identical JSON when UnifiedMeta is marshalled again
// (FR-057/AC-21(e)).
type u5IdentityFile struct {
	ID        string        `json:"id"`
	AgentID   string        `json:"agent_id"`
	Title     string        `json:"title,omitempty"`
	Status    SessionStatus `json:"status"`
	CreatedAt time.Time     `json:"created_at"`
	UpdatedAt time.Time     `json:"updated_at"`
	Model     string        `json:"model,omitempty"`
	Provider  string        `json:"provider,omitempty"`
	// ReasoningEffort is the conversation effort override (/effort).
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	WorkspaceID     string `json:"workspace_id,omitempty"`
	TaskID          string `json:"task_id,omitempty"`
	Channel         string `json:"channel"`
	// InstanceID is the channel INSTANCE key ("whatsapp.eu"), not the bare
	// type. Channel alone is not an identity when an install holds many
	// instances of one platform — see UnifiedMeta.InstanceID.
	InstanceID            string             `json:"instance_id,omitempty"`
	PeerID                string             `json:"peer_id,omitempty"`
	Partitions            []string           `json:"partitions"`
	LastCompactionSummary string             `json:"last_compaction_summary,omitempty"`
	Owner                 string             `json:"owner,omitempty"`
	NewChatKey            string             `json:"new_chat_key,omitempty"`
	AutoApproveOff        bool               `json:"auto_approve_off,omitempty"`
	ModelPick             ModelPick          `json:"model_pick,omitzero"`
	AgentIDs              []string           `json:"agent_ids,omitempty"`
	CompactionSummaries   map[string]string  `json:"compaction_summaries,omitempty"`
	Type                  UnifiedSessionType `json:"type"`
	ParentSessionID       string             `json:"parent_session_id,omitempty"`
	Attention             *AttentionMark     `json:"attention,omitempty"`
}

// u5StatsFile is stats.json's on-disk shape (FR-053): SessionStats plus its
// OWN UpdatedAt, independent of meta.json's — FR-066 composes the two
// (u5LaterOf, below) into the single exposed UnifiedMeta.UpdatedAt field on
// every read. SessionStats is embedded WITHOUT a json tag so its fields
// flatten directly into stats.json's top level.
type u5StatsFile struct { // not-wire-format: private aggregate/validity codec; public stats use generated DTOs.
	SessionStats
	UpdatedAt          time.Time `json:"updated_at"`
	UsageBaselineKnown *bool     `json:"usage_baseline_known,omitempty"`
	present            bool
	baselineKnown      bool
}

// ADR-086 GOAL-FR-005 (wave S6, "the deletion half"): goal.json and its
// u5GoalFile on-disk shape are RETIRED in full — the Goal* fields left
// SessionMeta/UnifiedMeta/MetaPatch entirely (daypartition.go/unified.go),
// so there is no group left for a goal.json shape to carry. u5GoalFile,
// u5GoalFromMeta, u5ReadGoalFile and u5WriteGoalLocked are deleted together
// (delivery-plan wave S6 row, R-34): no reader is left behind. A stale
// goal.json on an existing session directory is simply never opened again
// by this store — no read, no write, no migration (D-F) — and is left for
// wave S3's retention sweep to eventually reclaim; this file mints nothing
// new under that name. PendingAskJSON left this group in wave S2, ahead of
// this deletion, and lives in its own pending_ask.json (pending_ask.go).

// u5LoopFile is loop.json's on-disk shape: the 9 Loop* fields, verbatim
// tags. Carries no UpdatedAt of its own (only stats.json does, FR-053) — a
// loop tick does not bump the session's composed recency (BDD-59).
type u5LoopFile struct {
	LoopMode           string `json:"loop_mode,omitempty"`
	LoopPrompt         string `json:"loop_prompt,omitempty"`
	LoopRunCount       int    `json:"loop_run_count,omitempty"`
	LoopMaxRuns        int    `json:"loop_max_runs,omitempty"`
	LoopIntervalMS     int64  `json:"loop_interval_ms,omitempty"`
	LoopNextDelayMS    int64  `json:"loop_next_delay_ms,omitempty"`
	LoopJobID          string `json:"loop_job_id,omitempty"`
	LoopStartedAt      string `json:"loop_started_at,omitempty"`
	LoopLastActivityAt string `json:"loop_last_activity_at,omitempty"`
}

// --- extraction: *UnifiedMeta -> group shape (used by the targeted writers
// and by writeMetaLocked's diff-based dispatch) ---

func u5IdentityFromMeta(meta *UnifiedMeta) u5IdentityFile {
	return u5IdentityFile{
		ID:                    meta.ID,
		AgentID:               meta.AgentID,
		Title:                 meta.Title,
		Status:                meta.Status,
		CreatedAt:             meta.CreatedAt,
		UpdatedAt:             meta.UpdatedAt,
		Model:                 meta.Model,
		Provider:              meta.Provider,
		ReasoningEffort:       meta.ReasoningEffort,
		WorkspaceID:           meta.WorkspaceID,
		TaskID:                meta.TaskID,
		Channel:               meta.Channel,
		InstanceID:            meta.InstanceID,
		PeerID:                meta.PeerID,
		Partitions:            meta.Partitions,
		LastCompactionSummary: meta.LastCompactionSummary,
		Owner:                 meta.Owner,
		NewChatKey:            meta.NewChatKey,
		AutoApproveOff:        meta.AutoApproveOff,
		ModelPick:             meta.ModelPick,
		AgentIDs:              meta.AgentIDs,
		CompactionSummaries:   meta.CompactionSummaries,
		Type:                  meta.Type,
		ParentSessionID:       meta.ParentSessionID,
		Attention:             meta.Attention.persisted(),
	}
}

func u5StatsFromMeta(meta *UnifiedMeta) u5StatsFile {
	known := meta.usageBaselineKnown
	return u5StatsFile{SessionStats: meta.Stats, UpdatedAt: meta.UpdatedAt, UsageBaselineKnown: &known}
}

func u5LoopFromMeta(meta *UnifiedMeta) u5LoopFile {
	return u5LoopFile{
		LoopMode:           meta.LoopMode,
		LoopPrompt:         meta.LoopPrompt,
		LoopRunCount:       meta.LoopRunCount,
		LoopMaxRuns:        meta.LoopMaxRuns,
		LoopIntervalMS:     meta.LoopIntervalMS,
		LoopNextDelayMS:    meta.LoopNextDelayMS,
		LoopJobID:          meta.LoopJobID,
		LoopStartedAt:      meta.LoopStartedAt,
		LoopLastActivityAt: meta.LoopLastActivityAt,
	}
}

// u5LaterOf returns whichever of a/b is later (FR-066: UnifiedMeta.UpdatedAt
// composes as the later of meta.json's and stats.json's own UpdatedAt).
func u5LaterOf(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// u5ComposeUnifiedMeta builds one *UnifiedMeta from the four group values
// (FR-055; ADR-086 GOAL-FR-005 added the pendingAsk group in wave S2, and
// wave S6 removed the goal group entirely — there is no fifth "goal" value
// left to compose). Called only by readUnifiedMeta (unified.go) once all
// four groups have been read/defaulted according to that function's
// absent-vs-corrupt rules.
func u5ComposeUnifiedMeta(identity u5IdentityFile, stats u5StatsFile, loop u5LoopFile, pendingAsk u5PendingAskFile) *UnifiedMeta {
	return &UnifiedMeta{
		SessionMeta: SessionMeta{
			ID:                    identity.ID,
			AgentID:               identity.AgentID,
			Title:                 identity.Title,
			Status:                identity.Status,
			CreatedAt:             identity.CreatedAt,
			UpdatedAt:             u5LaterOf(identity.UpdatedAt, stats.UpdatedAt),
			Model:                 identity.Model,
			Provider:              identity.Provider,
			ReasoningEffort:       identity.ReasoningEffort,
			Stats:                 stats.SessionStats,
			WorkspaceID:           identity.WorkspaceID,
			TaskID:                identity.TaskID,
			Channel:               identity.Channel,
			InstanceID:            identity.InstanceID,
			PeerID:                identity.PeerID,
			Partitions:            identity.Partitions,
			LastCompactionSummary: identity.LastCompactionSummary,
			Owner:                 identity.Owner,
			NewChatKey:            identity.NewChatKey,
			AutoApproveOff:        identity.AutoApproveOff,
			ModelPick:             identity.ModelPick,
			AgentIDs:              identity.AgentIDs,
			CompactionSummaries:   identity.CompactionSummaries,
			ParentSessionID:       identity.ParentSessionID,
			Attention:             identity.Attention.value(),
			PendingAskJSON:        pendingAsk.PendingAskJSON,
			LoopMode:              loop.LoopMode,
			LoopPrompt:            loop.LoopPrompt,
			LoopRunCount:          loop.LoopRunCount,
			LoopMaxRuns:           loop.LoopMaxRuns,
			LoopIntervalMS:        loop.LoopIntervalMS,
			LoopNextDelayMS:       loop.LoopNextDelayMS,
			LoopJobID:             loop.LoopJobID,
			LoopStartedAt:         loop.LoopStartedAt,
			LoopLastActivityAt:    loop.LoopLastActivityAt,
		},
		Type:               identity.Type,
		usageBaselineKnown: stats.baselineKnown,
	}
}

// --- FR-103 read seam + the four group readers (FR-055/FR-056) ---

// u5ReadIdentityFile reads meta.json — the ONE mandatory group (FR-055): its
// absence or a parse failure is always an error.
func u5ReadIdentityFile(sessionDir string) (u5IdentityFile, error) {
	var f u5IdentityFile
	data, err := readFileFn(filepath.Join(sessionDir, "meta.json"))
	if err != nil {
		return f, fmt.Errorf("unified_store: read meta.json in %q: %w", sessionDir, err)
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return f, fmt.Errorf("unified_store: parse meta.json in %q: %w", sessionDir, err)
	}
	return f, nil
}

// u5ReadStatsFile reads stats.json. Absent -> zero value, nil error
// (FR-055). Present-but-corrupt -> error (FR-056), never silently zeroed.
func u5ReadStatsFile(sessionDir string) (u5StatsFile, error) {
	var f u5StatsFile
	data, err := readFileFn(filepath.Join(sessionDir, "stats.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return f, nil
		}
		return f, fmt.Errorf("read %q: %w", filepath.Join(sessionDir, "stats.json"), err)
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return f, fmt.Errorf("parse %q: %w", filepath.Join(sessionDir, "stats.json"), err)
	}
	// Numeric zero cannot distinguish absent/null from a recorded total.
	// An explicit false validity marker survives later partial accounting.
	var presence struct { // not-wire-format: private codec presence check only.
		Total    *int            `json:"tokens_total"`
		Baseline json.RawMessage `json:"usage_baseline_known"`
	}
	if err := json.Unmarshal(data, &presence); err != nil {
		return f, fmt.Errorf("parse usage authority: %w", err)
	}
	f.present = true
	f.baselineKnown = presence.Total != nil && *presence.Total >= 0 &&
		(len(presence.Baseline) == 0 || f.UsageBaselineKnown != nil && *f.UsageBaselineKnown)
	return f, nil
}

// u5ReadLoopFile reads loop.json. Same absent/corrupt contract as
// u5ReadStatsFile.
func u5ReadLoopFile(sessionDir string) (u5LoopFile, error) {
	var f u5LoopFile
	data, err := readFileFn(filepath.Join(sessionDir, "loop.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return f, nil
		}
		return f, fmt.Errorf("read %q: %w", filepath.Join(sessionDir, "loop.json"), err)
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return f, fmt.Errorf("parse %q: %w", filepath.Join(sessionDir, "loop.json"), err)
	}
	return f, nil
}

// --- FR-054/FR-084: the four targeted field-group writers ---
//
// Every writer below shares the same shape, mirroring the retired
// writeMetaLocked's own discipline: (1) marshal ONLY this group's fields;
// (2) write ONLY this group's file, disk write BEFORE any cache mutation
// (FR-049 — never hold cacheMu across an os.*/fileutil.* call; also
// preserves the MB-1 guarantee: a failed disk write must never touch the
// cache, so a failed SetMeta/AppendTranscript can never leave metaCache
// reporting an unpersisted value); (3) update ONLY this group's fields on
// the LIVE cached entry in place — never `us.metaCache[sessionID] =
// meta.Clone()` wholesale (FR-084; that whole-document replace is exactly
// what let a `/goal set` or `Status` transition discard another writer's
// unflushed, cache-only deltas — Alternative F, one layer up from the file
// this split already proved it away on). Callers hold sessionID's shard
// throughout (the "Locked" suffix, same convention as the retired
// writeMetaLocked and readMetaLocked).

// sessionFileLockPath returns the sidecar file whose OS lock serializes
// cross-process writers of the session file at path (meta.json, stats.json,
// loop.json, pending_ask.json) — never the session file itself.
//
// fileutil.WithFlock opens the path it locks with O_CREATE. Locking the target
// therefore created an EMPTY target on its first write and left it in place
// through WriteFileAtomic's temp-file write and fsync, until the rename
// replaced it. Any reader without this store's session shard — a second store
// over the same directory, another process — could read zero bytes and report
// the session corrupt (FR-056), and a crash inside that window would have left
// the empty file behind for good, defeating the atomic write entirely. Locking
// the target also locked an inode the rename then unlinks, so a writer that
// opened the path before the rename and one that opened it after held locks on
// two different files. A sidecar is never renamed over, so it has neither
// problem; this is the pattern pkg/entity (Store.lockPath) already uses, and
// the naming itself is the shared fileutil.SidecarLockPath every file store
// uses, so all lockers of one file agree on its lock.
//
// The sidecar is never removed while the session exists; it disappears with
// the session directory. Every lister of a session directory filters by name
// (*.jsonl partitions, the four named meta files), so it is never mistaken for
// session content.
func sessionFileLockPath(path string) string {
	return fileutil.SidecarLockPath(path)
}

// u5WriteIdentityLocked writes meta.json and updates ONLY the identity
// field group (including Type and the ADR-057 FR-008 ParentSessionID) on
// the cached entry. Also wires FR-097's parent-index ADD side
// (u4IndexAddChild, unified.go) — safe to call unconditionally on every
// identity write since it no-ops for an empty/unchanged ParentSessionID and
// is idempotent for a re-registration of the same pair.
func (us *UnifiedStore) u5WriteIdentityLocked(sessionID string, meta *UnifiedMeta) error {
	file := u5IdentityFromMeta(meta)
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("unified_store: marshal meta.json: %w", err)
	}
	metaPath := filepath.Join(us.baseDir, sessionID, "meta.json")
	if err := fileutil.WithFlock(sessionFileLockPath(metaPath), func() error {
		return writeFileAtomicFn(metaPath, data, 0o600)
	}); err != nil {
		return err
	}

	us.cacheMu.Lock()
	if cached, ok := us.metaCache[sessionID]; ok {
		cached.ID = meta.ID
		cached.AgentID = meta.AgentID
		cached.Title = meta.Title
		cached.Status = meta.Status
		cached.CreatedAt = meta.CreatedAt
		cached.Model = meta.Model
		cached.Provider = meta.Provider
		cached.ReasoningEffort = meta.ReasoningEffort
		cached.WorkspaceID = meta.WorkspaceID
		cached.TaskID = meta.TaskID
		cached.Channel = meta.Channel
		cached.InstanceID = meta.InstanceID
		cached.PeerID = meta.PeerID
		cached.Partitions = slices.Clone(meta.Partitions)
		cached.LastCompactionSummary = meta.LastCompactionSummary
		cached.Owner = meta.Owner
		cached.NewChatKey = meta.NewChatKey
		cached.AutoApproveOff = meta.AutoApproveOff
		cached.ModelPick = meta.ModelPick
		cached.AgentIDs = slices.Clone(meta.AgentIDs)
		cached.CompactionSummaries = maps.Clone(meta.CompactionSummaries)
		cached.ParentSessionID = meta.ParentSessionID
		cached.Attention = meta.Attention
		cached.Type = meta.Type
		if meta.UpdatedAt.After(cached.UpdatedAt) {
			cached.UpdatedAt = meta.UpdatedAt
		}
	} else {
		us.metaCache[sessionID] = meta.Clone()
	}
	us.cacheMu.Unlock()

	// FR-097 ADD side — outside the cacheMu critical section above (it takes
	// cacheMu itself; lock order is one-directional, never nested/reentrant).
	us.u4IndexAddChild(meta.ParentSessionID, sessionID)
	return nil
}

// u5WriteStatsLocked writes stats.json and updates ONLY the Stats field
// group on the cached entry. Never touches meta.json/goal.json/loop.json —
// this is what makes AppendTranscript's per-line write cheap again (R-8/
// FR-084): a delegation fan-out's streamed tokens no longer rewrite goal or
// loop state on every line.
func (us *UnifiedStore) u5WriteStatsLocked(sessionID string, meta *UnifiedMeta) error {
	file := u5StatsFromMeta(meta)
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("unified_store: marshal stats.json: %w", err)
	}
	statsPath := filepath.Join(us.baseDir, sessionID, "stats.json")
	if err := fileutil.WithFlock(sessionFileLockPath(statsPath), func() error {
		return writeFileAtomicFn(statsPath, data, 0o600)
	}); err != nil {
		return err
	}

	us.cacheMu.Lock()
	if cached, ok := us.metaCache[sessionID]; ok {
		cached.Stats = meta.Stats
		cached.usageBaselineKnown = meta.usageBaselineKnown
		cached.Stats.ByModel = maps.Clone(meta.Stats.ByModel)
		cached.Stats.ByProvider = maps.Clone(meta.Stats.ByProvider)
		if meta.UpdatedAt.After(cached.UpdatedAt) {
			cached.UpdatedAt = meta.UpdatedAt
		}
	} else {
		us.metaCache[sessionID] = meta.Clone()
	}
	us.cacheMu.Unlock()
	return nil
}

// u5WriteLoopLocked writes loop.json and updates ONLY the 9 Loop* fields on
// the cached entry. Never touches meta.json/stats.json/goal-related/
// pending_ask.json, and never bumps the composed UpdatedAt (loop.json
// carries no UpdatedAt of its own, FR-053) — a `/loop` tick is not "session
// activity" for recency-sort purposes (BDD-59).
func (us *UnifiedStore) u5WriteLoopLocked(sessionID string, meta *UnifiedMeta) error {
	file := u5LoopFromMeta(meta)
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("unified_store: marshal loop.json: %w", err)
	}
	loopPath := filepath.Join(us.baseDir, sessionID, "loop.json")
	if err := fileutil.WithFlock(sessionFileLockPath(loopPath), func() error {
		return writeFileAtomicFn(loopPath, data, 0o600)
	}); err != nil {
		return err
	}

	us.cacheMu.Lock()
	if cached, ok := us.metaCache[sessionID]; ok {
		cached.LoopMode = meta.LoopMode
		cached.LoopPrompt = meta.LoopPrompt
		cached.LoopRunCount = meta.LoopRunCount
		cached.LoopMaxRuns = meta.LoopMaxRuns
		cached.LoopIntervalMS = meta.LoopIntervalMS
		cached.LoopNextDelayMS = meta.LoopNextDelayMS
		cached.LoopJobID = meta.LoopJobID
		cached.LoopStartedAt = meta.LoopStartedAt
		cached.LoopLastActivityAt = meta.LoopLastActivityAt
	} else {
		us.metaCache[sessionID] = meta.Clone()
	}
	us.cacheMu.Unlock()
	return nil
}

// u5SameJSON reports whether a and b marshal to byte-identical JSON. Used
// only by writeMetaLocked's (unified.go) diff-based dispatch to decide which
// of the four field groups a caller outside this file's direct control
// (pkg/session/unified_api.go) actually changed. A marshal failure on
// either side is treated as "changed" so the real write proceeds and
// surfaces the genuine error, rather than this helper silently swallowing
// one.
func u5SameJSON(a, b any) bool {
	ab, aErr := json.Marshal(a)
	bb, bErr := json.Marshal(b)
	if aErr != nil || bErr != nil {
		return false
	}
	return bytes.Equal(ab, bb)
}
