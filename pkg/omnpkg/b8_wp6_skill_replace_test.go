package omnpkg_test

// Brief8 item7: source /workspace/wt/a-1094-wp6/.wp6-scratch/wp6_replace_test.go; no original artifact removed.
// This is promotion/reconciliation, not a claim of author-observed pre-fix RED.

// WP-6 author scratch (promoted by the continuing test author, original scratch retained). Expected values come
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

type b8WP6MemPayload map[string][]byte

func (p b8WP6MemPayload) Open(path string) (io.ReadCloser, error) {
	raw, ok := p[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(raw)), nil
}

func (p b8WP6MemPayload) Size(path string) (int64, bool) {
	raw, ok := p[path]
	return int64(len(raw)), ok
}

func (p b8WP6MemPayload) Paths() []string {
	out := make([]string, 0, len(p))
	for k := range p {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type b8WP6ExecPayload struct {
	b8WP6MemPayload
	exec map[string][]string
}

func (p b8WP6ExecPayload) Executables(_, sid string) ([]string, bool) {
	x, ok := p.exec[sid]
	return x, ok
}

type b8WP6Priv struct {
	mu        sync.Mutex
	files     map[string][]byte
	CreateErr error
	dir       string // real folder for TempDir (CA ruling 154)
}

type b8WP6PrivW struct {
	p    *b8WP6Priv
	name string
	buf  bytes.Buffer
}

func (w *b8WP6PrivW) Write(b []byte) (int, error) { return w.buf.Write(b) }

func (w *b8WP6PrivW) Close() error {
	w.p.mu.Lock()
	defer w.p.mu.Unlock()
	w.p.files[w.name] = append([]byte(nil), w.buf.Bytes()...)
	return nil
}

func (p *b8WP6Priv) Create(name string) (io.WriteCloser, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.CreateErr != nil {
		return nil, p.CreateErr
	}
	if _, ok := p.files[name]; ok {
		return nil, fs.ErrExist
	}
	p.files[name] = nil
	return &b8WP6PrivW{p: p, name: name}, nil
}

func (p *b8WP6Priv) Open(name string) (io.ReadCloser, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	raw, ok := p.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(append([]byte(nil), raw...))), nil
}

func (p *b8WP6Priv) Remove(name string) error { delete(p.files, name); return nil }
func (p *b8WP6Priv) List(prefix string) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var names []string
	for name := range p.files {
		if strings.HasPrefix(name, prefix) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, nil
}

func (p *b8WP6Priv) TempDir(prefix string) (string, error) {
	if err := os.MkdirAll(p.dir, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(p.dir, prefix)
}

type b8WP6Host struct {
	omnpkg.Host // unused methods panic
	home        string
	run         *omnpkg.RunContext
	cps         []omnpkg.JournalItem
}

func (h *b8WP6Host) Home() string               { return h.home }
func (h *b8WP6Host) IsBuiltinSkill(string) bool { return false }
func (h *b8WP6Host) Run() *omnpkg.RunContext    { return h.run }
func (h *b8WP6Host) Checkpoint(it *omnpkg.JournalItem) error {
	h.cps = append(h.cps, *it)
	return nil
}

func (h *b8WP6Host) RemoveSkillGrants(string) (omnpkg.WriteResult, error) {
	return omnpkg.WriteResult{Persistence: omnpkg.PersistenceDone}, nil
}

func b8WP6NewHost(t *testing.T, mode string) *b8WP6Host {
	home := t.TempDir()
	return &b8WP6Host{home: home, run: &omnpkg.RunContext{Mode: mode, Private: &b8WP6Priv{files: map[string][]byte{}, dir: filepath.Join(home, "private")}}}
}

func b8WP6Kind(t *testing.T) omnpkg.ItemKind {
	k, ok := omnpkg.KindOf(omnpkg.ElementTypeSkill)
	require.True(t, ok)
	return k
}

func b8WP6Root(h *b8WP6Host) string { return filepath.Join(h.home, "skills") }

func b8WP6Md(slug, body string) string {
	return "---\nname: " + slug + "\ndescription: Keeps short working notes for a task.\n---\n# " + slug + "\n" + body + "\n"
}

// install installs slug with files through the real pipeline (stamped).
func b8WP6Install(t *testing.T, h *b8WP6Host, slug string, files map[string]string) {
	t.Helper()
	st := filepath.Join(t.TempDir(), slug)
	for rel, body := range files {
		p := filepath.Join(st, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(body), 0o644))
	}
	_, err := skills.ApplyChange(b8WP6Root(h), skills.ChangeRequest{Kind: skills.KindInstall, Slug: slug, StagedDir: st,
		Expect: skills.Expectation{Absent: true}, Actor: skills.ChangeActor{Kind: "person", Tool: "test"}})
	require.NoError(t, err)
}

func b8WP6Bundle(slug string, files map[string]string) (b8WP6ExecPayload, []omnpkg.ManifestElement) {
	p := b8WP6ExecPayload{b8WP6MemPayload: b8WP6MemPayload{}, exec: map[string][]string{slug: nil}}
	el := omnpkg.ManifestElement{Type: "skill", Schema: 1, SourceID: slug, Name: slug, Ref: "skill:" + slug}
	for rel, body := range files {
		path := "omnipus/skills/" + slug + "/" + rel
		p.b8WP6MemPayload[path] = []byte(body)
		el.Files = append(el.Files, path)
		el.Bytes += int64(len(body))
	}
	sort.Strings(el.Files)
	return p, []omnpkg.ManifestElement{el}
}

func b8WP6Gen(t *testing.T, h *b8WP6Host, slug string) string {
	g, err := skills.ReadGeneration(filepath.Join(b8WP6Root(h), slug))
	require.NoError(t, err)
	return g
}

func b8WP6Rev(t *testing.T, h *b8WP6Host, slug string) string {
	r, err := skills.ContentRevision(filepath.Join(b8WP6Root(h), slug))
	require.NoError(t, err)
	return r
}

func b8WP6Read(t *testing.T, h *b8WP6Host, slug, rel string) string {
	b, err := os.ReadFile(filepath.Join(b8WP6Root(h), slug, rel))
	require.NoError(t, err)
	return string(b)
}

// edit is a person's ordinary pipeline edit of SKILL.md.
func b8WP6Edit(t *testing.T, h *b8WP6Host, slug, content string) {
	_, err := skills.ApplyChange(b8WP6Root(h), skills.ChangeRequest{Kind: skills.KindEdit, Slug: slug, Path: "SKILL.md",
		Content: []byte(content), Expect: skills.Expectation{Revision: b8WP6Rev(t, h, slug)}, Actor: skills.ChangeActor{Kind: "person", Tool: "test"}})
	require.NoError(t, err)
}

func b8WP6Del(t *testing.T, h *b8WP6Host, slug string) {
	_, err := skills.ApplyChange(b8WP6Root(h), skills.ChangeRequest{Kind: skills.KindDelete, Slug: slug,
		Expect: skills.Expectation{Revision: b8WP6Rev(t, h, slug)}, Actor: skills.ChangeActor{Kind: "person", Tool: "test"}})
	require.NoError(t, err)
}

var b8WP6LiveFiles = map[string]string{"SKILL.md": b8WP6Md("notes", "live R1"), "ref/a.md": "old a"}

func b8WP6CopyMap(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// planReplace: live notes (G1,R1), bundle "Notes" with other bytes, mode replace.
func b8WP6PlanReplace(t *testing.T) (*b8WP6Host, b8WP6ExecPayload, omnpkg.KindPlan, string, string) {
	h := b8WP6NewHost(t, omnpkg.ItemActionReplace)
	b8WP6Install(t, h, "notes", b8WP6CopyMap(b8WP6LiveFiles))
	g1, r1 := b8WP6Gen(t, h, "notes"), b8WP6Rev(t, h, "notes")
	p, els := b8WP6Bundle("Notes", map[string]string{"SKILL.md": b8WP6Md("Notes", "bundle"), "ref/b.md": "new b"})
	kp, err := b8WP6Kind(t).Plan(context.Background(), h, els, p, true)
	require.NoError(t, err)
	return h, p, kp, g1, r1
}

func b8WP6Token(g, r string) string {
	s := sha256.Sum256([]byte("gen:" + g + r))
	return hex.EncodeToString(s[:])
}

// ---- tests ----

// B3R-01/02, D3-7, B8R-06: the planned replace item carries the target, its
// generation as Identity and the target token.
func TestWP6PlanReplace(t *testing.T) {
	_, _, kp, g1, r1 := b8WP6PlanReplace(t)
	require.Len(t, kp.Items, 1)
	it := kp.Items[0]
	require.Equal(t, omnpkg.ItemActionReplace, it.Action)
	require.Equal(t, "notes", it.Target)
	require.Equal(t, g1, it.Identity)
	require.Equal(t, b8WP6Token(g1, r1), it.TargetRevision)
	require.NotEmpty(t, it.Fingerprint)
	require.Equal(t, omnpkg.ItemStatePlanned, it.State)
	require.Equal(t, "notes", kp.Rows[0].TargetID)
	require.Equal(t, "notes", kp.Renames.Skills["notes"])
}

// B3-S-R9, B8-S-33, B3R-07: hidden file or stored secret: Add as new with the text.
func TestWP6PlanUnrestorable(t *testing.T) {
	const text = "The current version of this skill can't be put back automatically, so it can't be replaced. It is added as a copy."
	t.Run("hidden file", func(t *testing.T) {
		h := b8WP6NewHost(t, omnpkg.ItemActionReplace)
		b8WP6Install(t, h, "notes", b8WP6CopyMap(b8WP6LiveFiles))
		require.NoError(t, os.MkdirAll(filepath.Join(b8WP6Root(h), "notes", ".cache"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(b8WP6Root(h), "notes", ".cache", "x"), []byte("x"), 0o644))
		before := b8WP6Rev(t, h, "notes")
		p, els := b8WP6Bundle("notes", map[string]string{"SKILL.md": b8WP6Md("notes", "bundle")})
		kp, err := b8WP6Kind(t).Plan(context.Background(), h, els, p, true)
		require.NoError(t, err)
		require.Equal(t, omnpkg.ItemActionAdd, kp.Items[0].Action)
		require.Equal(t, "notes-imported", kp.Rows[0].ProposedName)
		require.Contains(t, kp.Rows[0].Details, text)
		require.Equal(t, before, b8WP6Rev(t, h, "notes"), "preview wrote nothing")
	})
	t.Run("stored secret 4 bytes; 3 bytes is fine", func(t *testing.T) {
		old := skills.SecretValuesProvider
		defer func() { skills.SecretValuesProvider = old }()
		h := b8WP6NewHost(t, omnpkg.ItemActionReplace)
		b8WP6Install(t, h, "notes", map[string]string{"SKILL.md": b8WP6Md("notes", "abcd here")})
		p, els := b8WP6Bundle("notes", map[string]string{"SKILL.md": b8WP6Md("notes", "bundle")})
		skills.SecretValuesProvider = func() ([]credentials.NamedValue, error) {
			return []credentials.NamedValue{{Name: "K", Value: "abcd"}}, nil
		}
		kp, err := b8WP6Kind(t).Plan(context.Background(), h, els, p, true)
		require.NoError(t, err)
		require.Equal(t, omnpkg.ItemActionAdd, kp.Items[0].Action)
		require.Contains(t, kp.Rows[0].Details, text)
		skills.SecretValuesProvider = func() ([]credentials.NamedValue, error) {
			return []credentials.NamedValue{{Name: "K", Value: "abc"}}, nil
		}
		kp, err = b8WP6Kind(t).Plan(context.Background(), h, els, p, true)
		require.NoError(t, err)
		require.Equal(t, omnpkg.ItemActionReplace, kp.Items[0].Action)
	})
	t.Run("symlink: not representable", func(t *testing.T) {
		h := b8WP6NewHost(t, omnpkg.ItemActionReplace)
		b8WP6Install(t, h, "notes", b8WP6CopyMap(b8WP6LiveFiles))
		require.NoError(t, os.Symlink("SKILL.md", filepath.Join(b8WP6Root(h), "notes", "l.md")))
		p, els := b8WP6Bundle("notes", map[string]string{"SKILL.md": b8WP6Md("notes", "bundle")})
		kp, err := b8WP6Kind(t).Plan(context.Background(), h, els, p, true)
		require.NoError(t, err)
		require.Equal(t, omnpkg.ItemActionAdd, kp.Items[0].Action)
	})
}

// B3-S-R1, B3R-03: Replace keeps identity, writes the bundle files, the name is the target's case.
func TestWP6WriteReplace(t *testing.T) {
	h, p, kp, g1, _ := b8WP6PlanReplace(t)
	it := &kp.Items[0]
	require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
	require.Equal(t, omnpkg.ItemStateWritten, it.State)
	require.Equal(t, g1, b8WP6Gen(t, h, "notes"))
	require.Contains(t, b8WP6Read(t, h, "notes", "SKILL.md"), "name: notes\n")
	require.Equal(t, "new b", b8WP6Read(t, h, "notes", "ref/b.md"))
	_, err := os.Stat(filepath.Join(b8WP6Root(h), "notes", "ref", "a.md"))
	require.True(t, errors.Is(err, fs.ErrNotExist), "the folder is replaced as a whole")
	require.Equal(t, b8WP6Rev(t, h, "notes"), it.WrittenFingerprint)
	require.Equal(t, "skill-1.before", it.Before)
	var sawApplying bool
	for _, c := range h.cps {
		if c.State == omnpkg.ItemStateApplying {
			sawApplying = true
			require.Equal(t, "skill-1.before", c.Before)
		}
	}
	require.True(t, sawApplying, "W3: Before and applying checkpointed before the write")
	ok, err := b8WP6Kind(t).Present(context.Background(), h, *it)
	require.NoError(t, err)
	require.True(t, ok)
	b8WP6Edit(t, h, "notes", b8WP6Md("notes", "later edit"))
	ok, err = b8WP6Kind(t).Present(context.Background(), h, *it)
	require.NoError(t, err)
	require.False(t, ok, "base I5 / D8-18: the target no longer holds what the call returned")
}

// B3-S-R3 and B3-S-R6: changed between preview and step: target_changed, planned, untouched.
func TestWP6WriteTargetChanged(t *testing.T) {
	t.Run("edit", func(t *testing.T) {
		h, p, kp, _, _ := b8WP6PlanReplace(t)
		b8WP6Edit(t, h, "notes", b8WP6Md("notes", "R2"))
		r2 := b8WP6Rev(t, h, "notes")
		err := b8WP6Kind(t).Write(context.Background(), h, &kp.Items[0], p)
		require.Equal(t, omnpkg.CodeTargetChanged, omnpkg.CodeOf(err))
		require.Equal(t, omnpkg.ItemStatePlanned, kp.Items[0].State)
		require.Equal(t, r2, b8WP6Rev(t, h, "notes"))
	})
	t.Run("same bytes new incarnation", func(t *testing.T) {
		h, p, kp, g1, r1 := b8WP6PlanReplace(t)
		b8WP6Del(t, h, "notes")
		b8WP6Install(t, h, "notes", b8WP6CopyMap(b8WP6LiveFiles))
		g2 := b8WP6Gen(t, h, "notes")
		require.NotEqual(t, g1, g2)
		require.Equal(t, r1, b8WP6Rev(t, h, "notes"))
		err := b8WP6Kind(t).Write(context.Background(), h, &kp.Items[0], p)
		require.Equal(t, omnpkg.CodeTargetChanged, omnpkg.CodeOf(err))
		require.Equal(t, omnpkg.ItemStatePlanned, kp.Items[0].State)
		require.Equal(t, g2, b8WP6Gen(t, h, "notes"))
	})
	t.Run("hidden file added after preview", func(t *testing.T) {
		h, p, kp, _, _ := b8WP6PlanReplace(t)
		require.NoError(t, os.MkdirAll(filepath.Join(b8WP6Root(h), "notes", ".cache"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(b8WP6Root(h), "notes", ".cache", "x"), []byte("x"), 0o644))
		err := b8WP6Kind(t).Write(context.Background(), h, &kp.Items[0], p)
		require.Equal(t, omnpkg.CodeTargetChanged, omnpkg.CodeOf(err))
		require.Equal(t, omnpkg.ItemStatePlanned, kp.Items[0].State)
	})
}

// D3-13: a failed private write stops the step before any write (item planned).
func TestWP6FailedPrivateWrite(t *testing.T) {
	h, p, kp, _, r1 := b8WP6PlanReplace(t)
	private, ok := h.run.Private.(*b8WP6Priv)
	require.True(t, ok, "fixture uses the explicit failing private-store boundary")
	private.CreateErr = errors.New("disk full")
	err := b8WP6Kind(t).Write(context.Background(), h, &kp.Items[0], p)
	require.Error(t, err)
	require.Equal(t, omnpkg.ItemStatePlanned, kp.Items[0].State)
	require.Equal(t, r1, b8WP6Rev(t, h, "notes"))
}

// B3R-03 step 1, B3-S-13e: identical content: unchanged, no before-image.
func TestWP6NoopReplace(t *testing.T) {
	h := b8WP6NewHost(t, omnpkg.ItemActionReplace)
	b8WP6Install(t, h, "notes", b8WP6CopyMap(b8WP6LiveFiles))
	p, els := b8WP6Bundle("notes", b8WP6CopyMap(b8WP6LiveFiles))
	kp, err := b8WP6Kind(t).Plan(context.Background(), h, els, p, true)
	require.NoError(t, err)
	it := &kp.Items[0]
	require.Equal(t, omnpkg.ItemActionReplace, it.Action)
	require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
	require.Equal(t, omnpkg.ItemStateUnchanged, it.State)
	require.Empty(t, it.Before)
	ok, err := b8WP6Kind(t).Present(context.Background(), h, *it)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
}

// B3-S-R4, D8-8: automatic undo restores the before-image even if edited.
func TestWP6AutomaticUndo(t *testing.T) {
	h, p, kp, g1, r1 := b8WP6PlanReplace(t)
	it := &kp.Items[0]
	require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
	b8WP6Edit(t, h, "notes", b8WP6Md("notes", "edited after"))
	require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
	require.Equal(t, r1, b8WP6Rev(t, h, "notes"))
	require.Equal(t, g1, b8WP6Gen(t, h, "notes"))
	require.Equal(t, "old a", b8WP6Read(t, h, "notes", "ref/a.md"))
	require.Equal(t, omnpkg.ItemStateUndone, h.cps[len(h.cps)-1].State)
	require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it), "idempotent")
	require.Equal(t, r1, b8WP6Rev(t, h, "notes"))
}

// B3R-05: automatic undo of a deleted target re-installs it under Identity.
func TestWP6AutomaticUndoMissingFolder(t *testing.T) {
	h, p, kp, g1, r1 := b8WP6PlanReplace(t)
	it := &kp.Items[0]
	require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
	b8WP6Del(t, h, "notes")
	require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
	require.Equal(t, r1, b8WP6Rev(t, h, "notes"))
	require.Equal(t, g1, b8WP6Gen(t, h, "notes"))
}

// B3-S-R8, U3: another generation is left alone.
func TestWP6UndoOtherGeneration(t *testing.T) {
	h, p, kp, _, _ := b8WP6PlanReplace(t)
	it := &kp.Items[0]
	require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
	b8WP6Del(t, h, "notes")
	b8WP6Install(t, h, "notes", map[string]string{"SKILL.md": b8WP6Md("notes", "G2")})
	g2, r2 := b8WP6Gen(t, h, "notes"), b8WP6Rev(t, h, "notes")
	require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
	require.Equal(t, g2, b8WP6Gen(t, h, "notes"))
	require.Equal(t, r2, b8WP6Rev(t, h, "notes"))
}

// B3-S-13d, B3-S-R13 second case, P2/L-O: applying is kept, never restored.
func TestWP6UndoApplyingKept(t *testing.T) {
	h, p, kp, _, _ := b8WP6PlanReplace(t)
	it := &kp.Items[0]
	require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
	after := b8WP6Rev(t, h, "notes")
	cp := *it
	cp.State = omnpkg.ItemStateApplying
	require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, cp))
	last := h.cps[len(h.cps)-1]
	require.Equal(t, omnpkg.ItemStateKept, last.State)
	require.Equal(t, omnpkg.UndoKeptUnverifiedItem, last.KeptReason)
	require.Equal(t, after, b8WP6Rev(t, h, "notes"))
}

