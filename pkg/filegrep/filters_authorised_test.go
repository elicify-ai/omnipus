package filegrep

// T-U-13 (library-search-2205-spec.md 16.2, BS-39; SEC-2): metadata is used
// for matching or display only after the authorisation check passed for that
// name. The instrument is a guarding wrapper that refuses ONE name — the
// same class of check the production guard applies (SEC-2's "the guard's
// full Stat"). The refused file: never a hit, its record never used, and the
// filtered result identical to the same search on the tree without it.
//
// RED NOTE: references the size/modified bound surface of 15.2. The compile
// failure naming it is this file's saved RED.

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"
)

// guardRefusesOneFS refuses one exact name with a permission error — both
// Stat and Open — and serves everything else from the inner FS.
type guardRefusesOneFS struct {
	inner  fs.FS
	refuse string
}

func (g guardRefusesOneFS) Open(name string) (fs.File, error) {
	if name == g.refuse {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	return g.inner.Open(name)
}

func (g guardRefusesOneFS) ReadDir(name string) ([]fs.DirEntry, error) {
	return fs.ReadDir(g.inner, name)
}

func (g guardRefusesOneFS) Stat(name string) (fs.FileInfo, error) {
	if name == g.refuse {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrPermission}
	}
	return fs.Stat(g.inner, name)
}

func TestMetadata_AuthorisedReadOnly(t *testing.T) {
	// BS-39: the protected file must have "a size and date unlike every other
	// file", so a leak is detectable; alsobig.txt keeps a DIFFERENT old date
	// (2020-01-01) and its own size (520), both inside the bounds.
	secretMod := time.Date(2019, 6, 1, 0, 0, 0, 0, time.UTC)
	alsobigMod := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	alsobig := make([]byte, 520) // 520 bytes: also passes the size bound
	with := fstest.MapFS{
		"normal1.txt": {Data: []byte("aaa")},
		"normal2.txt": {Data: []byte("bbb")},
		"alsobig.txt": {Data: alsobig},
		"secret.txt":  {Data: []byte(protectedBody2205)}, // 1,024 bytes: its size is unique
	}
	without := fstest.MapFS{
		"normal1.txt": {Data: []byte("aaa")},
		"normal2.txt": {Data: []byte("bbb")},
		"alsobig.txt": {Data: alsobig},
	}

	// Realise mtimes through a temp dir so the size/modified filters have a
	// real decision to make; the guard refuses the secret's name there too.
	dir := t.TempDir()
	for name, f := range with {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.WriteFile(p, f.Data, 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	chtimes := func(name string, mod time.Time) {
		t.Helper()
		if err := os.Chtimes(filepath.Join(dir, name), mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	chtimes("secret.txt", secretMod)
	chtimes("alsobig.txt", alsobigMod)

	// A size/modified filter ONLY the protected file would pass
	// (>= 500 bytes AND modified before 2021).
	boundOpts := Options{
		MinSizeBytes: 500, HasMinSizeBytes: true,
		ModifiedBefore: time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC), HasModifiedBefore: true,
	}

	resGuarded, err := Search(t.Context(), []Root{{Name: "", FS: guardRefusesOneFS{inner: os.DirFS(dir), refuse: "secret.txt"}}}, boundOpts)
	if err != nil {
		t.Fatalf("guarded search: %v", err)
	}
	resWithout, err := Search(t.Context(), []Root{{Name: "", FS: without}}, boundOpts)
	if err != nil {
		t.Fatalf("without-search: %v", err)
	}

	// The protected file is never a hit, under any name or shape, and its own
	// size and dates (unlike every other file's, BS-39) appear nowhere: no hit
	// may carry the secret's exact size (1,024) or its exact modification
	// instant. The legitimate alsobig.txt (520 bytes, 2020-01-01) must and
	// does pass, so these guards stay meaningful.
	secretSize := int64(len(protectedBody2205))
	for _, h := range resGuarded.Hits {
		if filepath.Base(h.Path) == "secret.txt" {
			t.Fatalf("SEC-2/BS-39: the refused file must never be a hit, got %q", h.Path)
		}
		if h.Size == secretSize {
			t.Fatalf("SEC-2/BS-39: the protected file's size (%d) appears on hit %q", secretSize, h.Path)
		}
		if !h.ModTime.IsZero() && h.ModTime.Equal(secretMod) {
			t.Fatalf("SEC-2/BS-39: the protected file's modification instant appears on hit %q", h.Path)
		}
	}
	// The filtered result is IDENTICAL to the same search without the file:
	// its metadata must not even decide another row. The legitimate
	// alsobig.txt passes the bounds in both runs, so the equality is
	// non-empty and meaningful.
	got := hitPaths2205(resGuarded.Hits)
	want := hitPaths2205(resWithout.Hits)
	if len(want) != 1 || want[0] != "alsobig.txt" {
		t.Fatalf("fixture broken: the unguarded search must admit exactly alsobig.txt, got %v", want)
	}
	if len(got) != len(want) {
		t.Fatalf("BS-39: guarded result %v must equal the search without the file %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("BS-39: guarded result %v must equal the search without the file %v", got, want)
		}
	}
	if resGuarded.Stats.FilesSkippedProblems < 1 {
		t.Fatalf("SEC-2: the refused file's failed authorisation is a per-file problem, got %d skipped-problems", resGuarded.Stats.FilesSkippedProblems)
	}
}

const protectedBody2205 = "0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF" +
	"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF" +
	"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF" +
	"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF" +
	"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF" +
	"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF" +
	"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF" +
	"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF" +
	"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF" +
	"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF" +
	"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF" +
	"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF" +
	"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF" +
	"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF" +
	"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF" +
	"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF"
