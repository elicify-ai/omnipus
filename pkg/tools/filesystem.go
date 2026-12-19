package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/docextract"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

const MaxReadFileSize = 64 * 1024 // 64KB limit to avoid context overflow

// isAllowedPath reports whether path matches one of the operator-configured
// AllowRead/WritePaths regex patterns — a DIFFERENT feature from
// filesystem_scope (ADR-046 does not change it; ResolvePathAllowingPatterns
// in resolvepath.go is its new caller for the generic file tools below).
func isAllowedPath(path string, patterns []*regexp.Regexp) bool {
	if len(patterns) == 0 {
		return false
	}

	cleaned := filepath.Clean(path)
	if !filepath.IsAbs(cleaned) {
		return false
	}
	if !matchesAllowedPath(cleaned, patterns) {
		return false
	}

	resolved, err := resolvePathAgainstExistingAncestor(cleaned)
	if err != nil {
		return false
	}

	return matchesAllowedPath(resolved, patterns)
}

func matchesAllowedPath(path string, patterns []*regexp.Regexp) bool {
	cleaned := filepath.Clean(path)
	for _, pattern := range patterns {
		if pattern.MatchString(cleaned) {
			return true
		}
		if root, ok := extractAllowedPathRoot(pattern); ok && isWithinAllowedRoot(cleaned, root) {
			return true
		}
	}
	return false
}

func extractAllowedPathRoot(pattern *regexp.Regexp) (string, bool) {
	raw := pattern.String()
	if !strings.HasPrefix(raw, "^") {
		return "", false
	}

	literal := strings.TrimPrefix(raw, "^")

	// Recognize the common "directory prefix" form: ^<literal>(?:/|$)
	literal = strings.TrimSuffix(literal, "(?:/|$)")
	literal = strings.TrimSuffix(literal, `(?:\\|$)`)

	// Reject patterns that still contain regex operators after removing the
	// optional anchored-directory suffix. That keeps arbitrary regex behavior
	// unchanged and only enables normalized prefix matching for literal paths.
	if containsUnescapedRegexMeta(literal) {
		return "", false
	}

	unescaped, ok := unescapeRegexLiteral(literal)
	if !ok || unescaped == "" {
		return "", false
	}

	return filepath.Clean(unescaped), filepath.IsAbs(unescaped)
}

func appendUniquePath(paths []string, path string) []string {
	for _, existing := range paths {
		if existing == path {
			return paths
		}
	}
	return append(paths, path)
}

