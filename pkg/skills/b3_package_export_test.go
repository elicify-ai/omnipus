package skills

// B3T-02 — export capture of one skill for a bundle (#1094 slice B3).
// Traces to: /workspace/logs/1094/spec-b3-skills.md D3-1 (exportable skill),
// D3-3 (control metadata and history never travel, executable bit kept),
// D3-5 (links, special files and non-portable names refused, 422
// skill_not_exportable reasons; hidden files left out and listed, Q-B3-1 A;
// an instruction the install refuses is refused), D3-11 (skills limits: 10 MiB per file,
// 50 MiB per skill, 1,000 files), D3-12 (no secret check, no credential
// store), B3S-01 (match by skill key, installed slug used), B3S-04 (captured
// under the skills mutation lock, nothing read outside skills/<slug>/),
// dataset DB3-2 and canaries DB3-4.
//
// Expected values come from those spec rows and from the bytes each test
// writes itself, never from running the capture.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sumHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// readAllCaptured opens every captured file through the capture and returns
// path -> bytes.
func readAllCaptured(t *testing.T, c *ExportCapture) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, f := range c.Files {
		rc, err := c.Open(f.Path)
		require.NoError(t, err, "open %s", f.Path)
		b, err := io.ReadAll(rc)
		require.NoError(t, err, "read %s", f.Path)
		require.NoError(t, rc.Close())
		out[f.Path] = b
	}
	return out
}

