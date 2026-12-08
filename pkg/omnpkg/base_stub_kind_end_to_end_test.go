package omnpkg_test

// Oracle: /workspace/logs/1094/spec-base.md, BASE DONE item 4 (806–811),
// S5 R1–R6, S8 E/P/W/U, S9, retained S-08/S-10–13/S-18 and T04/T08/T09/T14.
// This is deliberately RED if a required landed loop is missing. A direct
// call to a fixture's Plan/Write/Undo is NOT a substitute for that loop.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func TestBaseStubKindEndToEnd(t *testing.T) {
	t.Logf("execution: HEAVY_SLOT=%s; base=20f69ffd2a6737c841e62bad71589b06754ec112; on 20f69ffd2, not on the landing tip e40535d38", os.Getenv("HEAVY_SLOT"))
	t.Run("selection_dependency_cycle_and_owned_part", baseGateSelection)
	t.Run("catalog_through_everything_has_each_root_once", baseGateCatalogSelection)
	// CA ruling 91: catalog is the engine consumer above. HTTP 501 stubs
	// belong to TestBaseNoStubAtCut, not this BASE DONE gate.
	t.Run("review_uses_the_same_kind_selection", baseGateReview)
	t.Run("plan_stale_rejects_changed_selection_before_bundle_publication", baseGatePlanStale)
	t.Run("export_upload_preserves_refs_owners_requires_and_exact_payload", baseGateExportUpload)
	t.Run("preview_and_replan_replace_engine", baseGatePreviewReplace)
	t.Run("apply_both_phases", baseGateApplyPhases)
	t.Run("live_person_undo_keeps_edited_child_and_owner", baseGatePersonEdited)
	t.Run("live_person_undo_owned_then_cleaner_then_owner", baseGatePersonClean)
	t.Run("live_person_undo_cleaner_even_without_owned_items", baseGatePersonNoOwned)
	t.Run("live_automatic_undo_cleaner_even_without_owned_items", baseGateAutomaticNoOwned)
	t.Run("replan_replace_bound_digest", func(t *testing.T) {
		t.Fatal("BLOCKED: generic replan digest binding not implemented (POST import/{id}/preview returns not_built; no exported engine digest entry) — required by spec-base.md:580,811")
	})
	baseGateCrashRows(t)
}

func baseGatePick() omnpkg.Selection {
	return omnpkg.Selection{
		Scope: omnpkg.ScopePick,
		Roots: []omnpkg.ElementRef{
			{Type: baseGateRoot, ID: "project"}, {Type: baseGatePhase, ID: "workflow"},
			{Type: baseGatePlain, ID: "server"}, {Type: baseGateMerge, ID: "list"},
		},
		Types: []string{omnpkg.IncludeMemory}, TypesGiven: true,
	}
}

