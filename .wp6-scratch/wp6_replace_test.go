package wp6scratch

// WP-6 author scratch (never committed, never deleted). Expected values come
// from the spec text: spec-b3-skills.md B3R-01..07, D3-7, D3-13, B3-S-R*;
// spec-b8-replace-merge-undo.md D8-6, D8-8, D8-11, D8-18, D-B3-1..5, B8-S-33;
// spec-base.md I5, U2a, U2d, U2f.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
)

// ---- minimal doubles ----

type memPayload map[string][]byte

func (p memPayload) Open(path string) (io.ReadCloser, error) {
	raw, ok := p[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(raw)), nil
}

func (p memPayload) Size(path string) (int64, bool) {
	raw, ok := p[path]
	return int64(len(raw)), ok
}

func (p memPayload) Paths() []string {
	out := make([]string, 0, len(p))
	for k := range p {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type execPayload struct {
	memPayload
	exec map[string][]string
}

func (p execPayload) Executables(_, sid string) ([]string, bool) {
	x, ok := p.exec[sid]
	return x, ok
}

type priv struct {
	mu        sync.Mutex
	files     map[string][]byte
	CreateErr error
	dir       string // real folder for TempDir (CA ruling 154)
}

type privW struct {
	p    *priv
	name string
	buf  bytes.Buffer
}

func (w *privW) Write(b []byte) (int, error) { return w.buf.Write(b) }

func (w *privW) Close() error {
	w.p.mu.Lock()
	defer w.p.mu.Unlock()
	w.p.files[w.name] = append([]byte(nil), w.buf.Bytes()...)
	return nil
}

func (p *priv) Create(name string) (io.WriteCloser, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.CreateErr != nil {
		return nil, p.CreateErr
	}
	if _, ok := p.files[name]; ok {
		return nil, fs.ErrExist
	}
	p.files[name] = nil
	return &privW{p: p, name: name}, nil
}

func (p *priv) Open(name string) (io.ReadCloser, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	raw, ok := p.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(append([]byte(nil), raw...))), nil
}

func (p *priv) Remove(name string) error      { delete(p.files, name); return nil }
func (p *priv) List(string) ([]string, error) { return nil, nil }

func (p *priv) TempDir(prefix string) (string, error) {
	if err := os.MkdirAll(p.dir, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(p.dir, prefix)
}

type host struct {
	omnpkg.Host // unused methods panic
	home        string
	run         *omnpkg.RunContext
	cps         []omnpkg.JournalItem
}

func (h *host) Home() string               { return h.home }
func (h *host) IsBuiltinSkill(string) bool { return false }
func (h *host) Run() *omnpkg.RunContext    { return h.run }
func (h *host) Checkpoint(it *omnpkg.JournalItem) error {
	h.cps = append(h.cps, *it)
	return nil
}

func (h *host) RemoveSkillGrants(string) (omnpkg.WriteResult, error) {
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceDone}, nil
}

func newHost(t *testing.T, mode string) *host {
	home := t.TempDir()
	return &host{home: home, run: &omnpkg.RunContext{Mode: mode, Private: &priv{files: map[string][]byte{}, dir: filepath.Join(home, "private")}}}
}

func kind(t *testing.T) omnpkg.ItemKind {
	k, ok := omnpkg.KindOf(omnpkg.ElementTypeSkill)
	require.True(t, ok)
	return k
}

func root(h *host) string { return filepath.Join(h.home, "skills") }

func md(slug, body string) string {
	return "---\nname: " + slug + "\ndescription: Keeps short working notes for a task.\n---\n# " + slug + "\n" + body + "\n"
}

// install installs slug with files through the real pipeline (stamped).
func install(t *testing.T, h *host, slug string, files map[string]string) {
	t.Helper()
	st := filepath.Join(t.TempDir(), slug)
	for rel, body := range files {
		p := filepath.Join(st, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(body), 0o644))
	}
	_, err := skills.ApplyChange(root(h), skills.ChangeRequest{Kind: skills.KindInstall, Slug: slug, StagedDir: st,
		Expect: skills.Expectation{Absent: true}, Actor: skills.ChangeActor{Kind: "person", Tool: "test"}})
	require.NoError(t, err)
}

