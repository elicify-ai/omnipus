//go:build goolm && stdjson

package config_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
	"github.com/stretchr/testify/require"
)

// Shared kit of test 74 (TestConfigWrite_CommitPoint, the pkg/config rows).
// Nothing here is an oracle: every expected value of the rows comes from the
// spec text named in the row.
//
// What the kit observes, never a return flag alone:
//   - every WriteFileAtomic call, through fileutil.SetWriteFaultForTest (the
//     seam the spec names for faults before the rename): the path and the
//     bytes, in call order;
//   - the Error lines the production logger writes, through its file sink;
//   - a stack barrier for the rows that need two writers at once: the second
//     writer is seen blocked on a lock while the first one is parked inside
//     its write, so the overlap is forced and is not timing luck. Its
//     instrument row shows that it does not see a waiter when there is none.

// cpWait bounds every wait of these rows. It is a safety net: the handshakes
// below, not this deadline, force the overlap.
const cpWait = 10 * time.Second

// cpSeed is the stored document of the rows: a version and one ordinary
// setting that no conversion or heal touches.
const cpSeed = `{"version":1,"tools":{"web":{"duckduckgo":{"max_results":5}}}}`

var cpMaxResultsKeys = []string{"tools", "web", "duckduckgo", "max_results"}

// cpSetMaxResults is a change callback that stores n as the setting.
func cpSetMaxResults(n float64) func(map[string]any) error {
	return func(m map[string]any) error {
		upgradefix.Set(m, n, cpMaxResultsKeys...)
		return nil
	}
}

// cpMaxResults reads the setting from stored bytes.
func cpMaxResults(t *testing.T, raw []byte) any {
	t.Helper()
	return upgradefix.Path(upgradefix.ParseObject(t, "stored config.json", raw), cpMaxResultsKeys...)
}

func cpRead(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return raw
}

// cpTemps lists the atomic-write temp files in a folder.
func cpTemps(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			out = append(out, e.Name())
		}
	}
	return out
}

func cpSame(a, b string) bool { return filepath.Clean(a) == filepath.Clean(b) }

// ---------------------------------------------------------------------------
// The write seam.

type cpWrite struct {
	Path string
	Data []byte
}

// cpWrites records every WriteFileAtomic call and may fail some of them.
type cpWrites struct {
	mu    sync.Mutex
	calls []cpWrite
	fail  func(path string, data []byte) error
}

// cpWatchWrites installs the write seam for the test. fail may be nil; it is
// asked about every write (the path as the writer gave it) and its error fails
// that write before any temp file exists.
func cpWatchWrites(t *testing.T, fail func(path string, data []byte) error) *cpWrites {
	t.Helper()
	w := &cpWrites{fail: fail}
	restore := fileutil.SetWriteFaultForTest(func(path string, data []byte) error {
		w.mu.Lock()
		w.calls = append(w.calls, cpWrite{Path: filepath.Clean(path), Data: append([]byte(nil), data...)})
		f := w.fail
		w.mu.Unlock()
		if f != nil {
			return f(path, data)
		}
		return nil
	})
	t.Cleanup(restore)
	return w
}

// SetFail replaces the failure rule (nil lets every write through).
func (w *cpWrites) SetFail(fail func(path string, data []byte) error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fail = fail
}

// Of returns the writes of one path, in call order.
func (w *cpWrites) Of(path string) []cpWrite {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []cpWrite
	for _, c := range w.calls {
		if cpSame(c.Path, path) {
			out = append(out, c)
		}
	}
	return out
}

// cpAfterRename installs the after-the-rename seam for the test.
func cpAfterRename(t *testing.T, f func(path string) error) {
	t.Helper()
	t.Cleanup(fileutil.SetAfterRenameFaultForTest(f))
}

// cpUnlockFault installs the lock-release seam for the test.
func cpUnlockFault(t *testing.T, f func(lockPath string) error) {
	t.Helper()
	t.Cleanup(fileutil.SetUnlockFaultForTest(f))
}

// ---------------------------------------------------------------------------
// The log.

