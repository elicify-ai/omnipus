package memrooms

// B5-19 / B5-T11 / spec-b5-memory.md:201,743,808; CA addendum at
// decisions/2026-12-03-ca-1094-b3-b5-rulings.md:246. These tests are RED,
// not an implementation or a second parsing core. Existing tests stay intact.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/stretchr/testify/require"
)

// ParseMemoryFileQuiet and ParseIssue do not exist on the commissioned base.
// This nil test-only binding is deliberately loud, not a live-parser fallback.
// Test-author reconciliation when the API lands: bind this to a wrapper that
// calls ONLY ParseMemoryFileQuiet(raw), returning its MemoryFile, ORIGINAL
// []ParseIssue as any, and error. The reflective shape check below prevents a
// projection from silently discarding a forbidden Value/Error member. Adding
// production symbols alone does not wire this binding; report that dependency.
var b5QuietParserUnderTest func([]byte) (MemoryFile, any, error)

// not-wire-format: projected diagnostic for exact test expectations only.
type b5QuietIssue struct{ Key, Reason string }

const b5QuietConfidence = "CANARY_CONF_1094_QUIET"

func b5QuietRaw(confidence string) []byte {
	return []byte("---\nid: CANARY_ID\ntitle: CANARY_TITLE\ntype: fact\n" +
		"tags:\n  - CANARY_TAG_A\n  - CANARY_TAG_B\n" +
		"confidence: " + confidence + "\nstatus: active\nsupersedes: CANARY_PREVIOUS\n" +
		"author: CANARY_AUTHOR\nborn_in: CANARY_SESSION\npinned: yes\n---\n\nCANARY_BODY\n")
}

func b5QuietExpected(confidence float64) MemoryFile {
	return MemoryFile{Frontmatter: MemoryFrontmatter{
		ID: "CANARY_ID", Title: "CANARY_TITLE", Type: MemoryTypeFact,
		Tags: []string{"CANARY_TAG_A", "CANARY_TAG_B"}, Confidence: confidence,
		Status: MemoryStatusActive, Supersedes: "CANARY_PREVIOUS",
		Author: "CANARY_AUTHOR", BornIn: "CANARY_SESSION",
	}, Body: "CANARY_BODY\n"}
}

func b5QuietNoContent(t *testing.T, text string) {
	t.Helper()
	for _, value := range []string{b5QuietConfidence, "CANARY_ID", "CANARY_TITLE", "CANARY_TAG_A", "CANARY_TAG_B",
		"CANARY_PREVIOUS", "CANARY_AUTHOR", "CANARY_SESSION", "CANARY_BODY", "CANARY_LONG_TOKEN"} {
		require.NotContains(t, text, value, "B5-19: diagnostics/logs never contain a file's values")
	}
}

func b5QuietCall(t *testing.T, raw []byte) (MemoryFile, []b5QuietIssue, error) {
	t.Helper()
	if b5QuietParserUnderTest == nil {
		t.Fatal("BLOCKED: memrooms.ParseMemoryFileQuiet(raw []byte) (MemoryFile, []ParseIssue, error) and ParseIssue{Key, Reason} are not implemented/bound — required by B5-19/B5-T11, spec line 808; no logging-parser fallback")
	}
	mf, original, err := b5QuietParserUnderTest(raw)
	// Receive the original typed slice, even when nil, not sanitized copies.
	typ := reflect.TypeOf(original)
	require.NotNil(t, typ, "test binding must return the original typed []ParseIssue")
	require.Equal(t, reflect.Slice, typ.Kind())
	elem := typ.Elem()
	require.Equal(t, reflect.Struct, elem.Kind())
	require.Equal(t, "ParseIssue", elem.Name(), "B5-19: actual exported diagnostic type")
	require.Equal(t, 2, elem.NumField(), "B5-19: Key and Reason only, no Value/Error carrier")
	require.Equal(t, "Key", elem.Field(0).Name)
	require.Equal(t, "Reason", elem.Field(1).Name)
	require.Equal(t, reflect.TypeOf(""), elem.Field(0).Type)
	require.Equal(t, reflect.TypeOf(""), elem.Field(1).Type)
	b5QuietNoContent(t, fmt.Sprint(original))
	if err != nil {
		b5QuietNoContent(t, err.Error())
	}
	value := reflect.ValueOf(original)
	issues := make([]b5QuietIssue, value.Len())
	for i := range issues {
		issues[i] = b5QuietIssue{Key: value.Index(i).Field(0).String(), Reason: value.Index(i).Field(1).String()}
	}
	return mf, issues, err
}

