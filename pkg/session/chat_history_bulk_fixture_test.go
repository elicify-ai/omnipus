package session

// Setup-only bulk chat-history fixture (CA ruling 2026-12-18 09:14Z, release
// red no. 2): the prefix allocation measurement
// TestChatHistoryIndex_PrefixIndependentCoreAllocations needs its 1,000- and
// 100,000-entry prefix seeded without one real writer transaction per entry.
// This file changes ONLY how the fixture is built; the measured read stays.
//
//   - Canonical bytes are encoded with the real writer's own encoder
//     (encodeArchiveLine, the exact encode ArchiveDayStore.Append runs,
//     Validate included) and laid out per day exactly like the real rollover
//     leaves it: every day except the last is its rolled <day>.jsonl
//     partition, the last day is the live transcript.jsonl, and transcript.day
//     names the last day (written through the store's own writeDayMarkLocked
//     primitive).
//   - The derived index is then built ONCE with the explicit offline builder
//     (PrepareChatHistoryIndex/Publish), which reduces the canonical records
//     with the SAME historyReduceArchive the online path uses and publishes
//     one new generation.
//   - TestChatHistoryBulkFixture_MatchesRealWriterAt1K is the equivalence
//     proof: at 1,000 entries the canonical day files and day mark are
//     byte-identical to the real writer's and every paged read returns the
//     same result. The .chi journal bytes themselves cannot be byte-identical
//     (the online path appends path-copy transactions with a footer per
//     bounded step of at most 64 confirmed facts, at most one per entry, while
//     the builder inserts the planned keys into one fresh generation with a
//     single footer); the census in the proof records that structural
//     difference.
//   - TestChatHistoryBulkFixture_MutantPrefixIsDetected proves the equality
//     has teeth: a bulk fixture that omits part of the prefix fails it.
//
// No production file changes: every product symbol used here is called
// read-only from test code, exactly like the existing
// chat_history_projection_parity_test.go builder usage.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// bulkFixtureFileFact is the canonical-bytes oracle of the bulk proof: content
// and permission of one canonical file, mtimes excluded (write order differs).
type bulkFixtureFileFact struct { // not-wire-format: private test-fixture oracle.
	Bytes string
	Perm  uint32
}

// bulkFixtureFrameCensus counts the journal frames of one .chi generation. It
// exists to EVIDENCE why the online and bulk .chi bytes cannot be identical:
// the online path publishes a footer per bounded step of at most 64 confirmed
// facts (at most one per append), the bulk build one footer for the whole
// planned set.
type bulkFixtureFrameCensus struct { // not-wire-format: private test-fixture oracle.
	Nodes  int
	Admins int // commit footers
	Bytes  int64
}

func bulkFrameCensus(t testing.TB, path string) bulkFixtureFrameCensus {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err, "read the derived index generation for the frame census")
	out := bulkFixtureFrameCensus{Bytes: int64(len(b))}
	for off := 0; off < len(b); {
		if len(b)-off < historyFrameHeader {
			t.Fatalf("frame census: truncated header at %d in %s", off, path)
		}
		if string(b[off:off+4]) != "CHI1" {
			t.Fatalf("frame census: bad magic at %d in %s", off, path)
		}
		size := int(binary.BigEndian.Uint32(b[off+4 : off+8]))
		if size <= 0 || off+historyFrameHeader+size > len(b) {
			t.Fatalf("frame census: bad frame length at %d in %s", off, path)
		}
		var frame historyFrame
		if err := json.Unmarshal(b[off+historyFrameHeader:off+historyFrameHeader+size], &frame); err != nil {
			t.Fatalf("frame census: frame at %d does not decode: %v", off, err)
		}
		if (frame.Node == nil) == (frame.Commit == nil) {
			t.Fatalf("frame census: frame at %d is not exactly one variant", off)
		}
		if frame.Commit != nil {
			out.Admins++
		} else {
			out.Nodes++
		}
		off += historyFrameHeader + size
	}
	return out
}

