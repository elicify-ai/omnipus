// License: MIT
// Copyright (c) 2026 Omnipus contributors
package memrooms_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
)

// Ruling 101 and B5-19: invalid confidence stays accepted at 0, but its
// diagnostic contains key/reason and never the raw value, even in error text.
func TestReadMemoryFileBadConfidenceLogsKeyAndReasonWithoutRawValue(t *testing.T) {
	// Do not run in parallel: the real structured-log sink is process-global.
	const canary = "MEMROOMS_BAD_CONFIDENCE_CANARY_1094"
	const id = "bad-confidence-log"
	dir := t.TempDir()
	raw := "---\nid: " + id + "\nconfidence: " + canary + "\n---\n\nA saved note.\n"
	if err := os.WriteFile(filepath.Join(dir, id+".md"), []byte(raw), 0o600); err != nil {
		t.Fatalf("write bad-confidence note: %v", err)
	}

	previousLevel := logger.GetLevel()
	logger.SetLevel(logger.WARN)
	t.Cleanup(func() { logger.SetLevel(previousLevel) })
	logPath := filepath.Join(dir, "parse.jsonl")
	if err := logger.EnableFileLogging(logPath); err != nil {
		t.Fatalf("enable real structured-log capture: %v", err)
	}
	t.Cleanup(logger.DisableFileLogging)

	got, err := memrooms.ReadMemoryFile(dir, id)
	if err != nil {
		t.Fatalf("bad confidence must remain accepted: %v", err)
	}
	if got.Frontmatter.Confidence != 0 {
		t.Errorf("bad confidence = %v, want exactly 0 (ruling 101)", got.Frontmatter.Confidence)
	}

	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read captured structured logs: %v", err)
	}
	if len(bytes.TrimSpace(logData)) == 0 {
		t.Fatal("bad-confidence parse produced no diagnostic record; cannot verify log safety")
	}
	for i, line := range bytes.Split(bytes.TrimSpace(logData), []byte("\n")) {
		var record map[string]any
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatalf("decode diagnostic record %d: %v", i+1, err)
		}
		for _, field := range []string{"key", "reason"} {
			if _, ok := record[field]; !ok {
				t.Errorf("bad-confidence log record %d missing required field %q", i+1, field)
			}
		}
		// Check every decoded field (including message/error and nested values),
		// not just a field named value. Field text is deliberately not pinned.
		if strings.Contains(fmt.Sprintf("%v", record), canary) {
			t.Errorf("bad-confidence log record %d carries the raw front-matter value in a field or message", i+1)
		}
	}
}
