// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package audit

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// skillCallLine is one line of an audit file, spelled out here so the expected
// answers do not depend on the code that writes or reads it.
func skillCallLine(at, slug, mode, outcome string) string {
	return fmt.Sprintf(`{"timestamp":%q,"event":"skill.call","decision":"allow","agent_id":"mia","details":{"mode":%q,"outcome":%q,"shelf":"registry","slug":%q,"workspace_id":"ws-1"}}`,
		at, mode, outcome, slug) + "\n"
}

func TestLastInvokedForSkill_AcrossTheTwoAuditFiles(t *testing.T) {
	day := func(back int) string {
		return "audit-" + time.Now().UTC().AddDate(0, 0, -back).Format("2006-01-02") + ".jsonl"
	}
	const (
		t0 = "2026-02-01T08:00:00Z"
		t1 = "2026-03-01T08:00:00Z"
		t2 = "2026-03-01T09:00:00Z"
		t3 = "2026-03-02T10:00:00.123456789Z"
		t4 = "2026-03-02T11:00:00Z"
	)
	rotated := skillCallLine(t1, "alpha", "load", "loaded") +
		skillCallLine(t2, "alpha", "load", "loaded") +
		skillCallLine(t2, "only-rotated", "load", "denied")
	current := skillCallLine(t4, "only-searched", "search", "loaded") +
		skillCallLine(t3, "alpha", "load", "denied") +
		"not json\n\n" +
		`{"timestamp":"` + t4 + `","event":"tool_call","tool":"skill.call","details":{"mode":"load","slug":"alpha"}}` + "\n" +
		skillCallLine(t4, "beta", "load", "loaded") +
		skillCallLine(t3, "beta", "load", "loaded") + // older entry written later: the newest time wins
		skillCallLine(t4, "", "load", "not_found")
	tooLong := `{"event":"` + strings.Repeat("x", 4*1024*1024) + `"}` + "\n"

	for _, tc := range []struct {
		name string
		// file name to content; an empty content makes a folder, which no read can open as a file.
		files map[string]string
		want  map[string]string
	}{
		{"both files", map[string]string{day(1): rotated, "audit.jsonl": current},
			map[string]string{"alpha": t3, "beta": t4, "only-rotated": t2}},
		{"no rotated file", map[string]string{"audit.jsonl": current},
			map[string]string{"alpha": t3, "beta": t4}},
		{"no skill used", map[string]string{"audit.jsonl": skillCallLine(t4, "only-searched", "search", "loaded")},
			map[string]string{}},
		{"a second rotated file is not read", map[string]string{day(2): skillCallLine(t0, "long-ago", "load", "loaded"), day(1): rotated, "audit.jsonl": current},
			map[string]string{"alpha": t3, "beta": t4, "only-rotated": t2}},
		{"rotated file unreadable", map[string]string{day(1): "", "audit.jsonl": current},
			map[string]string{"alpha": t3, "beta": t4}},
		{"current file has a line over the limit", map[string]string{day(1): rotated, "audit.jsonl": current + tooLong},
			map[string]string{"alpha": t2, "only-rotated": t2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tc.files {
				path := filepath.Join(dir, name)
				if content == "" {
					require.NoError(t, os.Mkdir(path, 0o700))
					continue
				}
				require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
			}
			// Not NewLogger: opening a log repairs the file it finds.
			lg := &Logger{dir: dir}
			for _, slug := range []string{"alpha", "beta", "only-rotated", "only-searched", "long-ago", "never", ""} {
				got, found := lg.LastInvokedForSkill(slug)
				want, wantFound := tc.want[slug]
				require.Equal(t, wantFound, found, "slug %q", slug)
				if wantFound {
					require.Equal(t, want, got.Format(time.RFC3339Nano), "slug %q", slug)
				}
			}
		})
	}
}
