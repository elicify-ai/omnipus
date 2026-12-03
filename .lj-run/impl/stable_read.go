package omnpkg

import (
	"errors"
	"io"
	"io/fs"
	"os"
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

// ReadStableIn is ReadStable for name inside root: every Lstat and Open goes
// through the os.Root, so no link or ".." leads out of it (B5 request
// R-B5-7: memory capture reads inside the memory room).
func ReadStableIn(root *os.Root, name string, o StableReadOptions, consume func(r io.Reader) error) (present bool, err error) {
	return readStable(root, name, o, consume)
}

// stableSource is where ReadStable looks: the plain file system or an os.Root.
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
	if !os.SameFile(before, opened) || changed(before, opened) {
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
	if err != nil || !os.SameFile(before, after) || changed(before, after) || cr.n != after.Size() {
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
