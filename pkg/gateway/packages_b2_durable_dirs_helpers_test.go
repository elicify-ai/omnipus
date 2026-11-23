package gateway

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// not-wire-format: bookkeeping of the recording seam (B2-S-139), not a carrier.
type b2SyncEvent struct {
	dir    string // directory of a strict sync; "" for an operation-record write
	state  string // operation-record write only: the state of the bytes now on disk
	hit    bool   // the probe recognised this sync as the one the test aims at
	failed bool   // the seam failed this sync
}

// b2SyncLog is the recording seam of B2-S-139: in order, every strict directory
// sync (fileutil.SyncDir) with its result and every operation-record write. A
// record write is seen as the sync of the operation folder that follows its
// rename, when the new bytes are already on disk.
type b2SyncLog struct {
	mu     sync.Mutex
	from   int
	events []b2SyncEvent
}

// mark makes the log ignore everything recorded so far.
func (l *b2SyncLog) mark() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.from = len(l.events)
}

func (l *b2SyncLog) snapshot() []b2SyncEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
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

// b2RecordStateAt is the state of the operation record at path. It never fails
// the test, so a fault callback can call it.
func b2RecordStateAt(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var rec map[string]any
	if json.Unmarshal(raw, &rec) != nil {
		return ""
	}
	state, _ := rec["state"].(string)
	return state
}

// b2SyncSeam installs the recording seam for import importID. probe recognises
// the sync the test aims at (nil: none); with failFirst the first such sync
// fails, once. It returns the log and the function that removes the seam, which
// must be called before another seam is installed.
func b2SyncSeam(t *testing.T, home, importID string, probe func(dir string) bool, failFirst bool) (*b2SyncLog, func()) {
	t.Helper()
	log := &b2SyncLog{}
	opPath := b2OperationPath(home, importID)
	opDir := filepath.Dir(opPath)
	failedOnce := false
	restore := fileutil.SetDirSyncFaultForTest(func(dir string) error {
		dir = filepath.Clean(dir)
		log.mu.Lock()
		defer log.mu.Unlock()
		if dir == opDir {
			log.events = append(log.events, b2SyncEvent{state: b2RecordStateAt(opPath)})
			return nil
		}
		hit := probe != nil && probe(dir)
		failed := hit && failFirst && !failedOnce
		if failed {
			failedOnce = true
		}
		log.events = append(log.events, b2SyncEvent{dir: dir, hit: hit, failed: failed})
		if failed {
			return errors.New("B2 fault: directory sync failed")
		}
		return nil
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

// b2RequireDirsSyncedBeforeRecord asserts that every directory of dirs that
// still exists was synced, without error, before the first record write that
// carries state: the durability pass of DB2-34 comes before the terminal write.
func b2RequireDirsSyncedBeforeRecord(t *testing.T, events []b2SyncEvent, state string, dirs []string) {
	t.Helper()
	at := b2FirstRecord(events, state)
	require.GreaterOrEqual(t, at, 0, "the run wrote a %s record", state)
	synced := map[string]bool{}
	for _, e := range events[:at] {
		if e.dir != "" && !e.failed {
			synced[e.dir] = true
		}
	}
	for _, dir := range dirs {
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		require.True(t, synced[dir], "directory %s was synced again, without error, before the %s record was written", dir, state)
	}
}

// b2RequiredDirs are the directories DB2-34 names for an import into ws that
// the pass must sync when they exist: the agent records, the agent homes, the
// workspace records and the workspace's delegation folder.
func b2RequiredDirs(t *testing.T, home, ws string) []string {
	t.Helper()
	return []string{agentstore.RecordsDir(home), filepath.Join(home, "agents"), filepath.Join(home, "workspaces"),
		filepath.Dir(b2DelegationPath(t, home, ws))}
}

func b2Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// not-wire-format: one row of the DB2-34 directory table (test table).
type b2DirPoint struct {
	name    string
	graph   string   // "foreign": W also holds a foreign element; "only": the self-row is W's only line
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

// b2DirPoints is the table of directories DB2-34 requires after a change. The
// fault of B2-S-139 fails the first strict sync of the directory once the
// change is visible, which is the sync that follows that change.
func b2DirPoints() []b2DirPoint {
	records := func(home, _, _ string) string { return agentstore.RecordsDir(home) }
	return []b2DirPoint{
		{name: "records_after_withdraw", graph: "foreign", what: []string{"agent", "pending_record"}, dir: records,
			visible: func(home, _, id string) bool {
				return !b2Exists(filepath.Join(agentstore.RecordsDir(home), id+".json")) &&
					b2Exists(filepath.Join(agentstore.RecordsDir(home), id+".pending"))
			}},
		{name: "records_after_pending_removal", graph: "foreign", what: []string{"pending_record"}, dir: records,
			visible: func(home, _, id string) bool {
				return !b2Exists(filepath.Join(agentstore.RecordsDir(home), id+".json")) &&
					!b2Exists(filepath.Join(agentstore.RecordsDir(home), id+".pending"))
			}},
		{name: "home_agents_after_folder_removal", graph: "foreign", what: []string{"agent_folder"},
			dir:     func(home, _, _ string) string { return filepath.Join(home, "agents") },
			visible: func(home, _, id string) bool { return !b2Exists(filepath.Join(home, "agents", id)) }},
		{name: "agent_folder_after_owned_files", graph: "foreign", what: []string{"agent_folder"},
			dir: func(home, _, id string) string { return filepath.Join(home, "agents", id) },
			visible: func(home, _, id string) bool {
				return !b2Exists(filepath.Join(home, "agents", id, "SOUL.md")) && !b2Exists(filepath.Join(home, "agents", id, "AGENT.md"))
			}},
		{name: "workspaces_after_core_team", graph: "foreign", what: []string{"team_entry"},
			dir: func(home, _, _ string) string { return filepath.Join(home, "workspaces") },
			visible: func(home, ws, id string) bool {
				team := workspaceTeamQuiet(home, ws)
				if team == nil {
					return false
				}
				for _, member := range team {
					if member == id {
						return false
					}
				}
				return true
			}},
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
				return err == nil && !b2Exists(path)
			}},
	}
}
