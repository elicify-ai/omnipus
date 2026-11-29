package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// Shared kit of test 72 (the delayed-writer rows). Nothing here is an oracle:
// every expected value of the rows comes from the spec text named in the row.
//
// What the kit observes, never a return flag alone:
//   - every WriteFileAtomic call of one path, through fileutil.SetWriteFaultForTest
//     (the seam the spec names for parking a delayed writer): the bytes and the
//     order. The seam parks the FIRST write of the watched path inside the
//     writer's lock, which is the delayed-writer position, and lets every later
//     write through;
//   - a stack barrier: the second writer is seen blocked on a lock before the
//     first one is released, so the overlap is forced and not timing luck. The
//     barrier fails loudly with a goroutine dump when it is never reached, and
//     its instrument rows show that it sees a real lock wait and does not see a
//     wait on a channel or a goroutine that is not there.

// dwBarrierWait bounds every wait of these rows. It is a safety net: the
// handshakes below, not this deadline, force the overlap.
const dwBarrierWait = 10 * time.Second

// dwParker parks the first write of one path and records every write of it.
type dwParker struct {
	path    string
	parked  chan struct{} // closed when the first write of path reaches the seam
	release chan struct{} // closed to let the parked write go on
	once    sync.Once
	mu      sync.Mutex
	writes  [][]byte // the bytes of every write of path, in call order
	runs    []*dwRun // goroutines the cleanup waits for, after the release
}

// dwParkFirstWrite installs the write-fault seam for path. The cleanup releases
// the parked write first, waits (bounded) for every tracked goroutine and then
// restores the seam, so a failed row never leaves a writer parked inside a lock
// or running after the test's temporary folder is gone.
func dwParkFirstWrite(t *testing.T, path string) *dwParker {
	t.Helper()
	pk := &dwParker{path: filepath.Clean(path), parked: make(chan struct{}), release: make(chan struct{})}
	restore := fileutil.SetWriteFaultForTest(func(p string, data []byte) error {
		if filepath.Clean(p) != pk.path {
			return nil
		}
		pk.mu.Lock()
		pk.writes = append(pk.writes, bytes.Clone(data))
		first := len(pk.writes) == 1
		pk.mu.Unlock()
		if first {
			close(pk.parked)
			<-pk.release
		}
		return nil
	})
	t.Cleanup(func() {
		pk.Release()
		pk.mu.Lock()
		runs := append([]*dwRun(nil), pk.runs...)
		pk.mu.Unlock()
		for _, r := range runs {
			select {
			case <-r.done:
			case <-time.After(dwBarrierWait):
			}
		}
		restore()
	})
	return pk
}

// Release lets the parked write go on. It is safe to call more than once.
func (pk *dwParker) Release() { pk.once.Do(func() { close(pk.release) }) }

// Track registers a goroutine the cleanup waits for and returns it.
func (pk *dwParker) Track(r *dwRun) *dwRun {
	pk.mu.Lock()
	defer pk.mu.Unlock()
	pk.runs = append(pk.runs, r)
	return r
}

// Writes returns a copy of the bytes of every write of the path seen so far.
func (pk *dwParker) Writes() [][]byte {
	pk.mu.Lock()
	defer pk.mu.Unlock()
	return append([][]byte(nil), pk.writes...)
}

// dwRun runs one function in its own goroutine; a panic becomes its error.
type dwRun struct {
	done chan struct{}
	err  error
}

func dwGo(fn func() error) *dwRun {
	r := &dwRun{done: make(chan struct{})}
	go func() {
		defer close(r.done)
		defer func() {
			if p := recover(); p != nil {
				r.err = fmt.Errorf("panic: %v", p)
			}
		}()
		r.err = fn()
	}()
	return r
}

func (r *dwRun) finished() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

// wait fails the test, with a goroutine dump, when the run does not finish.
func (r *dwRun) wait(t *testing.T, what string) {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(dwBarrierWait):
		t.Fatalf("%s did not finish within %v after the parked write was released.\n%s", what, dwBarrierWait, dwDump())
	}
}

// dwPatch is a PATCH (or any request) running in its own goroutine.
type dwPatch struct {
	run *dwRun
	rec *httptest.ResponseRecorder
}

