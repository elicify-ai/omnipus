package gateway

// packages_import_loop_test.go — epic #1094 landing 1, base S9 (phases,
// allocation, J1, J2, J6) and S8 (version-2 journal, W2 write-ahead, W7
// rolling_back, L-R deferred) through the real apply route.
//
// Oracle: spec-base S9 phase table (10 before the agents, 20 after the
// pending agents, 30, 40 the agents join and publish, 60 last), J1 (the
// first item refused by its own rule: 422 element_not_creatable, nothing
// written, no journal, staging usable), J2 (a later failure undoes newest
// first, the owned item before its owner), J6 (agents only: the B2 journal),
// S8 (journal version 2 with mode, items and policy automatic; an item is
// journaled applying before its side effect), contract
// PackageImportUndoneDetails (failed_ref, failed_step = the kind, reason
// step_failed, leftovers "<kind>:<id>", deferred). The kind is a recording
// fake given to the loop through packageT5.Kinds; it is never registered.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

const (
	loopKindType = "future-widget"
	loopItemRef  = loopKindType + ":writing"
	loopAgentRef = "agent:b2-source-00"
)

// gwLoopKind records every call of the loop. at, when set, runs inside Write
// with the item as the loop handed it over.
type gwLoopKind struct {
	info     omnpkg.KindInfo
	calls    []string
	owner    string
	join     map[string]string
	writeErr error
	undoErr  error
	at       func(it *omnpkg.JournalItem)
	agentAt  func() bool // reports whether the imported agent is published
}

func (k *gwLoopKind) Info() omnpkg.KindInfo                             { return k.info }
func (k *gwLoopKind) Catalog(omnpkg.Host) ([]omnpkg.CatalogItem, error) { return nil, nil }
func (k *gwLoopKind) Dependencies(omnpkg.Host, []omnpkg.ElementRef) ([]omnpkg.ElementRef, error) {
	return nil, nil
}
func (k *gwLoopKind) Owned(omnpkg.Host, omnpkg.ElementRef, []string) ([]omnpkg.ElementRef, error) {
	return nil, nil
}
func (k *gwLoopKind) Collect(context.Context, omnpkg.Host, []omnpkg.ElementRef) (omnpkg.KindCapture, error) {
	return omnpkg.KindCapture{}, nil
}
func (k *gwLoopKind) Check(omnpkg.ManifestElement, *omnpkg.Manifest, omnpkg.PayloadSource) error {
	return nil
}

func (k *gwLoopKind) Plan(_ context.Context, h omnpkg.Host, els []omnpkg.ManifestElement, _ omnpkg.PayloadSource, preview bool) (omnpkg.KindPlan, error) {
	agentID, ok := h.Run().Targets.TargetOf(loopAgentRef)
	k.calls = append(k.calls, fmt.Sprintf("plan %d preview=%v agent_known=%v", len(els), preview, ok && agentID != ""))
	var kp omnpkg.KindPlan
	for _, el := range els {
		ref := el.Type + ":" + el.SourceID
		kp.Items = append(kp.Items, omnpkg.JournalItem{Ref: ref, Kind: el.Type, Target: "t-" + el.SourceID,
			Action: omnpkg.ItemActionAdd, State: omnpkg.ItemStatePlanned, Owner: k.owner})
		kp.Rows = append(kp.Rows, omnpkg.ItemRow{Ref: ref, Kind: el.Type, SourceID: el.SourceID, Name: el.Name, Action: "add",
			Owner: k.owner, ProposedName: el.Name + "-p", Bytes: 10})
	}
	kp.JoinTargets = k.join
	return kp, nil
}

func (k *gwLoopKind) Write(_ context.Context, _ omnpkg.Host, it *omnpkg.JournalItem, _ omnpkg.PayloadSource) error {
	k.calls = append(k.calls, "write "+it.Ref+" "+it.State)
	if k.at != nil {
		k.at(it)
	}
	return k.writeErr
}

