package omnpkg_test

// base_interface_examples_test.go — DBASE-8, the consumer contract examples
// of INTERFACE DONE item 4 (base spec r3 Part 5). Each example is a small kind
// written the way a lane writes its kind, against the declarations only, and
// run against the fake Host. If a lane could not express its need with the
// interface, an example here would not compile or would fail.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// exampleBase answers every ItemKind method with nothing; each example
// overrides the methods it shows.
type exampleBase struct{ info omnpkg.KindInfo }

func (b exampleBase) Info() omnpkg.KindInfo                           { return b.info }
func (exampleBase) Catalog(omnpkg.Host) ([]omnpkg.CatalogItem, error) { return nil, nil }
func (exampleBase) Dependencies(omnpkg.Host, []omnpkg.ElementRef) ([]omnpkg.ElementRef, error) {
	return nil, nil
}
func (exampleBase) Owned(omnpkg.Host, omnpkg.ElementRef, []string) ([]omnpkg.ElementRef, error) {
	return nil, nil
}
func (exampleBase) Collect(context.Context, omnpkg.Host, []omnpkg.ElementRef) (omnpkg.KindCapture, error) {
	return omnpkg.KindCapture{}, nil
}
func (exampleBase) Check(omnpkg.ManifestElement, *omnpkg.Manifest, omnpkg.PayloadSource) error {
	return nil
}
func (exampleBase) Plan(context.Context, omnpkg.Host, []omnpkg.ManifestElement, omnpkg.PayloadSource, bool) (omnpkg.KindPlan, error) {
	return omnpkg.KindPlan{}, nil
}
func (exampleBase) Write(context.Context, omnpkg.Host, *omnpkg.JournalItem, omnpkg.PayloadSource) error {
	return nil
}
func (exampleBase) Publish(context.Context, omnpkg.Host, *omnpkg.JournalItem) error { return nil }
func (exampleBase) Undo(context.Context, omnpkg.Host, omnpkg.JournalItem) error     { return nil }
func (exampleBase) Present(context.Context, omnpkg.Host, omnpkg.JournalItem) (bool, error) {
	return false, nil
}

// (1) and (6): a memory kind whose Plan maps another bundled agent through
// TargetOf, and which cleans its data under every imported agent.
type exampleMemory struct {
	exampleBase
	cleaned *[]string
}

func (exampleMemory) Plan(_ context.Context, h omnpkg.Host, els []omnpkg.ManifestElement, _ omnpkg.PayloadSource, _ bool) (omnpkg.KindPlan, error) {
	var plan omnpkg.KindPlan
	for _, el := range els {
		owner, _ := h.Run().Targets.TargetOf(el.Owner)
		author, ok := h.Run().Targets.TargetOf("agent:editor") // a note written by another bundled agent
		if !ok {
			author = "imported"
		}
		plan.Items = append(plan.Items, omnpkg.JournalItem{
			Ref: el.Ref, Kind: el.Type, Target: owner, Action: omnpkg.ItemActionAdd,
			State: omnpkg.ItemStatePlanned, Phase: omnpkg.PhaseAgentsPending, Owner: el.Owner, OwnerTarget: owner,
		})
		plan.Rows = append(plan.Rows, omnpkg.ItemRow{Ref: el.Ref, Kind: el.Type, Owner: el.Owner, Details: []string{"author " + author}})
	}
	return plan, nil
}

func (m exampleMemory) CleanOwned(_ context.Context, _ omnpkg.Host, owner omnpkg.ElementRef, ownerTarget string) error {
	*m.cleaned = append(*m.cleaned, owner.Type+":"+owner.ID+"->"+ownerTarget)
	return nil
}

// (2): a workspace kind whose Collect leaves an excluded member out of the
// team it writes, reading the resolved selection from the run.
type exampleWorkspace struct{ exampleBase }

func (exampleWorkspace) Collect(_ context.Context, h omnpkg.Host, refs []omnpkg.ElementRef) (omnpkg.KindCapture, error) {
	excluded := map[omnpkg.ElementRef]bool{}
	for _, r := range h.Run().Selection.Excluded {
		excluded[r] = true
	}
	var team []string
	for _, member := range []string{"a", "b"} {
		if !excluded[omnpkg.ElementRef{Type: omnpkg.ElementTypeAgent, ID: member}] {
			team = append(team, member)
		}
	}
	record, err := json.Marshal(map[string]any{"core_team": team})
	if err != nil {
		return omnpkg.KindCapture{}, err
	}
	var capt omnpkg.KindCapture
	for _, ref := range refs {
		capt.Elements = append(capt.Elements, omnpkg.BundleElement{
			Element: omnpkg.ManifestElement{Type: ref.Type, SourceID: ref.ID, Ref: ref.Type + ":" + ref.ID},
			Files:   []omnpkg.BundleFile{exampleCapture("omnipus/workspaces/"+ref.ID+"/workspace.json", record, 0o644)},
		})
	}
	return capt, nil
}