func containsUnescapedRegexMeta(s string) bool {
	escaped := false
	for _, r := range s {
		if escaped {
			escaped = false
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		switch r {
		case '.', '+', '*', '?', '(', ')', '[', ']', '{', '}', '|':
			return true
		}
	}
	return escaped
}

func unescapeRegexLiteral(s string) (string, bool) {
	var b strings.Builder
	b.Grow(len(s))

	escaped := false
	for _, r := range s {
		if escaped {
			b.WriteRune(r)
			escaped = false
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		b.WriteRune(r)
	}

	if escaped {
		return "", false
	}

	return b.String(), true
}

func isWithinAllowedRoot(path, root string) bool {
	candidate := filepath.Clean(path)
	allowedVariants := []string{filepath.Clean(root)}

	if resolvedRoot, err := resolvePathAgainstExistingAncestor(root); err == nil {
		allowedVariants = appendUniquePath(allowedVariants, filepath.Clean(resolvedRoot))
	}

	for _, allowedRoot := range allowedVariants {
		if isWithinWorkspace(candidate, allowedRoot) {
			return true
		}
	}

	return false
}

func resolvePathAgainstExistingAncestor(path string) (string, error) {
	cleaned := filepath.Clean(path)
	for current := cleaned; ; current = filepath.Dir(current) {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			suffix, relErr := filepath.Rel(current, cleaned)
			if relErr != nil {
				return "", relErr
			}
			if suffix == "." {
				return filepath.Clean(resolved), nil
			}
			return filepath.Clean(filepath.Join(resolved, suffix)), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if filepath.Dir(current) == current {
			return "", os.ErrNotExist
		}
	}
}

// isWithinWorkspace reports whether candidate is workspace itself or lives
// strictly under it. Used by ResolvePath (resolvepath.go) as well as the
// legacy validators below — the single "is this contained" primitive both
// generations of path resolution share.
func isWithinWorkspace(candidate, workspace string) bool {
	rel, err := filepath.Rel(filepath.Clean(workspace), filepath.Clean(candidate))
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// resolveAbsPath returns the absolute path of rawPath relative to workspace,
// with symlinks resolved (best-effort) so the metadata guard cannot be bypassed
// by pointing a decoy filename at a canonical metadata file.
//
// Resolution steps:
//  1. Make rawPath absolute (relative to workspace) and Clean it. This collapses
//     "../" reentry such as agents/<id>/sub/../SOUL.md to agents/<id>/SOUL.md.
//  2. Apply filepath.EvalSymlinks so a symlink (e.g. decoy.md -> SOUL.md) is
//     followed to its real target before the basename match. For not-yet-created
//     files EvalSymlinks fails (the leaf does not exist), so we fall back to
//     resolving the deepest existing ancestor directory and re-joining the
//     remaining components — this defeats the "symlinked directory" vector
//     while still resolving brand-new files.
//
// An error is returned only when workspace itself cannot be made absolute (very
// rare). This helper is used by the metadata guard to resolve a tool path
// argument before metadataFileMatch can determine whether it targets a
// metadata file.
func resolveAbsPath(rawPath, workspace string) (string, error) {
	var abs string
	if filepath.IsAbs(rawPath) {
		abs = filepath.Clean(rawPath)
	} else {
		absWS, err := filepath.Abs(workspace)
		if err != nil {
			return "", err
		}
		abs = filepath.Clean(filepath.Join(absWS, rawPath))
	}

	// Fast path: the full path exists and resolves cleanly through symlinks.
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}

	// Slow path: the leaf (and possibly some parents) does not exist yet.
	// Resolve the deepest existing ancestor through symlinks, then re-attach
	// the not-yet-existing remainder. This still follows a symlinked directory
	// component to its real location.
	dir := filepath.Dir(abs)
	remainder := filepath.Base(abs)
	for dir != filepath.Dir(dir) { // stop at filesystem root
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Clean(filepath.Join(resolved, remainder)), nil
		}
		remainder = filepath.Join(filepath.Base(dir), remainder)
		dir = filepath.Dir(dir)
	}

	// Nothing along the chain exists (or symlink resolution failed entirely):
	// fall back to the lexically cleaned absolute path so the basename match
	// still fires. This is the conservative, fail-closed choice.
	return abs, nil
}

// guardMetadataPath enforces the metadata fail-closed guard for a generic file
// tool. It resolves path against workspace (following symlinks and collapsing
// "../" reentry) and, if the result is one of the four canonical metadata files
// under agents/<id>/, returns a structured USE_METADATA_TOOL error result.
//
// Returns nil when the path is allowed to proceed to the real I/O.
//
// workspace here is the caller's fspolicy.FSPolicy.WorkDir — the SAME
// effective working directory ResolvePath confines to (the per-turn
// workspace re-root when set, else the agent's own home) — so the guard
// always matches what the actual I/O will resolve against.
//
// Fail-closed semantics:
//   - workspace == "" is a programming error: every constructor that wires the
//     guard passes a non-empty workspace, and the call sites only invoke this
//     helper when their workspace is set. We log at warn and DENY rather than
//     silently skipping the guard, in case a future caller forgets the gate.
//   - a resolveAbsPath error means we could not establish the canonical path;
//     we log at warn and DENY (the path *might* be a metadata file).
//
// op must be "read" or "write" and is used only to pick the suggested
// replacement tool in the error message.
func guardMetadataPath(workspace, path, op string) *ToolResult {
	if workspace == "" {
		logger.WarnCF("filesystem", "metadata guard invoked with empty workspace; denying (fail-closed)",
			map[string]any{"path": path, "op": op})
		return ErrorResult(metadataGuardError(path, op))
	}
	absPath, err := resolveAbsPath(path, workspace)
	if err != nil {
		logger.WarnCF("filesystem", "metadata guard could not resolve path; denying (fail-closed)",
			map[string]any{"path": path, "op": op, "error": err.Error()})
		return ErrorResult(metadataGuardError(path, op))
	}
	if _, _, matched := metadataFileMatch(absPath); matched {
		return ErrorResult(metadataGuardError(absPath, op))
	}
	// Resolve the global USER.md through the SAME resolver as absPath, so the
	// comparison in userProfileWriteBlocked is like-for-like. Doing it here
	// rather than in metadata_guard.go keeps the EvalSymlinks call inside the
	// file FR-034's allow-list already sanctions for exactly this purpose.
	// resolveAbsPath performs no data I/O and cannot grant filesystem access.
	if resolvedProfile, profErr := resolveAbsPath(config.UserProfilePath(), workspace); profErr == nil {
		if userProfileWriteBlocked(absPath, resolvedProfile, op) {
			return ErrorResult(userProfileGuardError())
		}
	} else if op == "write" {
		logger.WarnCF("filesystem", "could not resolve the global USER.md path; denying write (fail-closed)",
			map[string]any{"path": path, "error": profErr.Error()})
		return ErrorResult(userProfileGuardError())
	}
	return nil
}

// --- ADR-084 JUDGE-FR-084: auditing what a reader actually opened ---
//
// Before ADR-084 this package audited WRITES (path_audit.go's
// emitFileWriteAudit) and DENIALS (emitPathAccessDenied) but never a
// successful read: there was no record anywhere of which files an agent
// opened. That was tolerable while the only readers were ordinary agents
// working inside their own workspace. It stops being tolerable once the
// Judge reads other people's work to decide whether it is done — an operator
// must be able to answer "what did the verifier open, and what was it
// refused" from the audit log itself, not from whatever the investigation
// log happened to keep.
//
// Both emitters below carry Details["adjudication_id"] when the turn is a
// verifier adjudication (tools.VerifierAdjudicationID, an engine-set turn
// fact). That is the correlation half of JUDGE-FR-084: agent id says WHO,
// adjudication id says WHICH REVIEW.

// fileReadAuditEvent is the event name for a successful read. It reuses
// audit.EventFileOp — the same event emitFileWriteAudit uses — and
// discriminates on Details["op"], exactly as that function does with
// "write". A new top-level event name would have to be added to
// pkg/audit's vocabulary (audit.IsValidEventName), which this wave does not
// own; reusing file_op keeps the read and the write halves of the same
// story in one queryable event kind and keeps audit.LastWriterForPath
// correct, since that scan already filters on op == "write".
const fileReadAuditEvent = audit.EventFileOp

// adjudicationAuditDetails returns the correlation keys for one audit
// entry's Details map: the adjudication id when this turn is a verifier
// adjudication, nothing at all otherwise. Returning nothing (rather than an
// empty-string key) keeps every non-verifier turn's audit row byte-identical
// to what it was before ADR-084.
func adjudicationAuditDetails(ctx context.Context, into map[string]any) map[string]any {
	if adjID := VerifierAdjudicationID(ctx); adjID != "" {
		into["adjudication_id"] = adjID
	}
	return into
}

// emitFileReadAudit records ONE file_op/op=read entry for a read that was
// authorized AND actually opened (JUDGE-FR-084).
//
// It fires at the point the handle opens, not at the point the tool returns:
// everything after the open — a binary rejection, a document extraction, a
// pagination error — happens to bytes the caller already has access to, so
// the open is the moment the access decision became a real access. Firing
// later would under-report (a read that errored mid-stream still read), and
// firing earlier (at resolve time) would over-report a file the caller never
// managed to open.
//
// Best-effort, exactly like emitFileWriteAudit and emitPathAccessDenied: a
// nil logger is a silent no-op, and a log-write failure is logged rather
// than returned. An audit append must never fail a read that has already
// succeeded.
func emitFileReadAudit(
	ctx context.Context,
	auditLog *audit.Logger,
	toolName string,
	canonicalPath string,
	op string,
) {
	if auditLog == nil || canonicalPath == "" {
		return
	}
	entry := &audit.Entry{
		Timestamp: time.Now().UTC(),
		Event:     fileReadAuditEvent,
		Decision:  audit.DecisionAllow,
		AgentID:   ToolAgentID(ctx),
		SessionID: ToolTranscriptSessionID(ctx),
		Tool:      toolName,
		Details: adjudicationAuditDetails(ctx, map[string]any{
			"path": canonicalPath,
			"op":   op,
		}),
	}
	if err := auditLog.Log(entry); err != nil {
		slog.Error("filesystem: read audit log write failed",
			"error", err, "session_id", entry.SessionID, "agent_id", entry.AgentID, "path", canonicalPath)
	}
}

// emitPathAccessDeniedCorrelated is emitPathAccessDenied plus JUDGE-FR-084's
// adjudication correlation.
//
// When the turn carries no adjudication id — every ordinary agent turn — it
// delegates to emitPathAccessDenied verbatim, so the emitted row is
// byte-identical to the pre-ADR-084 row and nothing that reads the audit log
// today sees a change. Only a verifier turn takes the branch below, and the
// only difference there is one extra Details key.
//
// It exists as a separate function rather than a parameter on
// emitPathAccessDenied because that function lives in path_audit.go, which
// this wave does not own (see this wave's report). The reason classification
// and path canonicalisation are shared with it — classifyPathDenialReason
// and canonicalDeniedPath are the same package-level helpers — so the two
// cannot drift on the parts that decide anything.
func emitPathAccessDeniedCorrelated(
	ctx context.Context,
	auditLog *audit.Logger,
	toolName string,
	rawPath string,
	validatorErr error,
	allowPathsLen int,
) {
	if auditLog == nil {
		return
	}
	adjID := VerifierAdjudicationID(ctx)
	if adjID == "" {
		emitPathAccessDenied(ctx, auditLog, toolName, rawPath, validatorErr, allowPathsLen)
		return
	}
	entry := &audit.Entry{
		Timestamp: time.Now().UTC(),
		Event:     PathAccessDeniedEvent,
		Decision:  audit.DecisionDeny,
		AgentID:   ToolAgentID(ctx),
		SessionID: ToolTranscriptSessionID(ctx),
		Tool:      toolName,
		Details: map[string]any{
			"path":            canonicalDeniedPath(rawPath),
			"reason":          classifyPathDenialReason(validatorErr, allowPathsLen),
			"adjudication_id": adjID,
		},
	}
	if err := auditLog.Log(entry); err != nil {
		slog.Error("filesystem: path denial audit log write failed",
			"error", err, "session_id", entry.SessionID, "agent_id", entry.AgentID)
	}
}

type ReadFileTool struct {
	BaseTool
	// agentHome is the agent's fixed home directory (the pre-ADR-046-rename
	// "workspace" constructor parameter) — fspolicy.EffectiveFSPolicy's
	// agentHome argument. When the turn carries a TurnWorkspaceDir (the
	// agent is a member of that turn's Workspace), EffectiveFSPolicy prefers
	// that re-rooted directory instead.
	agentHome string
	// restrict maps to fspolicy.FSScopeConfined (true) / FSScopeUnrestricted
	// (false) — the P1 equivalent of today's restrict flag.
	restrict                bool
	maxSize                 int64
	maxInspectionImageBytes int64
	// patterns is the operator-configured AllowRead/WritePaths regex axis —
	// a feature orthogonal to filesystem_scope, bridged onto ResolvePath via
	// ResolvePathAllowingPatterns.
	patterns      []*regexp.Regexp
	allowPathsLen int
	// auditLogger receives path.access_denied events on ResolvePath
	// rejections. Nil means audit logging is disabled (best-effort).
	auditLogger *audit.Logger
}

func NewReadFileTool(
	workspace string,
	restrict bool,
	maxReadFileSize int,
	allowPaths ...[]*regexp.Regexp,
) *ReadFileTool {
	var patterns []*regexp.Regexp
	if len(allowPaths) > 0 {
		patterns = allowPaths[0]
	}

	maxSize := int64(maxReadFileSize)
	if maxSize <= 0 {
		maxSize = MaxReadFileSize
	}

	return &ReadFileTool{
		agentHome:               workspace,
		restrict:                restrict,
		maxSize:                 maxSize,
		maxInspectionImageBytes: MaxInspectionImageBytes,
		patterns:                patterns,
		allowPathsLen:           len(patterns),
	}
}

func (t *ReadFileTool) SetMaxInspectionImageBytes(maxBytes int) {
	if maxBytes > 0 {
		t.maxInspectionImageBytes = int64(maxBytes)
	}
}

// SetAuditLogger injects an audit.Logger so that path.access_denied events are
// emitted on workspace-guard rejections. Satisfies the auditLoggerAware
// contract used by the ToolRegistry. Calling this on a nil ReadFileTool is a
// no-op.
func (t *ReadFileTool) SetAuditLogger(l *audit.Logger) {
	if t == nil {
		return
	}
	t.auditLogger = l
}

func (t *ReadFileTool) Name() string {
	return "read_file"
}

// readerImageInspectionParagraph is the ADR-090 §6.6 model-facing image
// contract, shared with library_read (same inner reader). Keep the two
// descriptions in lock-step: an uploaded PNG is inspected the same way as
// a workspace PNG.
const readerImageInspectionParagraph = "Direct SVG reads return text; render SVG to PNG/JPEG before visual inspection. " +
	"Image inspection rejects offset/length pagination, enforces the configured media byte limit, and supplies visible image content only to the model; it does not attach the image to the user or retain its bytes in history. "

// readerOffsetParamDesc / readerLengthParamDesc state the actual units
// readOpenFile and extractDocument use. Plain text seeks bytes; extracted
// documents page by rune; PNG/JPEG reject any supplied offset or length.
const readerOffsetParamDesc = "Start position. Plain text: byte offset. Word/PowerPoint/Excel/PDF: character offset into extracted text. A PDF read with offset or length returns text only and is not sent natively; a PDF with no extractable text (scanned) or one that cannot be read locally errors instead. Omit for PNG/JPEG — image inspection rejects offset and length."
const readerLengthParamDesc = "Amount to read. Plain text: bytes (silently capped at the server-side max). Word/PowerPoint/Excel/PDF: characters of extracted text (also capped). A PDF with no extractable text (scanned) errors when offset or length is given. Omit for PNG/JPEG — image inspection rejects offset and length."

// readerPDFParagraph is the #1968 FR-9 model-facing PDF contract, shared
// with library_read (same inner reader).
const readerPDFParagraph = "PDF (a .pdf name, or a file starting with %PDF- whose name is not an image name such as .png, .jpg, .jpeg, .heic or .heif, which are handled as images first): read without offset/length, the PDF can be sent natively, this turn only, to models that support PDFs (PDF-capable models), within the 25 MiB file-read cap, the model's document limits and the media size limit; " +
	"other models, and later turns, see the extracted text shown in the result. " +
	"Once the turn's one PDF-to-text recovery after a provider rejection has been used, every later PDF in that turn, including a newly read file, stays non-native. " +
	"A PDF with no extractable text (likely scanned) returns a notice instead of text: its content is available only if it is actually sent natively to a PDF-capable model; otherwise it is unavailable. " +
	"To get a PDF's text again, or page through long text by `offset` and `length` in characters, re-read it. "

func (t *ReadFileTool) Description() string {
	return "read_file reads a file's content (a PDF goes to the model as a PDF where the model supports it). " +
		"preview_document checks how a .docx, .xlsx, .pptx or .pdf looks, page by page; show_to_user shows a file to the person. " +
		"Read text and supported documents, or inspect a PNG or JPEG image in the current model turn. " +
		"`path` may be workspace-relative or absolute. " +
		readerImageInspectionParagraph +
		"Text supports pagination via `offset` and `length` as bytes. " +
		"Word (.docx), PowerPoint (.pptx) and Excel (.xlsx) documents are " +
		"decoded to plain text; for these and PDFs, `offset` and `length` count " +
		"characters of extracted text rather than raw bytes. " +
		"Extracted text cut by an extraction limit is marked with a `…[truncated]` or `[truncated: <reason>]` notice. " +
		"If some sheets or slides cannot be read, the others are returned and the extracted text ends with an " +
		"`[incomplete: <count> sheet(s) could not be read and are missing; first: <name>: <error>]` notice " +
		"(`slide(s)` for a presentation; with pagination it is on the last page): the text is then not the whole file; " +
		"if no text is kept and a sheet or slide failed, the read fails: the reason contains `no sheet could be read` or `no slide could be read`, unless the decompression budget was exhausted, in which case it names the budget first and then lists the earlier failures. " +
		readerPDFParagraph +
		"ZIP and TAR archives return a listing of their entries; gzip files return their extracted UTF-8 text or, for a compressed TAR, a listing. " +
		"Other binary files (containing " +
		"null bytes and not one of those document, image or archive formats) are rejected. `length` above the server-side max " +
		"is silently capped, not rejected — check the returned header's total size if you need " +
		"to know how much was actually read."
}

func (t *ReadFileTool) Scope() ToolScope       { return ScopeGeneral }
func (t *ReadFileTool) Category() ToolCategory { return CategoryFilesystem }

func (t *ReadFileTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path": map[string]any{
				"type":        "string",
				"description": "Path to the file to read.",
			},
			"offset": map[string]any{
				"type":        "integer",
				"description": readerOffsetParamDesc,
				"default":     0,
			},
			"length": map[string]any{
				"type":        "integer",
				"description": readerLengthParamDesc,
				"default":     t.maxSize,
			},
		},
		"required": []string{"path"},
	}
}