func (k *gwLoopKind) Publish(_ context.Context, _ omnpkg.Host, it *omnpkg.JournalItem) error {
	k.calls = append(k.calls, "publish "+it.Ref)
	return nil
}

func (k *gwLoopKind) Undo(_ context.Context, _ omnpkg.Host, it omnpkg.JournalItem) error {
	call := "undo " + it.Ref
	if k.agentAt != nil {
		call += fmt.Sprintf(" agent_published=%v", k.agentAt())
	}
	k.calls = append(k.calls, call)
	return k.undoErr
}

func (k *gwLoopKind) Present(context.Context, omnpkg.Host, omnpkg.JournalItem) (bool, error) {
	return true, nil
}

func newGWLoopKind(phase int) *gwLoopKind {
	return &gwLoopKind{info: omnpkg.KindInfo{Type: loopKindType, Order: 50, WritePhase: phase, PublishPhase: phase}}
}

// loopRun is one staged bundle of agent b2-source-00 and, unless agentsOnly,
// one future-widget element, ready to apply into a new workspace.
type loopRun struct {
	api  *restAPI
	ws   string
	id   string // staging ID
	kind *gwLoopKind
}

func newLoopRun(t *testing.T, kind *gwLoopKind, agentsOnly bool) *loopRun {
	t.Helper()
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	if kind != nil {
		packageT5.Kinds = []omnpkg.ItemKind{kind}
	}
	ws := createWorkspaceViaAPI(t, api, "Destination", "")
	parts, doc := b2GatewayParts(t, []string{"Agent 1"}, 1)
	if !agentsOnly {
		const path = "widgets/writing/WIDGET.md"
		body := []byte("# writing\n")
		parts = append(parts, tarPart{name: path, body: body})
		elements, ok := doc["elements"].([]map[string]any)
		require.True(t, ok, "fixture: the B2 manifest elements")
		counts, ok := doc["counts"].(map[string]int)
		require.True(t, ok, "fixture: the B2 manifest counts")
		files, ok := doc["files"].(map[string]any)
		require.True(t, ok, "fixture: the B2 manifest files")
		doc["elements"] = append(elements, map[string]any{
			"type": loopKindType, "schema": 1, "source_id": "writing", "name": "writing", "files": []string{path}})
		counts[loopKindType] = 1
		files[path] = map[string]any{"sha256": sha256hex(body), "size": len(body)}
	}
	got := callPackageImport(t, api, b2GatewayRender(t, parts, doc))
	require.Equal(t, http.StatusCreated, got.Code, "body=%s", got.Body)
	return &loopRun{api: api, ws: ws, id: decodePreview(t, got.Body).StagingId, kind: kind}
}

func (r *loopRun) apply(t *testing.T) packageHTTP {
	t.Helper()
	return callPackageApply(t, r.api, r.id, b2ApplyBody(t, r.ws))
}

func (r *loopRun) journal(t *testing.T) omnpkg.JournalFile {
	t.Helper()
	j, err := omnpkg.ReadJournal(filepath.Dir(b2JournalPath(r.api.homePath, r.id)))
	require.NoError(t, err)
	return j
}

func (r *loopRun) agentPublished(id string) bool {
	_, err := os.Stat(filepath.Join(agentstore.RecordsDir(r.api.homePath), id+".json"))
	return err == nil
}

func undoneDetails(t *testing.T, got packageHTTP) map[string]any {
	t.Helper()
	er := decodePackageErr(t, got.Body)
	require.NotNil(t, er.Details, "body=%s", got.Body)
	return *er.Details
}

