// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/filegrep"
)

// grepFilterKeys are grep's type, date and size filter arguments (#2205).
var grepFilterKeys = []string{
	"file_types", "modified_after", "modified_before", "created_after", "created_before",
	"min_size_bytes", "max_size_bytes",
}

// grepMaxWholeNumber is the largest size a model can send exactly in JSON
// (2^53-1); larger numbers lose precision on the way in.
const grepMaxWholeNumber = 1<<53 - 1

// NormalizeArgs implements argsNormalizer: a filter argument sent as null is
// removed before the registry's schema check, so null means absent. No other
// argument is touched. The caller's map is never modified.
func (t *GrepTool) NormalizeArgs(args map[string]any) map[string]any {
	var out map[string]any
	for _, key := range grepFilterKeys {
		if v, ok := args[key]; ok && v == nil {
			if out == nil {
				out = maps.Clone(args)
			}
			delete(out, key)
		}
	}
	if out == nil {
		return args
	}
	return out
}

// grepFilterParameters returns the filter properties of the tool schema.
func grepFilterParameters() map[string]any {
	dateParam := func(desc string) map[string]any {
		return map[string]any{
			"type":        "string",
			"description": desc + " RFC 3339 date-time with an offset, e.g. \"2026-12-01T00:00:00Z\".",
		}
	}
	return map[string]any{
		"file_types": map[string]any{
			"type":  "array",
			"items": map[string]any{"type": "string", "enum": filegrep.FileTypeIDs()},
			"description": "Only files of these types (a union, at most 7, no repeats): documents, spreadsheets, " +
				"slides, pdfs, images, code, or other (an extension in none of those sets, or none). The extension " +
				"is the text after the last dot, letter case ignored.",
		},
		"modified_after":  dateParam("Only files last modified at or after this instant."),
		"modified_before": dateParam("Only files last modified strictly before this instant."),
		"created_after": dateParam("Only files created at or after this instant. A file whose creation date " +
			"the disk does not report never matches, and is counted in the result's no-creation-date count."),
		"created_before": dateParam("Only files created strictly before this instant (same unknown rule)."),
		"min_size_bytes": map[string]any{
			"type":        "integer",
			"description": "Only files of at least this many bytes (inclusive).",
		},
		"max_size_bytes": map[string]any{
			"type":        "integer",
			"description": "Only files of at most this many bytes (inclusive).",
		},
	}
}

// applyGrepFilterArgs reads the filter arguments into opts and validates
// them: date format and whole-number sizes first, then file_types (count,
// unknown, repeat), sizes, the modified range and the created range. A
// returned error is the full tool message.
func applyGrepFilterArgs(args map[string]any, opts *filegrep.Options) error {
	dates := []struct {
		key string
		at  *time.Time
		has *bool
	}{
		{"modified_after", &opts.ModifiedAfter, &opts.HasModifiedAfter},
		{"modified_before", &opts.ModifiedBefore, &opts.HasModifiedBefore},
		{"created_after", &opts.CreatedAfter, &opts.HasCreatedAfter},
		{"created_before", &opts.CreatedBefore, &opts.HasCreatedBefore},
	}
	for _, d := range dates {
		if err := grepDateArg(args, d.key, d.at, d.has); err != nil {
			return err
		}
	}
	if err := grepSizeArg(args, "min_size_bytes", &opts.MinSizeBytes, &opts.HasMinSizeBytes); err != nil {
		return err
	}
	if err := grepSizeArg(args, "max_size_bytes", &opts.MaxSizeBytes, &opts.HasMaxSizeBytes); err != nil {
		return err
	}
	types, err := grepStringSliceArg(args, "file_types")
	if err != nil {
		return errors.New("grep: " + err.Error())
	}
	if err := checkGrepFileTypes(types); err != nil {
		return err
	}
	opts.FileTypes = types
	return checkGrepFilterRanges(*opts)
}

// checkGrepFileTypes refuses more than seven entries, an unknown type and a
// repeated type, in that order.
func checkGrepFileTypes(types []string) error {
	if len(types) > len(filegrep.FileTypeIDs()) {
		return fmt.Errorf("grep: file_types must have at most %d entries", len(filegrep.FileTypeIDs()))
	}
	for _, id := range types {
		if !filegrep.IsFileType(id) {
			return fmt.Errorf("grep: unknown file type: %s", id)
		}
	}
	seen := make(map[string]bool, len(types))
	for _, id := range types {
		if seen[id] {
			return fmt.Errorf("grep: file_types must not repeat a type: %s", id)
		}
		seen[id] = true
	}
	return nil
}

