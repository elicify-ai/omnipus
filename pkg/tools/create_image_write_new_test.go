package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func a1Write(t *testing.T, path string, body []byte) {
	t.Helper()
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
}

func a1File(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(got) != string(want) {
		t.Fatalf("%s: file bytes differ (got %d, want %d)", path, len(got), len(want))
	}
}

func a1Entries(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("directory entries = %q, want %q", names, want)
	}
}

func a1FolderHandle(t *testing.T, rootDir, rel string) *PathHandle {
	t.Helper()
	h, err := ResolvePath(context.Background(), confinedPolicy(t, rootDir), "create_image", a1CallID, FSOpWrite, rel)
	if err != nil {
		t.Fatal(err)
	}
	root := h.root
	if root == nil {
		t.Fatal("fixture did not resolve to a rooted output handle")
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	return h
}

func a1SaveName(t *testing.T, h *PathHandle, asked, want string, content []byte) {
	t.Helper()
	got, err := h.WriteNew(asked, content)
	if err != nil || got != want {
		t.Fatalf("WriteNew(%q) = %q, %v; want %q", asked, got, err, want)
	}
	a1File(t, filepath.Join(h.abs, want), content)
}

// FR-21, T-24, Names #7: case-folded collisions must not replace a file.
func TestA1WriteNewKeepsFreeNamesAndNumbersCaseFoldedCollisions(t *testing.T) {
	dir := t.TempDir()
	h := a1FolderHandle(t, dir, ".")
	a1SaveName(t, h, "Boat.png", "Boat.png", []byte("original"))
	a1SaveName(t, h, "boat.png", "boat (1).png", []byte("first"))
	a1SaveName(t, h, "boat.png", "boat (2).png", []byte("second"))
	a1Entries(t, dir, "Boat.png", "boat (1).png", "boat (2).png")
	a1File(t, filepath.Join(dir, "Boat.png"), []byte("original"))
	a1File(t, filepath.Join(dir, "boat (1).png"), []byte("first"))
}

// FR-21, T-24, Names #7: the ending and collision number count toward both limits.
func TestA1WriteNewShortensOnlyTheStemAtRuneAndByteLimits(t *testing.T) {
	for _, tc := range []struct{ label, asked, free, taken string }{
		{"character limit", strings.Repeat("ä", 97) + ".png", strings.Repeat("ä", 96) + ".png", strings.Repeat("ä", 92) + " (1).png"},
		{"exactly 100 characters", strings.Repeat("ä", 96) + ".png", strings.Repeat("ä", 96) + ".png", strings.Repeat("ä", 92) + " (1).png"},
		{"byte limit", strings.Repeat("😀", 62) + "ää.png", strings.Repeat("😀", 62) + "ä.png", strings.Repeat("😀", 61) + "ä (1).png"},
		{"exactly 255 bytes", strings.Repeat("😀", 62) + "äz.png", strings.Repeat("😀", 62) + "äz.png", strings.Repeat("😀", 61) + "ä (1).png"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			dir := t.TempDir()
			h := a1FolderHandle(t, dir, ".")
			a1SaveName(t, h, tc.asked, tc.free, []byte("first"))
			a1SaveName(t, h, tc.asked, tc.taken, []byte("second"))
			for _, name := range []string{tc.free, tc.taken} {
				if !utf8.ValidString(name) || len(name) > 255 || utf8.RuneCountInString(name) > 100 {
					t.Fatalf("invalid test oracle %q", name)
				}
			}
			a1File(t, filepath.Join(dir, tc.free), []byte("first"))
		})
	}
}