func bundle(slug string, files map[string]string) (execPayload, []omnpkg.ManifestElement) {
	p := execPayload{memPayload: memPayload{}, exec: map[string][]string{slug: nil}}
	el := omnpkg.ManifestElement{Type: "skill", Schema: 1, SourceID: slug, Name: slug, Ref: "skill:" + slug}
	for rel, body := range files {
		path := "omnipus/skills/" + slug + "/" + rel
		p.memPayload[path] = []byte(body)
		el.Files = append(el.Files, path)
		el.Bytes += int64(len(body))
	}
	sort.Strings(el.Files)
	return p, []omnpkg.ManifestElement{el}
}

func gen(t *testing.T, h *host, slug string) string {
	g, err := skills.ReadGeneration(filepath.Join(root(h), slug))
	require.NoError(t, err)
	return g
}

func rev(t *testing.T, h *host, slug string) string {
	r, err := skills.ContentRevision(filepath.Join(root(h), slug))
	require.NoError(t, err)
	return r
}

func read(t *testing.T, h *host, slug, rel string) string {
	b, err := os.ReadFile(filepath.Join(root(h), slug, rel))
	require.NoError(t, err)
	return string(b)
}

// edit is a person's ordinary pipeline edit of SKILL.md.
func edit(t *testing.T, h *host, slug, content string) {
	_, err := skills.ApplyChange(root(h), skills.ChangeRequest{Kind: skills.KindEdit, Slug: slug, Path: "SKILL.md",
		Content: []byte(content), Expect: skills.Expectation{Revision: rev(t, h, slug)}, Actor: skills.ChangeActor{Kind: "person", Tool: "test"}})
	require.NoError(t, err)
}

func del(t *testing.T, h *host, slug string) {
	_, err := skills.ApplyChange(root(h), skills.ChangeRequest{Kind: skills.KindDelete, Slug: slug,
		Expect: skills.Expectation{Revision: rev(t, h, slug)}, Actor: skills.ChangeActor{Kind: "person", Tool: "test"}})
	require.NoError(t, err)
}

var liveFiles = map[string]string{"SKILL.md": md("notes", "live R1"), "ref/a.md": "old a"}

