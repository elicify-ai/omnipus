package omnpkg

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// DiskPayloadSource is the PayloadSource over an extracted payload folder
// (base S6, spec-large-files-jobs.md DLJ-5, DLJ-18, LJ-20). Every file is
// read through one os.Root on the folder, so a name cannot leave it. Each
// read checks the manifest's size and SHA-256:
//   - Open returns a reader that fails payload_changed (details.file) as
//     soon as the file yields more than its listed size, and at end of file
//     when the size or hash differ;
//   - Close before end of file reads the rest, checks it and returns the
//     error, so a consumer that reads a prefix cannot pass changed bytes;
//   - the source remembers its first integrity error (IntegrityErr), which
//     the apply loop asks after every Write and WriteBatch.
//
// VerifyAll re-hashes every listed file before the first write. A file that
// is missing, is not a regular file, or cannot be read in full counts as
// changed: the staged payload is the source's own and nothing else writes
// it.
type DiskPayloadSource struct {
	root  *os.Root
	files map[string]FileInfo
	paths []string
	// exec is each manifest element's executable list, keyed by
	// elementKey (D3-3, D3-6); an element without one has an empty list.
	exec map[elementKey][]string

	mu       sync.Mutex
	firstErr error
}

// OpenDiskPayload opens the payload folder dir of the package m. Its files
// are exactly the ones the extraction writes (importedFiles, CA ruling 49):
// the files of elements of an imported type; a file of an unregistered kind
// is not in the source (Open answers fs.ErrNotExist) and VerifyAll does not
// look for it. The caller closes the source.
func OpenDiskPayload(dir string, m *Manifest) (*DiskPayloadSource, error) {
	files, err := importedFiles(m)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: open payload folder: %w", err)
	}
	return &DiskPayloadSource{root: root, files: files, paths: sortedFileNames(files), exec: elementExecutableLists(m)}, nil
}

// elementKey names one manifest element by type and source id.
type elementKey struct{ typ, sourceID string }

// elementExecutableLists is every manifest element's executable paths
// (ElementExecutables, sorted), an empty list for an element with none.
func elementExecutableLists(m *Manifest) map[elementKey][]string {
	out := make(map[elementKey][]string, len(m.Elements))
	for _, el := range m.Elements {
		set := ElementExecutables(el)
		list := make([]string, 0, len(set))
		for p := range set {
			list = append(list, p)
		}
		sort.Strings(list)
		out[elementKey{el.Type, el.SourceID}] = list
	}
	return out
}

// Executables is the executable paths of the manifest element of type
// elementType and source id sourceID (D3-3, D3-6): known is true with an
// empty list for an element that has none, false only when the manifest has
// no such element.
func (d *DiskPayloadSource) Executables(elementType, sourceID string) ([]string, bool) {
	list, known := d.exec[elementKey{elementType, sourceID}]
	if !known {
		return nil, false
	}
	return append([]string{}, list...), true
}

// importedType reports whether this install imports elements of type t:
// the landed agent path (CA ruling 4) or a registered kind (DLJ-6).
func importedType(t string) bool {
	if t == ElementTypeAgent {
		return true
	}
	_, ok := KindOf(t)
	return ok
}

// importedFiles is the manifest's files listed by an element of an imported
// type, from the same path-to-element map the extraction uses (fileOwners):
// what the upload writes (DLJ-6) and the apply re-hashes (DLJ-18).
func importedFiles(m *Manifest) (map[string]FileInfo, error) {
	owners, err := fileOwners(m)
	if err != nil {
		return nil, err
	}
	files := make(map[string]FileInfo, len(owners))
	for name, typ := range owners {
		fi, listed := m.Files[name]
		if listed && importedType(typ) {
			files[name] = fi
		}
	}
	return files, nil
}

// Close releases the folder handle.
func (d *DiskPayloadSource) Close() error { return d.root.Close() }

// Paths lists the manifest's files in sorted order.
func (d *DiskPayloadSource) Paths() []string { return append([]string(nil), d.paths...) }

// EntryTime is the time the archive entry of path carried, kept on the
// staged file by the upload; false when the entry had none that can be right.
func (d *DiskPayloadSource) EntryTime(path string) (time.Time, bool) {
	if _, ok := d.files[path]; !ok {
		return time.Time{}, false
	}
	st, err := d.root.Lstat(filepath.FromSlash(path))
	if err != nil || !st.Mode().IsRegular() {
		return time.Time{}, false // Open reports a staged file that is gone or changed
	}
	t := st.ModTime()
	return t, entryTimePossible(t, time.Now())
}