func (t *ReadFileTool) Execute(ctx context.Context, args map[string]any) *ToolResult {
	path, ok := args["path"].(string)
	if !ok {
		return ErrorResult("path is required")
	}

	// Resolve the single, authoritative filesystem policy for this turn
	// (FR-036): WorkDir prefers the per-turn workspace re-root
	// (TurnWorkspaceDir) when the agent is a Workspace CoreTeam member,
	// else falls back to the agent's own home.
	policy, err := ResolveTurnFSPolicy(ctx, t.agentHome, t.restrict)
	if err != nil {
		return ErrorResult(fmt.Sprintf("failed to resolve filesystem policy: %v", err))
	}

	// Metadata guard: reject reads of agents/<id>/(SOUL|HEARTBEAT|MEMORY|AGENT).md
	// via generic file tools — callers must use get_agent (fields soul,
	// agent_md) instead.
	// A re-rooted workspace turn has no AGENT metadata files, so the guard
	// is a safe no-op there (it only ever matches the four canonical
	// agents/<id>/ files).
	if policy.WorkDir != "" {
		if denied := guardMetadataPath(policy.WorkDir, path, "read"); denied != nil {
			return denied
		}
	}

	// offset (optional, default 0)
	offset, err := getInt64Arg(args, "offset", 0)
	if err != nil {
		return ErrorResult(err.Error())
	}

	// length (optional, capped at MaxReadFileSize)
	length, err := getInt64Arg(args, "length", t.maxSize)
	if err != nil {
		return ErrorResult(err.Error())
	}
	paginationSupplied := false
	if _, ok := args["offset"]; ok {
		paginationSupplied = true
	}
	if _, ok := args["length"]; ok {
		paginationSupplied = true
	}
	if length > t.maxSize {
		length = t.maxSize
	}

	handle, err := resolveAutoCheckedPath(ctx, policy, t.Name(), FSOpRead, path, t.patterns, fspolicy.PathGrantAccessRead)
	if err != nil {
		// JUDGE-FR-084: a refusal is the half of "what did the verifier try
		// to open" that matters most, so it is audited with the same
		// adjudication correlation as a successful read.
		emitPathAccessDeniedCorrelated(ctx, t.auditLogger, t.Name(), path, err, t.allowPathsLen)
		return PermissionDeniedResult(t.Name(), err, err.Error())
	}
	defer handle.Close()
	if _, imageNamed, _ := imageFormat(nil, path); imageNamed {
		info, statErr := handle.Stat()
		if statErr == nil && !info.Mode().IsRegular() {
			return ErrorResult("image source must be a regular file")
		}
		if statErr == nil && info.Size() > t.maxInspectionImageBytes {
			return ErrorResult("image exceeds byte limit")
		}
	}

	var file fs.File
	if _, imageNamed, _ := imageFormat(nil, path); imageNamed {
		file, err = handle.OpenRegularNonBlocking()
	} else {
		file, err = handle.OpenNonBlockingRead()
	}
	if err != nil {
		if errors.Is(err, ErrImageSourceNotRegular) || errors.Is(err, errReadSourceNotRegular) {
			return ErrorResult(err.Error())
		}
		// Emit a path.access_denied audit entry on workspace-guard rejections.
		// The emitter is a no-op when t.auditLogger is nil (best-effort).
		emitPathAccessDeniedCorrelated(ctx, t.auditLogger, t.Name(), path, err, t.allowPathsLen)
		return ErrorResult(err.Error())
	}
	defer file.Close()

	// JUDGE-FR-084: the read is authorized AND open — record it. See
	// emitFileReadAudit for why this is the emission point. The resolved
	// path is logged, not the caller's spelling, so two agents reading the
	// same file through different relative paths produce comparable rows;
	// RealPath is advisory only (it is not re-checked at I/O time) but that
	// is exactly right for an audit record, which describes what was
	// resolved rather than re-deciding it.
	if resolved, realErr := handle.RealPath(); realErr == nil {
		emitFileReadAudit(ctx, t.auditLogger, t.Name(), resolved, "read")
	}
	return t.readOpenFile(ctx, policy, handle, file, path, offset, length, paginationSupplied)
}