// B3-S-13f, P3: planned, refused and unchanged items restore nothing.
func TestWP6UndoNotOwned(t *testing.T) {
	h, payload, kp, generation, _ := b8WP6PlanReplace(t)
	require.NotEmpty(t, payload, "control: a real replacement payload was planned")
	require.NotEmpty(t, generation, "control: the target has an actual generation")
	b8WP6Edit(t, h, "notes", b8WP6Md("notes", "person"))
	r := b8WP6Rev(t, h, "notes")
	for _, st := range []string{omnpkg.ItemStatePlanned, omnpkg.ItemStateRefused, omnpkg.ItemStateUnchanged} {
		cp := kp.Items[0]
		cp.State = st
		require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, cp))
		require.Equal(t, r, b8WP6Rev(t, h, "notes"))
	}
}

// B3-S-R13: before-image across a restart: a new Host over the same private store.
func TestWP6UndoAfterRestart(t *testing.T) {
	h, p, kp, g1, r1 := b8WP6PlanReplace(t)
	it := &kp.Items[0]
	require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
	boot := &b8WP6Host{home: h.home, run: &omnpkg.RunContext{Op: omnpkg.RunOpRecover, UndoPolicy: omnpkg.UndoAutomatic, Private: h.run.Private}}
	require.NoError(t, b8WP6Kind(t).Undo(context.Background(), boot, h.cps[len(h.cps)-1]))
	require.Equal(t, r1, b8WP6Rev(t, h, "notes"))
	require.Equal(t, g1, b8WP6Gen(t, h, "notes"))
}