func copyMap(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// planReplace: live notes (G1,R1), bundle "Notes" with other bytes, mode replace.
func planReplace(t *testing.T) (*host, execPayload, omnpkg.KindPlan, string, string) {
	h := newHost(t, omnpkg.ItemActionReplace)
	install(t, h, "notes", copyMap(liveFiles))
	g1, r1 := gen(t, h, "notes"), rev(t, h, "notes")
	p, els := bundle("Notes", map[string]string{"SKILL.md": md("Notes", "bundle"), "ref/b.md": "new b"})
	kp, err := kind(t).Plan(context.Background(), h, els, p, true)
	require.NoError(t, err)
	return h, p, kp, g1, r1
}

func token(g, r string) string {
	s := sha256.Sum256([]byte("gen:" + g + r))
	return hex.EncodeToString(s[:])
}

// ---- tests ----

// B3R-01/02, D3-7, B8R-06: the planned replace item carries the target, its
// generation as Identity and the target token.
func TestWP6PlanReplace(t *testing.T) {
	_, _, kp, g1, r1 := planReplace(t)
	require.Len(t, kp.Items, 1)
	it := kp.Items[0]
	require.Equal(t, omnpkg.ItemActionReplace, it.Action)
	require.Equal(t, "notes", it.Target)
	require.Equal(t, g1, it.Identity)
	require.Equal(t, token(g1, r1), it.TargetRevision)
	require.NotEmpty(t, it.Fingerprint)
	require.Equal(t, omnpkg.ItemStatePlanned, it.State)
	require.Equal(t, "notes", kp.Rows[0].TargetID)
	require.Equal(t, "notes", kp.Renames.Skills["notes"])
}

// B3-S-R9, B8-S-33, B3R-07: hidden file or stored secret: Add as new with the text.
func TestWP6PlanUnrestorable(t *testing.T) {
	const text = "The current version of this skill can't be put back automatically, so it can't be replaced. It is added as a copy."
	t.Run("hidden file", func(t *testing.T) {
		h := newHost(t, omnpkg.ItemActionReplace)
		install(t, h, "notes", copyMap(liveFiles))
		require.NoError(t, os.MkdirAll(filepath.Join(root(h), "notes", ".cache"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root(h), "notes", ".cache", "x"), []byte("x"), 0o644))
		before := rev(t, h, "notes")
		p, els := bundle("notes", map[string]string{"SKILL.md": md("notes", "bundle")})
		kp, err := kind(t).Plan(context.Background(), h, els, p, true)
		require.NoError(t, err)
		require.Equal(t, omnpkg.ItemActionAdd, kp.Items[0].Action)
		require.Equal(t, "notes-imported", kp.Rows[0].ProposedName)
		require.Contains(t, kp.Rows[0].Details, text)
		require.Equal(t, before, rev(t, h, "notes"), "preview wrote nothing")
	})
	t.Run("stored secret 4 bytes; 3 bytes is fine", func(t *testing.T) {
		old := skills.SecretValuesProvider
		defer func() { skills.SecretValuesProvider = old }()
		h := newHost(t, omnpkg.ItemActionReplace)
		install(t, h, "notes", map[string]string{"SKILL.md": md("notes", "abcd here")})
		p, els := bundle("notes", map[string]string{"SKILL.md": md("notes", "bundle")})
		skills.SecretValuesProvider = func() ([]credentials.NamedValue, error) {
			return []credentials.NamedValue{{Name: "K", Value: "abcd"}}, nil
		}
		kp, err := kind(t).Plan(context.Background(), h, els, p, true)
		require.NoError(t, err)
		require.Equal(t, omnpkg.ItemActionAdd, kp.Items[0].Action)
		require.Contains(t, kp.Rows[0].Details, text)
		skills.SecretValuesProvider = func() ([]credentials.NamedValue, error) {
			return []credentials.NamedValue{{Name: "K", Value: "abc"}}, nil
		}
		kp, err = kind(t).Plan(context.Background(), h, els, p, true)
		require.NoError(t, err)
		require.Equal(t, omnpkg.ItemActionReplace, kp.Items[0].Action)
	})
	t.Run("symlink: not representable", func(t *testing.T) {
		h := newHost(t, omnpkg.ItemActionReplace)
		install(t, h, "notes", copyMap(liveFiles))
		require.NoError(t, os.Symlink("SKILL.md", filepath.Join(root(h), "notes", "l.md")))
		p, els := bundle("notes", map[string]string{"SKILL.md": md("notes", "bundle")})
		kp, err := kind(t).Plan(context.Background(), h, els, p, true)
		require.NoError(t, err)
		require.Equal(t, omnpkg.ItemActionAdd, kp.Items[0].Action)
	})
}

// B3-S-R1, B3R-03: Replace keeps identity, writes the bundle files, the name is the target's case.
func TestWP6WriteReplace(t *testing.T) {
	h, p, kp, g1, _ := planReplace(t)
	it := &kp.Items[0]
	require.NoError(t, kind(t).Write(context.Background(), h, it, p))
	require.Equal(t, omnpkg.ItemStateWritten, it.State)
	require.Equal(t, g1, gen(t, h, "notes"))
	require.Contains(t, read(t, h, "notes", "SKILL.md"), "name: notes\n")
	require.Equal(t, "new b", read(t, h, "notes", "ref/b.md"))
	_, err := os.Stat(filepath.Join(root(h), "notes", "ref", "a.md"))
	require.True(t, os.IsNotExist(err), "the folder is replaced as a whole")
	require.Equal(t, rev(t, h, "notes"), it.WrittenFingerprint)
	require.Equal(t, "skill-1.before", it.Before)
	var sawApplying bool
	for _, c := range h.cps {
		if c.State == omnpkg.ItemStateApplying {
			sawApplying = true
			require.Equal(t, "skill-1.before", c.Before)
		}
	}
	require.True(t, sawApplying, "W3: Before and applying checkpointed before the write")
	ok, err := kind(t).Present(context.Background(), h, *it)
	require.NoError(t, err)
	require.True(t, ok)
	edit(t, h, "notes", md("notes", "later edit"))
	ok, err = kind(t).Present(context.Background(), h, *it)
	require.NoError(t, err)
	require.False(t, ok, "base I5 / D8-18: the target no longer holds what the call returned")
}

// B3-S-R3 and B3-S-R6: changed between preview and step: target_changed, planned, untouched.
func TestWP6WriteTargetChanged(t *testing.T) {
	t.Run("edit", func(t *testing.T) {
		h, p, kp, _, _ := planReplace(t)
		edit(t, h, "notes", md("notes", "R2"))
		r2 := rev(t, h, "notes")
		err := kind(t).Write(context.Background(), h, &kp.Items[0], p)
		require.Equal(t, omnpkg.CodeTargetChanged, omnpkg.CodeOf(err))
		require.Equal(t, omnpkg.ItemStatePlanned, kp.Items[0].State)
		require.Equal(t, r2, rev(t, h, "notes"))
	})
	t.Run("same bytes new incarnation", func(t *testing.T) {
		h, p, kp, g1, r1 := planReplace(t)
		del(t, h, "notes")
		install(t, h, "notes", copyMap(liveFiles))
		g2 := gen(t, h, "notes")
		require.NotEqual(t, g1, g2)
		require.Equal(t, r1, rev(t, h, "notes"))
		err := kind(t).Write(context.Background(), h, &kp.Items[0], p)
		require.Equal(t, omnpkg.CodeTargetChanged, omnpkg.CodeOf(err))
		require.Equal(t, omnpkg.ItemStatePlanned, kp.Items[0].State)
		require.Equal(t, g2, gen(t, h, "notes"))
	})
	t.Run("hidden file added after preview", func(t *testing.T) {
		h, p, kp, _, _ := planReplace(t)
		require.NoError(t, os.MkdirAll(filepath.Join(root(h), "notes", ".cache"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root(h), "notes", ".cache", "x"), []byte("x"), 0o644))
		err := kind(t).Write(context.Background(), h, &kp.Items[0], p)
		require.Equal(t, omnpkg.CodeTargetChanged, omnpkg.CodeOf(err))
		require.Equal(t, omnpkg.ItemStatePlanned, kp.Items[0].State)
	})
}

// D3-13: a failed private write stops the step before any write (item planned).
func TestWP6FailedPrivateWrite(t *testing.T) {
	h, p, kp, _, r1 := planReplace(t)
	h.run.Private.(*priv).CreateErr = errors.New("disk full")
	err := kind(t).Write(context.Background(), h, &kp.Items[0], p)
	require.Error(t, err)
	require.Equal(t, omnpkg.ItemStatePlanned, kp.Items[0].State)
	require.Equal(t, r1, rev(t, h, "notes"))
}

// B3R-03 step 1, B3-S-13e: identical content: unchanged, no before-image.
func TestWP6NoopReplace(t *testing.T) {
	h := newHost(t, omnpkg.ItemActionReplace)
	install(t, h, "notes", copyMap(liveFiles))
	p, els := bundle("notes", copyMap(liveFiles))
	kp, err := kind(t).Plan(context.Background(), h, els, p, true)
	require.NoError(t, err)
	it := &kp.Items[0]
	require.Equal(t, omnpkg.ItemActionReplace, it.Action)
	require.NoError(t, kind(t).Write(context.Background(), h, it, p))
	require.Equal(t, omnpkg.ItemStateUnchanged, it.State)
	require.Empty(t, it.Before)
	ok, err := kind(t).Present(context.Background(), h, *it)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, kind(t).Undo(context.Background(), h, *it))
}