func (t *ReadFileTool) readOpenFile(
	ctx context.Context,
	policy fspolicy.FSPolicy,
	handle *PathHandle,
	file fs.File,
	path string,
	offset, length int64,
	paginationSupplied bool,
) *ToolResult {
	var err error
	// measure total size
	totalSize := int64(-1) // -1 means unknown
	if info, statErr := file.Stat(); statErr == nil {
		totalSize = info.Size()
	} else {
		logger.WarnCF(
			"filesystem",
			"could not stat file for size",
			map[string]any{"path": path, "error": statErr.Error()},
		)
	}

	// sniff the first 512 bytes to detect binary content before loading
	// it into the LLM context. Seeking back to 0 afterwards restores state.
	sniffLimit := min(int64(512), t.maxInspectionImageBytes+1)
	sniff := make([]byte, sniffLimit)
	sniffN, sniffErr := file.Read(sniff)
	if sniffErr != nil && !errors.Is(sniffErr, io.EOF) {
		return ErrorResult(fmt.Sprintf("failed to sniff file content: %v", sniffErr))
	}
	reauthorize := func(checkCtx context.Context) error {
		fresh, checkErr := resolveAutoCheckedPath(checkCtx, policy, t.Name(), FSOpRead, path, t.patterns, fspolicy.PathGrantAccessRead)
		if checkErr != nil {
			return checkErr
		}
		return fresh.Close()
	}
	sourceIdentity := path
	if resolved, resolveErr := handle.RealPath(); resolveErr == nil {
		sourceIdentity = resolved
	}
	if result, handled := inspectionImageResult(ctx, file, sourceIdentity, sniff[:sniffN], paginationSupplied, t.maxInspectionImageBytes, reauthorize); handled {
		return result
	}
	if offset < 0 {
		return ErrorResult("offset must be >= 0")
	}
	if length <= 0 {
		return ErrorResult("length must be > 0")
	}

	// FR-5 (#1968): a .pdf name or a %PDF- magic takes the PDF path before
	// the NUL check, so an ASCII PDF is never returned as raw syntax.
	if isPDFRead(path, sniff[:sniffN]) {
		result := t.readPDF(file, sniff[:sniffN], path, offset, length, paginationSupplied, reauthorize)
		// A PDF that is not sent natively on an attempt whose model sees
		// images goes as page images 1-10 (office-preview spec §4.1),
		// rendered on first need through the shared preview service.
		for i := range result.InspectionPDFs {
			item := &result.InspectionPDFs[i]
			item.RenderPages = t.pdfPageRenderer(policy, item.Name, sourceIdentity, item.Bytes)
		}
		return result
	}

	// Reject binary files: null bytes are a reliable binary indicator.
	if bytes.Contains(sniff[:sniffN], []byte{0}) {
		// Before rejecting, check whether this opaque binary is actually a
		// readable document (Word/PowerPoint/Excel/PDF). If so, return its
		// extracted plain text instead. Extraction reads through the SAME
		// resolved handle this call resolved (handle — the re-rooted
		// workspace policy when the turn carries a workspace dir, else the
		// fixed agent policy), never a raw os.Open, so it cannot escape the
		// boundary ResolvePath enforced.
		if docextract.IsExtractableBytes(sniff[:sniffN], filepath.Base(path)) {
			return t.extractDocument(ctx, handle, path, offset, length)
		}
		return ErrorResult("binary file detected: use a dedicated tool to handle binary files")
	}

	// Reset read position to beginning before applying the caller's offset.
	if seeker, ok := file.(io.Seeker); ok {
		_, err = seeker.Seek(0, io.SeekStart)
		if err != nil {
			return ErrorResult(fmt.Sprintf("failed to reset file position after sniff: %v", err))
		}
	} else {
		// Non-seekable: we consumed sniffN bytes above; account for them when
		// discarding to reach the requested offset below.
		// If offset < sniffN the data we already read covers it, which we
		// cannot replay on a non-seekable stream — return a clear error.
		// Limitation: for non-seekable streams with offset=0, the first sniffN
		// bytes are consumed by content-type detection and will be missing from the output.
		if offset < int64(sniffN) && offset > 0 {
			return ErrorResult(
				"non-seekable file: cannot seek to an offset within the first 512 bytes after binary detection",
			)
		}
	}

	// Seek to the requested offset.
	if seeker, ok := file.(io.Seeker); ok {
		_, err = seeker.Seek(offset, io.SeekStart)
		if err != nil {
			return ErrorResult(fmt.Sprintf("failed to seek to offset %d: %v", offset, err))
		}
	} else if offset > 0 {
		// Fallback for non-seekable streams: discard leading bytes.
		// sniffN bytes were already consumed above, so subtract them.
		remaining := offset - int64(sniffN)
		if remaining > 0 {
			_, err = io.CopyN(io.Discard, file, remaining)
			if err != nil {
				return ErrorResult(fmt.Sprintf("failed to advance to offset %d: %v", offset, err))
			}
		}
	}

	// read length+1 bytes to reliably detect whether more content exists
	// without relying on totalSize (which may be -1 for non-seekable streams).
	// This avoids the false-positive TRUNCATED message on the last page.
	probe := make([]byte, length+1)
	n, err := io.ReadFull(file, probe)
	// FIX: io.ReadFull returns io.ErrUnexpectedEOF for partial reads (0 < n < len),
	// and io.EOF only when n == 0. Both are normal terminal conditions — only
	// other errors are genuine failures.
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return ErrorResult(fmt.Sprintf("failed to read file content: %v", err))
	}

	// hasMore is true only when we actually got the extra probe byte.
	hasMore := int64(n) > length
	data := probe[:min(int64(n), length)]

	if len(data) == 0 {
		return NewToolResult("[END OF FILE - no content at this offset]")
	}

	// Build metadata header.
	// use filepath.Base(path) instead of the raw path to avoid leaking
	// internal filesystem structure into the LLM context.
	readEnd := offset + int64(len(data))
	// use ASCII hyphen-minus instead of en-dash (U+2013) to keep the
	// header parseable by downstream tools and log processors.
	readRange := fmt.Sprintf("bytes %d-%d", offset, readEnd-1)

	displayPath := filepath.Base(path)
	var header string
	if totalSize >= 0 {
		header = fmt.Sprintf(
			"[file: %s | total: %d bytes | read: %s]",
			displayPath, totalSize, readRange,
		)
	} else {
		header = fmt.Sprintf(
			"[file: %s | read: %s | total size unknown]",
			displayPath, readRange,
		)
	}

	if hasMore {
		header += fmt.Sprintf(
			"\n[TRUNCATED - file has more content. Call read_file again with offset=%d to continue.]",
			readEnd,
		)
	} else {
		header += "\n[END OF FILE - no further content.]"
	}

	logger.DebugCF("tool", "ReadFileTool execution completed successfully",
		map[string]any{
			"path":       path,
			"bytes_read": len(data),
			"has_more":   hasMore,
		})

	return NewToolResult(header + "\n\n" + string(data))
}

