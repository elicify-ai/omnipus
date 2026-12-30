// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/oklog/ulid/v2"
)

// errWorkspaceNotFound is returned by readWorkspaceFile when the workspace file
// does not exist on disk. Callers use errors.Is(err, errWorkspaceNotFound).
var errWorkspaceNotFound = errors.New("workspace not found")

// workspaceIDPattern is an allowlist for the externally supplied identifier
// used to address workspace metadata files. Generated IDs are ULIDs; built-in
// roster IDs are simple lowercase names.
var workspaceIDPattern = regexp.MustCompile(`^[A-Za-z0-9]+(?:[-_.][A-Za-z0-9]+)*$`)

func validWorkspaceID(id string) bool {
	return len(id) <= 128 && workspaceIDPattern.MatchString(id)
}

// removeAllFn indirects os.RemoveAll so tests can inject a deterministic
// failure. A chmod-based test (make the parent dir r-x so its contents cannot
// be unlinked) only produces EACCES for an unprivileged uid — CI runs as root,
// which bypasses DAC permission checks entirely, so RemoveAll there succeeds and
// the handler correctly returns 204. That made the delete-failure regression
// test pass locally (uid 1000) and fail in CI. Mirrors the same seam in
// pkg/session/unified.go.
var removeAllFn = os.RemoveAll

// Seams of the hard delete stage (base U2h; B6T-12 lock and call order),
// the same pattern as removeAllFn (CA ruling 120). Only test code assigns
// them; a test that swaps one restores it with t.Cleanup and does not run
// in parallel.
var (
	// test seam, production value is workspace.LockID
	workspaceDeleteLockFn = workspace.LockID
	// test seam, production value is deleteTasksForWorkspace
	deleteWorkspaceTasksFn = deleteTasksForWorkspace
	// test seam, production value is unbindChannelInstancesForWorkspace
	unbindWorkspaceChannelsFn = unbindChannelInstancesForWorkspace
	// test seam, production value is fileutil.RemoveLocked
	removeWorkspaceRecordFn = fileutil.RemoveLocked
)

// defaultWorkspaceSeedMu serializes concurrent calls to ensureDefaultWorkspace
// (e.g. from two racing gateway boots) so exactly one default workspace is created.
var defaultWorkspaceSeedMu sync.Mutex

// storedWorkspace is an alias for the canonical on-disk workspace type.
// The shared type lives in pkg/workspace so that the tool write path
// (pkg/sysagent/tools) uses the same struct and can never silently drop
// fields — including the delegation graph — written by the gateway.
// not-wire-format: mapped to gen.Workspace before sending over the wire.
type storedWorkspace = workspace.Workspace

// caller holds the identity of the authenticated request caller.
// Passed by value; zero value is unauthenticated (empty username).
// Only Username is used by callers — all post-gate role/multi-user checks
// were removed when FR-1.9 dropped the owner-gate (attribution only).
type caller struct {
	Username string
}

// callerIdentity extracts the caller's username from the request context.
// In dev-mode bypass (no UserContextKey set), Username is empty.
func (a *restAPI) callerIdentity(r *http.Request) caller {
	var c caller
	if u, ok := r.Context().Value(UserContextKey{}).(*config.UserConfig); ok && u != nil {
		c.Username = u.Username
	}
	return c
}

// repositoryRetiredMsg is returned (400) whenever a caller's raw request body
// carries a "repository" field on POST/PUT /api/v1/workspaces (FR-9.2,
// ADR-063 D7). Workspace.repository is deleted from the wire, storage and the
// sysagent tool with no back-compat (FR-9.1) — a caller still sending it must
// get a loud 400, not a silent drop. Git linkage is now a convenience on top
// of mounting (FR-9.3): clone the URL to an operator-chosen location, then
// mount that folder into the workspace.
const repositoryRetiredMsg = "repository is retired — clone the git URL to a location of your choosing, then mount that folder into the workspace"

// maxWorkspaceBodyBytes caps the buffered body these guards read.
//
// The previous code truncated at this size and then REPLACED r.Body with the
// truncated copy, so a body over the limit silently became malformed JSON and
// the caller reported a parse error for a request that was merely large. The
// limit is kept — an unbounded read here is a trivial memory amplifier — but a
// body that hits it is now reported as too large, by its own message, rather
// than corrupted into a different error.
const maxWorkspaceBodyBytes = 1 << 20

// 1 MiB

// rejectRetiredRepositoryField reads the full request body, 400s when it
// contains a "repository" field (FR-9.2), and — on success — restores r.Body
// so the caller's normal decode is unaffected. Returns false (and has already
// written the error response) when the body could not be read or carried the
// retired field; true means the caller may proceed with decoding.
// Mirrors the sandbox_profile/delegation_policy raw-body-sniff precedent in
// pkg/gateway/rest.go's updateAgent (ADR-035 §7 / ADR-037).
func rejectRetiredRepositoryField(w http.ResponseWriter, r *http.Request) bool {
	return rejectTopLevelField(w, r, "repository", repositoryRetiredMsg)
}

// mountsNotWritableHereMsg is returned (400) whenever a caller's raw request
// body carries a "mounts" field on POST/PUT /api/v1/workspaces.
// WorkspaceMount.yaml/Workspace.yaml's own schema comment is explicit that
// mounts are "created and removed via the dedicated mounts lifecycle, not
// via this record's own create/update requests" — gen.WorkspaceCreateRequest
// and gen.WorkspaceUpdateRequest carry no "mounts" field at all, so without
// this raw-body sniff a client sending one would have it silently dropped by
// Go's default JSON decode rather than getting a loud 400 (same rationale as
// rejectRetiredRepositoryField above, mirroring the sandbox_profile /
// delegation_policy / repository precedents).
const mountsNotWritableHereMsg = "mounts cannot be created, changed, or removed via POST/PUT /api/v1/workspaces — use the dedicated mounts lifecycle"

// rejectMountsWriteField is rejectRetiredRepositoryField's sibling for the
// "mounts" field. Kept as a separate function (rather than folding into
// rejectRetiredRepositoryField) so each retired/reserved field gets its own
// named message and its own call site is self-documenting about which field
// it guards; both are cheap raw-body substring sniffs on the same buffered
// body.
func rejectMountsWriteField(w http.ResponseWriter, r *http.Request) bool {
	return rejectTopLevelField(w, r, "mounts", mountsNotWritableHereMsg)
}

func rejectNullTopLevelField(w http.ResponseWriter, r *http.Request, field string) bool {
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, maxWorkspaceBodyBytes+1))
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "could not read request body")
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(rawBody))
	var top map[string]json.RawMessage
	if json.Unmarshal(rawBody, &top) != nil {
		return true
	}
	if raw, present := top[field]; present && string(raw) == "null" {
		jsonErr(w, http.StatusBadRequest, field+" must be an array; null is not allowed")
		return false
	}
	return true
}

// rejectTopLevelField 400s when the request body carries `field` as a TOP-LEVEL
// KEY, and restores r.Body either way so the caller's normal decode is
// unaffected.
//
// It decodes into map[string]json.RawMessage rather than sniffing the raw bytes
// for `"field"`. A substring match cannot tell a key from a VALUE, so
// POST /workspaces {"name":"repository"} — a perfectly reasonable workspace name
// — was rejected with "repository is retired; clone the git URL…", which is
// nonsense for the request actually made. The same held for a description or a
// core_team entry equal to either word.
//
// A body that is not a JSON object at all is passed through untouched: rejecting
// it here would pre-empt the caller's own decode, which produces a better error
// for that case than this guard can.
func rejectTopLevelField(w http.ResponseWriter, r *http.Request, field, msg string) bool {
	// +1 so a body EXACTLY at the cap is distinguishable from one over it.
	rawBody, readErr := io.ReadAll(io.LimitReader(r.Body, maxWorkspaceBodyBytes+1))
	if readErr != nil {
		jsonErr(w, http.StatusBadRequest, "could not read request body")
		return false
	}
	if len(rawBody) > maxWorkspaceBodyBytes {
		jsonErr(w, http.StatusRequestEntityTooLarge, "request body too large")
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(rawBody))

	var top map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &top); err != nil {
		// Not an object (or malformed) — let the caller's decode report it.
		return true
	}
	if _, present := top[field]; present {
		jsonErr(w, http.StatusBadRequest, msg)
		return false
	}
	return true
}

// readWorkspaceFile reads and parses ~/.omnipus/workspaces/{id}.json.
// Greenfield: no legacy agent_ids→core_team migration (FR-1.10).
func readWorkspaceFile(home, id string) (storedWorkspace, error) {
	if !validWorkspaceID(id) {
		return storedWorkspace{}, fmt.Errorf("%w: invalid workspace id", errWorkspaceNotFound)
	}
	path := filepath.Join(home, "workspaces", id+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return storedWorkspace{}, fmt.Errorf("%w: %s", errWorkspaceNotFound, id)
		}
		return storedWorkspace{}, fmt.Errorf("read workspace %s: %w", id, err)
	}
	var w storedWorkspace
	if err := json.Unmarshal(data, &w); err != nil {
		return storedWorkspace{}, fmt.Errorf("parse workspace %s: %w", id, err)
	}
	// Legacy files without status field default to active.
	if w.Status == "" {
		w.Status = string(gen.WorkspaceStatusActive)
	}
	return w, nil
}

// listWorkspaceFiles reads all workspace JSON files from ~/.omnipus/workspaces/.
// Files that are malformed are skipped with a Warn log.
func listWorkspaceFiles(home string) ([]storedWorkspace, error) {
	dir := filepath.Join(home, "workspaces")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	var workspaces []storedWorkspace
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		w, err := readWorkspaceFile(home, id)
		if err != nil {
			logsafeWarn("rest: skipping malformed workspace file", "file", e.Name(), "error", err)
			continue
		}
		workspaces = append(workspaces, w)
	}
	return workspaces, nil
}

// scanTasks walks the unified tasks directory and calls fn for every file that
// deserialises to a valid task (status in the 6-state vocabulary).
// Returns the first I/O error; fn errors are not propagated.
func scanTasks(home string, fn func(id string, t task.Task)) error {
	dir := filepath.Join(home, "tasks")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			logsafeWarn("rest_workspaces: scanTasks: failed to read task file", "file", e.Name(), "error", err)
			continue
		}
		var t task.Task
		if err := json.Unmarshal(data, &t); err != nil {
			logsafeWarn("rest_workspaces: scanTasks: failed to parse task file", "file", e.Name(), "error", err)
			continue
		}
		if !task.IsValidStatus(t.Status) {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		if t.ID == "" {
			t.ID = id
		}
		fn(id, t)
	}
	return nil
}

// computeWorkspaceTaskCounts returns a map[workspaceID]count by doing a single pass
// over all task files in ~/.omnipus/tasks/. Used by list (O(N) for all workspaces).
// Only GTD tasks (status ∈ {inbox,next,active,waiting,done,failed}) are counted.
func computeWorkspaceTaskCounts(home string) (map[string]int, error) {
	counts := make(map[string]int)
	if err := scanTasks(home, func(_ string, t task.Task) {
		if t.WorkspaceID != "" {
			counts[t.WorkspaceID]++
		}
	}); err != nil {
		return nil, fmt.Errorf("read tasks dir: %w", err)
	}
	return counts, nil
}

// countTasksForWorkspace counts GTD tasks belonging to a single workspace. O(N tasks)
// but avoids building the full map — used by single-workspace GET/PUT.
func countTasksForWorkspace(home, workspaceID string) int {
	count := 0
	if err := scanTasks(home, func(_ string, t task.Task) {
		if t.WorkspaceID == workspaceID {
			count++
		}
	}); err != nil {
		logsafeWarn("rest_workspaces: countTasksForWorkspace: failed to scan tasks",
			"workspace_id", workspaceID, "error", err)
		return 0
	}
	return count
}

// writeWorkspaceFile atomically writes w to ~/.omnipus/workspaces/{id}.json.
//
// Delegates to workspace.SaveRecord. This function used to be a byte-for-byte
// duplicate of it — same path, marshalling, flock and atomic write — which is
// the shape that lets two writers of one file drift apart. Kept as a named
// function because the call sites read better with it and it documents where
// the gateway's workspace writes go.
func writeWorkspaceFile(home string, w storedWorkspace) error {
	return workspace.SaveRecord(home, w)
}

// wireMount is a type ALIAS (not a new named type — the "=" form) for the
// exact anonymous struct shape oapi-codegen generated for gen.Workspace's
// Mounts field. Even though contracts/components/schemas/Workspace.yaml
// references WorkspaceMount.yaml via $ref, oapi-codegen inlined it as an
// anonymous struct rather than emitting a named gen.WorkspaceMount type (no
// such type exists in pkg/api/generated) — so this alias, copied field-for-
// field and tag-for-tag from openapi_types.gen.go, is the only way to
// construct a value assignable to gen.Workspace.Mounts (*[]struct{...})
// without hand-rolling a parallel, possibly-drifting wire struct. This is
// NOT a new hand-written wire type under Constraint #8 — it is an alias of
// the generated one; a `go vet`/lint mismatch here (wrong field/tag) would
// fail to compile against gen.Workspace.Mounts, not silently drift.
type wireMount = struct {
	HostPath string                     `json:"host_path"`
	Name     string                     `json:"name"`
	Status   *gen.WorkspaceMountsStatus `json:"status,omitempty"`
}

