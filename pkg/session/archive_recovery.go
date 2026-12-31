package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

type recoveryPartition struct {
	key, path string
	size      int64
}

type recoveryStart struct {
	partition int
	offset    int64
	rows      int
}

// repairChatOnOpen runs with exclusive ownership of a newly reserved archive,
// before the store is handed to a reader or writer. It does not take the
// archive mutex: nobody can use this instance until its open result is ready.
func (s *ArchiveDayStore) repairChatOnOpen() (err error) {
	report := chatRepairReport{step: "inspect partitions"}
	var tail recoveryTail
	defer func() {
		if err == nil && tail.omitted > 0 && !tail.interiorDamage {
			slog.Warn("Chat archive recovery left rows out of the model order", "session_id", s.sessionID,
				"rows_omitted", tail.omitted, "first_record_id", tail.firstOmitted.EntryID,
				"bytes_cut", report.bytesCut, "lines_cut", report.linesCut)
			return
		}
		report.log(s.sessionID, err)
	}()
	parts, err := s.recoveryPartitions()
	if err != nil {
		return err
	}
	// Once an empty archive begins accepting records, we know which active
	// day is first even if derived publication has not caught up yet.
	s.initiallyEmpty = true
	for _, part := range parts {
		if part.size != 0 {
			s.initiallyEmpty = false
			break
		}
	}
	if len(parts) == 0 {
		return nil
	}
	report.step = "repair order rows"
	if repairErr := s.repairOrdinalIndexLocked(&report); repairErr != nil {
		return repairErr
	}
	count, err := s.ordinalCountOnDisk()
	if err != nil {
		return err
	}
	report.step = "verify archive tail"
	start, err := s.recoveryStart(parts, count)
	if err != nil || start.partition == len(parts) {
		return err
	}
	tail, err = s.inspectRecoveryTail(parts, start)
	if err != nil || tail.interiorDamage {
		return err
	}
	last := &parts[len(parts)-1]
	end := last.size
	if tail.cut >= 0 {
		end = tail.cut
	}
	// A missing partition might have expired. Only a row at or past the
	// proved end of the last present partition can be dropped here.
	for n := start.rows; n < count; n++ {
		row, rowErr := s.readOrdinalRowLocked(n)
		if rowErr != nil {
			return rowErr
		}
		if row.Slot.PartitionKey != last.key || row.Slot.ByteOffset < end {
			return nil // leave the existing corruption error on addressed reads
		}
	}
	if end < last.size {
		report.step = "cut archive tail"
		if cutErr := confirmRecoveryCut(last.path, end, tail.lines, &report); cutErr != nil {
			return cutErr
		}
	}
	if start.rows < count {
		report.step = "cut order tail"
		off, offsetErr := s.readOffsetLocked(start.rows)
		if offsetErr != nil {
			return offsetErr
		}
		if cutErr := confirmRecoveryCut(s.ordinalRowsPath(), off, count-start.rows, &report); cutErr != nil {
			return cutErr
		}
		if rebuildErr := s.rebuildOffsetsReportingLocked(&report); rebuildErr != nil {
			return rebuildErr
		}
	}
	report.step = "publish recovered order rows"
	err = s.publishRecoveredRows(parts[start.partition:], tail.rows)
	if err == nil && len(tail.rows) > 0 {
		report.markFixed()
	}
	return err
}

