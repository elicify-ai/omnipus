// Omnipus — POST /api/v1/library/{workspace_id}/files/search: the bounded,
// index-free file search over a plain folder or mount
// (docs/internal/specs/unified-search-and-grep-spec.md workstream B/C, US-2,
// FR-003/014/016/017/018/021, MV-1/3/3a/5/11, BDD B).
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/filegrep"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/library"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// ---------------------------------------------------------------------------
// WHAT THIS FILE IS
//
// pkg/filegrep (frozen reference engine, ADR-081 phase 0) searches file
// names/paths always and text-file content under hard bounds, across one or
// more confined roots handed to it as fs.FS — "confinement is the CALLER's
// job" per that package's own doc. This file is that caller for the human
// surface: it resolves a workspace's Library scope (the work tree, or one of
// its mounts, or a subdirectory of either) into the []filegrep.Root list,
// maps the wire request/response, and applies the two governance layers the
// spec requires (MV-11's shared walk semaphore, the knowledge-retrieval-class
// rate limiter) before ever touching disk.
//
// Pattern followed throughout: rest_knowledge_find.go's handler shape, and
// the Library taxonomy (mapLibraryErr, library.CleanRelPath,
// a.openLibraryRoot) already established across rest_library.go — this file
// does not invent a second error-mapping convention.
// ---------------------------------------------------------------------------

// filesSearchWalkSlotWait is how long the REST path waits for a free walk
// slot before answering 429 (MV-11's "brief try"). Short and fixed: the SPA
// already auto-retries once after 500ms on a 429 (spec MV-11), so this only
// needs to smooth over a slot freeing up a moment later, not to queue a
// caller for any meaningful time.
const filesSearchWalkSlotWait = 150 * time.Millisecond

// fileSearchMaxGlobItems / fileSearchMaxGlobLength are the contract's
// include_globs/exclude_globs maxItems/maxLength bounds
// (contracts/components/schemas/FileSearchRequest.yaml). Neither filegrep nor
// Options.Limits.Normalize enforces them — see validateFileSearchGlobs — so
// the handler is the only place these are checked; they must stay in sync
// with the contract by hand (not generated).
//
// fileSearchMaxQueryLength / fileSearchMaxPathLength are the contract's
// query/path maxLength bounds (F4, 2026-09-08 code review). Same story as the
// globs above: decodeAndValidate's schema pass is opt-in
// (gateway.validate_inbound defaults false), and neither filegrep nor
// Options.Limits.Normalize bounds the length of the query string or the scope
// path — an over-long query goes straight into a regex compile and a
// per-line scan, burning a shared MV-11 walk slot for its full deadline.
const (
	fileSearchMaxGlobItems  = 32
	fileSearchMaxGlobLength = 512

	fileSearchMaxQueryLength = 1024
	fileSearchMaxPathLength  = 4096
)

// filegrepSearchFn is a swappable seam over filegrep.Search, mirroring this
// codebase's established swappable-seam convention for test observability
// (e.g. pkg/session's sessionLockAcquireFn/sessionLockReleaseFn — see
// CLAUDE.md's session-locking section). Production never reassigns it; the
// ConcurrencyCapAndCancel test substitutes a controllable stand-in so it can
// prove client-disconnect cancellation (r.Context() propagating into the
// engine call) deterministically, without depending on real walk timing.
var filegrepSearchFn = filegrep.Search