// recordOpens installs the capture open probe and returns the recorded paths.
func recordOpens(t *testing.T) func() []string {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	prev := CaptureOpenProbe
	CaptureOpenProbe = func(op, path string) {
		mu.Lock()
		seen = append(seen, path)
		mu.Unlock()
	}
	t.Cleanup(func() { CaptureOpenProbe = prev })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

func requireRefusal(t *testing.T, err error, slug, file, reason string) {
	t.Helper()
	require.Error(t, err)
	var r *ExportRefusalError
	require.True(t, errors.As(err, &r), "want *ExportRefusalError, got %T: %v", err, err)
	assert.Equal(t, slug, r.Slug, "refusal names the skill")
	assert.Equal(t, file, r.File, "refusal names the file")
	assert.Equal(t, reason, r.Reason, "refusal reason (D3-5 / B3S-04)")
}

// TestPackageExportPlainSkill: DB3-2 `plain` — SKILL.md only.
func TestPackageExportPlainSkill(t *testing.T) {
	root := t.TempDir()
	dir := writeSkillFixture(t, root, "plain")
	want, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	require.NoError(t, err)

	c, err := CaptureForExport(root, "plain")
	require.NoError(t, err)
	assert.Equal(t, "plain", c.Slug)
	// No metadata.display_name and no H1: the loader's label is the
	// frontmatter name, which equals the slug.
	assert.Equal(t, "plain", c.DisplayName)
	require.Len(t, c.Files, 1)
	assert.Equal(t, ExportFile{Path: "SKILL.md", Size: int64(len(want)), Executable: false, SHA256: sumHex(want)}, c.Files[0])
	assert.Equal(t, int64(len(want)), c.Bytes)
	assert.Empty(t, c.Hidden)
	got := readAllCaptured(t, c)
	assert.Equal(t, want, got["SKILL.md"])
}

// TestPackageExportToolsSkill: DB3-2 `tools` and canaries CANARY_IDENTITY,
// CANARY_ORIGIN, CANARY_OLD_VERSION, hidden file .cache/x.txt (B3-S-05).
func TestPackageExportToolsSkill(t *testing.T) {
	root := t.TempDir()
	dir := writeSkillFixture(t, root, "tools")
	skillMD, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	require.NoError(t, err)
	runSh := []byte("#!/bin/sh\necho run\n")
	refA := []byte("reference text\n")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "scripts"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "ref"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scripts", "run.sh"), runSh, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ref", "a.md"), refA, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".omnipus-identity"), []byte("CANARY_IDENTITY\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".skill-origin.json"), []byte(`{"x":"CANARY_ORIGIN"}`), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".versions"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".versions", "old.md"), []byte("CANARY_OLD_VERSION"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".cache"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".cache", "x.txt"), []byte("CANARY_HIDDEN"), 0o644))
	hist := filepath.Join(SkillHistoryRoot(root), "tools")
	require.NoError(t, os.MkdirAll(hist, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(hist, "old.md"), []byte("CANARY_OLD_VERSION"), 0o644))
	opens := recordOpens(t)

	c, err := CaptureForExport(root, "tools")
	require.NoError(t, err)

	paths := make([]string, 0, len(c.Files))
	for _, f := range c.Files {
		paths = append(paths, f.Path)
	}
	assert.Equal(t, []string{"SKILL.md", "ref/a.md", "scripts/run.sh"}, paths, "regular files only, sorted by path, control entries and hidden files skipped")
	assert.Equal(t, []string{".cache/x.txt"}, c.Hidden, "hidden files listed for the not_carried row; control entries are not")
	byPath := map[string]ExportFile{}
	for _, f := range c.Files {
		byPath[f.Path] = f
	}
	if runtime.GOOS != "windows" {
		assert.True(t, byPath["scripts/run.sh"].Executable, "executable bit of run.sh kept (D3-3)")
	}
	assert.False(t, byPath["ref/a.md"].Executable)
	assert.False(t, byPath["SKILL.md"].Executable)
	assert.Equal(t, int64(len(skillMD)+len(runSh)+len(refA)), c.Bytes)

	got := readAllCaptured(t, c)
	assert.Equal(t, runSh, got["scripts/run.sh"])
	assert.Equal(t, refA, got["ref/a.md"])
	var all bytes.Buffer
	for _, b := range got {
		all.Write(b)
	}
	for _, canary := range []string{"CANARY_IDENTITY", "CANARY_ORIGIN", "CANARY_OLD_VERSION", "CANARY_HIDDEN"} {
		assert.NotContains(t, all.String(), canary)
	}
	skillDir := filepath.Join(root, "tools") + string(filepath.Separator)
	seen := opens()
	require.NotEmpty(t, seen, "positive control: the probe sees the capture's opens")
	sawInstruction := false
	for _, p := range seen {
		assert.True(t, strings.HasPrefix(p, skillDir), "opened %s outside skills/tools/", p)
		rel := strings.TrimPrefix(p, skillDir) // the temp folder itself may hold ".cache"
		assert.NotContains(t, rel, ".versions")
		assert.NotContains(t, rel, ".omnipus-identity")
		assert.NotContains(t, rel, ".skill-origin.json")
		assert.NotContains(t, rel, ".cache")
		if filepath.Base(p) == "SKILL.md" {
			sawInstruction = true
		}
	}
	assert.True(t, sawInstruction, "positive control: SKILL.md open was recorded")
}

// TestPackageExportMatchesBySkillKey: B3S-01 — matching by skill key, the
// installed folder's slug is used.
func TestPackageExportMatchesBySkillKey(t *testing.T) {
	root := t.TempDir()
	writeSkillFixture(t, root, "tools")
	c, err := CaptureForExport(root, "TOOLS")
	require.NoError(t, err)
	assert.Equal(t, "tools", c.Slug)
}

// TestPackageExportDisplayName: DB3-2 `display` and the loader's H1 fallback
// (D3-3: display_name, else H1, else slug).
func TestPackageExportDisplayName(t *testing.T) {
	root := t.TempDir()
	d := filepath.Join(root, "display")
	require.NoError(t, os.MkdirAll(d, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(d, "SKILL.md"),
		[]byte("---\nname: display\ndescription: d\nmetadata:\n  display_name: Research notes\n---\n\n# Heading\n\nbody\n"), 0o644))
	h := filepath.Join(root, "heading")
	require.NoError(t, os.MkdirAll(h, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(h, "SKILL.md"),
		[]byte("---\nname: heading\ndescription: d\n---\n\n# My Notes\n\nbody\n"), 0o644))

	c, err := CaptureForExport(root, "display")
	require.NoError(t, err)
	assert.Equal(t, "Research notes", c.DisplayName)
	c, err = CaptureForExport(root, "heading")
	require.NoError(t, err)
	assert.Equal(t, "My Notes", c.DisplayName)
}

