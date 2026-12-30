package session

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func (s *ArchiveDayStore) stageAppendPartition(day string, batch *chatSaveBatch) (string, string, error) {
	mark, err := s.readDayMarkLocked()
	if err != nil {
		return "", "", err
	}
	current := filepath.Join(s.dir(), archiveCurrentFile)
	if mark == "" {
		if err := writeInitialDayMark(s.dir(), day); err != nil {
			return "", "", err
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
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(day + "\n")
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, archiveDayMarkFile))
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
