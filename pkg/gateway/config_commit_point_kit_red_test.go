//go:build goolm && stdjson

package gateway

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
)

// Shared kit of test 74 (TestConfigWrite_CommitPoint, the pkg/gateway rows).
// Nothing here is an oracle: every expected value of the rows comes from the
// spec text named in the row.
//
// What the kit observes, never an answer alone:
//   - every WriteFileAtomic call of config.json and of credentials.json, through
//     the ONE write seam fileutil.SetWriteFaultForTest (the seam keeps one hook,
//     so one hook serves both files and a row never installs a second one);
//   - faults before the rename (the same seam), after the rename
//     (fileutil.SetAfterRenameFaultForTest) and at the release of config.json's
//     sidecar lock (fileutil.SetUnlockFaultForTest), each firing once;
//   - the Error lines of a request: the lines of the start's slog output and the
//     Error lines of the folder's log file (pkg/logger), read after a mark.

// cpWriteRec is one WriteFileAtomic call the seam saw.
type cpWriteRec struct {
	Path string
	Data []byte
}

// cpWriteHook is the one write hook of a row: it records every write of the
// two watched files and can fail some of them before the rename.
type cpWriteHook struct {
	configPath string
	credsPath  string

	mu           sync.Mutex
	writes       []cpWriteRec
	credWrites   int                                        // credentials.json writes seen so far
	failConfig   error                                      // fails the next config.json write once
	onConfigFail func()                                     // runs, outside mu, just before that failure is returned
	configFailed bool                                       // a config.json write was failed
	credRule     func(ordinal int, configFailed bool) error // asked about every credentials.json write
}

// cpWatch installs the hook for the test and removes it at the end.
func cpWatch(t *testing.T, configPath, credsPath string) *cpWriteHook {
	t.Helper()
	h := &cpWriteHook{configPath: filepath.Clean(configPath), credsPath: filepath.Clean(credsPath)}
	restore := fileutil.SetWriteFaultForTest(h.fault)
	t.Cleanup(restore)
	return h
}

func (h *cpWriteHook) fault(path string, data []byte) error {
	clean := filepath.Clean(path)
	switch clean {
	case h.configPath:
		h.mu.Lock()
		h.writes = append(h.writes, cpWriteRec{Path: clean, Data: bytes.Clone(data)})
		err, side := h.failConfig, h.onConfigFail
		if err != nil {
			h.failConfig, h.onConfigFail = nil, nil
			h.configFailed = true
		}
		h.mu.Unlock()
		if err != nil {
			if side != nil {
				side()
			}
			return err
		}
	case h.credsPath:
		h.mu.Lock()
		h.writes = append(h.writes, cpWriteRec{Path: clean, Data: bytes.Clone(data)})
		h.credWrites++
		n, failed, rule := h.credWrites, h.configFailed, h.credRule
		h.mu.Unlock()
		if rule != nil {
			return rule(n, failed)
		}
	}
	return nil
}

// FailNextConfigWrite makes the next config.json write fail before the rename,
// once. side, when given, runs first (a write another request makes meanwhile).
func (h *cpWriteHook) FailNextConfigWrite(err error, side func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.failConfig, h.onConfigFail, h.configFailed = err, side, false
}

// failed reports whether the config.json write that FailNextConfigWrite armed was
// failed, so a row can tell that its fault fired.
func (h *cpWriteHook) failed() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.configFailed
}

// FailCredentialWrites sets the rule that is asked about every credentials.json
// write: its ordinal counted from now (1 for the next write) and whether a
// config.json write was failed since FailNextConfigWrite. nil clears it.
func (h *cpWriteHook) FailCredentialWrites(rule func(ordinal int, configFailed bool) error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.credWrites = 0
	h.credRule = rule
}

// cpMark is a position in the recorded writes.
type cpMark int

func (h *cpWriteHook) mark() cpMark {
	h.mu.Lock()
	defer h.mu.Unlock()
	return cpMark(len(h.writes))
}

// since returns the writes recorded after m: config.json's and credentials.json's.
func (h *cpWriteHook) since(m cpMark) (config, creds []cpWriteRec) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, w := range h.writes[m:] {
		if w.Path == h.configPath {
			config = append(config, w)
		} else {
			creds = append(creds, w)
		}
	}
	return config, creds
}