func baseGateSelection(t *testing.T) {
	cases := []struct {
		name   string
		modify func(*omnpkg.Selection)
		refs   []string
		reason string
	}{
		{"dependency_cycle_and_owner_qualification", nil, []string{
			"base_gate_root:project", "base_gate_owned:project/note", "base_gate_dep:helper",
			"base_gate_phase:workflow", "base_gate_plain:server", "base_gate_merge:list",
		}, ""},
		{"excluded_dependency_is_not_expanded", func(s *omnpkg.Selection) {
			s.Roots = []omnpkg.ElementRef{{Type: baseGatePhase, ID: "workflow"}}
			s.Exclude = []omnpkg.ElementRef{{Type: baseGateDep, ID: "helper"}}
			s.Types = nil
		}, []string{"base_gate_phase:workflow"}, ""},
		{"excluded_owner_cannot_return_through_cycle_or_keep_owned_part", func(s *omnpkg.Selection) {
			s.Exclude = []omnpkg.ElementRef{{Type: baseGateRoot, ID: "project"}}
			s.Types = nil
		}, []string{"base_gate_dep:helper", "base_gate_phase:workflow", "base_gate_plain:server", "base_gate_merge:list"}, ""},
		{"excluded_owned_part_leaves_owner_and_dependency", func(s *omnpkg.Selection) {
			s.Exclude = []omnpkg.ElementRef{{Type: baseGateOwned, ID: "project/note"}}
		}, []string{"base_gate_root:project", "base_gate_dep:helper", "base_gate_phase:workflow", "base_gate_plain:server", "base_gate_merge:list"}, ""},
		{"explicit_empty_types_contains_no_owned_part", func(s *omnpkg.Selection) { s.Types = []string{} },
			[]string{"base_gate_root:project", "base_gate_dep:helper", "base_gate_phase:workflow", "base_gate_plain:server", "base_gate_merge:list"}, ""},
		{"owned_kind_is_not_a_root", func(s *omnpkg.Selection) {
			s.Roots = []omnpkg.ElementRef{{Type: baseGateOwned, ID: "project/note"}}
		}, nil, "root_type_not_exportable"},
		{"unrelated_owned_exclusion_is_refused", func(s *omnpkg.Selection) {
			s.Exclude = []omnpkg.ElementRef{{Type: baseGateOwned, ID: "unselected/note"}}
		}, nil, "exclude_not_in_selection"},
		{"empty_roots_are_refused", func(s *omnpkg.Selection) { s.Roots = nil }, nil, "no_roots"},
		{"include_without_matching_owner_is_refused", func(s *omnpkg.Selection) {
			s.Roots = []omnpkg.ElementRef{{Type: baseGatePlain, ID: "server"}}
		}, nil, "owner_missing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := baseGateWorld(t)
			sel := baseGatePick()
			if tc.modify != nil {
				tc.modify(&sel)
			}
			got, err := omnpkg.ResolveSelection(h, h, sel)
			if tc.reason != "" {
				var pe *omnpkg.PackageError
				require.ErrorAs(t, err, &pe, "S5 refusal must remain a typed error")
				require.Equal(t, "export_selection_invalid", pe.Code)
				require.Equal(t, tc.reason, pe.Detail["reason"])
				require.Nil(t, got, "refusal must not return a usable selection")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.refs, baseGateResolvedRefs(got), "R2 fixed point, R3/R4 exclusions and R6 order")
			if tc.modify == nil {
				require.Equal(t, "base_gate_root:project", got.Items[1].Owner, "R4 owner-qualified owned part")
				require.False(t, got.Items[1].Root, "an owned part is never a chosen root")
				require.False(t, got.Items[2].Root, "dependency must be derived, not promoted to a root")
				require.Equal(t, []string{"base_gate_root:project", "base_gate_phase:workflow"}, got.Items[2].RequiredBy, "R2 every consumer; cycle must not duplicate helper")
			}
		})
	}
}

func baseGateResolvedRefs(rs *omnpkg.ResolvedSelection) []string {
	out := make([]string, 0, len(rs.Items))
	for _, item := range rs.Items {
		out = append(out, item.Ref.Type+":"+item.Ref.ID)
	}
	return out
}

// This drives the real catalog consumer, not a test-written catalog loop.
// It does not claim coverage of handlePackageCatalog, which is BLOCKED above.
func baseGateCatalogSelection(t *testing.T) {
	h := baseGateWorld(t)
	rs, err := omnpkg.ResolveSelection(h, h, omnpkg.Selection{Scope: omnpkg.ScopeEverything, TypesGiven: true, Types: []string{}})
	require.NoError(t, err)
	require.Equal(t, []string{"base_gate_root:project", "base_gate_dep:helper", "base_gate_phase:workflow", "base_gate_plain:server", "base_gate_merge:list"}, baseGateResolvedRefs(rs))
	for _, item := range rs.Items {
		require.True(t, item.Root, "every exportable root-eligible catalog entry is a root: %v", item.Ref)
		require.Empty(t, item.Owner, "owned catalog row must not become a root")
	}
}