// (4): a skill kind whose Plan reads a replace decision and fills the
// target's expected revision.
type exampleSkill struct{ exampleBase }

func (exampleSkill) Plan(_ context.Context, h omnpkg.Host, els []omnpkg.ManifestElement, _ omnpkg.PayloadSource, _ bool) (omnpkg.KindPlan, error) {
	var plan omnpkg.KindPlan
	for _, el := range els {
		it := omnpkg.JournalItem{Ref: el.Ref, Kind: el.Type, Target: el.SourceID, Action: omnpkg.ItemActionAdd, State: omnpkg.ItemStatePlanned}
		if d, ok := h.Run().Decisions[el.Ref]; ok && d.Action == omnpkg.ItemActionReplace {
			it.Action = omnpkg.ItemActionReplace
			it.Target = d.TargetID
			it.TargetRevision = "rev-7" // the revision read from the store at plan time
		}
		plan.Items = append(plan.Items, it)
	}
	return plan, nil
}

// (5): an MCP server kind that writes all its items in one config write.
type exampleConnector struct{ exampleBase }

func (exampleConnector) WriteBatch(_ context.Context, h omnpkg.Host, items []*omnpkg.JournalItem, _ omnpkg.PayloadSource) error {
	if err := h.UpdateConfig(func(*config.Config) error { return nil }); err != nil {
		return err
	}
	for _, it := range items {
		it.State = omnpkg.ItemStateWritten
		if err := h.Checkpoint(it); err != nil {
			return err
		}
	}
	return nil
}

var (
	_ omnpkg.ItemKind     = exampleMemory{}
	_ omnpkg.OwnedCleaner = exampleMemory{}
	_ omnpkg.ItemKind     = exampleWorkspace{}
	_ omnpkg.ItemKind     = exampleSkill{}
	_ omnpkg.ItemKind     = exampleConnector{}
	_ omnpkg.BatchWriter  = exampleConnector{}
)

// (7): a BundleFile with SHA256 over an immutable capture, built the way
// CaptureBytes will build it.
func exampleCapture(path string, data []byte, mode int64) omnpkg.BundleFile {
	captured := append([]byte(nil), data...)
	sum := sha256.Sum256(captured)
	return omnpkg.BundleFile{
		Path: path, Mode: mode, Size: int64(len(captured)), SHA256: hex.EncodeToString(sum[:]),
		Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(captured)), nil },
	}
}