// extractDocument re-resolves path through handle (the SAME PathHandle the
// calling read_file resolved for this turn — the confined os.Root-backed
// handle when the effective scope is confined, or the host-mode handle when
// unrestricted), returning its extracted plain text, paginated by character
// offset/length so the caller can page through long documents the same way
// it pages raw files.
//
// Sandbox safety: the bytes are read via handle.Open — the same resolved
// handle the calling read_file established — then extraction runs purely in
// memory via docextract.ExtractBytes, which opens no paths of its own, so it
// cannot read outside the boundary ResolvePath enforced even for archive
// formats that re-open by path.
//
// offset and length are interpreted as character (rune) positions into the
// extracted text, not byte positions into the binary file (byte positions are
// meaningless once the document is decoded).
func (t *ReadFileTool) extractDocument(
	ctx context.Context,
	handle *PathHandle,
	path string,
	offset, length int64,
) *ToolResult {
	file, err := handle.Open()
	if err != nil {
		emitPathAccessDenied(ctx, t.auditLogger, t.Name(), path, err, t.allowPathsLen)
		return ErrorResult(err.Error())
	}
	defer file.Close()

	// Read up to MaxDocBytes+1 so we can detect (and reject) oversized files
	// without buffering them in full.
	raw, err := io.ReadAll(io.LimitReader(file, docextract.MaxDocBytes+1))
	if err != nil {
		return ErrorResult(fmt.Sprintf("failed to read document: %v", err))
	}
	if int64(len(raw)) > docextract.MaxDocBytes {
		return ErrorResult(fmt.Sprintf(
			"document too large to extract (limit %d bytes); use a dedicated tool",
			docextract.MaxDocBytes,
		))
	}

	text, ok, reason := docextract.ExtractBytes(raw, "", filepath.Base(path))
	if !ok {
		return ErrorResult(fmt.Sprintf(
			"binary file detected: could not extract document text (%s)", reason,
		))
	}

	// Paginate the extracted text by rune offset so multi-page documents can be
	// retrieved across multiple calls, mirroring the raw-read offset contract.
	runes := []rune(text)
	total := int64(len(runes))
	start := offset
	if start > total {
		start = total
	}
	end := start + length
	if end > total {
		end = total
	}
	page := string(runes[start:end])
	hasMore := end < total

	displayPath := filepath.Base(path)
	header := fmt.Sprintf(
		"[document: %s | extracted text | chars %d-%d of %d]",
		displayPath, start, end, total,
	)
	if start >= total {
		return NewToolResult(header + "\n[END OF DOCUMENT - no content at this offset.]")
	}
	if hasMore {
		header += fmt.Sprintf(
			"\n[TRUNCATED - document has more text. Call read_file again with offset=%d to continue.]",
			end,
		)
	} else {
		header += "\n[END OF DOCUMENT - no further content.]"
	}

	logger.DebugCF("tool", "ReadFileTool document extraction completed",
		map[string]any{
			"path":        path,
			"chars_total": total,
			"chars_read":  end - start,
			"has_more":    hasMore,
		})

	return NewToolResult(header + "\n\n" + page)
}

