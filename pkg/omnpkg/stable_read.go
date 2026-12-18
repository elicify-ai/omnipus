package omnpkg

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
	"time"
)

// CheckChangedWhileReading is the details.check value when a file kept
// changing while it was copied for export (LJ-05).
const CheckChangedWhileReading = "changed_while_reading"

// StableReadOptions say how ReadStable reports a refusal.
type StableReadOptions struct {
	File     string   // details.file: the item-relative name, never a host path
	MaxBytes int64    // per-file cap; a larger file is refused check too_large
	Code     string   // refusal code; "" means agent_file_unreadable
	Detail   []string // extra key/value details, e.g. "agent_id", id
}

// sourceReadError marks a read failure of the source file inside consume.
type sourceReadError struct{ err error }

func (e *sourceReadError) Error() string { return "omnpkg: read source file: " + e.err.Error() }
func (e *sourceReadError) Unwrap() error { return e.err }

// ReadStable copies one source file into consume with B1's readSourceFile
// rules (no link, regular file, readable, at most MaxBytes, the opened file
// is the file checked) and the re-read rule of DLJ-3: when the file's
// identity, size or modification time changed while it was copied, consume
// is called once more with a fresh reader; a second change refuses with
// check changed_while_reading. consume must discard anything an earlier call
// produced. An absent file reports present=false and calls nothing.
//
// A change inside the file system's time resolution that keeps the size is
// not visible to this check; the entity lock (agentstore.CaptureForExport)
// covers store writes, this rule covers writers that bypass it.
func ReadStable(path string, o StableReadOptions, consume func(r io.Reader) error) (present bool, err error) {
	return readStable(osSource{}, path, o, consume)
}

// ReadStableIn is ReadStable for rel inside root, opened without ever
// following a link (base S6 "Rooted capture", DLJ-3, LJ3-06): every folder
// of rel is opened relative to the one before it with no-follow semantics
// (Unix: openat O_DIRECTORY|O_NOFOLLOW; Windows: NtCreateFile with
// FILE_OPEN_REPARSE_POINT and reparse points refused), and the leaf with
// O_NOFOLLOW|O_NONBLOCK, then checked to be the file inspected before the
// open. os.Root is used only as the handle of the root folder: it follows
// links that stay inside the root, so it is not the protection.
//
// rel uses "/" and must not be empty, absolute, or hold "", "." or ".."
// segments. A link at a folder or at the leaf before the open is refused
// check link; a leaf swapped to a link after the check fails its open and is
// refused check unreadable; its target is never opened. A hard link to a
// file inside the root cannot be told apart and is a stated limit.
func ReadStableIn(root *os.Root, rel string, o StableReadOptions, consume func(r io.Reader) error) (present bool, err error) {
	if _, serr := splitRel(rel); serr != nil {
		return false, stableRefusal(o, CheckUnreadable)
	}
	dir, err := root.Open(".")
	if err != nil {
		return false, stableRefusal(o, CheckUnreadable)
	}
	defer dir.Close()
	return readStable(noFollowSource{dir: dir}, rel, o, consume)
}

// splitRel splits a root-relative name into its segments.
func splitRel(rel string) ([]string, error) {
	parts := strings.Split(rel, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || strings.ContainsRune(p, '\\') {
			return nil, fmt.Errorf("omnpkg: rooted name %q is not a clean relative path", rel)
		}
	}
	return parts, nil
}

// linkError reports a link met at a component of a rooted name.
type linkError struct{ name string }

func (e linkError) Error() string { return "omnpkg: " + e.name + " is a link" }

// linkInfo is the FileInfo of a link met while walking a rooted name, so the
// check before the open refuses it as a link.
type linkInfo struct{ name string }

func (i linkInfo) Name() string       { return i.name }
func (i linkInfo) Size() int64        { return 0 }
func (i linkInfo) Mode() fs.FileMode  { return fs.ModeSymlink }
func (i linkInfo) ModTime() time.Time { return time.Time{} }
func (i linkInfo) IsDir() bool        { return false }
func (i linkInfo) Sys() any           { return nil }

// testHookBeforeLeafOpen runs after the last check and before the leaf open
// of a rooted read (the swap test). Production code never sets it.
var testHookBeforeLeafOpen func(rel string)

// SetBeforeLeafOpenForTest sets the hook run between the last check and the
// leaf open of ReadStableIn, and returns the function that clears it (safe
// to call twice). Production code never calls it.
func SetBeforeLeafOpenForTest(fn func(rel string)) (restore func()) {
	testHookBeforeLeafOpen = fn
	return func() { testHookBeforeLeafOpen = nil }
}

// stableSource is where ReadStable looks: the plain file system or the
// no-follow walk below a root folder.
type stableSource interface {
	Lstat(name string) (fs.FileInfo, error)
	Open(name string) (*os.File, error)
}

type osSource struct{}

func (osSource) Lstat(name string) (fs.FileInfo, error) { return os.Lstat(name) }
func (osSource) Open(name string) (*os.File, error)     { return os.Open(name) }

func readStable(src stableSource, path string, o StableReadOptions, consume func(r io.Reader) error) (present bool, err error) {
	refuse := func(check string) error { return stableRefusal(o, check) }
	for attempt := 0; attempt < 2; attempt++ {
		stable, err := copyOnce(src, path, o.MaxBytes, attempt, refuse, consume)
		if err != nil {
			if errors.Is(err, errAbsent) {
				return false, nil
			}
			return true, err
		}
		if stable {
			return true, nil
		}
	}
	return true, refuse(CheckChangedWhileReading)
}

