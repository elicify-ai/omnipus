package gateway

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// not-wire-format: bookkeeping of the recording seam (B2-S-139), not a carrier.
type b2SyncEvent struct {
	seq      int      // position in the whole log; mark() never renumbers
	dir      string   // directory of a strict sync; "" for an operation-record write
	state    string   // operation-record write only: the state of the bytes now on disk
	hit      bool     // the probe recognised this sync as the one the test aims at
	failed   bool     // the seam failed this sync: the call returned that error
	gid      int      // the goroutine that made the call
	returned int      // seq of the first event at which the call was seen to have returned; -1 until then
	running  []string // record write only: directories whose sync was still running on another goroutine
}

// b2SyncLog is the recording seam of B2-S-139: in order, every strict directory
// sync (fileutil.SyncDir) with its result and every operation-record write. A
// record write is seen as the sync of the operation folder that follows its
// rename, when the new bytes are already on disk.
//
// CHECK F8: the only seam on SyncDir (fileutil.SetDirSyncFaultForTest) runs when
// a sync is entered, before the real directory sync, and offers no observer of
// the call's return; an entry that the seam did not fail says nothing about the
// sync having finished. The log therefore establishes completion itself, from
// goroutine state: a call has returned once its goroutine is no longer inside
// fileutil.SyncDir, which a later event (the same goroutine making its next call,
// or a stack dump that no longer shows the goroutine in SyncDir) or snapshot()
// sees. A required sync that had not returned when the terminal record was
// written is reported by that record's event and refused by the check. An
// injected failure is the only failing return a test can produce (a real one
// cannot be forced, even as root), and it is recorded as failed.
type b2SyncLog struct {
	mu      sync.Mutex
	from    int
	events  []b2SyncEvent
	pending map[int]int      // goroutine -> index of its sync that has not been seen to return
	obs     b2Observer       // what the recorder could not observe
	hold    func(dir string) // instrument tests only: runs inside a successful call, after it is recorded
	// failWhile makes every sync of a directory it names fail, each time: a
	// persistent fault that a retry inside the same run does not heal (B2-S-136 run 1).
	failWhile func(dir string) bool
}

// b2GoroutineID is the ID of the calling goroutine, read from its own stack
// header ("goroutine 17 [running]:").
func b2GoroutineID() (int, error) {
	buf := make([]byte, 64)
	buf = buf[:runtime.Stack(buf, false)]
	var id int
	if _, err := fmt.Sscanf(string(buf), "goroutine %d ", &id); err != nil {
		return -1, fmt.Errorf("the goroutine ID cannot be read from %q: %w", buf, err)
	}
	return id, nil
}

// b2GoroutinesInSyncDir is the set of goroutines that are inside
// fileutil.SyncDir at this moment, from a dump of every goroutine's stack. The
// frame of a call in progress is named "<module>/pkg/fileutil.SyncDir(", which
// WriteFileAtomicSyncDir's own frame does not match.
func b2GoroutinesInSyncDir() (map[int]bool, error) {
	buf := make([]byte, 1<<16)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	inside := map[int]bool{}
	for _, block := range strings.Split(string(buf), "\n\n") {
		if !strings.Contains(block, "/fileutil.SyncDir(") {
			continue
		}
		var id int
		if _, err := fmt.Sscanf(block, "goroutine %d ", &id); err != nil {
			return nil, fmt.Errorf("the goroutine ID of a stack inside SyncDir cannot be read: %w", err)
		}
		inside[id] = true
	}
	return inside, nil
}

// mark makes the log ignore everything recorded so far.
func (l *b2SyncLog) mark() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.from = len(l.events)
}

// settle marks as returned every pending sync whose goroutine is the current one
// (it is making another call, so its earlier call is over) or, when the goroutine
// dump could be read (inside != nil), is no longer inside SyncDir; at is the seq at
// which the return is seen. With inside == nil only the current goroutine's call is
// settled: an unreadable dump never reads as "everything returned". The caller
// holds l.mu.
func (l *b2SyncLog) settle(current int, inside map[int]bool, at int) {
	for gid, i := range l.pending {
		if gid == current || (inside != nil && !inside[gid]) {
			l.events[i].returned = at
			delete(l.pending, gid)
		}
	}
}

