package memrooms

// Epic #1094, B5-19/B5-T11, CA ruling 127 and its addendum B: sanitizing
// the existing parser's warning must not change its returned MemoryFile/errors.
// Expected results below are fixed fixtures from the memory-file format and the
// spec's malformed-confidence default, not values copied from a parser run.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

func b5LegacyLogCapture(t *testing.T, value string, parseErr error) string {
	t.Helper()
	control := filepath.Join(t.TempDir(), "control.log")
	capture := filepath.Join(t.TempDir(), "parser.log")
	oldLevel := logger.GetLevel()
	logger.SetLevel(logger.DEBUG)
	t.Cleanup(func() { logger.DisableFileLogging(); logger.SetLevel(oldLevel) })
	require.NoError(t, logger.EnableFileLogging(control))
	logger.WarnCF("b5-positive-control", "test instrument", map[string]any{"value": value, "error": parseErr})
	raw, err := os.ReadFile(control)
	require.NoError(t, err)
	require.Contains(t, string(raw), value, "the real sink can expose a raw value")
	var fields map[string]any
	require.NoError(t, json.Unmarshal(raw, &fields))
	require.Equal(t, parseErr.Error(), fields["error"], "the same sink can expose a raw parse error, including quotes")
	logger.DisableFileLogging()
	require.NoError(t, logger.EnableFileLogging(capture))
	return capture
}

func TestB5LegacyParserLogOnlyKeyAndReason(t *testing.T) {
	const canary = "CANARY_CONF_SECRET_1094_AUTHOR_M"
	var ignored float64
	_, scanErr := fmt.Sscanf(canary, "%f", &ignored)
	require.Error(t, scanErr, "positive control obtains a real malformed-number diagnostic")
	capture := b5LegacyLogCapture(t, canary, scanErr)
	got, err := parseMemoryFile("---\nid: n1\nconfidence: " + canary + "\n---\nbody")
	require.NoError(t, err, "B5-04/B5-19: malformed confidence still parses")
	require.Equal(t, MemoryFile{Frontmatter: MemoryFrontmatter{ID: "n1", Confidence: 0}, Body: "body"}, got)
	raw, err := os.ReadFile(capture)
	require.NoError(t, err)
	require.NotContains(t, string(raw), canary, "B5-19: no value anywhere in the warning")
	require.NotContains(t, string(raw), scanErr.Error(), "B5-19: no raw error text anywhere in the warning")
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	require.Len(t, lines, 1, "sanitizing must not silently suppress the old parser's warning")
	var event map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &event))
	require.Equal(t, "warn", event["level"])
	require.Equal(t, "memrooms", event["component"])
	message, ok := event["message"].(string)
	require.True(t, ok)
	require.NotContains(t, message, canary)
	require.NotContains(t, message, scanErr.Error(), "decoded message cannot hide an escaped error")
	business := map[string]any{}
	for key, value := range event {
		switch key {
		case "time", "caller", "level", "component", "message": // logger's standard envelope
		default:
			business[key] = value
		}
	}
	require.Equal(t, map[string]any{"key": "confidence", "reason": "not_a_number"}, business,
		"ruling 127 addendum B: exactly key and reason, never value/error or another content carrier")
}

func TestB5LegacyParserResultsUnchanged(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want MemoryFile
	}{
		{
			name: "full frontmatter, tags, unknown key and exact body",
			raw:  "---\nid: n1\ntitle: A title\ntype: decision\ntags:\n  - infra\n  - \"two words\"\nconfidence: 0.75\nstatus: active\nsupersedes: old-note\nauthor: writer\nborn_in: session-one\nunknown: keep-format-compatible\n---\n\nBody [[n2]]\n",
			want: MemoryFile{Frontmatter: MemoryFrontmatter{ID: "n1", Title: "A title", Type: MemoryTypeDecision,
				Tags: []string{"infra", "two words"}, Confidence: 0.75, Status: MemoryStatusActive,
				Supersedes: "old-note", Author: "writer", BornIn: "session-one"}, Body: "Body [[n2]]\n"},
		},
		{
			name: "malformed confidence defaults to zero without changing other fields",
			raw:  "---\nid: n2\ntitle: Another title\ntype: fact\ntags: []\nconfidence: CANARY_CONF_UNCHANGED\nstatus: archived\nsupersedes: \"\"\nauthor: writer\nborn_in: session-two\n---\n\nNo final newline",
			want: MemoryFile{Frontmatter: MemoryFrontmatter{ID: "n2", Title: "Another title", Type: MemoryTypeFact,
				Tags: []string{}, Confidence: 0, Status: MemoryStatusArchived, Author: "writer", BornIn: "session-two"}, Body: "No final newline"},
		},
		{
			name: "missing fields remain their zero values",
			raw:  "---\nid: n3\n---\nminimal body",
			want: MemoryFile{Frontmatter: MemoryFrontmatter{ID: "n3"}, Body: "minimal body"},
		},
		{
			name: "closing fence at EOF",
			raw:  "---\nid: n4\nconfidence: 0\n---",
			want: MemoryFile{Frontmatter: MemoryFrontmatter{ID: "n4", Confidence: 0}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parseMemoryFile(c.raw)
			require.NoError(t, err)
			require.Equal(t, c.want, got, "ruling 127: old parser result is unchanged")
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, c.want.Frontmatter.ID+".md"), []byte(c.raw), 0o600))
			readBack, err := ReadMemoryFile(dir, c.want.Frontmatter.ID)
			require.NoError(t, err)
			require.Equal(t, c.want, readBack, "existing filesystem caller gets the same complete MemoryFile")
			quiet, _, err := ParseMemoryFileQuiet([]byte(c.raw))
			require.NoError(t, err)
			require.Equal(t, c.want, quiet, "quiet and old callers agree with the independent fixture")
		})
	}

	t.Run("legacy delimiter errors are unchanged", func(t *testing.T) {
		for _, c := range []struct{ raw, message string }{
			{"not a memory file", "memrooms: missing opening --- delimiter"},
			{"---\nid: n1\n", "memrooms: missing closing --- delimiter"},
		} {
			got, err := parseMemoryFile(c.raw)
			require.EqualError(t, err, c.message)
			require.Equal(t, MemoryFile{}, got)
		}
	})
	t.Run("legacy scanner error is unchanged", func(t *testing.T) {
		raw := "---\nid: n1\n" + strings.Repeat("x", bufio.MaxScanTokenSize+1) + "\n---\nbody"
		got, err := parseMemoryFile(raw)
		require.ErrorIs(t, err, bufio.ErrTooLong)
		require.Equal(t, MemoryFile{}, got)
	})
}
