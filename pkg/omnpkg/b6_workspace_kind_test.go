package omnpkg_test

// b6_workspace_kind_test.go — the workspace kind, export and check side
// (B6T-01, B6T-02 to B6T-05 in part; B6W-01 to B6W-03, B6W-06, B6W-08).
// Expected values come from the B6 spec (D6-1 to D6-3, D6-15), never from
// the code under test.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// b6NoFollow stands in for the base S6 capture: a link in any component is
// refused with details.check "link" and its target is never opened.
func b6NoFollow(t *testing.T) omnpkg.B6Capture {
	t.Helper()
	read := func(h omnpkg.Host, rel string) ([]byte, error) {
		cur := h.Home()
		parts := strings.Split(rel, "/")
		for i, p := range parts {
			cur = filepath.Join(cur, p)
			fi, err := os.Lstat(cur)
			if err != nil {
				return nil, err
			}
			if fi.Mode()&fs.ModeSymlink != 0 {
				return nil, &omnpkg.PackageError{Code: omnpkg.CodeAgentFileUnreadable, Detail: map[string]string{"check": omnpkg.CheckLink}}
			}
			if i == len(parts)-1 && !fi.Mode().IsRegular() {
				return nil, &omnpkg.PackageError{Code: omnpkg.CodeAgentFileUnreadable, Detail: map[string]string{"check": omnpkg.CheckNotRegular}}
			}
		}
		return os.ReadFile(cur)
	}
	return omnpkg.B6Capture{
		ReadMeta: read,
		ListDir: func(h omnpkg.Host, rel string) ([]fs.DirEntry, error) {
			return os.ReadDir(filepath.Join(h.Home(), filepath.FromSlash(rel)))
		},
		CaptureFile: func(h omnpkg.Host, rel, pkgPath string, mode int64) (omnpkg.BundleFile, error) {
			raw, err := read(h, rel)
			if err != nil {
				return omnpkg.BundleFile{}, err
			}
			return exampleCapture(pkgPath, raw, mode), nil
		},
		Bytes: func(_ omnpkg.Host, pkgPath string, data []byte, mode int64) (omnpkg.BundleFile, error) {
			return exampleCapture(pkgPath, data, mode), nil
		},
	}
}

// b6Team writes workspace ws1 "Acme": lead and writer are custom agents, jim
// is built-in; lines lead→writer and lead→jim; instructions.
func b6Team(t *testing.T, home string) {
	t.Helper()
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: "ws1", Name: "Acme", Description: "client work", Status: "active",
		CoreTeam: []string{"lead", "writer", "jim"}, Owner: "CANARY_OWNER",
		MemberConfigs: map[string]workspace.MemberConfig{
			"writer": {HiddenFromSidebar: true},
			"lead":   {Heartbeat: &workspace.MemberHeartbeat{Enabled: true, IntervalMinutes: 30, Body: "check in"}},
		},
	}))
	require.NoError(t, workspace.SaveDelegation(home, "ws1", []workspace.DelegationEdge{
		{FromAgent: "lead", ToAgent: "writer"}, {FromAgent: "lead", ToAgent: "jim"},
	}))
	require.NoError(t, workspace.WriteInstructions(home, "ws1", "# Acme"))
}

func b6Host(t *testing.T) *fakeHost {
	t.Helper()
	omnpkg.SetB6CaptureForTest(t, b6NoFollow(t))
	h := newFakeHost(t)
	h.CoreAgents["jim"] = true
	return h
}

func b6File(t *testing.T, el omnpkg.BundleElement, path string) []byte {
	t.Helper()
	for _, f := range el.Files {
		if f.Path == path {
			rc, err := f.Open()
			require.NoError(t, err)
			defer rc.Close()
			raw, err := io.ReadAll(rc)
			require.NoError(t, err)
			return raw
		}
	}
	t.Fatalf("no file %s in %v", path, el.Element.Files)
	return nil
}