// record appends e. The caller holds l.mu and is inside the sync being recorded.
func (l *b2SyncLog) record(e b2SyncEvent) {
	gid, err := b2GoroutineID()
	l.obs.note(err)
	inside, err := b2GoroutinesInSyncDir()
	l.obs.note(err)
	e.gid, e.seq, e.returned = gid, len(l.events), -1
	l.settle(gid, inside, e.seq)
	if e.dir == "" {
		for _, i := range l.pending {
			e.running = append(e.running, l.events[i].dir)
		}
		sort.Strings(e.running)
	}
	if e.failed {
		e.returned = e.seq // an injected failure returns at once; no sync follows
	}
	l.events = append(l.events, e)
	if e.dir != "" && !e.failed {
		l.pending[gid] = e.seq
	}
}

// snapshot is the events since the last mark. A sync whose goroutine has left
// SyncDir by now is marked as returned after the last event.
func (l *b2SyncLog) snapshot() []b2SyncEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	inside, err := b2GoroutinesInSyncDir()
	l.obs.note(err)
	l.settle(-1, inside, len(l.events))
	return append([]b2SyncEvent(nil), l.events[l.from:]...)
}

func (l *b2SyncLog) failures() int {
	n := 0
	for _, e := range l.snapshot() {
		if e.failed {
			n++
		}
	}
	return n
}

// setHold installs the instrument tests' hold function.
func (l *b2SyncLog) setHold(hold func(dir string)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hold = hold
}

// setFailWhile installs the persistent fault: every strict sync of a directory
// that fn names returns an error, for as long as fn says so (nil removes it).
func (l *b2SyncLog) setFailWhile(fn func(dir string) bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failWhile = fn
}

// requireObserved fails the test when the recorder could not read an operation
// record or a goroutine stack: an unobserved event is not a clean one (F7).
func (l *b2SyncLog) requireObserved(t *testing.T) {
	t.Helper()
	l.obs.require(t, "every event of the recording seam")
}

// b2SyncSeam installs the recording seam for import importID. probe recognises
// the sync the test aims at (nil: none); with failFirst the first such sync
// fails, once. It returns the log and the function that removes the seam, which
// must be called before another seam is installed. Whatever the recorder could
// not observe fails the test at cleanup (F7); a test that provokes such an error
// on purpose installs the seam with b2InstallSyncSeam instead.
func b2SyncSeam(t *testing.T, home, importID string, probe func(dir string) bool, failFirst bool) (*b2SyncLog, func()) {
	t.Helper()
	log, restore := b2InstallSyncSeam(t, home, importID, probe, failFirst)
	t.Cleanup(func() { log.obs.check(t, "the recording seam") })
	return log, restore
}

// b2InstallSyncSeam is b2SyncSeam without the cleanup check of the recorder's own
// observation errors: for the instrument tests that make it fail on purpose.
func b2InstallSyncSeam(t *testing.T, home, importID string, probe func(dir string) bool, failFirst bool) (*b2SyncLog, func()) {
	t.Helper()
	log := &b2SyncLog{pending: map[int]int{}}
	opPath := b2OperationPath(home, importID)
	opDir := filepath.Dir(opPath)
	failedOnce := false
	restore := fileutil.SetDirSyncFaultForTest(func(dir string) error {
		dir = filepath.Clean(dir)
		log.mu.Lock()
		var fault error
		if dir == opDir {
			doc, _, err := b2ReadJSONIfPresent(opPath)
			log.obs.note(err)
			state, _ := doc["state"].(string)
			log.record(b2SyncEvent{state: state})
		} else {
			hit := probe != nil && probe(dir)
			failed := hit && failFirst && !failedOnce
			if failed {
				failedOnce = true
			}
			if !failed && log.failWhile != nil && log.failWhile(dir) {
				failed = true
			}
			if failed {
				fault = errors.New("B2 fault: directory sync failed")
			}
			log.record(b2SyncEvent{dir: dir, hit: hit, failed: failed})
		}
		hold := log.hold
		log.mu.Unlock()
		if hold != nil && dir != opDir && fault == nil {
			hold(dir)
		}
		return fault
	})
	t.Cleanup(restore)
	return log, restore
}

// b2FirstRecord is the index of the first operation-record write whose bytes
// carry state, or -1.
func b2FirstRecord(events []b2SyncEvent, state string) int {
	for i, e := range events {
		if e.dir == "" && e.state == state {
			return i
		}
	}
	return -1
}

