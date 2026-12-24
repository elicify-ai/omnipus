package tools

// task_refusal_frontend_tie_test.go — cross-check guard (Sonnet CHECK OPEN
// item on 85e5183d8, final-85e5183d8/CHECK-REPORT-85e5183d8.md; lead brief
// 6 Dec 03:25Z): nothing tied the Go refusal constant
// foreignScheduledCreateRefusalText to the copies of that sentence in the
// frontend fixtures (TaskToolUI.live-wiring.test.tsx,
// TaskToolUI.replay.test.tsx). If the Go text changed, those fixtures stayed
// green on a stale copy. This test ties BOTH sides to the ruled sentence.
//
// ORACLE (never the implementation): the re-pinned wording
// (REAIM-2084-refusal.md:7; the ruling allows house-voice tuning), from the
// CA ruling's 23:45Z addendum, option B — drop the who-may-schedule clause:
//
//	"A task for another workspace can't have a schedule. Nothing was created."
//
// Unit under test: the constant symbol itself (compile-time tie: a rename
// breaks the build — loud, never silent) and the two fixture files on disk.
//
// Mutations this suite must die under (proven in gate-xchk + gate-anchor1):
// changing one word of the Go constant (mutant A — the constant no longer
// equals the re-pinned wording); changing one word of EITHER frontend copy
// (mutant B — that file no longer carries it); CHECK M1, a survivor of the
// first draft — the fixture VALUE replaced while the ruled sentence survives
// in a trailing comment — killed by anchoring the match to the
// FOREIGN_REFUSAL declaration: the sentence must be the declared VALUE, not
// anywhere in the file. The comparison runs through the re-pinned wording —
// never file-to-file without it.
//
// GREEN by design at the head it ships on; its failability is proven by the
// two one-word mutants, not by a RED at head.

import (
	"os"
	"path/filepath"
	"regexp"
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

	// 2. Each frontend fixture DECLARES FOREIGN_REFUSAL with the re-pinned
	// sentence as its VALUE. Anchored to the declaration (CHECK M1, a
	// survivor of the first draft): a whole-file Contains let a mutated value
	// pass because the ruled sentence survived in a trailing comment — a
	// comment-only copy, an unused copy or a moved sentence must fail. TS
	// single-quote style escapes the apostrophe (can\'); normalize that
	// representation first so the oracle stays byte-exact in Go.
	declRe := regexp.MustCompile(`FOREIGN_REFUSAL\s*=\s*['"]` + regexp.QuoteMeta(ruled) + `['"]`)
	_, thisFile, _, callerOK := runtime.Caller(0)
	require.True(t, callerOK, "runtime.Caller must locate this test file to find the frontend fixtures")
	root := filepath.Dir(filepath.Dir(filepath.Dir(thisFile))) // pkg/tools -> pkg -> repo root
	for _, rel := range []string{
		"src/components/chat/tools/TaskToolUI.live-wiring.test.tsx",
		"src/components/chat/tools/TaskToolUI.replay.test.tsx",
	} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		require.NoError(t, err, "read fixture %s — the frontend fixtures must exist at their repo paths for this tie to hold", rel)
		content := strings.ReplaceAll(string(raw), `\'`, "'")
		assert.Regexp(t, declRe, content,
			"the frontend fixture %s must declare FOREIGN_REFUSAL with the re-pinned sentence as its VALUE — a mutated value with the sentence kept in a comment, a comment-only copy or an unused copy must fail (Sonnet CHECK M1)", rel)
	}
}