func baseGateReview(t *testing.T) {
	h := baseGateWorld(t)
	plan, err := omnpkg.BuildExportPlan(h, h, baseGatePick(), time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("BLOCKED: generic review not implemented — required by spec-base.md:266,563,811; want selected kind rows, BuildExportPlan returned %v", err)
	}
	raw, err := json.Marshal(plan)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fields))
	if _, ok := fields["items"]; !ok {
		t.Fatal("BLOCKED: generic review items not implemented — required by spec-base.md:563,811; ExportPlan has no items")
	}
	want := []string{"base_gate_root:project", "base_gate_owned:project/note", "base_gate_dep:helper", "base_gate_phase:workflow", "base_gate_plain:server", "base_gate_merge:list"}
	got := make([]string, 0, len(plan.Items))
	if len(plan.Items) == 0 {
		got = nil
	}
	var total int64
	for _, row := range plan.Items {
		got = append(got, row.Ref)
	}
	require.Equal(t, want, got, "S5 R6: review rows, owned part immediately after owner")
	for i, ref := range want {
		bytes := int64(len("payload:" + ref + "\n"))
		require.Equal(t, bytes, plan.Items[i].Bytes, "review bytes for %s", ref)
		require.Equal(t, "export", plan.Items[i].Action)
		total += bytes
	}
	require.Equal(t, "base_gate_root:project", plan.Items[1].Owner)
	require.Equal(t, total, plan.SizeEstimateBytes(), "CA 73: selected payload only; no archive overhead")
}

func baseGatePlanStale(t *testing.T) {
	h := baseGateWorld(t)
	sel := omnpkg.Selection{Scope: omnpkg.ScopePick, Roots: []omnpkg.ElementRef{{Type: baseGateRoot, ID: "project"}}, TypesGiven: true}
	// Independent review shape from the fixture graph and S5 R2, not read
	// from an export result: project <-> helper, neither an owned part.
	digest := omnpkg.ShapeDigest(omnpkg.PlanShape{Elements: []omnpkg.ShapeElement{
		{Type: baseGateRoot, SourceID: "project", Requires: []string{"base_gate_dep:helper"}},
		{Type: baseGateDep, SourceID: "helper", Requires: []string{"base_gate_root:project"}},
	}})
	control, err := omnpkg.ExportToFile(context.Background(), h, h, sel, t.TempDir(), omnpkg.ExportOptions{PlanDigest: digest})
	require.NoError(t, err, "positive control: the promised shape is accepted")
	require.NotEmpty(t, control.Path)
	sel.Exclude = []omnpkg.ElementRef{{Type: baseGateDep, ID: "helper"}}
	dir := t.TempDir()
	got, err := omnpkg.ExportToFile(context.Background(), h, h, sel, dir, omnpkg.ExportOptions{PlanDigest: digest})
	var pe *omnpkg.PackageError
	require.ErrorAs(t, err, &pe)
	require.Equal(t, "plan_stale", pe.Code, "I17: shape changed, not a payload/selection error")
	require.Nil(t, got)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries, "plan_stale must happen before any bundle byte is published")
}