// stableRefusal is the refusal of o with details.check check.
func stableRefusal(o StableReadOptions, check string) *PackageError {
	code := o.Code
	if code == "" {
		code = CodeAgentFileUnreadable
	}
	kv := append([]string{"file", o.File, "check", check}, o.Detail...)
	return newErr(code, kv...)
}

var errAbsent = errors.New("omnpkg: source file absent")

// copyOnce runs one checked copy and reports whether the file stayed the
// same throughout. A file that vanishes after the first attempt counts as a
// change, not as absent.
func copyOnce(src stableSource, path string, maxBytes int64, attempt int, refuse func(string) error, consume func(io.Reader) error) (bool, error) {
	before, err := src.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if attempt == 0 {
			return false, errAbsent
		}
		return false, nil
	}
	if err != nil {
		return false, refuse(CheckUnreadable)
	}
	if err = checkSourceMode(before, maxBytes, refuse); err != nil {
		return false, err
	}
	f, err := src.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil // removed or replaced between the checks
	}
	if err != nil {
		return false, refuse(CheckUnreadable)
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return false, refuse(CheckUnreadable)
	}
	if !sameFile(before, opened) || changed(before, opened) {
		return false, nil // swapped before the copy began: never pass its bytes on
	}
	cr := &capReader{r: &countingReader{r: f}, max: maxBytes}
	err = consume(cr)
	if cr.over {
		return false, refuse(CheckTooLarge)
	}
	if err != nil {
		var se *sourceReadError
		if errors.As(err, &se) {
			return false, refuse(CheckUnreadable)
		}
		return false, err
	}
	after, err := src.Lstat(path)
	if err != nil || !sameFile(before, after) || changed(before, after) || cr.n != after.Size() {
		return false, nil
	}
	return true, nil
}

// checkSourceMode applies the pre-open rules of B1's readSourceFile.
func checkSourceMode(fi fs.FileInfo, maxBytes int64, refuse func(string) error) error {
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		return refuse(CheckLink)
	case !fi.Mode().IsRegular():
		return refuse(CheckNotRegular)
	case fi.Mode().Perm()&0o444 == 0:
		return refuse(CheckUnreadable)
	case fi.Size() > maxBytes:
		return refuse(CheckTooLarge)
	}
	return nil
}

func changed(a, b fs.FileInfo) bool {
	return a.Size() != b.Size() || !a.ModTime().Equal(b.ModTime())
}

// errOverCap ends a copy whose source holds more than the cap.
var errOverCap = errors.New("omnpkg: source file is larger than its cap")

// capReader passes at most max bytes on; when the source has one more byte it
// reports errOverCap instead, so a consumer never holds more than the cap.
type capReader struct {
	r    io.Reader
	max  int64
	n    int64
	over bool
}

func (c *capReader) Read(p []byte) (int, error) {
	if c.n >= c.max {
		var one [1]byte
		k, err := c.r.Read(one[:])
		if k > 0 {
			c.over = true
			return 0, errOverCap
		}
		return 0, err
	}
	if int64(len(p)) > c.max-c.n {
		p = p[:c.max-c.n]
	}
	k, err := c.r.Read(p)
	c.n += int64(k)
	return k, err
}

// countingReader counts bytes and tags read errors so ReadStable can tell a
// source read failure from a consumer failure.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if err != nil && !errors.Is(err, io.EOF) {
		return n, &sourceReadError{err: err}
	}
	return n, err
}

// RootedEntry is one name of a folder listed by ListDirIn. Mode carries the
// entry's own type, never its target's: fs.ModeSymlink for a link (also a
// Windows junction or other reparse point), fs.ModeDir for a folder, no
// type bit for a regular file, fs.ModeNamedPipe, fs.ModeSocket,
// fs.ModeDevice or fs.ModeIrregular for the rest. Mode also carries the
// entry's own permission bits (Mode.Perm(), e.g. a script's executable
// bit), so a caller that means the type compares Mode.Type() or uses
// IsDir/IsRegular, never Mode itself.
type RootedEntry struct {
	Name string
	Mode fs.FileMode
	Size int64
}

// ListDirIn lists the folder rel inside root without following a link at any
// component (base S6 "Rooted capture"; B6 workspace capture, B5 rooms): every
// folder of rel, the listed folder included, is opened relative to the one
// before it with no-follow semantics, and each name is described from the
// folder handle without following it. A folder of rel that is a link is
// refused as stableRefusal(o, CheckLink) and nothing is listed; a missing
// folder answers fs.ErrNotExist. rel "." lists the root itself. Entries are
// sorted by name. The caller decides what a link or special entry means for
// its kind (list it, refuse it); it never opens one through this function.
func ListDirIn(root *os.Root, rel string, o StableReadOptions) ([]RootedEntry, error) {
	var parts []string
	if rel != "." {
		p, err := splitRel(rel)
		if err != nil {
			return nil, stableRefusal(o, CheckUnreadable)
		}
		parts = p
	}
	dir, err := root.Open(".")
	if err != nil {
		return nil, stableRefusal(o, CheckUnreadable)
	}
	defer dir.Close()
	out, err := noFollowSource{dir: dir}.list(parts)
	var le linkError
	switch {
	case errors.As(err, &le):
		return nil, stableRefusal(o, CheckLink)
	case errors.Is(err, fs.ErrNotExist):
		return nil, err
	case err != nil:
		return nil, stableRefusal(o, CheckUnreadable)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