// dwStartPatch starts PATCH /api/v1/security/permissions through the real route
// table, the bearer and a re-auth token minted here on the test goroutine (the
// token step of patchPermissions uses require, which must not run elsewhere).
func dwStartPatch(t *testing.T, api *restAPI, routes routeTable, body string) *dwPatch {
	t.Helper()
	r := httptest.NewRequest(http.MethodPatch, "/api/v1/security/permissions", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	token, err := api.reauthStoreOrInit().mint(envTokenName)
	require.NoError(t, err, "minting the re-auth consent token must not fail")
	r.Header.Set(reAuthHeader, token)
	r.Header.Set("Authorization", "Bearer "+permissionsTestBearer)
	p := &dwPatch{rec: httptest.NewRecorder()}
	p.run = dwGo(func() error { routes.ServeHTTP(p.rec, r); return nil })
	return p
}

// outcome describes how a finished request ended. Call it only after the run
// finished (the recorder is not safe to read while the handler runs).
func (p *dwPatch) outcome() string {
	return fmt.Sprintf("HTTP %d %s", p.rec.Code, strings.TrimSpace(p.rec.Body.String()))
}

// dwGoroutines returns the stack text of every goroutine, one entry each.
func dwGoroutines() []string {
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	for n == len(buf) { // truncated: grow and dump again
		buf = make([]byte, 2*len(buf))
		n = runtime.Stack(buf, true)
	}
	return strings.Split(string(buf[:n]), "\n\n")
}

func dwDump() string { return "goroutine dump:\n" + strings.Join(dwGoroutines(), "\n\n") }

// dwLockWait reports whether a goroutine's header names a lock wait: a mutex
// ("[sync.Mutex.Lock]" on this Go, "[sync.Mutex]" or "[semacquire]" on older
// ones) or a blocking flock(2) call ("[syscall]" with the flock wrapper on the
// stack; a goroutine that is merely inside some other system call, for example
// reading a file, is not a waiter). A goroutine parked on a channel
// ("[chan receive]") is never a waiter: that is how the parked holder shows.
func dwLockWait(g string) bool {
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

// dwLockWaiters counts the goroutines that are waiting on a lock and whose stack
// holds every one of frames.
func dwLockWaiters(frames ...string) int {
	count := 0
	for _, g := range dwGoroutines() {
		if !dwLockWait(g) {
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

// dwWaitLockWaiter blocks until some goroutine whose stack holds every one of
// frames waits on a lock, or fails loudly. answered is polled too: a second
// writer that finished while the first writer was parked is a finding, and the
// message says so (with outcome(), when given, naming how it ended: a request
// refused for a fixture reason would otherwise read as "did not wait")
// instead of waiting for the deadline.
func dwWaitLockWaiter(t *testing.T, what string, answered *dwRun, outcome func() string, frames ...string) {
	t.Helper()
	deadline := time.Now().Add(dwBarrierWait)
	for time.Now().Before(deadline) {
		if answered != nil && answered.finished() {
			how := ""
			if outcome != nil {
				how = " It ended: " + outcome() + "."
			}
			t.Fatalf("%s finished while the first writer was still parked inside the file's writer lock.%s\n%s", what, how, dwDump())
		}
		if dwLockWaiters(frames...) >= 1 {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("%s never reached a lock wait (frames %q); the overlap is not forced.\n%s", what, frames, dwDump())
}

// dwWaitWriteParked blocks until the first write of the watched path is parked,
// or fails loudly when the writer returned without reaching the write.
func dwWaitWriteParked(t *testing.T, pk *dwParker, writer *dwRun, what string) {
	t.Helper()
	select {
	case <-pk.parked:
	case <-writer.done:
		t.Fatalf("%s returned (error: %v) without reaching its write of %s; the row cannot park it.", what, writer.err, pk.path)
	case <-time.After(dwBarrierWait):
		t.Fatalf("%s never reached its write of %s within %v.\n%s", what, pk.path, dwBarrierWait, dwDump())
	}
}

// dwReadDoc reads a JSON file as a generic document.
func dwReadDoc(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return dwDecode(t, raw)
}

func dwDecode(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc), "the bytes are a JSON object: %s", raw)
	return doc
}

// dwAt walks a decoded document; ok is false when any step is missing.
func dwAt(doc map[string]any, path ...string) (value any, ok bool) {
	var cur any = doc
	for _, step := range path {
		m, isMap := cur.(map[string]any)
		if !isMap {
			return nil, false
		}
		cur, ok = m[step]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

// dwSection returns the object member name of m, creating it when absent.
func dwSection(m map[string]any, name string) map[string]any {
	if s, ok := m[name].(map[string]any); ok {
		return s
	}
	s := map[string]any{}
	m[name] = s
	return s
}

// dwFileBytes reads a file, failing the test when it cannot be read.
func dwFileBytes(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return raw
}

// dwLostLeaves lists every leaf of before (a scalar, a list or an empty object)
// that is absent from after or holds another value there, except the leaves at
// or under one of skip (dotted paths). Nothing in after is judged beyond the
// leaves of before: what a writer ADDS is not this function's business. The
// result is sorted and names each lost leaf with both values, so a failed
// assertion says which stored value went missing.
func dwLostLeaves(before, after map[string]any, skip ...string) []string {
	var lost []string
	var walk func(path []string, v any)
	walk = func(path []string, v any) {
		name := strings.Join(path, ".")
		for _, s := range skip {
			if name == s || strings.HasPrefix(name, s+".") {
				return
			}
		}
		if m, ok := v.(map[string]any); ok && len(m) > 0 {
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(append(append([]string(nil), path...), k), m[k])
			}
			return
		}
		got, ok := dwAt(after, path...)
		switch {
		case !ok:
			lost = append(lost, name+" (absent now)")
		case isEmptyObject(v):
			if _, stillObject := got.(map[string]any); !stillObject {
				lost = append(lost, name+" (no longer an object)")
			}
		case !reflect.DeepEqual(v, got):
			lost = append(lost, fmt.Sprintf("%s (was %v, now %v)", name, v, got))
		}
	}
	keys := make([]string, 0, len(before))
	for k := range before {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		walk([]string{k}, before[k])
	}
	return lost
}

func isEmptyObject(v any) bool {
	m, ok := v.(map[string]any)
	return ok && len(m) == 0
}