// D3-13 (j): a corrupted before-image reports before_image_missing and changes nothing.
func TestWP6CorruptBeforeImage(t *testing.T) {
	h, p, kp, _, _ := b8WP6PlanReplace(t)
	it := &kp.Items[0]
	require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
	after := b8WP6Rev(t, h, "notes")
	pr, ok := h.run.Private.(*b8WP6Priv)
	require.True(t, ok, "fixture exposes the before-image store for corruption")
	raw := pr.files[it.Before]
	pr.files[it.Before] = raw[:len(raw)/2]
	err := b8WP6Kind(t).Undo(context.Background(), h, *it)
	require.Error(t, err)
	require.Contains(t, err.Error(), "before_image_missing:skill:Notes")
	require.Equal(t, after, b8WP6Rev(t, h, "notes"))
}

// personGuard: Approved = the parts Changed saw at decide time.
func b8WP6PersonGuard(t *testing.T, h *b8WP6Host, it omnpkg.JournalItem) *omnpkg.UndoGuard {
	t.Helper()
	cc, ok := b8WP6Kind(t).(omnpkg.ChangeChecker)
	require.True(t, ok, "the real skill kind must supply its own footprint")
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
	h, p, kp, g1, r1 := b8WP6PlanReplace(t)
	it := &kp.Items[0]
	require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
	g := b8WP6PersonGuard(t, h, *it)
	h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
	require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
	require.Equal(t, r1, b8WP6Rev(t, h, "notes"))
	require.Equal(t, g1, b8WP6Gen(t, h, "notes"))
	require.Equal(t, []string{r1}, g.Marks["skill:notes/#revision"])
	require.Equal(t, []string{""}, g.Marks["skill:notes/ref/b.md"], "a file the before-image lacks ends absent")
	require.Len(t, g.Marks["skill:notes/ref/a.md"], 1)
	_, marked := g.Marks["skill:notes/#generation"]
	require.False(t, marked)
}