// bulkFixtureEmptyBaseline repeats buildChatHistoryDayFixture's positive
// controls verbatim: a healthy new-session derived baseline and an empty
// canonical session, before any seeding.
func bulkFixtureEmptyBaseline(t testing.TB, store *UnifiedStore, sessionID string) string {
	t.Helper()
	_, err := store.GetMeta(sessionID)
	require.NoError(t, err, "fixture uses an existing identity, never creates/adopts one")
	dir := filepath.Join(store.BaseDir(), sessionID)
	state, err := store.readChatHistoryIndexState(context.Background(), sessionID)
	require.NoError(t, err, "real published baseline accessor must be operational before fixture seeding")
	require.Equal(t, ChatHistoryIndexFormatVersion, state.FormatVersion)
	require.NotEmpty(t, state.IndexGeneration)
	format, err := os.ReadFile(filepath.Join(dir, ".chat-history", "FORMAT"))
	require.NoError(t, err, "bulk seed requires a healthy new-session baseline before seeding")
	require.Equal(t, "omnipus-chat-history-index/1\n", string(format))
	require.FileExists(t, filepath.Join(dir, ".chat-history", "checkpoint.json"))
	partitions, err := store.transcriptPartitionPaths(sessionID)
	require.NoError(t, err)
	for _, path := range partitions {
		info, statErr := os.Stat(path)
		require.NoError(t, statErr)
		require.Zero(t, info.Size(), "bulk seed requires an empty canonical session")
	}
	return dir
}

// bulkCanonicalLine mirrors appendTranscriptLocked's record normalization (a
// transcript append is a chat record, a missing id is server-minted, a missing
// timestamp is the server clock, the context-window-notice check) and then
// encodes with the real writer's exact encoder encodeArchiveLine, which runs
// the same rec.Validate plus json.Marshal as ArchiveDayStore.Append. Identical
// entries therefore encode to identical canonical bytes on both paths.
func bulkCanonicalLine(t testing.TB, sessionID string, entry TranscriptEntry, day string, offset int64) ([]byte, ArchiveAddress) {
	t.Helper()
	require.NoError(t, validateContextWindowNotice(sessionID, entry), "context-window-notice admission check")
	if entry.ViewMembership != "" && entry.ViewMembership != ViewMembershipChat {
		t.Fatalf("a transcript append is a chat record, not %q", entry.ViewMembership)
	}
	entry.ViewMembership = ViewMembershipChat
	if entry.ID == "" {
		minted, idErr := newArchivePayloadID()
		require.NoError(t, idErr, "server-minted archive id")
		entry.ID = minted
	}
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now().UTC()
	}
	line, err := encodeArchiveLine(ArchiveRecord{TranscriptEntry: entry})
	require.NoError(t, err, "the real canonical encoder must accept every seeded entry")
	return line, ArchiveAddress{PartitionKey: day, ByteOffset: offset, EntryID: entry.ID}
}

// bulkAppendCanonicalDays encodes every entry of every non-empty day with the
// real writer's encoder and writes ONE fsynced file per day: the same day
// partition layout the real rollover leaves (rolled <day>.jsonl for every day
// but the last, transcript.jsonl for the last). Deliberately skipped, and
// absent from the equality proof by construction: raiseAttentionLocked's
// meta/order side effects and the stats/meta bookkeeping, which touch no
// canonical day byte and no indexed fact.
func bulkAppendCanonicalDays(t testing.TB, store *UnifiedStore, sessionID string, days []chatHistoryFixtureDay) ([]ArchiveAddress, []chatHistoryFixtureDay) {
	t.Helper()
	writtenDays := make([]chatHistoryFixtureDay, 0, len(days))
	var previous time.Time
	for _, day := range days {
		at, err := time.Parse("2006-01-02", day.Day)
		require.NoError(t, err, "strict canonical UTC append day")
		require.Equal(t, day.Day, at.Format("2006-01-02"))
		require.True(t, previous.IsZero() || at.After(previous), "fixture days strictly increase")
		previous = at
		if len(day.Entries) > 0 {
			writtenDays = append(writtenDays, day)
		}
	}
	written := make([]ArchiveAddress, 0)
	for i, day := range writtenDays {
		lines := make([][]byte, 0, len(day.Entries))
		var offset int64
		for _, entry := range day.Entries {
			line, address := bulkCanonicalLine(t, sessionID, entry, day.Day, offset)
			lines = append(lines, line)
			written = append(written, address)
			offset += int64(len(line)) + 1 // newline framing, exactly appendLineLocked
		}
		bulkWriteDayPartition(t, store, sessionID, day.Day, i == len(writtenDays)-1, lines)
	}
	return written, writtenDays
}