// mountsToWire loads workspace id's mounts from the MOUNT STORE and converts
// them to the wire shape, computing each entry's live status
// (workspace.MountStatus, FR-8.2/FR-8.5) at response-build time — mirrors
// task_count's own "computed at read time, never stored" convention
// (gen.Workspace's own doc comment). Returns nil when there are no mounts so
// the field is omitted entirely (json:"mounts,omitempty"), matching
// WorkspaceMount.yaml's "Absent when no mount exists" contract.
//
// The source is workspace.LoadMounts, NOT a field on the workspace record —
// mounts are write grants and were moved out of that (child-writable) record;
// see pkg/workspace/mountstore.go. Mounts stay on the wire unchanged: only
// where the server reads them from changed, so contracts/ is untouched.
func mountsToWire(home, id string) *[]wireMount {
	mounts, ok := workspace.LoadMounts(home, id)
	if !ok || len(mounts) == 0 {
		return nil
	}
	out := make([]wireMount, len(mounts))
	for i, m := range mounts {
		status := gen.WorkspaceMountsStatus(workspace.MountStatus(m))
		out[i] = wireMount{HostPath: m.HostPath, Name: m.Name, Status: &status}
	}
	return &out
}

// workspaceToWire converts a storedWorkspace to the generated gen.Workspace wire type.
// taskCount is passed in (computed by the caller); home is $OMNIPUS_HOME, needed
// because mounts no longer live on the record and are loaded from their own
// store (see mountsToWire).
func workspaceToWire(a *restAPI, w storedWorkspace, taskCount int) gen.Workspace {
	return workspaceToWireFrom(a.homePath, w, taskCount, nil, a.mainSessionAddress)
}

func workspacePutGraph(rw *restAPIHandleWorkspacePut) *workspace.State {
	edges := rw.state.Delegation
	if rw.delegationChanged {
		edges = rw.delegation
	}
	revision, err := workspace.RevisionForState(rw.ws, edges)
	if err != nil {
		revision = rw.state.Revision
	}
	return &workspace.State{Workspace: rw.ws, Delegation: edges, Revision: revision}
}

// workspaceToWireFrom maps a workspace record to the wire type. When graph is
// non-nil it is the team/graph snapshot from the same ReadState/write as w —
// do not LoadDelegation again after LockID is released (WO-1).
func workspaceToWireFrom(
	home string,
	w storedWorkspace,
	taskCount int,
	graph *workspace.State,
	mains func(storedWorkspace, string) (string, error),
) gen.Workspace {
	createdAt, err := time.Parse(time.RFC3339, w.CreatedAt)
	if err != nil {
		logsafeWarn("rest: workspace: invalid created_at timestamp", "id", w.ID, "raw", w.CreatedAt)
		createdAt = time.Now().UTC()
	}
	updatedAt, err := time.Parse(time.RFC3339, w.UpdatedAt)
	if err != nil {
		logsafeWarn("rest: workspace: invalid updated_at timestamp", "id", w.ID, "raw", w.UpdatedAt)
		updatedAt = time.Now().UTC()
	}

	wire := gen.Workspace{
		Id:        w.ID,
		Name:      w.Name,
		Status:    gen.WorkspaceStatus(w.Status),
		Pinned:    w.Pinned,
		PinOrder:  w.PinOrder,
		TaskCount: taskCount,
		CreatedAt: createdAt,
		UpdatedAt: updatedAt,
	}
	persistence := gen.WorkspacePersistenceStatusComplete
	activation := gen.WorkspaceActivationStatusActive
	changed := []string{}
	wire.PersistenceStatus, wire.ActivationStatus, wire.ChangedFields = &persistence, &activation, &changed
	if w.IsDefault {
		t := true
		wire.IsDefault = &t
	}
	if w.SetupPending {
		sp := true
		wire.SetupPending = &sp
	}
	if w.Description != "" {
		wire.Description = &w.Description
	}
	if len(w.CoreTeam) > 0 {
		team := make([]string, len(w.CoreTeam))
		copy(team, w.CoreTeam)
		wire.CoreTeam = &team
	}
	if w.Owner != "" {
		o := w.Owner
		wire.Owner = &o
	}
	// FR-001/ADR-027: include member_configs when present so the SPA can render
	// heartbeat settings without a separate fetch. Uses the generated named wire
	// types (gen.WorkspaceMemberConfig / gen.WorkspaceMemberHeartbeat) — see the
	// member_configs rewrite in scripts/gen-go-fixup.go (Constraint #8).
	if len(w.MemberConfigs) > 0 || mains != nil {
		wireMC := make(map[string]gen.WorkspaceMemberConfig, len(w.MemberConfigs))
		for agentID, mc := range w.MemberConfigs {
			entry := gen.WorkspaceMemberConfig{}
			if hb := mc.Heartbeat; hb != nil {
				enabled := hb.Enabled
				hbWire := &gen.WorkspaceMemberHeartbeat{Enabled: &enabled}
				if hb.Body != "" {
					hbWire.Body = &hb.Body
				}
				if hb.IntervalMinutes > 0 {
					iv := hb.IntervalMinutes
					hbWire.IntervalMinutes = &iv
				}
				entry.Heartbeat = hbWire
			}
			if mc.HiddenFromSidebar {
				h := true
				entry.HiddenFromSidebar = &h
			}
			if mains != nil {
				if id, mainErr := mains(w, agentID); id != "" {
					entry.MainSessionId = &id
				} else if mainErr != nil {
					reason := mainSessionErrorMessage(mainErr)
					entry.MainSessionError = &reason
				}
			}
			wireMC[agentID] = entry
		}
		// Eligible members get an address OR a safe preparation error even
		// without stored settings. Neither field is persisted, and an error
		// never makes an unresolved main address usable.
		if mains != nil {
			for _, agentID := range w.CoreTeam {
				if _, listed := wireMC[agentID]; listed {
					continue
				}
				id, mainErr := mains(w, agentID)
				if id != "" {
					wireMC[agentID] = gen.WorkspaceMemberConfig{MainSessionId: &id}
				} else if mainErr != nil {
					reason := mainSessionErrorMessage(mainErr)
					wireMC[agentID] = gen.WorkspaceMemberConfig{MainSessionError: &reason}
				}
			}
		}
		wire.MemberConfigs = &wireMC
	}
	// admin_main_session_id is no longer filled: Admin is retired
	// (omnipus-system-agent FR-008) and Omnipus's main is an ordinary member
	// main in member_configs. The optional wire field is removed with its SPA
	// consumer in WU-11.
	// FR-5/FR-8.2: mounts, with each entry's status computed live (never
	// stored — see mountsToWire's doc comment).
	wire.Mounts = mountsToWire(home, w.ID)
	var edges []workspace.DelegationEdge
	if graph != nil {
		edges = graph.Delegation
		wire.Revision = graph.Revision
	} else {
		loaded, ok := workspace.LoadDelegation(home, w.ID)
		if !ok {
			return wire
		}
		edges = loaded
		if revision, err := workspace.RevisionForState(w, edges); err == nil {
			wire.Revision = revision
		}
	}
	if len(edges) > 0 {
		delegation := make([]struct {
			Depth     *int                            `json:"depth,omitempty"`
			FromAgent string                          `json:"from_agent"`
			Modes     *[]gen.WorkspaceDelegationModes `json:"modes,omitempty"`
			ToAgent   string                          `json:"to_agent"`
		}, 0, len(edges))
		for _, edge := range edges {
			modes := make([]gen.WorkspaceDelegationModes, len(edge.Modes))
			for i, mode := range edge.Modes {
				modes[i] = gen.WorkspaceDelegationModes(mode)
			}
			var modePtr *[]gen.WorkspaceDelegationModes
			if len(modes) > 0 {
				modePtr = &modes
			}
			delegation = append(delegation, struct {
				Depth     *int                            `json:"depth,omitempty"`
				FromAgent string                          `json:"from_agent"`
				Modes     *[]gen.WorkspaceDelegationModes `json:"modes,omitempty"`
				ToAgent   string                          `json:"to_agent"`
			}{edge.Depth, edge.FromAgent, modePtr, edge.ToAgent})
		}
		wire.Delegation = &delegation
	}
	return wire
}

// deleteTasksForWorkspace removes all GTD task files whose workspace_id matches workspaceID.
// Per FR-007: individual task-file deletion failures are logged and skipped (best-effort).
func deleteTasksForWorkspace(home, workspaceID string) error {
	tasksDir := filepath.Join(home, "tasks")
	if err := scanTasks(home, func(id string, t task.Task) {
		if taskInWorkspace(t, workspaceID) {
			taskPath := filepath.Join(tasksDir, id+".json")
			// RemoveLocked takes the task file's sidecar lock (the lock every
			// task writer takes) and removes the sidecar with the task.
			if err := fileutil.RemoveLocked(taskPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				logsafeWarn("rest: workspace cascade: failed to delete task",
					"file", id+".json", "error", err)
			}
		}
	}); err != nil {
		return fmt.Errorf("scan tasks for cascade delete: %w", err)
	}
	return nil
}

// loadWorkspace reads a workspace by ID and writes the appropriate HTTP error if absent.
// Returns (w, true) on success or (_, false) after writing the error response.
func (a *restAPI) loadWorkspace(w http.ResponseWriter, id string) (storedWorkspace, bool) {
	ws, err := readWorkspaceFile(a.homePath, id)
	if err != nil {
		if errors.Is(err, errWorkspaceNotFound) {
			jsonErr(w, http.StatusNotFound, "workspace not found")
			return storedWorkspace{}, false
		}
		logsafeError("rest: load workspace", "error", err, "id", id)
		jsonErr(w, http.StatusInternalServerError, "internal server error")
		return storedWorkspace{}, false
	}
	return ws, true
}

// ensureDefaultWorkspace checks if the default workspace exists; if not, creates it.
// Seeds one workspace named "My Workspace" (FR-1.6, US-6) pre-populated with the
// full install roster (every agent coreagent delivers — 4 base + Worker +
// Planner/Explorer/Researcher) and the default delegation edges derived from
// the seeded per-agent trust graph (M5/M6), including Jim/Mia/Ava/Ray→Worker.
// Idempotent: if a workspace with is_default=true already exists, this is a no-op.
// Thread-safe: serialized by defaultWorkspaceSeedMu to prevent TOCTOU double-seed
// when two gateway boots race (e.g. rapid restart or dual-process test).
// On failure, logs an error but returns nil (non-fatal — gateway continues).
func ensureDefaultWorkspace(home, ownerUsername string, cfg *config.Config) error {
	defaultWorkspaceSeedMu.Lock()
	defer defaultWorkspaceSeedMu.Unlock()

	workspaces, err := listWorkspaceFiles(home)
	if err != nil {
		return fmt.Errorf("ensureDefaultWorkspace: list workspaces: %w", err)
	}
	for _, w := range workspaces {
		if w.IsDefault {
			// FR-008/US-3 AS-4: an upgraded install whose default workspace
			// already exists still needs the built-in roster back-filled
			// (e.g. a coreagent added after the operator's install) — but
			// must NEVER retroactively auto-add a custom/user-created agent.
			// Best-effort: a back-fill failure is logged, not fatal — the
			// gateway continues booting on the pre-existing default workspace.
			if berr := ensureBuiltinRosterPresent(home, w, cfg); berr != nil {
				logsafeWarn("rest: ensureDefaultWorkspace: failed to back-fill built-in roster",
					"workspace_id", w.ID, "error", berr)
			}
			return nil // already exists
		}
	}
	// No default workspace found — create "My Workspace" with the default team +
	// delegation edges so delegation works out of the box (M5/M6).
	now := time.Now().UTC().Format(time.RFC3339)
	ws := storedWorkspace{
		ID:        ulid.Make().String(),
		Name:      "My Workspace",
		Status:    string(gen.WorkspaceStatusActive),
		Pinned:    false,
		PinOrder:  0,
		IsDefault: true,
		Owner:     ownerUsername,
		CoreTeam:  defaultWorkspaceTeam(cfg),
		CreatedAt: now,
		UpdatedAt: now,
	}
	// Seed delegation edges restricted to the default team so the graph's nodes
	// and edges stay consistent (no edge to an agent not on the team). With the
	// full install roster (including Worker) this keeps Jim→Worker and the other
	// coreagent seed edges; seedEdgesForTeam still drops edges if a lite install
	// omitted an endpoint agent from config.
	seedEdges := seedEdgesForTeam(defaultWorkspaceDelegationEdges(cfg), ws.CoreTeam)
	// Defense-in-depth: validate each seeded edge so no unvalidated edge is ever
	// persisted. The source is the trusted compiled-in roster so failures are
	// unexpected; on failure log WARN and drop the offending edge rather than
	// hard-failing boot over a seed-config issue.
	// The workspace is brand new, so its delegation store is empty and the team
	// set is core_team alone.
	team := workspace.TeamSet(ws.CoreTeam, nil)
	ceiling := delegationDepthCeiling(cfg)
	validEdges := seedEdges[:0:0]
	for _, edge := range seedEdges {
		if verr := edge.Validate(team, ceiling); verr != nil {
			logsafeWarn("rest: ensureDefaultWorkspace: dropping invalid seed delegation edge",
				"from", edge.FromAgent, "to", edge.ToAgent, "error", verr)
			continue
		}
		validEdges = append(validEdges, edge)
	}
	if err := writeWorkspaceFile(home, ws); err != nil {
		return fmt.Errorf("ensureDefaultWorkspace: write: %w", err)
	}
	// Seed edges go to the delegation store, never onto the record — see
	// pkg/workspace/delegationstore.go. This is a hard failure: a boot that
	// silently produced a default workspace with no delegation graph would look
	// healthy and then deny every delegation at runtime.
	if err := saveWorkspaceDelegation(home, ws.ID, validEdges); err != nil {
		return fmt.Errorf("ensureDefaultWorkspace: seed delegation: %w", err)
	}
	logsafeInfo("rest: default workspace auto-created",
		"id", ws.ID, "owner", ownerUsername,
		"team_size", len(ws.CoreTeam), "edge_count", len(validEdges))
	return nil
}

