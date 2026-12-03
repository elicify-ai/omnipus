package omnpkg

// capture.go — immutable captures of the files a kind exports (epic #1094
// landing 1, base S6 and BASE-07; spec-large-files-jobs.md DLJ-3, LJ-22,
// LJ2-04). A kind's Collect turns every file it exports into a BundleFile
// through these functions, so the writer never reads live state.
//
// Memory rule: a capture of at most CaptureMemoryFileMax bytes stays in
// memory only while the run's in-memory captures total at most
// CaptureMemoryBudget; every other capture is written once into the run's
// private store and Open reads that file (no second copy).
//
// Until BE1's follow-up adds RunContext.Private (base I23), the export or
// review loop binds a run's store with BindRunPrivate; captureRunOf is the
// one place that changes when the field lands.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"strconv"
	"sync"
)

// codeExportWriteFailed is the 500 refusal of contract amendment A3
// (spec-large-files-jobs.md). It becomes BE1's exported constant once the
// contract commit has it.
const codeExportWriteFailed = "export_write_failed"

// privateStore is the method set of base S4's PrivateStore. It is replaced by
// that type once host.go has it (BE1 follow-up).
type privateStore interface {
	Create(name string) (io.WriteCloser, error)
	Open(name string) (io.ReadCloser, error)
	Remove(name string) error
	List(prefix string) ([]string, error)
}

// runCaptures maps a run (*RunContext) to its *captureRun.
var runCaptures sync.Map

// BindRunPrivate binds the private store of the run rc, with a fresh memory
// budget, and returns the function that unbinds it. The export and review
// loops call it when the run starts and unbind when the request ends.
// Temporary: replaced by RunContext.Private (base I23).
func BindRunPrivate(rc *RunContext, store privateStore) (unbind func()) {
	c := newCaptureRun(store)
	runCaptures.Store(rc, c)
	return func() { runCaptures.CompareAndDelete(rc, c) }
}

// captureRunOf returns the capture state of h's run.
func captureRunOf(h Host) (*captureRun, error) {
	if rc := h.Run(); rc != nil {
		if v, ok := runCaptures.Load(rc); ok {
			if c, ok := v.(*captureRun); ok {
				return c, nil
			}
		}
	}
	return nil, fmt.Errorf("%w: omnpkg: the run has no private store", newErr(codeExportWriteFailed))
}

// storeErr marks a private store failure: export_write_failed, with the
// store's own error kept for errors.Is.
func storeErr(err error) error {
	return fmt.Errorf("%w: %w", newErr(codeExportWriteFailed), err)
}

// CaptureFile copies the source file srcPath once into an immutable capture
// and returns it as the bundle file pkgPath with mode (0644, or 0755 for an
// executable file). The copy follows ReadStable's rules; a refusal is
// agent_file_unreadable naming pkgPath, and the per-file cap is the cap of
// pkgPath's kind (EntryCapFor). Kinds with their own code use
// CaptureFileOpts.
func CaptureFile(h Host, pkgPath, srcPath string, mode int64) (BundleFile, error) {
	return CaptureFileOpts(h, pkgPath, srcPath, mode, StableReadOptions{})
}

// CaptureFileOpts is CaptureFile with the kind's own refusal code and
// details (base S6: "fail with the kind's own unreadable code naming the
// file"). An empty o.File names pkgPath; a zero o.MaxBytes is the cap of
// pkgPath's kind.
func CaptureFileOpts(h Host, pkgPath, srcPath string, mode int64, o StableReadOptions) (BundleFile, error) {
	c, err := captureRunOf(h)
	if err != nil {
		return BundleFile{}, err
	}
	o = captureOpts(o, pkgPath)
	return c.capture(pkgPath, mode, func(consume func(io.Reader) error) error {
		present, err := ReadStable(srcPath, o, consume)
		if err != nil {
			return err
		}
		if !present {
			return stableRefusal(o, CheckUnreadable)
		}
		return nil
	})
}

// CaptureFileIn captures rel inside root (an agent home, a memory room, the
// skills folder) as the bundle file pkgPath with mode, through ReadStableIn:
// no link at any component is followed and the leaf is opened without
// blocking (base S6 "Rooted capture"; B3, B5 and B6 call it). Refusals are
// agent_file_unreadable naming pkgPath; kinds with their own code use
// CaptureFileInOpts.
func CaptureFileIn(h Host, root *os.Root, rel, pkgPath string, mode int64) (BundleFile, error) {
	return CaptureFileInOpts(h, root, rel, pkgPath, mode, StableReadOptions{})
}

// CaptureFileInOpts is CaptureFileIn with the kind's own refusal code and
// details. An empty o.File names pkgPath; a zero o.MaxBytes is the cap of
// pkgPath's kind.
func CaptureFileInOpts(h Host, root *os.Root, rel, pkgPath string, mode int64, o StableReadOptions) (BundleFile, error) {
	c, err := captureRunOf(h)
	if err != nil {
		return BundleFile{}, err
	}
	o = captureOpts(o, pkgPath)
	return c.capture(pkgPath, mode, func(consume func(io.Reader) error) error {
		present, err := ReadStableIn(root, rel, o, consume)
		if err != nil {
			return err
		}
		if !present {
			return stableRefusal(o, CheckUnreadable)
		}
		return nil
	})
}

// captureOpts fills the defaults of o for the capture of pkgPath: the file
// named is pkgPath and the cap is the cap of the kind of pkgPath.
func captureOpts(o StableReadOptions, pkgPath string) StableReadOptions {
	if o.File == "" {
		o.File = pkgPath
	}
	if o.MaxBytes == 0 {
		o.MaxBytes = EntryCapFor(pkgPath).MaxBytes
	}
	return o
}