// bulkWriteDayPartition writes one day's newline-framed canonical bytes as one
// fsynced file. Byte content equals the real path's file for the same entries:
// appendLineLocked frames each record as line + '\n' and the first record of a
// partition starts at offset 0.
func bulkWriteDayPartition(t testing.TB, store *UnifiedStore, sessionID, day string, last bool, lines [][]byte) {
	t.Helper()
	name := day + ".jsonl"
	if last {
		name = archiveCurrentFile // transcript.jsonl stays the live partition
	}
	var payload bytes.Buffer
	for _, line := range lines {
		payload.Write(line)
		payload.WriteByte('\n')
	}
	path := filepath.Join(store.BaseDir(), sessionID, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	require.NoError(t, err, "open canonical partition %s", day)
	_, writeErr := f.Write(payload.Bytes())
	syncErr := f.Sync()
	closeErr := f.Close()
	require.NoError(t, errors.Join(writeErr, syncErr, closeErr), "one fsynced canonical write per day partition %s", day)
}

// bulkFinishDayMarkAndChecks writes the day mark through the store's own
// primitive and repeats buildChatHistoryDayFixture's post-seed controls.
func bulkFinishDayMarkAndChecks(t testing.TB, store *UnifiedStore, dir, sessionID string, writtenDays []chatHistoryFixtureDay) {
	t.Helper()
	last := writtenDays[len(writtenDays)-1]
	a, err := store.archiveStore(sessionID)
	require.NoError(t, err)
	a.mu.Lock()
	markErr := a.writeDayMarkLocked(last.Day)
	a.mu.Unlock()
	require.NoError(t, markErr, "the real day-mark primitive owns transcript.day")
	mark, err := os.ReadFile(filepath.Join(dir, "transcript.day"))
	require.NoError(t, err)
	require.Equal(t, last.Day+"\n", string(mark), "last actual append day stays current")
	require.FileExists(t, filepath.Join(dir, "transcript.jsonl"))
	for _, day := range writtenDays[:len(writtenDays)-1] {
		rolled := filepath.Join(dir, day.Day+".jsonl")
		require.FileExists(t, rolled, "bulk partition layout matches the real rollover")
		if day.MTime != nil {
			require.NoError(t, os.Chtimes(rolled, *day.MTime, *day.MTime))
		}
	}
}

// bulkBuildDerivedIndex builds the derived chat-history index ONCE for the
// whole canonical set with the explicit offline builder (the same reducer and
// codec as the online append path) and proves readiness the way the real
// writer path leaves it: a published checkpoint the real baseline accessor can
// open, the FORMAT marker and the retained-partition catalog. A readable page
// is proven by the caller's real-read check, exactly as before.
func bulkBuildDerivedIndex(t testing.TB, store *UnifiedStore, dir, sessionID string, records, partitions int) {
	t.Helper()
	build, err := PrepareChatHistoryIndex(context.Background(), dir, ChatHistoryIndexBuildOptions{})
	require.NoError(t, err, "offline bulk index build over the canonical bytes")
	require.NotNil(t, build)
	summary := build.Summary()
	require.Equal(t, "rebuild", summary.Action, "the existing empty baseline rebuilds over the canonical set")
	require.EqualValues(t, records, summary.ArchiveRecordCount, "the builder reduced every seeded canonical record")
	require.Equal(t, partitions, summary.PartitionCount, "one retained partition per seeded day")
	require.NoError(t, build.Publish(context.Background()), "offline bulk index publication")
	require.NoError(t, build.Close())
	state, err := store.readChatHistoryIndexState(context.Background(), sessionID)
	require.NoError(t, err, "bulk-published index must be openable by the real baseline accessor")
	require.Equal(t, ChatHistoryIndexFormatVersion, state.FormatVersion)
	require.NotEmpty(t, state.IndexGeneration)
	require.Len(t, state.RetainedPartitions, partitions)
	format, err := os.ReadFile(filepath.Join(dir, ".chat-history", "FORMAT"))
	require.NoError(t, err)
	require.Equal(t, "omnipus-chat-history-index/1\n", string(format))
	require.FileExists(t, filepath.Join(dir, ".chat-history", "checkpoint.json"))
}

// buildChatHistoryBulkDayFixture is the drop-in bulk seed for one call site
// (the prefix allocation measurement). Same contract as
// buildChatHistoryDayFixture: an existing identity, a healthy empty baseline,
// strictly increasing days, the same canonical partition layout and day mark,
// a []ArchiveAddress return. Canonical bytes are written in one pass with the
// real writer's encoder (one fsync per day, not per entry) and the derived
// index is built once afterwards with the offline builder.
func buildChatHistoryBulkDayFixture(t testing.TB, store *UnifiedStore, sessionID string, days []chatHistoryFixtureDay) []ArchiveAddress {
	t.Helper()
	dir := bulkFixtureEmptyBaseline(t, store, sessionID)
	written, writtenDays := bulkAppendCanonicalDays(t, store, sessionID, days)
	if len(writtenDays) == 0 {
		return written // no seeded day: nothing is written and no index is built, like the real fixture
	}
	bulkFinishDayMarkAndChecks(t, store, dir, sessionID, writtenDays)
	bulkBuildDerivedIndex(t, store, dir, sessionID, len(written), len(writtenDays))
	return written
}

// bulkCanonicalDayFiles is the condition-2 oracle: every canonical day
// partition, the live partition and the day mark, by content and permission.
// meta.json/stats.json are outside it on purpose: the real writer stamps meta
// bookkeeping the bulk seed deliberately does not touch, and neither file is a
// canonical day file.
func bulkCanonicalDayFiles(t testing.TB, dir string) map[string]bulkFixtureFileFact {
	t.Helper()
	out := map[string]bulkFixtureFileFact{}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || name != archiveCurrentFile && name != archiveDayMarkFile && !transcriptDayPattern.MatchString(name) {
			continue
		}
		info, statErr := e.Info()
		require.NoError(t, statErr)
		b, readErr := os.ReadFile(filepath.Join(dir, name))
		require.NoError(t, readErr)
		out[name] = bulkFixtureFileFact{Bytes: string(b), Perm: uint32(info.Mode().Perm())}
	}
	require.NotEmpty(t, out, "canonical day oracle must see the seeded partitions")
	return out
}