// checkGrepFilterRanges refuses a size range with min above max and a date
// range whose start is not earlier than its end.
func checkGrepFilterRanges(o filegrep.Options) error {
	if o.HasMinSizeBytes && o.HasMaxSizeBytes && o.MinSizeBytes > o.MaxSizeBytes {
		return errors.New("grep: min_size_bytes must not be greater than max_size_bytes")
	}
	if o.HasModifiedAfter && o.HasModifiedBefore && !o.ModifiedAfter.Before(o.ModifiedBefore) {
		return errors.New("grep: modified_after must be earlier than modified_before")
	}
	if o.HasCreatedAfter && o.HasCreatedBefore && !o.CreatedAfter.Before(o.CreatedBefore) {
		return errors.New("grep: created_after must be earlier than created_before")
	}
	return nil
}

func grepDateArg(args map[string]any, key string, at *time.Time, has *bool) error {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil
	}
	s, isStr := raw.(string)
	if !isStr {
		return fmt.Errorf("grep: %s must be an RFC 3339 date-time such as 2026-12-01T00:00:00Z", key)
	}
	parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return fmt.Errorf("grep: %s must be an RFC 3339 date-time such as 2026-12-01T00:00:00Z", key)
	}
	*at, *has = parsed, true
	return nil
}

func grepSizeArg(args map[string]any, key string, size *int64, has *bool) error {
	if raw, ok := args[key]; !ok || raw == nil {
		return nil
	}
	n, err := getInt64Arg(args, key, 0)
	if err != nil || n < 0 || n > grepMaxWholeNumber {
		return fmt.Errorf("grep: %s must be a whole number from 0 to %d", key, int64(grepMaxWholeNumber))
	}
	*size, *has = n, true
	return nil
}

// grepHasFilter reports whether a search may run without a pattern: any
// type, date or size filter, or an include glob, is set.
func grepHasFilter(o filegrep.Options) bool {
	return o.HasFilter() || len(o.IncludeGlobs) > 0
}

// grepFilterStats renders the filter counts for the stats line: each
// sentence appears whenever its filter was set, so a zero is stated rather
// than left out.
func grepFilterStats(b *strings.Builder, o filegrep.Options, stats filegrep.Stats) {
	if len(o.FileTypes) > 0 {
		fmt.Fprintf(b, ", %d outside the type filter", stats.FilesFilteredType)
	}
	if o.HasMinSizeBytes || o.HasMaxSizeBytes || o.HasModifiedAfter || o.HasModifiedBefore || o.HasCreatedBound() {
		fmt.Fprintf(b, ", %d outside the date or size filters", stats.FilesFilteredMetadata)
	}
	if o.HasCreatedBound() {
		fmt.Fprintf(b, ", %d files have no creation date and were left out", stats.FilesWithoutCreatedDate)
	}
}

// openRegular is the engine's safe-open capability (filegrep.Root.OpenRegular)
// for an agent root: the gate's own Open — its withheld-name check, the
// protected-file check, and one non-blocking open through the admitted
// os.Root whose handle kind is checked — then directories refused, so only
// a regular file's handle is ever returned.
func (g grepGateFS) openRegular(name string) (fs.File, error) {
	if name == "." || name == "" {
		return nil, &fs.PathError{Op: "open", Path: name, Err: filegrep.ErrNotRegular}
	}
	f, err := g.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close() // read-only handle; the stat failure is the error reported
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	if !info.Mode().IsRegular() {
		_ = f.Close() // read-only handle; the refusal is the error reported
		return nil, &fs.PathError{Op: "open", Path: name, Err: filegrep.ErrNotRegular}
	}
	return f, nil
}

// RegularOpenerFor returns the engine's safe-open capability
// (filegrep.Root.OpenRegular) for a root GuardCarveOuts built over bound:
// the guard's own protected-file check for the name, then one read-only,
// non-blocking open through bound whose handle must be a regular file
// (filegrep.OpenRegularIn). Names are relative to the guarded root. It
// returns nil when guarded is not such a guard (an unreachable root) or
// bound is nil; the engine then reports creation dates as unknown.
func RegularOpenerFor(guarded fs.FS, bound *os.Root) filegrep.RegularOpener {
	c, ok := guarded.(carveOutFS)
	if !ok || bound == nil {
		return nil
	}
	return func(name string) (fs.File, error) {
		if c.denied(name) {
			return nil, c.refusal("open", name)
		}
		return filegrep.OpenRegularIn(bound, name)
	}
}