// J6: a bundle of agents only writes the landed B2 journal, without the
// version-2 item list, and no private folder.
func TestPackageImportLoop_AgentsOnlyKeepsTheB2Journal(t *testing.T) {
	r := newLoopRun(t, newGWLoopKind(10), true)
	got := r.apply(t)
	require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
	raw, err := os.ReadFile(b2JournalPath(r.api.homePath, r.id))
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	for _, key := range []string{"version", "items", "mode", "undo_policy"} {
		require.NotContains(t, doc, key, "J6: agents only keep the B2 journal")
	}
	require.Empty(t, r.kind.calls, "no element of the kind: it is never asked")
	require.NoDirExists(t, filepath.Join(filepath.Dir(b2JournalPath(r.api.homePath, r.id)), omnpkg.StagingPrivateDir))
	res := decodeApplyResult(t, got)
	require.NotNil(t, res.Items, "items is always written")
	require.Len(t, *res.Items, 1, "the agent row only")
	require.Equal(t, loopAgentRef, (*res.Items)[0].Ref)
}

// S9 phase 10, S8 W2: the item is journaled applying (version 2, mode,
// policy automatic) before Write runs, and ends published; the kind planned
// with the agent's new ID already in the target lookup (step 1 before 2).
func TestPackageImportLoop_KindItemJournaledBeforeItsWrite(t *testing.T) {
	kind := newGWLoopKind(10)
	r := newLoopRun(t, kind, false)
	var onDisk omnpkg.JournalFile
	kind.at = func(*omnpkg.JournalItem) { onDisk = r.journal(t) }
	got := r.apply(t)
	require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
	require.Equal(t, []string{"plan 1 preview=false agent_known=true", "write " + loopItemRef + " applying",
		"publish " + loopItemRef}, kind.calls)
	require.Equal(t, omnpkg.JournalVersionItems, onDisk.Version, "W2: the version-2 journal is on disk before Write")
	require.Equal(t, "new", onDisk.Mode)
	require.Equal(t, omnpkg.UndoAutomatic, onDisk.UndoPolicy)
	require.Len(t, onDisk.Items, 1)
	require.Equal(t, omnpkg.ItemStateApplying, onDisk.Items[0].State, "W2: applying before the side effect")
	require.Equal(t, packagePhaseBeforeAgents, onDisk.Items[0].Phase)
	final := r.journal(t)
	require.Equal(t, omnpkg.JournalDone, final.State)
	require.Equal(t, omnpkg.ItemStatePublished, final.Items[0].State)
	e := requireOneApplyEntry(t, r.api.homePath, "outcome", "package_sha256", "staging_id", "workspace_id",
		"activation", "agent_count", "mode", "items", "source_id") // source_id: a one-agent import (landed)
	require.Equal(t, loopAgentRef+","+loopItemRef, e.Details["items"], "the audit names every item")
}

// J1: the first item refused by its own create rule: 422 with the kind's
// code, no journal, no agent, the staging still usable, one refused entry.
func TestPackageImportLoop_FirstItemRefusedWritesNothing(t *testing.T) {
	kind := newGWLoopKind(10)
	kind.writeErr = &omnpkg.PackageError{Code: omnpkg.CodeElementNotCreatable, Field: "name",
		Detail: map[string]string{"reason": "the name is taken"}}
	r := newLoopRun(t, kind, false)
	agentsBefore := len(r.api.agentLoop.GetConfig().Agents.List)
	got := r.apply(t)
	requirePackageStatus(t, got, http.StatusUnprocessableEntity, omnpkg.CodeElementNotCreatable)
	require.Equal(t, "name", packageErrField(decodePackageErr(t, got.Body)), "the kind's own refusal is the answer")
	require.NoFileExists(t, b2JournalPath(r.api.homePath, r.id), "J1: no journal")
	require.Len(t, r.api.agentLoop.GetConfig().Agents.List, agentsBefore, "J1: no agent")
	entries, err := os.ReadDir(agentstore.RecordsDir(r.api.homePath))
	if err == nil {
		for _, e := range entries {
			require.False(t, strings.HasSuffix(e.Name(), ".pending"), "J1: no pending agent: %s", e.Name())
		}
	}
	b2RequireStagingReady(t, r.api, r.id)
	e := requireOneApplyEntry(t, r.api.homePath, "outcome", "staging_id", "mode", "reason", "items")
	require.Equal(t, "refused", e.Details["outcome"])
	require.Equal(t, omnpkg.CodeElementNotCreatable, e.Details["reason"])
	require.Equal(t, loopAgentRef+","+loopItemRef, e.Details["items"])
}