func baseGateExportUpload(t *testing.T) {
	h := baseGateWorld(t)
	file, err := omnpkg.ExportToFile(context.Background(), h, h, baseGatePick(), t.TempDir(), omnpkg.ExportOptions{})
	require.NoError(t, err)
	raw, err := os.ReadFile(file.Path)
	require.NoError(t, err)
	require.Equal(t, int64(len(raw)), file.Size)
	require.Equal(t, baseGateHash(raw), file.SHA256)
	ledger := omnpkg.NewDiskLedger(t.TempDir())
	dir := t.TempDir()
	up, err := omnpkg.StageUpload(context.Background(), bytes.NewReader(raw), dir, omnpkg.StageOptions{ContentLength: int64(len(raw)), Ledger: ledger})
	require.NoError(t, err, "format-3 bundle of registered non-agent kinds must stage")
	require.Zero(t, ledger.Reserved(), "the upload must release its disk claim")
	copied, err := os.ReadFile(up.PackagePath)
	require.NoError(t, err)
	require.Equal(t, raw, copied, "upload keeps exactly the exported package")
	wantRefs := []string{"base_gate_root:project", "base_gate_owned:project/note", "base_gate_dep:helper", "base_gate_phase:workflow", "base_gate_plain:server", "base_gate_merge:list"}
	m := up.Manifest
	require.Equal(t, 3, m.FormatVersion, "BASE-01 format switch; not the retained FormatVersion=2 constant")
	refs := make([]string, 0, len(m.Elements))
	if len(m.Elements) == 0 {
		refs = nil
	}
	for _, el := range m.Elements {
		refs = append(refs, el.Ref)
	}
	require.Equal(t, wantRefs, refs)
	require.Equal(t, map[string]int{baseGateRoot: 1, baseGateOwned: 1, baseGateDep: 1, baseGatePhase: 1, baseGatePlain: 1, baseGateMerge: 1}, m.Counts)
	require.Equal(t, "base_gate_root:project", m.Elements[1].Owner)
	require.Equal(t, "project/note", m.Elements[1].SourceID)
	require.Equal(t, []string{"base_gate_dep:helper"}, m.Elements[0].Requires)
	require.Equal(t, []string{"base_gate_root:project"}, m.Elements[2].Requires)
	require.Equal(t, []string{"base_gate_dep:helper"}, m.Elements[3].Requires)
	payload, err := omnpkg.OpenDiskPayload(up.PayloadDir, m)
	require.NoError(t, err)
	defer func() { require.NoError(t, payload.Close()) }()
	wantPaths := make([]string, 0, len(m.Elements))
	if len(m.Elements) == 0 {
		wantPaths = nil
	}
	for _, el := range m.Elements {
		path := "omnipus/base_gate/" + el.Type + "/" + el.SourceID + "/data.txt"
		wantPaths = append(wantPaths, path)
		body := []byte("payload:" + el.Ref + "\n")
		require.Equal(t, []string{path}, el.Files)
		require.Equal(t, omnpkg.FileInfo{SHA256: baseGateHash(body), Size: int64(len(body))}, m.Files[path])
		r, err := payload.Open(path)
		require.NoError(t, err)
		got, readErr := io.ReadAll(r)
		require.NoError(t, errors.Join(readErr, r.Close()))
		require.Equal(t, body, got, "exact exported payload at %s", path)
	}
	require.ElementsMatch(t, wantPaths, up.Written, "all and only the selected kinds' files are unpacked")
	require.NoError(t, payload.VerifyAll(context.Background()))
}

func baseGateCrashRows(t *testing.T) {
	for _, row := range []struct{ name, source string }{
		{"W1_all_planned_before_first_side_effect", "454,1028"},
		{"W2_applying_marker_and_markerless_add", "447,455,1003–1008,1029"},
		{"W3_before_image_before_replace_write", "447,456,1030"},
		{"W3_replace_written_before_checkpoint", "447,456,1031–1032"},
		{"W4_written_result_rolling_back_not_completion", "457,490,1010–1015"},
		{"W4_written_result_edited_owned_item", "457,467–472"},
		{"W5_merge_done_receipts_only_not_candidates", "458,470,991–996"},
		{"W6_interrupted_person_undo_preserves_decisions", "459,478,516,1033–1035,1072–1075"},
	} {
		t.Run(row.name, func(t *testing.T) { baseGateRecoverCrash(t, row.name, row.source) })
	}
}