// FR-21, T-24: concurrent calls save every payload independently.
func TestA1WriteNewEightConcurrentWritesKeepEveryPayload(t *testing.T) {
	dir := t.TempDir()
	h := a1FolderHandle(t, dir, ".")
	type saved struct {
		name string
		body []byte
		err  error
	}
	start := make(chan struct{})
	ready := make(chan struct{}, 8)
	results := make(chan saved, 8)
	for i := range 8 {
		go func() {
			body := []byte(fmt.Sprintf("payload %d", i))
			ready <- struct{}{}
			<-start
			name, err := h.WriteNew("boat.png", body)
			results <- saved{name, body, err}
		}()
	}
	for range 8 {
		<-ready
	}
	close(start)
	want := map[string]bool{"boat.png": true}
	for i := 1; i < 8; i++ {
		want[fmt.Sprintf("boat (%d).png", i)] = true
	}
	for range 8 {
		got := <-results
		if got.err != nil || !want[got.name] {
			t.Errorf("concurrent WriteNew gave duplicate, invalid name or error: %q, %v", got.name, got.err)
			continue
		}
		delete(want, got.name)
		a1File(t, filepath.Join(dir, got.name), got.body)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 8 || len(want) != 0 {
		t.Fatalf("got %d entries, unsaved names %v, error %v; want all 8", len(entries), want, err)
	}
}

// FR-21: a link occupies its name even when its destination is missing.
func TestA1WriteNewTreatsLinksAsTaken(t *testing.T) {
	for _, present := range []bool{false, true} {
		t.Run(fmt.Sprintf("target present %t", present), func(t *testing.T) {
			dir := t.TempDir()
			h := a1FolderHandle(t, dir, ".")
			target := filepath.Join(t.TempDir(), "outside.png")
			if present {
				a1Write(t, target, []byte("outside"))
			}
			alias := filepath.Join(dir, "boat.png")
			if err := os.Symlink(target, alias); err != nil {
				t.Fatal(err)
			}
			a1SaveName(t, h, "boat.png", "boat (1).png", []byte("new"))
			if got, err := os.Readlink(alias); err != nil || got != target {
				t.Fatalf("link changed: %q, %v", got, err)
			}
			if present {
				a1File(t, target, []byte("outside"))
			} else if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("dangling target changed: %v", err)
			}
		})
	}
}

