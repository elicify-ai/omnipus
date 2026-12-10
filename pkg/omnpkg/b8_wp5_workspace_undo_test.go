package omnpkg_test

// Brief8 item7: source /workspace/wt/a-1094-wp5/.wp5-scratch/wp5_test.go; no original artifact removed.
// This is promotion/reconciliation, not a claim of author-observed pre-fix RED.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const b8WP5WsRef = "workspace:ws1"

func b8WP5Kind(t *testing.T, typ string) omnpkg.ItemKind {
	t.Helper()
	k, ok := omnpkg.KindOf(typ)
	if !ok {
		t.Fatalf("kind %s not registered", typ)
	}
	return k
}

// bundle: workspace "Acme", new description and instructions, team = the
// built-in jim, no lines.
func b8WP5Bundle(name string) (omnpkg.ManifestElement, b8WP5Payload) {
	base := "omnipus/workspaces/ws1/"
	el := omnpkg.ManifestElement{Type: omnpkg.ElementTypeWorkspace, Schema: 1, SourceID: "ws1", Ref: b8WP5WsRef,
		Files: []string{base + "workspace.json", base + "AGENT.md", base + "delegation.json"}}
	p := b8WP5Payload{
		base + "workspace.json":  []byte(`{"name":"` + name + `","description":"new desc","status":"active","core_team":["jim"],"builtin_members":["jim"]}`),
		base + "AGENT.md":        []byte("# imported instructions"),
		base + "delegation.json": []byte(`[]`),
	}
	return el, p
}

func b8WP5WithJim(h *b8WP5Host) {
	h.cfg.Agents.List = []config.AgentConfig{{ID: "jim"}}
	h.isCore = map[string]bool{"jim": true}
}

func b8WP5Plan(t *testing.T, h *b8WP5Host, el omnpkg.ManifestElement, p b8WP5Payload) (omnpkg.KindPlan, error) {
	t.Helper()
	return b8WP5Kind(t, omnpkg.ElementTypeWorkspace).Plan(context.Background(), h, []omnpkg.ManifestElement{el}, p, false)
}

func b8WP5ByPhase(items []omnpkg.JournalItem) map[int]*omnpkg.JournalItem {
	out := map[int]*omnpkg.JournalItem{}
	for i := range items {
		out[items[i].Phase] = &items[i]
	}
	return out
}

func b8WP5RawOf(t *testing.T, home, id string) workspace.RawState {
	t.Helper()
	unlock := workspace.LockID(id)
	defer unlock()
	raw, err := workspace.ReadRawLocked(home, id)
	if err != nil {
		t.Fatalf("read raw %s: %v", id, err)
	}
	return raw
}

func b8WP5SameRaw(a, b workspace.RawState) bool {
	return string(a.Record) == string(b.Record) && a.HasDelegation == b.HasDelegation &&
		string(a.Delegation) == string(b.Delegation) && a.HasInstructions == b.HasInstructions &&
		string(a.Instructions) == string(b.Instructions)
}