// B3-S-R14, B8-S-22d: an edit between decide and inverse survives.
func TestWP6PersonUndoKeepsLaterEdit(t *testing.T) {
	h, p, kp, _, _ := b8WP6PlanReplace(t)
	it := &kp.Items[0]
	require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
	g := b8WP6PersonGuard(t, h, *it)
	b8WP6Edit(t, h, "notes", b8WP6Md("notes", "R2 by a person"))
	r2 := b8WP6Rev(t, h, "notes")
	h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
	err := b8WP6Kind(t).Undo(context.Background(), h, *it)
	require.ErrorIs(t, err, omnpkg.ErrChangedSinceApproval)
	require.Equal(t, r2, b8WP6Rev(t, h, "notes"))
	require.Empty(t, g.Marks, "no mark is written on a difference")
}

// B3R-05: person undo of a deleted target keeps it (ErrChangedSinceApproval).
func TestWP6PersonUndoMissingFolder(t *testing.T) {
	h, p, kp, _, _ := b8WP6PlanReplace(t)
	it := &kp.Items[0]
	require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
	g := b8WP6PersonGuard(t, h, *it)
	b8WP6Del(t, h, "notes")
	h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
	require.ErrorIs(t, b8WP6Kind(t).Undo(context.Background(), h, *it), omnpkg.ErrChangedSinceApproval)
	_, statErr := os.Stat(filepath.Join(b8WP6Root(h), "notes"))
	require.True(t, errors.Is(statErr, fs.ErrNotExist))
}