// FR-19, FR-21, Names #5–6: invalid names and exhausted numbers do not write.
func TestA1WriteNewRefusesBadNamesAndExhaustedNumbers(t *testing.T) {
	t.Run("invalid", func(t *testing.T) {
		dir := t.TempDir()
		h := a1FolderHandle(t, dir, ".")
		for _, name := range []string{"../boat.png", "a/b.png", `a\b.png`, "/tmp/b.png", "..", "CON.png", "boat?.png", "boat.", "boat ", "boat ."} {
			if got, err := h.WriteNew(name, []byte("new")); err == nil || got != "" {
				t.Errorf("invalid %q gave %q, %v", name, got, err)
			}
		}
		a1Entries(t, dir)
	})
	t.Run("exhausted", func(t *testing.T) {
		dir := t.TempDir()
		h := a1FolderHandle(t, dir, ".")
		a1Write(t, filepath.Join(dir, "boat.png"), []byte("original"))
		for i := 1; i <= 1000; i++ {
			a1Write(t, filepath.Join(dir, fmt.Sprintf("boat (%d).png", i)), []byte("occupied"))
		}
		if got, err := h.WriteNew("boat.png", []byte("new")); err == nil || got != "" {
			t.Fatalf("exhausted numbering = %q, %v", got, err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1001 {
			t.Fatalf("exhausted directory changed: %d entries, %v", len(entries), err)
		}
		a1File(t, filepath.Join(dir, "boat.png"), []byte("original"))
		for i := 1; i <= 1000; i++ {
			a1File(t, filepath.Join(dir, fmt.Sprintf("boat (%d).png", i)), []byte("occupied"))
		}
	})
}

// FR-38, T-28: partial write or failed close removes only the attempted new file.
func TestA1WriteNewCleansUpOnlyOwnFileOnWriteOrCloseFailure(t *testing.T) {
	injected := errors.New("test write stopped after partial data")
	for _, tc := range []struct {
		name string
		end  func(*os.File) error
		want error
	}{
		{"write", func(*os.File) error { return injected }, injected},
		{"close", func(f *os.File) error { return f.Close() }, os.ErrClosed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			h := a1FolderHandle(t, dir, ".")
			a1Write(t, filepath.Join(dir, "Boat.png"), []byte("original"))
			a1Write(t, filepath.Join(dir, "neighbour.png"), []byte("unchanged"))
			var wrote bool
			got, err := h.writeNew("boat.png", func(f *os.File) error {
				n, err := f.WriteString("partial")
				if err != nil || n != len("partial") {
					t.Errorf("partial-write fixture wrote %d bytes: %v", n, err)
					return errors.New("fault fixture failed")
				}
				wrote = true
				return tc.end(f)
			})
			if !wrote || got != "" || !errors.Is(err, tc.want) {
				t.Fatalf("wrote %t, name %q, err %v; want partial write, no name and %v", wrote, got, err, tc.want)
			}
			a1Entries(t, dir, "Boat.png", "neighbour.png")
			a1File(t, filepath.Join(dir, "Boat.png"), []byte("original"))
			a1File(t, filepath.Join(dir, "neighbour.png"), []byte("unchanged"))
		})
	}
}

// FR-38, T-28: a cleanup failure must not hide the original write failure.
func TestA1WriteNewKeepsBothErrorsWhenCleanupFails(t *testing.T) {
	dir := t.TempDir()
	h := a1FolderHandle(t, dir, ".")
	a1Write(t, filepath.Join(dir, "boat.png"), []byte("original"))
	name := filepath.Join(dir, "boat (1).png")
	parked := filepath.Join(dir, "fault-fixture-partial")
	primary := errors.New("write failed after partial data")
	var armed bool
	got, err := h.writeNew("boat.png", func(f *os.File) error {
		if _, e := f.WriteString("partial"); e != nil {
			return e
		}
		if e := f.Close(); e != nil {
			return e
		}
		if e := os.Rename(name, parked); e != nil {
			return e
		}
		if e := os.Mkdir(name, 0o700); e != nil {
			return e
		}
		a1Write(t, filepath.Join(name, "occupied"), []byte("unrelated"))
		armed = true
		return primary
	})
	var cleanup *os.PathError
	if !armed || got != "" || !errors.Is(err, primary) || !errors.As(err, &cleanup) || filepath.Base(cleanup.Path) != "boat (1).png" {
		t.Fatalf("armed=%t name=%q err=%v; want write and removal errors, no name", armed, got, err)
	}
	a1File(t, filepath.Join(dir, "boat.png"), []byte("original"))
	a1File(t, filepath.Join(name, "occupied"), []byte("unrelated"))
}

// FR-19: handles that cannot write do not create a file or probe.
func TestA1WriteNewAndCheckWritableRefuseIneligibleHandles(t *testing.T) {
	for _, tc := range []struct {
		name  string
		alter func(*PathHandle)
		want  error
	}{
		{"read only", func(h *PathHandle) { h.readOnly = true }, ErrHandleReadOnly},
		{"skill", func(h *PathHandle) { h.skillWrite = &skillWriteTarget{} }, ErrCarveOut},
		{"no root", func(h *PathHandle) { h.root = nil }, ErrCarveOut},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			h := a1FolderHandle(t, dir, ".")
			tc.alter(h)
			if got, err := h.WriteNew("boat.png", []byte("new")); got != "" || !errors.Is(err, tc.want) {
				t.Fatalf("WriteNew=%q,%v, want no name and %v", got, err, tc.want)
			}
			if err := h.CheckWritable(); err == nil {
				t.Fatal("CheckWritable accepted an ineligible handle")
			}
			a1Entries(t, dir)
		})
	}
}

func TestA1CheckWritableCreatesMissingFolderWithoutLeavingAProbe(t *testing.T) {
	dir := t.TempDir()
	h := a1FolderHandle(t, dir, "images")
	if err := h.CheckWritable(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(h.abs)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o755) {
		t.Fatalf("created output folder mode = %v, want directory with 0755", info.Mode())
	}
	a1Entries(t, h.abs)
	a1Write(t, filepath.Join(h.abs, "keep.png"), []byte("untouched"))
	if err := h.CheckWritable(); err != nil {
		t.Fatal(err)
	}
	a1Entries(t, h.abs, "keep.png")
	a1File(t, filepath.Join(h.abs, "keep.png"), []byte("untouched"))
}

func TestA1CheckWritableRefusesAFileInPlaceOfTheFolder(t *testing.T) {
	dir := t.TempDir()
	h := a1FolderHandle(t, dir, "images")
	a1Write(t, h.abs, []byte("not a directory"))
	if err := h.CheckWritable(); err == nil {
		t.Fatal("CheckWritable accepted a file as an output directory")
	}
	a1Entries(t, dir, "images")
	a1File(t, h.abs, []byte("not a directory"))
}