// existing builds workspace s1 "Acme" in state A and runs the real Replace
// write of phases 30 and 60 (A -> B -> C). It returns A, C and the items.
func b8WP5Existing(t *testing.T, h *b8WP5Host) (workspace.RawState, workspace.RawState, []omnpkg.JournalItem) {
	t.Helper()
	b8WP5WithJim(h)
	if err := workspace.SaveRecord(h.home, workspace.Workspace{ID: "s1", Name: "Acme", Description: "old desc", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if err := workspace.WriteInstructions(h.home, "s1", "old instructions"); err != nil {
		t.Fatal(err)
	}
	a := b8WP5RawOf(t, h.home, "s1")
	h.run.Mode = omnpkg.ItemActionReplace
	el, p := b8WP5Bundle("Acme")
	kp, err := b8WP5Plan(t, h, el, p)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	ph := b8WP5ByPhase(kp.Items)
	p30, p60 := ph[omnpkg.PhaseWorkspace], ph[omnpkg.PhaseLast]
	if p30 == nil || p60 == nil || p30.Action != omnpkg.ItemActionReplace || p30.Target != "s1" {
		t.Fatalf("control: plan is not a replace of s1: %+v", kp.Items)
	}
	k := b8WP5Kind(t, omnpkg.ElementTypeWorkspace)
	if err := k.Write(context.Background(), h, p30, p); err != nil {
		t.Fatalf("write 30: %v", err)
	}
	p60.TargetRevision = p30.WrittenFingerprint
	if err := k.Write(context.Background(), h, p60, p); err != nil {
		t.Fatalf("write 60: %v", err)
	}
	if p30.State != omnpkg.ItemStateWritten || p60.State != omnpkg.ItemStateWritten {
		t.Fatalf("control: both phases written, got %s %s", p30.State, p60.State)
	}
	c := b8WP5RawOf(t, h.home, "s1")
	if b8WP5SameRaw(a, c) {
		t.Fatal("control: the import changed the workspace")
	}
	return a, c, []omnpkg.JournalItem{*p30, *p60}
}

func b8WP5Loop(h *b8WP5Host, items []omnpkg.JournalItem) *omnpkg.ImportLoop {
	return omnpkg.NewImportLoop(h, nil, nil, items, func([]omnpkg.JournalItem) error { return nil })
}

var b8WP5All = func(int) bool { return true }

func b8WP5States(l *omnpkg.ImportLoop) map[int]omnpkg.JournalItem {
	out := map[int]omnpkg.JournalItem{}
	for _, it := range l.Items() {
		out[it.Phase] = it
	}
	return out
}

// B6R-05, D8-8: automatic undo restores A exactly; both items undone.
func TestWP5_ExistingReplace_AutomaticRestoresA(t *testing.T) {
	h := b8WP5NewHost(t)
	a, _, items := b8WP5Existing(t, h)
	l := b8WP5Loop(h, items)
	if errs := l.Undo(context.Background(), b8WP5All); len(errs) != 0 {
		t.Fatalf("undo errors: %v", errs)
	}
	if got := b8WP5RawOf(t, h.home, "s1"); !b8WP5SameRaw(a, got) {
		t.Fatalf("not restored to A:\nwant %s / %s\ngot  %s / %s", a.Record, a.Instructions, got.Record, got.Instructions)
	}
	for ph, it := range b8WP5States(l) {
		if it.State != omnpkg.ItemStateUndone {
			t.Errorf("phase %d: state %s, want undone", ph, it.State)
		}
	}
	// Idempotent: a second pass over undone items touches nothing.
	if errs := l.Undo(context.Background(), b8WP5All); len(errs) != 0 {
		t.Fatalf("second undo: %v", errs)
	}
}

// B6R-05, D8-8 (CA ruling 1): automatic undo overwrites a later edit.
func TestWP5_ExistingReplace_AutomaticOverwritesEdit(t *testing.T) {
	h := b8WP5NewHost(t)
	a, _, items := b8WP5Existing(t, h)
	if err := workspace.WriteInstructions(h.home, "s1", "person edit"); err != nil {
		t.Fatal(err)
	}
	if errs := b8WP5Loop(h, items).Undo(context.Background(), b8WP5All); len(errs) != 0 {
		t.Fatalf("undo errors: %v", errs)
	}
	if got := b8WP5RawOf(t, h.home, "s1"); !b8WP5SameRaw(a, got) {
		t.Fatalf("automatic undo must restore A over the edit")
	}
}

func b8WP5PersonLoop(t *testing.T, h *b8WP5Host, items []omnpkg.JournalItem) *omnpkg.ImportLoop {
	t.Helper()
	h.run.UndoPolicy = omnpkg.UndoPerson
	l := b8WP5Loop(h, items)
	if errs := l.TakeBaseline(context.Background()); len(errs) != 0 {
		t.Fatalf("baseline: %v", errs)
	}
	if errs := l.DecidePerson(context.Background()); len(errs) != 0 {
		t.Fatalf("decide: %v", errs)
	}
	for _, it := range l.Items() {
		if it.State == omnpkg.ItemStateKept {
			t.Fatalf("control: untouched item %d decided kept (%s)", it.Phase, it.KeptReason)
		}
	}
	l.SetUndoMarks(nil, func(omnpkg.UndoMarks) error { return nil })
	return l
}

// D8-11, B6R-05, S-22h: person undo of an untouched Replace restores C->B->A;
// the second restore is own progress (marks), nothing is kept.
func TestWP5_ExistingReplace_PersonUntouchedRestoresA(t *testing.T) {
	h := b8WP5NewHost(t)
	a, _, items := b8WP5Existing(t, h)
	l := b8WP5PersonLoop(t, h, items)
	if errs := l.UndoPerson(context.Background()); len(errs) != 0 {
		t.Fatalf("undo errors: %v", errs)
	}
	if got := b8WP5RawOf(t, h.home, "s1"); !b8WP5SameRaw(a, got) {
		t.Fatalf("not restored to A")
	}
	for ph, it := range b8WP5States(l) {
		if it.State != omnpkg.ItemStateUndone {
			t.Errorf("phase %d: state %s (%s), want undone", ph, it.State, it.KeptReason)
		}
	}
	if len(l.UndoMarks()) == 0 {
		t.Error("marks were written before the restores (U2f)")
	}
}

// D8-11, U2c, B6T-17: a person's instructions edit after the decide pass
// survives; the workspace is kept and listed; nothing is restored.
func TestWP5_ExistingReplace_PersonLaterEditSurvivesAndIsListed(t *testing.T) {
	h := b8WP5NewHost(t)
	_, c, items := b8WP5Existing(t, h)
	l := b8WP5PersonLoop(t, h, items)
	if err := workspace.WriteInstructions(h.home, "s1", "person edit after approval"); err != nil {
		t.Fatal(err)
	}
	if errs := l.UndoPerson(context.Background()); len(errs) != 0 {
		t.Fatalf("a late change is not an error: %v", errs)
	}
	got := b8WP5RawOf(t, h.home, "s1")
	if string(got.Instructions) != "person edit after approval" {
		t.Fatalf("person's edit lost: %q", got.Instructions)
	}
	if string(got.Record) != string(c.Record) {
		t.Fatalf("record was restored although the workspace is kept")
	}
	for ph, it := range b8WP5States(l) {
		if it.State != omnpkg.ItemStateKept || it.KeptReason != omnpkg.UndoKeptChangedDuringUndo {
			t.Errorf("phase %d: %s/%s, want kept/%s", ph, it.State, it.KeptReason, omnpkg.UndoKeptChangedDuringUndo)
		}
	}
}

// D8-11 decide pass: an edit after the import and before Undo is pressed
// keeps the workspace (changed_since_import); the edit survives.
func TestWP5_ExistingReplace_EditBeforeDecideKept(t *testing.T) {
	h := b8WP5NewHost(t)
	_, _, items := b8WP5Existing(t, h)
	h.run.UndoPolicy = omnpkg.UndoPerson
	l := b8WP5Loop(h, items)
	if errs := l.TakeBaseline(context.Background()); len(errs) != 0 {
		t.Fatal(errs)
	}
	if err := workspace.WriteInstructions(h.home, "s1", "person edit"); err != nil {
		t.Fatal(err)
	}
	if errs := l.DecidePerson(context.Background()); len(errs) != 0 {
		t.Fatal(errs)
	}
	l.SetUndoMarks(nil, func(omnpkg.UndoMarks) error { return nil })
	if errs := l.UndoPerson(context.Background()); len(errs) != 0 {
		t.Fatal(errs)
	}
	if got := b8WP5RawOf(t, h.home, "s1"); string(got.Instructions) != "person edit" {
		t.Fatalf("edit lost: %q", got.Instructions)
	}
	for ph, it := range b8WP5States(l) {
		if it.State != omnpkg.ItemStateKept || it.KeptReason != omnpkg.UndoKeptChangedSinceImport {
			t.Errorf("phase %d: %s/%s, want kept/changed_since_import", ph, it.State, it.KeptReason)
		}
	}
}

// newWorkspace plans and writes a new workspace (phases 10, 30, 60) with
// the real kind.
func b8WP5NewWorkspace(t *testing.T, h *b8WP5Host) []omnpkg.JournalItem {
	t.Helper()
	b8WP5WithJim(h)
	el, p := b8WP5Bundle("Fresh")
	kp, err := b8WP5Plan(t, h, el, p)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	ph := b8WP5ByPhase(kp.Items)
	k := b8WP5Kind(t, omnpkg.ElementTypeWorkspace)
	for _, n := range []int{omnpkg.PhaseBeforeAgents, omnpkg.PhaseWorkspace, omnpkg.PhaseLast} {
		it := ph[n]
		if it == nil || it.Action != omnpkg.ItemActionAdd {
			t.Fatalf("control: phase %d add item missing", n)
		}
		if n == omnpkg.PhaseLast {
			it.TargetRevision = ph[omnpkg.PhaseWorkspace].WrittenFingerprint
		}
		if err := k.Write(context.Background(), h, it, p); err != nil {
			t.Fatalf("write %d: %v", n, err)
		}
	}
	id := ph[omnpkg.PhaseWorkspace].Target
	if !workspace.Exists(h.home, id) {
		t.Fatal("control: new workspace record exists")
	}
	h.ws.onDelete = func(id string) {
		_ = os.Remove(filepath.Join(h.home, "workspaces", id+".json"))
		_ = os.RemoveAll(workspace.WorkspaceDir(h.home, id))
	}
	return []omnpkg.JournalItem{*ph[omnpkg.PhaseBeforeAgents], *ph[omnpkg.PhaseWorkspace], *ph[omnpkg.PhaseLast]}
}

// D6-12, RQ2: automatic undo writes the cleanup manifest once (workspace,
// team and mailbox agents, mailbox credential keys), calls DeleteWorkspace
// without a guard and with no revision, and a resumed call passes the same
// manifest even after the configuration changed.
func TestWP5_NewWorkspace_AutomaticManifestOnceAndDelete(t *testing.T) {
	h := b8WP5NewHost(t)
	items := b8WP5NewWorkspace(t, h)
	id := items[1].Target
	h.cfg.Mailboxes = config.MailboxesConfig{
		"mia": {id: {WorkspaceID: id, PasswordRef: "mailbox_mia_" + id + "_password"}},
		"zed": {"other": {WorkspaceID: "other", PasswordRef: "not-this-one"}},
	}
	h.ws.deleteErr = fmt.Errorf("%w: tasks", omnpkg.ErrWorkspaceCleanupIncomplete)
	l := b8WP5Loop(h, items)
	errs := l.Undo(context.Background(), func(p int) bool { return p != omnpkg.PhaseBeforeAgents })
	if len(errs) != 1 || !errors.Is(errs[0], omnpkg.ErrWorkspaceCleanupIncomplete) {
		t.Fatalf("want one cleanup-incomplete error, got %v", errs)
	}
	if st := b8WP5States(l)[omnpkg.PhaseWorkspace].State; st == omnpkg.ItemStateUndone {
		t.Fatal("an incomplete cleanup must not be undone")
	}
	want := []string{"workspace:" + id, "agent:jim", "agent:mia", "mailbox:mailbox_mia_" + id + "_password"}
	if len(h.ws.calls) != 1 || !b8WP5Equal(h.ws.calls[0].manifest, want) || h.ws.calls[0].guard || h.ws.calls[0].rev != "" || h.ws.calls[0].id != id {
		t.Fatalf("first call %+v, want manifest %v, no guard, no revision", h.ws.calls, want)
	}
	// Resume after the mailbox configuration was removed: same manifest.
	h.cfg.Mailboxes = nil
	h.ws.deleteErr = nil
	l2 := b8WP5Loop(h, l.Items())
	if errs := l2.Undo(context.Background(), b8WP5All); len(errs) != 0 {
		t.Fatalf("resume: %v", errs)
	}
	if len(h.ws.calls) != 2 || !b8WP5Equal(h.ws.calls[1].manifest, want) {
		t.Fatalf("resumed call manifest %v, want %v", h.ws.calls[1].manifest, want)
	}
	if _, err := os.Lstat(workspace.WorkspaceDir(h.home, id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("folder left: %v", err)
	}
	for ph, it := range b8WP5States(l2) {
		if it.State != omnpkg.ItemStateUndone {
			t.Errorf("phase %d: %s", ph, it.State)
		}
	}
}

// D6-12 phase 10: only the folder was reserved (phase 30 never ran): the
// folder and the two stores go.
func TestWP5_NewWorkspace_FolderOnly(t *testing.T) {
	h := b8WP5NewHost(t)
	b8WP5WithJim(h)
	el, p := b8WP5Bundle("Fresh")
	kp, err := b8WP5Plan(t, h, el, p)
	if err != nil {
		t.Fatal(err)
	}
	ph := b8WP5ByPhase(kp.Items)
	p10 := ph[omnpkg.PhaseBeforeAgents]
	if err := b8WP5Kind(t, omnpkg.ElementTypeWorkspace).Write(context.Background(), h, p10, p); err != nil {
		t.Fatal(err)
	}
	id := p10.Target
	mount, _ := workspace.MountStorePath(h.home, id)
	deleg, _ := workspace.DelegationStorePath(h.home, id)
	for _, f := range []string{mount, deleg} {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if errs := b8WP5Loop(h, []omnpkg.JournalItem{*p10, *ph[omnpkg.PhaseWorkspace], *ph[omnpkg.PhaseLast]}).Undo(context.Background(), b8WP5All); len(errs) != 0 {
		t.Fatal(errs)
	}
	for _, f := range []string{workspace.WorkspaceDir(h.home, id), mount, deleg} {
		if _, err := os.Lstat(f); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("left %s", f)
		}
	}
	if len(h.ws.calls) != 0 {
		t.Error("DeleteWorkspace must not run for a planned phase-30 item")
	}
}

// D8-11, U2h: person undo of an untouched new workspace passes the guard
// with the approved footprint into DeleteWorkspace; everything undone.
func TestWP5_NewWorkspace_PersonUntouched(t *testing.T) {
	h := b8WP5NewHost(t)
	items := b8WP5NewWorkspace(t, h)
	parts := omnpkg.UndoParts{"ws:record": "r1", "task:none": "x"}
	h.ws.footprint = func(string) omnpkg.UndoParts { return parts }
	l := b8WP5PersonLoop(t, h, items)
	if errs := l.UndoPerson(context.Background()); len(errs) != 0 {
		t.Fatal(errs)
	}
	if len(h.ws.calls) != 1 || !h.ws.calls[0].guard || !b8WP5EqualParts(h.ws.calls[0].approved, parts) {
		t.Fatalf("calls %+v: want one guarded call with the approved parts", h.ws.calls)
	}
	for ph, it := range b8WP5States(l) {
		if it.State != omnpkg.ItemStateUndone {
			t.Errorf("phase %d: %s/%s", ph, it.State, it.KeptReason)
		}
	}
}

// S-22f, U2c: a task created after the decide pass makes the guard refuse:
// nothing removed, the workspace is kept and listed.
func TestWP5_NewWorkspace_PersonLaterTaskKeeps(t *testing.T) {
	h := b8WP5NewHost(t)
	items := b8WP5NewWorkspace(t, h)
	id := items[1].Target
	parts := omnpkg.UndoParts{"ws:record": "r1"}
	h.ws.footprint = func(string) omnpkg.UndoParts { return parts }
	l := b8WP5PersonLoop(t, h, items)
	parts = omnpkg.UndoParts{"ws:record": "r1", "task:later": "t"}
	if errs := l.UndoPerson(context.Background()); len(errs) != 0 {
		t.Fatal(errs)
	}
	if !workspace.Exists(h.home, id) {
		t.Fatal("workspace removed although a later task exists")
	}
	got := b8WP5States(l)
	for _, ph := range []int{omnpkg.PhaseWorkspace, omnpkg.PhaseBeforeAgents} {
		if got[ph].State != omnpkg.ItemStateKept {
			t.Errorf("phase %d: %s, want kept", ph, got[ph].State)
		}
	}
}

// CA ruling 147: zero candidates + a target_id refuses not_a_candidate; zero
// candidates without one adds.
func TestWP5_Workspace_ZeroCandidates(t *testing.T) {
	h := b8WP5NewHost(t)
	b8WP5WithJim(h)
	h.run.Mode = omnpkg.ItemActionReplace
	el, p := b8WP5Bundle("NoSuchName")
	h.run.Decisions = map[string]omnpkg.Decision{b8WP5WsRef: {Ref: b8WP5WsRef, Action: omnpkg.ItemActionReplace, TargetID: "ghost"}}
	_, err := b8WP5Plan(t, h, el, p)
	b8WP5AssertNotACandidate(t, err)
	h.run.Decisions = nil
	kp, err := b8WP5Plan(t, h, el, p)
	if err != nil || len(kp.Rows) != 1 || kp.Rows[0].Action != omnpkg.ItemActionAdd {
		t.Fatalf("no target_id, zero candidates must add: %v %+v", err, kp.Rows)
	}
	h.run.Mode = omnpkg.ItemActionMerge
	h.run.Decisions = map[string]omnpkg.Decision{b8WP5WsRef: {Ref: b8WP5WsRef, Action: omnpkg.ItemActionMerge, TargetID: "ghost"}}
	_, err = b8WP5Plan(t, h, el, p)
	b8WP5AssertNotACandidate(t, err)
}

func TestWP5_Connector_ZeroCandidates(t *testing.T) {
	h := b8WP5NewHost(t)
	h.cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{"other": {Command: "x"}}
	rec := omnpkg.ConnectorRecord{Schema: 1, Name: "lonely", Type: omnpkg.ConnectorTypeStdio, Command: "npx", Args: []string{"-y", "x"}, EnvNames: []string{}, HeaderNames: []string{}}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	sid := omnpkg.ConnectorSourceID(rec.Name)
	path := "omnipus/connectors/" + sid + ".json"
	p := b8WP5Payload{path: raw}
	ref := "connector:" + sid
	el := omnpkg.ManifestElement{Type: omnpkg.ElementTypeConnector, Schema: 1, SourceID: sid, Name: rec.Name, Files: []string{path}, Bytes: int64(len(raw)), Ref: ref}
	k := b8WP5Kind(t, omnpkg.ElementTypeConnector)
	for _, mode := range []string{omnpkg.ItemActionReplace, omnpkg.ItemActionMerge} {
		h.run.Mode = mode
		h.run.Decisions = map[string]omnpkg.Decision{ref: {Ref: ref, Action: mode, TargetID: "ghost"}}
		_, err = k.Plan(context.Background(), h, []omnpkg.ManifestElement{el}, p, true)
		b8WP5AssertNotACandidate(t, err)
		h.run.Decisions = nil
		kp, err := k.Plan(context.Background(), h, []omnpkg.ManifestElement{el}, p, true)
		if err != nil || len(kp.Rows) != 1 || kp.Rows[0].Action != omnpkg.ItemActionAdd {
			t.Fatalf("%s: no target_id, zero candidates must add: %v %+v", mode, err, kp.Rows)
		}
	}
}

func b8WP5AssertNotACandidate(t *testing.T, err error) {
	t.Helper()
	var pe *omnpkg.PackageError
	if !errors.As(err, &pe) || pe.Code != omnpkg.CodeTargetNotAllowed || pe.Detail["reason"] != "not_a_candidate" {
		t.Fatalf("want target_not_allowed/not_a_candidate, got %v", err)
	}
}

func b8WP5Equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func b8WP5EqualParts(a, b omnpkg.UndoParts) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