// J2: a failure in phase 60 (after the agent was published in phase 40)
// undoes the failed item first, while the agent still exists, then the agent;
// the answer names the failed item (failed_ref) and the reason.
func TestPackageImportLoop_LaterFailureUndoesNewestFirst(t *testing.T) {
	kind := newGWLoopKind(packagePhaseLast)
	kind.writeErr = errors.New("disk full")
	r := newLoopRun(t, kind, false)
	var agentID string
	kind.at = func(*omnpkg.JournalItem) { agentID = r.journal(t).IDs()[0] }
	kind.agentAt = func() bool { return r.agentPublished(agentID) }
	got := r.apply(t)
	requirePackageStatus(t, got, http.StatusInternalServerError, omnpkg.CodeImportRolledBack)
	require.Equal(t, []string{"plan 1 preview=false agent_known=true", "write " + loopItemRef + " applying",
		"undo " + loopItemRef + " agent_published=true"}, kind.calls, "J2: the newest step is undone first")
	require.False(t, r.agentPublished(agentID), "then the agent is removed")
	d := undoneDetails(t, got)
	require.Equal(t, loopItemRef, d["failed_ref"])
	require.Equal(t, omnpkg.UndoneReasonStepFailed, d["reason"])
	// A complete automatic rollback retires the whole staging folder, journal
	// included (D8-14 keeps only committed imports).
	require.NoDirExists(t, filepath.Dir(b2JournalPath(r.api.homePath, r.id)))
}

// J2 and the contract: an item whose undo fails is a leftover "<kind>:<id>",
// failed_step names its kind and failed_ref its ref; the staging waits for
// cleanup. The agent is still removed.
func TestPackageImportLoop_FailedItemUndoIsIncomplete(t *testing.T) {
	kind := newGWLoopKind(packagePhaseLast)
	kind.writeErr = errors.New("disk full")
	kind.undoErr = errors.New("locked")
	r := newLoopRun(t, kind, false)
	var agentID string
	kind.at = func(*omnpkg.JournalItem) { agentID = r.journal(t).IDs()[0] }
	got := r.apply(t)
	requirePackageStatus(t, got, http.StatusInternalServerError, omnpkg.CodeImportRollbackIncomplete)
	d := undoneDetails(t, got)
	require.Equal(t, loopKindType, d["failed_step"])
	require.Equal(t, loopItemRef, d["failed_ref"])
	require.Equal(t, []any{loopKindType + ":t-writing"}, d["leftovers"])
	require.NotContains(t, d, "agent_id", "the failure is not about an agent")
	require.False(t, r.agentPublished(agentID), "a failed item undo does not stop the agent undo")
	j := r.journal(t)
	require.Equal(t, omnpkg.JournalRollbackIncomplete, j.State)
	require.Equal(t, omnpkg.ItemStateApplying, j.Items[0].State, "the item keeps its state for recovery")
}