// bulkPageSnapshot is one paged read, normalized for comparison across two
// sessions: Cut (it names the session's own generation) and
// PageInfo.RetentionGeneration (each index carries its own) are excluded;
// every entry, cursor and info fact is compared.
type bulkPageSnapshot struct { // not-wire-format: private test-fixture oracle.
	Label      string
	Entries    []ChatHistoryEntry
	HasEarlier bool
	HasLater   bool
	NextBefore HistoryPosition
	NextAfter  HistoryPosition
	Info       ChatHistoryPageInfo
}

func bulkSnapshotPage(label string, p ChatHistoryPage) bulkPageSnapshot {
	info := p.PageInfo
	info.RetentionGeneration = ""
	return bulkPageSnapshot{Label: label, Entries: p.Entries, HasEarlier: p.HasEarlier, HasLater: p.HasLater, NextBefore: p.NextBefore, NextAfter: p.NextAfter, Info: info}
}

// bulkWalkPages drives the real page reader over BOTH cursor continuations:
// the latest page, a full backward walk to the oldest page, then a full
// forward walk FROM that oldest page back to the newest. It returns the
// snapshots and the forward page count. A zero forward count fails here, and
// the final forward page must equal the latest snapshot, so a walk that never
// leaves its starting page cannot pass.
func bulkWalkPages(t testing.TB, s *UnifiedStore, sid string) ([]bulkPageSnapshot, int) {
	t.Helper()
	out := make([]bulkPageSnapshot, 0, 64)
	p := historyRead(t, s, sid, historyOptions(40))
	latest := bulkSnapshotPage("latest", p)
	out = append(out, latest)
	for i := 0; p.HasEarlier; i++ {
		if i >= 64 {
			t.Fatalf("backward walk did not end: %d pages", i+1)
		}
		opts := historyOptions(40)
		opts.Before = p.NextBefore
		p = historyRead(t, s, sid, opts)
		out = append(out, bulkSnapshotPage(fmt.Sprintf("before-%02d", i+1), p))
	}
	forwardStart := len(out)
	for i := 0; p.HasLater; i++ {
		if i >= 64 {
			t.Fatalf("forward walk did not end: %d pages", i+1)
		}
		opts := historyOptions(40)
		opts.After = p.NextAfter
		p = historyRead(t, s, sid, opts)
		out = append(out, bulkSnapshotPage(fmt.Sprintf("after-%02d", i+1), p))
	}
	forward := len(out) - forwardStart
	require.Positive(t, forward, "the forward walk must traverse pages from the oldest page, not stop where it started")
	// Reached the newest page: its entries (positions included) must equal the
	// latest page's. The whole snapshots cannot be compared here by design: the
	// forward reads echo request Mode "newer" while the first read was "latest",
	// so that difference is the request shape, not page content.
	require.True(t, reflect.DeepEqual(out[len(out)-1].Entries, latest.Entries), "the forward walk must end on the newest page: its entries must equal the latest page's")
	return out, forward
}