// B3-S-R15, U2d: resumed after the restore took effect: undone, no outside edit;
// resumed after the marks and before the call: the restore finishes.
func TestWP6PersonUndoResume(t *testing.T) {
	t.Run("restore already took effect", func(t *testing.T) {
		h, p, kp, _, r1 := b8WP6PlanReplace(t)
		it := &kp.Items[0]
		require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
		g := b8WP6PersonGuard(t, h, *it)
		h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
		require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
		h.run.Guard = &omnpkg.UndoGuard{Approved: g.Approved, Marks: g.Marks, Mark: g.Mark}
		require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
		require.Equal(t, r1, b8WP6Rev(t, h, "notes"))
		require.Equal(t, omnpkg.ItemStateUndone, h.cps[len(h.cps)-1].State)
	})
	t.Run("marks written, call not made", func(t *testing.T) {
		h, p, kp, _, r1 := b8WP6PlanReplace(t)
		it := &kp.Items[0]
		require.NoError(t, b8WP6Kind(t).Write(context.Background(), h, it, p))
		g := b8WP6PersonGuard(t, h, *it)
		stop := errors.New("crash after marks")
		save := func(ends map[string]string) {
			for p, e := range ends {
				g.Marks[p] = append(g.Marks[p], e)
			}
		}
		g.Mark = func(ends map[string]string) error { save(ends); return stop }
		h.run.UndoPolicy, h.run.Guard = omnpkg.UndoPerson, g
		require.ErrorIs(t, b8WP6Kind(t).Undo(context.Background(), h, *it), stop)
		require.NotEmpty(t, g.Marks)
		g.Mark = func(ends map[string]string) error { save(ends); return nil }
		require.NoError(t, b8WP6Kind(t).Undo(context.Background(), h, *it))
		require.Equal(t, r1, b8WP6Rev(t, h, "notes"))
	})
}

