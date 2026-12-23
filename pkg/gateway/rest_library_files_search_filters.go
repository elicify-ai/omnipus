// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sync/atomic"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/filegrep"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Messages of the files-search filters (#2205). The handler's check order is
// decoding, query present, the existing words/path/glob bounds, file_types
// (count, unknown, repeat), sizes (negative, then min above max), the
// modified range, the created range, then the empty-words rule.
const (
	fileSearchQueryMissingMsg = "query is required; send an empty string to list files by filters alone"
	fileSearchEmptyWordsMsg   = "query is required unless a filter is set"
)

// readFileSearchBody reads the request body once, within the same 1 MiB
// bound the decoders apply, so the route can both decode it and check the
// query member's presence. The body is put back for the decoder.
func readFileSearchBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid JSON body")
		return nil, false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return raw, true
}

// fileSearchQueryPresent reports whether the decoded body has a "query"
// member holding a JSON string. Decoding into the generated type cannot tell
// an omitted or null query from an empty one; this check can. Only called
// after the body decoded successfully.
func fileSearchQueryPresent(raw []byte) bool {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return false
	}
	q, ok := members["query"]
	if !ok {
		return false
	}
	q = bytes.TrimSpace(q)
	return len(q) > 0 && q[0] == '"'
}

// validateFileSearchFilters checks the filter members in order: file_types
// (count, unknown, repeat), sizes (negative, then min above max), the
// modified range, the created range.
func validateFileSearchFilters(req gen.FileSearchRequest) error {
	if req.FileTypes != nil {
		types := *req.FileTypes
		maxTypes := len(filegrep.FileTypeIDs())
		if len(types) > maxTypes {
			return fmt.Errorf("file_types must have at most %d entries", maxTypes)
		}
		for _, t := range types {
			if !t.Valid() {
				return fmt.Errorf("unknown file type: %s", t)
			}
		}
		seen := make(map[gen.FileSearchRequestFileTypes]bool, len(types))
		for _, t := range types {
			if seen[t] {
				return fmt.Errorf("file_types must not repeat a type: %s", t)
			}
			seen[t] = true
		}
	}
	if req.MinSizeBytes != nil && *req.MinSizeBytes < 0 {
		return errors.New("min_size_bytes must not be negative")
	}
	if req.MaxSizeBytes != nil && *req.MaxSizeBytes < 0 {
		return errors.New("max_size_bytes must not be negative")
	}
	if req.MinSizeBytes != nil && req.MaxSizeBytes != nil && *req.MinSizeBytes > *req.MaxSizeBytes {
		return errors.New("min_size_bytes must not be greater than max_size_bytes")
	}
	if req.ModifiedAfter != nil && req.ModifiedBefore != nil && !req.ModifiedAfter.Before(*req.ModifiedBefore) {
		return errors.New("modified_after must be earlier than modified_before")
	}
	if req.CreatedAfter != nil && req.CreatedBefore != nil && !req.CreatedAfter.Before(*req.CreatedBefore) {
		return errors.New("created_after must be earlier than created_before")
	}
	return nil
}

// fileSearchHasFilter reports whether the request may run with empty words:
// a non-empty file_types or include_globs list, or any date or size bound.
func fileSearchHasFilter(req gen.FileSearchRequest) bool {
	return (req.FileTypes != nil && len(*req.FileTypes) > 0) ||
		(req.IncludeGlobs != nil && len(*req.IncludeGlobs) > 0) ||
		req.ModifiedAfter != nil || req.ModifiedBefore != nil ||
		req.CreatedAfter != nil || req.CreatedBefore != nil ||
		req.MinSizeBytes != nil || req.MaxSizeBytes != nil
}