// bulkCompareSessions is the one comparison both proofs share: canonical day
// files byte for byte, then every paged read read for read. It returns the
// differences instead of failing, so the mutant proof can show the exact
// equality failure the honest fixture must not produce.
func bulkCompareSessions(t testing.TB, honest, bulk *UnifiedStore, sid string) (canonicalDiff string, readerDiffs []string) {
	t.Helper()
	filesReal := bulkCanonicalDayFiles(t, filepath.Join(honest.BaseDir(), sid))
	filesBulk := bulkCanonicalDayFiles(t, filepath.Join(bulk.BaseDir(), sid))
	names := make([]string, 0, len(filesReal))
	for name := range filesReal {
		names = append(names, name)
	}
	for name := range filesBulk {
		if _, ok := filesReal[name]; !ok {
			canonicalDiff += fmt.Sprintf("partition %s exists only in the bulk session\n", name)
		}
	}
	for _, name := range names {
		factBulk, ok := filesBulk[name]
		if !ok {
			canonicalDiff += fmt.Sprintf("partition %s exists only in the real session\n", name)
			continue
		}
		if factBulk != filesReal[name] {
			canonicalDiff += fmt.Sprintf("partition %s bytes differ (real %d vs bulk %d bytes)\n", name, len(filesReal[name].Bytes), len(factBulk.Bytes))
		}
	}
	pagesReal, _ := bulkWalkPages(t, honest, sid)
	pagesBulk, _ := bulkWalkPages(t, bulk, sid)
	if len(pagesReal) != len(pagesBulk) {
		readerDiffs = append(readerDiffs, fmt.Sprintf("read count differs: real %d, bulk %d", len(pagesReal), len(pagesBulk)))
	}
	for i := 0; i < min(len(pagesReal), len(pagesBulk)); i++ {
		if diff := bulkPageDiff(pagesReal[i], pagesBulk[i]); diff != "" {
			readerDiffs = append(readerDiffs, fmt.Sprintf("read %s differs: %s", pagesReal[i].Label, diff))
		}
	}
	return canonicalDiff, readerDiffs
}