func (a *restAPI) handleLibraryFilesSearch(w http.ResponseWriter, r *http.Request, workspaceID string) {
	if !workspace.Exists(a.homePath, workspaceID) {
		jsonErr(w, http.StatusNotFound, "workspace not found")
		return
	}

	raw, ok := readFileSearchBody(w, r)
	if !ok {
		return
	}
	var req gen.FileSearchRequest
	// #2205 D-8: an unknown member (a misspelt filter) is refused in both
	// validation modes, never silently dropped into an unfiltered search.
	if !decodeAndValidateStrict(w, r, "FileSearchRequest", &req, a.agentLoop.GetConfig().Gateway.ValidateInbound) {
		return
	}
	// #2205 D-16: an omitted or null query is refused under both validation
	// settings; the generated type alone cannot tell it from "".
	if !fileSearchQueryPresent(raw) {
		jsonErr(w, http.StatusBadRequest, fileSearchQueryMissingMsg)
		return
	}

	query := strings.TrimSpace(req.Query)
	// F4 (2026-09-08 code review): the contract's query maxLength:1024
	// (contracts/components/schemas/FileSearchRequest.yaml) is enforced HERE,
	// unconditionally — decodeAndValidate's schema pass above only runs when
	// gateway.validate_inbound is true (default false), and neither
	// fileSearchOptionsFromRequest nor filegrep.Limits.Normalize bounds the
	// query's length. Left unenforced, an over-long query — especially with
	// regex:true — goes straight into a regex compile and a per-line scan,
	// burning a shared MV-11 walk slot for its full deadline on a request the
	// contract already says to reject.
	if len(query) > fileSearchMaxQueryLength {
		jsonErr(w, http.StatusBadRequest,
			fmt.Sprintf("query must not exceed %d characters", fileSearchMaxQueryLength))
		return
	}
	req.Query = query

	// The contract's include_globs/exclude_globs maxItems/maxLength bounds
	// (contracts/components/schemas/FileSearchRequest.yaml) are enforced HERE,
	// unconditionally — decodeAndValidate's schema pass above only runs when
	// gateway.validate_inbound is true (default false), and neither
	// fileSearchOptionsFromRequest nor filegrep.Limits.Normalize clamps glob
	// count or length (Normalize only clamps files/bytes/matches/depth/
	// deadline/output). Left unenforced, an over-large glob list turns every
	// visited file into O(len(include)+len(exclude)) doublestar.Match calls
	// (filegrep's globAllowed), which can burn a shared MV-11 walk slot for
	// its full deadline.
	if err := validateFileSearchGlobs(req.IncludeGlobs, req.ExcludeGlobs); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}

	// F4: path had no length bound in the contract or the handler at all — the
	// same unenforced-length gap through a second field. maxLength:4096 is now
	// declared on the contract's path property; enforced here for the same
	// reason as query and the globs above.
	if req.Path != nil && len(*req.Path) > fileSearchMaxPathLength {
		jsonErr(w, http.StatusBadRequest,
			fmt.Sprintf("path must not exceed %d characters", fileSearchMaxPathLength))
		return
	}

	if err := validateFileSearchFilters(req); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if query == "" && !fileSearchHasFilter(req) {
		jsonErr(w, http.StatusBadRequest, fileSearchEmptyWordsMsg)
		return
	}

	pathParam := ""
	if req.Path != nil {
		pathParam = *req.Path
	}
	rel, err := library.CleanRelPath(pathParam)
	if err != nil {
		mapLibraryErr(w, "files search", workspaceID, err)
		return
	}

	// Same class as the sibling knowledge-retrieval routes (MV-11, FR-017):
	// it draws on the same knowledge read budget (knowledgeRateLimits), kept
	// per signed-in account per workspace, so a runaway search in one
	// workspace never starves another.
	if !a.allowKnowledgeRetrieval(w, r, workspaceID, knowledgeRead) {
		return
	}

	opts := fileSearchOptionsFromRequest(req)

	release, ok := AcquireFilegrepWalkSlot(r.Context(), filesSearchWalkSlotWait)
	if !ok {
		w.Header().Set("Retry-After", "1")
		jsonErr(w, http.StatusTooManyRequests, "too many concurrent file searches — retry shortly")
		return
	}
	defer release()

	libRoot, ok := a.openLibraryRoot(w, workspaceID, "files search")
	if !ok {
		return
	}
	defer func() {
		if closeErr := libRoot.Close(); closeErr != nil {
			logger.WarnCF("rest", "files search: close library root failed",
				map[string]any{"workspace_id": workspaceID, "error": closeErr.Error()})
		}
	}()

	// StatDir both confirms rel exists as a directory AND exercises the SAME
	// os.Root confinement check every other Library operation relies on
	// (symlink escape ⇒ ErrOutsideRoot ⇒ 403 via mapLibraryErr) — the scope
	// is validated through the existing, tested taxonomy before this handler
	// ever opens its own roots below.
	if _, statErr := libRoot.StatDir(rel); statErr != nil {
		mapLibraryErr(w, "files search", workspaceID, statErr)
		return
	}

	roots, closeRoots, rootLost, buildErr := buildFileSearchRoots(a.homePath, workspaceID, libRoot, rel)
	defer closeRoots()
	if buildErr != nil {
		// L8 (2026-09-09 code review): StatDir just confirmed rel resolves
		// inside the confined root, but that does NOT mean every buildErr
		// from here on is "a root going away in the gap between the two" —
		// buildFileSearchRoots also returns errors from workspace.SafeWorkDir
		// and fspolicy.EffectiveFSPolicy (building this request's own
		// carve-out guard) and fs.Sub, none of which are a root disappearing.
		// Conflating them meant a SECURITY-POLICY construction failure was
		// logged as "root unreachable" — a wrong diagnosis for whoever reads
		// the log. errFileSearchRootUnreachable marks the one class that
		// really is a root going away (an os.OpenRoot failure); everything
		// else is a construction/policy failure and is logged as such. The
		// caller-visible answer is the same honest refusal either way (zero
		// hits, truncated:true) — root_lost remains the closest documented
		// wire reason for "this search did not run to completion and the
		// gap is not a normal empty result" (FR-021); the contract has no
		// separate enum value for a policy-construction failure, so this
		// fix stays internal (log attribution + the error classification
		// itself) rather than changing the wire response.
		if errors.Is(buildErr, errFileSearchRootUnreachable) {
			logger.WarnCF("rest", "files search: root unreachable building search roots",
				map[string]any{"workspace_id": workspaceID, "path": rel, "error": buildErr.Error()})
		} else {
			logger.WarnCF("rest", "files search: failed to construct search roots (policy or setup failure, not a root loss)",
				map[string]any{"workspace_id": workspaceID, "path": rel, "error": buildErr.Error()})
		}
		jsonOK(w, emptyFileSearchResponse(opts))
		return
	}

	result, searchErr := filegrepSearchFn(r.Context(), roots, opts)
	if searchErr != nil {
		// filegrep.Search's error return is reserved for a bad pattern —
		// either a regex compile failure OR a malformed include_globs/
		// exclude_globs entry (pkg/filegrep/filegrep.go's validateGlobs) —
		// every other outcome, including every budget stop and a lost root,
		// is expressed in Result instead. L9 (2026-09-09 code review): both
		// used to be reported here as "invalid regex pattern", which
		// misdirects a caller who mistyped a GLOB to the wrong field
		// entirely; the underlying message still rode along, so it misled
		// rather than hid the cause, but a glob problem should say glob.
		if isFileSearchGlobError(searchErr) {
			jsonErr(w, http.StatusBadRequest, "invalid glob pattern: "+searchErr.Error())
		} else {
			jsonErr(w, http.StatusBadRequest, "invalid regex pattern: "+searchErr.Error())
		}
		return
	}

	resp := fileSearchResponseFromResult(result)
	applyFileSearchFilterStats(&resp, opts, result.Stats)
	// F2/F3 (2026-09-08 code review): a mount that could not even be OPENED —
	// its store was unreadable/malformed, or its target volume detached — was
	// silently dropped from roots above; the search then ran to completion
	// over whatever WAS opened and reported truncated:false, indistinguishable
	// from "nothing matched". root_lost's own contract
	// (FileSearchResponse.yaml) already covers exactly this: "the walk root OR
	// A MOUNT ROOT became unreadable". The engine's own reason wins when it set
	// one (MV-3a's established layering: an outer signal only fills in when
	// the inner one is silent) — a real budget stop is still the more specific
	// and more useful thing to report.
	if rootLost && !resp.Truncated {
		reason := gen.FileSearchResponseTruncatedReasonRootLost
		resp.Truncated = true
		resp.TruncatedReason = &reason
	}
	jsonOK(w, resp)
}