func b5QuietLongToken() []byte {
	// bufio's documented maximum is a fixture instrument, not an expectation
	// copied from the parser. This frontmatter line is unambiguously over it.
	long := strings.Repeat("CANARY_LONG_TOKEN", 2*bufio.MaxScanTokenSize)
	return []byte(strings.Replace(string(b5QuietRaw(b5QuietConfidence)), "pinned: yes", "pinned: "+long, 1))
}

// Capture the real process logger. A planted leak proves the same sink can see
// values; it is in a separate file so it cannot contaminate the quiet answer.
func b5QuietCapture(t *testing.T, act func()) string {
	t.Helper()
	dir := t.TempDir()
	level := logger.GetLevel()
	logger.SetLevel(logger.DEBUG)
	t.Cleanup(func() { logger.DisableFileLogging(); logger.SetLevel(level) })
	control := filepath.Join(dir, "control.jsonl")
	require.NoError(t, logger.EnableFileLogging(control))
	logger.WarnCF("b5-quiet-control", "test instrument", map[string]any{"value": b5QuietConfidence})
	probe, err := os.ReadFile(control)
	require.NoError(t, err)
	require.Contains(t, string(probe), b5QuietConfidence, "positive control: this sink sees a planted value leak")
	logger.DisableFileLogging()
	path := filepath.Join(dir, "subject.jsonl")
	require.NoError(t, logger.EnableFileLogging(path))
	act()
	captured, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(captured)
}

func b5QuietLive(t *testing.T, raw []byte) (MemoryFile, error, string) {
	t.Helper()
	var mf MemoryFile
	var err error
	log := b5QuietCapture(t, func() { mf, err = parseMemoryFile(string(raw)) })
	return mf, err, log
}

// Exact values come from the input fixture and B5-19, not a live parse result.
// Future CHECK mutant: drop the issue, carry its value or lose another field.
func TestB5QuietParserMalformedConfidenceKeepsFields(t *testing.T) {
	mf, issues, err := b5QuietCall(t, b5QuietRaw(b5QuietConfidence))
	require.NoError(t, err, "B5-19: malformed confidence remains an accepted note")
	require.Equal(t, b5QuietExpected(0), mf, "all other fields/body remain, confidence defaults to zero")
	require.Equal(t, []b5QuietIssue{{Key: "confidence", Reason: "not_a_number"}}, issues)
}

// B5-19: propagate the scanner error without copying the offending note.
// Future CHECK mutant: swallow ErrTooLong or append raw text to its error.
func TestB5QuietParserScanErrorContainsNoContent(t *testing.T) {
	_, issues, err := b5QuietCall(t, b5QuietLongToken())
	require.ErrorIs(t, err, bufio.ErrTooLong, "token-too-long scan failure is returned, not silently accepted")
	b5QuietNoContent(t, fmt.Sprint(issues))
	b5QuietNoContent(t, err.Error())
}

// B5-19: exactly no quiet log bytes, even on a scan error. The LIVE parser on
// the SAME input is a positive control (not a mock returning an empty string).
// Future CHECK mutant: quiet delegates to the logging entry point.
func TestB5QuietParserWritesNoLogs(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"malformed confidence", b5QuietRaw(b5QuietConfidence)},
		{"scanner error after malformed confidence", b5QuietLongToken()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, liveLog := b5QuietLive(t, tc.raw)
			require.NotEmpty(t, liveLog, "positive control: live parser on this exact input emits its confidence diagnostic")
			t.Log("positive control: live parser emitted a captured diagnostic on the same input")
			quietLog := b5QuietCapture(t, func() { _, _, _ = b5QuietCall(t, tc.raw) })
			require.Equal(t, "", quietLog, "B5-19: quiet means no diagnostic logging, not just redaction")
		})
	}
}