// B3-S-R4, D8-8: automatic undo restores the before-image even if edited.
func TestWP6AutomaticUndo(t *testing.T) {
	h, p, kp, g1, r1 := planReplace(t)
	it := &kp.Items[0]
	require.NoError(t, kind(t).Write(context.Background(), h, it, p))
	edit(t, h, "notes", md("notes", "edited after"))
	require.NoError(t, kind(t).Undo(context.Background(), h, *it))
	require.Equal(t, r1, rev(t, h, "notes"))
	require.Equal(t, g1, gen(t, h, "notes"))
	require.Equal(t, "old a", read(t, h, "notes", "ref/a.md"))
	require.Equal(t, omnpkg.ItemStateUndone, h.cps[len(h.cps)-1].State)
	require.NoError(t, kind(t).Undo(context.Background(), h, *it), "idempotent")
	require.Equal(t, r1, rev(t, h, "notes"))
}

// B3R-05: automatic undo of a deleted target re-installs it under Identity.
func TestWP6AutomaticUndoMissingFolder(t *testing.T) {
	h, p, kp, g1, r1 := planReplace(t)
	it := &kp.Items[0]
	require.NoError(t, kind(t).Write(context.Background(), h, it, p))
	del(t, h, "notes")
	require.NoError(t, kind(t).Undo(context.Background(), h, *it))
	require.Equal(t, r1, rev(t, h, "notes"))
	require.Equal(t, g1, gen(t, h, "notes"))
}

