// memory_file_quiet.go — the quiet memory-file parser (epic #1094, slice B5,
// spec-b5-memory.md B5-19, CA ruling 127). The package export and import
// check notes that came from another install; such a note may carry
// anything in its front matter. This parser never logs and never repeats a
// value: every problem is a ParseIssue of a key and a reason, and an error
// is one of the value-free errors below. The live parseMemoryFile returns
// the same results as before (ruling 127); its log line names only the key
// and the reason (ruling 127 addendum).
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package memrooms

import (
	"bufio"
	"errors"
)

// ParseIssue is one front-matter problem the quiet parser met and passed
// over (the value kept its zero default, as in the live parser). It names
// the key and the reason only, never the value or a scanner error text.
type ParseIssue struct {
	Key    string
	Reason string
}

// ParseIssue reasons.
const (
	// ParseReasonNotANumber: a numeric key (confidence) whose value is not
	// a number.
	ParseReasonNotANumber = "not_a_number"
)

// Errors of ParseMemoryFileQuiet. Their text holds no file content.
var (
	// ErrMemoryNoFrontMatter: the file does not start with "---" or has no
	// closing "---".
	ErrMemoryNoFrontMatter = errors.New("memrooms: memory file has no front matter")
	// ErrMemoryLineTooLong: a front-matter line is longer than the scanner
	// accepts.
	ErrMemoryLineTooLong = errors.New("memrooms: memory file front matter line too long")
)

// ParseMemoryFileQuiet parses raw like the live parser and accepts the same
// files, but logs nothing: malformed values come back as issues, and a file
// the live parser refuses comes back as ErrMemoryNoFrontMatter or
// ErrMemoryLineTooLong.
func ParseMemoryFileQuiet(raw []byte) (MemoryFile, []ParseIssue, error) {
	var issues []ParseIssue
	mf, err := parseMemoryFileWith(string(raw), func(key, _ string, _ error) {
		issues = append(issues, ParseIssue{Key: key, Reason: ParseReasonNotANumber})
	})
	if err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return MemoryFile{}, issues, ErrMemoryLineTooLong
		}
		return MemoryFile{}, issues, ErrMemoryNoFrontMatter
	}
	return mf, issues, nil
}

// FormatMemoryFile is m in the form WriteMemoryFile stores: every header
// field on its own line, then the body.
func FormatMemoryFile(m MemoryFile) []byte {
	return []byte(serializeMemoryFile(m))
}