// Size is the listed size of path.
func (d *DiskPayloadSource) Size(path string) (int64, bool) {
	fi, ok := d.files[path]
	return fi.Size, ok
}

// IntegrityErr is the first integrity error any reader of this source met,
// or nil (Request R3).
func (d *DiskPayloadSource) IntegrityErr() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.firstErr
}

func (d *DiskPayloadSource) record(err error) error {
	d.mu.Lock()
	if d.firstErr == nil {
		d.firstErr = err
	}
	d.mu.Unlock()
	return err
}

// changed is the payload_changed error for path, recorded as the source's
// integrity error; cause (may be nil) is kept for errors.Is.
func (d *DiskPayloadSource) changed(path string, cause error) error {
	pe := newErr(CodePayloadChanged, "file", path)
	if cause == nil {
		return d.record(pe)
	}
	return d.record(fmt.Errorf("%w: %w", pe, cause))
}

// Open opens a listed file for a checked read. An unlisted name is
// fs.ErrNotExist; a listed file that is gone or not a regular file is
// payload_changed.
func (d *DiskPayloadSource) Open(path string) (io.ReadCloser, error) {
	want, ok := d.files[path]
	if !ok {
		return nil, fmt.Errorf("omnpkg: %s is not in the payload: %w", path, fs.ErrNotExist)
	}
	name := filepath.FromSlash(path)
	st, err := d.root.Lstat(name)
	if err != nil {
		return nil, d.changed(path, err)
	}
	if !st.Mode().IsRegular() {
		return nil, d.changed(path, nil)
	}
	f, err := d.root.Open(name)
	if err != nil {
		return nil, d.changed(path, err)
	}
	return &checkedReader{src: d, f: f, path: path, want: want, h: sha256.New()}, nil
}

// VerifyAll re-hashes every listed file (DLJ-18 (1)) and returns the first
// failure. It stops at a cancelled ctx with ctx.Err().
func (d *DiskPayloadSource) VerifyAll(ctx context.Context) error {
	for _, p := range d.paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		r, err := d.Open(p)
		if err != nil {
			return err
		}
		_, err = io.Copy(io.Discard, r)
		if cerr := r.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// checkedReader hashes what it yields and checks size and hash at the end.
type checkedReader struct {
	src  *DiskPayloadSource
	f    *os.File
	path string
	want FileInfo
	h    hash.Hash
	n    int64
	done bool
	err  error // the end-of-file verdict, once done
}

func (r *checkedReader) Read(p []byte) (int, error) {
	if r.done {
		if r.err != nil {
			return 0, r.err
		}
		return 0, io.EOF
	}
	n, err := r.f.Read(p)
	_, _ = r.h.Write(p[:n]) // a hash never fails
	r.n += int64(n)
	if r.n > r.want.Size {
		r.finish(nil)
		return n, r.err
	}
	if errors.Is(err, io.EOF) {
		r.finish(nil)
		if r.err != nil {
			return n, r.err
		}
		return n, io.EOF
	}
	if err != nil {
		r.finish(err)
		return n, r.err
	}
	return n, nil
}

// finish sets the verdict once: a read error or a size or hash difference
// is payload_changed.
func (r *checkedReader) finish(readErr error) {
	r.done = true
	switch {
	case readErr != nil:
		r.err = r.src.changed(r.path, readErr)
	case r.n != r.want.Size || hex.EncodeToString(r.h.Sum(nil)) != r.want.SHA256:
		r.err = r.src.changed(r.path, nil)
	}
}

// Close drains and checks an unfinished read (DLJ-18 (3)), then closes the
// file; it returns the integrity verdict or the close error.
func (r *checkedReader) Close() error {
	if !r.done {
		buf := make([]byte, 32<<10)
		for !r.done {
			if _, err := r.Read(buf); err != nil {
				break
			}
		}
	}
	cerr := r.f.Close()
	if r.err != nil {
		return r.err
	}
	if cerr != nil {
		return fmt.Errorf("omnpkg: close payload file %s: %w", r.path, cerr)
	}
	return nil
}

var _ PayloadSource = (*DiskPayloadSource)(nil)