// B3-S-R8, U3: another generation is left alone.
func TestWP6UndoOtherGeneration(t *testing.T) {
	h, p, kp, _, _ := planReplace(t)
	it := &kp.Items[0]
	require.NoError(t, kind(t).Write(context.Background(), h, it, p))
	del(t, h, "notes")
	install(t, h, "notes", map[string]string{"SKILL.md": md("notes", "G2")})
	g2, r2 := gen(t, h, "notes"), rev(t, h, "notes")
	require.NoError(t, kind(t).Undo(context.Background(), h, *it))
	require.Equal(t, g2, gen(t, h, "notes"))
	require.Equal(t, r2, rev(t, h, "notes"))
}

// B3-S-13d, B3-S-R13 second case, P2/L-O: applying is kept, never restored.
func TestWP6UndoApplyingKept(t *testing.T) {
	h, p, kp, _, _ := planReplace(t)
	it := &kp.Items[0]
	require.NoError(t, kind(t).Write(context.Background(), h, it, p))
	after := rev(t, h, "notes")
	cp := *it
	cp.State = omnpkg.ItemStateApplying
	require.NoError(t, kind(t).Undo(context.Background(), h, cp))
	last := h.cps[len(h.cps)-1]
	require.Equal(t, omnpkg.ItemStateKept, last.State)
	require.Equal(t, omnpkg.UndoKeptUnverifiedItem, last.KeptReason)
	require.Equal(t, after, rev(t, h, "notes"))
}

// B3-S-13f, P3: planned, refused and unchanged items restore nothing.
func TestWP6UndoNotOwned(t *testing.T) {
	h, _, kp, _, _ := planReplace(t)
	edit(t, h, "notes", md("notes", "person"))
	r := rev(t, h, "notes")
	for _, st := range []string{omnpkg.ItemStatePlanned, omnpkg.ItemStateRefused, omnpkg.ItemStateUnchanged} {
		cp := kp.Items[0]
		cp.State = st
		require.NoError(t, kind(t).Undo(context.Background(), h, cp))
		require.Equal(t, r, rev(t, h, "notes"))
	}
}

// B3-S-R13: before-image across a restart: a new Host over the same private store.
func TestWP6UndoAfterRestart(t *testing.T) {
	h, p, kp, g1, r1 := planReplace(t)
	it := &kp.Items[0]
	require.NoError(t, kind(t).Write(context.Background(), h, it, p))
	boot := &host{home: h.home, run: &omnpkg.RunContext{Op: omnpkg.RunOpRecover, UndoPolicy: omnpkg.UndoAutomatic, Private: h.run.Private}}
	require.NoError(t, kind(t).Undo(context.Background(), boot, h.cps[len(h.cps)-1]))
	require.Equal(t, r1, rev(t, h, "notes"))
	require.Equal(t, g1, gen(t, h, "notes"))
}

// D3-13 (j): a corrupted before-image reports before_image_missing and changes nothing.
func TestWP6CorruptBeforeImage(t *testing.T) {
	h, p, kp, _, _ := planReplace(t)
	it := &kp.Items[0]
	require.NoError(t, kind(t).Write(context.Background(), h, it, p))
	after := rev(t, h, "notes")
	pr := h.run.Private.(*priv)
	raw := pr.files[it.Before]
	pr.files[it.Before] = raw[:len(raw)/2]
	err := kind(t).Undo(context.Background(), h, *it)
	require.Error(t, err)
	require.Contains(t, err.Error(), "before_image_missing:skill:Notes")
	require.Equal(t, after, rev(t, h, "notes"))
}