// CaptureBytes captures bytes the kind built (records, cleaned JSON) as the
// bundle file pkgPath with mode. data is copied; the caller may reuse it.
func CaptureBytes(h Host, pkgPath string, data []byte, mode int64) (BundleFile, error) {
	c, err := captureRunOf(h)
	if err != nil {
		return BundleFile{}, err
	}
	return c.capture(pkgPath, mode, func(consume func(io.Reader) error) error {
		return consume(bytes.NewReader(data))
	})
}

// captureRun is one run's capture state: its private store and the bytes its
// in-memory captures hold.
type captureRun struct {
	store privateStore
	mu    sync.Mutex
	used  int64
	seq   int64
}

func newCaptureRun(s privateStore) *captureRun { return &captureRun{store: s} }

func (c *captureRun) memUsed() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.used
}

// reserve takes n bytes of the memory budget, or reports false.
func (c *captureRun) reserve(n int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.used+n > CaptureMemoryBudget {
		return false
	}
	c.used += n
	return true
}

func (c *captureRun) release(n int64) {
	c.mu.Lock()
	c.used -= n
	c.mu.Unlock()
}

// nextName is a fresh private name of this run (one safe segment).
func (c *captureRun) nextName() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	return "capture-" + strconv.FormatInt(c.seq, 10)
}

// heldCapture is the content of one capture: in memory, or a private file.
type heldCapture struct {
	inMem bool
	mem   []byte
	name  string
	size  int64
	sha   string
}

// drop gives back what h holds: its budget, or its private file.
func (h *heldCapture) drop(c *captureRun) error {
	if h.inMem {
		c.release(int64(len(h.mem)))
		return nil
	}
	if err := c.store.Remove(h.name); err != nil {
		return storeErr(err)
	}
	return nil
}

// capture checks mode and pkgPath, then lets fill feed the content. fill may
// call consume more than once (ReadStable's re-read); only the last copy is
// kept and the earlier ones are dropped. A failed capture keeps nothing.
func (c *captureRun) capture(pkgPath string, mode int64, fill func(consume func(io.Reader) error) error) (BundleFile, error) {
	if mode != 0o644 && mode != 0o755 {
		return BundleFile{}, fmt.Errorf("omnpkg: capture %s: mode %o is not 0644 or 0755", pkgPath, mode)
	}
	if ok, reason := safePackagePath(pkgPath); !ok {
		return BundleFile{}, unsafePath(pkgPath, reason)
	}
	var cur *heldCapture
	drop := func() error {
		if cur == nil {
			return nil
		}
		err := cur.drop(c)
		cur = nil
		return err
	}
	err := fill(func(r io.Reader) error {
		if err := drop(); err != nil {
			return err
		}
		held, err := c.take(r)
		if err != nil {
			return err
		}
		cur = held
		return nil
	})
	if err == nil && cur == nil {
		err = fmt.Errorf("omnpkg: capture %s: no content was read", pkgPath)
	}
	if err != nil {
		if derr := drop(); derr != nil {
			err = errors.Join(err, derr)
		}
		return BundleFile{}, err
	}
	return BundleFile{Path: pkgPath, Mode: mode, Size: cur.size, SHA256: cur.sha, Open: c.opener(cur)}, nil
}

// opener returns the BundleFile.Open of a held capture.
func (c *captureRun) opener(h *heldCapture) func() (io.ReadCloser, error) {
	if h.inMem {
		mem := h.mem
		return func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(mem)), nil }
	}
	store, name := c.store, h.name
	return func() (io.ReadCloser, error) {
		rc, err := store.Open(name)
		if err != nil {
			return nil, storeErr(err)
		}
		return rc, nil
	}
}

// take reads r to its end into memory (within the rule) or a private file.
// Errors of r are returned as they are (ReadStable tags its own); errors of
// the store are export_write_failed. A failed take keeps nothing.
func (c *captureRun) take(r io.Reader) (*heldCapture, error) {
	head, err := io.ReadAll(io.LimitReader(r, CaptureMemoryFileMax+1))
	if err != nil {
		return nil, err
	}
	sum := sha256.New()
	if int64(len(head)) <= CaptureMemoryFileMax && c.reserve(int64(len(head))) {
		mem := bytes.Clone(head)
		if mem == nil {
			mem = []byte{}
		}
		sum.Write(mem)
		return &heldCapture{inMem: true, mem: mem, size: int64(len(mem)), sha: hexSum(sum)}, nil
	}
	name := c.nextName()
	w, err := c.store.Create(name)
	if err != nil {
		return nil, storeErr(err)
	}
	n, copyErr := io.Copy(io.MultiWriter(storeWriter{w}, sum), io.MultiReader(bytes.NewReader(head), r))
	closeErr := w.Close()
	if copyErr == nil && closeErr != nil {
		copyErr = storeErr(closeErr)
	}
	if copyErr != nil {
		if rerr := c.store.Remove(name); rerr != nil {
			copyErr = errors.Join(copyErr, storeErr(rerr))
		}
		return nil, copyErr
	}
	return &heldCapture{name: name, size: n, sha: hexSum(sum)}, nil
}

func hexSum(h hash.Hash) string { return hex.EncodeToString(h.Sum(nil)) }

// storeWriter marks write errors of the private store.
type storeWriter struct{ w io.Writer }

func (s storeWriter) Write(p []byte) (int, error) {
	n, err := s.w.Write(p)
	if err != nil {
		return n, storeErr(err)
	}
	return n, nil
}