func baseGateRecoverCrash(t *testing.T, point, source string) {
	h := baseGateWorld(t)
	base := filepath.Join(h.Home(), "backups", ".staging")
	const id = "base-gate-crash"
	dir := filepath.Join(base, id)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	store, err := omnpkg.OpenDirStore(filepath.Join(dir, "private"))
	require.NoError(t, err)
	h.RunCtx.Private = store
	defer func() { require.NoError(t, store.Close()) }()
	j := baseGateCrashJournal(point)
	j.StagingID = id
	baseGateSeedCrash(t, h, &j, point)
	if point == "W4_written_result_rolling_back_not_completion" {
		for _, it := range j.Items {
			kind, ok := omnpkg.KindOf(it.Kind)
			require.True(t, ok)
			present, presentErr := kind.Present(context.Background(), h, it)
			require.NoError(t, presentErr)
			require.True(t, present, "instrument control: every phase is Present; rolling_back still forbids completion")
		}
	}
	require.NoError(t, omnpkg.WriteJournal(dir, j), "durable crash fixture, not a fake forward loop")
	persisted, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err)
	require.Equal(t, j, persisted, "crash precondition must survive a journal reopen")
	h.Run().Op, h.Run().UndoPolicy = omnpkg.RunOpRecover, j.UndoPolicy
	ops := &baseGateRecoveryOps{baseGateHost: h}
	rep := omnpkg.RecoverImports(context.Background(), base, ops)
	if len(rep.Failed) != 0 || len(rep.Errors) != 0 {
		t.Fatalf("BLOCKED: item-kind start-up recovery not implemented — required by spec-base.md:%s,811; want RolledBack=[%s], Failed=[], Errors=[]; got RolledBack=%v Failed=%v Errors=%v", source, id, rep.RolledBack, rep.Failed, rep.Errors)
	}
	require.Equal(t, []string{id}, rep.RolledBack, "every pre-commit W1–W6 state must recover backwards")
	require.Empty(t, rep.Finished, "Present does not turn a forward/rolling_back state into a committed import")
	require.Empty(t, ops.calls, "zero-agent item journal must not invoke agent inverses")
	baseGateAssertRecovered(t, h, j, point)
	again := omnpkg.RecoverImports(context.Background(), base, ops)
	require.Empty(t, again.RolledBack, "W6 inverse is idempotent on a second start")
	require.Empty(t, again.Finished)
	require.Empty(t, again.Failed)
	require.Empty(t, again.Errors)
	baseGateAssertRecovered(t, h, j, point)
}

func baseGateCrashJournal(point string) omnpkg.JournalFile {
	j := omnpkg.JournalFile{Version: 2, State: omnpkg.JournalStarted, Mode: "new", UndoPolicy: omnpkg.UndoAutomatic}
	for _, spec := range []struct {
		typ, id string
		phase   int
	}{
		{baseGateRoot, "project", 10}, {baseGateDep, "helper", 10},
		{baseGateOwned, "project/note", 20}, {baseGatePhase, "workflow", 30},
		{baseGatePhase, "workflow", 60}, {baseGatePlain, "server", 10}, {baseGateMerge, "list", 10},
	} {
		it := omnpkg.JournalItem{Ref: spec.typ + ":" + spec.id, Kind: spec.typ, Target: spec.id, Action: "add", State: "planned", Phase: spec.phase}
		if spec.typ != baseGatePlain && spec.typ != baseGateMerge {
			it.Identity = "minted-by-this-import-" + it.Ref
		}
		if spec.typ == baseGateOwned {
			it.Owner, it.OwnerTarget = "base_gate_root:project", "project"
		}
		j.Items = append(j.Items, it)
	}
	switch point {
	case "W2_applying_marker_and_markerless_add":
		j.Items[0].State, j.Items[5].State = "applying", "applying"
	case "W3_before_image_before_replace_write", "W3_replace_written_before_checkpoint":
		j.Items[5].State, j.Items[5].Action, j.Items[5].Before = "applying", "replace", "base-gate-before"
		j.Items[5].TargetRevision = baseGateHash([]byte("person's original"))
	case "W4_written_result_rolling_back_not_completion", "W4_written_result_edited_owned_item":
		j.State = omnpkg.JournalRollingBack
		for i := range j.Items {
			j.Items[i].State = "written"
		}
	case "W5_merge_done_receipts_only_not_candidates":
		j.Items[6].State, j.Items[6].Action, j.Items[6].Receipts = "written", "merge", "base-gate-receipts"
	case "W6_interrupted_person_undo_preserves_decisions":
		j.State, j.UndoPolicy = omnpkg.JournalRollingBack, omnpkg.UndoPerson
		j.Items[0].State, j.Items[2].State, j.Items[1].State = "kept", "kept", "undone"
		j.Items[0].KeptReason, j.Items[2].KeptReason = "holds_changed_item", "changed_since_import"
		for _, i := range []int{3, 4, 5} {
			j.Items[i].State = "written"
		}
		j.UndoMarks = omnpkg.UndoMarks{"fixture:base-gate-state/base_gate_dep/helper/phase-10": {""}}
	}
	return j
}