// errFileSearchRootUnreachable marks a buildFileSearchRoots failure as a
// genuine "the root went away between StatDir and here" case — an
// os.OpenRoot call failing on the work tree or an explicitly-scoped mount's
// target (a detached volume, a renamed folder). L8 (2026-09-09 code review):
// buildFileSearchRoots also fails for reasons that are NOT a root going
// away — workspace.SafeWorkDir on a malformed id, fspolicy.EffectiveFSPolicy
// building this request's own security-carve-out guard, and fs.Sub scoping
// into a subdirectory — and those must never be reported (even internally)
// as "the folder became unreadable". See buildFileSearchRoots' call sites
// for which failures are wrapped with this and which are not.
var errFileSearchRootUnreachable = errors.New("files search: root became unreachable")

// isFileSearchGlobError reports whether searchErr is filegrep's own
// validateGlobs failure rather than a regex compile failure. L9 (2026-09-09
// code review): filegrep.Search's single error return covers two distinct
// causes — a malformed include_globs/exclude_globs entry
// (pkg/filegrep/filegrep.go's validateGlobs, message shape "filegrep: %s
// contains an invalid pattern %q") and a bad regexp.Compile pattern — and
// this REST layer previously labeled both "invalid regex pattern". filegrep
// exports no distinguishing sentinel/type for the two (it is owned and
// frozen separately, ADR-081 phase 0), so this recognizes validateGlobs'
// one stable, always-present prefix instead of guessing from the message's
// tail, which is caller-supplied and therefore not safe to key off of.
func isFileSearchGlobError(err error) bool {
	msg := err.Error()
	return strings.HasPrefix(msg, "filegrep: include_globs contains an invalid pattern") ||
		strings.HasPrefix(msg, "filegrep: exclude_globs contains an invalid pattern")
}