// personGuard: Approved = the parts Changed saw at decide time.
func personGuard(t *testing.T, h *host, it omnpkg.JournalItem) *omnpkg.UndoGuard {
	cc := kind(t).(omnpkg.ChangeChecker)
	changed, _, parts, err := cc.Changed(context.Background(), h, it)
	require.NoError(t, err)
	require.False(t, changed)
	g := &omnpkg.UndoGuard{Approved: parts, Marks: omnpkg.UndoMarks{}}
	g.Mark = func(ends map[string]string) error {
		for p, e := range ends {
			g.Marks[p] = append(g.Marks[p], e)
		}
		return nil
	}
	return g
}

// B8-S-07b, B3R-05: untouched Replace, then person Undo puts it back; marks written.
func TestWP6PersonUndoRestores(t *testing.T) {
	h, p, kp, g1, r1 := planReplace(t)
	it := &kp.Items[0]
	require.NoError(t, kind(t).Write(context.Background(), h, it, p))
	g := personGuard(t, h, *it)
	h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
	require.NoError(t, kind(t).Undo(context.Background(), h, *it))
	require.Equal(t, r1, rev(t, h, "notes"))
	require.Equal(t, g1, gen(t, h, "notes"))
	require.Equal(t, []string{r1}, g.Marks["skill:notes/#revision"])
	require.Equal(t, []string{""}, g.Marks["skill:notes/ref/b.md"], "a file the before-image lacks ends absent")
	require.Len(t, g.Marks["skill:notes/ref/a.md"], 1)
	_, marked := g.Marks["skill:notes/#generation"]
	require.False(t, marked)
}

// B3-S-R14, B8-S-22d: an edit between decide and inverse survives.
func TestWP6PersonUndoKeepsLaterEdit(t *testing.T) {
	h, p, kp, _, _ := planReplace(t)
	it := &kp.Items[0]
	require.NoError(t, kind(t).Write(context.Background(), h, it, p))
	g := personGuard(t, h, *it)
	edit(t, h, "notes", md("notes", "R2 by a person"))
	r2 := rev(t, h, "notes")
	h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
	err := kind(t).Undo(context.Background(), h, *it)
	require.ErrorIs(t, err, omnpkg.ErrChangedSinceApproval)
	require.Equal(t, r2, rev(t, h, "notes"))
	require.Empty(t, g.Marks, "no mark is written on a difference")
}

// B3R-05: person undo of a deleted target keeps it (ErrChangedSinceApproval).
func TestWP6PersonUndoMissingFolder(t *testing.T) {
	h, p, kp, _, _ := planReplace(t)
	it := &kp.Items[0]
	require.NoError(t, kind(t).Write(context.Background(), h, it, p))
	g := personGuard(t, h, *it)
	del(t, h, "notes")
	h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
	require.ErrorIs(t, kind(t).Undo(context.Background(), h, *it), omnpkg.ErrChangedSinceApproval)
	_, statErr := os.Stat(filepath.Join(root(h), "notes"))
	require.True(t, os.IsNotExist(statErr))
}

// B3-S-R15, U2d: resumed after the restore took effect: undone, no outside edit;
// resumed after the marks and before the call: the restore finishes.
func TestWP6PersonUndoResume(t *testing.T) {
	t.Run("restore already took effect", func(t *testing.T) {
		h, p, kp, _, r1 := planReplace(t)
		it := &kp.Items[0]
		require.NoError(t, kind(t).Write(context.Background(), h, it, p))
		g := personGuard(t, h, *it)
		h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
		require.NoError(t, kind(t).Undo(context.Background(), h, *it))
		h.run.Guard = &omnpkg.UndoGuard{Approved: g.Approved, Marks: g.Marks, Mark: g.Mark}
		require.NoError(t, kind(t).Undo(context.Background(), h, *it))
		require.Equal(t, r1, rev(t, h, "notes"))
		require.Equal(t, omnpkg.ItemStateUndone, h.cps[len(h.cps)-1].State)
	})
	t.Run("marks written, call not made", func(t *testing.T) {
		h, p, kp, _, r1 := planReplace(t)
		it := &kp.Items[0]
		require.NoError(t, kind(t).Write(context.Background(), h, it, p))
		g := personGuard(t, h, *it)
		stop := errors.New("crash after marks")
		save := func(ends map[string]string) {
			for p, e := range ends {
				g.Marks[p] = append(g.Marks[p], e)
			}
		}
		g.Mark = func(ends map[string]string) error { save(ends); return stop }
		h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
		require.ErrorIs(t, kind(t).Undo(context.Background(), h, *it), stop)
		require.NotEmpty(t, g.Marks)
		g.Mark = func(ends map[string]string) error { save(ends); return nil }
		require.NoError(t, kind(t).Undo(context.Background(), h, *it))
		require.Equal(t, r1, rev(t, h, "notes"))
	})
}

