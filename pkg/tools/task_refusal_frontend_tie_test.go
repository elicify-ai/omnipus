package tools

// task_refusal_frontend_tie_test.go — cross-check guard (Sonnet CHECK OPEN
// item on 85e5183d8, final-85e5183d8/CHECK-REPORT-85e5183d8.md; lead brief
// 6 Dec 03:25Z): nothing tied the Go refusal constant
// foreignScheduledCreateRefusalText to the copies of that sentence in the
// frontend fixtures (TaskToolUI.live-wiring.test.tsx,
// TaskToolUI.replay.test.tsx). If the Go text changed, those fixtures stayed
// green on a stale copy. This test ties BOTH sides to the ruled sentence.
//
// ORACLE (never the implementation): the CA ruling's 23:45Z addendum,
// option B — drop the who-may-schedule clause — byte-exact as implemented
// and re-pinned (REAIM-2084-refusal.md):
//
//	"A task for another workspace can't have a schedule. Nothing was created."
//
// Unit under test: the constant symbol itself (compile-time tie: a rename
// breaks the build — loud, never silent) and the two fixture files on disk.
//
// Mutations this suite must die under (proven in gate-xchk): changing one
// word of the Go constant (mutant A — the constant no longer equals the
// ruling); changing one word of EITHER frontend copy (mutant B — that file
// no longer carries the ruled sentence). The comparison runs through the
// ruled sentence — never file-to-file without it.
//
// GREEN by design at the head it ships on; its failability is proven by the
// two one-word mutants, not by a RED at head.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestForeignRefusalSentence_TiedToFrontendFixtures(t *testing.T) {
	// ORACLE: the ruled sentence (option B), byte-exact.
	ruled := "A task for another workspace can't have a schedule. Nothing was created."

	// 1. The Go constant IS the ruled sentence. This is the product's voice:
	// editing the constant without a ruling fails here first.
	assert.Equal(t, ruled, foreignScheduledCreateRefusalText,
		"foreignScheduledCreateRefusalText must stay byte-exact to the CA ruling (2026-12-05, 23:45Z addendum, option B) — changing the product's refusal sentence without re-pinning this test and the frontend fixtures breaks the tie")

	// 2. Each frontend fixture carries the same sentence. TS single-quote
	// style escapes the apostrophe (can\'t); normalize that representation
	// before the byte-exact match so the oracle stays byte-exact in Go.
	_, thisFile, _, _ := runtime.Caller(0)
	root := filepath.Dir(filepath.Dir(filepath.Dir(thisFile))) // pkg/tools -> pkg -> repo root
	for _, rel := range []string{
		"src/components/chat/tools/TaskToolUI.live-wiring.test.tsx",
		"src/components/chat/tools/TaskToolUI.replay.test.tsx",
	} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		require.NoError(t, err, "read fixture %s — the frontend fixtures must exist at their repo paths for this tie to hold", rel)
		content := strings.ReplaceAll(string(raw), `\'`, "'")
		assert.Contains(t, content, ruled,
			"the frontend fixture %s must carry the ruled refusal sentence byte-exact — a stale copy stays green while the product says something else (Sonnet CHECK OPEN, 85e5183d8)", rel)
	}
}