// W7 and L-R: when the rolling_back journal cannot be written, nothing is
// undone now; the answer says deferred and the staging waits for recovery.
func TestPackageImportLoop_RollingBackNotWrittenDefers(t *testing.T) {
	kind := newGWLoopKind(packagePhaseLast)
	kind.writeErr = errors.New("disk full")
	r := newLoopRun(t, kind, false)
	var agentID string
	kind.at = func(*omnpkg.JournalItem) {
		path := b2JournalPath(r.api.homePath, r.id)
		agentID = r.journal(t).IDs()[0]
		// A non-empty folder at the journal path: the next atomic journal
		// write cannot rename onto it.
		require.NoError(t, os.Remove(path))
		require.NoError(t, os.MkdirAll(filepath.Join(path, "blocked"), 0o700))
	}
	got := r.apply(t)
	requirePackageStatus(t, got, http.StatusInternalServerError, omnpkg.CodeImportRollbackIncomplete)
	d := undoneDetails(t, got)
	require.Equal(t, true, d["deferred"])
	require.Equal(t, loopItemRef, d["failed_ref"])
	require.Equal(t, []string{"plan 1 preview=false agent_known=true", "write " + loopItemRef + " applying"}, kind.calls,
		"L-R: no undo step ran")
	require.True(t, r.agentPublished(agentID), "L-R: the agent stays until recovery undoes the import")
	require.Error(t, r.api.packageRegistry().BeginApply(r.id), "the staging is not ready: it waits for cleanup")
}

// S9 phase 20 and B6 R4: an owned item gets its owner's new ID before
// Write; phase 40 joins the agent to the kinds' join target.
func TestPackageImportLoop_OwnerTargetAndJoinTarget(t *testing.T) {
	kind := newGWLoopKind(packagePhasePending)
	kind.owner = loopAgentRef
	r := newLoopRun(t, kind, false)
	other := createWorkspaceViaAPI(t, r.api, "Other", "")
	kind.join = map[string]string{loopAgentRef: other}
	var ownerTarget string
	kind.at = func(it *omnpkg.JournalItem) { ownerTarget = it.OwnerTarget }
	got := r.apply(t)
	require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
	var res gen.PackageImportResult
	require.NoError(t, json.Unmarshal(got.Body, &res))
	require.Len(t, res.Created, 1)
	require.Equal(t, res.Created[0].NewId, ownerTarget, "B6 R4: OwnerTarget is the owner's new ID")
	require.Equal(t, other, res.Created[0].WorkspaceId, "S9 phase 40: the join target from the kind's plan")
	require.Equal(t, packagePhasePending, r.journal(t).Items[0].Phase)
}

// S9 at preview (BE2 calls planPackageKinds): the kinds plan with no agent ID
// minted, nothing is written, and the rows come back in the wire shape.
func TestPackageImportLoop_PreviewPlansKindsWithoutAgentIDs(t *testing.T) {
	kind := newGWLoopKind(10)
	kind.join = map[string]string{loopAgentRef: "ws-1"}
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Kinds = []omnpkg.ItemKind{kind}
	m := &omnpkg.Manifest{Elements: []omnpkg.ManifestElement{
		{Type: omnpkg.ElementTypeAgent, SourceID: "b2-source-00"},
		{Type: loopKindType, SourceID: "writing", Name: "writing"},
	}}
	before := snapshotHome(t, api.homePath)
	renames, plans, err := api.planPackageKinds(packageCtx(t), "", m, nil, true)
	require.NoError(t, err)
	require.Equal(t, []string{"plan 1 preview=true agent_known=false"}, kind.calls, "preview mints no agent ID")
	require.Empty(t, renames.Skills)
	require.Empty(t, renames.Connectors)
	require.Len(t, plans, 1)
	require.Equal(t, loopKindType, plans[0].Kind)
	require.Len(t, plans[0].Rows, 1)
	proposed, size := "writing-p", int64(10)
	require.Equal(t, gen.PackageItemRow{Ref: loopItemRef, Kind: loopKindType, SourceId: "writing", Name: "writing",
		Action: gen.PackageItemRowActionAdd, ProposedName: &proposed, Bytes: &size}, plans[0].Rows[0],
		"the kind's preview row as the kind planned it (preview fields kept)")
	require.Equal(t, before, snapshotHome(t, api.homePath), "the preview plan writes nothing")
}