// bulkPageDiff decides equality by COMPLETE normalized comparison
// (reflect.DeepEqual over the whole snapshot; bulkSnapshotPage has already
// normalized away the per-session Cut and RetentionGeneration). "" is returned
// only when the snapshots are fully equal. The field list below is NOT the
// decision — it only explains a failure in words; any unequal shape it does
// not explain gets a non-empty fallback message, so no unequal pair can
// produce an empty diff.
func bulkPageDiff(a, b bulkPageSnapshot) string {
	if reflect.DeepEqual(a, b) {
		return ""
	}
	var parts []string
	if len(a.Entries) != len(b.Entries) {
		parts = append(parts, fmt.Sprintf("entries %d vs %d", len(a.Entries), len(b.Entries)))
	}
	for i := 0; i < min(len(a.Entries), len(b.Entries)); i++ {
		x, y := a.Entries[i], b.Entries[i]
		if !reflect.DeepEqual(x, y) {
			detail := fmt.Sprintf("id %q vs %q", x.Entry.ID, y.Entry.ID)
			if x.Entry.ID == y.Entry.ID {
				contentX, contentY := "<nil>", "<nil>"
				if x.Entry.Content != "" {
					contentX = strconv.Itoa(len(x.Entry.Content)) + "b"
				}
				if y.Entry.Content != "" {
					contentY = strconv.Itoa(len(y.Entry.Content)) + "b"
				}
				detail += fmt.Sprintf(" pos %q vs %q rows %d vs %d content %s vs %s", x.Position, y.Position, x.RowCount, y.RowCount, contentX, contentY)
			}
			parts = append(parts, fmt.Sprintf("entry[%d] %s", i, detail))
		}
	}
	if a.HasEarlier != b.HasEarlier {
		parts = append(parts, fmt.Sprintf("has_earlier %t vs %t", a.HasEarlier, b.HasEarlier))
	}
	if a.HasLater != b.HasLater {
		parts = append(parts, fmt.Sprintf("has_later %t vs %t", a.HasLater, b.HasLater))
	}
	if a.NextBefore != b.NextBefore {
		parts = append(parts, fmt.Sprintf("next_before %q vs %q", a.NextBefore, b.NextBefore))
	}
	if a.NextAfter != b.NextAfter {
		parts = append(parts, fmt.Sprintf("next_after %q vs %q", a.NextAfter, b.NextAfter))
	}
	if !reflect.DeepEqual(a.Info, b.Info) {
		parts = append(parts, fmt.Sprintf("page info differs: real %+v bulk %+v", a.Info, b.Info))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("unequal page results not explained by the listed fields: %d entries vs %d, real info %+v, bulk info %+v", len(a.Entries), len(b.Entries), a.Info, b.Info)
	}
	return strings.Join(parts, "; ")
}

// TestChatHistoryBulkFixture_MatchesRealWriterAt1K is the equivalence proof of
// the bulk fixture at 1,000 prefix entries plus the 200-entry common suffix
// (the allocation test's first case): identical canonical day files and day
// mark byte for byte, identical results on every paged read of the real
// reader, and a frame census recording why the .chi journal bytes themselves
// differ (one publication transaction per bounded step of at most 64 confirmed
// facts online, at most one per append; one for the whole planned set in the
// bulk build).
func TestChatHistoryBulkFixture_MatchesRealWriterAt1K(t *testing.T) {
	sid := "bulk-eq-real"
	days := bulkProofDays(1000)
	root := t.TempDir()
	realStore, bulkStore, closeStores := bulkProofStores(t, root, sid)
	defer closeStores()

	buildChatHistoryDayFixture(t, realStore, sid, days)
	buildChatHistoryBulkDayFixture(t, bulkStore, sid, days)

	canonicalDiff, readerDiffs := bulkCompareSessions(t, realStore, bulkStore, sid)
	require.Empty(t, canonicalDiff, "canonical day files and the day mark must be byte-identical at 1,000 entries")
	require.Empty(t, readerDiffs, "every paged read must return the same result on the real-writer and the bulk-built session")

	// The 1,000+200 plan is 1,200 single-row entries: 30 pages of 40, so the
	// forward continuation walk from the oldest page must run exactly 29 pages
	// on both sides (bulkWalkPages itself fails a zero-count walk).
	_, forwardReal := bulkWalkPages(t, realStore, sid)
	_, forwardBulk := bulkWalkPages(t, bulkStore, sid)
	require.Equal(t, 29, forwardReal, "forward continuations over the 30-page plan")
	require.Equal(t, 29, forwardBulk, "forward continuations over the 30-page plan")

	require.NoError(t, VerifyChatHistoryIndex(context.Background(), filepath.Join(bulkStore.BaseDir(), sid)), "the offline verifier must call the bulk-built index unchanged over the canonical bytes")

	censusReal := bulkFrameCensus(t, bulkGenerationFile(t, realStore, sid))
	censusBulk := bulkFrameCensus(t, bulkGenerationFile(t, bulkStore, sid))
	t.Logf("frame census real-writer: %d node frames, %d footers, %d bytes", censusReal.Nodes, censusReal.Admins, censusReal.Bytes)
	t.Logf("frame census bulk-built:  %d node frames, %d footers, %d bytes", censusBulk.Nodes, censusBulk.Admins, censusBulk.Bytes)
	require.GreaterOrEqual(t, censusReal.Admins, 1+(1200+63)/64, "the online path publishes at most 64 confirmed facts per step (1 empty-baseline footer plus 19 steps for 1,200 appends) into the generation file it keeps appending to")
	require.LessOrEqual(t, censusReal.Admins, 1201, "the online path publishes at most one footer per append plus the empty baseline (1,200 appends + baseline) into the generation file it keeps appending to")
	require.Equal(t, 1, censusBulk.Admins, "the bulk path publishes one footer for the whole planned set into its new generation file; the empty baseline's footer stays in the retired old generation the publish removes")
}

