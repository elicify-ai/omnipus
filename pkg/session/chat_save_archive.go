package session

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

func (s *ArchiveDayStore) stageAppendPartition(day string, batch *chatSaveBatch) (string, string, error) {
	mark, err := s.readDayMarkLocked()
	if err != nil {
		return "", "", err
	}
	current := filepath.Join(s.dir(), archiveCurrentFile)
	if mark == "" {
		if markErr := writeInitialDayMark(s.dir(), day); markErr != nil {
			return "", "", markErr
		}
		batch.marker, batch.names = true, true
		return day, current, nil
	}
	if _, err := os.Stat(filepath.Join(s.dir(), mark+".jsonl")); err == nil {
		return "", "", fmt.Errorf("archive: finish rollover of %s before opening a new active partition", mark)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", "", err
	}
	return mark, current, nil
}

// The first mark has no predecessor to replace. Install a complete file and
// include it in the first cut, ahead of the archive's confirmation.
func writeInitialDayMark(dir, day string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("archive: create dir: %w", err)
	}
	return fileutil.WriteFileAtomicUnconfirmed(filepath.Join(dir, archiveDayMarkFile), []byte(day+"\n"), 0o600)
}

func (s *ArchiveDayStore) stageChatRecord(rec ArchiveRecord, batch *chatSaveBatch) (ArchiveAddress, error) {
	line, err := encodeArchiveLine(rec)
	if err != nil {
		return ArchiveAddress{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appendLineLocked(rec.ID, line, batch)
}
