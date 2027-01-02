package omnpkg

// Tests for #1094, docs/internal/specs/export-memory-and-full-backup-spec.md
// FR-21: a note whose header can't carry the mark in place gets a new header
// when that changes and loses nothing. The cases where it would are in
// kind_memory_header_refused_1094_test.go.

import "testing"

// The indented author line cannot be changed in place. Every other field is
// ordinary, so a new header holds all of it.
func TestMemoryImportGivesANewHeaderWhenNothingIsLost1094(t *testing.T) {
	const input = "---\n" +
		"id: a-new-header\n" +
		"title: Needs a new header\n" +
		"type: fact\n" +
		"tags:\n" +
		"  - research\n" +
		"confidence: 0.7500\n" +
		"status: active\n" +
		"supersedes: \"\"\n" +
		" author: mia\n" +
		"born_in: \"\"\n" +
		"---\n\n" +
		"Body that must come across unchanged.\n"
	const want = "---\n" +
		"id: a-new-header\n" +
		"title: \"Needs a new header\"\n" +
		"type: fact\n" +
		"tags:\n" +
		"  - research\n" +
		"confidence: 0.7500\n" +
		"status: active\n" +
		"supersedes: \"\"\n" +
		"author: imported\n" +
		"born_in: \"\"\n" +
		"---\n\n" +
		"Body that must come across unchanged.\n"

	assertAcceptedMemoryControl1094(t, "a-new-header.md", input, want)
}