// validateFileSearchGlobs enforces the contract's include_globs/
// exclude_globs maxItems:fileSearchMaxGlobItems / maxLength:
// fileSearchMaxGlobLength bounds unconditionally — independent of
// gateway.validate_inbound (decodeAndValidate's schema pass is entirely
// opt-in, see its fast path). Unlike every bound in filegrep.Limits, glob
// count and per-glob length are never touched by Options.Limits.Normalize,
// so this is the only enforcement point for them.
func validateFileSearchGlobs(include, exclude *[]string) error {
	for _, group := range []struct {
		field string
		globs *[]string
	}{
		{"include_globs", include},
		{"exclude_globs", exclude},
	} {
		if group.globs == nil {
			continue
		}
		if len(*group.globs) > fileSearchMaxGlobItems {
			return fmt.Errorf("%s must not contain more than %d entries", group.field, fileSearchMaxGlobItems)
		}
		for _, g := range *group.globs {
			if len(g) > fileSearchMaxGlobLength {
				return fmt.Errorf("%s entries must not exceed %d characters", group.field, fileSearchMaxGlobLength)
			}
		}
	}
	return nil
}

// fileSearchOptionsFromRequest maps the wire request onto filegrep.Options.
// Every field is a downward-only override (MV-3); Normalize (called inside
// filegrep.Search) fills in defaults and clamps over-asks, and the response's
// limits_applied echoes what was actually applied.
func fileSearchOptionsFromRequest(req gen.FileSearchRequest) filegrep.Options {
	opts := filegrep.Options{
		Query: req.Query,
		Case:  filegrep.CaseSmart,
	}
	if req.Regex != nil {
		opts.Regex = *req.Regex
	}
	if req.Case != nil {
		switch *req.Case {
		case gen.FileSearchRequestCaseSensitive:
			opts.Case = filegrep.CaseSensitive
		case gen.FileSearchRequestCaseInsensitive:
			opts.Case = filegrep.CaseInsensitive
		default:
			opts.Case = filegrep.CaseSmart
		}
	}
	if req.IncludeHidden != nil {
		opts.IncludeHidden = *req.IncludeHidden
	}
	if req.MatchAllWords != nil {
		opts.MatchAllWords = *req.MatchAllWords
	}
	if req.IncludeGlobs != nil {
		opts.IncludeGlobs = *req.IncludeGlobs
	}
	if req.ExcludeGlobs != nil {
		opts.ExcludeGlobs = *req.ExcludeGlobs
	}
	if req.ContextLines != nil {
		opts.ContextLines = *req.ContextLines
	}
	applyFileSearchFilters(req, &opts)
	if l := req.Limits; l != nil {
		if l.Files != nil {
			opts.Limits.Files = *l.Files
		}
		if l.Bytes != nil {
			opts.Limits.Bytes = int64(*l.Bytes)
		}
		if l.Matches != nil {
			opts.Limits.Matches = *l.Matches
		}
		if l.MatchesPerFile != nil {
			opts.Limits.MatchesPerFile = *l.MatchesPerFile
		}
		if l.Depth != nil {
			opts.Limits.Depth = *l.Depth
		}
		if l.DeadlineMs != nil {
			opts.Limits.Deadline = time.Duration(*l.DeadlineMs) * time.Millisecond
		}
		if l.OutputBytes != nil {
			opts.Limits.OutputBytes = *l.OutputBytes
		}
	}
	return opts
}

// fileSearchHitWire aliases gen.FileSearchResponse.Hits' element type — an
// oapi-codegen-inlined anonymous struct (the schema's `items: $ref` to
// FileSearchHit.yaml is generated inline here rather than reusing the
// separately generated gen.FileSearchHit) — so this file can build hits by
// name instead of respelling the literal at every call site. A type ALIAS
// (`=`), not a new type: it and the generated field remain the identical
// type, so it carries no separate wire-format identity of its own
// (Constraint #8). Mirrors browser_ws.go's browserTabWire /
// rest_executor_preview.go's executorPreviewDroppedArg convention.
type fileSearchHitWire = struct { // not-wire-format: type alias of the generated gen.FileSearchResponse.Hits element shape, not a new wire type
	ContextAfter  *[]string                           `json:"context_after,omitempty"`
	ContextBefore *[]string                           `json:"context_before,omitempty"`
	CreatedAt     *time.Time                          `json:"created_at,omitempty"`
	Excerpt       *string                             `json:"excerpt,omitempty"`
	IsDir         *bool                               `json:"is_dir,omitempty"`
	Line          *int                                `json:"line,omitempty"`
	MatchCount    *int                                `json:"match_count,omitempty"`
	MatchKind     gen.FileSearchResponseHitsMatchKind `json:"match_kind"`
	ModifiedAt    *time.Time                          `json:"modified_at,omitempty"`
	Path          string                              `json:"path"`
	SizeBytes     *int64                              `json:"size_bytes,omitempty"`
}