func TestB6WorkspaceKind_Registered(t *testing.T) {
	k, ok := omnpkg.KindOf(omnpkg.ElementTypeWorkspace)
	require.True(t, ok)
	info := k.Info()
	assert.Equal(t, []int{omnpkg.PhaseBeforeAgents, omnpkg.PhaseWorkspace, omnpkg.PhaseLast}, info.Phases)
	assert.Equal(t, 0, info.MaxPerBundle, "several workspaces per bundle (D6-14)")
	assert.Empty(t, info.OwnerTypes)
	for _, typ := range []string{omnpkg.ElementTypeWorkFiles, omnpkg.ElementTypeKnowledge} {
		owned, ok := omnpkg.KindOf(typ)
		require.True(t, ok, typ)
		assert.Equal(t, []string{omnpkg.ElementTypeWorkspace}, owned.Info().OwnerTypes, typ)
		assert.Greater(t, owned.Info().Order, info.Order, "an owned kind sorts after its owner")
	}
}

// B6W-03, D6-2/D6-3, DB6 S-03: the excluded member writer leaves the team,
// its settings and its line; jim is named in builtin_members and the
// builtin_agent row; the record never carries owner or id.
func TestB6WorkspaceCollect_ExcludedMemberAndBuiltin(t *testing.T) {
	h := b6Host(t)
	b6Team(t, h.Home())
	h.RunCtx = &omnpkg.RunContext{Op: omnpkg.RunOpExport, Selection: &omnpkg.ResolvedSelection{
		Items: []omnpkg.ResolvedItem{
			{Ref: omnpkg.ElementRef{Type: omnpkg.ElementTypeWorkspace, ID: "ws1"}, Root: true},
			{Ref: omnpkg.ElementRef{Type: omnpkg.ElementTypeAgent, ID: "lead"}},
		},
		Excluded: []omnpkg.ElementRef{{Type: omnpkg.ElementTypeAgent, ID: "writer"}},
	}}
	k, _ := omnpkg.KindOf(omnpkg.ElementTypeWorkspace)
	capt, err := k.Collect(context.Background(), h, []omnpkg.ElementRef{{Type: omnpkg.ElementTypeWorkspace, ID: "ws1"}})
	require.NoError(t, err)
	require.Len(t, capt.Elements, 1)
	el := capt.Elements[0]
	assert.Equal(t, "workspace:ws1", el.Element.Ref)
	assert.Equal(t, []string{"agent:lead"}, el.Element.Requires)
	assert.ElementsMatch(t, []string{
		"omnipus/workspaces/ws1/workspace.json", "omnipus/workspaces/ws1/AGENT.md", "omnipus/workspaces/ws1/delegation.json",
	}, el.Element.Files)

	var rec map[string]any
	require.NoError(t, json.Unmarshal(b6File(t, el, "omnipus/workspaces/ws1/workspace.json"), &rec))
	assert.Equal(t, []any{"lead", "jim"}, rec["core_team"])
	assert.Equal(t, []any{"jim"}, rec["builtin_members"])
	assert.NotContains(t, rec, "owner")
	assert.NotContains(t, rec, "id")
	mc, ok := rec["member_configs"].(map[string]any)
	require.True(t, ok)
	assert.Contains(t, mc, "lead")
	assert.NotContains(t, mc, "writer", "settings of an excluded member are dropped")

	var lines []workspace.DelegationEdge
	require.NoError(t, json.Unmarshal(b6File(t, el, "omnipus/workspaces/ws1/delegation.json"), &lines))
	assert.Equal(t, []workspace.DelegationEdge{{FromAgent: "lead", ToAgent: "jim"}}, lines)
	assert.Equal(t, "# Acme", string(b6File(t, el, "omnipus/workspaces/ws1/AGENT.md")))

	var builtinRow *omnpkg.LeftOutItem
	for i := range capt.LeftOut {
		if capt.LeftOut[i].Reason == "builtin_agent" {
			builtinRow = &capt.LeftOut[i]
		}
	}
	require.NotNil(t, builtinRow)
	assert.Equal(t, []string{"jim"}, builtinRow.Items)
	require.Len(t, capt.Rows, 1)
	assert.Equal(t, 1, capt.Rows[0].Counts["members"])
	assert.Equal(t, 1, capt.Rows[0].Counts["delegation_lines"])
	for _, row := range capt.LeftOut {
		assert.NotContains(t, row.Message, "CANARY_OWNER")
	}
}