// HandleWorkspaces dispatches all /api/v1/workspaces* requests.
func (a *restAPI) HandleWorkspaces(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	rest := strings.TrimPrefix(path, "/api/v1/workspaces")

	// /api/v1/workspaces/{id}/mail/... — the Mail panel REST surface
	// (email-mail-view-spec 2.3/2.3a). Dispatched from rest_mail.go; the mux
	// has no wildcards, so the suffix check must come before the entity
	// routes below.
	if idx := strings.Index(rest, "/mail/"); idx > 0 {
		a.handleWorkspaceMail(w, r, strings.TrimPrefix(rest, "/"))
		return
	}

	// /api/v1/workspaces/{id}/delegation — the per-workspace delegation graph (M5).
	if strings.HasSuffix(rest, "/delegation") {
		id := strings.TrimSuffix(strings.TrimPrefix(rest, "/"), "/delegation")
		switch r.Method {
		case http.MethodGet:
			a.handleWorkspaceDelegationGet(w, r, id)
		case http.MethodPut:
			a.handleWorkspaceDelegationPut(w, r, id)
		default:
			jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}

	// /api/v1/workspaces/{id}/instructions — per-workspace Project Instructions (AGENT.md).
	if strings.HasSuffix(rest, "/instructions") {
		id := strings.TrimSuffix(strings.TrimPrefix(rest, "/"), "/instructions")
		a.HandleWorkspaceInstructions(w, r, id)
		return
	}

	// /api/v1/workspaces/{id}/plans — Plan entities scoped to this workspace
	// (ADR-049 D1, Wave 2-C1 deferred REST paths; mirrors the removed
	// /workspaces/{id}/milestones shape). GET/POST only; individual plan
	// GET/PUT/DELETE and the /approve /stop actions live at
	// /api/v1/plans/{id}... (HandlePlans, rest_plans.go).
	if strings.HasSuffix(rest, "/plans") {
		id := strings.TrimSuffix(strings.TrimPrefix(rest, "/"), "/plans")
		switch r.Method {
		case http.MethodGet:
			a.handleWorkspacePlansList(w, id)
		case http.MethodPost:
			a.handleWorkspacePlanCreate(w, r, id)
		default:
			jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}

	// /api/v1/workspaces/{id}/media* — workspace media library (ADR-051-rev4:
	// list, get/delete by id, POST attachments). Suffix matching is wrong for
	// this family (a hypothetical id containing "media" as a substring would
	// misroute here, and /media/{mediaID} has a trailing segment), so this
	// checks the actual second path segment instead. Restored for #609: this
	// dispatch existed on the release parent (41e16237) and was dropped in the
	// #597 merge resolution, orphaning HandleWorkspaceMedia entirely — the
	// regression test in rest_workspaces_media_dispatch_test.go goes through
	// HandleWorkspaces, not the handler directly, so the wiring itself is
	// what's guarded.
	if segs := strings.Split(strings.TrimPrefix(rest, "/"), "/"); len(segs) >= 2 && segs[1] == "media" {
		a.HandleWorkspaceMedia(w, r)
		return
	}

	// /api/v1/workspaces/{id}/rooms — the workspace's group chats (K23, K24).
	if segs := strings.Split(strings.TrimPrefix(rest, "/"), "/"); len(segs) == 2 && segs[1] == "rooms" {
		a.handleWorkspaceRooms(w, r, segs[0])
		return
	}

	// /api/v1/workspaces/{id}/mounts[/{name}] — the mount lifecycle (FR-7.1/
	// FR-7.3, ADR-063 D4). Same second-path-segment dispatch as /media above
	// (not suffix matching — /mounts/{name} has a trailing segment).
	if segs := strings.Split(strings.TrimPrefix(rest, "/"), "/"); len(segs) >= 2 && segs[1] == "mounts" {
		a.HandleWorkspaceMounts(w, r)
		return
	}

	// /api/v1/workspaces/{id}
	if len(rest) > 1 {
		id := strings.TrimPrefix(rest, "/")
		// Unknown sub-paths like /workspaces/{id}/anything return 404.
		if strings.Contains(id, "/") {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet:
			a.handleWorkspaceGet(w, r, id)
		case http.MethodPut:
			a.handleWorkspacePut(w, r, id)
		case http.MethodDelete:
			a.handleWorkspaceDelete(w, r, id)
		default:
			jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}

	// /api/v1/workspaces
	switch r.Method {
	case http.MethodGet:
		a.handleWorkspaceList(w, r)
	case http.MethodPost:
		a.handleWorkspacePost(w, r)
	default:
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (a *restAPI) handleWorkspaceList(w http.ResponseWriter, r *http.Request) {
	statusFilter := r.URL.Query().Get("status")
	if statusFilter == "" {
		statusFilter = string(gen.WorkspaceStatusActive)
	}
	switch statusFilter {
	case string(gen.WorkspaceStatusActive), string(gen.WorkspaceStatusArchived), "all":
		// valid
	default:
		jsonErr(w, http.StatusBadRequest, "invalid status filter")
		return
	}

	workspaces, err := listWorkspaceFiles(a.homePath)
	if err != nil {
		logsafeError("rest: list workspaces", "error", err)
		jsonErr(w, http.StatusInternalServerError, "internal server error")
		return
	}

	taskCounts, err := computeWorkspaceTaskCounts(a.homePath)
	if err != nil {
		logsafeWarn("rest: list workspaces: could not compute task counts", "error", err)
		taskCounts = make(map[string]int)
	}

	var result []gen.Workspace
	for _, ws := range workspaces {
		if statusFilter != "all" && ws.Status != statusFilter {
			continue
		}
		// Owner is attribution only (FR-1.9) — no access gate applied here.
		result = append(result, workspaceToWire(a, ws, taskCounts[ws.ID]))
	}
	if result == nil {
		result = []gen.Workspace{}
	}

	// Sort: default workspace always first, then pinned items (ascending pin_order),
	// then unpinned newest-first.
	isDefault := func(ws gen.Workspace) bool { return ws.IsDefault != nil && *ws.IsDefault }
	sort.Slice(result, func(i, j int) bool {
		if isDefault(result[i]) != isDefault(result[j]) {
			return isDefault(result[i])
		}
		if result[i].Pinned != result[j].Pinned {
			return result[i].Pinned
		}
		if result[i].Pinned && result[j].Pinned {
			if result[i].PinOrder != result[j].PinOrder {
				return result[i].PinOrder < result[j].PinOrder
			}
			return result[i].CreatedAt.Before(result[j].CreatedAt)
		}
		return result[i].CreatedAt.After(result[j].CreatedAt)
	})

	jsonOK(w, result)
}

func (a *restAPI) handleWorkspacePost(w http.ResponseWriter, r *http.Request) {
	// FR-9.2: repository is retired from the wire entirely (no back-compat).
	// gen.WorkspaceCreateRequest no longer has the field at all, so without
	// this raw-body sniff a client still sending it would have it silently
	// dropped by Go's default JSON decode rather than getting a loud 400.
	if !rejectRetiredRepositoryField(w, r) {
		return
	}
	// FR-5: mounts have their own dedicated lifecycle (workspace.CreateMount/
	// DeleteMount) — see mountsNotWritableHereMsg's doc comment.
	if !rejectMountsWriteField(w, r) {
		return
	}

	var req gen.WorkspaceCreateRequest
	validateEnabled := a.agentLoop.GetConfig().Gateway.ValidateInbound
	if !decodeAndValidate(w, r, "WorkspaceCreateRequest", &req, validateEnabled) {
		return
	}

	// Trim before the length check so a whitespace-only name ("   ") is rejected
	// as empty rather than silently accepted (UAT fix). Persist the trimmed value.
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		jsonErr(w, http.StatusBadRequest, "name is required")
		return
	}
	if len(req.Name) > 200 {
		jsonErr(w, http.StatusBadRequest, "name exceeds 200 characters")
		return
	}
	if req.Description != nil && len(*req.Description) > 2000 {
		jsonErr(w, http.StatusBadRequest, "description exceeds 2000 characters")
		return
	}
	// review r1 major M4/Gap #6: reject an unregistered or System Agent id
	// before any workspace/session side effects.
	if req.CoreTeam != nil {
		if vErr := validateCoreTeamMembers(a.agentLoop.GetConfig(), *req.CoreTeam); vErr != nil {
			jsonErr(w, http.StatusBadRequest, vErr.Error())
			return
		}
		// omnipus-system-agent FR-003: a created workspace is never the
		// default one, so Omnipus cannot be on its team.
		if refuseOmnipusMembership(w, false, nil, *req.CoreTeam) {
			return
		}
	}

	// Stamp the creating user's username as owner (attribution only, not a gate).
	c := a.callerIdentity(r)

	now := time.Now().UTC().Format(time.RFC3339)
	ws := storedWorkspace{
		ID:        ulid.Make().String(),
		Name:      req.Name,
		Status:    string(gen.WorkspaceStatusActive),
		Pinned:    false,
		PinOrder:  0,
		Owner:     c.Username,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if req.Description != nil {
		ws.Description = *req.Description
	}
	cfg := a.agentLoop.GetConfig()
	if req.CoreTeam != nil && len(*req.CoreTeam) > 0 {
		ws.CoreTeam = deduplicateStrings(*req.CoreTeam)
	} else {
		// No explicit team (nil, or an explicit empty array): a new
		// user-created workspace starts with an empty team (Ava, who used to
		// be seeded here, is retired — omnipus-system-agent FR-008) and is
		// pending setup: once the 201 is out, the server posts the setup
		// offer into Omnipus's main (FR-047, K9; postWorkspaceSetupOffer),
		// which clears the flag. This deliberately does NOT mirror
		// ensureDefaultWorkspace's full-roster seed, which remains reserved
		// for the auto-created boot default workspace.
		ws.CoreTeam = nil
		ws.SetupPending = true
	}
	// Seed default delegation edges from each team agent's seeded role (M5),
	// restricted to edges whose endpoints are both on this workspace's team so a
	// custom core_team never gains edges to agents it did not include.
	seedEdges := seedEdgesForTeam(defaultWorkspaceDelegationEdges(cfg), ws.CoreTeam)
	// Defense-in-depth: validate each seeded edge so no unvalidated edge is ever
	// persisted. The source is the trusted compiled-in roster so failures are
	// unexpected; on failure log WARN and drop the offending edge (do not hard-fail
	// the create request over a seed-config issue).
	// The workspace is brand new, so its delegation store is empty and the team
	// set is core_team alone.
	createTeam := workspace.TeamSet(ws.CoreTeam, nil)
	createCeiling := delegationDepthCeiling(cfg)
	validSeedEdges := seedEdges[:0:0]
	for _, edge := range seedEdges {
		if verr := edge.Validate(createTeam, createCeiling); verr != nil {
			logsafeWarn("rest: handleWorkspaceCreate: dropping invalid seed delegation edge",
				"from", edge.FromAgent, "to", edge.ToAgent, "error", verr)
			continue
		}
		validSeedEdges = append(validSeedEdges, edge)
	}

	// Released once: by the deferred call, or earlier, before the setup offer
	// below, whose claim takes this same per-workspace lock.
	createUnlock := sync.OnceFunc(workspace.LockID(ws.ID))
	defer createUnlock()
	workspacePath := filepath.Join(a.homePath, "workspaces", ws.ID+".json")
	if _, err := os.Stat(workspacePath); err == nil {
		jsonErr(w, http.StatusConflict, "workspace already exists")
		return
	} else if !errors.Is(err, os.ErrNotExist) {
		jsonErr(w, http.StatusInternalServerError, "internal server error")
		return
	}
	if err := writeWorkspaceFile(a.homePath, ws); err != nil {
		logsafeError("rest: create workspace", "error", err)
		jsonErr(w, http.StatusInternalServerError, "internal server error")
		return
	}
	if err := workspaceSaveDelegationFn(a.homePath, ws.ID, validSeedEdges); err != nil {
		logsafeError("rest: create workspace: seed delegation store", "error", err, "id", ws.ID)
		if rollbackErr := fileutil.RemoveLocked(workspacePath); rollbackErr != nil && !errors.Is(rollbackErr, os.ErrNotExist) {
			logsafeError("rest: create workspace: rollback record", "error", rollbackErr, "id", ws.ID)
		}
		jsonErr(w, http.StatusInternalServerError, "workspace could not be created")
		return
	}
	// D3: a workspace created while the gateway is running was never named by
	// the boot sweep, so nothing has ever resolved its scope. Sweeping it here
	// means a mount or vault that arrives with it is attached without a
	// restart. A brand-new workspace's work tree is materialised lazily, so
	// this usually resolves an empty scope and does nothing — that is correct,
	// and the read-path sweep in rest_knowledge.go is what catches the vault
	// when it lands.
	a.knowledgeLifecycle().AttachWorkspace(ws.ID)
	// FR-002/BDD-01.1: a workspace created with a team immediately owns one
	// main per eligible member — the same get-or-create the membership write
	// path runs, so a member's identity does not depend on which surface
	// established the membership. Best-effort and idempotent.
	if mainsErr := a.ensureMainsForTeamFor(ws, requestUsername(r)); mainsErr != nil {
		logsafeError("rest: workspace create: some team mains were not created; each is re-attempted when its chat is opened",
			"workspace_id", ws.ID, "error", mainsErr)
	}
	wire := workspaceToWire(a, ws, 0)
	if a.auditor != nil {
		if err := a.auditor.Log(
			&audit.Entry{
				Event:    "workspace.create",
				Decision: audit.DecisionAllow,
				Details:  map[string]any{"id": ws.ID, "name": ws.Name},
			},
		); err != nil {
			logsafeWarn("audit write failed", "event", "workspace.create", "id", ws.ID, "error", err)
		}
	}
	jsonCreated(w, wire)
	if ws.SetupPending {
		// FR-047: the response above reports the workspace as created and
		// pending setup. Flush it, then post the setup offer into Omnipus's
		// main on this goroutine with a context detached from the request, so
		// a client that has already gone does not cancel it and nothing
		// outlives the handler.
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		// The workspace is fully written; release the create lock first, or
		// the offer's claim (consumeWorkspaceSetupKickoff, same lock) blocks
		// on this goroutine for ever.
		createUnlock()
		a.postWorkspaceSetupOffer(ws.ID, c.Username)
	}
}

func writeWorkspaceReadError(w http.ResponseWriter, err error) {
	if errors.Is(err, workspace.ErrInvalidWorkspaceID) {
		jsonErr(w, http.StatusBadRequest, "invalid workspace ID")
		return
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errWorkspaceNotFound) {
		jsonErr(w, http.StatusNotFound, "workspace not found")
		return
	}
	if errors.Is(err, workspace.ErrDelegationUnreadable) {
		jsonErr(w, http.StatusInternalServerError, "workspace delegation record is unreadable")
		return
	}
	jsonErr(w, http.StatusInternalServerError, "workspace record is unreadable")
}

func (a *restAPI) handleWorkspaceGet(w http.ResponseWriter, r *http.Request, id string) {
	if err := validateEntityID(id); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid workspace ID")
		return
	}
	if a.beforeWorkspaceDetailPreparation != nil {
		a.beforeWorkspaceDetailPreparation()
	}
	// Preparation writes sessions, so its eligibility read and writes must be
	// ordered with workspace deletion. Keep the existing workspace -> session
	// lock order, and never prepare from a snapshot read before this lock.
	unlock := sync.OnceFunc(workspace.LockID(id))
	defer unlock()
	state, err := workspace.ReadStateLocked(a.homePath, id)
	if err != nil {
		writeWorkspaceReadError(w, err)
		return
	}
	// Retry reaches this detail read even when the failed member has no main
	// address. Make one eligible-pair preparation attempt, never in the shared
	// serializer or list projection; damaged identities remain untouched.
	if len(state.Workspace.CoreTeam) > 0 {
		if mainsErr := a.ensureMainsForTeam(state.Workspace); mainsErr != nil {
			logsafeError("rest: workspace detail: some team mains could not be prepared", "workspace_id", id, "error", mainsErr)
		}
	}
	// The shared serializer reads workspace-owned stores itself. Release the
	// non-reentrant lifecycle lock before response work can acquire it again.
	unlock()
	// FR-1.9: owner is attribution only — no access gate.
	jsonOK(w, workspaceToWireFrom(a.homePath, state.Workspace, countTasksForWorkspace(a.homePath, id), &state, a.mainSessionAddress))
}

// restAPIHandleWorkspacePut carries the shared state of handleWorkspacePut across its stages.
type restAPIHandleWorkspacePut struct {
	a                 *restAPI
	w                 http.ResponseWriter
	r                 *http.Request
	id                string
	req               gen.WorkspaceUpdateRequest
	incomingMC        map[string]workspace.MemberConfig
	mcPresent         bool
	ws                storedWorkspace
	state             workspace.State
	delegation        []storedDelegationEdge
	delegationChanged bool
	changed           bool
	changedFields     []string
	coreTeamChanged   bool
}

func (a *restAPI) handleWorkspacePut(w http.ResponseWriter, r *http.Request, id string) {
	rw := &restAPIHandleWorkspacePut{a: a, w: w, r: r, id: id}

	if rw.validateRequest() {
		return
	}
	// Serialize the full load-modify-write cycle against this workspace
	// ID so a concurrent kickoff consume (pkg/gateway/websocket.go), a racing
	// delete, or a racing delegation PUT cannot interleave with this update —
	// e.g. resurrecting a just-cleared setup_pending flag with this request's
	// stale in-memory copy, or this write clobbering a concurrent rename.
	// Held for the whole handler (including the heartbeat-session-creation
	// loop below) via defer: correctness first, this is not a hot path.
	unlock := workspace.LockID(rw.id)
	defer unlock()

	if rw.loadAndValidateTeam() {
		return
	}
	// omnipus-system-agent FR-003: Omnipus belongs to the default workspace
	// only — decided before any side effect, ahead of the generic built-in
	// rule so the refusal names the real boundary.
	if rw.req.CoreTeam != nil &&
		refuseOmnipusMembership(rw.w, rw.ws.IsDefault, rw.ws.CoreTeam, deduplicateStrings(*rw.req.CoreTeam)) {
		return
	}
	// D8 refusal BEFORE any side effect (founder ruling 2026-10-11, gate
	// round 1 S2/F2): prepareWorkspacePutMembers pauses and resumes plans — a
	// persistent effect — so a refused removal must be decided first, leaving
	// plans, delegation and the workspace record untouched exactly as the 409
	// contract promises.
	if rw.refuseBuiltinRemoval() {
		return
	}
	// Same rule for archiving the default workspace (S2-01): decided before
	// prepareWorkspacePutMembers can pause any plan.
	if rw.refuseDefaultArchive() {
		return
	}
	if rw.prepareWorkspacePutMembers() {
		return
	}

	if rw.applyUpdate() {
		return
	}

	rw.persistAndRespond()
}

// prepareWorkspacePutMembers keeps rollback setup, delegation checks, and heartbeat
// session creation in their original order under the workspace ID lock.
func (rw *restAPIHandleWorkspacePut) prepareWorkspacePutMembers() bool {
	// Determine effective CoreTeam for member_configs validation: the request
	// value when present (not yet applied), else the current stored value.
	effectiveCoreTeam := rw.ws.CoreTeam
	if rw.req.CoreTeam != nil {
		effectiveCoreTeam = deduplicateStrings(*rw.req.CoreTeam)
	}
	if rw.prepareDelegation(effectiveCoreTeam) {
		return true
	}

	// FR-002/BDD-01.4: every eligible member of the team this request
	// establishes owns a main whose id is COMPUTED from its pair. Validate
	// every prospective id up front so an over-cap pair refuses the whole
	// request with a visible 4xx BEFORE any workspace or session write — the
	// spec forbids minting a hashed, truncated or replacement id for it.
	if !rw.validateMainSessionIDs(effectiveCoreTeam) {
		return true
	}

	// FR-010/022: validate incoming member_configs before touching the
	// workspace on disk.
	if rw.mcPresent && len(rw.incomingMC) > 0 {
		cfg := rw.a.agentLoop.GetConfig()
		if vErr := workspace.ValidateMemberConfigs(
			effectiveCoreTeam,
			rw.incomingMC,
			configOnlyIsWorker(cfg),
		); vErr != nil {
			jsonErr(rw.w, http.StatusUnprocessableEntity, vErr.Error())
			return true
		}

		// ADR-049 D4/FR-065: the per-workspace member-heartbeat flag (ADR-027)
		// is the only enable/disable surface, so it is the wiring point for
		// PausePlansOwnedBy/ResumePlansOwnedBy. The transition signal is the
		// stored heartbeat's own enabled state — the retired session_id it
		// used to key on no longer exists (session-core U1, DEL-01).
		// Best-effort either way: a failure is logged, never blocks the PUT.
		for agentID, mc := range rw.incomingMC {
			if incomingMemberConfig(mc, (*rw.req.MemberConfigs)[agentID]).PureHideShow() {
				// Pure hide/show (flag present, heartbeat absent — ADR
				// addendum 2026-10-11): the stored heartbeat survives
				// unchanged, so there is no enable→disable transition to act
				// on. An entry that omits the heartbeat WITHOUT carrying the
				// flag ({}) is NOT a pure hide/show: it keeps the ordinary
				// replace behaviour (the stored heartbeat is cleared) and the
				// disable side effect below fires exactly as it always has.
				continue
			}
			wasEnabled := false
			if stored, exists := rw.ws.MemberConfigs[agentID]; exists &&
				stored.Heartbeat != nil {
				wasEnabled = stored.Heartbeat.Enabled
			}
			isEnabled := mc.Heartbeat != nil && mc.Heartbeat.Enabled
			switch {
			case wasEnabled && !isEnabled:
				if pe := agent.GetPlanEngine(rw.a.agentLoop); pe != nil {
					if perr := pe.PausePlansOwnedBy(agentID); perr != nil {
						logsafeWarn("rest: workspace PUT: pause plans on heartbeat disable failed",
							"workspace_id", rw.id, "agent_id", agentID, "error", perr)
					}
				}
			case isEnabled:
				if pe := agent.GetPlanEngine(rw.a.agentLoop); pe != nil {
					if rerr := pe.ResumePlansOwnedBy(agentID); rerr != nil {
						logsafeWarn("rest: workspace PUT: resume plans on heartbeat enable failed",
							"workspace_id", rw.id, "agent_id", agentID, "error", rerr)
					}
				}
			}
		}
	}

	return false
}

// validateMainSessionIDs checks that every eligible member of the prospective
// team has a computable main id. It refuses the request (422, a client error:
// the pair's ids are what the caller supplied) the moment one does not, so
// nothing is written for ANY member of that team.
func (rw *restAPIHandleWorkspacePut) validateMainSessionIDs(team []string) bool {
	cfg := rw.a.agentLoop.GetConfig()
	prospective := rw.ws
	prospective.CoreTeam = team
	for _, agentID := range team {
		if !mainSessionPairEligible(cfg, prospective, agentID) {
			continue
		}
		if _, err := session.MainSessionID(rw.id, agentID); err != nil {
			jsonErr(rw.w, http.StatusUnprocessableEntity, err.Error())
			return false
		}
	}
	return true
}

// validateRequest decodes and validates the workspace update request.
func (rw *restAPIHandleWorkspacePut) validateRequest() bool {
	if err := validateEntityID(rw.id); err != nil {
		jsonErr(rw.w, http.StatusBadRequest, "invalid workspace ID")
		return true
	}

	// FR-9.2: repository is retired from the wire entirely (no back-compat).
	// gen.WorkspaceUpdateRequest no longer has the field at all, so without
	// this raw-body sniff a client still sending it would have it silently
	// dropped by Go's default JSON decode rather than getting a loud 400.
	if !rejectRetiredRepositoryField(rw.w, rw.r) {
		return true
	}
	// FR-5: mounts have their own dedicated lifecycle (workspace.CreateMount/
	// DeleteMount) — see mountsNotWritableHereMsg's doc comment.
	if !rejectMountsWriteField(rw.w, rw.r) {
		return true
	}
	if !rejectNullTopLevelField(rw.w, rw.r, "delegation") {
		return true
	}

	validateEnabled := rw.a.agentLoop.GetConfig().Gateway.ValidateInbound
	if !decodeAndValidate(rw.w, rw.r, "WorkspaceUpdateRequest", &rw.req, validateEnabled) {
		return true
	}

	// member_configs uses merge semantics: when present (non-nil) it replaces the
	// config for each listed agent and GCs stale entries; when absent it is left
	// unchanged. session_id is server-managed (FR-010) and ignored on input.
	rw.incomingMC, rw.mcPresent = workspaceMemberConfigsFromWire(rw.req.MemberConfigs)

	// Validate fields before touching disk.
	if rw.req.Name != nil {
		// Trim before the empty check so a whitespace-only name is rejected
		// rather than silently accepted (UAT fix). Persist the trimmed value.
		trimmedName := strings.TrimSpace(*rw.req.Name)
		if trimmedName == "" {
			jsonErr(rw.w, http.StatusBadRequest, "name must not be empty")
			return true
		}
		if len(trimmedName) > 200 {
			jsonErr(rw.w, http.StatusBadRequest, "name exceeds 200 characters")
			return true
		}
		rw.req.Name = &trimmedName
	}
	if rw.req.Description != nil && len(*rw.req.Description) > 2000 {
		jsonErr(rw.w, http.StatusBadRequest, "description exceeds 2000 characters")
		return true
	}
	if rw.req.Status != nil && !rw.req.Status.Valid() {
		jsonErr(rw.w, http.StatusBadRequest, `status must be "active" or "archived"`)
		return true
	}
	return false
}

// loadAndValidateTeam loads the locked workspace and validates newly introduced team members.
func (rw *restAPIHandleWorkspacePut) loadAndValidateTeam() bool {
	state, err := workspace.CheckRevisionLocked(rw.a.homePath, rw.id, rw.req.Revision)
	if err != nil {
		switch {
		case errors.Is(err, workspace.ErrInvalidRevision):
			jsonErr(rw.w, http.StatusBadRequest, err.Error())
		case errors.Is(err, workspace.ErrRevisionConflict):
			jsonErr(rw.w, http.StatusConflict, err.Error())
		default:
			jsonErr(rw.w, http.StatusNotFound, "workspace not found")
		}
		return true
	}
	rw.ws = state.Workspace
	rw.state = state

	// review r1 major M4/Gap #6 (ADR-054 D6 rule 1: "validate the delta, not
	// the world"): reject an unregistered or System Agent id — but only
	// among members THIS WRITE INTRODUCES, not the whole incoming array.
	//
	// Why: core_team is a full-replacement field (a typical caller reads the
	// current team, adds/removes one id, and PUTs the whole array back). The
	// pre-fix version of this check ran validateCoreTeamMembers against the
	// ENTIRE incoming *req.CoreTeam — so a workspace that already carried
	// even one dangling member (e.g. an agent deleted after being added,
	// which rule 2 says must be surfaced, never fatal) would have every
	// future PUT rejected outright, because that same stale id keeps
	// reappearing in every round-tripped array. This is the exact "permanently
	// wedged workspace, no repair path" failure ADR-054 §1 documents. Diffing
	// against the workspace's own pre-write ws.CoreTeam and validating only
	// the introduced ids un-wedges it: a pre-existing dangling member is
	// carried through untouched (still dangling, still reachable via
	// RepairDanglingCoreTeamMembers below), while a genuinely new bad id is
	// still rejected exactly as before.
	if rw.req.CoreTeam != nil {
		newTeam := deduplicateStrings(*rw.req.CoreTeam)
		existingMembers := make(map[string]struct{}, len(rw.ws.CoreTeam))
		for _, memberID := range rw.ws.CoreTeam {
			existingMembers[memberID] = struct{}{}
		}
		var introduced []string
		for _, memberID := range newTeam {
			if _, alreadyMember := existingMembers[memberID]; !alreadyMember {
				introduced = append(introduced, memberID)
			}
		}
		if vErr := validateCoreTeamMembers(rw.a.agentLoop.GetConfig(), introduced); vErr != nil {
			jsonErr(rw.w, http.StatusBadRequest, vErr.Error())
			return true
		}
	}
	return false
}

func (rw *restAPIHandleWorkspacePut) prepareDelegation(team []string) bool {
	candidateTeam := workspace.TeamSet(team, nil)
	if rw.req.Delegation != nil {
		wire := make([]gen.WorkspaceDelegationEdge, 0, len(*rw.req.Delegation))
		for _, edge := range *rw.req.Delegation {
			var modes *[]gen.WorkspaceDelegationEdgeModes
			if edge.Modes != nil {
				converted := make([]gen.WorkspaceDelegationEdgeModes, len(*edge.Modes))
				for i, mode := range *edge.Modes {
					converted[i] = gen.WorkspaceDelegationEdgeModes(mode)
				}
				modes = &converted
			}
			wire = append(wire, gen.WorkspaceDelegationEdge{FromAgent: edge.FromAgent, ToAgent: edge.ToAgent, Modes: modes, Depth: edge.Depth})
		}
		edges, message := buildWorkspaceDelegationEdges(wire, candidateTeam, delegationDepthCeiling(rw.a.agentLoop.GetConfig()))
		if message != "" {
			jsonErr(rw.w, http.StatusBadRequest, message)
			return true
		}
		// session-core FR-014/015/016 (founder ruling 2026-10-10): every agent
		// added to a workspace gets its ordinary self-edge, whichever client
		// sent the request. An explicit complete graph (the Team tab's "Add
		// agent" save) replaces the stored graph verbatim, so the server adds
		// the self-edge of each member THIS request introduces. A continuing
		// member's self-line the graph omits is NOT restored (deletion is
		// authoritative), and the operator exclusion data still applies.
		cfg := rw.a.agentLoop.GetConfig()
		introduced := make([]string, 0, len(team))
		existingMembers := workspace.TeamSet(rw.ws.CoreTeam, nil)
		for _, id := range team {
			if !existingMembers[id] {
				introduced = append(introduced, id)
			}
		}
		edges = append(edges, workspace.SelfEdgeSeedRows(introduced, edges, cfg.SelfEdgeExcludeAgentIDSet(), delegationDepthCeiling(cfg))...)
		rw.delegation = edges
	} else {
		for _, edge := range rw.state.Delegation {
			if candidateTeam[edge.FromAgent] && candidateTeam[edge.ToAgent] {
				rw.delegation = append(rw.delegation, edge)
			}
		}
		existingTeam := workspace.TeamSet(rw.state.Workspace.CoreTeam, nil)
		seeded := seedEdgesForTeam(defaultWorkspaceDelegationEdges(rw.a.agentLoop.GetConfig()), team)
		for _, edge := range seeded {
			if existingTeam[edge.FromAgent] && existingTeam[edge.ToAgent] {
				continue
			}
			duplicate := false
			for _, current := range rw.delegation {
				if current.FromAgent == edge.FromAgent && current.ToAgent == edge.ToAgent {
					duplicate = true
					break
				}
			}
			if !duplicate {
				rw.delegation = append(rw.delegation, edge)
			}
		}
	}
	rw.delegationChanged = !slices.EqualFunc(rw.state.Delegation, rw.delegation, func(a, b storedDelegationEdge) bool {
		return a.FromAgent == b.FromAgent && a.ToAgent == b.ToAgent && slices.Equal(a.Modes, b.Modes) && ((a.Depth == nil && b.Depth == nil) || (a.Depth != nil && b.Depth != nil && *a.Depth == *b.Depth))
	})
	return false
}

// applyUpdate applies workspace fields and reconciles member configurations in memory.
func (rw *restAPIHandleWorkspacePut) applyUpdate() bool {
	// FR-1.9: no access gate — owner is attribution only.

	// Apply partial update (merge semantics) — track whether anything changed.
	rw.changed = false
	if rw.req.Name != nil && *rw.req.Name != rw.ws.Name {
		rw.ws.Name = *rw.req.Name
		rw.changed = true
		rw.changedFields = append(rw.changedFields, "name")
	}
	if rw.req.Description != nil && *rw.req.Description != rw.ws.Description {
		rw.ws.Description = *rw.req.Description
		rw.changed = true
		rw.changedFields = append(rw.changedFields, "description")
	}
	if rw.req.CoreTeam != nil {
		deduped := deduplicateStrings(*rw.req.CoreTeam)
		if !slices.Equal(deduped, rw.ws.CoreTeam) {
			rw.ws.CoreTeam = deduped
			rw.changed = true
			rw.changedFields = append(rw.changedFields, "core_team")
		}
	}
	if rw.req.Status != nil && string(*rw.req.Status) != rw.ws.Status {
		rw.ws.Status = string(*rw.req.Status)
		rw.changed = true
		rw.changedFields = append(rw.changedFields, "status")
	}
	if rw.req.Pinned != nil && *rw.req.Pinned != rw.ws.Pinned {
		rw.ws.Pinned = *rw.req.Pinned
		rw.changed = true
		rw.changedFields = append(rw.changedFields, "pinned")
	}
	if rw.req.PinOrder != nil && *rw.req.PinOrder != rw.ws.PinOrder {
		rw.ws.PinOrder = *rw.req.PinOrder
		rw.changed = true
		rw.changedFields = append(rw.changedFields, "pin_order")
	}

	// FR-022: merge incoming member_configs (when present) and GC stale entries
	// (agents removed from CoreTeam) so the stored map stays consistent.
	rw.coreTeamChanged = rw.req.CoreTeam != nil
	if rw.mcPresent {
		rw.changedFields = append(rw.changedFields, "member_configs")
		if rw.ws.MemberConfigs == nil {
			rw.ws.MemberConfigs = make(map[string]workspace.MemberConfig)
		}
		for agentID, mc := range rw.incomingMC {
			// The stored-vs-incoming rule (ADR-hide-from-sidebar addendum
			// 2026-10-11, "hiding is only hiding") lives in pkg/workspace so
			// every writer shares it; the wire entry's pointer fields are the
			// tri-state that says which fields the request carried.
			stored, exists := rw.ws.MemberConfigs[agentID]
			mc = workspace.MergeMemberConfig(stored, exists, incomingMemberConfig(mc, (*rw.req.MemberConfigs)[agentID]))
			rw.ws.MemberConfigs[agentID] = mc
		}
		// GC: drop entries for agents no longer on the effective team. No
		// session is released here (session-core U1, FR-003): a main is a
		// RETAINED identity — removing a member hides it and refuses new
		// membership-based work, but the stored main stays until normal
		// retention, so that re-adding the same pair reveals the same id
		// rather than minting a replacement.
		pruned, removed := workspace.GCMemberConfigs(rw.ws.CoreTeam, rw.ws.MemberConfigs)
		if len(removed) > 0 {
			logsafeInfo("rest: workspace PUT: GC member_configs", "workspace_id", rw.id, "removed", removed)
		}
		rw.ws.MemberConfigs = pruned
		rw.changed = true
	} else if rw.coreTeamChanged {
		// FIX-4a: core_team changed without member_configs — GC stale member_config
		// entries whose agent is no longer on the new team. Their mains are
		// retained, not released (see the note above).
		if rw.ws.MemberConfigs != nil {
			pruned, removed := workspace.GCMemberConfigs(rw.ws.CoreTeam, rw.ws.MemberConfigs)
			if len(removed) > 0 {
				logsafeInfo("rest: workspace PUT: core_team shrink GC member_configs",
					"workspace_id", rw.id, "removed", removed)
				rw.ws.MemberConfigs = pruned
			}
		}
	}
	return false
}

// refuseDefaultArchive refuses archiving the default workspace (mirrors the
// delete-protection guard). It runs BEFORE prepareWorkspacePutMembers so the
// 409 leaves plans, delegation and the record untouched.
func (rw *restAPIHandleWorkspacePut) refuseDefaultArchive() bool {
	if rw.ws.IsDefault && rw.req.Status != nil && *rw.req.Status == gen.WorkspaceUpdateRequestStatusArchived {
		jsonErr(rw.w, http.StatusConflict, "cannot archive the default workspace")
		return true
	}
	return false
}

// refuseBuiltinRemoval is the D8 stage, run BEFORE prepareWorkspacePutMembers
// so a refusal precedes every side effect (founder ruling 2026-10-11). The
// rule, its message and its wire code live in pkg/workspace
// (RefuseBuiltinRemoval) and are enforced identically by the update_workspace
// tool (S1/S6, gate round 1).
func (rw *restAPIHandleWorkspacePut) refuseBuiltinRemoval() bool {
	if !rw.ws.IsDefault || rw.req.CoreTeam == nil {
		return false
	}
	cfg := rw.a.agentLoop.GetConfig()
	configuredIDs := make([]string, 0, len(cfg.Agents.List))
	for i := range cfg.Agents.List {
		configuredIDs = append(configuredIDs, cfg.Agents.List[i].ID)
	}
	if err := workspace.RefuseBuiltinRemoval(rw.ws.IsDefault, rw.ws.CoreTeam,
		deduplicateStrings(*rw.req.CoreTeam), configuredIDs); err != nil {
		jsonErrCode(rw.w, http.StatusConflict, workspace.BuiltinRemovalMessage, workspace.BuiltinRemovalCode)
		return true
	}
	return false
}

// incomingMemberConfig pairs the converted config with which wire fields the
// request carried (pointer fields are absent when nil).
func incomingMemberConfig(mc workspace.MemberConfig, wire gen.WorkspaceMemberConfig) workspace.IncomingMemberConfig {
	return workspace.IncomingMemberConfig{
		Config:           mc,
		HiddenPresent:    wire.HiddenFromSidebar != nil,
		HeartbeatPresent: wire.Heartbeat != nil,
	}
}

// persistAndRespond persists a changed workspace, reconciles schedules, audits, and responds.
func (rw *restAPIHandleWorkspacePut) persistAndRespond() {
	// No-op: nothing changed — return current state without writing.
	if !rw.changed && !rw.delegationChanged {
		jsonOK(rw.w, workspaceToWireFrom(rw.a.homePath, rw.ws, countTasksForWorkspace(rw.a.homePath, rw.id), workspacePutGraph(rw), rw.a.mainSessionAddress))
		return
	}

	// Both revisions can be derived before writing from validated typed data.
	// Refuse a derivation error before commit; never fabricate a saved revision.
	savedRevision, revisionErr := workspace.RevisionForState(rw.ws, rw.state.Delegation)
	if revisionErr != nil {
		logsafeError("rest: workspace revision", "id", rw.id, "error", revisionErr)
		rw.writeWorkspaceSaveFailure(rw.state.Revision, false, "revision", "The workspace changes could not be prepared; read the workspace before retrying.", nil)
		return
	}
	// Saving an empty graph removes its file; read-back represents it as nil.
	// The partial-save envelope must describe that persisted representation.
	persistedDelegation := rw.delegation
	if len(persistedDelegation) == 0 {
		persistedDelegation = nil
	}
	completeRevision, revisionErr := workspace.RevisionForState(rw.ws, persistedDelegation)
	if revisionErr != nil {
		logsafeError("rest: workspace graph revision", "id", rw.id, "error", revisionErr)
		rw.writeWorkspaceSaveFailure(rw.state.Revision, false, "revision", "The workspace changes could not be prepared; read the workspace before retrying.", nil)
		return
	}
	rw.ws.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	saved, roomErr := rw.persistWorkspaceAndRooms()
	if !saved {
		rw.writeWorkspaceSaveFailure(rw.state.Revision, false, "workspace", "The workspace changes were not saved; read the workspace before retrying.", nil)
		return
	}
	// Independent effects must follow the saved roster even when the rooms
	// could not synchronize. In particular a removed member stops scheduling.
	rw.reconcileSavedWorkspace()
	if rw.delegationChanged {
		if err := workspaceSaveDelegationFn(rw.a.homePath, rw.id, rw.delegation); err != nil {
			logsafeError("rest: update workspace: delegation write", "id", rw.id, "error", err)
			stage := "delegation"
			message := "workspace fields were saved, but the delegation graph could not be saved; read the workspace again before retrying"
			if roomErr != nil {
				stage = "delegation_and_room_sync"
				message = "Workspace fields were saved, but the delegation graph and groups could not be updated; read the workspace and groups again before retrying."
			}
			rw.writeWorkspaceSaveFailure(savedRevision, true, stage, message, rw.changedFields)
			return
		}
		rw.changedFields = append(rw.changedFields, "delegation")
		savedRevision = completeRevision
	}
	if roomErr != nil {
		rw.writeWorkspaceSaveFailure(savedRevision, true, "room_sync", "The workspace changes were saved, but its groups or pending-request labels could not be updated. Read the workspace and groups again after storage recovers before retrying.", rw.changedFields)
		return
	}
	wire := workspaceToWireFrom(rw.a.homePath, rw.ws, countTasksForWorkspace(rw.a.homePath, rw.id), workspacePutGraph(rw), rw.a.mainSessionAddress)
	wire.ChangedFields = &rw.changedFields
	jsonOK(rw.w, wire)
}

// restAPIHandleWorkspaceDelete carries the shared state of handleWorkspaceDelete across its stages.
type restAPIHandleWorkspaceDelete struct {
	a                  *restAPI
	w                  http.ResponseWriter
	r                  *http.Request
	id                 string
	ws                 storedWorkspace
	actor              string
	mediaCascadeFailed bool
	dirRemoveFailed    bool
	placesRemoveFailed bool // installed programs or document cache left behind
	installRunning     bool // the reason: an installation is running there
	mainsReleaseFailed bool
	loginsRemoveFailed bool
	previewStopWarning string
	// expectedRevision is the combined revision an import's Undo expects
	// (B6 D6-11); "" for every ordinary delete. checkBeforeRemoval compares
	// it inside removeRecord's LockID hold.
	expectedRevision string
	// guardErr is why removeRecord refused an import's Undo inside its hold
	// (errors.Is omnpkg.ErrChangedSinceApproval under a person-undo guard);
	// nothing was removed when it is set.
	guardErr error
}

func (a *restAPI) handleWorkspaceDelete(w http.ResponseWriter, r *http.Request, id string) {
	rd := &restAPIHandleWorkspaceDelete{a: a, w: w, r: r, id: id}

	if rd.removeRecord(nil) {
		return
	}

	rd.releaseRuntimeResources()

	rd.removeBrowserAndStores()

	rd.removeMediaAndDirectory()

	rd.auditAndRespond()
}

// removeRecord validates and removes the workspace record after completing hard cascades under its lock.
func (rd *restAPIHandleWorkspaceDelete) removeRecord(guard *omnpkg.UndoGuard) bool {
	if err := validateEntityID(rd.id); err != nil {
		jsonErr(rd.w, http.StatusBadRequest, "invalid workspace ID")
		return true
	}

	// The per-ID lock guards ONLY the
	// authoritative delete — load/validate, the two HARD cascade steps that
	// must complete (or abort the whole delete) before the workspace file is
	// removed, and the file removal itself — so a racing kickoff consume
	// cannot read the workspace after this delete has removed it
	// (readWorkspaceFile then fails and consumeWorkspaceSetupKickoff correctly
	// rejects it), and so a racing PUT/delegation-PUT cannot write back a
	// stale copy after this delete removes the file. It is released
	// IMMEDIATELY after the workspace file is gone via explicit unlock() calls
	// at every exit from this section (no defer) — the remaining BEST-EFFORT
	// cascade (cron jobs, heartbeat sessions, mailboxes, the
	// workspace directory RemoveAll) never touches workspaces/{id}.json, so it
	// does not need to serialize against it; running it after unlock avoids
	// holding the lock across a potentially multi-second directory RemoveAll
	// plus config/credential rewrites, which could otherwise block a
	// shard-colliding kickoff's WS readLoop for no correctness benefit.
	unlock := workspaceDeleteLockFn(rd.id)

	state, err := workspace.CheckRevisionLocked(rd.a.homePath, rd.id, rd.r.URL.Query().Get("revision"))
	if err != nil {
		unlock()
		switch {
		case errors.Is(err, workspace.ErrInvalidRevision):
			jsonErr(rd.w, http.StatusBadRequest, err.Error())
		case errors.Is(err, workspace.ErrRevisionConflict):
			jsonErr(rd.w, http.StatusConflict, err.Error())
		default:
			jsonErr(rd.w, http.StatusNotFound, "workspace not found")
		}
		return true
	}
	rd.ws = state.Workspace

	// FR-1.9: no access gate — owner is attribution only.

	// Default workspace cannot be deleted (FR-1.6 delete-protection retained).
	if err := workspace.RefuseDefaultDeletion(rd.ws.IsDefault); err != nil {
		unlock()
		jsonErr(rd.w, http.StatusConflict, err.Error())
		return true
	}

	// An import's Undo (base U2h, I41): the person-undo guard, or the
	// expected combined revision, is checked inside this hold, after the
	// revision check and before the first destructive step. A refusal
	// removes nothing. Ordinary deletes pass nil and set no revision.
	if err := rd.checkBeforeRemoval(guard); err != nil {
		unlock()
		rd.guardErr = err
		jsonErr(rd.w, http.StatusConflict, "workspace changed since the undo was approved")
		return true
	}

	// HARD cascade step (gates the delete — must stay under the lock, before
	// the workspace file is removed): a task-scan failure aborts the whole
	// delete with 500.
	if err := deleteWorkspaceTasksFn(rd.a.homePath, rd.id); err != nil {
		unlock()
		logsafeError("rest: delete workspace: cascade tasks", "id", rd.id, "error", err)
		jsonErr(rd.w, http.StatusInternalServerError, "failed to scan tasks for cascade delete")
		return true
	}

	// HARD cascade step (gates the delete — must stay under the lock, before
	// the workspace file is removed): ADR-029 FR-025/MAJ-005 — disable and
	// unbind all channel instances bound to this workspace BEFORE removing the
	// workspace file. If this config write fails the delete aborts with 500,
	// leaving the workspace + bindings fully consistent (no orphan). Ordering
	// guarantee: config unbind → workspace file delete.
	if _, err := unbindWorkspaceChannelsFn(rd.a, rd.id); err != nil {
		unlock()
		logsafeError("rest: delete workspace: cascade channel unbind", "id", rd.id, "error_type", fmt.Sprintf("%T", err))
		if writeRequestRefusal(rd.w, err) {
			return true
		}
		jsonErr(rd.w, http.StatusInternalServerError, "failed to unbind channel instances for workspace")
		return true
	}

	// The authoritative delete: remove the workspace JSON file. Still under
	// the lock — this is the write the lock exists to serialize.
	// RemoveLocked takes the record's sidecar lock (the lock every writer of
	// the record takes) and removes the sidecar with the record.
	path := filepath.Join(rd.a.homePath, "workspaces", rd.id+".json")
	if err := removeWorkspaceRecordFn(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		unlock()
		logsafeError("rest: delete workspace: remove file", "id", rd.id, "error", err)
		jsonErr(rd.w, http.StatusInternalServerError, "internal server error")
		return true
	}

	// The workspace file is gone — release the lock now. Everything below is
	// best-effort cascade cleanup that does not touch workspaces/{id}.json.
	unlock()
	return false
}

// releaseRuntimeResources releases heartbeat jobs, sessions, and mailboxes after the record is gone.
func (rd *restAPIHandleWorkspaceDelete) releaseRuntimeResources() {
	if rd.a.devServers != nil {
		if err := rd.a.devServers.StopWorkspace(rd.id); err != nil {
			rd.previewStopWarning = "a development preview may still be running. End it on the computer running Omnipus."
			if errors.Is(err, sandbox.ErrDevServerStillRunning) {
				rd.previewStopWarning = "a development preview is still running. End it on the computer running Omnipus."
			}
			logsafeWarn("workspace delete: preview stop not confirmed", "workspace_id", rd.id, "error", err)
		}
	}

	// Best-effort cascade (order preserved from before this restructure):
	// (1) heartbeat cron jobs → (2) heartbeat sessions →
	// (3) mailboxes → (4) workspace directory. Milestones (formerly step 3)
	// were removed (ADR-049 D1) — tasks now carry workspace-scoped tags
	// instead, which need no per-workspace cascade cleanup.
	// FR-023/US-9: release all heartbeat cron jobs owned by this workspace.
	// Best-effort (logged on failure).
	if cs := rd.a.cronService.Load(); cs != nil {
		releaseHeartbeatJobsForWorkspace(cs, rd.id)
	}

	// FR-023 + session-core U1: release the standing MAIN sessions this
	// workspace's pairs owned. A main lives in the SHARED session store (NOT
	// under the workspace directory), so RemoveAll of the workspace dir does
	// not remove it. Best-effort per session.
	rd.mainsReleaseFailed = !releaseMainSessionsForWorkspace(rd.a.agentLoop, rd.ws)

	// M11: remove every mailbox (config.mailboxes entry + stored credential)
	// bound to this workspace. Best-effort (logged on failure, never aborts
	// the delete) — see removeMailboxesForWorkspace's doc comment.
	removeMailboxesForWorkspace(rd.a, rd.id)
}

// removeBrowserAndStores removes the browser profile and workspace-scoped mount and delegation stores.
func (rd *restAPIHandleWorkspaceDelete) removeBrowserAndStores() {
	// FR-026 + FR-043a + SC-017: the deleted workspace's BROWSER.
	//
	// This is the one and only place a browser profile directory is removed.
	// A workspace's profile holds its live logins — session cookies for
	// whatever its agents signed into — so a departed client's data must
	// actually depart, and equally must NOT depart on any of the four events
	// that merely pause a workspace (idle close, eviction, roster change,
	// reload). Those keep the profile precisely so the workspace is still
	// logged in when it comes back.
	//
	// ORDER IS THE WHOLE THING (SC-017): Close(key) must RETURN before
	// DeleteProfile(key) runs. Chrome writes its cookie jar and Local Storage
	// on the way down; deleting the directory out from under a live process
	// races those writes, and DeleteProfile refuses outright while the key is
	// still live rather than trusting the caller to have got it right.
	// One Close + one DeleteProfile is not enough, and the single-shot version
	// reported success in the case where it was not — see
	// deleteWorkspaceBrowserProfile.
	if pool := browserPoolFor(rd.a); pool != nil {
		if key, kerr := browser.ParseBrowsingKeyString("ws:" + rd.id); kerr == nil {
			if derr := deleteWorkspaceBrowserProfile(pool, key); derr != nil {
				logsafeWarn("rest: delete workspace: cascade browser profile", "id", rd.id, "error", derr)
			}
		} else {
			// Never silent: an unusable key means the profile directory this
			// workspace's logins live in is not addressable, so nothing below
			// removes it and the data outlives the workspace.
			logsafeWarn("rest: delete workspace: cascade browser profile: unusable browsing key — "+
				"the workspace's browser profile is NOT removed",
				"id", rd.id, "error", kerr)
		}
	} else {
		// The pool is nil only before the browser wiring exists — the agent
		// loop is absent, or the registration pass has not built the pool
		// yet. It is built whatever the browser switch says, so a nil pool
		// here is never a switched-off gateway. A profile directory written
		// by an earlier boot is still on disk, with the workspace's live
		// logins in it, and this delete does not reach it. Say so rather
		// than letting the absence of a pool read as the absence of a
		// profile.
		logsafeWarn("rest: delete workspace: no browser pool on this gateway — a browser profile left on "+
			"disk by an earlier boot is NOT removed by this delete",
			"id", rd.id)
	}

	// Remove the workspace's mount record. Mounts live in
	// entities/mounts/<id>.json (out of a sandboxed child's reach — see
	// pkg/workspace/mountstore.go), NOT under the workspace directory, so the
	// RemoveAll below does not reach them. This removes only the record of the
	// grants; the operator's real folders are never touched (FR-8.6).
	// Best-effort, and it runs AFTER unlock() above because DeleteMountStore
	// takes LockID itself and that pool is not reentrant.
	if err := workspace.DeleteMountStore(rd.a.homePath, rd.id); err != nil {
		logsafeWarn("rest: delete workspace: cascade mount store", "id", rd.id, "error", err)
	}

	// Remove the workspace's delegation record, for the same reason and with
	// the same lifecycle as the mount store above: it lives in
	// entities/delegation/<id>.json (see pkg/workspace/delegationstore.go), NOT
	// under the workspace directory, so the RemoveAll below never reaches it.
	// Leaving it behind would strand an authorization record for a workspace
	// that no longer exists — and would silently re-authorize the graph if the
	// id were ever reused. Best-effort, and after unlock() because
	// DeleteDelegationStore takes LockID itself and that pool is not reentrant.
	if err := workspace.DeleteDelegationStore(rd.a.homePath, rd.id); err != nil {
		logsafeWarn("rest: delete workspace: cascade delegation store", "id", rd.id, "error", err)
	}

	// The website logins agents kept for this workspace go with it.
	if err := systools.RemoveWebsiteLogins(rd.a.credStore, rd.id, ""); err != nil {
		rd.loginsRemoveFailed = true
		logsafeError("rest: delete workspace: saved website logins", "id", rd.id, "error", err)
	}
}

// removeMediaAndDirectory cascades media deletion and removes the workspace directory while recording partial failures.
func (rd *restAPIHandleWorkspaceDelete) removeMediaAndDirectory() {
	// Best-effort: remove the per-workspace directory. This now holds more than
	// AGENT.md and the shared memory room: its work/ subdirectory is also the
	// SHARED project-work directory every CoreTeam member (native or
	// subagent_3p) actually runs in (pkg/workspace.FindForAgent-driven
	// filesystem re-rooting, agent loop's runTurn / external_dispatch.go's
	// runExternalCLISubTurn) — so this delete also destroys any working files
	// those agents wrote there. That is the correct, expected semantic (a
	// deleted workspace deletes its own shared working tree) — this comment
	// update only makes the blast radius explicit; the JSON removal above
	// remains the authoritative delete, and a stale directory left behind on
	// a RemoveAll failure is not fatal. Runs unlocked (see restructure note
	// above) — it is best-effort and never touches workspaces/{id}.json.
	//
	// FR-009: cascade-delete the workspace's media library BEFORE the
	// directory wipe so the library's CascadeDelete API can emit the
	// media.cascade_delete audit event with the full deleted-entry summary
	// (media_ids, filenames, bytes_freed). The actor is the authenticated
	// principal that triggered DELETE — empty string when no principal is
	// resolved (e.g. unauthenticated dev-mode bypass) — sourced from the
	// same r.Context() lookup the sibling media-delete handler
	// (rest_workspace_media.go's handleWorkspaceMediaDelete) already uses,
	// rather than a hardcoded "" that made every bulk cascade-delete
	// unattributable regardless of who was actually authenticated. The hook
	// opens a fresh library instance because the original lib (if any) was
	// held by the request scope, not the delete handler's scope.
	if rd.actor == "" {
		rd.actor = rd.a.callerIdentity(rd.r).Username
	}
	rd.mediaCascadeFailed = false
	if hookErr := workspace.WorkspaceDeleteHook(rd.a.homePath, rd.id, rd.actor, rd.a.auditor); hookErr != nil {
		if errors.Is(hookErr, workspace.ErrCascadeStraggler) {
			// Re-review FIX 2: library.CascadeDelete's two-phase commit only
			// returns a non-nil error together with a fully-populated
			// deleted/bytesFreed summary when the manifest was already
			// committed and the sole remaining failure is a final on-disk
			// unlink of an already-quarantined file. WorkspaceDeleteHook
			// (pkg/workspace/media_delete.go) detects exactly that and wraps
			// it in workspace.ErrCascadeStraggler. Every quarantine path
			// lives under wsDir/media/, and the unconditional
			// os.RemoveAll(wsDir) below always cleans it up moments later
			// regardless of this branch — so it must NOT be reported to the
			// client as a failed delete (that used to 500 a delete that
			// fully succeeded). Logged at Warn for operator visibility only;
			// the media.cascade_delete audit event WorkspaceDeleteHook
			// already emitted still records Decision=error for this moment
			// in time (see logCascadeAuditEvent's doc).
			logger.WarnCF("rest", "delete workspace: media cascade-delete straggler (self-healed by directory wipe)",
				map[string]any{"id": rd.id, "actor": rd.actor, "error": hookErr.Error()})
		} else {
			rd.mediaCascadeFailed = true
			// Re-review FIX 1: was a bare slog.Error, invisible on a
			// backgrounded gateway (slog.SetDefault is never called anywhere
			// in this repo). Route through pkg/logger instead.
			logger.ErrorCF("rest", "delete workspace: media cascade-delete",
				map[string]any{"id": rd.id, "actor": rd.actor, "error": hookErr.Error()})
		}
	}

	// The directory wipe below runs UNCONDITIONALLY even when the cascade
	// above failed. This is safe, not merely convenient: CascadeDelete's own
	// atomicity (library.CascadeDelete's doc) means a mid-cascade failure
	// rolls back the in-memory manifest AND best-effort-restores any
	// already-quarantined files back to their original names; even in the
	// worst case where that best-effort restore itself also fails and
	// leaves stray quarantine files behind, those files are still inside
	// wsDir/media/, which this RemoveAll deletes wholesale regardless of
	// the library's internal bookkeeping. There is no code path where a
	// cascade failure leaves workspace media bytes OUTSIDE wsDir, so
	// proceeding here cannot orphan a file onto disk — skipping RemoveAll
	// on cascade failure would only leave MORE behind, not less. The real
	// gap a failed cascade used to leave was an audit one (a cascade that
	// failed before deleting anything produced zero audit trail), which
	// WorkspaceDeleteHook now closes by always emitting a
	// media.cascade_delete event (DecisionError on failure) regardless of
	// how many entries were actually removed.
	wsDir := workspace.WorkspaceDir(rd.a.homePath, rd.id)
	// FIX 3: RemoveAll's own failure (e.g. EBUSY/permission on
	// workspaces/<id>/work/, which a live agent turn may still be writing
	// to) used to only reach a slog.Warn — the response gate below checked
	// solely mediaCascadeFailed, so a real leftover-directory failure was
	// still reported to the caller as a 204 "fully deleted" while wsDir was
	// still (partially) on disk. dirRemoveFailed threads that outcome into
	// the same gate, alongside — not merged into — mediaCascadeFailed, so
	// the existing straggler-vs-hard-cascade-failure distinction above is
	// unaffected: this only tracks whether the directory wipe itself, run
	// unconditionally regardless of that distinction, actually succeeded.
	rd.dirRemoveFailed = false
	if err := removeAllFn(wsDir); err != nil {
		rd.dirRemoveFailed = true
		logsafeWarn("rest: delete workspace: cascade dir", "id", rd.id, "dir", wsDir, "error", err)
	}
	rd.removeProgramsAndCache()
}

// removeProgramsAndCache removes the installed programs and document caches of
// all work folders of the workspace. They live beside the workspace folder in
// the data folder, so the wipe above does not reach them.
func (rd *restAPIHandleWorkspaceDelete) removeProgramsAndCache() {
	rd.placesRemoveFailed, rd.installRunning = false, false
	if err := environmentsetup.RemoveWorkdirPlaces(rd.a.homePath, environmentsetup.WorkspaceKey(rd.id)); err != nil {
		rd.placesRemoveFailed, rd.installRunning = true, errors.Is(err, environmentsetup.ErrInstallRunning)
		logsafeWarn("rest: delete workspace: installed programs and document cache", "id", rd.id, "error", err)
	}
}

// auditAndRespond audits the deletion outcome and reports any partial cleanup failure.
func (rd *restAPIHandleWorkspaceDelete) auditAndRespond() {
	if rd.a.auditor != nil {
		if err := rd.a.auditor.Log(
			&audit.Entry{
				Event:    "workspace.delete",
				Decision: audit.DecisionAllow,
				Details: map[string]any{
					"id":                   rd.id,
					"actor":                rd.actor,
					"media_cascade_failed": rd.mediaCascadeFailed,
					"dir_remove_failed":    rd.dirRemoveFailed,
					"places_remove_failed": rd.placesRemoveFailed,
					"mains_release_failed": rd.mainsReleaseFailed,
					"logins_remove_failed": rd.loginsRemoveFailed,
				},
			},
		); err != nil {
			logsafeWarn("audit write failed", "event", "workspace.delete", "id", rd.id, "error", err)
		}
	}

	// The workspace record itself IS gone at this point (the authoritative
	// delete happened earlier, under the lock, and already released it) —
	// a 404/409 here would misrepresent that. But a failed media cascade OR
	// a failed directory wipe is a genuine partial failure the caller must
	// be able to see, not a blank 204 implying total success (FIX-4: a
	// silent 204 here is exactly what let every media-cascade failure go
	// unnoticed; FIX 3 closes the same gap for a RemoveAll failure, which
	// used to bypass this gate entirely). 500 is consistent with the two
	// HARD cascade steps earlier in this same handler (task scan, channel
	// unbind), which already return this status for cascade failures on
	// this endpoint. The caller can confirm the workspace itself is gone
	// via a follow-up GET (404) and inspect whatever survives on disk /
	// in the media library via GET /workspaces/{id}/media.
	if rd.mediaCascadeFailed || rd.dirRemoveFailed || rd.mainsReleaseFailed || rd.placesRemoveFailed || rd.loginsRemoveFailed {
		msg := "workspace deleted, but media library cleanup failed; see server logs"
		stage := "remove_media"
		placesReason := ""
		if rd.installRunning {
			placesReason = " because an installation is still running for this workspace"
		}
		switch {
		case rd.mainsReleaseFailed:
			// A main chat that could not be removed is orphaned: the eligibility
			// gate hides it and nothing else can delete it. Name it first.
			msg = "workspace deleted, but one or more of its main chats could not be removed; see server logs"
			stage = "remove_main_chats"
		case rd.loginsRemoveFailed:
			// Name the passwords before leftover files.
			msg = "workspace deleted, but the website logins saved for it could not be deleted; see server logs"
			stage = "remove_website_logins"
		case rd.mediaCascadeFailed && rd.dirRemoveFailed:
			msg = "workspace deleted, but media library cleanup and on-disk directory removal both failed; see server logs"
			stage = "remove_media_and_directory"
		case rd.dirRemoveFailed:
			msg = "workspace record deleted, but the on-disk workspace directory could not be fully removed; see server logs"
			stage = "remove_directory"
		case !rd.mediaCascadeFailed:
			msg = "workspace deleted, but its installed programs or document cache could not be fully removed" + placesReason + "; see server logs"
			stage = "remove_installed_programs"
		}
		if rd.placesRemoveFailed && stage != "remove_installed_programs" {
			msg += ". Its installed programs or document cache could not be fully removed either" + placesReason
		}
		if rd.previewStopWarning != "" {
			msg += "; " + rd.previewStopWarning
		}
		writeJSON(rd.w, http.StatusInternalServerError, gen.ConfigurationMutationState{
			PersistenceStatus: gen.ConfigurationMutationStatePersistenceStatusPartial,
			ActivationStatus:  gen.ConfigurationMutationStateActivationStatusNotAttempted,
			Revision:          workspace.EmptyRevision(),
			ChangedFields:     []string{"workspace"},
			ErrorStage:        &stage,
			Message:           &msg,
		})
		return
	}
	var message *string
	if rd.previewStopWarning != "" {
		msg := "Workspace deleted, but " + rd.previewStopWarning
		message = &msg
	}
	writeJSON(rd.w, http.StatusOK, gen.ConfigurationMutationState{
		Message:           message,
		PersistenceStatus: gen.ConfigurationMutationStatePersistenceStatusComplete,
		ActivationStatus:  gen.ConfigurationMutationStateActivationStatusActive,
		Revision:          workspace.EmptyRevision(),
		ChangedFields:     []string{"workspace"},
	})
}

// releaseMainSessionsForWorkspace deletes the main session of every pair that
// owned one in ws — its eligible team members, plus Admin when ws is the
// default workspace. This is the workspace-DELETE cascade's session half
// (session-core U1 replaced the heartbeat-session release that used to live
// here): a main lives in the SHARED session store, never under the workspace
// directory, so removing the workspace directory does not remove it. Best-effort
// per session: a failure is logged and skipped so one bad identity does not
// block the rest of the delete, and the function returns false so the caller can
// report the partial cleanup instead of answering plain success.
//
// Membership REMOVAL does not do this (FR-003 retains the identity so a re-add
// reveals the same id) — only deleting the workspace itself does.
func releaseMainSessionsForWorkspace(al mainSessionAccessor, ws storedWorkspace) (complete bool) {
	store := al.GetSessionStore()
	if store == nil {
		return true
	}
	// Final-gate M7: every main that names this workspace goes, found by scanning
	// the store for the workspace's main-id prefix - not only the pairs the team
	// lists TODAY. A member removed earlier keeps its identity (FR-003) and would
	// otherwise outlive the workspace as an unlisted orphan.
	metas, err := store.ListSessions()
	if err != nil {
		logsafeWarn("workspace delete: could not list sessions to release the workspace's mains",
			"workspace_id", ws.ID, "error", err)
		return false
	}
	complete = true
	for _, m := range metas {
		if m == nil {
			continue
		}
		if !mainSessionOfWorkspace(m.ID, ws.ID) {
			continue
		}
		if err := store.DeleteSession(m.ID); err != nil {
			logsafeWarn("workspace delete: failed to delete main session",
				"workspace_id", ws.ID, "session_id", m.ID, "error", err)
			complete = false
		}
	}
	return complete
}

// deduplicateStrings removes duplicate strings (case-sensitive) while preserving
// order. Empty strings are dropped.
func deduplicateStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, dup := seen[s]; !dup {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

// unbindChannelInstancesForWorkspace is the one hard channel-cleanup path for
// HTTP and tool workspace deletion, called BEFORE workspace removal (ADR-029
// FR-025/MAJ-005). It clears BOTH WorkspaceID and Identity and sets Enabled=false.
// Returns sorted IDs whose cleanup was persisted. A refresh error returns those
// IDs with the error: the saved channel changes must not be reported as undone.
// With no bound instances this is a no-op, including no config-file write.
func unbindChannelInstancesForWorkspace(a *restAPI, workspaceID string) ([]string, error) {
	cfg := a.agentLoop.GetConfig()
	// Identify bound instances.
	var boundKeys []string
	for key, inst := range cfg.Channels {
		if channelBoundToWorkspace(inst, workspaceID) {
			boundKeys = append(boundKeys, key)
		}
	}
	if len(boundKeys) == 0 {
		return nil, nil // nothing to do
	}
	sort.Strings(boundKeys) // deterministic order for logging and tool reporting
	var changedKeys []string
	err := a.safeUpdateConfigJSON(func(m map[string]any) error {
		channels, _ := m["channels"].(map[string]any)
		if channels == nil {
			// No channels section in raw JSON — nothing to unbind.
			return nil
		}
		for _, key := range boundKeys {
			ch, _ := channels[key].(map[string]any)
			if ch == nil {
				ch = map[string]any{}
			}
			// Clear workspace binding and identity; disable the instance.
			delete(ch, "workspace_id")
			delete(ch, "identity")
			ch["enabled"] = false
			channels[key] = ch
			changedKeys = append(changedKeys, key)
		}
		m["channels"] = channels
		return nil
	})
	if err != nil {
		var refreshErr *configRefreshError
		if errors.As(err, &refreshErr) {
			return changedKeys, err // durable write; the workspace must still remain
		}
		return nil, err
	}
	logsafeInfo("rest: workspace delete: disabled and unbound channel instances",
		"workspace_id", workspaceID, "instance_ids", changedKeys)
	return changedKeys, nil
}

// removeMailboxesForWorkspace removes every (agent, workspace) mailbox pair
// bound to workspaceID from config.mailboxes and deletes each removed pair's
// stored credential (M11 review-gate finding: the workspace-delete cascade
// handled cron jobs, sessions, milestones, tasks, and channel bindings but
// left mailboxes orphaned — bound to a workspace ID that no longer resolves).
//
// Structurally mirrors unbindChannelInstancesForWorkspace (identify bound
// keys from the live config, then rewrite the raw JSON map under
// safeUpdateConfigJSON), but — unlike that step, whose caller aborts the
// delete with 500 on a config-write failure — this step is BEST-EFFORT, like
// the milestone/heartbeat cascade steps earlier in handleWorkspaceDelete: a
// mailbox is a downstream feature of the workspace, not a binding that must
// stay consistent for the delete itself to be safe, so any failure here
// (config write, malformed on-disk entry, credential removal) is logged and
// the workspace delete proceeds regardless.
func removeMailboxesForWorkspace(a *restAPI, workspaceID string) {
	cfg := a.agentLoop.GetConfig()
	// Identify bound (agent, workspace) pairs from the live config.
	var boundAgentIDs []string
	for agentID, byWorkspace := range cfg.Mailboxes {
		if mailboxBoundToWorkspace(byWorkspace, workspaceID) {
			boundAgentIDs = append(boundAgentIDs, agentID)
		}
	}
	if len(boundAgentIDs) == 0 {
		return // nothing to do
	}
	sort.Strings(boundAgentIDs) // deterministic order for logging

	if err := a.safeUpdateConfigJSON(func(m map[string]any) error {
		mailboxes, _ := m["mailboxes"].(map[string]any)
		if mailboxes == nil {
			// No mailboxes section in raw JSON — nothing to remove.
			return nil
		}
		for _, agentID := range boundAgentIDs {
			normalized, err := mailboxAgentEntryToNested(mailboxes[agentID])
			if err != nil {
				// Malformed on-disk entry: skip this agent rather than aborting
				// the whole cascade (best-effort). setAgentMailbox/deleteAgentMailbox
				// will surface the malformed shape as a 500 on their own next write.
				logsafeWarn("rest: workspace delete: cascade mailboxes: malformed entry, skipping",
					"agent_id", agentID, "workspace_id", workspaceID, "error", err)
				continue
			}
			delete(normalized, workspaceID)
			if len(normalized) == 0 {
				delete(mailboxes, agentID)
			} else {
				mailboxes[agentID] = normalized
			}
		}
		m["mailboxes"] = mailboxes

		logsafeInfo("rest: workspace delete: removed bound mailboxes",
			"workspace_id", workspaceID, "agent_ids", boundAgentIDs)
		return nil
	}); err != nil {
		args := []any{"workspace_id", workspaceID, "agent_ids", boundAgentIDs, "error_type", fmt.Sprintf("%T", err)}
		// §3.4 D9b: a refusal has no answer to a person here, so its text goes
		// to the log (it holds no credential).
		var refusal *requestRefusalError
		if errors.As(err, &refusal) {
			args = append(args, "refusal", refusal.Error())
		}
		logsafeWarn("rest: workspace delete: cascade mailboxes: config write failed", args...)
		return
	}

	// Config is durable now (or the write no-op'd because the section was
	// absent) — delete each removed pair's stored credential. A missing entry
	// is not an error (removeStoredCredential already tolerates that); log
	// only on a real failure.
	for _, agentID := range boundAgentIDs {
		if err := a.removeStoredCredential(mailboxCredKey(agentID, workspaceID)); err != nil {
			logsafeWarn("rest: workspace delete: cascade mailboxes: credential removal failed",
				"agent_id", agentID, "workspace_id", workspaceID, "error", err)
		}
	}
	// w5-integration (US-5.6/B-21): the workspace directory wipe does NOT
	// touch the private Mail cache/watcher namespaces — they live under the
	// data root, outside any workspace directory. Deleting only the
	// workspace directory is never counted as private-cache cleanup: each
	// bound pair's cache subtree and watcher state file get the same
	// truthful purge as a direct mailbox removal. The workspace-delete
	// response cannot carry per-pair mail-cleanup outcomes (a disclosed
	// contract gap in the wave report): a failed step is logged with its
	// safe code and stays retryable through the intent it keeps.
	for _, agentID := range boundAgentIDs {
		a.runMailboxRemovalCascade(agentID, workspaceID)
	}
}

// --- FR-043a / SC-017: the deleted workspace's browser profile ---------------

// browserProfileDeleteAttempts and browserProfileDeleteSettle bound the
// confirm-and-retry in deleteWorkspaceBrowserProfile.
//
// Four attempts and a short settle, not a long wait: the window being covered
// is a Chrome writing its last few files on the way down, which is milliseconds
// to low hundreds of milliseconds. The normal case costs neither — it confirms
// on the first pass and never sleeps at all. browserProfileDeleteSettle is a
// var rather than a const only so a test can shrink it.
const browserProfileDeleteAttempts = 4

var browserProfileDeleteSettle = 150 * time.Millisecond

// browserProfileExistsFn indirects the CONFIRM step's os.Stat.
//
// It exists for one reason: the condition this function was written for — a
// profile directory that comes BACK after a successful delete, because a Chrome
// that another goroutine was already shutting down was still writing its cookie
// jar into it — cannot be staged from a test without launching a real browser
// and winning a race against it. The seam lets a test stage it exactly, the way
// removeAllFn above stages a delete failure. The happy path deliberately does
// NOT use the seam in its own test, so the production Stat is exercised too.
var browserProfileExistsFn = func(dir string) bool {
	_, err := os.Stat(dir)
	return err == nil
}

// deleteWorkspaceBrowserProfile deletes a departed workspace's profile and
// confirms the filesystem result, with bounded retries.
//
// Close now joins local teardown. DeleteProfile retires the key against local
// reacquisition and holds a sibling launch lock through removal. These pool
// guarantees prevent the former local shutdown/recreation races. Confirmation
// still detects filesystem failures and interference from older external
// processes that do not honor the sibling lock; it cannot guarantee that such
// a process will never recreate the directory after the final check.
func deleteWorkspaceBrowserProfile(pool *browser.BrowserPool, key browser.BrowsingKey) error {
	dir, dirErr := pool.ProfileDirFor(key)

	var lastErr error
	for attempt := 1; attempt <= browserProfileDeleteAttempts; attempt++ {
		// Drain any locally owned browser before deletion. Later attempts
		// recheck lock/filesystem failures without reopening the retired key.
		pool.Close(key)
		lastErr = pool.DeleteProfile(key)

		if dirErr != nil {
			// The key has no resolvable profile directory, so there is nothing
			// to confirm against and retrying cannot change that.
			return lastErr
		}
		if !browserProfileExistsFn(dir) {
			return nil
		}
		if attempt < browserProfileDeleteAttempts {
			time.Sleep(browserProfileDeleteSettle)
		}
	}

	if lastErr != nil {
		return fmt.Errorf("browser profile %s survived %d delete attempts: %w",
			dir, browserProfileDeleteAttempts, lastErr)
	}
	return fmt.Errorf(
		"browser profile directory %s still exists after %d delete attempts that each reported success — "+
			"a browser shutting down is most likely recreating it, and the deleted workspace's logins are "+
			"still on disk",
		dir, browserProfileDeleteAttempts)
}

// browserPoolFor reaches the per-workspace browser pool through the agent loop,
// tolerating both a nil loop and a pool that has not been built yet (a nil
// result means the wiring is absent, not that the browser switch is off — the
// registration pass builds the pool whatever the switch says, because
// workspace-deletion disposal and marker reconciliation need it). Extracted so
// the delete handler reads as one intention rather than three nil checks.
func browserPoolFor(a *restAPI) *browser.BrowserPool {
	if a == nil || a.agentLoop == nil {
		return nil
	}
	return a.agentLoop.BrowserPool()
}