// TestPackageExportRefusesLink: DB3-2 `linked` and canary CANARY_OUTSIDE.
func TestPackageExportRefusesLink(t *testing.T) {
	root := t.TempDir()
	dir := writeSkillFixture(t, root, "linked")
	outside := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-outside.txt")
	require.NoError(t, os.WriteFile(outside, []byte("CANARY_OUTSIDE"), 0o644))
	t.Cleanup(func() { _ = os.Remove(outside) })
	if err := os.Symlink(filepath.Join(dir, "SKILL.md"), filepath.Join(dir, "x.md")); err != nil {
		t.Skipf("symlinks not available on this system: %v", err)
	}
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "y.md")))
	opens := recordOpens(t)

	c, err := CaptureForExport(root, "linked")
	assert.Nil(t, c)
	requireRefusal(t, err, "linked", "x.md", ExportRefusalLink)
	for _, p := range opens() {
		assert.NotEqual(t, outside, p, "the link target outside the skill is never opened")
	}
}

// TestPackageExportRefusesLinkedSkillFolder: a skill folder that is itself a
// link is not an exportable skill folder (D3-1: a folder directly under
// skills/), and nothing behind it is read.
func TestPackageExportRefusesLinkedSkillFolder(t *testing.T) {
	root := t.TempDir()
	realDir := writeSkillFixture(t, t.TempDir(), "real")
	if err := os.Symlink(realDir, filepath.Join(root, "alias")); err != nil {
		t.Skipf("symlinks not available on this system: %v", err)
	}
	opens := recordOpens(t)
	_, err := CaptureForExport(root, "alias")
	require.Error(t, err)
	assert.Empty(t, opens(), "nothing behind the linked folder is opened")
}

// TestPackageExportRefusesFileName: DB3-2 `colon` (D3-5 file_name).
func TestPackageExportRefusesFileName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a file named a:b.txt cannot be created on Windows")
	}
	root := t.TempDir()
	dir := writeSkillFixture(t, root, "colon")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a:b.txt"), []byte("x"), 0o644))
	_, err := CaptureForExport(root, "colon")
	requireRefusal(t, err, "colon", "a:b.txt", ExportRefusalFileName)
}

// TestPackageExportHiddenFilesListed: Q-B3-1 A - dot-named files and
// folders below the skill folder are left out, listed, and never opened;
// the capture itself succeeds.
func TestPackageExportHiddenFilesListed(t *testing.T) {
	root := t.TempDir()
	dir := writeSkillFixture(t, root, "dotted")
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".hidden"), []byte("x"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "ref", ".git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ref", ".git", "config"), []byte("x"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ref", "a.md"), []byte("a"), 0o644))
	opens := recordOpens(t)

	c, err := CaptureForExport(root, "dotted")
	require.NoError(t, err)
	assert.Equal(t, []string{".hidden", "ref/.git/config"}, c.Hidden)
	paths := make([]string, 0, len(c.Files))
	for _, f := range c.Files {
		paths = append(paths, f.Path)
	}
	assert.Equal(t, []string{"SKILL.md", "ref/a.md"}, paths)
	seen := opens()
	require.NotEmpty(t, seen, "positive control: the probe sees the capture's opens")
	for _, p := range seen {
		require.True(t, strings.HasPrefix(p, dir+string(filepath.Separator)), "opened %s outside the skill", p)
		rel := strings.TrimPrefix(p, dir)
		assert.NotContains(t, rel, ".hidden")
		assert.NotContains(t, rel, ".git")
	}
}

