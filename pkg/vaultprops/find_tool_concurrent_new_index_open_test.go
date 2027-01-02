// Omnipus — concurrent knowledge_find searches over a collection whose
// properties index has never been created.
//
// A new properties index starts in rollback journal mode and the first
// connection converts it to WAL. Two callers converting the same new file at
// the same moment leave the loser with SQLITE_BUSY ("database is locked"),
// regardless of busy_timeout. Because the fault is a matter of timing, each
// try builds a fresh collection with no index and starts every caller through
// one gate, then repeats enough times for the race to show almost every run.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package vaultprops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/records"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// freshOpenRepeats is the number of fresh-collection tries per test. At a
// per-try failure rate of 1 in 10, 60 tries leave (9/10)^60 ≈ 0.18% chance
// that a faulty build passes every try.
const freshOpenRepeats = 60

const freshOpenPlantSchema = "schema_version: 1\n" +
	"type: plant\n" +
	"properties:\n" +
	"  condition: { type: text }\n" +
	"  height_cm: { type: decimal }\n"

// freshOpenCollection creates a brand-new workspace and a collection holding
// two matching plant notes and one unrelated note. The text index is built, so
// a correct answer can report itself complete. The properties index does not
// exist when the function returns.
func freshOpenCollection(t *testing.T, home string, try int) (wsID, root string) {
	t.Helper()

	wsID = fmt.Sprintf("ws-fresh-%d", try)
	now := time.Now().UTC().Format(time.RFC3339)
	if err := workspace.SaveRecord(home, workspace.Workspace{
		ID: wsID, Name: wsID, Status: "active", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("try %d: saving workspace: %v", try, err)
	}

	col, err := knowledge.CreateInWorkspace(home, wsID, "kb", knowledge.Marker{DisplayName: "KB"})
	if err != nil {
		t.Fatalf("try %d: creating collection: %v", try, err)
	}
	root = col.Root()

	schemaDir := filepath.Join(root, records.VaultMarkerDirName, records.RecordsDirName)
	if mkdirErr := os.MkdirAll(schemaDir, 0o700); mkdirErr != nil {
		t.Fatalf("try %d: creating schema dir: %v", try, mkdirErr)
	}
	writeFreshOpenNote(t, try, root, ".omnipus-vault/records/plant.yaml", freshOpenPlantSchema)
	writeFreshOpenNote(t, try, root, "Plants/Fern.md",
		"---\ntype: plant\ncondition: growing\nheight_cm: 12.5\n---\n# Fern\n- [ ] water it\n")
	writeFreshOpenNote(t, try, root, "Plants/Orchid.md",
		"---\ntype: plant\ncondition: blooming\nheight_cm: 30\n---\n# Orchid\n")
	writeFreshOpenNote(t, try, root, "Notes/loose.md", "# Just a note\nNo frontmatter here.\n")

	ix, err := knowledge.OpenIndex(home, root)
	if err != nil {
		t.Fatalf("try %d: opening text index: %v", try, err)
	}
	if _, syncErr := ix.Sync(context.Background()); syncErr != nil {
		t.Fatalf("try %d: building text index: %v", try, syncErr)
	}
	if closeErr := ix.Close(); closeErr != nil {
		t.Fatalf("try %d: closing text index: %v", try, closeErr)
	}

	// Precondition: the properties index file must not exist before the
	// searches start, or the test would not exercise opening a new index.
	propsPath, err := knowledge.PropertiesIndexPath(home, root)
	if err != nil {
		t.Fatalf("try %d: locating properties index path: %v", try, err)
	}
	if _, statErr := os.Stat(propsPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("try %d: properties index %q unexpectedly exists before the search (stat err=%v)",
			try, propsPath, statErr)
	}
	return wsID, root
}

func writeFreshOpenNote(t *testing.T, try int, root, relPath, body string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("try %d: creating folder for %s: %v", try, relPath, err)
	}
	if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
		t.Fatalf("try %d: writing %s: %v", try, relPath, err)
	}
}

// freshOpenMatchingNotes is the exact row identity set a `type: plant` query
// must return. Row identity is the path when a record carries no id.
var freshOpenMatchingNotes = []string{"Plants/Fern.md", "Plants/Orchid.md"}

