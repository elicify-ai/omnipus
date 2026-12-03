package omnpkg

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// JournalState is the journal's on-disk state (E1; Rollback contract,
// revision 7): started → committed → done, or rolled_back / rollback_incomplete.
// done and rolled_back are terminal; the rest are unfinished.
type JournalState string

const (
	JournalStarted            JournalState = "started"
	JournalCommitted          JournalState = "committed"
	JournalDone               JournalState = "done"
	JournalRolledBack         JournalState = "rolled_back"
	JournalRollbackIncomplete JournalState = "rollback_incomplete"
)

// Terminal reports whether the import behind the journal has finished either
// way (done or rolled_back). Any other value, unknown ones included, is
// unfinished and is kept for start-up recovery.
func (s JournalState) Terminal() bool {
	return s == JournalDone || s == JournalRolledBack
}

// JournalName is the journal file inside a staging folder.
const JournalName = "journal.json"

// JournalFile is the journal.json shape inside a staging folder
// ($OMNIPUS_HOME/backups/.staging/<staging_id>/journal.json). It holds no
// secret and no file content.
//
// Slice B2 (B2A-15) extends it from one agent to an ordered list: AgentIDs
// (new_agent_ids) names every agent of the import in manifest order. A
// journal written before B2 carries only new_agent_id (AgentID) and is read
// as a list of one (IDs). A B2 journal of one agent writes both, so the name
// the manual recovery steps tell the owner to look for stays.
type JournalFile struct {
	State       JournalState `json:"state"`
	AgentIDs    []string     `json:"new_agent_ids,omitempty"`
	AgentID     string       `json:"new_agent_id,omitempty"`
	StagingID   string       `json:"staging_id,omitempty"`
	WorkspaceID string       `json:"workspace_id,omitempty"`
}

// NewImportJournal is the B2 journal of an import of ids (manifest order) into
// workspace wsID.
func NewImportJournal(state JournalState, stagingID, wsID string, ids []string) JournalFile {
	j := JournalFile{State: state, AgentIDs: append([]string(nil), ids...), StagingID: stagingID, WorkspaceID: wsID}
	if len(ids) == 1 {
		j.AgentID = ids[0]
	}
	return j
}

// IDs is the ordered list of the import's new agent IDs; a pre-B2 journal is
// a list of one (B2A-15).
func (j JournalFile) IDs() []string {
	if len(j.AgentIDs) > 0 {
		return append([]string(nil), j.AgentIDs...)
	}
	if j.AgentID != "" {
		return []string{j.AgentID}
	}
	return nil
}

// Legacy reports a journal written before B2 (one new_agent_id, no list). It
// is recovered exactly as S1a recovers it (B2A-17).
func (j JournalFile) Legacy() bool { return len(j.AgentIDs) == 0 }

// WriteJournal writes dir/journal.json atomically and synced (temp file,
// fsync, rename, directory sync), so a journal state is durable before the
// next import step writes anything (E1).
func WriteJournal(dir string, j JournalFile) error {
	raw, err := json.Marshal(j)
	if err != nil {
		return fmt.Errorf("omnpkg: encode journal: %w", err)
	}
	if err := fileutil.WriteFileAtomicSyncDir(filepath.Join(dir, JournalName), raw, 0o600); err != nil {
		return fmt.Errorf("omnpkg: write journal: %w", err)
	}
	return nil
}

// ReadJournal reads dir/journal.json. A missing journal returns an error that
// satisfies errors.Is(err, fs.ErrNotExist).
func ReadJournal(dir string) (JournalFile, error) {
	var j JournalFile
	raw, err := os.ReadFile(filepath.Join(dir, JournalName))
	if err != nil {
		return j, fmt.Errorf("omnpkg: read journal: %w", err)
	}
	if err := json.Unmarshal(raw, &j); err != nil {
		return j, fmt.Errorf("omnpkg: decode journal: %w", err)
	}
	return j, nil
}
