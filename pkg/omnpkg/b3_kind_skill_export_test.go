package omnpkg_test

// b3_kind_skill_export_test.go — B3T-01, B3T-03, B3T-04: the skill kind's
// export side (dependencies, catalog, element, tar modes, left-out rows)
// and its reader rule, against a real skills folder under the fake Host's
// home.

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func skillKindUnderTest(t *testing.T) omnpkg.ItemKind {
	t.Helper()
	k, ok := omnpkg.KindOf(omnpkg.ElementTypeSkill)
	require.True(t, ok, "the skill kind registers itself")
	return k
}

// writeSkill installs a skill folder the way a person's install leaves it.
func writeSkill(t *testing.T, home, slug string, files map[string]string, exec ...string) {
	t.Helper()
	dir := filepath.Join(home, "skills", slug)
	if _, ok := files["SKILL.md"]; !ok {
		files["SKILL.md"] = "---\nname: " + slug + "\ndescription: Notes about " + slug + ".\n---\n# " + slug + "\n\nBody.\n"
	}
	for rel, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		mode := os.FileMode(0o644)
		for _, e := range exec {
			if e == rel {
				mode = 0o755
			}
		}
		require.NoError(t, os.WriteFile(p, []byte(body), mode))
		require.NoError(t, os.Chmod(p, mode))
	}
}

func TestB3SkillKindInfo(t *testing.T) {
	info := skillKindUnderTest(t).Info()
	require.Equal(t, omnpkg.ElementTypeSkill, info.Type)
	require.Equal(t, "omnipus/skills/", info.Prefix)
	require.EqualValues(t, 10<<20, info.MaxFileBytes)
	require.Equal(t, omnpkg.OrderSkill, info.Order)
	require.Equal(t, omnpkg.PhaseBeforeAgents, info.WritePhase)
	require.Equal(t, omnpkg.PhaseBeforeAgents, info.PublishPhase)
	require.Equal(t, "skill files", info.FreeTextNoun)
	require.Equal(t, []string{omnpkg.LeftOutTypeSkill}, info.ClaimsLeftOut)
	require.Empty(t, info.OwnerTypes)
}

func b3Host(t *testing.T) *fakeHost {
	h := newFakeHost(t)
	writeSkill(t, h.HomeDir, "notes", map[string]string{"ref/a.md": "A"})
	writeSkill(t, h.HomeDir, "tools", map[string]string{"scripts/run.sh": "#!/bin/sh\necho hi\n", ".cache/x.txt": "x"}, "scripts/run.sh")
	writeSkill(t, h.HomeDir, "research", map[string]string{})
	h.BuiltinSkill["research"] = true
	h.Records["w1"] = []byte(`{"id":"w1","skills":["Notes","research","ghost","tools","notes"]}`)
	return h
}

func TestB3SkillDependencies(t *testing.T) {
	h := b3Host(t)
	got, err := skillKindUnderTest(t).Dependencies(h, []omnpkg.ElementRef{{Type: omnpkg.ElementTypeAgent, ID: "w1"}, {Type: omnpkg.ElementTypeConnector, ID: "x"}})
	require.NoError(t, err)
	require.Equal(t, []omnpkg.ElementRef{{Type: "skill", ID: "notes"}, {Type: "skill", ID: "tools"}}, got,
		"by installed slug, built-ins and missing names never follow, no duplicates")
}

func TestB3SkillCatalog(t *testing.T) {
	h := b3Host(t)
	items, err := skillKindUnderTest(t).Catalog(h)
	require.NoError(t, err)
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ID)
		require.True(t, it.Exportable)
		require.Equal(t, "skill:"+it.ID, it.Ref)
	}
	require.Equal(t, []string{"notes", "tools"}, ids)
}