// freshOpenRowIDs extracts the row identity column from the rendered
// knowledge_find answer. Each row line starts with its identity padded to the
// widest identity, then two spaces and the title; the row block follows the
// first blank line.
func freshOpenRowIDs(text string) ([]string, error) {
	lines := strings.Split(text, "\n")
	start := 0
	for start < len(lines) && lines[start] != "" {
		start++
	}
	if start == len(lines) {
		return nil, fmt.Errorf("no blank line separates the header from a row block")
	}
	var ids []string
	for _, line := range lines[start+1:] {
		if line == "" || strings.HasPrefix(line, "TOTALS: ") || line == "GROUPS" ||
			strings.HasPrefix(line, "PLAN ") || strings.HasPrefix(line, "PROBLEMS (") ||
			line == "NEXT" || strings.HasPrefix(line, "… ") {
			break
		}
		end := strings.Index(line, "  ")
		if end < 0 {
			ids = append(ids, strings.TrimRight(line, " "))
			continue
		}
		ids = append(ids, line[:end])
	}
	return ids, nil
}

// freshOpenRequireExactRows asserts that the answer reports itself complete
// and names exactly the matching notes, once each.
func freshOpenRequireExactRows(t *testing.T, try, caller int, text string) {
	t.Helper()

	firstLine, _, _ := strings.Cut(text, "\n")
	if !strings.HasPrefix(firstLine, "COMPLETE: yes") {
		t.Fatalf("try %d caller %d: answer is not complete (first line %q)\nfull answer:\n%s",
			try, caller, firstLine, text)
	}

	ids, err := freshOpenRowIDs(text)
	if err != nil {
		t.Fatalf("try %d caller %d: %v\nfull answer:\n%s", try, caller, err, text)
	}
	seen := make(map[string]int, len(ids))
	for _, id := range ids {
		seen[id]++
	}
	for _, want := range freshOpenMatchingNotes {
		if seen[want] != 1 {
			t.Fatalf("try %d caller %d: matching note %q appeared %d times, want exactly once; rows seen: %v\nfull answer:\n%s",
				try, caller, want, seen[want], ids, text)
		}
	}
	if len(ids) != len(freshOpenMatchingNotes) {
		t.Fatalf("try %d caller %d: got %d rows %v, want exactly the %d matching notes %v\nfull answer:\n%s",
			try, caller, len(ids), ids, len(freshOpenMatchingNotes), freshOpenMatchingNotes, text)
	}
}

// runConcurrentFreshSearches repeats the whole scenario: a fresh collection,
// callers released together through one gate, each running a real
// knowledge_find search for the plant records.
func runConcurrentFreshSearches(t *testing.T, callers int) {
	t.Helper()
	skipWithoutSQLite(t)

	home := syncHome(t)
	findTool := NewFindTool(home)
	args := map[string]any{"type": "plant"}

	for try := 1; try <= freshOpenRepeats; try++ {
		wsID, _ := freshOpenCollection(t, home, try)
		ctx := tools.WithWorkspaceID(tools.WithAgentID(context.Background(), "mia"), wsID)

		results := make([]*tools.ToolResult, callers)
		var ready sync.WaitGroup
		ready.Add(callers)
		start := make(chan struct{})
		var done sync.WaitGroup
		done.Add(callers)
		for caller := 0; caller < callers; caller++ {
			go func(caller int) {
				defer done.Done()
				ready.Done()
				<-start
				results[caller] = findTool.Execute(ctx, args)
			}(caller)
		}
		ready.Wait()
		close(start)
		done.Wait()

		for caller, res := range results {
			if res == nil {
				t.Fatalf("try %d caller %d: knowledge_find returned a nil result", try, caller)
			}
			if res.IsError {
				t.Fatalf("try %d caller %d: knowledge_find failed; error text:\n%s", try, caller, res.ForLLM)
			}
			freshOpenRequireExactRows(t, try, caller, res.ForLLM)
		}
	}
}

// TestKnowledgeFind_TwoConcurrentSearchesOnNewIndexBothSucceed proves that two
// searches started together on a collection with no properties index both
// succeed and return exactly the matching notes.
func TestKnowledgeFind_TwoConcurrentSearchesOnNewIndexBothSucceed(t *testing.T) {
	runConcurrentFreshSearches(t, 2)
}

// TestKnowledgeFind_EightConcurrentSearchesOnNewIndexAllSucceed proves that the
// same holds when more callers open the new index at once.
func TestKnowledgeFind_EightConcurrentSearchesOnNewIndexAllSucceed(t *testing.T) {
	runConcurrentFreshSearches(t, 8)
}