// cpLog sends the production logger's lines to a file for the test and
// returns the file's path.
func cpLog(t *testing.T) string {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "cp.log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)
	return logPath
}

// cpErrors returns the Error lines whose message and fields hold every word.
func cpErrors(t *testing.T, logPath string, words ...string) []upgradefix.LogLine {
	t.Helper()
	return upgradefix.LinesMentioning(upgradefix.ReadLogFile(t, logPath), "error", words...)
}

// ---------------------------------------------------------------------------
// A settled document.

// cpSettled writes seed as config.json of a fresh data folder and runs the
// real writer over it until a pass writes nothing: the stored bytes the rows
// start from are then a fixed point of the conversion and the heal, so a later
// "nothing changed" is the writer's own answer and not a leftover repair. It
// fails loudly when the document does not settle in three passes.
func cpSettled(t *testing.T, seed string) (path string, stored []byte) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(config.EnvHome, dir)
	path = filepath.Join(dir, "config.json")
	require.NoError(t, os.WriteFile(path, []byte(seed), 0o600))
	for pass := 1; pass <= 3; pass++ {
		watch := cpWatchWritesByHand()
		_, err := config.UpdateConfigFile(path, nil)
		watch.restore()
		require.NoError(t, err, "settling pass %d", pass)
		if len(watch.Of(path)) == 0 {
			return path, cpRead(t, path)
		}
	}
	t.Fatalf("the seed %s does not settle: three passes of the real writer over an unchanged document each wrote config.json again", seed)
	return "", nil
}

// cpWatcher is a write recorder that its caller restores by hand.
type cpWatcher struct {
	*cpWrites
	restore func()
}

// cpWatchWritesByHand is cpWatchWrites without the test cleanup: the caller
// calls restore() itself. It lets every write through.
func cpWatchWritesByHand() *cpWatcher {
	w := &cpWrites{}
	restore := fileutil.SetWriteFaultForTest(func(path string, data []byte) error {
		w.mu.Lock()
		w.calls = append(w.calls, cpWrite{Path: filepath.Clean(path), Data: append([]byte(nil), data...)})
		w.mu.Unlock()
		return nil
	})
	return &cpWatcher{cpWrites: w, restore: restore}
}

// ---------------------------------------------------------------------------
// Two writers at once.

// cpRun runs one function in its own goroutine; a panic becomes its error.
// The fields are valid after done is closed.
type cpRun struct {
	done    chan struct{}
	err     error
	write   config.ConfigWrite
	created bool
}

func cpGo(fn func(r *cpRun)) *cpRun {
	r := &cpRun{done: make(chan struct{})}
	go func() {
		defer close(r.done)
		defer func() {
			if p := recover(); p != nil {
				r.err = fmt.Errorf("panic: %v", p)
			}
		}()
		fn(r)
	}()
	return r
}

func (r *cpRun) finished() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

// wait fails the test, with a goroutine dump, when the run does not finish.
func (r *cpRun) wait(t *testing.T, what string) {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(cpWait):
		t.Fatalf("%s did not finish within %v after the parked write was released.\n%s", what, cpWait, cpDump())
	}
}

// cpParker parks the first write of one path inside the writer's lock and
// records every write of it.
type cpParker struct {
	path    string
	parked  chan struct{} // closed when the first write of path reaches the seam
	release chan struct{} // closed to let the parked write go on
	once    sync.Once
	relOnce sync.Once
	mu      sync.Mutex
	writes  [][]byte
	runs    []*cpRun
}

// cpParkFirstWrite installs the seam. The cleanup releases the parked write
// first and waits (bounded) for every tracked goroutine, so a failed row never
// leaves a writer parked inside a lock after the test's folder is gone.
func cpParkFirstWrite(t *testing.T, path string) *cpParker {
	t.Helper()
	pk := &cpParker{path: filepath.Clean(path), parked: make(chan struct{}), release: make(chan struct{})}
	restore := fileutil.SetWriteFaultForTest(func(p string, data []byte) error {
		if !cpSame(p, pk.path) {
			return nil
		}
		pk.mu.Lock()
		pk.writes = append(pk.writes, append([]byte(nil), data...))
		pk.mu.Unlock()
		pk.once.Do(func() {
			close(pk.parked)
			<-pk.release
		})
		return nil
	})
	t.Cleanup(func() {
		pk.Release()
		deadline := time.After(cpWait)
		for _, r := range pk.runs {
			select {
			case <-r.done:
			case <-deadline:
				t.Errorf("cleanup: a tracked writer is still running after %v", cpWait)
			}
		}
		restore()
	})
	return pk
}