func TestB3SkillCollect(t *testing.T) {
	h := b3Host(t)
	h.RunCtx.Selection = &omnpkg.ResolvedSelection{
		AgentIDs: []string{"w1"},
		Items:    []omnpkg.ResolvedItem{{Ref: omnpkg.ElementRef{Type: "skill", ID: "tools"}, RequiredBy: []string{"agent:w1"}}},
	}
	kc, err := skillKindUnderTest(t).Collect(context.Background(), h, []omnpkg.ElementRef{{Type: "skill", ID: "tools"}, {Type: "skill", ID: "notes"}})
	require.NoError(t, err)
	require.Len(t, kc.Elements, 2)
	notes, tools := kc.Elements[0], kc.Elements[1]
	require.Equal(t, "notes", notes.Element.SourceID)
	require.Equal(t, "skill:tools", tools.Element.Ref)
	require.Equal(t, []string{"omnipus/skills/tools/scripts/run.sh"}, tools.Element.Executable)
	for _, f := range tools.Files {
		require.True(t, strings.HasPrefix(f.Path, "omnipus/skills/tools/"))
		require.NotContains(t, f.Path, ".cache", "hidden files never travel")
		require.NotContains(t, f.Path, ".omnipus", "control files never travel")
		want := int64(0o644)
		if f.Path == "omnipus/skills/tools/scripts/run.sh" {
			want = 0o755
		}
		require.Equal(t, want, f.Mode, f.Path)
		r, err := f.Open()
		require.NoError(t, err)
		b, err := io.ReadAll(r)
		require.NoError(t, err)
		require.NoError(t, r.Close())
		require.EqualValues(t, f.Size, len(b))
	}
	require.Equal(t, []string{"agent:w1"}, kc.Rows[1].RequiredBy)
	require.Equal(t, omnpkg.RowActionExport, kc.Rows[0].Action)
	require.Equal(t, "Skills", kc.Rows[0].KindLabel)

	byReason := map[string]omnpkg.LeftOutItem{}
	for _, lo := range kc.LeftOut {
		byReason[lo.Reason] = lo
	}
	require.Equal(t, []string{".cache/x.txt"}, byReason[omnpkg.LeftOutReasonNotCarried].Items)
	require.Equal(t, "skill:tools", byReason[omnpkg.LeftOutReasonNotCarried].Ref)
	require.Equal(t, []string{"research"}, byReason["builtin_skill"].Items)
	require.Equal(t, "agent:w1", byReason["builtin_skill"].Ref)
	require.Equal(t, []string{"ghost"}, byReason["not_installed"].Items)
}

// D3-12 / B3S-04: every skill file is read once at Collect through the shared
// rooted capture (CaptureFileIn); the bundle carries those bytes, so an edit
// after Collect neither changes nor breaks what is written.
func TestB3SkillCollectCapturesAtCollect(t *testing.T) {
	h := b3Host(t)
	kc, err := skillKindUnderTest(t).Collect(context.Background(), h, []omnpkg.ElementRef{{Type: "skill", ID: "notes"}})
	require.NoError(t, err)
	require.Len(t, kc.Elements, 1)
	ref := filepath.Join(h.HomeDir, "skills", "notes", "ref", "a.md")
	require.NoError(t, os.WriteFile(ref, []byte("changed after collect"), 0o644))
	var found bool
	for _, f := range kc.Elements[0].Files {
		if f.Path != "omnipus/skills/notes/ref/a.md" {
			continue
		}
		found = true
		require.Equal(t, int64(1), f.Size)
		r, err := f.Open()
		require.NoError(t, err)
		b, err := io.ReadAll(r)
		require.NoError(t, err)
		require.NoError(t, r.Close())
		require.Equal(t, "A", string(b), "the bytes captured at Collect")
	}
	require.True(t, found)
}

func TestB3SkillCollectRefusals(t *testing.T) {
	h := b3Host(t)
	k := skillKindUnderTest(t)
	_, err := k.Collect(context.Background(), h, []omnpkg.ElementRef{{Type: "skill", ID: "gone"}})
	require.Equal(t, omnpkg.CodeSkillNotFound, omnpkg.CodeOf(err))
	_, err = k.Collect(context.Background(), h, []omnpkg.ElementRef{{Type: "skill", ID: "research"}})
	require.Equal(t, omnpkg.CodeExportSelectionInvalid, omnpkg.CodeOf(err))

	writeSkill(t, h.HomeDir, "linked", map[string]string{})
	require.NoError(t, os.Symlink("/etc/hostname", filepath.Join(h.HomeDir, "skills", "linked", "x.md")))
	_, err = k.Collect(context.Background(), h, []omnpkg.ElementRef{{Type: "skill", ID: "linked"}})
	require.Equal(t, omnpkg.CodeSkillNotExportable, omnpkg.CodeOf(err))
	require.Contains(t, err.Error(), "reason=link")
	require.Contains(t, err.Error(), "file=x.md")
}

