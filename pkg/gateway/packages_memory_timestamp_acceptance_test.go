package gateway

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// FR-14: empty-target restore preserves the original 20-note prompt selection, including dates tied within a second.
func TestMemoryRestorePreservesTheSameTwentyNotesAndArchiveTimes(t *testing.T) {
	source := newExportMemoryServer(t)
	const name = "Timeline backup writer"
	source.seedAgent(t, specSourceID, name, "")
	room := builtInRoom(source, specSourceID)
	wantedTimes := make(map[string]time.Time, 25)
	var allMarkers, newestTwenty []string
	for i := 0; i < 25; i++ {
		// These odd-number jumps deliberately make filename order differ from clock order.
		f := exportMemoryFact{fmt.Sprintf("timeline-%02d", (i*7)%25), fmt.Sprintf("Timeline observation [%02d].\n", i)}
		seedExportMemoryNote(t, room, specSourceID, f)
		// The cutoff is after five old notes. Inside the retained group there are exact second-level ties.
		second := i
		if i >= 5 {
			second = 5 + (i-5)/2
		}
		stamp := time.Date(2026, 12, 21, 0, 0, second, 0, time.UTC)
		require.NoError(t, os.Chtimes(filepath.Join(room.MemoriesDir, f.id+".md"), stamp, stamp))
		wantedTimes[exportMemoryArchiveNote("agent", specSourceID, f)] = stamp
		marker := strings.TrimSpace(f.body)
		allMarkers = append(allMarkers, marker)
		if i >= 5 {
			newestTwenty = append(newestTwenty, marker)
		}
	}
	before := memoryPromptTimelineMarkers(memoryRestorePrompt(t, source, specSourceID, name), allMarkers)
	require.ElementsMatch(t, newestTwenty, before, "the real source prompt selects the intended twenty notes")
	archive := source.download(t, source.review(t, exportMemoryEverything()))
	manifest, _ := builtInInspectDownload(t, archive)
	times := memoryBackupTarTimes(t, archive)
	for path, stamp := range wantedTimes {
		require.Equal(t, stamp.Unix(), times[path].Unix(), "the archive entry carries the note's own timestamp: %s", path)
	}
	for path, stamp := range times {
		if _, isNote := wantedTimes[path]; !isNote {
			require.Equal(t, manifest.CreatedAt.Unix(), stamp.Unix(), "non-memory entry carries the export time: %s", path)
		}
	}
	dest, ws := emptyExportMemoryDestination(t, source)
	result := dest.restore(t, ws, archive)
	id := importedExportMemoryAgent(t, result, name)
	after := memoryPromptTimelineMarkers(memoryRestorePrompt(t, dest, id, name), allMarkers)
	require.ElementsMatch(t, newestTwenty, after, "the same exact twenty facts are used after restore")
	require.ElementsMatch(t, before, after, "the before/after sets agree independently of ties")
}

func memoryPromptTimelineMarkers(prompt string, markers []string) []string {
	var found []string
	for _, marker := range markers {
		if strings.Contains(prompt, marker) {
			found = append(found, marker)
		}
	}
	return found
}

func memoryBackupTarTimes(t *testing.T, archive []byte) map[string]time.Time {
	t.Helper()
	reader := tar.NewReader(bytes.NewReader(decompressZstd(t, archive)))
	out := map[string]time.Time{}
	for {
		h, err := reader.Next()
		if err == io.EOF {
			return out
		}
		require.NoError(t, err)
		require.NotContains(t, out, h.Name)
		out[h.Name] = h.ModTime
	}
}