// TestChatHistoryBulkFixture_MutantPrefixIsDetected is the condition-3 proof:
// a bulk fixture that omits part of the prefix (every 10th prefix entry) must
// fail the same equality comparison the honest fixture passes. The test stays
// green by REQUIRING the detection; its log is the red evidence, printing the
// equality failure the mutant produces.
func TestChatHistoryBulkFixture_MutantPrefixIsDetected(t *testing.T) {
	sid := "bulk-eq-mutant"
	honestDays := bulkProofDays(120)
	mutantDays := bulkMutantDays(honestDays)
	root := t.TempDir()
	realStore, bulkStore, closeStores := bulkProofStores(t, root, sid)
	defer closeStores()

	buildChatHistoryDayFixture(t, realStore, sid, honestDays)
	buildChatHistoryBulkDayFixture(t, bulkStore, sid, mutantDays)

	canonicalDiff, readerDiffs := bulkCompareSessions(t, realStore, bulkStore, sid)
	t.Logf("mutant canonical diff: %s", firstLine(canonicalDiff, "canonical bytes identical"))
	require.NotEmpty(t, canonicalDiff, "a prefix-omitting mutant must not reproduce the canonical day files")
	require.NotEmpty(t, readerDiffs, "a prefix-omitting mutant must fail the reader equality the honest fixture passes")
	t.Logf("mutant reader diff (the equality failure the proof raises): %s", firstLine(readerDiffs[0], ""))
}

// TestChatHistoryBulkFixture_PageDiffRejectsProjectedBytesOnly pins the
// comparator hole shut (CHECK round 1, F2): two otherwise equal page
// snapshots that differ ONLY in an unlisted page-info field must be reported
// unequal by the complete comparator, and the failure message must name the
// field. Synthetic values only; the real fixture is not touched.
func TestChatHistoryBulkFixture_PageDiffRejectsProjectedBytesOnly(t *testing.T) {
	entry := ChatHistoryEntry{Position: "hp1_a", Entry: TranscriptEntry{ID: "e1", Role: "user", Content: "x"}, RowCount: 1}
	info := ChatHistoryPageInfo{Mode: "latest", Limit: 40, RowCount: 1, SourceGroupCount: 1, StopReason: "end", ProjectedBytes: 100}
	a := bulkPageSnapshot{Label: "latest", Entries: []ChatHistoryEntry{entry}, Info: info}
	differing := info
	differing.ProjectedBytes = 101
	b := bulkPageSnapshot{Label: "latest", Entries: []ChatHistoryEntry{entry}, Info: differing}
	require.False(t, reflect.DeepEqual(a, b), "the two synthetic snapshots must be unequal before the comparator runs")
	diff := bulkPageDiff(a, b)
	require.NotEmpty(t, diff, "a ProjectedBytes-only difference must be reported unequal, never an empty diff")
	require.Contains(t, diff, "ProjectedBytes", "the failure message must name the differing field")
}

