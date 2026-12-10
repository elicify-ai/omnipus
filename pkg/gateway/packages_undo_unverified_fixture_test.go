package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

const undoAddonVerifiedWorkName = "verified-control.md"

// The existing owner is a fixture dependency, not an imported workspace. Bind
// its source ref to the already-existing target without planning any owner
// writes/removal. The work-files wrapper below forwards to every registered
// production method; the gateway and the ImportLoop remain real.
// This does not claim coverage of workspace matching or workspace import.
type undoAddonExistingOwner struct {
	omnpkg.ItemKind
	id string
}

func (k undoAddonExistingOwner) Plan(_ context.Context, h omnpkg.Host, els []omnpkg.ManifestElement, _ omnpkg.PayloadSource, _ bool) (omnpkg.KindPlan, error) {
	plan, ok := h.Run().Targets.(*omnpkg.ImportPlan)
	if !ok {
		return omnpkg.KindPlan{}, errors.New("unverified fixture requires the real ImportPlan target lookup")
	}
	for _, el := range els {
		// Staged elements may omit Ref; use the same source-derived owner ref
		// as readWorkspaceBundle and the real work-files planner's lookup.
		if el.Ref == "" {
			el.Ref = omnpkg.ElementTypeWorkspace + ":" + el.SourceID
		}
		if el.Ref != "workspace:"+k.id {
			return omnpkg.KindPlan{}, fmt.Errorf("unverified fixture received unexpected owner %q", el.Ref)
		}
		plan.SetTarget(el.Ref, k.id)
	}
	return omnpkg.KindPlan{}, nil
}

// The owner dependency plans no items, so its Write is never scheduled. Use
// packageT5.Kinds' existing Write boundary on the work item instead: the apply's
// own Plan has finished, but the real work-files Write has not started. Preserve
// both optional production interfaces; otherwise person Undo or result readback
// would silently stop exercising the real kind. No synthetic owner journal item.
type undoAddonAfterPlanWork struct {
	omnpkg.ItemKind
	omnpkg.ChangeChecker
	omnpkg.ResultReporter
	t     *testing.T
	ws    string
	room  string
	paths []string
}

func (k undoAddonAfterPlanWork) Write(ctx context.Context, h omnpkg.Host, it *omnpkg.JournalItem, payload omnpkg.PayloadSource) error {
	undoAddonPlanUnprovenFiles(k.t, h, it, k.ws, k.paths)
	for _, path := range k.paths {
		name := filepath.Join(k.room, filepath.FromSlash(path))
		require.NoFileExists(k.t, name, "instrument: unproven file is still absent AFTER the actual apply Plan")
		b2ForeignFile(k.t, name, undoAddonStrayBytes)
		require.Equal(k.t, undoAddonStrayBytes, string(fileBytes(k.t, name)), "instrument: actual unverified file exists before the real Write and Undo")
	}
	return k.ItemKind.Write(ctx, h, it, payload)
}

// oracle: CA78/80/123. The plan is durable BEFORE the unproven files exist,
// with no corresponding done entry. A real apply then creates a distinct
// verified file and (person mode) an agent; automatic mode fails later at the
// real agent-publication filesystem boundary. No fabricated response, no
// direct kind.Undo call, no rewriting/deleting a done receipt to hide proof.
func undoAddonRealUnverified(t *testing.T, automatic bool, paths []string) undoAddonUnverifiedSetup {
	t.Helper()
	f := newUndoRouteFixture(t, 1)
	owner, ok := omnpkg.KindOf(omnpkg.ElementTypeWorkspace)
	require.True(t, ok, "instrument: workspace dependency is registered")
	work, ok := omnpkg.KindOf(omnpkg.ElementTypeWorkFiles)
	require.True(t, ok, "instrument: use the real registered work-files kind, not a fake Undo")
	checker, ok := work.(omnpkg.ChangeChecker)
	require.True(t, ok, "instrument: preserve the real work-files person-Undo footprint")
	reporter, ok := work.(omnpkg.ResultReporter)
	require.True(t, ok, "instrument: preserve the real work-files result readback")
	room := filepath.Join(f.api.homePath, "workspaces", f.ws)
	packageT5.Kinds = []omnpkg.ItemKind{
		undoAddonExistingOwner{ItemKind: owner, id: f.ws},
		undoAddonAfterPlanWork{ItemKind: work, ChangeChecker: checker, ResultReporter: reporter,
			t: t, ws: f.ws, room: room, paths: paths},
	}

	got := callPackageImport(t, f.api, undoAddonUnverifiedBundle(t, f.ws, paths))
	require.Equal(t, http.StatusCreated, got.Code, "fixture: stage an actual agents/work-files bundle; body=%s", got.Body)
	f.id = decodePreview(t, got.Body).StagingId
	// Existing-owner planning opens the real workspace room, not just its record.
	// Unproven files are seeded only by the actual apply's pre-Write hook above.
	require.NoError(t, os.MkdirAll(room, 0o700), "instrument: existing owner's real workspace room exists before planning")
	verified := filepath.Join(room, "work", undoAddonVerifiedWorkName)
	require.NoFileExists(t, verified, "instrument: only the upcoming real write can create the verified control")
	if automatic {
		packageT5.PublishRename = func(_, _ string) error {
			require.Equal(t, "verified import control\n", string(fileBytes(t, verified)), "instrument: late apply fault reached AFTER actual work-files write")
			return errors.New("CANARY_UNVERIFIED_LATE_PUBLICATION_FAILURE")
		}
	} else {
		applied := callPackageApply(t, f.api, f.id, b2ApplyBody(t, f.ws))
		require.Equal(t, http.StatusOK, applied.Code, "fixture: actual import commits before person Undo; body=%s", applied.Body)
		res := decodeApplyResult(t, applied)
		require.Len(t, res.Created, 1, "instrument: exactly one newly imported agent")
		require.Equal(t, "b2-source-00", res.Created[0].SourceId)
		require.Equal(t, "Unverified fixture agent", res.Created[0].Name)
		f.ids, f.names = []string{res.Created[0].NewId}, []string{res.Created[0].Name}
		require.Equal(t, "verified import control\n", string(fileBytes(t, verified)), "instrument: actual work-files writer created its verified control")
	}
	return undoAddonUnverifiedSetup{f: f, room: room, ref: "workspace:" + f.ws}
}

