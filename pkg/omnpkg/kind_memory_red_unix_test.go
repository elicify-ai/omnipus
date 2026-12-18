//go:build linux || darwin

package omnpkg

// kind_memory_red_unix_test.go — the B5 export-side seam tests (epic #1094,
// slice B5; spec-b5-memory.md B5-02, B5-25, DB5-1 rows 16–18, 22–23, scenarios
// B5-S-06, B5-S-07 and B5-S-31). The no-follow leaf open lives in
// stable_open_unix.go (linux || darwin) and carries the injection hook
// SetBeforeLeafOpenForTest, so the mid-copy and swap faults are deterministic
// only on these platforms.

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

// b5Hook installs a leaf-open hook that runs fn for room-relative name rel,
// once per open attempt (counted per hook), and restores the previous state at
// cleanup.
func b5Hook(t *testing.T, rel string, fn func(call int)) func() int {
	t.Helper()
	calls := 0
	restore := SetBeforeLeafOpenForTest(func(name string) {
		if name != rel {
			return
		}
		calls++
		fn(calls)
	})
	t.Cleanup(restore)
	return func() int { return calls }
}

// DB5-1 row 18 / B5-25 / B5-S-07: a file that changes during its copy is
// re-read once and the second copy travels; a second change refuses the export
// with memory_not_exportable / changed_while_reading.
func TestB5CollectFileChangeDuringCopy(t *testing.T) {
	k := memoryKind{}

	t.Run("changes once: the second copy travels", func(t *testing.T) {
		h := newB5Host(t)
		h.b5Agent(t, "w1", "Writer")
		room := b5AgentRoom(t, h.homeDirs["w1"])
		rel := "memories/N1.md"
		path := filepath.Join(room, "memories", "N1.md")
		b5WriteFile(t, room, rel, b5Note("N1", "One", "w1", "s1", "first copy"))
		b5WriteFile(t, room, "memories/N2.md", b5Note("N2", "Two", "w1", "s2", "second note"))
		calls := b5Hook(t, rel, func(call int) {
			if call == 1 {
				require.NoError(t, os.WriteFile(path, []byte(b5Note("N1", "One", "w1", "s1", "second copy is longer")), 0o644), "fault setup: replace the source on the first attempt")
			}
		})

		kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
		require.NoError(t, err, "B5-25: one change re-reads once")
		require.Len(t, kc.Elements, 1)
		require.Len(t, kc.Elements[0].Files, 2)
		require.Equal(t, 2, calls(), "B5-25: the first before-open change forced exactly one retry")
		prefix := memoryOwnerDir(ElementRef{Type: ElementTypeAgent, ID: "w1"})
		paths := make([]string, 0, 2)
		matched := 0
		for _, f := range kc.Elements[0].Files {
			paths = append(paths, f.Path)
			if f.Path == prefix+rel {
				matched++
				r, err := f.Open()
				require.NoError(t, err)
				raw, err := io.ReadAll(r)
				require.NoError(t, err)
				require.NoError(t, r.Close())
				require.Equal(t, b5Note("N1", "One", "w1", "s1", "second copy is longer"), string(raw),
					"B5-25: exact replacement bytes, no stale first copy")
			}
		}
		require.Equal(t, 1, matched, "B5-25: the target path is captured exactly once; an absent N1 cannot bypass the check")
		require.ElementsMatch(t, []string{prefix + rel, prefix + "memories/N2.md"}, paths)
	})

	t.Run("changes twice: the export refuses", func(t *testing.T) {
		h := newB5Host(t)
		h.b5Agent(t, "w1", "Writer")
		room := b5AgentRoom(t, h.homeDirs["w1"])
		rel := "memories/N1.md"
		path := filepath.Join(room, "memories", "N1.md")
		b5WriteFile(t, room, rel, b5Note("N1", "One", "w1", "s1", "first copy"))
		calls := b5Hook(t, rel, func(call int) {
			require.NoError(t, os.WriteFile(path, []byte(b5Note("N1", "One", "w1", "s1", "changed again "+strings.Repeat("x", call))), 0o644), "fault setup: change each open attempt")
		})

		_, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
		require.Error(t, err, "B5-25: a second change refuses the export")
		require.Equal(t, CodeMemoryNotExportable, CodeOf(err), "B5-25, got %v", err)
		require.Equal(t, 2, calls(), "B5-25: both changing attempts actually reached the hook")
		var pe *PackageError
		require.ErrorAs(t, err, &pe)
		require.Equal(t, MemoryReasonChangedWhileReading, pe.Detail["reason"], "details.reason")
		require.Equal(t, "memories/N1.md", pe.Detail["file"], "details.file is room-relative")
		require.Equal(t, "agent:w1", pe.Detail["owner"], "details.owner is the owner ref")
	})
}

