package session

// Failing tests for the isolation update journal line (#1979, spec
// delegation-isolated-workspace-spec.md FR-038): "The removal marker and the
// check result are written after the final record as a separate isolation
// update line of the same run generation (like the final delivery update);
// the final record itself is never written again."
//
// The line kind does not exist yet, so these tests write the envelope line
// at the journal-file level, in the same shape the final_delivery_update and
// helper_event_repair envelopes use on disk (kind / session_id / generation /
// payload), and read the state back through the store's public API. The
// oracle is the spec sentence plus FR-014 (a recorded value is retained
// across later continuations), never the current decoder behaviour:
//
//   - the terminal record of the generation stays the session's tail record,
//     with its final-delivery commit identity and delivery state untouched;
//   - the line survives retired-payload compaction and later generations;
//   - a torn trailing line is ignored safely (the existing crash-window
//     tolerance must hold for the new kind too);
//   - the decoder must never present the new kind as a lifecycle record —
//     a zero-value record at the tail would shadow the committed final.
//
// The payload values here are opaque fixed literals; the oracles assert
// state preservation and line durability, not the value domain.

import (
	"os"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// isoupd1979Payload is the isolation update payload: the removal marker and
// the check result of the ended run generation (FR-038). Test-local mirror of
// the on-disk envelope shape; no production symbol is referenced.
type isoupd1979Payload struct {
	Marker      string `json:"marker"`
	CheckResult string `json:"check_result"`
}

// isoupd1979Envelope is the isolation update journal line in the same disk
// shape as the other journal envelopes (kind discriminator, session id,
// generation, payload).
type isoupd1979Envelope struct {
	Kind       string            `json:"kind"`
	SessionID  string            `json:"session_id"`
	Generation int               `json:"generation"`
	Payload    isoupd1979Payload `json:"payload"`
}

const (
	isoupd1979Kind        = "isolation_update"
	isoupd1979MarkerValue = "copy-removed"
	isoupd1979CheckValue  = "clean"
)

func isoupd1979Append(t *testing.T, s *LifecycleStore, sessionID string, generation int) {
	t.Helper()
	mu := s.Lock(sessionID)
	mu.Lock()
	defer mu.Unlock()
	env := isoupd1979Envelope{
		Kind:       isoupd1979Kind,
		SessionID:  sessionID,
		Generation: generation,
		Payload:    isoupd1979Payload{Marker: isoupd1979MarkerValue, CheckResult: isoupd1979CheckValue},
	}
	if err := fileutil.AppendJSONL(s.path(sessionID), env); err != nil {
		t.Fatalf("append isolation update line: %v", err)
	}
}

// isoupd1979AppendTorn appends a torn (unterminated) isolation update line —
// the crash-window bytes a killed writer can leave at the end of the journal.
func isoupd1979AppendTorn(t *testing.T, s *LifecycleStore, sessionID string) {
	t.Helper()
	mu := s.Lock(sessionID)
	mu.Lock()
	defer mu.Unlock()
	f, err := os.OpenFile(s.path(sessionID), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("open journal for torn line: %v", err)
	}
	defer f.Close()
	torn := `{"kind":"` + isoupd1979Kind + `","session_id":"` + sessionID + `","gener`
	if _, err := f.WriteString(torn); err != nil {
		t.Fatalf("write torn line: %v", err)
	}
}

func isoupd1979RawJournal(t *testing.T, s *LifecycleStore, sessionID string) string {
	t.Helper()
	raw, err := os.ReadFile(s.path(sessionID))
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	return string(raw)
}

func isoupd1979CountLines(raw, kind string) int {
	return strings.Count(raw, `"kind":"`+kind+`"`)
}

// isoupd1979SeedFinal commits a terminal record with a final-delivery tuple
// and advances it to the fully delivered state (revision 1).
func isoupd1979SeedFinal(t *testing.T, s *LifecycleStore, sessionID string) FinalDeliveryCommit {
	t.Helper()
	commit := seedTerminalFinal(t, s, sessionID, 1, LifecycleCompleted, "qa-isoupd-parent", "omnipus-isoupd-payload", "sha256-isoupd")
	mustAdvance(t, s, sessionID, 1, commit.CommitID, 0, FinalDeliveryProgress{InboxAppended: true, FramesPersisted: true, WakeRecorded: true})
	return commit
}

// isoupd1979RequireDeliveredFinal asserts the spec's terminal-state oracle:
// the generation's record is still the completed tail with its commit
// identity, and its joined delivery state is still fully delivered at
// revision 1 (a delivered result stays delivered, revision unchanged).
func isoupd1979RequireDeliveredFinal(t *testing.T, s *LifecycleStore, sessionID string, commit FinalDeliveryCommit) {
	t.Helper()
	tail, err := s.Load(sessionID)
	if err != nil {
		t.Fatalf("Load with the isolation line present: %v", err)
	}
	if tail.State != LifecycleCompleted || tail.Generation != 1 {
		t.Fatalf("tail = %s g%d, want completed g1 (the isolation update line became session state)", tail.State, tail.Generation)
	}
	if tail.FinalDelivery == nil || tail.FinalDelivery.MessageID != commit.MessageID || tail.FinalDelivery.PayloadHash != commit.PayloadHash {
		t.Fatalf("tail lost the commit identity: %+v", tail.FinalDelivery)
	}
	progress, revision, retired, err := s.FinalDeliveryState(sessionID, 1, commit.CommitID)
	if err != nil {
		t.Fatalf("FinalDeliveryState with the isolation line present: %v", err)
	}
	want := FinalDeliveryProgress{InboxAppended: true, FramesPersisted: true, WakeRecorded: true}
	if progress != want {
		t.Fatalf("delivery progress = %+v, want %+v (a delivered result stopped being delivered)", progress, want)
	}
	if revision != 1 {
		t.Fatalf("delivery revision = %d, want 1 (the isolation line moved the delivery revision)", revision)
	}
	if retired {
		t.Fatalf("delivery retired = true, want false")
	}
}

// The isolation update line is written after the committed final of the same
// generation. The record must stay the session's state: still terminal, its
// commit identity and delivered delivery state untouched, and no phantom
// record anywhere (FR-038: the final record itself is never written again —
// and the line must not shadow it either).
func TestIsolationUpdateLine1979_FinalRecordStaysTheSessionState(t *testing.T) {
	s := newTestLifecycleStore(t)
	sid := "qa-isoupd-a"
	commit := isoupd1979SeedFinal(t, s, sid)

	isoupd1979Append(t, s, sid, 1)

	isoupd1979RequireDeliveredFinal(t, s, sid, commit)

	all, err := s.List(LifecycleFilter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(all) != 1 || all[0].State != LifecycleCompleted || all[0].Generation != 1 {
		t.Fatalf("List = %+v, want exactly the one completed g1 record", all)
	}
	nonTerminal, err := s.List(LifecycleFilter{NonTerminalOnly: true})
	if err != nil {
		t.Fatalf("List NonTerminalOnly: %v", err)
	}
	if len(nonTerminal) != 0 {
		t.Fatalf("the isolation update line produced a phantom non-terminal record: %+v", nonTerminal)
	}
}

// Retired-payload compaction rewrites the journal to drop one retired final's
// payload bytes. The isolation update line of that generation is neither the
// payload nor a pre-retirement envelope: the rewrite must keep it (FR-038 —
// the removal marker and the check result stay after the final record).
func TestIsolationUpdateLine1979_RetiredPayloadCompactionKeepsTheLine(t *testing.T) {
	s := newTestLifecycleStore(t)
	sid := "qa-isoupd-b"
	commit := isoupd1979SeedFinal(t, s, sid)

	isoupd1979Append(t, s, sid, 1)
	mustRetire(t, s, sid, 1, commit.CommitID, 1)

	raw := isoupd1979RawJournal(t, s, sid)
	if got := isoupd1979CountLines(raw, isoupd1979Kind); got != 1 {
		t.Fatalf("journal carries %d isolation update lines after compaction, want exactly 1", got)
	}
	if !strings.Contains(raw, `"marker":"`+isoupd1979MarkerValue+`"`) || !strings.Contains(raw, `"check_result":"`+isoupd1979CheckValue+`"`) {
		t.Fatalf("compaction lost the isolation update payload: %s", raw)
	}
}

// A torn trailing line is the crash-window tolerance: a killed writer leaves
// unterminated bytes at the end of the journal. The earlier committed state
// must read back unchanged — the tolerance must hold for the isolation
// update kind too, whatever decoder knows it later.
func TestIsolationUpdateLine1979_TornTrailingLineIsIgnoredSafely(t *testing.T) {
	s := newTestLifecycleStore(t)
	sid := "qa-isoupd-c"
	commit := isoupd1979SeedFinal(t, s, sid)

	isoupd1979AppendTorn(t, s, sid)

	isoupd1979RequireDeliveredFinal(t, s, sid, commit)
}

// Writing the same isolation update line twice must change nothing: the
// generation's record and delivery state read back exactly as before, and no
// record is minted from the repetition. (The writer-level single-line
// guarantee is the writer's own contract; this pins the state-level effect at
// the journal.)
func TestIsolationUpdateLine1979_RepeatedIdenticalLineChangesNothing(t *testing.T) {
	s := newTestLifecycleStore(t)
	sid := "qa-isoupd-d"
	commit := isoupd1979SeedFinal(t, s, sid)

	isoupd1979Append(t, s, sid, 1)
	isoupd1979Append(t, s, sid, 1)

	isoupd1979RequireDeliveredFinal(t, s, sid, commit)
	all, err := s.List(LifecycleFilter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(all) != 1 || all[0].State != LifecycleCompleted {
		t.Fatalf("List = %+v, want exactly the one completed record after the repeat", all)
	}
	nonTerminal, err := s.List(LifecycleFilter{NonTerminalOnly: true})
	if err != nil {
		t.Fatalf("List NonTerminalOnly: %v", err)
	}
	if len(nonTerminal) != 0 {
		t.Fatalf("repeated isolation update lines produced phantom non-terminal records: %+v", nonTerminal)
	}
	if got := isoupd1979CountLines(isoupd1979RawJournal(t, s, sid), isoupd1979Kind); got != 2 {
		t.Fatalf("journal carries %d isolation update lines, want 2 (both appends are durable)", got)
	}
}

// FR-014: a recorded value is retained across later continuations. A newer
// generation resumed after the isolation update line must neither rewrite the
// line nor disturb the earlier generation's final state, and the line must
// keep its exact payload.
func TestIsolationUpdateLine1979_LaterGenerationKeepsTheLine(t *testing.T) {
	s := newTestLifecycleStore(t)
	sid := "qa-isoupd-e"
	commit := isoupd1979SeedFinal(t, s, sid)

	isoupd1979Append(t, s, sid, 1)
	seedNextGeneration(t, s, sid, 2, "qa-isoupd-parent")

	tail, err := s.Load(sid)
	if err != nil {
		t.Fatalf("Load after the newer generation: %v", err)
	}
	if tail.State != LifecycleRunning || tail.Generation != 2 {
		t.Fatalf("tail = %s g%d after the resume, want running g2", tail.State, tail.Generation)
	}
	progress, revision, retired, err := s.FinalDeliveryState(sid, 1, commit.CommitID)
	if err != nil {
		t.Fatalf("FinalDeliveryState of the earlier generation after the resume: %v", err)
	}
	want := FinalDeliveryProgress{InboxAppended: true, FramesPersisted: true, WakeRecorded: true}
	if progress != want || revision != 1 || retired {
		t.Fatalf("earlier generation delivery = %+v rev %d retired %v, want %+v rev 1 false", progress, revision, retired, want)
	}
	raw := isoupd1979RawJournal(t, s, sid)
	if got := isoupd1979CountLines(raw, isoupd1979Kind); got != 1 {
		t.Fatalf("journal carries %d isolation update lines after the newer generation, want exactly 1", got)
	}
	if !strings.Contains(raw, `"marker":"`+isoupd1979MarkerValue+`"`) || !strings.Contains(raw, `"check_result":"`+isoupd1979CheckValue+`"`) {
		t.Fatalf("the newer generation disturbed the isolation update payload: %s", raw)
	}
}

// A line naming a different generation must change nothing for the
// generation that actually holds the committed final: its record stays the
// terminal tail with its identity and delivery state, and no phantom record
// appears (FR-038: the line belongs to one run generation).
func TestIsolationUpdateLine1979_OtherGenerationLineChangesNothing(t *testing.T) {
	s := newTestLifecycleStore(t)
	sid := "qa-isoupd-f"
	commit := isoupd1979SeedFinal(t, s, sid)

	isoupd1979Append(t, s, sid, 2)

	isoupd1979RequireDeliveredFinal(t, s, sid, commit)
	all, err := s.List(LifecycleFilter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(all) != 1 || all[0].State != LifecycleCompleted || all[0].Generation != 1 {
		t.Fatalf("List = %+v, want exactly the one completed g1 record (a foreign-generation line produced state)", all)
	}
	nonTerminal, err := s.List(LifecycleFilter{NonTerminalOnly: true})
	if err != nil {
		t.Fatalf("List NonTerminalOnly: %v", err)
	}
	if len(nonTerminal) != 0 {
		t.Fatalf("a foreign-generation isolation line produced a phantom non-terminal record: %+v", nonTerminal)
	}
}
