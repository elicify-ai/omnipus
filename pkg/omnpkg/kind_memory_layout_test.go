package omnpkg

// kind_memory_layout_test.go — interface pin of the B5 memory kind (epic
// #1094, spec-b5-memory.md D5-1, B5-04, B5-10, "The memory kind" table).
// It pins the shared path builders and name patterns that BE2 (export) and
// BE5 (import) both build on. It is not the B5 RED suite; the B5 test author
// owns that. Expected values come from the spec text, not from the code.

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMemoryKindInterfaceInfo(t *testing.T) {
	info := memoryKind{}.Info()
	require.Equal(t, KindInfo{
		Type:          "agent_memory",
		Schema:        1,
		Prefix:        "omnipus/memory/",
		MaxFileBytes:  1 << 20,
		OwnerTypes:    []string{"agent", "workspace"},
		Order:         OrderAgentMemory,
		WritePhase:    20,
		PublishPhase:  20,
		LabelOne:      "memory",
		LabelMany:     "Memory",
		IncludeOption: "memory",
		ClaimsLeftOut: []string{"agent_memory"},
	}, info)
	require.Equal(t, ".omnipus", memoryRoomDir)
}

func TestMemoryKindInterfaceLayout(t *testing.T) {
	agent := ElementRef{Type: "agent", ID: "w1"}
	ws := ElementRef{Type: "workspace", ID: "ws9"}
	require.Equal(t, "omnipus/memory/agent/w1/", memoryOwnerDir(agent))
	require.Equal(t, "omnipus/memory/workspace/ws9/carry-forward/w1.md", memoryPackagePath(ws, "carry-forward/w1.md"))
	require.Equal(t, ElementRef{Type: "agent_memory", ID: "agent:w1"}, memoryRef(agent))

	owner, rel, ok := memoryRoomPath("omnipus/memory/agent/w1/retros/2026-11-30/s1_retro.md")
	require.True(t, ok)
	require.Equal(t, agent, owner)
	require.Equal(t, "retros/2026-11-30/s1_retro.md", rel)
	for _, p := range []string{
		"omnipus/memory/agent/w1/", "omnipus/memory/agent//memories/a.md", "omnipus/memory/skill/s1/memories/a.md",
		"omnipus/agents/w1/memories/a.md", "omnipus/memory/agent",
	} {
		_, _, ok = memoryRoomPath(p)
		require.False(t, ok, p)
	}
	require.Equal(t, "n1", memoryNoteID("memories/n1.md"))
	require.Equal(t, "w1", memorySummaryAgent("carry-forward/w1.md"))
}

func TestMemoryKindInterfaceParts(t *testing.T) {
	id128 := "a" + strings.Repeat("b", 127)
	retro200 := "s" + strings.Repeat("x", 199)
	for _, tc := range []struct {
		owner, rel string
		part       memoryPart
		ok         bool
	}{
		{"agent", "memories/n.md", memoryPartNote, true},                                  // dataset row 6: ID of 1
		{"agent", "memories/" + id128 + ".md", memoryPartNote, true},                      // row 6: 128
		{"agent", "memories/" + id128 + "c.md", memoryPartNote, false},                    // row 6: 129
		{"workspace", "memories/n_1-2.md", memoryPartNote, true},                          // notes for both owners
		{"agent", "memories/-n.md", memoryPartNote, false},                                // first character
		{"agent", "memories/n.txt", memoryPartNote, false},                                // not .md
		{"agent", "retros/2026-11-30/" + retro200 + "_retro.md", memoryPartRetro, true},   // row 8: 200
		{"agent", "retros/2026-11-30/" + retro200 + "y_retro.md", memoryPartRetro, false}, // row 8: 201
		{"agent", "retros/2026-13-01/s_retro.md", 0, false},                               // not a calendar date
		{"workspace", "retros/2026-11-30/s_retro.md", 0, false},                           // retrospectives: agents only
		{"workspace", "carry-forward/w1.md", memoryPartSummary, true},                     // summaries: workspaces only
		{"agent", "carry-forward/w1.md", 0, false},
		{"workspace", "carry-forward/.md", memoryPartSummary, false},
		{"workspace", "carry-forward/CON.md", 0, false}, // SafeFileName: reserved Windows name
		{"workspace", "carry-forward/a:b.md", 0, false}, // SafeFileName: colon
		{"agent", "counters.jsonl", 0, false},           // never memory (B5-03)
		{"agent", ".index/x.md", 0, false},              // never memory
		{"agent", "memories/sub/n.md", 0, false},        // sub-folders are not memory
		{"agent", "memories/../n.md", 0, false},         // unsafe segment
	} {
		part, ok := memoryPartOf(tc.owner, tc.rel)
		require.Equal(t, tc.ok, ok, "%s %s", tc.owner, tc.rel)
		if tc.ok {
			require.Equal(t, tc.part, part, "%s %s", tc.owner, tc.rel)
		}
	}
}