func (pk *cpParker) track(r *cpRun) *cpRun {
	pk.runs = append(pk.runs, r)
	return r
}

// Release lets the parked write go on (idempotent).
func (pk *cpParker) Release() { pk.relOnce.Do(func() { close(pk.release) }) }

// Writes returns a copy of the bytes of every write of the path so far.
func (pk *cpParker) Writes() [][]byte {
	pk.mu.Lock()
	defer pk.mu.Unlock()
	return append([][]byte(nil), pk.writes...)
}

// cpWaitParked blocks until the first write is parked, or fails loudly when the
// writer returned without reaching the write.
func cpWaitParked(t *testing.T, pk *cpParker, writer *cpRun, what string) {
	t.Helper()
	select {
	case <-pk.parked:
	case <-writer.done:
		t.Fatalf("%s returned (error: %v) without reaching its write of %s; the row cannot park it.", what, writer.err, pk.path)
	case <-time.After(cpWait):
		t.Fatalf("%s never reached its write of %s within %v.\n%s", what, pk.path, cpWait, cpDump())
	}
}

func cpGoroutines() []string {
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	for n == len(buf) {
		buf = make([]byte, 2*len(buf))
		n = runtime.Stack(buf, true)
	}
	return strings.Split(string(buf[:n]), "\n\n")
}

func cpDump() string { return "goroutine dump:\n" + strings.Join(cpGoroutines(), "\n\n") }

// cpLockWait reports whether a goroutine's header names a lock wait: a mutex
// (the state sync.Mutex.Lock on this Go, sync.Mutex or semacquire on older
// ones) or a blocking flock(2) call. A goroutine parked on a channel (the
// state chan receive) is never a waiter: that is how the parked holder shows.
func cpLockWait(g string) bool {
	header := g
	if i := strings.IndexByte(g, '\n'); i >= 0 {
		header = g[:i]
	}
	if strings.Contains(header, "[semacquire") || strings.Contains(header, "[sync.Mutex") ||
		strings.Contains(header, "[sync.RWMutex") {
		return true
	}
	if strings.Contains(header, "[syscall") {
		return strings.Contains(g, "unix.Flock(") || strings.Contains(g, "unix.flock(") ||
			strings.Contains(g, "fileutil.flockExclusive(")
	}
	return false
}

// cpLockWaiters counts the goroutines waiting on a lock whose stack holds every
// one of frames.
func cpLockWaiters(frames ...string) int {
	count := 0
	for _, g := range cpGoroutines() {
		if !cpLockWait(g) {
			continue
		}
		all := true
		for _, f := range frames {
			if !strings.Contains(g, f) {
				all = false
				break
			}
		}
		if all {
			count++
		}
	}
	return count
}

// cpWaitLockWaiter blocks until a goroutine whose stack holds every one of
// frames waits on a lock, or fails loudly. A second writer that finishes while
// the first one is parked is a finding, and the message says so.
func cpWaitLockWaiter(t *testing.T, what string, answered *cpRun, frames ...string) {
	t.Helper()
	deadline := time.Now().Add(cpWait)
	for time.Now().Before(deadline) {
		if answered != nil && answered.finished() {
			t.Fatalf("%s finished while the first writer was still parked inside the file's writer lock (error: %v).\n%s",
				what, answered.err, cpDump())
		}
		if cpLockWaiters(frames...) >= 1 {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("%s never reached a lock wait (frames %q); the overlap is not forced.\n%s", what, frames, cpDump())
}

// cpDecode decodes stored bytes as a generic document.
func cpDecode(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc), "stored bytes: %s", raw)
	return doc
}