// B5-19 / CA one-core condition: both paths equal the independent expected
// whole value. Parity is behavioral evidence, not proof of a shared call graph.
// Future CHECK mutant: a separate parser drops a field or the body at EOF.
func TestB5QuietParserCleanMatchesLive(t *testing.T) {
	full := b5QuietRaw("0.625")
	eof := strings.SplitN(string(full), "\n---\n", 2)[0] + "\n---"
	eofWant := b5QuietExpected(0.625)
	eofWant.Body = ""
	for _, tc := range []struct {
		name string
		raw  []byte
		want MemoryFile
	}{
		{"all fields and unknown key", full, b5QuietExpected(0.625)},
		{"closing fence at EOF", []byte(eof), eofWant},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live, liveErr, liveLog := b5QuietLive(t, tc.raw)
			require.NoError(t, liveErr)
			require.Equal(t, tc.want, live, "existing parser compatibility, not a quiet-derived oracle")
			require.Equal(t, "", liveLog, "clean input has no live diagnostic")
			quiet, issues, err := b5QuietCall(t, tc.raw)
			require.NoError(t, err)
			require.Empty(t, issues)
			require.Equal(t, tc.want, quiet)
			require.Equal(t, live, quiet)
		})
	}
}

// Compatibility characterization explicitly requested by "fence errors as
// before": pin existing error text, not a new format interpretation.
// Future CHECK mutant: accept a missing fence or expose the input in the error.
func TestB5QuietParserFenceErrorsMatchLive(t *testing.T) {
	for _, tc := range []struct{ name, raw, message string }{
		{"opening absent", "CANARY_BODY", "memrooms: missing opening --- delimiter"},
		{"closing absent", "---\nid: CANARY_ID\nCANARY_BODY", "memrooms: missing closing --- delimiter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live, liveErr, _ := b5QuietLive(t, []byte(tc.raw))
			require.EqualError(t, liveErr, tc.message)
			require.Equal(t, MemoryFile{}, live)
			quiet, issues, err := b5QuietCall(t, []byte(tc.raw))
			require.EqualError(t, err, tc.message)
			require.Equal(t, MemoryFile{}, quiet)
			require.Empty(t, issues)
			b5QuietNoContent(t, err.Error())
		})
	}
}

// B5-19: independently exposes the old live-parser leak even while the quiet
// binding is BLOCKED. Future CHECK mutants: omit the warning; log value/error.
func TestB5LiveParserLogsOnlyKeyAndReason(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  []byte
		scan bool
	}{
		{"malformed confidence", b5QuietRaw(b5QuietConfidence), false},
		{"scanner failure after malformed confidence", b5QuietLongToken(), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mf, err, captured := b5QuietLive(t, tc.raw)
			if tc.scan {
				require.ErrorIs(t, err, bufio.ErrTooLong)
				require.NotContains(t, captured, err.Error(), "B5-19: live log never carries raw scanner error text")
			} else {
				require.NoError(t, err)
				require.Equal(t, b5QuietExpected(0), mf, "existing lenient behavior stays")
			}
			require.NotEmpty(t, captured, "live parser cannot become silent to conceal its unsafe diagnostic")
			b5QuietNoContent(t, captured)
			lines := strings.Split(strings.TrimSpace(captured), "\n")
			require.Len(t, lines, 1, "one issue produces one live diagnostic")
			var entry map[string]any
			require.NoError(t, json.Unmarshal([]byte(lines[0]), &entry))
			require.Equal(t, "memrooms", entry["component"])
			// These are logger metadata, not parser diagnostic data.
			for _, key := range []string{"level", "time", "caller", "component", "message"} {
				delete(entry, key)
			}
			require.Equal(t, map[string]any{"key": "confidence", "reason": "not_a_number"}, entry,
				"B5-19: only safe key/reason, no value or raw fmt scan error member")
		})
	}
}