// fileSearchResponseFromResult maps a filegrep.Result onto the wire
// FileSearchResponse. hits is always a non-nil, possibly-empty slice (MV-5:
// arrays are always [], never null).
func fileSearchResponseFromResult(result filegrep.Result) gen.FileSearchResponse {
	resp := gen.FileSearchResponse{
		Truncated: result.Truncated,
		Hits:      make([]fileSearchHitWire, 0, len(result.Hits)),
	}
	if result.Truncated {
		reason := gen.FileSearchResponseTruncatedReason(string(result.TruncatedReason))
		resp.TruncatedReason = &reason
		// Finding F-C: TruncatedRoot names the FIRST root that died, when
		// root_lost fired over more than one root — see filegrep.Result's
		// own doc comment. Empty for every other reason and for a
		// single-root search, so it stays omitted rather than sent as "".
		if result.TruncatedReason == filegrep.ReasonRootLost && result.TruncatedRoot != "" {
			truncatedRoot := result.TruncatedRoot
			resp.TruncatedRoot = &truncatedRoot
		}
	}
	for _, h := range result.Hits {
		resp.Hits = append(resp.Hits, fileSearchHitFromEngine(h))
	}

	applyFileSearchLimits(&resp, result.LimitsApplied)

	resp.Stats.FilesVisited = result.Stats.FilesVisited
	resp.Stats.BytesScanned = int(result.Stats.BytesScanned)
	resp.Stats.FilesSkippedProblems = result.Stats.FilesSkippedProblems
	resp.Stats.FilesPrunedIgnored = result.Stats.FilesPrunedIgnored
	resp.Stats.FilesSkippedPerFileCap = result.Stats.FilesSkippedFileCap
	resp.Stats.HitsCappedPerFile = result.Stats.HitsCappedPerFile
	dirsVisited := result.Stats.DirsVisited
	resp.Stats.DirsVisited = &dirsVisited
	filesFilteredGlob := result.Stats.FilesFilteredGlob
	resp.Stats.FilesFilteredGlob = &filesFilteredGlob
	// Findings F-A / F-E: surfaced the same optional, backward-compatible
	// way as dirs_visited/files_filtered_glob above.
	filesSkippedBinary := result.Stats.FilesSkippedBinary
	resp.Stats.FilesSkippedBinary = &filesSkippedBinary
	ignoreFilesUnreadable := result.Stats.IgnoreFilesUnreadable
	resp.Stats.IgnoreFilesUnreadable = &ignoreFilesUnreadable
	// Finding C1 (pkg/filegrep, 2026-09-09): a file whose content scan was
	// abandoned because a single line grew past the engine's per-line cap
	// (the fix for an OOM: a newline-free file used to be read entirely
	// into memory) is a whole file silently not fully searched — the same
	// "answered complete when it wasn't" shape I4 fixes for a dropped
	// mount, just at file granularity instead of root granularity. Surfaced
	// the same optional, backward-compatible way as its siblings above.
	filesSkippedLongLine := result.Stats.FilesSkippedLongLine
	resp.Stats.FilesSkippedLongLine = &filesSkippedLongLine

	return resp
}

// fileSearchHitFromEngine converts one filegrep.Hit to its wire shape.
// match_kind converts by a direct string cast rather than a switch: both
// filegrep.MatchKind and gen.FileSearchResponseHitsMatchKind are documented
// to share the exact "name"/"content" wire values (MV-14), so a switch would
// only be a second place for the two enums to silently drift apart.
func fileSearchHitFromEngine(h filegrep.Hit) fileSearchHitWire {
	out := fileSearchHitWire{
		Path:      h.Path,
		MatchKind: gen.FileSearchResponseHitsMatchKind(string(h.Kind)),
	}
	if h.IsDir {
		isDir := true
		out.IsDir = &isDir
	}
	if h.Kind == filegrep.KindContent {
		line := h.Line
		out.Line = &line
	}
	if h.Excerpt != "" {
		excerpt := h.Excerpt
		out.Excerpt = &excerpt
	}
	if len(h.ContextBefore) > 0 {
		cb := append([]string(nil), h.ContextBefore...)
		out.ContextBefore = &cb
	}
	if len(h.ContextAfter) > 0 {
		ca := append([]string(nil), h.ContextAfter...)
		out.ContextAfter = &ca
	}
	// KB-7b/KB-6a: MatchCount is only ever set by the engine on a collapsed
	// match_all_words hit (h.MatchCount > 0 exactly then — see filegrep's
	// own Hit.MatchCount doc). Zero means "not applicable" on both sides of
	// this boundary, so it stays omitted rather than sent as 0.
	if h.MatchCount > 0 {
		matchCount := h.MatchCount
		out.MatchCount = &matchCount
	}
	// #2205 D-6: a file hit carries its size and modified time; the engine
	// sets Created only while the request has a created bound. A directory
	// hit carries none of them. Times are sent in UTC.
	if !h.IsDir && !h.ModTime.IsZero() {
		size := h.Size
		out.SizeBytes = &size
		modified := h.ModTime.UTC()
		out.ModifiedAt = &modified
		if !h.Created.IsZero() {
			created := h.Created.UTC()
			out.CreatedAt = &created
		}
	}
	return out
}