// bulkProofDays mirrors the allocation test's day plan with deterministic
// timestamps: 1,100-byte prefix entries spread over the 90 days from
// 2026-01-01, plus the 200-entry identical-content common suffix on the last
// day.
func bulkProofDays(prefix int) []chatHistoryFixtureDay {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	days := make([]chatHistoryFixtureDay, 90)
	for d := range days {
		days[d].Day = base.AddDate(0, 0, d).Format("2006-01-02")
	}
	for i := 0; i < prefix; i++ {
		d := i * 90 / prefix
		days[d].Entries = append(days[d].Entries, TranscriptEntry{ID: fmt.Sprintf("prefix-%06d", i), Role: "user", Content: strings.Repeat("x", 1100), AgentID: "mia", Timestamp: base.AddDate(0, 0, d)})
	}
	for i := 0; i < 200; i++ {
		days[89].Entries = append(days[89].Entries, TranscriptEntry{ID: fmt.Sprintf("common-%03d", i), Role: "user", Content: "identical measured suffix", AgentID: "mia", Timestamp: base.AddDate(0, 0, 89)})
	}
	return days
}

// bulkMutantDays returns a copy of the plan with every 10th prefix entry
// omitted: the canonical prefix itself is smaller, so the derived index, the
// canonical bytes and every page differ.
func bulkMutantDays(days []chatHistoryFixtureDay) []chatHistoryFixtureDay {
	out := make([]chatHistoryFixtureDay, len(days))
	copy(out, days)
	for d := range out {
		kept := make([]TranscriptEntry, 0, len(out[d].Entries))
		for _, e := range out[d].Entries {
			if strings.HasPrefix(e.ID, "prefix-") {
				if n, err := strconv.Atoi(strings.TrimPrefix(e.ID, "prefix-")); err == nil && n%10 == 0 {
					continue
				}
			}
			kept = append(kept, e)
		}
		out[d].Entries = kept
	}
	return out
}

// bulkProofStores builds two independent stores holding sessions with the SAME
// explicit id, so history positions (which bind the session id) are directly
// comparable across them.
func bulkProofStores(t *testing.T, root, sid string) (realStore, bulkStore *UnifiedStore, closeFunc func()) {
	t.Helper()
	realStore, err := NewUnifiedStore(filepath.Join(root, "real", "sessions"))
	require.NoError(t, err)
	bulkStore, err = NewUnifiedStore(filepath.Join(root, "bulk", "sessions"))
	require.NoError(t, err)
	for _, s := range []*UnifiedStore{realStore, bulkStore} {
		parent, err := s.NewSession(SessionTypeChat, "webchat", "mia")
		require.NoError(t, err)
		_, err = s.CreateSessionWithID(sid, parent.ID, SessionTypeChat, "webchat", "mia")
		require.NoError(t, err)
	}
	return realStore, bulkStore, func() {
		require.NoError(t, errors.Join(realStore.Close(), bulkStore.Close()))
	}
}

// bulkGenerationFile resolves the published .chi generation FILE of one
// session (checkpoint.json's file member: online publishes reuse one file
// while the generation id advances, so the id alone does not name the file).
func bulkGenerationFile(t testing.TB, s *UnifiedStore, sid string) string {
	t.Helper()
	var cp struct {
		File string `json:"file"`
	}
	b, err := os.ReadFile(filepath.Join(s.BaseDir(), sid, ".chat-history", "checkpoint.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(b, &cp))
	require.NotEmpty(t, cp.File)
	return filepath.Join(s.BaseDir(), sid, ".chat-history", "generations", cp.File)
}

// firstLine is the log shape for captured equality failures.
func firstLine(s, fallback string) string {
	if s == "" {
		return fallback
	}
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