func undoAddonPlanUnprovenFiles(t *testing.T, h omnpkg.Host, it *omnpkg.JournalItem, ws string, paths []string) {
	t.Helper()
	require.Equal(t, omnpkg.RunOpApply, h.Run().Op, "CA173 O3: inspect the actual non-preview apply, never a fixture-created plan")
	plan, ok := h.Run().Targets.(*omnpkg.ImportPlan)
	require.True(t, ok, "instrument: actual apply still exposes its real merged plan")
	require.Len(t, plan.Items, 1, "fixture dependency introduces no removable workspace item")
	require.Equal(t, plan.Items[0].Identity, it.Identity, "instrument: inspect the Identity the actual Write uses")
	require.Equal(t, plan.Items[0].Receipts, it.Receipts, "instrument: inspect that same apply's receipt log")
	require.NotEmpty(t, it.Identity)
	require.Contains(t, it.Receipts, it.Identity, "CA173.6: receipt name isolates this apply Identity")
	require.Equal(t, omnpkg.ItemStateApplying, it.State, "instrument: loop reached Write after applying checkpoint")
	require.Equal(t, omnpkg.ElementTypeWorkFiles, it.Kind)
	require.Equal(t, "work_files:"+ws+"/work", it.Ref, "CA123: exercise a real owned ref containing a slash")
	require.Equal(t, "workspace:"+ws, it.Owner)
	require.Equal(t, ws, it.Target, "instrument: the owner predates this import")
	entries := make([]string, 0, 1+len(paths))
	entries = append(entries, "f\t\t"+undoAddonVerifiedWorkName)
	for _, path := range paths {
		require.True(t, strings.HasPrefix(path, "work/"), "fixture paths use CA123's owner-relative work folder")
		entries = append(entries, "f\t\t"+strings.TrimPrefix(path, "work/"))
	}
	log := h.Run().Receipts(it)
	// CA173 addendum 7 O3: the real non-preview Plan supplies this receipt.
	// W1/CA173.6 specify membership, not order (lead R2 disposition, 8 Dec).
	// Exact multiset equality still rejects missing, extra or duplicate entries;
	// a membership/count difference is a product finding, never repaired here.
	planned, err := log.Planned()
	require.NoError(t, err)
	require.ElementsMatch(t, entries, planned, "CA173 O3: real Plan persists exactly the bundle candidates, with no extras or duplicates, BEFORE seeding unproven files")
	done, err := log.Completed()
	require.NoError(t, err)
	require.Empty(t, done, "instrument: no done entry can authorize removal of an unproven file")
}

func undoAddonUnverifiedBundle(t *testing.T, ws string, paths []string) []byte {
	t.Helper()
	parts, doc := b2GatewayParts(t, []string{"Unverified fixture agent"}, 1)
	files, ok := doc["files"].(map[string]any)
	require.True(t, ok)
	elements, ok := doc["elements"].([]map[string]any)
	require.True(t, ok)
	counts, ok := doc["counts"].(map[string]int)
	require.True(t, ok)
	add := func(path, body string) {
		raw := []byte(body)
		parts = append(parts, tarPart{name: path, body: raw})
		files[path] = map[string]any{"sha256": sha256hex(raw), "size": len(raw)}
	}
	base := "omnipus/workspaces/" + ws + "/"
	ownerFiles := []string{base + "workspace.json", base + "delegation.json"}
	add(ownerFiles[0], `{"name":"Existing owner","status":"active","core_team":[],"builtin_members":[]}`)
	add(ownerFiles[1], "[]")
	elements = append(elements, map[string]any{"type": "workspace", "schema": 1, "source_id": ws,
		"name": "Existing owner", "files": ownerFiles})
	workFiles := make([]string, 0, 1+len(paths))
	workFiles = append(workFiles, base+"work/"+undoAddonVerifiedWorkName)
	add(workFiles[0], "verified import control\n")
	for _, path := range paths {
		name := base + path
		workFiles = append(workFiles, name)
		add(name, undoAddonStrayBytes)
	}
	doc["elements"] = append(elements, map[string]any{"type": "work_files", "schema": 1, "source_id": ws + "/work",
		"name": "Work files", "owner": "workspace:" + ws, "files": workFiles})
	counts["workspace"], counts["work_files"] = 1, 1
	return b2GatewayRender(t, parts, doc)
}