// D-B3-1, B3-S-R7: the pipeline refuses a replace under another generation;
// nothing written, typed ErrSkillChanged, persistence none.
func TestWP6PipelineExpectGeneration(t *testing.T) {
	h := newHost(t, "")
	install(t, h, "notes", copyMap(liveFiles))
	g1, r1 := gen(t, h, "notes"), rev(t, h, "notes")
	st := filepath.Join(t.TempDir(), "notes")
	require.NoError(t, os.MkdirAll(st, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(st, "SKILL.md"), []byte(md("notes", "new")), 0o644))
	req := func(g string) skills.ChangeRequest {
		return skills.ChangeRequest{Kind: skills.KindInstallReplace, Slug: "notes", StagedDir: st, ReplaceLocalChanges: true,
			Expect: skills.Expectation{Revision: r1}, ExpectGeneration: g, Actor: skills.ChangeActor{Kind: "person"}}
	}
	out, err := skills.ApplyChange(root(h), req("another"))
	require.ErrorIs(t, err, skills.ErrSkillChanged)
	require.Equal(t, skills.PersistenceNone, out.PersistenceStatus)
	require.Equal(t, r1, rev(t, h, "notes"))
	_, err = skills.ApplyChange(root(h), skills.ChangeRequest{Kind: skills.KindInstall, Slug: "other", StagedDir: st,
		Expect: skills.Expectation{Absent: true}, ExpectGeneration: g1, Actor: skills.ChangeActor{Kind: "person"}})
	require.ErrorIs(t, err, skills.ErrInvalidInput, "an expected generation needs an expected revision")
	out, err = skills.ApplyChange(root(h), req(g1))
	require.NoError(t, err)
	require.Equal(t, g1, gen(t, h, "notes"))
	require.NotEqual(t, r1, out.Revision)
}

type nopWC struct{ *bytes.Buffer }

func (nopWC) Close() error { return nil }

// D3-13: capture, pack and unpack: exact bytes, modes and revision; tampering refused.
func TestWP6BeforeImageRoundTrip(t *testing.T) {
	h := newHost(t, "")
	install(t, h, "tools", map[string]string{"SKILL.md": md("tools", "x"), "scripts/run.sh": "#!/bin/sh\n"})
	require.NoError(t, os.Chmod(filepath.Join(root(h), "tools", "scripts", "run.sh"), 0o755))
	g, r := gen(t, h, "tools"), rev(t, h, "tools")
	var buf bytes.Buffer
	res, err := skills.CaptureForReplace(root(h), skills.SkillHistoryRoot(root(h)), "tools",
		func(gg, rr string) (bool, error) {
			require.Equal(t, g, gg)
			require.Equal(t, r, rr)
			return true, nil
		},
		func() (io.WriteCloser, error) { return nopWC{&buf}, nil })
	require.NoError(t, err)
	require.True(t, res.Captured)
	dir := filepath.Join(t.TempDir(), "tools")
	meta, err := skills.UnpackBeforeImage(bytes.NewReader(buf.Bytes()), dir)
	require.NoError(t, err)
	require.Equal(t, g, meta.Generation)
	require.Equal(t, r, meta.Revision)
	got, err := skills.ContentRevision(dir)
	require.NoError(t, err)
	require.Equal(t, r, got)
	fi, err := os.Stat(filepath.Join(dir, "scripts", "run.sh"))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o755), fi.Mode().Perm())
	bad := bytes.Replace(buf.Bytes(), []byte("#!/bin/sh"), []byte("#!/bin/xx"), 1)
	_, err = skills.UnpackBeforeImage(bytes.NewReader(bad), filepath.Join(t.TempDir(), "tools"))
	require.ErrorIs(t, err, skills.ErrBeforeImageCorrupt)
	require.False(t, strings.Contains(buf.String(), ".omnipus-identity"), "control entries never travel")
}
