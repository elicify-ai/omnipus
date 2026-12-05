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
// writes/removal. All work-files methods (including Plan, Write, Changed and
// Undo), the gateway and the ImportLoop remain the registered production ones.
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
	packageT5.Kinds = []omnpkg.ItemKind{undoAddonExistingOwner{ItemKind: owner, id: f.ws}, work}

	got := callPackageImport(t, f.api, undoAddonUnverifiedBundle(t, f.ws, paths))
	require.Equal(t, http.StatusCreated, got.Code, "fixture: stage an actual agents/work-files bundle; body=%s", got.Body)
	f.id = decodePreview(t, got.Body).StagingId
	room := filepath.Join(f.api.homePath, "workspaces", f.ws)
	// Existing-owner planning opens the real workspace room, not just its record.
	// Only the empty room exists now; unproven files still follow the plan receipt.
	require.NoError(t, os.MkdirAll(room, 0o700), "instrument: existing owner's real workspace room exists before planning")
	undoAddonPlanUnprovenFiles(t, f, paths)
	for _, path := range paths {
		b2ForeignFile(t, filepath.Join(room, filepath.FromSlash(path)), undoAddonStrayBytes)
	}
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

func undoAddonPlanUnprovenFiles(t *testing.T, f *undoRouteFixture, paths []string) {
	t.Helper()
	m, _, _, src, err := readStagedPackageAll(filepath.Join(f.dir(), packageFileInStaging))
	require.NoError(t, err, "instrument: open the real staged bundle")
	defer func() { require.NoError(t, src.Close()) }()
	k, err := f.api.planKindsWith(context.Background(), "undo-route-user", omnpkg.RunOpApply, "new", f.dir(), nil, m, src, false)
	require.NoError(t, err, "instrument: real work-files Plan for an existing owner")
	defer k.close()
	require.Len(t, k.plan.Items, 1, "fixture dependency introduces no removable workspace item")
	it := k.plan.Items[0]
	require.Equal(t, omnpkg.ElementTypeWorkFiles, it.Kind)
	require.Equal(t, "work_files:"+f.ws+"/work", it.Ref, "CA123: exercise a real owned ref containing a slash")
	require.Equal(t, "workspace:"+f.ws, it.Owner)
	require.Equal(t, f.ws, it.Target, "instrument: the owner predates this import")
	entries := make([]string, 0, 1+len(paths))
	entries = append(entries, "f\t\t"+undoAddonVerifiedWorkName)
	for _, path := range paths {
		require.True(t, strings.HasPrefix(path, "work/"), "fixture paths use CA123's owner-relative work folder")
		entries = append(entries, "f\t\t"+strings.TrimPrefix(path, "work/"))
	}
	log := k.host.Run().Receipts(&it)
	require.NoError(t, log.Plan(entries), "instrument: persist the candidate paths BEFORE seeding unproven files")
	planned, err := log.Planned()
	require.NoError(t, err)
	require.Equal(t, entries, planned, "instrument: reopen actual durable candidate receipt")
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