// getInt64Arg extracts an integer argument from the args map, returning the
// provided default if the key is absent.
func getInt64Arg(args map[string]any, key string, defaultVal int64) (int64, error) {
	raw, exists := args[key]
	if !exists {
		return defaultVal, nil
	}

	switch v := raw.(type) {
	case float64:
		if v != math.Trunc(v) {
			return 0, fmt.Errorf("%s must be an integer, got float %v", key, v)
		}
		if v > math.MaxInt64 || v < math.MinInt64 {
			return 0, fmt.Errorf("%s value %v overflows int64", key, v)
		}
		return int64(v), nil
	case int:
		return int64(v), nil
	case int64:
		return v, nil
	case string:
		parsed, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid integer format for %s parameter: %w", key, err)
		}
		return parsed, nil
	default:
		return 0, fmt.Errorf("unsupported type %T for %s parameter", raw, key)
	}
}

type WriteFileTool struct {
	BaseTool
	agentHome string
	restrict  bool
	patterns  []*regexp.Regexp
	// auditLogger receives file_op audit entries on successful writes, so
	// lastWriterForPath (path_audit.go) can attribute a CoreTeam-shared-dir
	// overwrite to the agent that last touched the path. Nil means audit
	// logging is disabled (best-effort, no attribution note — never blocking).
	auditLogger *audit.Logger
}

func NewWriteFileTool(workspace string, restrict bool, allowPaths ...[]*regexp.Regexp) *WriteFileTool {
	var patterns []*regexp.Regexp
	if len(allowPaths) > 0 {
		patterns = allowPaths[0]
	}
	return &WriteFileTool{
		agentHome: workspace,
		restrict:  restrict,
		patterns:  patterns,
	}
}

// SetAuditLogger injects an audit.Logger so successful writes are recorded
// (file_op events) and overwrite calls can look up the prior writer. Satisfies
// the auditLoggerAware contract used by the ToolRegistry. Calling this on a
// nil WriteFileTool is a no-op.
func (t *WriteFileTool) SetAuditLogger(l *audit.Logger) {
	if t == nil {
		return
	}
	t.auditLogger = l
}

func (t *WriteFileTool) Name() string {
	return "write_file"
}

func (t *WriteFileTool) Description() string {
	return "Write content to a file, replacing it entirely. If the file already exists, you must set " +
		"overwrite=true to replace it — without it, the call is refused. If you hit that refusal and only " +
		"want to change PART of an existing file, use edit_file (replace one exact snippet) or append_file " +
		"(add to the end) instead of retrying write_file with overwrite=true, which discards everything " +
		"already in the file. " + MetadataGuardNotice
}

func (t *WriteFileTool) Scope() ToolScope       { return ScopeCore }
func (t *WriteFileTool) Category() ToolCategory { return CategoryFilesystem }

func (t *WriteFileTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path": map[string]any{
				"type":        "string",
				"description": "Path to the file to write",
			},
			"content": map[string]any{
				"type":        "string",
				"description": "Content to write to the file",
			},
			"overwrite": map[string]any{
				"type":        "boolean",
				"description": "Must be set to true to overwrite an existing file.",
				"default":     false,
			},
		},
		"required": []string{"path", "content"},
	}
}

// AutoApproveVerdict implements AutoApproveClassifier: write_file runs under
// Auto only when its path is inside the workspace or a mount (ADR-092 D9).
func (t *WriteFileTool) AutoApproveVerdict(ctx context.Context, args map[string]any) AutoVerdict {
	path, ok := args["path"].(string)
	if !ok {
		return autoAsks("write_file: path argument missing")
	}
	return autoWorkspaceVerdict(ctx, t.agentHome, t.restrict, t.Name(), FSOpWrite, path, t.patterns,
		fspolicy.PathGrantAccessWrite)
}