// DB5-1 row 18 (removed after listing) / B5-25: a file that disappears between
// listing and opening is treated as never there — not listed, not an error.
func TestB5CollectFileVanishedAfterListingIsNotListed(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)
	h.b5Agent(t, "w1", "Writer")
	room := b5AgentRoom(t, h.homeDirs["w1"])
	rel := "memories/gone.md"
	b5WriteFile(t, room, rel, b5Note("gone", "Gone", "w1", "s1", "vanishing"))
	b5WriteFile(t, room, "memories/stays.md", b5Note("stays", "Stays", "w1", "s2", "stable"))
	calls := b5Hook(t, rel, func(call int) {
		require.NoError(t, os.Remove(filepath.Join(room, "memories", "gone.md")), "fault setup: remove the listed note")
	})

	kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
	require.NoError(t, err, "B5-25: a vanished candidate is never there, not a failure")
	require.Equal(t, 1, calls(), "the disappearance hook was reached")
	require.Len(t, kc.Elements, 1)
	require.Len(t, kc.Elements[0].Files, 1, "only the stable note travels")
	require.Contains(t, kc.Elements[0].Files[0].Path, "memories/stays.md")
	require.Empty(t, kc.LeftOut, "B5-25: the vanished file is not listed")
}

// DB5-1 rows 16 and 23 / B5-S-31: a leaf swapped to a link after its check is
// refused by the shared helper (ELOOP), listed unreadable, and its target —
// in-room counters.jsonl or a file outside the room — is never opened.
func TestB5CollectLeafSwappedToLinkIsRefused(t *testing.T) {
	k := memoryKind{}

	t.Run("swapped to counters.jsonl in the same room", func(t *testing.T) {
		h := newB5Host(t)
		h.b5Agent(t, "w1", "Writer")
		room := b5AgentRoom(t, h.homeDirs["w1"])
		rel := "memories/swap.md"
		path := filepath.Join(room, "memories", "swap.md")
		b5WriteFile(t, room, rel, b5Note("swap", "Swap", "w1", "s1", "content"))
		b5WriteFile(t, room, "memories/good.md", b5Note("good", "Good", "w1", "s2", "stable"))
		b5WriteFile(t, room, "counters.jsonl", "CANARY_COUNTERS")
		calls := b5Hook(t, rel, func(call int) {
			require.NoError(t, os.Remove(path), "fault setup: remove the checked leaf")
			require.NoError(t, os.Symlink(filepath.Join(room, "counters.jsonl"), path), "fault setup: swap to prohibited in-room target")
		})

		kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
		require.NoError(t, err, "B5-04: the refusal is a listed rejection, not an export failure")
		require.Equal(t, 1, calls(), "the in-room link swap actually occurred")
		lo := b5LeftOutOf(t, kc, "unreadable")
		require.Equal(t, []string{"memories/swap.md"}, lo.Items,
			"B5-02: a leaf swapped to any link is listed unreadable (a link seen at Lstat is link)")
		require.Equal(t, "agent_memory:agent:w1", lo.Ref)
		require.NotContains(t, b5CaptureBytes(t, kc.Elements[0]), "CANARY_COUNTERS",
			"B5-02/S-31: the prohibited in-room file is never opened")
	})

	t.Run("swapped to a file outside the room", func(t *testing.T) {
		h := newB5Host(t)
		h.b5Agent(t, "w1", "Writer")
		room := b5AgentRoom(t, h.homeDirs["w1"])
		rel := "memories/swap.md"
		path := filepath.Join(room, "memories", "swap.md")
		b5WriteFile(t, room, rel, b5Note("swap", "Swap", "w1", "s1", "content"))
		b5WriteFile(t, room, "memories/good.md", b5Note("good", "Good", "w1", "s2", "stable"))
		outside := filepath.Join(h.home, "credentials.json")
		require.NoError(t, os.WriteFile(outside, []byte("CANARY_CRED_VAULT"), 0o600))
		calls := b5Hook(t, rel, func(call int) {
			require.NoError(t, os.Remove(path), "fault setup: remove the checked leaf")
			require.NoError(t, os.Symlink(outside, path), "fault setup: swap to outside target")
		})

		kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
		require.NoError(t, err)
		require.Equal(t, 1, calls(), "the outside link swap actually occurred")
		b5LeftOutOf(t, kc, "unreadable")
		require.NotContains(t, b5CaptureBytes(t, kc.Elements[0]), "CANARY_CRED_VAULT",
			"B5-02: no file outside the memory room is opened")
	})
}

// DB5-1 row 17 (static form) / B5-S-06: a FIFO is listed special_file and the
// export does not hang (the leaf open is O_NONBLOCK and the pre-open check
// refuses a non-regular file before reading).
func TestB5CollectFifoListedSpecialFile(t *testing.T) {
	k := memoryKind{}
	h := newB5Host(t)
	h.b5Agent(t, "w1", "Writer")
	room := b5AgentRoom(t, h.homeDirs["w1"])
	b5WriteFile(t, room, "memories/good.md", b5Note("good", "Good", "w1", "s1", "stable"))
	require.NoError(t, syscall.Mkfifo(filepath.Join(room, "memories", "x.md"), 0o644))

	kc, err := k.Collect(context.Background(), h, []ElementRef{memoryRef(ElementRef{Type: ElementTypeAgent, ID: "w1"})})
	require.NoError(t, err, "B5-04: a special file never blocks the export")
	lo := b5LeftOutOf(t, kc, "special_file")
	require.Equal(t, []string{"memories/x.md"}, lo.Items)
	require.Len(t, kc.Elements[0].Files, 1, "only the regular note travels")
}