// b2FirstHit is the index of the first sync the probe recognised, or -1.
func b2FirstHit(events []b2SyncEvent) int {
	for i, e := range events {
		if e.hit {
			return i
		}
	}
	return -1
}

// b2CheckDirsSyncedBeforeRecord returns the first way the durability pass of
// DB2-34 is broken, or nil: every directory of dirs that still exists must have
// had a strict sync that returned without error before the first record write
// that carries state, and no sync of such a directory may still have been running
// when that record was written. A directory that does not exist needs no sync;
// one whose existence cannot be told is an error, never skipped (CHECK F7).
func b2CheckDirsSyncedBeforeRecord(events []b2SyncEvent, state string, dirs []string) error {
	at := b2FirstRecord(events, state)
	if at < 0 {
		return fmt.Errorf("the run wrote no %s record", state)
	}
	record := events[at]
	returnedOK, failed, unreturned := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, e := range events[:at] {
		switch {
		case e.dir == "":
		case e.failed:
			failed[e.dir] = true
		case e.returned >= 0 && e.returned <= record.seq:
			returnedOK[e.dir] = true
		default:
			unreturned[e.dir] = true
		}
	}
	running := map[string]bool{}
	for _, dir := range record.running {
		running[dir] = true
	}
	for _, dir := range dirs {
		_, err := os.Stat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("cannot tell whether the required directory %s exists, so the durability pass cannot be checked: %w", dir, err)
		}
		switch {
		case running[dir]:
			return fmt.Errorf("a sync of %s was still running on another goroutine when the %s record was written", dir, state)
		case returnedOK[dir]:
		case unreturned[dir]:
			return fmt.Errorf("the sync of %s had not been seen to return when the %s record was written", dir, state)
		case failed[dir]:
			return fmt.Errorf("the only sync of %s failed, and the %s record was written anyway", dir, state)
		default:
			return fmt.Errorf("directory %s was not synced before the %s record was written", dir, state)
		}
	}
	return nil
}

// b2RequireDirsSyncedBeforeRecord asserts the durability pass of DB2-34 comes
// before the terminal write: every required directory that still exists was
// synced, and the sync had returned without error, before the first record write
// that carries state.
func b2RequireDirsSyncedBeforeRecord(t *testing.T, events []b2SyncEvent, state string, dirs []string) {
	t.Helper()
	require.NoError(t, b2CheckDirsSyncedBeforeRecord(events, state, dirs),
		"every required directory was synced, returning no error, before the %s record was written", state)
}

// b2RequiredDirs are the directories DB2-34 names for an import into ws that
// the pass must sync when they exist: the agent records, the agent homes, the
// workspace records, the workspace's delegation folder and, for each item of ids,
// the folder of that agent (a folder kept for a person's file still holds the
// removed owned files). CHECK F8: the individual agent folders were missing.
func b2RequiredDirs(t *testing.T, home, ws string, ids ...string) []string {
	t.Helper()
	dirs := []string{agentstore.RecordsDir(home), filepath.Join(home, "agents"), filepath.Join(home, "workspaces"),
		filepath.Dir(b2DelegationPath(t, home, ws))}
	for _, id := range ids {
		dirs = append(dirs, filepath.Join(home, "agents", id))
	}
	return dirs
}