// applyFileSearchLimits copies a filegrep.Limits (already Normalize()d) onto
// the response's limits_applied echo (R2-MIN-007's clamp disclosure).
func applyFileSearchLimits(resp *gen.FileSearchResponse, lim filegrep.Limits) {
	resp.LimitsApplied.Files = lim.Files
	resp.LimitsApplied.Bytes = int(lim.Bytes)
	resp.LimitsApplied.Matches = lim.Matches
	resp.LimitsApplied.MatchesPerFile = lim.MatchesPerFile
	resp.LimitsApplied.Depth = lim.Depth
	resp.LimitsApplied.DeadlineMs = int(lim.Deadline / time.Millisecond)
	resp.LimitsApplied.OutputBytes = lim.OutputBytes
}

// emptyFileSearchResponse builds the honest root_lost answer for the rare
// race where StatDir confirms a scope resolves inside the confined root but
// this handler's own root construction fails moments later (FR-021: visible,
// never a quiet empty result).
func emptyFileSearchResponse(opts filegrep.Options) gen.FileSearchResponse {
	reason := gen.FileSearchResponseTruncatedReasonRootLost
	resp := gen.FileSearchResponse{
		Truncated:       true,
		TruncatedReason: &reason,
		Hits:            []fileSearchHitWire{},
	}
	applyFileSearchLimits(&resp, opts.Limits.Normalize())
	return resp
}