// packageItemRowWire maps every field of a row and leaves the empty ones out.
func TestPackageItemRowWire(t *testing.T) {
	full := omnpkg.ItemRow{Ref: "skill:notes", Kind: "skill", KindLabel: "Skill", SourceID: "notes", Name: "Notes",
		Action: "add", AgentKind: "main", Owner: "agent:a", ProposedName: "notes-2", FinalName: "notes-3",
		Renamed: true, NewID: "n1", WorkspaceID: "w1", TargetID: "t1", TargetName: "Target",
		TargetChoices: []omnpkg.ItemTargetChoice{{ID: "c1", Name: "C1"}}, Bytes: 7,
		Files: []omnpkg.PlanFileEntry{{Path: "SKILL.md", Size: 7}}, FileCount: 1, Counts: map[string]int{"files": 1},
		Details: []string{"d"}, RequiredBy: []string{"agent:a"}, Requires: []string{"connector:x"},
		SecretNames: []string{"KEY"}, AddressCheck: true, OpenTarget: "skills", ExcludeEffect: "drops"}
	raw, err := json.Marshal(packageItemRowWire(full))
	require.NoError(t, err)
	require.JSONEq(t, `{"ref":"skill:notes","kind":"skill","kind_label":"Skill","source_id":"notes","name":"Notes",
		"action":"add","agent_kind":"main","owner":"agent:a","proposed_name":"notes-2","final_name":"notes-3",
		"renamed":true,"new_id":"n1","workspace_id":"w1","target_id":"t1","target_name":"Target",
		"target_choices":[{"id":"c1","name":"C1"}],"bytes":7,"files":[{"path":"SKILL.md","size":7}],"file_count":1,
		"counts":{"files":1},"details":["d"],"required_by":["agent:a"],"requires":["connector:x"],
		"secret_names":["KEY"],"address_check":true,"open_target":"skills","exclude_effect":"drops"}`, string(raw))
	raw, err = json.Marshal(packageItemRowWire(omnpkg.ItemRow{Ref: "skill:a", Kind: "skill", SourceID: "a", Name: "a", Action: "add"}))
	require.NoError(t, err)
	require.JSONEq(t, `{"ref":"skill:a","kind":"skill","kind_label":"","source_id":"a","name":"a","action":"add"}`, string(raw),
		"empty optional fields stay out of the row")
}

// newLoopRunWith is newLoopRun whose registered kind is k (a wrapper of
// base adding optional interfaces); base records the calls.
func newLoopRunWith(t *testing.T, k omnpkg.ItemKind, base *gwLoopKind) *loopRun {
	t.Helper()
	r := newLoopRun(t, base, false)
	packageT5.Kinds = []omnpkg.ItemKind{k}
	return r
}

func decodeApplyResult(t *testing.T, got packageHTTP) gen.PackageImportResult {
	t.Helper()
	var res gen.PackageImportResult
	require.NoError(t, json.Unmarshal(got.Body, &res), "body=%s", got.Body)
	return res
}

// reportingLoopKind adds ResultReporter (CA ruling 67) and AfterCommitter to
// the fake kind.
type reportingLoopKind struct {
	*gwLoopKind
	afterErr  error
	resultErr error
}

func (k reportingLoopKind) AfterCommit(_ context.Context, _ omnpkg.Host, it omnpkg.JournalItem) error {
	k.calls = append(k.calls, "after "+it.Ref+" "+it.State)
	return k.afterErr
}

func (k reportingLoopKind) Result(_ context.Context, _ omnpkg.Host, it omnpkg.JournalItem) (omnpkg.ItemRow, []omnpkg.Warning, error) {
	if k.resultErr != nil {
		return omnpkg.ItemRow{}, nil, k.resultErr
	}
	return omnpkg.ItemRow{Ref: it.Ref, Kind: it.Kind, KindLabel: "Widgets", SourceID: "writing", Name: "writing",
			Action: it.Action, FinalName: "writing", NewID: it.Target, Owner: it.Owner, Counts: map[string]int{"kept_yours": 2}},
		[]omnpkg.Warning{{Code: "memory_kept_yours", Ref: it.Ref, Message: "Kept as they were here.", Items: []string{"notes/a.md"}}}, nil
}