func (s *ArchiveDayStore) recoveryPartitions() ([]recoveryPartition, error) {
	mark, err := s.readDayMarkLocked()
	if err != nil || mark == "" {
		return nil, err // undated legacy transcripts have no stable addressed order
	}
	if _, parseErr := time.Parse(transcriptDayLayout, mark); parseErr != nil {
		return nil, fmt.Errorf("archive recovery: invalid current day: %w", parseErr)
	}
	entries, err := os.ReadDir(s.dir())
	if err != nil {
		return nil, fmt.Errorf("archive recovery: list partitions: %w", err)
	}
	var out []recoveryPartition
	for _, entry := range entries {
		key := strings.TrimSuffix(entry.Name(), ".jsonl")
		switch {
		case entry.Name() == archiveCurrentFile:
			key = mark
		case transcriptDayPattern.MatchString(entry.Name()):
			// Rolled partitions already carry their address key in the name.
		default:
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, fmt.Errorf("archive recovery: stat %s: %w", entry.Name(), err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("archive recovery: partition %s is not a regular file", entry.Name())
		}
		out = append(out, recoveryPartition{key, filepath.Join(s.dir(), entry.Name()), info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	for i := 1; i < len(out); i++ {
		if out[i-1].key == out[i].key {
			return nil, fmt.Errorf("archive recovery: two partitions for day %s", out[i].key)
		}
	}
	return out, nil
}

// Start just after the last exact surviving row, not at the beginning of a
// long chat. Rows after it are only candidates; the suffix scan must prove
// their bytes are absent before the row log can change.
func (s *ArchiveDayStore) recoveryStart(parts []recoveryPartition, n int) (recoveryStart, error) {
	for n > 0 {
		row, err := s.readOrdinalRowLocked(n - 1)
		if err != nil {
			return recoveryStart{}, err
		}
		addr := row.Slot
		i := sort.Search(len(parts), func(i int) bool { return parts[i].key >= addr.PartitionKey })
		if i == len(parts) || parts[i].key != addr.PartitionKey {
			return recoveryStart{partition: i, rows: n}, nil // never cut a possibly expired row
		}
		p := parts[i]
		if addr.ByteOffset >= p.size && addr.ByteOffset >= 0 {
			n--
			continue
		}
		if addr.ByteOffset < 0 {
			return recoveryStart{partition: len(parts), rows: n}, nil // existing addressed read reports damage
		}
		rec, width, err := recoveryRecordAt(p, addr.ByteOffset)
		if err != nil {
			return recoveryStart{}, err
		}
		if width == 0 {
			n--
			continue
		}
		if rec.ID != addr.EntryID || !rec.holdsModelSlot() {
			return recoveryStart{partition: len(parts), rows: n}, nil // wrong record is not missing bytes
		}
		return recoveryStart{partition: i, offset: addr.ByteOffset + width, rows: n}, nil
	}
	return recoveryStart{}, nil
}

func recoveryRecordAt(p recoveryPartition, offset int64) (ArchiveRecord, int64, error) {
	f, err := os.Open(p.path)
	if err != nil {
		return ArchiveRecord{}, 0, err
	}
	defer f.Close()
	reader := bufio.NewReader(io.NewSectionReader(f, offset, p.size-offset))
	rec, width, framed, _, err := readRecoveryFrame(reader)
	if !framed {
		width = 0
	}
	return rec, width, err
}

// A frame is bounded by the same envelope limit as an append. Oversized
// frames and read errors prove nothing about the suffix and are never cut.
// Decodable legacy records are left intact even if they cannot occupy a slot.
func readRecoveryFrame(reader *bufio.Reader) (rec ArchiveRecord, width int64, framed, decoded bool, err error) {
	var line []byte
	for {
		fragment, err := reader.ReadSlice('\n')
		if len(line)+len(fragment) > archiveRecordBound+1 {
			return ArchiveRecord{}, 0, false, false, errors.New("archive recovery: frame exceeds archive bound")
		}
		line = append(line, fragment...)
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF):
			return ArchiveRecord{}, int64(len(line)), false, false, nil
		case err != nil:
			return ArchiveRecord{}, 0, false, false, err
		}
		if err := json.Unmarshal(bytes.TrimSuffix(line, []byte{'\n'}), &rec); err != nil {
			return rec, int64(len(line)), json.Valid(line), false, nil //nolint:nilerr // Record decode failure is reported by the frame status flags, not as a filesystem read error.
		}
		return rec, int64(len(line)), true, true, nil
	}
}

type recoveryTail struct {
	cut            int64 // -1 unless the last partition ends in invalid bytes
	lines          int   // invalid frames in that suffix, including a partial last line
	interiorDamage bool
	rows           []ordinalRow
	omitted        int
	firstOmitted   ArchiveAddress
}

func (t *recoveryTail) omit(addr ArchiveAddress) {
	// Row validation and issuer checking make separate passes over the suffix.
	// The first omitted record is the earliest one on disk, not the first found.
	first := t.firstOmitted
	if t.omitted == 0 || addr.PartitionKey < first.PartitionKey ||
		(addr.PartitionKey == first.PartitionKey && addr.ByteOffset < first.ByteOffset) {
		t.firstOmitted = addr
	}
	t.omitted++
}

func (s *ArchiveDayStore) inspectRecoveryTail(parts []recoveryPartition, start recoveryStart) (recoveryTail, error) {
	tail := recoveryTail{cut: -1}
	for i := start.partition; i < len(parts); i++ {
		if err := s.inspectRecoveryPartition(parts[i], start.offset, i == len(parts)-1, &tail); err != nil {
			return recoveryTail{}, fmt.Errorf("archive recovery: inspect day %s: %w", parts[i].key, err)
		}
		if tail.interiorDamage {
			return tail, nil
		}
		start.offset = 0
	}
	if err := s.checkRecoveredIssuers(&tail, start.rows); err != nil {
		return recoveryTail{}, err
	}
	return tail, nil
}

func (s *ArchiveDayStore) inspectRecoveryPartition(p recoveryPartition, offset int64, last bool, tail *recoveryTail) error {
	if offset == p.size {
		return nil
	}
	f, err := os.Open(p.path)
	if err != nil {
		return err
	}
	defer f.Close()
	reader := bufio.NewReader(io.NewSectionReader(f, offset, p.size-offset))
	for offset < p.size {
		rec, width, framed, decoded, err := readRecoveryFrame(reader)
		if err != nil {
			return err
		}
		if width == 0 {
			return io.ErrUnexpectedEOF
		}
		switch {
		case !framed && !last, framed && tail.cut >= 0:
			tail.interiorDamage = true
			return nil
		case !framed:
			if tail.cut < 0 {
				tail.cut = offset
			}
			tail.lines++
		case rec.holdsModelSlot():
			addr := ArchiveAddress{PartitionKey: p.key, ByteOffset: offset, EntryID: rec.ID}
			if !decoded {
				tail.omit(addr)
				break
			}
			row, keep, err := s.recoverOrdinalRow(addr, rec)
			if err != nil {
				return err
			}
			if keep {
				tail.rows = append(tail.rows, row)
			} else {
				tail.omit(addr)
			}
		}
		offset += width
	}
	return nil
}

func (s *ArchiveDayStore) recoverOrdinalRow(addr ArchiveAddress, rec ArchiveRecord) (ordinalRow, bool, error) {
	if err := rec.Validate(); err != nil {
		return ordinalRow{}, false, nil //nolint:nilerr // Record validation failure omits the ordinal row; it is not a filesystem read error.
	}
	ref, ok := rec.ReferenceAddress()
	if !ok {
		return rowForArchiveRecord(addr, rec, nil), true, nil
	}
	if ref.PartitionKey > addr.PartitionKey || (ref.PartitionKey == addr.PartitionKey && ref.ByteOffset >= addr.ByteOffset) {
		return ordinalRow{}, false, nil
	}
	src, found, err := s.readRecoveryAddress(ref)
	if err != nil {
		return ordinalRow{}, false, err
	}
	if !found || src.ModelMessage == nil {
		return ordinalRow{}, false, nil
	}
	return rowForArchiveRecord(addr, rec, &src), true, nil
}

// A lookup during exclusive open recovery distinguishes an absent or invalid
// record from a filesystem failure before the two can become one ReadAt error.
func (s *ArchiveDayStore) readRecoveryAddress(addr ArchiveAddress) (ArchiveRecord, bool, error) {
	f, err := s.openArchivePartitionLocked(addr.PartitionKey)
	if errors.Is(err, errNoPartition) {
		return ArchiveRecord{}, false, nil
	}
	if err != nil {
		return ArchiveRecord{}, false, err
	}
	if s.onRead != nil {
		s.onRead("record", addr)
	}
	reader := bufio.NewReader(io.NewSectionReader(f, addr.ByteOffset, archiveRecordBound+1))
	rec, _, _, decoded, readErr := readRecoveryFrame(reader)
	if err := errors.Join(readErr, f.Close()); err != nil {
		return ArchiveRecord{}, false, err
	}
	return rec, decoded && rec.ID == addr.EntryID, nil
}

// For a tool result, the record carries the exact issuing entry ID and call
// ID, but not its offset. Use preceding rows to resolve that one occurrence;
// never pair by call ID alone (providers can reuse one).
func (s *ArchiveDayStore) checkRecoveredIssuers(tail *recoveryTail, prefix int) error {
	issuers := make(map[string]ordinalRow)
	kept := tail.rows[:0]
	for _, row := range tail.rows {
		if row.Role == "assistant" {
			issuers[row.content().EntryID] = row
		}
		if row.Role == "tool" {
			ok, err := s.recoveredResultHasIssuer(row, issuers, prefix)
			if err != nil {
				return err
			}
			if !ok {
				tail.omit(row.Slot)
				continue
			}
		}
		kept = append(kept, row)
	}
	tail.rows = kept
	return nil
}

func (s *ArchiveDayStore) recoveredResultHasIssuer(row ordinalRow, issuers map[string]ordinalRow, prefix int) (bool, error) {
	rec, err := s.ReadAt(row.content())
	if err != nil {
		return false, err
	}
	target := rec.ToolResultFor
	if target == nil || target.AssistantEntryID == "" {
		return false, nil
	}
	issuer, ok := issuers[target.AssistantEntryID]
	if !ok {
		issuer, err = s.recoveryIssuerInPrefix(target.AssistantEntryID, prefix)
		if err != nil {
			return false, err
		}
		issuers[target.AssistantEntryID] = issuer
	}
	if issuer.Role != "assistant" {
		return false, nil // no preceding occurrence with that ID
	}
	origin, found, err := s.readRecoveryAddress(issuer.content())
	if err != nil {
		return false, err
	}
	return found && origin.ModelMessage != nil && origin.ModelMessage.Role == "assistant" &&
		payloadDeclaresCall(*origin.ModelMessage, target.ToolCallID), nil
}

func (s *ArchiveDayStore) recoveryIssuerInPrefix(id string, n int) (ordinalRow, error) {
	for n > 0 {
		n--
		row, err := s.readOrdinalRowLocked(n)
		if err != nil {
			return ordinalRow{}, err
		}
		if row.Role == "assistant" && row.content().EntryID == id {
			return row, nil
		}
	}
	return ordinalRow{}, nil
}

func (s *ArchiveDayStore) publishRecoveredRows(parts []recoveryPartition, rows []ordinalRow) error {
	if len(rows) == 0 {
		return nil
	}
	for _, p := range parts {
		if err := confirmRecoveryCut(p.path, -1, 0, nil); err != nil {
			return err
		}
	}
	if err := fileutil.SyncDir(s.dir()); err != nil {
		return err
	}
	for _, row := range rows {
		if _, err := s.appendOrdinalRowLocked(row); err != nil {
			return err
		}
	}
	return fileutil.SyncDir(s.dir())
}

// A negative size confirms the recovered bytes without modifying them.
func confirmRecoveryCut(path string, size int64, lines int, report *chatRepairReport) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("archive recovery: open %s: %w", path, err)
	}
	defer f.Close()
	if size >= 0 {
		before, err := f.Stat()
		if err != nil {
			return fmt.Errorf("archive recovery: inspect cut size: %w", err)
		}
		if err := f.Truncate(size); err != nil {
			return fmt.Errorf("archive recovery: cut %s at %d: %w", path, size, err)
		}
		if removed := before.Size() - size; removed > 0 {
			report.recordCut(removed, lines)
		}
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("archive recovery: confirm %s: %w", path, err)
	}
	return nil
}
