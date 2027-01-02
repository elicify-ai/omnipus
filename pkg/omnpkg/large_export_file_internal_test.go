package omnpkg

// large_export_file_internal_test.go — ExportToFile (large files DLJ-1,
// DLJ-2, DLJ-4, base R5, LJ-12 clean stop) over test kinds and real agent
// capture. Internal: the kind registry is swapped per test (withOnlyKinds).

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// efKind is a test kind that also captures: Collect returns, per ref, one
// element with one file (size bytes, through CaptureBytes), the refs it uses
// as requires and its owner, if any.
type efKind struct {
	ItemKind
	info  KindInfo
	deps  map[ElementRef][]ElementRef
	owned map[ElementRef][]ElementRef
	size  int
	// checkErr, when set, is what Check returns (an export check refusal).
	checkErr error
}

func (k efKind) Info() KindInfo                      { return k.info }
func (k efKind) Catalog(Host) ([]CatalogItem, error) { return nil, nil }

func (k efKind) Dependencies(_ Host, chosen []ElementRef) ([]ElementRef, error) {
	var out []ElementRef
	for _, c := range chosen {
		out = append(out, k.deps[c]...)
	}
	return out, nil
}

func (k efKind) Owned(_ Host, owner ElementRef, types []string) ([]ElementRef, error) {
	for _, t := range types {
		if t == k.info.IncludeOption {
			return k.owned[owner], nil
		}
	}
	return nil, nil
}

func (k efKind) Collect(_ context.Context, h Host, refs []ElementRef) (KindCapture, error) {
	var kc KindCapture
	for _, r := range refs {
		body := bytes.Repeat([]byte(r.ID[:1]), k.size)
		f, err := CaptureBytes(h, "omnipus/test/"+r.Type+"/"+r.ID+"/data.txt", body, 0o644)
		if err != nil {
			return kc, err
		}
		el := ManifestElement{Type: r.Type, Schema: 1, SourceID: r.ID, Name: r.ID}
		for _, d := range k.deps[r] {
			el.Requires = append(el.Requires, refText(d))
		}
		for owner, parts := range k.owned {
			for _, p := range parts {
				if p == r {
					el.Owner = refText(owner)
				}
			}
		}
		kc.Elements = append(kc.Elements, BundleElement{Element: el, Files: []BundleFile{f}})
	}
	return kc, nil
}

func (k efKind) Check(ManifestElement, *Manifest, PayloadSource) error { return k.checkErr }

type efHost struct {
	resolveHost
	rc *RunContext
}

func (h efHost) Run() *RunContext { return h.rc }

type efSource struct {
	resolveSource
	homes map[string]string
}

func (s efSource) AgentHomeDir(id string) (string, error) { return s.homes[id], nil }

// efWorld: agents a ("alpha") and b ("Bravo") with a SOUL.md each, core
// agents core1 ("core") and core2 ("aaa", first by name); skills s1 and s2 (s2 uses s1); memory owned by agents.
func efWorld(t *testing.T, memSize int, memCheck ...error) (efHost, efSource) {
	t.Helper()
	cfg := &config.Config{}
	cfg.Agents.List = []config.AgentConfig{{ID: "a"}, {ID: "b"}, {ID: "core1"}, {ID: "core2"}}
	src := efSource{
		resolveSource: resolveSource{names: map[string]string{"a": "alpha", "b": "Bravo", "core1": "core", "core2": "aaa"}, core: map[string]bool{"core1": true, "core2": true}},
		homes:         map[string]string{},
	}
	for _, id := range []string{"a", "b", "core1", "core2"} {
		home := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(home, AgentSoulName), []byte("You are "+id+"."), 0o600))
		src.homes[id] = home
	}
	skill := efKind{info: KindInfo{Type: ElementTypeSkill, Order: OrderSkill}, size: 10,
		deps: map[ElementRef][]ElementRef{tref("skill", "s2"): {tref("skill", "s1")}}}
	mem := efKind{info: KindInfo{Type: ElementTypeAgentMemory, Order: OrderAgentMemory, OwnerTypes: []string{ElementTypeAgent}, IncludeOption: IncludeMemory},
		size:  memSize,
		owned: map[ElementRef][]ElementRef{tref("agent", "a"): {tref("agent_memory", "a")}, tref("agent", "b"): {tref("agent_memory", "b")}}}
	if len(memCheck) > 0 {
		mem.checkErr = memCheck[0]
	}
	withOnlyKinds(t, skill, mem)
	h := efHost{resolveHost: resolveHost{cfg: cfg, core: map[string]bool{"core1": true, "core2": true}, builtins: map[string]bool{}}, rc: &RunContext{}}
	return h, src
}