// The apply answer after the commit point: AfterCommit runs once per item
// after the reload and its failure is a warning, never an undo (200, the item
// stays published); the reporter's row replaces the preview row and its
// warning is in the answer; items lists the agent first (manifest order),
// then the owned kind row right after its owner.
func TestPackageImportLoop_ResultRowsReporterAndAfterCommit(t *testing.T) {
	base := newGWLoopKind(packagePhasePending)
	base.owner = loopAgentRef
	kind := reportingLoopKind{gwLoopKind: base, afterErr: errors.New("/home/x/.omnipus/ws: denied")}
	r := newLoopRunWith(t, kind, base)
	got := r.apply(t)
	require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
	agentID := r.journal(t).IDs()[0]
	require.Equal(t, []string{"plan 1 preview=false agent_known=true", "write " + loopItemRef + " applying",
		"publish " + loopItemRef, "after " + loopItemRef + " published"}, base.calls, "AfterCommit once, after publish")
	res := decodeApplyResult(t, got)
	require.NotNil(t, res.Items)
	raw, err := json.Marshal(*res.Items)
	require.NoError(t, err)
	require.JSONEq(t, `[
		{"ref":"agent:b2-source-00","kind":"agent","kind_label":"Agents","source_id":"b2-source-00","name":"Agent 1",
		 "action":"add","agent_kind":"main","final_name":"Agent 1","new_id":"`+agentID+`","workspace_id":"`+r.ws+`",
		 "open_target":"agent"},
		{"ref":"`+loopItemRef+`","kind":"`+loopKindType+`","kind_label":"Widgets","source_id":"writing","name":"writing",
		 "action":"add","final_name":"writing","new_id":"t-writing","owner":"`+loopAgentRef+`","counts":{"kept_yours":2}}
	]`, string(raw))
	var after, kept int
	for _, w := range res.Warnings {
		switch w.Code {
		case omnpkg.WarnAfterCommitFailed:
			after++
			require.NotContains(t, w.Message, "/home/x", "the warning names no error text")
			require.NotNil(t, w.Items)
			require.Equal(t, []string{"t-writing"}, *w.Items)
		case "memory_kept_yours":
			kept++
			require.NotNil(t, w.Items)
			require.Equal(t, []string{"notes/a.md"}, *w.Items)
		}
	}
	require.Equal(t, 1, after, "one after_commit_failed warning")
	require.Equal(t, 1, kept, "the reporter's warning is in the answer")
	final := r.journal(t)
	require.Equal(t, omnpkg.JournalDone, final.State, "never an undo")
	require.Equal(t, omnpkg.ItemStatePublished, final.Items[0].State)
	require.True(t, r.agentPublished(agentID))
}

// baselineLoopKind is an owner kind (another kind lists it in OwnerTypes)
// with AfterCommit and ChangeChecker, for the U2g baseline.
type baselineLoopKind struct {
	*gwLoopKind
	partsErr error
}

func (k baselineLoopKind) AfterCommit(_ context.Context, _ omnpkg.Host, it omnpkg.JournalItem) error {
	k.calls = append(k.calls, "after "+it.Ref)
	return nil
}

func (k baselineLoopKind) Changed(_ context.Context, _ omnpkg.Host, it omnpkg.JournalItem) (bool, string, omnpkg.UndoParts, error) {
	k.calls = append(k.calls, "parts "+it.Ref)
	if k.partsErr != nil {
		return true, "", nil, k.partsErr
	}
	return false, "", omnpkg.UndoParts{"widget:" + it.Target + "/record": "h1"}, nil
}