// D-B3-1, B3-S-R7: the pipeline refuses a replace under another generation;
// nothing written, typed ErrSkillChanged, persistence none.
func TestWP6PipelineExpectGeneration(t *testing.T) {
	h := b8WP6NewHost(t, "")
	b8WP6Install(t, h, "notes", b8WP6CopyMap(b8WP6LiveFiles))
	g1, r1 := b8WP6Gen(t, h, "notes"), b8WP6Rev(t, h, "notes")
	st := filepath.Join(t.TempDir(), "notes")
	require.NoError(t, os.MkdirAll(st, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(st, "SKILL.md"), []byte(b8WP6Md("notes", "new")), 0o644))
	req := func(g string) skills.ChangeRequest {
		return skills.ChangeRequest{Kind: skills.KindInstallReplace, Slug: "notes", StagedDir: st, ReplaceLocalChanges: true,
			Expect: skills.Expectation{Revision: r1}, ExpectGeneration: g, Actor: skills.ChangeActor{Kind: "person"}}
	}
	out, err := skills.ApplyChange(b8WP6Root(h), req("another"))
	require.ErrorIs(t, err, skills.ErrSkillChanged)
	require.Equal(t, skills.PersistenceNone, out.PersistenceStatus)
	require.Equal(t, r1, b8WP6Rev(t, h, "notes"))
	_, err = skills.ApplyChange(b8WP6Root(h), skills.ChangeRequest{Kind: skills.KindInstall, Slug: "other", StagedDir: st,
		Expect: skills.Expectation{Absent: true}, ExpectGeneration: g1, Actor: skills.ChangeActor{Kind: "person"}})
	require.ErrorIs(t, err, skills.ErrInvalidInput, "an expected generation needs an expected revision")
	out, err = skills.ApplyChange(b8WP6Root(h), req(g1))
	require.NoError(t, err)
	require.Equal(t, g1, b8WP6Gen(t, h, "notes"))
	require.NotEqual(t, r1, out.Revision)
}

type b8WP6NopWC struct{ *bytes.Buffer }

func (b8WP6NopWC) Close() error { return nil }

// D3-13: capture, pack and unpack: exact bytes, modes and revision; tampering refused.
func TestWP6BeforeImageRoundTrip(t *testing.T) {
	h := b8WP6NewHost(t, "")
	b8WP6Install(t, h, "tools", map[string]string{"SKILL.md": b8WP6Md("tools", "x"), "scripts/run.sh": "#!/bin/sh\n"})
	require.NoError(t, os.Chmod(filepath.Join(b8WP6Root(h), "tools", "scripts", "run.sh"), 0o755))
	g, r := b8WP6Gen(t, h, "tools"), b8WP6Rev(t, h, "tools")
	var buf bytes.Buffer
	res, err := skills.CaptureForReplace(b8WP6Root(h), skills.SkillHistoryRoot(b8WP6Root(h)), "tools",
		func(gg, rr string) (bool, error) {
			require.Equal(t, g, gg)
			require.Equal(t, r, rr)
			return true, nil
		},
		func() (io.WriteCloser, error) { return b8WP6NopWC{&buf}, nil })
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