// TestPackageExportRefusesCaseTwins: two paths equal but for letter case
// cannot both be created on every system; refused as file_name.
func TestPackageExportRefusesCaseTwins(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs a case-sensitive file system")
	}
	root := t.TempDir()
	dir := writeSkillFixture(t, root, "twins")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "A.md"), []byte("x"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.md"), []byte("y"), 0o644))
	_, err := CaptureForExport(root, "twins")
	requireRefusal(t, err, "twins", "a.md", ExportRefusalFileName)
}

// TestPackageExportRefusesInvalidInstruction: a skill whose instruction the
// receiving install refuses (frontmatter name differs from its folder) is
// refused at export, naming SKILL.md.
func TestPackageExportRefusesInvalidInstruction(t *testing.T) {
	root := t.TempDir()
	d := filepath.Join(root, "wrong")
	require.NoError(t, os.MkdirAll(d, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(d, "SKILL.md"), []byte("---\nname: other\ndescription: d\n---\n\nbody\n"), 0o644))
	_, err := CaptureForExport(root, "wrong")
	requireRefusal(t, err, "wrong", "SKILL.md", ExportRefusalInvalidSkill)
	var r *ExportRefusalError
	require.True(t, errors.As(err, &r))
	assert.NotEmpty(t, r.Detail, "the install's own reason travels as detail")
}

// TestPackageExportRefusesTooLarge: DB3-2 `big` and the other skills limits
// (D3-11: 10 MiB per file, 50 MiB per skill, 1,000 files).
func TestPackageExportRefusesTooLarge(t *testing.T) {
	instructionOf := func(n int) []byte {
		head := []byte("---\nname: bigmd\ndescription: d\n---\n\n")
		return append(head, bytes.Repeat([]byte("a"), n-len(head))...)
	}
	t.Run("SKILL.md over 256 KiB", func(t *testing.T) {
		root := t.TempDir()
		d := filepath.Join(root, "bigmd")
		require.NoError(t, os.MkdirAll(d, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(d, "SKILL.md"), instructionOf(256*1024+1), 0o644))
		_, err := CaptureForExport(root, "bigmd")
		requireRefusal(t, err, "bigmd", "SKILL.md", ExportRefusalTooLarge)
	})
	t.Run("SKILL.md of exactly 256 KiB is accepted", func(t *testing.T) {
		root := t.TempDir()
		d := filepath.Join(root, "bigmd")
		require.NoError(t, os.MkdirAll(d, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(d, "SKILL.md"), instructionOf(256*1024), 0o644))
		c, err := CaptureForExport(root, "bigmd")
		require.NoError(t, err)
		assert.Equal(t, int64(256*1024), c.Bytes)
	})
	t.Run("file over 10 MiB", func(t *testing.T) {
		root := t.TempDir()
		dir := writeSkillFixture(t, root, "big")
		require.NoError(t, os.WriteFile(filepath.Join(dir, "big.bin"), nil, 0o644))
		require.NoError(t, os.Truncate(filepath.Join(dir, "big.bin"), 10*1024*1024+1))
		_, err := CaptureForExport(root, "big")
		requireRefusal(t, err, "big", "big.bin", ExportRefusalTooLarge)
	})
	t.Run("file of exactly 10 MiB is accepted", func(t *testing.T) {
		root := t.TempDir()
		dir := writeSkillFixture(t, root, "edge")
		require.NoError(t, os.WriteFile(filepath.Join(dir, "edge.bin"), nil, 0o644))
		require.NoError(t, os.Truncate(filepath.Join(dir, "edge.bin"), 10*1024*1024))
		c, err := CaptureForExport(root, "edge")
		require.NoError(t, err)
		assert.Len(t, c.Files, 2)
	})
	t.Run("skill over 50 MiB", func(t *testing.T) {
		root := t.TempDir()
		dir := writeSkillFixture(t, root, "huge")
		for _, n := range []string{"a.bin", "b.bin", "c.bin", "d.bin", "e.bin", "f.bin"} {
			p := filepath.Join(dir, n)
			require.NoError(t, os.WriteFile(p, nil, 0o644))
			require.NoError(t, os.Truncate(p, 9*1024*1024)) // 6 x 9 MiB = 54 MiB
		}
		_, err := CaptureForExport(root, "huge")
		require.Error(t, err)
		var r *ExportRefusalError
		require.True(t, errors.As(err, &r), "got %T: %v", err, err)
		assert.Equal(t, ExportRefusalTooLarge, r.Reason)
		assert.Equal(t, "huge", r.Slug)
	})
	t.Run("more than 1,000 files", func(t *testing.T) {
		root := t.TempDir()
		dir := writeSkillFixture(t, root, "many")
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "f"), 0o755))
		for i := 0; i < 1000; i++ { // plus SKILL.md = 1,001 files
			require.NoError(t, os.WriteFile(filepath.Join(dir, "f", "n"+itoa(i)), []byte("x"), 0o644))
		}
		_, err := CaptureForExport(root, "many")
		require.Error(t, err)
		var r *ExportRefusalError
		require.True(t, errors.As(err, &r), "got %T: %v", err, err)
		assert.Equal(t, ExportRefusalTooLarge, r.Reason)
	})
	t.Run("exactly 1,000 files is accepted", func(t *testing.T) {
		root := t.TempDir()
		dir := writeSkillFixture(t, root, "thousand")
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "f"), 0o755))
		for i := 0; i < 999; i++ {
			require.NoError(t, os.WriteFile(filepath.Join(dir, "f", "n"+itoa(i)), []byte("x"), 0o644))
		}
		c, err := CaptureForExport(root, "thousand")
		require.NoError(t, err)
		assert.Len(t, c.Files, 1000)
	})
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}