// U2g: after AfterCommit and before the answer, the owner's parts are
// written as its last item's Baseline in the journal; a failed read leaves
// none and the apply still succeeds (person undo then keeps that owner).
func TestPackageImportLoop_BaselineAfterAfterCommit(t *testing.T) {
	for _, tc := range []struct {
		name     string
		partsErr error
		want     omnpkg.UndoParts
	}{
		{name: "taken", want: omnpkg.UndoParts{"widget:t-writing/record": "h1"}},
		{name: "unreadable", partsErr: errors.New("denied")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := newGWLoopKind(packagePhasePending)
			r := newLoopRunWith(t, baselineLoopKind{gwLoopKind: base, partsErr: tc.partsErr}, base)
			child := newGWLoopKind(packagePhasePending)
			child.info.Type, child.info.OwnerTypes = "future-child", []string{loopKindType}
			packageT5.Kinds = append(packageT5.Kinds, child)
			got := r.apply(t)
			require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
			require.Equal(t, []string{"plan 1 preview=false agent_known=true", "write " + loopItemRef + " applying",
				"publish " + loopItemRef, "after " + loopItemRef, "parts " + loopItemRef}, base.calls,
				"the baseline is read after AfterCommit")
			final := r.journal(t)
			require.Equal(t, omnpkg.JournalDone, final.State)
			require.Equal(t, tc.want, final.Items[0].Baseline)
		})
	}
}

// A kind without ResultReporter, and a reporter whose Result fails (warning
// result_unavailable), keep the preview row in result form: the provisional
// name becomes final_name, new_id is the item's target, bytes is dropped.
func TestPackageImportLoop_ResultRowWithoutReport(t *testing.T) {
	for _, tc := range []struct {
		name string
		mk   func(*gwLoopKind) omnpkg.ItemKind
		warn bool
	}{
		{"no reporter", func(k *gwLoopKind) omnpkg.ItemKind { return k }, false},
		{"result fails", func(k *gwLoopKind) omnpkg.ItemKind {
			return reportingLoopKind{gwLoopKind: k, resultErr: errors.New("receipts unreadable")}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := newGWLoopKind(10)
			r := newLoopRunWith(t, tc.mk(base), base)
			got := r.apply(t)
			require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
			res := decodeApplyResult(t, got)
			require.NotNil(t, res.Items)
			require.Len(t, *res.Items, 2)
			raw, err := json.Marshal((*res.Items)[1])
			require.NoError(t, err)
			require.JSONEq(t, `{"ref":"`+loopItemRef+`","kind":"`+loopKindType+`","kind_label":"","source_id":"writing",
				"name":"writing","action":"add","final_name":"writing-p","new_id":"t-writing"}`, string(raw))
			var unavailable int
			for _, w := range res.Warnings {
				if w.Code == omnpkg.WarnResultUnavailable {
					unavailable++
				}
			}
			require.Equal(t, map[bool]int{true: 1, false: 0}[tc.warn], unavailable)
		})
	}
}

// packageResultOrder: arrival order kept; an owned row moves right after its
// owner, nested owners included; a row whose owner is not listed stays put.
func TestPackageResultOrder(t *testing.T) {
	row := func(ref, owner string) omnpkg.ItemRow { return omnpkg.ItemRow{Ref: ref, Owner: owner} }
	in := []omnpkg.ItemRow{row("agent:a", ""), row("agent:b", ""), row("workspace:w", ""), row("skill:s", ""),
		row("agent_memory:b", "agent:b"), row("work_files:w/f", "workspace:w"), row("agent_memory:a", "agent:a"),
		row("knowledge:w/k", "work_files:w/f"), row("agent_memory:z", "agent:z")}
	require.Equal(t, []string{"agent:a", "agent_memory:a", "agent:b", "agent_memory:b", "workspace:w", "work_files:w/f",
		"knowledge:w/k", "skill:s", "agent_memory:z"}, rowRefs(packageResultOrder(in)))
}

func rowRefs(rows []omnpkg.ItemRow) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Ref)
	}
	return out
}