// cpFailAfterRename makes the first write of path fail after the rename replaced
// it (once), with err; the writer wraps it so that it is an after-commit error.
// The flag it returns says whether the fault fired.
func cpFailAfterRename(t *testing.T, path string, err error) *atomic.Bool {
	t.Helper()
	fired := &atomic.Bool{}
	restore := fileutil.SetAfterRenameFaultForTest(func(p string) error {
		if filepath.Clean(p) != filepath.Clean(path) || !fired.CompareAndSwap(false, true) {
			return nil
		}
		return err
	})
	t.Cleanup(restore)
	return fired
}

// cpFailUnlock makes the first release of path's sidecar lock fail (once), with
// err. The flag it returns says whether the fault fired. A row that drives a
// request through a handler uses failUnlock, which also waits for the write.
func cpFailUnlock(t *testing.T, path string, err error) *atomic.Bool {
	t.Helper()
	lock := filepath.Clean(fileutil.SidecarLockPath(path))
	fired := &atomic.Bool{}
	restore := fileutil.SetUnlockFaultForTest(func(lockPath string) error {
		if filepath.Clean(lockPath) != lock || !fired.CompareAndSwap(false, true) {
			return nil
		}
		return err
	})
	t.Cleanup(restore)
	return fired
}

// cpCountUnlocks counts the releases of path's sidecar lock and fails none, so that
// a row can show that its request really took the writer lock of config.json and
// did not answer before it.
func cpCountUnlocks(t *testing.T, path string) *atomic.Int32 {
	t.Helper()
	lock := filepath.Clean(fileutil.SidecarLockPath(path))
	var n atomic.Int32
	t.Cleanup(fileutil.SetUnlockFaultForTest(func(lockPath string) error {
		if filepath.Clean(lockPath) == lock {
			n.Add(1)
		}
		return nil
	}))
	return &n
}

// failUnlock makes the first release of config.json's sidecar lock that follows
// the write of the next request fail, once, with err. A release follows the write
// when a config.json rename has happened since this call, or a credentials.json
// write has (a secret-only change renames nothing). A release before that, for a
// read of the handler for example, passes: the fault must hit the release the spec
// names (line 439, the lock-release error after the rename or after the step) and
// not whatever lock cycle comes first. The flag it returns says whether it fired.
func (f *cpFix) failUnlock(t *testing.T, err error) *atomic.Bool {
	t.Helper()
	lock := filepath.Clean(fileutil.SidecarLockPath(f.cfgPath))
	cfgPath := filepath.Clean(f.cfgPath)
	var renamed atomic.Bool
	t.Cleanup(fileutil.SetAfterRenameFaultForTest(func(p string) error {
		if filepath.Clean(p) == cfgPath {
			renamed.Store(true)
		}
		return nil
	}))
	armed := f.hook.mark()
	fired := &atomic.Bool{}
	t.Cleanup(fileutil.SetUnlockFaultForTest(func(lockPath string) error {
		if filepath.Clean(lockPath) != lock {
			return nil
		}
		if _, creds := f.hook.since(armed); !renamed.Load() && len(creds) == 0 {
			return nil
		}
		if !fired.CompareAndSwap(false, true) {
			return nil
		}
		return err
	}))
	return fired
}

// The injected failures. Each has text no production message contains, so an Error
// line that carries it was written because of that fault and for no other reason.
var (
	errCPBeforeRename = errors.New("cp injected failure before the rename")
	errCPAfterRename  = errors.New("cp injected failure after the rename")
	errCPUnlock       = errors.New("cp injected failure at the lock release")
	errCPRestore      = errors.New("cp injected failure of the credential restore")
	errCPCredential   = errors.New("cp injected failure of a credential write")
)

// ---------------------------------------------------------------------------
// The fixture: one settled start with the REST handlers, the system tools and
// the watching hook.

// cpFix is one settled start of a current-shape folder.
type cpFix struct {
	*dwsFixture
	home  string
	store *credentials.Store // the start's own store; the REST handlers use it too
	hook  *cpWriteHook
}