func baseGateSeedCrash(t *testing.T, h *baseGateHost, j *omnpkg.JournalFile, point string) {
	t.Helper()
	for i := range j.Items {
		it := &j.Items[i]
		if it.State != "planned" && it.State != "undone" && it.Receipts == "" {
			content := it.Identity + "\nimported content"
			if point == "W4_written_result_edited_owned_item" || it.State == "kept" {
				content = "edited after import"
			}
			if point == "W3_before_image_before_replace_write" {
				content = "person's original"
			}
			if point == "W3_replace_written_before_checkpoint" {
				content = "other writer's identical replacement"
			}
			// The durable E1 fingerprint is the write's original return, not
			// the later edit. E3/applying has no durable E1 evidence at all.
			if it.State != "applying" {
				it.WrittenFingerprint = baseGateHash([]byte(it.Identity + "\nimported content"))
			}
			baseGateSeed(t, h, *it, content)
		}
		if it.Before != "" {
			w, err := h.Run().Private.Create(it.Before)
			require.NoError(t, err)
			_, err = w.Write([]byte("person's original"))
			require.NoError(t, errors.Join(err, w.Close()))
		}
		if it.Receipts != "" {
			log := h.Run().Receipts(it)
			require.NoError(t, log.Plan([]string{"p", "q", "r"}))
			for _, name := range []string{"p", "q", "r"} {
				part := *it
				part.Target += "/" + name
				baseGateSeed(t, h, part, "value of "+name)
			}
			require.NoError(t, log.Done([]string{"q"}), "W5 only q is proven; p collision and r unrecorded must survive")
		}
	}
	if point == "W6_interrupted_person_undo_preserves_decisions" {
		for i := range j.Items {
			it := &j.Items[i]
			if it.State != "written" {
				continue
			}
			parts, err := baseGateLiveParts(h, *it)
			require.NoError(t, err)
			it.Approved = parts // persisted decide-pass specimen, never reclassified on restart
		}
	}
}

func baseGateAssertRecovered(t *testing.T, h *baseGateHost, j omnpkg.JournalFile, point string) {
	t.Helper()
	for _, it := range j.Items {
		if it.Receipts != "" {
			for _, name := range []string{"p", "q", "r"} {
				part := it
				part.Target += "/" + name
				raw, err := os.ReadFile(baseGateItemPath(h, part))
				if name == "q" {
					require.ErrorIs(t, err, os.ErrNotExist, "W5 only the completed addition is removable")
				} else {
					require.NoError(t, err, "W5 plan candidates are not evidence")
					require.Equal(t, "value of "+name, string(raw))
				}
			}
			continue
		}
		raw, err := os.ReadFile(baseGateItemPath(h, it))
		switch {
		case it.State == "kept":
			require.NoError(t, err, "W6 persisted person-undo decision must remain kept")
			require.Equal(t, "edited after import", string(raw))
		case it.State == "applying" && it.Identity == "":
			require.NoError(t, err, "P2/W2/W3: unprovable mutations are never removed/restored")
			switch point {
			case "W3_before_image_before_replace_write":
				require.Equal(t, "person's original", string(raw))
			case "W3_replace_written_before_checkpoint":
				require.Equal(t, "other writer's identical replacement", string(raw))
			default:
				require.Equal(t, "\nimported content", string(raw))
			}
		default:
			require.ErrorIs(t, err, os.ErrNotExist, "W1–W6: owned add removed exactly once, including edited adds and both phase items: %s/%d", it.Ref, it.Phase)
		}
	}
}