// D6-3: AGENT.md is absent when the instructions are empty.
func TestB6WorkspaceCollect_EmptyInstructionsNoFile(t *testing.T) {
	h := b6Host(t)
	b6Team(t, h.Home())
	require.NoError(t, workspace.WriteInstructions(h.Home(), "ws1", ""))
	k, _ := omnpkg.KindOf(omnpkg.ElementTypeWorkspace)
	capt, err := k.Collect(context.Background(), h, []omnpkg.ElementRef{{Type: omnpkg.ElementTypeWorkspace, ID: "ws1"}})
	require.NoError(t, err)
	assert.NotContains(t, capt.Elements[0].Element.Files, "omnipus/workspaces/ws1/AGENT.md")
}

// A linked AGENT.md refuses the export with reason
// instructions_unreadable; the target's content never appears.
func TestB6WorkspaceCollect_LinkedInstructionsRefused(t *testing.T) {
	h := b6Host(t)
	b6Team(t, h.Home())
	secret := filepath.Join(h.Home(), "credentials.json")
	require.NoError(t, os.WriteFile(secret, []byte("CANARY_VAULT"), 0o600))
	agentMD := filepath.Join(h.Home(), "workspaces", "ws1", "AGENT.md")
	require.NoError(t, os.Remove(agentMD))
	if err := os.Symlink(secret, agentMD); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	k, _ := omnpkg.KindOf(omnpkg.ElementTypeWorkspace)
	_, err := k.Collect(context.Background(), h, []omnpkg.ElementRef{{Type: omnpkg.ElementTypeWorkspace, ID: "ws1"}})
	var pe *omnpkg.PackageError
	require.True(t, errors.As(err, &pe), "err = %v", err)
	assert.Equal(t, omnpkg.CodeWorkspaceNotExportable, pe.Code)
	assert.Equal(t, omnpkg.WorkspaceReasonInstructionsUnreadable, pe.Detail["reason"])
	assert.NotContains(t, err.Error(), "CANARY_VAULT")
}

// B6W-01: custom members only, no repeats over two workspaces.
func TestB6WorkspaceDependencies_CustomMembersOnce(t *testing.T) {
	h := b6Host(t)
	b6Team(t, h.Home())
	require.NoError(t, workspace.SaveRecord(h.Home(), workspace.Workspace{ID: "ws2", Name: "Beta", Status: "active", CoreTeam: []string{"jim", "lead", "ed"}}))
	k, _ := omnpkg.KindOf(omnpkg.ElementTypeWorkspace)
	deps, err := k.Dependencies(h, []omnpkg.ElementRef{{Type: omnpkg.ElementTypeWorkspace, ID: "ws1"}, {Type: omnpkg.ElementTypeWorkspace, ID: "ws2"}})
	require.NoError(t, err)
	ids := make([]string, 0, len(deps))
	for _, d := range deps {
		assert.Equal(t, omnpkg.ElementTypeAgent, d.Type)
		ids = append(ids, d.ID)
	}
	assert.Equal(t, []string{"lead", "writer", "ed"}, ids)

	require.NoError(t, workspace.SaveRecord(h.Home(), workspace.Workspace{ID: "ws3", Name: "Solo", Status: "active", CoreTeam: []string{"jim"}}))
	deps, err = k.Dependencies(h, []omnpkg.ElementRef{{Type: omnpkg.ElementTypeWorkspace, ID: "ws3"}})
	require.NoError(t, err)
	assert.Empty(t, deps, "zero custom members is valid")
}