// buildFileSearchRoots resolves rel (already CleanRelPath-cleaned and
// StatDir-confirmed by the caller to exist as a directory inside libRoot)
// into the []filegrep.Root list filegrep.Search walks, plus a func that
// releases every filesystem handle this call opened.
//
// CONFINEMENT MECHANISM (FR-014): every fs.FS handed to filegrep is backed by
// its own, independently opened Go 1.24+ os.Root — the exact primitive
// library.OpenRoot itself uses (pkg/library/root.go: "Every operation goes
// through a Go 1.24+ os.Root ... os.Root refuses any path whose resolution —
// including through a symlink — would leave the root, at the syscall/path-
// walk level"). pkg/library does not export an accessor onto its internal
// os.Root or its mount map, so this function opens a SECOND, independently
// confined os.Root at the identical directory — workspace.SafeWorkDir for
// the work tree, or the mount's already realpath-resolved HostPath (read via
// libRoot.MountAt, so it is the SAME resolved path library.Root itself
// trusts) for a mount — and takes ITS .FS() (stdlib, Go 1.24+). Two live
// os.Root handles open on the same directory are ordinary and independently
// confined; opening a second one does not loosen what the first already
// enforces, and libRoot's own StatDir call (in the caller, above) has
// already exercised that confinement against rel before this function is
// reached at all. This is NEVER os.DirFS on a raw host path: os.DirFS
// performs no containment check whatsoever (a path resolving through a
// symlink escapes silently), which is exactly the CWE-357 TOCTOU class
// os.Root exists to close — see pkg/library/root.go's own package doc for
// the identical reasoning applied to this same confinement primitive.
//
// A path scoped inside a mount searches ONLY that mount (Root.Name == rel,
// so hits report the mount-prefixed workspace-relative path — US-2 AS-3,
// test 21). An unscoped request (rel == "") searches the plain work tree AND
// appends every mount as its own Root: mirroring library.openMountRoots'
// documented precedent, a mount whose target cannot currently be opened
// (detached volume, renamed folder) is SKIPPED rather than failing the whole
// search, so one broken mount never takes a whole-workspace search offline.
// An EXPLICITLY mount-scoped request to a broken mount instead fails earlier,
// at the caller's StatDir check: library.Root.resolve falls back to the
// (symlink-refusing) plain root for a mount with no open root, which os.Root
// reports as escaping/missing — mapLibraryErr turns that into a visible HTTP
// error rather than reaching this function at all.
//
// # The secret set is subtracted from every root
//
// An os.Root confines the walk to one host directory; it says nothing about
// WHICH files inside it a caller may see. Every root built here is therefore
// wrapped in tools.GuardCarveOuts — the SAME guard pkg/tools' `grep` applies
// to its own roots, delegating to the same fspolicy.IsCarveOut predicate
// ResolvePath consults, so the agent surface and the human search bar cannot
// disagree about what a secret is.
//
// Without it, a mount on an ANCESTOR of $OMNIPUS_HOME — warn-and-allow per
// workspace.CheckMountTarget, which hard-refuses only a target inside
// $OMNIPUS_HOME — makes credentials.json, master.key, cli.token, auth.json,
// the config backups, entities/ and system/audit.jsonl greppable through this
// endpoint, excerpt lines and all. That shape is a first-class supported
// installation ($OMNIPUS_HOME is an env var; /srv/omnipus with a mount on
// /srv is as valid as ~/.omnipus), and CheckMountTarget's warning promises the
// operator that "the installation's own secrets remain protected independently
// of this mount".
//
// The policy's WorkDir is this workspace's own work tree, so IsCarveOut's
// own-tree exception keeps the workspace's own files searchable while every
// OTHER workspace's work tree stays denied — the same posture a re-rooted
// workspace turn gets from pkg/tools.
// The bool return (rootLost) is F2/F3/I4's honesty signal (2026-09-08/09
// code review): true when the FULL set of roots this workspace should have
// searched could not be built — the mount store was unreadable/malformed
// (F2), an individual mount's target could not be opened (F3), or the mount
// store silently DROPPED a recorded entry that failed Mount.Validate() or
// duplicated a name while still reporting ok=true (I4) — even though the
// function itself still succeeds with whatever roots it COULD open, so a
// broken mount never takes a whole-workspace search offline (see the doc
// above). Without this signal the caller's response reported
// truncated:false — indistinguishable from "nothing matched" — while up to
// two thirds of the corpus was silently never opened. root_lost's own
// documented meaning already covers exactly this ("the walk root or a
// mount root became unreadable"); the caller decides how to fold it into
// the wire response.
func buildFileSearchRoots(homePath, workspaceID string, libRoot *library.Root, rel string) ([]filegrep.Root, func(), bool, error) {
	var opened []*os.Root
	closeAll := func() {
		for _, r := range opened {
			if err := r.Close(); err != nil {
				logger.WarnCF("rest", "files search: close root failed",
					map[string]any{"workspace_id": workspaceID, "error": err.Error()})
			}
		}
	}

	workDirPath, err := workspace.SafeWorkDir(homePath, workspaceID)
	if err != nil {
		return nil, closeAll, false, fmt.Errorf("resolve work dir: %w", err)
	}

	// Built once, before any root, and shared by every one of them — a policy
	// that cannot be built is a hard stop, never a search that proceeds
	// unguarded. The caller renders this as an empty, root-lost answer rather
	// than as hits.
	policy, err := fspolicy.EffectiveFSPolicy(
		context.Background(), workDirPath, "", true, homePath, "", workspaceID)
	if err != nil {
		return nil, closeAll, false, fmt.Errorf("resolve filesystem policy: %w", err)
	}

	if _, target, _, ok := libRoot.MountAt(rel); ok {
		mr, mErr := os.OpenRoot(target)
		if mErr != nil {
			return nil, closeAll, false, fmt.Errorf("open mount root: %w: %w", errFileSearchRootUnreachable, mErr)
		}
		opened = append(opened, mr)
		// Guarded at the mount's own root, then narrowed: fs.Sub prefixes
		// every name back onto the guard, so the carve-out still judges the
		// full host path no matter how deep the scope reaches — and the
		// .gitignore reads LoadAncestorIgnore performs go through it too,
		// with the root's safe open (fileSearchIgnoreFS).
		mfs := tools.GuardCarveOuts(target, mr.FS(), policy)
		_, rest, _ := strings.Cut(rel, "/")
		opener := fileSearchOpener(target, mfs, mr, rest)
		var ancestor []filegrep.AncestorIgnoreLayer
		if rest != "" {
			// The unreadable-ancestor-ignore-file count (finding F-E) is
			// discarded here, same as pkg/tools/grep.go's own call sites: an
			// ancestor .gitignore/.ignore that fails to read degrades to
			// "no additional rules from that file", identical to a missing
			// one, and filegrep's within-walk unreadable-ignore-file
			// counting (Stats.IgnoreFilesUnreadable) already covers the
			// common case for THIS request's own scope.
			ancestor, _ = filegrep.LoadAncestorIgnore(fileSearchIgnoreFS{open: fileSearchOpener(target, mfs, mr, "")}, rest)
			sub, subErr := newFileSearchScopedFS(mfs, rest)
			if subErr != nil {
				closeAll()
				return nil, func() {}, false, fmt.Errorf("scope mount to %q: %w", rest, subErr)
			}
			mfs = sub
		}
		return []filegrep.Root{{
			Name: rel, FS: mfs,
			ScopePrefix: rest, AncestorIgnore: ancestor,
			OpenRegular: opener,
		}}, closeAll, false, nil
	}

	wr, err := os.OpenRoot(workDirPath)
	if err != nil {
		return nil, closeAll, false, fmt.Errorf("open work root: %w: %w", errFileSearchRootUnreachable, err)
	}
	opened = append(opened, wr)
	wfs := tools.GuardCarveOuts(workDirPath, wr.FS(), policy)
	wOpener := fileSearchOpener(workDirPath, wfs, wr, rel)
	name := rel
	var wsAncestor []filegrep.AncestorIgnoreLayer
	if rel != "" {
		wsAncestor, _ = filegrep.LoadAncestorIgnore(fileSearchIgnoreFS{open: fileSearchOpener(workDirPath, wfs, wr, "")}, rel)
		sub, subErr := newFileSearchScopedFS(wfs, rel)
		if subErr != nil {
			closeAll()
			return nil, func() {}, false, fmt.Errorf("scope work tree to %q: %w", rel, subErr)
		}
		wfs = sub
	}
	roots := []filegrep.Root{{
		Name: name, FS: wfs,
		ScopePrefix: rel, AncestorIgnore: wsAncestor,
		OpenRegular: wOpener,
	}}

	rootLost := false
	if rel == "" {
		mounts, ok, droppedInvalid := workspace.LoadMountsWithDropStatus(homePath, workspaceID)
		if !ok {
			// F2: the mount store exists but could not be read/parsed, or its
			// workspace_id disagreed with the filename — loadMountStore
			// already WARNs for the specific reason (pkg/workspace/
			// mountstore.go). Every mount this workspace has is therefore
			// invisible to this search: the work tree alone is not the whole
			// scope a caller asked for.
			rootLost = true
		}
		if droppedInvalid {
			// I4 (2026-09-09 code review): loadMountStore silently drops any
			// recorded entry that fails Mount.Validate() or duplicates an
			// earlier name, yet still returns ok=true for the entries that
			// survive (pkg/workspace/mountstore.go). Before this, ok=true
			// gave this handler no way to tell "this workspace has no such
			// mounts" apart from "this workspace's mounts.json named more
			// mounts than were actually opened" — a search that never
			// touched a dropped mount still answered truncated:false,
			// byte-identical to a complete search of every recorded mount.
			// LoadMountsWithDropStatus's third return closes exactly that
			// gap; it already WARNs with the offending entry's own name/
			// host_path, so only the honesty signal is added here.
			logger.WarnCF("rest", "files search: mount store dropped at least one recorded mount, search is incomplete",
				map[string]any{"workspace_id": workspaceID})
			rootLost = true
		}
		for _, m := range mounts {
			if m.Name == "" || m.HostPath == "" {
				// Defence in depth: loadMountStore's own Mount.Validate()
				// already guarantees LoadMounts(WithDropStatus) never
				// returns an entry shaped like this, so this branch should
				// be unreachable. If it ever fires anyway, the mount is
				// still skipped rather than searched — I4's same reasoning
				// applies: skipped is not searched, so the caller must
				// still learn the scope was not fully covered.
				logger.WarnCF("rest", "files search: mount has empty name or host_path, skipping",
					map[string]any{"workspace_id": workspaceID, "mount": m.Name})
				rootLost = true
				continue
			}
			mr, mErr := os.OpenRoot(m.HostPath)
			if mErr != nil {
				// F3: a mount whose target cannot currently be opened (detached
				// volume, renamed folder) is skipped rather than failing the
				// whole search — but skipped is not the same as searched, so
				// the caller must still learn some of the scope was lost.
				logger.WarnCF("rest", "files search: mount unreachable, skipping",
					map[string]any{"workspace_id": workspaceID, "mount": m.Name, "error": mErr.Error()})
				rootLost = true
				continue
			}
			opened = append(opened, mr)
			guarded := tools.GuardCarveOuts(m.HostPath, mr.FS(), policy)
			roots = append(roots, filegrep.Root{
				Name:        m.Name,
				FS:          guarded,
				OpenRegular: fileSearchOpener(m.HostPath, guarded, mr, ""),
			})
		}
	}

	return roots, closeAll, rootLost, nil
}