// cpStart starts a settled folder (dwxStart) whose config.json the edit changed,
// hands the REST handlers the start's credential store and installs the hook.
func cpStart(t *testing.T, edit func(doc map[string]any)) *cpFix {
	t.Helper()
	fx := dwxStart(t, edit)
	store := fx.st.rc.credStore
	require.NotNil(t, store, "fixture: the start opened its credential store")
	fx.st.api.credStore = store
	return &cpFix{
		dwsFixture: fx,
		home:       fx.st.rc.homePath,
		store:      store,
		hook:       cpWatch(t, fx.cfgPath, store.Path()),
	}
}

// cpLogMark is a position in a start's log output: the number of lines the
// folder's log file held, and the number of bytes the start's slog buffer held
// (a byte count, so that a buffer ending in a line break and one that does not
// are marked alike).
type cpLogMark struct{ file, slog int }

func (f *cpFix) markLogs(t *testing.T) cpLogMark {
	t.Helper()
	return cpLogMark{
		file: len(upgradefix.ReadLogFile(t, uwLogFile(f.home))),
		slog: len(f.st.logs.String()),
	}
}

// errorLines returns the Error lines written after m, lower-cased: the Error
// lines of the folder's log file and the level=ERROR lines of the start's slog.
func (f *cpFix) errorLines(t *testing.T, m cpLogMark) []string {
	t.Helper()
	var out []string
	if lines := upgradefix.ReadLogFile(t, uwLogFile(f.home)); len(lines) > m.file {
		for _, line := range lines[m.file:] {
			if line.Level == "error" {
				out = append(out, strings.ToLower(line.Text()))
			}
		}
	}
	if all := f.st.logs.String(); len(all) > m.slog {
		for _, line := range strings.Split(all[m.slog:], "\n") {
			if strings.Contains(line, "level=ERROR") {
				out = append(out, strings.ToLower(line))
			}
		}
	}
	return out
}

// stored returns the bytes of config.json.
func (f *cpFix) stored(t *testing.T) []byte { return dwFileBytes(t, f.cfgPath) }

// cpAbsent is what readCreds reports for a credential name that holds nothing.
const cpAbsent = "<absent>"

// readCreds reads credential values from the start's store, name by name. A name
// that holds nothing reads as cpAbsent, so that a row which expects a value
// another request stored can name the spec line when the value is gone; any other
// store failure stops the row. Store.Get decrypts credentials.json on every call,
// so a read-back sees what is on disk.
func (f *cpFix) readCreds(t *testing.T, names ...string) map[string]string {
	t.Helper()
	out := make(map[string]string, len(names))
	for _, name := range names {
		value, err := f.store.Get(name)
		var missing *credentials.NotFoundError
		switch {
		case err == nil:
			out[name] = value
		case errors.As(err, &missing):
			out[name] = cpAbsent
		default:
			require.NoError(t, err, "read-back: credential %s", name)
		}
	}
	return out
}

// cpLinesWith returns the lines (already lower case) that hold the text of cause.
func cpLinesWith(lines []string, cause error) []string {
	return cpLinesContaining(lines, cause.Error())
}

// cpLinesContaining returns the lines (already lower case) that hold text, which
// is compared lower-cased.
func cpLinesContaining(lines []string, text string) []string {
	want := strings.ToLower(text)
	var out []string
	for _, line := range lines {
		if strings.Contains(line, want) {
			out = append(out, line)
		}
	}
	return out
}

// cpRequireErrorLine asserts that an Error line carries the text of cause. The
// spec says the writer logs such an error at Error (line 439); the injected text
// names the fault, whatever words the log message around it uses.
func cpRequireErrorLine(t *testing.T, lines []string, cause error, why string) {
	t.Helper()
	assert.NotEmpty(t, cpLinesWith(lines, cause),
		"%s: spec line 439, the error is logged at Error; no Error line carries %q. The Error lines were:\n%s",
		why, cause.Error(), strings.Join(lines, "\n"))
}

// cpDiffOnly asserts that two stored documents differ in exactly one leaf and that
// the leaf's name starts with prefix: the save changed what it was asked to change
// and nothing else.
func cpDiffOnly(t *testing.T, before, after []byte, prefix, why string) {
	t.Helper()
	diff := dwsDiff(dwDecode(t, before), dwDecode(t, after))
	if assert.Len(t, diff, 1, "%s: the stored file differs from the one before in exactly one leaf; it differs in %v", why, diff) {
		assert.True(t, strings.HasPrefix(diff[0], prefix), "%s: the one changed leaf starts with %s; it is %s", why, prefix, diff[0])
	}
}