func (t *WriteFileTool) Execute(ctx context.Context, args map[string]any) *ToolResult {
	path, ok := args["path"].(string)
	if !ok {
		return ErrorResult("path is required")
	}

	policy, err := ResolveTurnFSPolicy(ctx, t.agentHome, t.restrict)
	if err != nil {
		return ErrorResult(fmt.Sprintf("failed to resolve filesystem policy: %v", err))
	}

	// Metadata guard: reject writes to agents/<id>/(SOUL|HEARTBEAT|MEMORY|AGENT).md
	// via generic file tools — callers must use update_agent instead.
	if policy.WorkDir != "" {
		if denied := guardMetadataPath(policy.WorkDir, path, "write"); denied != nil {
			return denied
		}
	}

	content, ok := args["content"].(string)
	if !ok {
		return ErrorResult("content is required")
	}

	overwrite, _ := args["overwrite"].(bool)

	handle, err := resolveAutoCheckedPath(ctx, policy, t.Name(), FSOpWrite, path, t.patterns, fspolicy.PathGrantAccessWrite)
	if err != nil {
		return PermissionDeniedResult(t.Name(), err, err.Error())
	}
	defer handle.Close()

	// Canonical path for audit-log keying — the handle's own resolved
	// absolute path (advisory-only per PathHandle.RealPath's doc, but safe
	// here since it is used only as an audit-log dictionary key, never for
	// further I/O). Falls back to the raw arg path if RealPath somehow
	// yields nothing, matching the prior best-effort contract.
	canonicalPath := path
	if resolved, rpErr := handle.RealPath(); rpErr == nil && resolved != "" {
		canonicalPath = resolved
	}

	var clobberNote string
	if !overwrite {
		// A write into an installed skill folder is decided by the skill
		// change pipeline's one precondition (skills spec r15 §7.3: the
		// session's seen revision, SKILL_NOT_READ without one), not by the
		// overwrite flag, which is no skill-change intent (V-40).
		if _, statErr := handle.Stat(); statErr == nil && handle.skillWrite == nil {
			// A PRECONDITION refusal, not a genuine I/O failure: the file is
			// already there. The prose alone was the same shape as the real
			// write failure two branches below (ErrorResult(err.Error())), so
			// a caller could not tell "a sibling already wrote this, no action
			// needed" from "the write broke" without matching on wording.
			//
			// ADR-059 W5 carries a discriminator inside the text the CALLING
			// AGENT reads, per ADR-058's convention — not a Go struct field,
			// which no language model can see. An earlier attempt added a
			// ToolResult.Reason field here; W3 removed it for exactly that.
			// The sentence itself is unchanged and travels as the payload's
			// reason.
			return FileExistsRefusalResult(t.Name(), path,
				fmt.Sprintf("file: %s already exists. Set overwrite=true to replace.", path))
		}
	} else if _, statErr := handle.Stat(); statErr == nil {
		// We are about to replace a file that already exists. Look up who
		// last wrote it (per the audit log's write history) and, if it was a
		// DIFFERENT agent, surface that as a purely informational note — no
		// new blocking behavior, this write proceeds regardless.
		if writerID, found := lastWriterForPath(t.auditLogger, canonicalPath, ToolAgentID(ctx)); found {
			// Precisely scoped wording: only write_file calls are tracked
			// (edit_file/append_file are not), and only within
			// LastWriterForPath's current-file-plus-most-recent-rotated-file
			// window — "last written via write_file by" says exactly that,
			// rather than implying a complete modification history.
			clobberNote = fmt.Sprintf(
				" Note: you are replacing a file last written via write_file by agent %s.",
				writerID,
			)
		}
	}

	if err := handle.WriteFile([]byte(content)); err != nil {
		return ErrorResult(err.Error())
	}

	emitFileWriteAudit(ctx, t.auditLogger, t.Name(), canonicalPath)

	return SilentResult(withLinkLine(fmt.Sprintf("File written: %s", path)+clobberNote+handle.SkillChangeNote(),
		LinkLine(ctx, config.OmnipusHomeDir(), canonicalPath)))
}

type ListDirTool struct {
	BaseTool
	agentHome string
	restrict  bool
	patterns  []*regexp.Regexp
	// auditLogger receives the JUDGE-FR-084 listing and denial entries.
	// Nil means audit logging is disabled (best-effort), which is also the
	// state of a tool constructed outside a registry.
	//
	// Before ADR-084 this tool had no audit logger at all: a list_directory
	// refusal was invisible everywhere. That gap is load-bearing for the
	// Judge specifically, because JUDGE-FR-060's read confinement governs
	// FSOpList as well as FSOpRead — an unaudited list_directory refusal is
	// precisely the event an operator needs to see when the verifier reaches
	// for a path outside its confinement.
	auditLogger *audit.Logger
}

func NewListDirTool(workspace string, restrict bool, allowPaths ...[]*regexp.Regexp) *ListDirTool {
	var patterns []*regexp.Regexp
	if len(allowPaths) > 0 {
		patterns = allowPaths[0]
	}
	return &ListDirTool{
		agentHome: workspace,
		restrict:  restrict,
		patterns:  patterns,
	}
}

// SetAuditLogger injects an audit.Logger so that listing and
// path.access_denied events are emitted (JUDGE-FR-084). Satisfies the
// auditLoggerAware contract the ToolRegistry uses to propagate its logger,
// so no call site has to wire this by hand. Calling it on a nil ListDirTool
// is a no-op.
func (t *ListDirTool) SetAuditLogger(l *audit.Logger) {
	if t == nil {
		return
	}
	t.auditLogger = l
}

func (t *ListDirTool) Name() string {
	return "list_directory"
}

func (t *ListDirTool) Description() string {
	return "List files and directories in a path. Large directories page with offset/limit " +
		"(entries), the same way read_file pages a file with offset/length (bytes). `path` " +
		"may be workspace-relative or absolute, and defaults to \".\" (the workspace root) when " +
		"omitted. A directory that is a knowledge " +
		"base is marked KB: instead of DIR: — use knowledge_list or knowledge_describe on it " +
		"rather than reading its files directly."
}

func (t *ListDirTool) Scope() ToolScope       { return ScopeGeneral }
func (t *ListDirTool) Category() ToolCategory { return CategoryFilesystem }

func (t *ListDirTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path": map[string]any{
				"type":        "string",
				"description": "Path to list. Defaults to \".\" (the workspace root) if omitted.",
			},
			"offset": map[string]any{
				"type":        "integer",
				"description": "Entry index to start listing from (0-based, must be >= 0).",
				"default":     0,
			},
			"limit": map[string]any{
				"type": "integer",
				"description": fmt.Sprintf(
					"Maximum number of entries to return (must be >= 1, capped at %d).", maxListDirEntries),
				"default": maxListDirEntries,
			},
		},
	}
}