// applyFileSearchFilters copies the (already validated) filter members onto
// the engine options. A present bound sets its presence flag, so a zero
// instant or 0 bytes is a real bound.
func applyFileSearchFilters(req gen.FileSearchRequest, opts *filegrep.Options) {
	if req.FileTypes != nil {
		for _, t := range *req.FileTypes {
			opts.FileTypes = append(opts.FileTypes, string(t))
		}
	}
	if req.ModifiedAfter != nil {
		opts.ModifiedAfter, opts.HasModifiedAfter = *req.ModifiedAfter, true
	}
	if req.ModifiedBefore != nil {
		opts.ModifiedBefore, opts.HasModifiedBefore = *req.ModifiedBefore, true
	}
	if req.CreatedAfter != nil {
		opts.CreatedAfter, opts.HasCreatedAfter = *req.CreatedAfter, true
	}
	if req.CreatedBefore != nil {
		opts.CreatedBefore, opts.HasCreatedBefore = *req.CreatedBefore, true
	}
	if req.MinSizeBytes != nil {
		opts.MinSizeBytes, opts.HasMinSizeBytes = *req.MinSizeBytes, true
	}
	if req.MaxSizeBytes != nil {
		opts.MaxSizeBytes, opts.HasMaxSizeBytes = *req.MaxSizeBytes, true
	}
}

// applyFileSearchFilterStats adds the filter counts to the response: the
// type and date/size rejection counts while any type, date or size filter is
// set, and files_without_created_date exactly when a created bound is set
// (possibly 0). A search with no filter gets none of these keys.
func applyFileSearchFilterStats(resp *gen.FileSearchResponse, opts filegrep.Options, stats filegrep.Stats) {
	if !opts.HasFilter() {
		return
	}
	filteredType := stats.FilesFilteredType
	resp.Stats.FilesFilteredType = &filteredType
	filteredMeta := stats.FilesFilteredMetadata
	resp.Stats.FilesFilteredMetadata = &filteredMeta
	if opts.HasCreatedBound() {
		withoutCreated := stats.FilesWithoutCreatedDate
		resp.Stats.FilesWithoutCreatedDate = &withoutCreated
	}
}

// fileSearchPreOpenHook is a test seam: when set, it is called with the host
// path of a file just before the filters' safe open of that file (the
// creation-date read), so a test can change the file's kind at exactly that
// moment. Production never sets it. A test stores its function with Swap and
// restores the previous value when done.
var fileSearchPreOpenHook atomic.Pointer[func(hostPath string)]

// fileSearchOpener builds the engine's safe-open capability for a Library
// root: the carve-out guard's check and one non-blocking open through the
// admitted os.Root (tools.RegularOpenerFor), with names relative to the
// scoped root prefixed by scope. nil when the guard has no such capability.
func fileSearchOpener(hostAbs string, guarded fs.FS, bound *os.Root, scope string) filegrep.RegularOpener {
	open := tools.RegularOpenerFor(guarded, bound)
	if open == nil {
		return nil
	}
	return func(name string) (fs.File, error) {
		full := name
		if scope != "" {
			if !fs.ValidPath(name) {
				return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
			}
			full = path.Join(scope, name)
		}
		if hook := fileSearchPreOpenHook.Load(); hook != nil {
			(*hook)(filepath.Join(hostAbs, filepath.FromSlash(full)))
		}
		return open(full)
	}
}

// fileSearchScopedFS is fs.Sub over a guarded root that also answers Stat
// through the guard's own Stat. fs.Sub's result has no Stat method, so the
// engine's metadata read would otherwise fall back to a full Open of the
// file — an open that can wait on a special file. ReadDir and ReadFile go
// through the sub-tree exactly as before.
type fileSearchScopedFS struct {
	sub    fs.FS
	parent fs.FS
	prefix string
}

func newFileSearchScopedFS(parent fs.FS, prefix string) (fs.FS, error) {
	sub, err := fs.Sub(parent, prefix)
	if err != nil {
		return nil, err
	}
	return fileSearchScopedFS{sub: sub, parent: parent, prefix: prefix}, nil
}

func (s fileSearchScopedFS) Open(name string) (fs.File, error) { return s.sub.Open(name) }

func (s fileSearchScopedFS) ReadDir(name string) ([]fs.DirEntry, error) {
	return fs.ReadDir(s.sub, name)
}

func (s fileSearchScopedFS) ReadFile(name string) ([]byte, error) { return fs.ReadFile(s.sub, name) }

func (s fileSearchScopedFS) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	return fs.Stat(s.parent, path.Join(s.prefix, name))
}