// FR-19: filename orders ties, and the twenty-note cutoff does not move after restore.
func TestMemoryRestoreSelectsTheSameTwentyNotesByTimeAndFilename(t *testing.T) {
	for _, tied := range []bool{false, true} {
		name := "distinct note seconds"
		if tied {
			name = "same-second filename cutoff"
		}
		t.Run(name, func(t *testing.T) {
			source := newExportMemoryServer(t)
			const label = "Twenty-note timeline writer"
			source.seedAgent(t, specSourceID, label, "")
			room := builtInRoom(source, specSourceID)
			// These four notes straddle the cutoff. Their insertion order is neither clock nor filename order.
			cutoff := []exportMemoryFact{
				{"tie-zulu", "Cutoff observation: zulu.\n"}, {"tie-alpha", "Cutoff observation: alpha.\n"},
				{"tie-mike", "Cutoff observation: mike.\n"}, {"tie-bravo", "Cutoff observation: bravo.\n"},
			}
			stamp := time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC)
			seed := func(f exportMemoryFact, offset int) {
				seedExportMemoryNote(t, room, specSourceID, f)
				at := stamp.Add(time.Duration(offset) * time.Second)
				require.NoError(t, os.Chtimes(filepath.Join(room.MemoriesDir, f.id+".md"), at, at))
			}
			older := []exportMemoryFact{{"old-amber", "Ancient amber note.\n"}, {"old-beryl", "Ancient beryl note.\n"}, {"old-cobalt", "Ancient cobalt note.\n"}}
			for i, f := range older {
				seed(f, i)
			}
			for i, f := range cutoff {
				offset := 3 + i
				if tied {
					offset = 3
				}
				seed(f, offset)
			}
			var want []exportMemoryFact
			for i := 18; i >= 1; i-- {
				f := exportMemoryFact{fmt.Sprintf("recent-%02d", (i*7)%19), fmt.Sprintf("Recent observation [%02d].\n", i)}
				seed(f, 6+i)
				want = append(want, f)
			}
			outside := make([]exportMemoryFact, len(older), len(older)+2)
			copy(outside, older)
			outside = append(outside, cutoff[1]) // alpha misses the cutoff in both cases
			if tied {
				want = append(want, cutoff[0], cutoff[2]) // later filenames first: zulu, then mike
				outside = append(outside, cutoff[3])      // bravo sorts before mike
			} else {
				want = append(want, cutoff[3], cutoff[2]) // 6s then 5s
				outside = append(outside, cutoff[0])      // zulu is only 3s old in the fixture
			}
			assertPrompt := func(prompt string) {
				t.Helper()
				require.Len(t, want, 20)
				requireMemoryRestorePromptOrder(t, prompt, want...)
				for _, f := range outside {
					require.NotContains(t, prompt, strings.TrimSpace(f.body), "%s is outside the twenty-note cutoff", f.id)
				}
			}
			if !tied {
				assertPrompt(memoryRestorePrompt(t, source, specSourceID, label))
			}
			archive := source.download(t, source.review(t, exportMemoryEverything()))
			times := memoryBackupTarTimes(t, archive)
			for i, f := range cutoff {
				offset := 3 + i
				if tied {
					offset = 3
				}
				require.Equal(t, stamp.Add(time.Duration(offset)*time.Second).Unix(), times[exportMemoryArchiveNote("agent", specSourceID, f)].Unix(), "fixture reaches the archive with the intended cutoff times")
			}
			dest, ws := emptyExportMemoryDestination(t, source)
			id := importedExportMemoryAgent(t, dest.restore(t, ws, archive), label)
			assertPrompt(memoryRestorePrompt(t, dest, id, label))
		})
	}
}

func TestMemoryRestoreLegacyNoteUsesTheExportTimestamp(t *testing.T) {
	s := newExportMemoryServer(t)
	const name = "Legacy timestamp writer"
	archive := builtInBundle(t, 3, builtInOwnAgentElement(t, specSourceID, name),
		builtInMemoryElement(specSourceID, "Agent memory", builtInFirst, builtInSecond))
	manifest, _ := builtInInspectDownload(t, archive)
	// Legacy writers gave every tar entry the export time, not each note's own time.
	for path := range memoryBackupTarTimes(t, archive) {
		archive = memoryRestoreArchiveWithNoteTimestamp(t, archive, path, manifest.CreatedAt)
	}
	for path, stamp := range memoryBackupTarTimes(t, archive) {
		require.Equal(t, manifest.CreatedAt.Unix(), stamp.Unix(), "legacy archive entry %s", path)
	}
	ws := createWorkspaceViaAPI(t, s.api, "Legacy timestamp destination", "")
	id := importedExportMemoryAgent(t, s.restore(t, ws, archive), name)
	room := builtInRoom(s, id)
	builtInRequireNotes(t, room, builtInFirst, builtInSecond)
	for _, f := range []exportMemoryFact{builtInFirst, builtInSecond} {
		info, err := os.Stat(filepath.Join(room.MemoriesDir, f.id+".md"))
		require.NoError(t, err)
		require.Equal(t, manifest.CreatedAt.Unix(), info.ModTime().Unix(), "legacy note %s keeps the export time", f.id)
	}
}

func TestMemoryRestoreInvalidArchiveDatesUseRestoreTimeOnEmptyTarget(t *testing.T) {
	s := newExportMemoryServer(t)
	const name = "Invalid date source writer"
	memory := builtInMemoryElement(specSourceID, "Agent memory", builtInFirst, builtInSecond)
	archive := builtInBundle(t, 3, builtInOwnAgentElement(t, specSourceID, name), memory)
	dates := map[exportMemoryFact]time.Time{
		builtInFirst:  time.Date(1979, 12, 31, 0, 0, 0, 0, time.UTC),
		builtInSecond: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	for fact, date := range dates {
		archive = memoryRestoreArchiveWithNoteTimestamp(t, archive, exportMemoryArchiveNote("agent", specSourceID, fact), date)
	}
	times := memoryBackupTarTimes(t, archive)
	for fact, date := range dates {
		require.Equal(t, date.Unix(), times[exportMemoryArchiveNote("agent", specSourceID, fact)].Unix(), "the invalid date reaches the reader")
	}
	ws := createWorkspaceViaAPI(t, s.api, "Empty date destination", "")
	before := time.Now().Truncate(time.Second)
	r := s.restore(t, ws, archive)
	after := time.Now()
	id := importedExportMemoryAgent(t, r, name)
	room := builtInRoom(s, id)
	builtInRequireNotes(t, room, builtInFirst, builtInSecond)
	for fact := range dates {
		f, err := os.Stat(filepath.Join(room.MemoriesDir, fact.id+".md"))
		require.NoError(t, err)
		require.False(t, f.ModTime().Before(before), "%s is no earlier than restore", fact.id)
		require.False(t, f.ModTime().After(after), "%s is no later than restore", fact.id)
	}
}