func (t *ListDirTool) Execute(ctx context.Context, args map[string]any) *ToolResult {
	path, ok := args["path"].(string)
	if !ok {
		path = "."
	}

	// Bounding parameters (ADR-066 §15 task 1, FR-039): entries, named as
	// read_file names its byte window. An out-of-range value is a tool
	// error, never a silent clamp — the model must learn its call was wrong.
	offset, err := getInt64Arg(args, "offset", 0)
	if err != nil {
		return ErrorResult(err.Error())
	}
	if offset < 0 {
		return ErrorResult("offset must be >= 0")
	}
	limit, err := getInt64Arg(args, "limit", maxListDirEntries)
	if err != nil {
		return ErrorResult(err.Error())
	}
	if limit < 1 {
		return ErrorResult("limit must be >= 1")
	}
	if limit > maxListDirEntries {
		limit = maxListDirEntries
	}

	policy, err := ResolveTurnFSPolicy(ctx, t.agentHome, t.restrict)
	if err != nil {
		return ErrorResult(fmt.Sprintf("failed to resolve filesystem policy: %v", err))
	}

	handle, err := resolveAutoCheckedPath(ctx, policy, t.Name(), FSOpList, path, t.patterns, fspolicy.PathGrantAccessRead)
	if err != nil {
		// JUDGE-FR-084. len(t.patterns) is the allow-list length this tool
		// was constructed with — the same discriminator ReadFileTool passes
		// as t.allowPathsLen, which it caches at construction for the same
		// value.
		emitPathAccessDeniedCorrelated(ctx, t.auditLogger, t.Name(), path, err, len(t.patterns))
		return PermissionDeniedResult(t.Name(), err, err.Error())
	}
	defer handle.Close()

	entries, err := handle.ReadDir()
	if err != nil {
		emitPathAccessDeniedCorrelated(ctx, t.auditLogger, t.Name(), path, err, len(t.patterns))
		return ErrorResult(err.Error())
	}

	// JUDGE-FR-084: the listing was authorized and actually read. Recorded
	// with op="list" so a query can tell "opened this file" from "enumerated
	// this directory" without inspecting the tool name.
	if resolved, realErr := handle.RealPath(); realErr == nil {
		emitFileReadAudit(ctx, t.auditLogger, t.Name(), resolved, "list")
	}

	return formatDirEntries(ctx, handle, entries, boundedListDirInt(offset), boundedListDirInt(limit))
}

// boundedListDirInt narrows validated nonnegative paging values safely on 32-bit hosts.
func boundedListDirInt(value int64) int {
	if value > math.MaxInt32 {
		return math.MaxInt32
	}
	return int(value)
}

// maxListDirEntries bounds one list_directory page (ADR-066 §15 task 1,
// FR-039). It is both the default and the ceiling for `limit`: a directory
// with more entries than this pages through offset instead of returning a
// result the D4 cap would have to truncate blindly mid-name.
const maxListDirEntries = 1000

// KnowledgeBaseMarkerNames are the two directory names that mark a folder as
// a knowledge base (KB-2b, defect-list-knowledge-base-ux-2026-09-08.md,
// founder-ratified 2026-09-08) — the SAME rule
// pkg/gateway/rest_library.go's detectKnowledgeBaseInRoot applies for the
// REST Library listing's own is_knowledge_base field, reused here rather
// than invented a second time: a folder is a knowledge base when EITHER
// marker directory is present at its root (knowledge.Detection.
// IsKnowledgeBase's OR rule).
//
// The two names are duplicated as LITERALS rather than imported from
// pkg/knowledge (knowledge.MarkerDirName / knowledge.ObsidianMarkerDirName):
// pkg/knowledge imports pkg/tools (for the knowledge_* agent tools), so the
// reverse import here would cycle — confirmed empirically, not assumed: an
// internal (package tools) test file importing pkg/knowledge fails go test
// with "import cycle not allowed in test", because the test-augmented
// package is still "tools" for cycle-detection purposes. Exported (rather
// than left package-private) specifically so an EXTERNAL test package can
// pin it: TestListDirectory_KnowledgeBaseMarkerNamesMatchPkgKnowledge
// (filesystem_knowledge_marker_test.go, package tools_test) imports BOTH
// pkg/tools and pkg/knowledge — which is not a cycle, since neither of this
// var's two sources imports tools_test — and asserts they still agree, so a
// rename on either side fails a test here rather than silently drifting.
var KnowledgeBaseMarkerNames = []string{".omnipus-vault", ".obsidian"}

// isKnowledgeBaseEntry reports whether entry — a child of the directory
// handle was resolved for — is itself a knowledge base, by checking for
// either marker directory through the SAME confined handle list_directory
// already holds (PathHandle.hasSubdir), so a mount is covered exactly as it
// is for every other read through that handle: ResolvePath already anchored
// handle at the mount's own root when the listed path resolved into one
// (resolvepath.go's newMountRootHandle), and hasSubdir's stat runs against
// that same confinement.
//
// Only entries that IsDir() are worth checking; a regular file or symlink
// can never be a knowledge base root.
func isKnowledgeBaseEntry(handle *PathHandle, entry os.DirEntry) bool {
	if !entry.IsDir() {
		return false
	}
	for _, marker := range KnowledgeBaseMarkerNames {
		if handle.hasSubdir(entry.Name() + "/" + marker) {
			return true
		}
	}
	return false
}

// formatDirEntries renders one page of a directory listing. offset/limit are
// already validated by the caller (offset >= 0, 1 <= limit <= maxListDirEntries).
// A page that does not cover the whole directory carries a framing line
// stating the total and the next offset, so the model can page deliberately
// rather than guess whether it saw everything.
//
// handle is the ALREADY-RESOLVED, already-confined directory the entries
// came from (list_directory's own ResolvePath call) — reused here, not
// re-resolved, to mark a knowledge-base subdirectory (KB: rather than DIR:)
// at the cost of one targeted stat per rendered directory entry rather than
// a second path resolution pass. Only entries in the rendered PAGE are
// checked, matching the cost discipline
// pkg/gateway/rest_library.go's own detectKnowledgeBaseInRoot documents for
// the identical question over the REST listing.
func formatDirEntries(ctx context.Context, handle *PathHandle, entries []os.DirEntry, offset, limit int) *ToolResult {
	entries = fspolicy.VisibleDirectoryEntries(handle.abs, entries, handle.policy)
	// #1017: saved views placed in this folder follow the folder's own
	// entries as VIEW: lines, inside the same paging.
	viewLines := placedViewLines(ctx, handle)
	total := len(entries) + len(viewLines)
	start := min(offset, total)
	end := min(start+limit, total)

	var result strings.Builder
	for i := start; i < end; i++ {
		if i >= len(entries) {
			result.WriteString(viewLines[i-len(entries)] + "\n")
			continue
		}
		entry := entries[i]
		switch {
		case isKnowledgeBaseEntry(handle, entry):
			result.WriteString("KB:   " + entry.Name() + "\n")
		case entry.IsDir():
			result.WriteString("DIR:  " + entry.Name() + "\n")
		default:
			result.WriteString("FILE: " + entry.Name() + "\n")
		}
	}
	if start > 0 || end < total {
		next := "end"
		if end < total {
			next = strconv.Itoa(end)
		}
		fmt.Fprintf(&result,
			"[listing: entries %d-%d of %d, offset=%d, next_offset=%s]\n",
			start, end, total, start, next)
	}
	return NewToolResult(result.String())
}