// TestPackageExportRefusesBuiltin: DB3-2 built-in `research` (D3-1: a
// built-in never travels, by key, and a folder carrying the built-in stamp
// is not exportable either).
func TestPackageExportRefusesBuiltin(t *testing.T) {
	names := DefaultSkillNames()
	require.NotEmpty(t, names, "the binary embeds built-in skills")
	root := t.TempDir()
	writeSkillFixture(t, root, names[0])
	_, err := CaptureForExport(root, strings.ToUpper(names[0]))
	assert.True(t, errors.Is(err, ErrSkillNotExportable), "built-in by key: got %v", err)

	stamped := writeSkillFixture(t, root, "stamped")
	builtinMarkerFixture(t, stamped)
	_, err = CaptureForExport(root, "stamped")
	assert.True(t, errors.Is(err, ErrSkillNotExportable), "built-in stamp: got %v", err)
}

// TestPackageExportNotFound: B3S-03 — a root that is not installed.
func TestPackageExportNotFound(t *testing.T) {
	root := t.TempDir()
	_, err := CaptureForExport(root, "gone")
	assert.True(t, errors.Is(err, ErrNotFound), "absent: got %v", err)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "empty"), 0o755))
	_, err = CaptureForExport(root, "empty")
	assert.True(t, errors.Is(err, ErrNotFound), "folder without SKILL.md is not a skill: got %v", err)
	_, err = CaptureForExport(root, "../outside")
	assert.True(t, errors.Is(err, ErrNotFound), "an invalid slug names no installed skill: got %v", err)
}