func checkDBASE8(t *testing.T) {
	ctx := context.Background()

	t.Run("memory_plan_maps_another_agent_through_TargetOf", func(t *testing.T) {
		h := newFakeHost(t)
		h.RunCtx = &omnpkg.RunContext{Op: omnpkg.RunOpApply, Mode: "new",
			Targets: fakeTargets{"agent:writer": "w-new", "agent:editor": "e-new"}}
		plan, err := exampleMemory{}.Plan(ctx, h, []omnpkg.ManifestElement{{
			Type: omnpkg.ElementTypeAgentMemory, SourceID: "writer", Ref: "agent_memory:writer", Owner: "agent:writer",
		}}, nil, false)
		require.NoError(t, err)
		require.Len(t, plan.Items, 1)
		require.Equal(t, "w-new", plan.Items[0].OwnerTarget)
		require.Equal(t, []string{"author e-new"}, plan.Rows[0].Details)
	})

	t.Run("workspace_collect_leaves_out_an_excluded_member", func(t *testing.T) {
		h := newFakeHost(t)
		h.RunCtx = &omnpkg.RunContext{Op: omnpkg.RunOpExport, Selection: &omnpkg.ResolvedSelection{
			Scope:    omnpkg.ScopeWorkspace,
			Excluded: []omnpkg.ElementRef{{Type: omnpkg.ElementTypeAgent, ID: "b"}},
		}}
		capt, err := exampleWorkspace{}.Collect(ctx, h, []omnpkg.ElementRef{{Type: omnpkg.ElementTypeWorkspace, ID: "w1"}})
		require.NoError(t, err)
		require.Len(t, capt.Elements, 1)
		rc, err := capt.Elements[0].Files[0].Open()
		require.NoError(t, err)
		raw, err := io.ReadAll(rc)
		require.NoError(t, err)
		require.NoError(t, rc.Close())
		require.JSONEq(t, `{"core_team":["a"]}`, string(raw), "the excluded member b is not in the team")
	})

	t.Run("work_files_item_carries_owner_target_and_owner_qualified_id", func(t *testing.T) {
		sourceID := omnpkg.OwnedSourceID("w1", "docs")
		it := omnpkg.JournalItem{
			Ref: omnpkg.ElementTypeWorkFiles + ":" + sourceID, Kind: omnpkg.ElementTypeWorkFiles,
			Target: "ws-new/docs", Action: omnpkg.ItemActionAdd, State: omnpkg.ItemStatePlanned,
			Phase: omnpkg.PhaseBeforeAgents, Owner: "workspace:w1", OwnerTarget: "ws-new",
		}
		raw, err := json.Marshal(it)
		require.NoError(t, err)
		require.JSONEq(t, `{"ref":"work_files:w1/docs","kind":"work_files","target":"ws-new/docs","action":"add",`+
			`"state":"planned","phase":10,"owner":"workspace:w1","owner_target":"ws-new"}`, string(raw))
	})

	t.Run("skill_plan_reads_a_replace_decision", func(t *testing.T) {
		h := newFakeHost(t)
		h.RunCtx = &omnpkg.RunContext{Op: omnpkg.RunOpReplan, Mode: "replace",
			Decisions: map[string]omnpkg.Decision{"skill:notes": {Action: omnpkg.ItemActionReplace, TargetID: "notes-local"}}}
		plan, err := exampleSkill{}.Plan(ctx, h, []omnpkg.ManifestElement{
			{Type: omnpkg.ElementTypeSkill, SourceID: "notes", Ref: "skill:notes"},
			{Type: omnpkg.ElementTypeSkill, SourceID: "todo", Ref: "skill:todo"},
		}, nil, true)
		require.NoError(t, err)
		require.Equal(t, omnpkg.ItemActionReplace, plan.Items[0].Action)
		require.Equal(t, "notes-local", plan.Items[0].Target)
		require.Equal(t, "rev-7", plan.Items[0].TargetRevision)
		require.Equal(t, omnpkg.ItemActionAdd, plan.Items[1].Action, "no decision: add as new")
		require.Empty(t, plan.Items[1].TargetRevision)
	})

	t.Run("batch_writer_connector_writes_once_and_checkpoints_each", func(t *testing.T) {
		h := newFakeHost(t)
		items := []*omnpkg.JournalItem{
			{Ref: "connector:github", Kind: omnpkg.ElementTypeConnector, State: omnpkg.ItemStatePlanned},
			{Ref: "connector:linear", Kind: omnpkg.ElementTypeConnector, State: omnpkg.ItemStatePlanned},
		}
		require.NoError(t, exampleConnector{}.WriteBatch(ctx, h, items, nil))
		require.Equal(t, 1, h.ConfigUpdates, "one config write for the phase")
		require.Len(t, h.Checkpoints, 2)
		for _, cp := range h.Checkpoints {
			require.Equal(t, omnpkg.ItemStateWritten, cp.State)
		}
	})

	t.Run("owned_cleaner_runs_for_an_agent_without_memory", func(t *testing.T) {
		var cleaned []string
		k := exampleMemory{cleaned: &cleaned}
		require.NoError(t, k.CleanOwned(ctx, newFakeHost(t), omnpkg.ElementRef{Type: omnpkg.ElementTypeAgent, ID: "writer"}, "w-new"))
		require.Equal(t, []string{"agent:writer->w-new"}, cleaned)
	})

	t.Run("bundle_file_sha256_matches_its_capture", func(t *testing.T) {
		data := []byte("# Notes\n")
		bf := exampleCapture("omnipus/skills/notes/SKILL.md", data, 0o644)
		rc, err := bf.Open()
		require.NoError(t, err)
		got, err := io.ReadAll(rc)
		require.NoError(t, err)
		require.NoError(t, rc.Close())
		sum := sha256.Sum256(got)
		require.Equal(t, bf.SHA256, hex.EncodeToString(sum[:]))
		require.Equal(t, int64(len(data)), bf.Size)
		require.Len(t, bf.SHA256, 64)
	})
}