func TestB6WorkspaceCatalog_ListsAllAndUnreadable(t *testing.T) {
	h := b6Host(t)
	b6Team(t, h.Home())
	require.NoError(t, os.WriteFile(filepath.Join(h.Home(), "workspaces", "bad.json"), []byte("{"), 0o600))
	k, _ := omnpkg.KindOf(omnpkg.ElementTypeWorkspace)
	items, err := k.Catalog(h)
	require.NoError(t, err)
	byID := map[string]omnpkg.CatalogItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	require.Contains(t, byID, "ws1")
	assert.True(t, byID["ws1"].Exportable)
	assert.ElementsMatch(t, []string{"agent:lead", "agent:writer"}, byID["ws1"].Requires)
	assert.Equal(t, "The workspace is not included; its agents travel only if chosen.", byID["ws1"].ExcludeEffect)
	require.Contains(t, byID, "bad")
	assert.False(t, byID["bad"].Exportable)
	// Contract: a catalog item's reason is plain English, shown as-is,
	// never a code.
	assert.Equal(t, "The settings of this workspace could not be read, so it can't be exported now.", byID["bad"].Reason)
}

// b6Payload is a map-backed PayloadSource.
type b6Payload map[string][]byte

func (p b6Payload) Open(path string) (io.ReadCloser, error) {
	raw, ok := p[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(strings.NewReader(string(raw))), nil
}

func (p b6Payload) Size(path string) (int64, bool) {
	raw, ok := p[path]
	return int64(len(raw)), ok
}

func (p b6Payload) Paths() []string {
	out := make([]string, 0, len(p))
	for k := range p {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// b6Bundle is a valid workspace element (DB6-4 "valid") and its manifest:
// agents lead and writer bundled, jim a claimed built-in.
func b6Bundle() (omnpkg.ManifestElement, *omnpkg.Manifest, b6Payload) {
	base := "omnipus/workspaces/ws1/"
	el := omnpkg.ManifestElement{
		Type: omnpkg.ElementTypeWorkspace, Schema: 1, SourceID: "ws1", Ref: "workspace:ws1",
		Files: []string{base + "workspace.json", base + "AGENT.md", base + "delegation.json"},
	}
	m := &omnpkg.Manifest{Elements: []omnpkg.ManifestElement{
		{Type: omnpkg.ElementTypeAgent, SourceID: "lead"}, {Type: omnpkg.ElementTypeAgent, SourceID: "writer"}, el,
	}}
	p := b6Payload{
		base + "workspace.json":  []byte(`{"name":"Acme","status":"active","core_team":["lead","writer","jim"],"builtin_members":["jim"]}`),
		base + "AGENT.md":        []byte("# Acme"),
		base + "delegation.json": []byte(`[{"from_agent":"lead","to_agent":"writer"}]`),
	}
	return el, m, p
}

// B6W-08 and DB6-4: each refusal names its reason; the valid bundle passes.
func TestB6WorkspaceCheck(t *testing.T) {
	k, _ := omnpkg.KindOf(omnpkg.ElementTypeWorkspace)
	el, m, p := b6Bundle()
	require.NoError(t, k.Check(el, m, p), "valid bundle")

	rec := "omnipus/workspaces/ws1/workspace.json"
	lines := "omnipus/workspaces/ws1/delegation.json"
	cases := []struct {
		name, file, body, code, reason string
	}{
		{"owner key", rec, `{"name":"Acme","status":"active","core_team":[],"owner":"x"}`, omnpkg.CodeInvalidElement, "field"},
		{"unknown key", rec, `{"name":"Acme","status":"active","core_team":[],"pinned":true}`, omnpkg.CodeInvalidElement, "field"},
		{"builtin not in team", rec, `{"name":"Acme","status":"active","core_team":["lead"],"builtin_members":["jim"]}`, omnpkg.CodeInvalidElement, "builtin_members"},
		{"builtin unsorted", rec, `{"name":"Acme","status":"active","core_team":["zed","jim"],"builtin_members":["zed","jim"]}`, omnpkg.CodeInvalidElement, "builtin_members"},
		{"empty name", rec, `{"name":"  ","status":"active","core_team":[]}`, omnpkg.CodeInvalidElement, "field"},
		{"name 201 bytes", rec, `{"name":"` + strings.Repeat("a", 201) + `","status":"active","core_team":[]}`, omnpkg.CodeInvalidElement, "field"},
		{"description 2001 bytes", rec, `{"name":"A","description":"` + strings.Repeat("d", 2001) + `","status":"active","core_team":[]}`, omnpkg.CodeInvalidElement, "field"},
		{"line mode boss", lines, `[{"from_agent":"lead","to_agent":"writer","modes":["boss"]}]`, omnpkg.CodeInvalidElement, "delegation"},
		{"cycle", lines, `[{"from_agent":"lead","to_agent":"writer"},{"from_agent":"writer","to_agent":"lead"}]`, omnpkg.CodeInvalidElement, "delegation_cycle"},
		{"instructions 262145 bytes", "omnipus/workspaces/ws1/AGENT.md", strings.Repeat("a", 262145), omnpkg.CodeInvalidElement, "too_large"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			el, m, p := b6Bundle()
			p[c.file] = []byte(c.body)
			err := k.Check(el, m, p)
			var pe *omnpkg.PackageError
			require.True(t, errors.As(err, &pe), "err = %v", err)
			assert.Equal(t, c.code, pe.Code)
			assert.Equal(t, c.reason, pe.Detail["reason"], fmt.Sprint(pe.Detail))
		})
	}
	t.Run("instructions exactly 262144 bytes accepted", func(t *testing.T) {
		el, m, p := b6Bundle()
		p["omnipus/workspaces/ws1/AGENT.md"] = []byte(strings.Repeat("a", 262144))
		require.NoError(t, k.Check(el, m, p))
	})
	t.Run("member neither bundled nor claimed is not a refusal (left out at Plan)", func(t *testing.T) {
		el, m, p := b6Bundle()
		p[rec] = []byte(`{"name":"Acme","status":"active","core_team":["lead","ghost"]}`)
		require.NoError(t, k.Check(el, m, p))
	})
	t.Run("schema 2", func(t *testing.T) {
		el, m, p := b6Bundle()
		el.Schema = 2
		assert.Equal(t, omnpkg.CodeElementSchemaTooNew, omnpkg.CodeOf(k.Check(el, m, p)))
	})
	t.Run("file outside its layout", func(t *testing.T) {
		el, m, p := b6Bundle()
		el.Files = append(el.Files, "omnipus/workspaces/ws1/extra.json")
		assert.Equal(t, omnpkg.CodeInvalidElement, omnpkg.CodeOf(k.Check(el, m, p)))
	})
}

// Owned: work files only when files are included; knowledge only with knowledge.
func TestB6OwnedByIncludeOptions(t *testing.T) {
	h := b6Host(t)
	b6Team(t, h.Home())
	require.NoError(t, os.MkdirAll(filepath.Join(workspace.WorkDir(h.Home(), "ws1"), "kb", ".obsidian"), 0o700))
	owner := omnpkg.ElementRef{Type: omnpkg.ElementTypeWorkspace, ID: "ws1"}
	wf, _ := omnpkg.KindOf(omnpkg.ElementTypeWorkFiles)
	kn, _ := omnpkg.KindOf(omnpkg.ElementTypeKnowledge)

	got, err := wf.Owned(h, owner, []string{omnpkg.IncludeFiles})
	require.NoError(t, err)
	assert.Equal(t, []omnpkg.ElementRef{{Type: omnpkg.ElementTypeWorkFiles, ID: "ws1/work"}}, got)
	got, err = wf.Owned(h, owner, []string{omnpkg.IncludeKnowledge})
	require.NoError(t, err)
	assert.Empty(t, got)

	got, err = kn.Owned(h, owner, []string{omnpkg.IncludeKnowledge})
	require.NoError(t, err)
	assert.Equal(t, []omnpkg.ElementRef{{Type: omnpkg.ElementTypeKnowledge, ID: "ws1/kb"}}, got)
	got, err = kn.Owned(h, owner, nil)
	require.NoError(t, err)
	assert.Empty(t, got)
}

// D6-3, F07: kb.json carries the folder and its marker folders, so an empty
// .obsidian arrives; notes travel only when work files are not selected.
func TestB6KnowledgeCollect_DescriptorAndNotes(t *testing.T) {
	h := b6Host(t)
	b6Team(t, h.Home())
	work := workspace.WorkDir(h.Home(), "ws1")
	require.NoError(t, os.MkdirAll(filepath.Join(work, "kb", ".obsidian"), 0o700))
	ref := omnpkg.ElementRef{Type: omnpkg.ElementTypeKnowledge, ID: "ws1/kb"}
	kn, _ := omnpkg.KindOf(omnpkg.ElementTypeKnowledge)

	h.RunCtx = &omnpkg.RunContext{Selection: &omnpkg.ResolvedSelection{Items: []omnpkg.ResolvedItem{
		{Ref: ref}, {Ref: omnpkg.ElementRef{Type: omnpkg.ElementTypeWorkFiles, ID: "ws1/work"}},
	}}}
	capt, err := kn.Collect(context.Background(), h, []omnpkg.ElementRef{ref})
	require.NoError(t, err)
	require.Len(t, capt.Elements, 1)
	el := capt.Elements[0]
	assert.Equal(t, "workspace:ws1", el.Element.Owner)
	assert.Equal(t, []string{"omnipus/workspaces/ws1/kb/1.json"}, el.Element.Files, "notes travel with the work files")
	assert.JSONEq(t, `{"folder":"kb","markers":[".obsidian"]}`, string(b6File(t, el, "omnipus/workspaces/ws1/kb/1.json")))
}

// The knowledge base that is the work folder itself has id
// "<ws>/." and folder "."; "." is never a path step the capture is asked to
// open (the reader sees only real folder names under work/).
func TestB6KnowledgeRootBase_DotIsNeverAPathStep(t *testing.T) {
	h := newFakeHost(t)
	b6Team(t, h.Home())
	work := workspace.WorkDir(h.Home(), "ws1")
	require.NoError(t, os.MkdirAll(filepath.Join(work, ".omnipus-vault"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(work, "notes"), 0o700))
	c := b6NoFollow(t)
	var asked []string
	list := c.ListDir
	c.ListDir = func(hh omnpkg.Host, rel string) ([]fs.DirEntry, error) {
		asked = append(asked, rel)
		return list(hh, rel)
	}
	omnpkg.SetB6CaptureForTest(t, c)
	h.CoreAgents["jim"] = true

	kn, _ := omnpkg.KindOf(omnpkg.ElementTypeKnowledge)
	owned, err := kn.Owned(h, omnpkg.ElementRef{Type: omnpkg.ElementTypeWorkspace, ID: "ws1"}, []string{omnpkg.IncludeKnowledge})
	require.NoError(t, err)
	require.Equal(t, []omnpkg.ElementRef{{Type: omnpkg.ElementTypeKnowledge, ID: "ws1/."}}, owned)

	h.RunCtx = &omnpkg.RunContext{Selection: &omnpkg.ResolvedSelection{Items: []omnpkg.ResolvedItem{
		{Ref: owned[0]}, {Ref: omnpkg.ElementRef{Type: omnpkg.ElementTypeWorkFiles, ID: "ws1/work"}},
	}}}
	capt, err := kn.Collect(context.Background(), h, owned)
	require.NoError(t, err)
	assert.JSONEq(t, `{"folder":".","markers":[".omnipus-vault"]}`, string(b6File(t, capt.Elements[0], "omnipus/workspaces/ws1/kb/1.json")))
	require.NotEmpty(t, asked)
	for _, rel := range asked {
		for _, step := range strings.Split(rel, "/") {
			assert.NotEqual(t, ".", step, "listing asked for a dot step: %q", rel)
			assert.NotEqual(t, "..", step, "listing asked for a dot-dot step: %q", rel)
		}
	}
}

// The installed runtimes folder work/.omnipus is out of every export.
// Normal work files next to it are carried; each runtime is a
// not_carried row by name; nothing under a runtime is listed or read.
func TestB6WorkFilesCollect_InstalledRuntimesLeftOut(t *testing.T) {
	h := newFakeHost(t)
	b6Team(t, h.Home())
	work := workspace.WorkDir(h.Home(), "ws1")
	// The installed runtimes live at their keyed place outside the working
	// folder: <data>/toolchains/environment/local/workspaces/<id>/work/env.
	envRoot := filepath.Join(h.Home(), "toolchains", "environment", "local", "workspaces", "ws1", "work", "env")
	for rel, body := range map[string]string{
		"notes/a.md": "note",
		"report.txt": "report",
	} {
		p := filepath.Join(work, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
	}
	for rel, body := range map[string]string{
		"libreoffice/program/soffice": "CANARY_RUNTIME",
		"python/bin/python3":          "CANARY_RUNTIME",
		"env.lock":                    "lock",
	} {
		p := filepath.Join(envRoot, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
	}
	c := b6NoFollow(t)
	var listed, captured []string
	list, capture := c.ListDir, c.CaptureFile
	c.ListDir = func(hh omnpkg.Host, rel string) ([]fs.DirEntry, error) {
		listed = append(listed, rel)
		return list(hh, rel)
	}
	c.CaptureFile = func(hh omnpkg.Host, rel, pkgPath string, mode int64) (omnpkg.BundleFile, error) {
		captured = append(captured, rel)
		return capture(hh, rel, pkgPath, mode)
	}
	omnpkg.SetB6CaptureForTest(t, c)

	wf, _ := omnpkg.KindOf(omnpkg.ElementTypeWorkFiles)
	capt, err := wf.Collect(context.Background(), h, []omnpkg.ElementRef{{Type: omnpkg.ElementTypeWorkFiles, ID: "ws1/work"}})
	require.NoError(t, err)
	require.Len(t, capt.Elements, 1)
	assert.Equal(t, []string{"omnipus/workspaces/ws1/work/notes/a.md", "omnipus/workspaces/ws1/work/report.txt"}, capt.Elements[0].Element.Files)

	var runtimes []string
	for _, row := range capt.LeftOut {
		if row.Reason == omnpkg.LeftOutReasonNotCarried {
			runtimes = append(runtimes, row.Items...)
			assert.Contains(t, row.Message, "reinstalled on the other computer")
		}
	}
	assert.Equal(t, []string{"libreoffice", "python"}, runtimes)

	for _, rel := range captured {
		assert.NotContains(t, rel, "/.omnipus", "a file under the runtimes folder was read: %s", rel)
	}
	for _, rel := range listed {
		if strings.Contains(rel, "/.omnipus") {
			assert.Contains(t, []string{"workspaces/ws1/work/.omnipus", "workspaces/ws1/work/.omnipus/env"}, rel,
				"only the runtimes folder and env are listed, never inside a runtime")
		}
	}
	for _, row := range capt.LeftOut {
		assert.NotContains(t, row.Message, "CANARY_RUNTIME")
	}
}