// TestPackageExportOpenDetectsLaterChange: the capture is the coherent
// snapshot; bytes read later must equal it, or the read fails (B3S-04
// "captured coherently").
func TestPackageExportOpenDetectsLaterChange(t *testing.T) {
	root := t.TempDir()
	dir := writeSkillFixture(t, root, "moving")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.md"), []byte("first"), 0o644))
	c, err := CaptureForExport(root, "moving")
	require.NoError(t, err)

	t.Run("same size, other bytes", func(t *testing.T) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "a.md"), []byte("FIRST"), 0o644))
		rc, err := c.Open("a.md")
		require.NoError(t, err)
		_, err = io.ReadAll(rc)
		_ = rc.Close()
		assert.True(t, errors.Is(err, ErrSkillChangedDuringExport), "got %v", err)
	})
	t.Run("grown", func(t *testing.T) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "a.md"), []byte("first and more"), 0o644))
		rc, err := c.Open("a.md")
		require.NoError(t, err)
		_, err = io.ReadAll(rc)
		_ = rc.Close()
		assert.True(t, errors.Is(err, ErrSkillChangedDuringExport), "got %v", err)
	})
	t.Run("replaced by a link to a file outside", func(t *testing.T) {
		outside := filepath.Join(t.TempDir(), "secret.txt")
		require.NoError(t, os.WriteFile(outside, []byte("CANARY_OUTSIDE"), 0o644))
		require.NoError(t, os.Remove(filepath.Join(dir, "a.md")))
		if err := os.Symlink(outside, filepath.Join(dir, "a.md")); err != nil {
			t.Skipf("symlinks not available: %v", err)
		}
		rc, err := c.Open("a.md")
		var got []byte
		if err == nil {
			got, err = io.ReadAll(rc)
			_ = rc.Close()
		}
		require.Error(t, err)
		assert.NotContains(t, string(got), "CANARY_OUTSIDE")
	})
	t.Run("a path that was not captured", func(t *testing.T) {
		_, err := c.Open("SKILL.md/../a.md")
		require.Error(t, err)
		_, err = c.Open("other.md")
		require.Error(t, err)
	})
}

// TestPackageExportWaitsForMutationLock: B3S-04 — the capture runs under
// the skills mutation lock of the root.
func TestPackageExportWaitsForMutationLock(t *testing.T) {
	root := t.TempDir()
	writeSkillFixture(t, root, "locked")
	opens := recordOpens(t)
	release := make(chan struct{})
	held := make(chan struct{})
	lockDone := make(chan error, 1)
	go func() {
		lockDone <- WithMutationLock(root, func() error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	captured := make(chan error, 1)
	go func() {
		_, err := CaptureForExport(root, "locked")
		captured <- err
	}()
	select {
	case err := <-captured:
		t.Fatalf("capture finished while the mutation lock was held (err %v)", err)
	case <-time.After(150 * time.Millisecond):
	}
	assert.Empty(t, opens(), "no file was read while another holder had the lock")
	close(release)
	require.NoError(t, <-lockDone)
	require.NoError(t, <-captured)
	assert.NotEmpty(t, opens())
}

// TestPackageExportableSkills: D3-1 — the exportable skills of a root, in
// B3S-01 order (skill key, then slug), built-ins, stamped folders, dot
// folders, links and folders without SKILL.md left out.
func TestPackageExportableSkills(t *testing.T) {
	root := t.TempDir()
	writeSkillFixture(t, root, "zeta")
	writeSkillFixture(t, root, "Alpha")
	d := filepath.Join(root, "display")
	require.NoError(t, os.MkdirAll(d, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(d, "SKILL.md"),
		[]byte("---\nname: display\ndescription: d\nmetadata:\n  display_name: Research notes\n---\nbody\n"), 0o644))
	writeSkillFixture(t, root, DefaultSkillNames()[0])
	builtinMarkerFixture(t, writeSkillFixture(t, root, "stamped"))
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".staging", "x"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "nofile"), 0o755))
	if err := os.Symlink(writeSkillFixture(t, t.TempDir(), "real"), filepath.Join(root, "alias")); err != nil {
		t.Logf("symlinks not available, alias row not exercised: %v", err)
	}

	got, err := ExportableSkills(root)
	require.NoError(t, err)
	assert.Equal(t, []ExportableSkill{
		{Slug: "Alpha", DisplayName: "Alpha"},
		{Slug: "display", DisplayName: "Research notes"},
		{Slug: "zeta", DisplayName: "zeta"},
	}, got)

	empty, err := ExportableSkills(filepath.Join(root, "absent"))
	require.NoError(t, err, "no skills folder means no skills")
	assert.Empty(t, empty)
}