// skillPayload builds a bundle element from files (relative path → body).
func skillPayload(p memPayload, slug string, files map[string]string, exec ...string) omnpkg.ManifestElement {
	el := omnpkg.ManifestElement{Type: "skill", Schema: 1, SourceID: slug, Name: slug, Ref: "skill:" + slug}
	if _, ok := files["SKILL.md"]; !ok {
		files["SKILL.md"] = "---\nname: " + slug + "\ndescription: Keeps short working notes for a task.\n---\n# " + slug + "\n"
	}
	for rel, body := range files {
		path := "omnipus/skills/" + slug + "/" + rel
		p[path] = []byte(body)
		el.Files = append(el.Files, path)
		el.Bytes += int64(len(body))
	}
	for _, e := range exec {
		el.Executable = append(el.Executable, "omnipus/skills/"+slug+"/"+e)
	}
	return el
}

func TestB3SkillCheck(t *testing.T) {
	k := skillKindUnderTest(t)
	t.Run("valid with an executable", func(t *testing.T) {
		p := memPayload{}
		el := skillPayload(p, "tools", map[string]string{"scripts/run.sh": "x"}, "scripts/run.sh")
		require.NoError(t, k.Check(el, nil, p))
	})
	t.Run("schema too new", func(t *testing.T) {
		p := memPayload{}
		el := skillPayload(p, "tools", map[string]string{})
		el.Schema = 2
		require.Equal(t, omnpkg.CodeElementSchemaTooNew, omnpkg.CodeOf(k.Check(el, nil, p)))
	})
	t.Run("bad source id", func(t *testing.T) {
		p := memPayload{}
		el := skillPayload(p, "tools", map[string]string{})
		el.SourceID = "bad name"
		require.Equal(t, omnpkg.CodeInvalidElement, omnpkg.CodeOf(k.Check(el, nil, p)))
	})
	t.Run("file outside its folder", func(t *testing.T) {
		p := memPayload{}
		el := skillPayload(p, "tools", map[string]string{})
		p["omnipus/skills/other/x.md"] = []byte("x")
		el.Files = append(el.Files, "omnipus/skills/other/x.md")
		require.Contains(t, k.Check(el, nil, p).Error(), "reason=file_layout")
	})
	t.Run("executable names no file", func(t *testing.T) {
		p := memPayload{}
		el := skillPayload(p, "tools", map[string]string{}, "scripts/none.sh")
		require.Contains(t, k.Check(el, nil, p).Error(), "reason=executable")
	})
	t.Run("file too large", func(t *testing.T) {
		p := memPayload{}
		el := skillPayload(p, "tools", map[string]string{"big.bin": strings.Repeat("x", 10<<20+1)})
		require.Contains(t, k.Check(el, nil, p).Error(), "reason=too_large")
	})
	t.Run("frontmatter name differs", func(t *testing.T) {
		p := memPayload{}
		el := skillPayload(p, "tools", map[string]string{"SKILL.md": "---\nname: other\ndescription: d\n---\n"})
		require.Equal(t, omnpkg.CodeInvalidElement, omnpkg.CodeOf(k.Check(el, nil, p)))
	})
	t.Run("duplicate skill key", func(t *testing.T) {
		p := memPayload{}
		el := skillPayload(p, "tools", map[string]string{})
		m := &omnpkg.Manifest{Elements: []omnpkg.ManifestElement{el, {Type: "skill", SourceID: "Tools"}}}
		require.Equal(t, omnpkg.CodeManifestMismatch, omnpkg.CodeOf(k.Check(el, m, p)))
	})
}