// b2Present reports whether path exists. An error other than absence is "not
// present": the probes that use it then never fire, and the test's own fault
// count fails (the safe answer for "is this change visible").
func b2Present(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// b2Absent reports whether path is known not to exist: only a genuine absence
// counts, so a read problem never reads as "removed".
func b2Absent(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// not-wire-format: one row of the DB2-34 directory table (test table).
type b2DirPoint struct {
	name    string
	graph   string   // "foreign": W also holds a foreign element; "only": the self-row is W's only line
	retain  bool     // a person's notes.txt keeps the agent's folder: the agent is deleted by a person first, so only the owned files go
	what    []string // accepted undo.remaining / leftovers kinds for the failed sync
	dir     func(home, ws, id string) string
	visible func(home, ws, id string) bool // from the real filesystem: the step's change is made
}

func b2DelegationDir(home, ws string) string {
	path, err := workspace.DelegationStorePath(home, ws)
	if err != nil {
		return ""
	}
	return filepath.Dir(path)
}

// b2TeamEntryGone reports whether the workspace record is readable and no longer
// lists id on its core_team: an unreadable record is "not gone", so the fault that
// waits for it never fires and the test's own fault count fails.
func b2TeamEntryGone(home, ws, id string) bool {
	team, err := workspaceTeamObserved(home, ws)
	if err != nil {
		return false
	}
	for _, member := range team {
		if member == id {
			return false
		}
	}
	return true
}

// b2DirPoints is the table of directories DB2-34 requires after a change. The
// fault of B2-S-139 fails the first strict sync of the directory once the
// change is visible, which is the sync that follows that change.
func b2DirPoints() []b2DirPoint {
	records := func(home, _, _ string) string { return agentstore.RecordsDir(home) }
	workspaces := func(home, _, _ string) string { return filepath.Join(home, "workspaces") }
	return []b2DirPoint{
		{name: "records_after_withdraw", graph: "foreign", what: []string{"agent", "pending_record"}, dir: records,
			visible: func(home, _, id string) bool {
				return b2Absent(filepath.Join(agentstore.RecordsDir(home), id+".json")) &&
					b2Present(filepath.Join(agentstore.RecordsDir(home), id+".pending"))
			}},
		{name: "records_after_pending_removal", graph: "foreign", what: []string{"pending_record"}, dir: records,
			visible: func(home, _, id string) bool {
				return b2Absent(filepath.Join(agentstore.RecordsDir(home), id+".json")) &&
					b2Absent(filepath.Join(agentstore.RecordsDir(home), id+".pending"))
			}},
		{name: "home_agents_after_folder_removal", graph: "foreign", what: []string{"agent_folder"},
			dir:     func(home, _, _ string) string { return filepath.Join(home, "agents") },
			visible: func(home, _, id string) bool { return b2Absent(filepath.Join(home, "agents", id)) }},
		{name: "agent_folder_after_owned_files", graph: "foreign", what: []string{"agent_folder"},
			dir: func(home, _, id string) string { return filepath.Join(home, "agents", id) },
			visible: func(home, _, id string) bool {
				return b2Absent(filepath.Join(home, "agents", id, "SOUL.md")) && b2Absent(filepath.Join(home, "agents", id, "AGENT.md"))
			}},
		// CHECK F8: the same owned-file removal in a folder that stays because a
		// person's file is in it. The folder is not removed afterwards, so only the
		// durability pass can sync it again: a pass that syncs just the folders it
		// removes would leave this one's removal unsynced.
		{name: "retained_folder_after_owned_files", graph: "foreign", retain: true, what: []string{"agent_folder"},
			dir: func(home, _, id string) string { return filepath.Join(home, "agents", id) },
			visible: func(home, _, id string) bool {
				return b2Absent(filepath.Join(home, "agents", id, "SOUL.md")) && b2Absent(filepath.Join(home, "agents", id, "AGENT.md")) &&
					b2Present(filepath.Join(home, "agents", id, "notes.txt"))
			}},
		{name: "workspaces_after_core_team", graph: "foreign", what: []string{"team_entry"}, dir: workspaces, visible: b2TeamEntryGone},
		// CHECK F8: the retained agent folder, in a run whose fault is elsewhere. The
		// folder's own sync after the owned-file removal succeeds; the fault fails the
		// workspaces/ sync that follows. The restart then removes nothing in the
		// folder, so only the unconditional durability pass (DB2-34: "again and
		// unconditionally, every one of those directories that still exists") can sync
		// it again, and the terminal record may not be written without that.
		{name: "retained_folder_resynced_after_workspace_fault", graph: "foreign", retain: true, what: []string{"team_entry"},
			dir: workspaces, visible: b2TeamEntryGone},
		{name: "delegation_after_rewrite", graph: "foreign", what: []string{"self_row"},
			dir: func(home, ws, _ string) string { return b2DelegationDir(home, ws) },
			visible: func(home, ws, id string) bool {
				path, err := workspace.DelegationStorePath(home, ws)
				if err != nil {
					return false
				}
				present, ok := b2SelfRowPresent(path, id)
				return ok && !present
			}},
		{name: "delegation_after_file_removal", graph: "only", what: []string{"self_row"},
			dir: func(home, ws, _ string) string { return b2DelegationDir(home, ws) },
			visible: func(home, ws, _ string) bool {
				path, err := workspace.DelegationStorePath(home, ws)
				return err == nil && b2Absent(path)
			}},
	}
}