// efDirEntries lists the run folder's top-level names.
func efDirEntries(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

func efManifest(t *testing.T, path string) *Manifest {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()
	rep, err := ExtractPackage(context.Background(), f, ExtractOptions{})
	require.NoError(t, err)
	return rep.Manifest
}

func efCode(t *testing.T, err error, code string) {
	t.Helper()
	require.Error(t, err)
	require.Equal(t, code, CodeOf(err), "got %v", err)
}

func efRefs(m *Manifest) []string {
	out := make([]string, 0, len(m.Elements))
	for _, el := range m.Elements {
		out = append(out, el.Ref)
	}
	return out
}

func TestLJExportToFile(t *testing.T) {
	ctx := context.Background()
	agentsWithMemory := Selection{AgentIDs: []string{"b", "a"}, Types: []string{IncludeMemory}, TypesGiven: true}

	t.Run("agents_and_owned_memory_bundle_in_resolved_order", func(t *testing.T) {
		h, src := efWorld(t, 10)
		dir := t.TempDir()
		got, err := ExportToFile(ctx, h, src, agentsWithMemory, dir, ExportOptions{})
		require.NoError(t, err)
		require.Equal(t, filepath.Join(dir, ExportBundleName), got.Path)
		require.NotContains(t, efDirEntries(t, dir), ExportPartName, "the part file is renamed")
		raw, err := os.ReadFile(got.Path)
		require.NoError(t, err)
		sum := sha256.Sum256(raw)
		require.Equal(t, int64(len(raw)), got.Size)
		require.Equal(t, hex.EncodeToString(sum[:]), got.SHA256)
		require.Equal(t, []string{"a", "b"}, got.AgentIDs, "B2 order: alpha, Bravo")
		require.Equal(t, map[string]int{ElementTypeAgent: 2, ElementTypeAgentMemory: 2}, got.Counts)
		require.NotEmpty(t, got.Digest)
		m := efManifest(t, got.Path)
		require.Equal(t, FormatVersionItems, m.FormatVersion)
		require.Equal(t, []string{"agent:a", "agent_memory:a", "agent:b", "agent_memory:b"}, efRefs(m),
			"resolved order: agents in B2 order, each owned part right after its owner")
		require.Equal(t, "agent:a", m.Elements[1].Owner)
		require.Equal(t, "agent:b", m.Elements[3].Owner)
		require.Equal(t, RunOpExport, h.rc.Op)
		require.Equal(t, []string{"a", "b"}, h.rc.Selection.AgentIDs, "the kinds read the resolved selection")
	})

	t.Run("same_captures_same_digest_and_plan_digest_match_passes", func(t *testing.T) {
		h, src := efWorld(t, 10)
		first, err := ExportToFile(ctx, h, src, agentsWithMemory, t.TempDir(), ExportOptions{})
		require.NoError(t, err)
		h2, src2 := efWorld(t, 10)
		second, err := ExportToFile(ctx, h2, src2, agentsWithMemory, t.TempDir(), ExportOptions{PlanDigest: first.Digest})
		require.NoError(t, err)
		require.Equal(t, first.Digest, second.Digest)
	})

	t.Run("plan_digest_differs_plan_stale_before_any_bundle_byte", func(t *testing.T) {
		h, src := efWorld(t, 10)
		dir := t.TempDir()
		_, err := ExportToFile(ctx, h, src, agentsWithMemory, dir, ExportOptions{PlanDigest: strings.Repeat("0", 64)})
		efCode(t, err, CodePlanStale)
		require.NotContains(t, efDirEntries(t, dir), ExportPartName)
		require.NotContains(t, efDirEntries(t, dir), ExportBundleName)
	})

	t.Run("core_agent_refused_in_selection_order_nothing_written", func(t *testing.T) {
		h, src := efWorld(t, 10)
		dir := t.TempDir()
		_, err := ExportToFile(ctx, h, src, Selection{AgentIDs: []string{"core2", "a", "core1"}}, dir, ExportOptions{})
		efCode(t, err, CodeCoreAgentNotExportable)
		var pe *PackageError
		require.True(t, errors.As(err, &pe))
		require.Equal(t, "core2", pe.Detail["agent_id"], "selection order: the resolver puts core agents first by ID (core1)")
		require.NotContains(t, efDirEntries(t, dir), ExportBundleName)
	})

	t.Run("R5_excluded_dependency_dropped_from_requires_and_listed", func(t *testing.T) {
		h, src := efWorld(t, 10)
		dir := t.TempDir()
		sel := Selection{Scope: ScopePick, Roots: []ElementRef{tref("skill", "s2")}, Exclude: []ElementRef{tref("skill", "s1")}}
		got, err := ExportToFile(ctx, h, src, sel, dir, ExportOptions{})
		require.NoError(t, err)
		m := efManifest(t, got.Path)
		require.Equal(t, []string{"skill:s2"}, efRefs(m))
		require.Empty(t, m.Elements[0].Requires, "requires keeps only included refs")
		var row *LeftOutItem
		for i := range got.LeftOut {
			if got.LeftOut[i].Reason == LeftOutReasonExcludedByUser {
				row = &got.LeftOut[i]
			}
		}
		require.NotNil(t, row, "one excluded_by_user row")
		require.Equal(t, "skill:s1", row.Ref)
		require.Empty(t, m.Selection.Exclude)
		raw, err := os.ReadFile(got.Path)
		require.NoError(t, err)
		decoder, err := zstd.NewReader(bytes.NewReader(raw))
		require.NoError(t, err)
		defer decoder.Close()
		plain, readErr := io.ReadAll(decoder)
		require.NoError(t, readErr)
		require.True(t, bytes.Contains(plain, []byte("omnipus/test/skill/s2/data.txt")), "the scan sees the retained skill's tar entry")
		require.False(t, bytes.Contains(bytes.ToLower(plain), []byte("s1")), "the removed skill's name is absent from every tar header and payload")
		require.Empty(t, got.AgentIDs)
	})

	t.Run("captures_beyond_the_memory_budget_go_to_the_private_store", func(t *testing.T) {
		h, src := efWorld(t, 5<<20) // two 5 MiB memory captures: the second exceeds 8 MiB
		dir := t.TempDir()
		got, err := ExportToFile(ctx, h, src, agentsWithMemory, dir, ExportOptions{})
		require.NoError(t, err)
		ents, err := os.ReadDir(filepath.Join(dir, ExportPrivateDir))
		require.NoError(t, err)
		require.NotEmpty(t, ents, "capture files live in dir/private")
		require.Equal(t, 2, got.Counts[ElementTypeAgentMemory])
	})

	t.Run("cancelled_context_stops_with_nothing_written", func(t *testing.T) {
		h, src := efWorld(t, 10)
		dir := t.TempDir()
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		_, err := ExportToFile(cctx, h, src, agentsWithMemory, dir, ExportOptions{})
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, efDirEntries(t, dir))
	})

	t.Run("export_check_refusal_removes_the_part_file", func(t *testing.T) {
		h, src := efWorld(t, 10, newErr(CodeNotAPackage, "reason", "test kind refuses"))
		dir := t.TempDir()
		_, err := ExportToFile(ctx, h, src, agentsWithMemory, dir, ExportOptions{})
		efCode(t, err, CodeNotAPackage)
		require.NotContains(t, efDirEntries(t, dir), ExportPartName, "the part file is removed on a refusal")
		require.NotContains(t, efDirEntries(t, dir), ExportBundleName)
	})

	t.Run("a_run_with_another_op_is_refused", func(t *testing.T) {
		h, src := efWorld(t, 10)
		h.rc.Op = RunOpReview
		_, err := ExportToFile(ctx, h, src, agentsWithMemory, t.TempDir(), ExportOptions{})
		require.Error(t, err)
	})
}
