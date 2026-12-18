// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Package tools — ADR-046 (unified filesystem & workspace model) typed
// filesystem-resolution error taxonomy (FR-035). ResolvePath (resolvepath.go)
// returns exactly these sentinels so callers (and path_audit.go's
// classifyPathDenialReason) can classify a denial with errors.Is instead of
// sniffing an error message string.

package tools

import (
	"errors"
	"fmt"
)

// ErrOutsideScope means the resolved path falls outside the turn's effective
// working directory and the effective filesystem_scope is not
// fspolicy.FSScopeUnrestricted, so the operation is refused (FR-005/FR-016).
//
// The message deliberately includes both "access denied" and "outside" so it
// stays compatible with pre-existing callers/tests that assert on either
// phrase (the two legacy validators this error class supersedes,
// validatePathWithAllowPaths and getSafeRelPath, used one or the other).
var ErrOutsideScope = errors.New("access denied: path is outside the effective filesystem scope")

// ErrCarveOut means the resolved path falls on or under one of the
// $OMNIPUS_HOME-anchored carve-out roots (master.key, credentials.json,
// agents/, workspaces/) that FR-017 denies unconditionally, regardless of
// filesystem_scope.
var ErrCarveOut = errors.New("access denied: path is a protected carve-out ($OMNIPUS_HOME-anchored)")

// ErrProtectedProgramFolder means a write resolved into the packaged
// document Python's program folder (programFolderWriteDenial). Like
// ErrCarveOut it is never grantable: no path grant, mount or operator write
// allowance reopens it.
var ErrProtectedProgramFolder = errors.New("access denied: path is inside a protected program folder")

// ErrApprovalDenied is RESERVED for P2's filesystem_scope=ask flow: an
// operator explicitly denied an approval request for this path. No P1 code
// path returns this value.
var ErrApprovalDenied = errors.New("access denied: approval was denied for this path")

// ErrApprovalUnavailable is RESERVED for P2's filesystem_scope=ask flow: no
// interactive approver was reachable for this turn (TurnOrigin fail-closed).
// No P1 code path returns this value.
var ErrApprovalUnavailable = errors.New("access denied: no interactive approver available for this path")

// ErrPathInvalid means rawPath could not be resolved at all — an embedded
// NUL byte, or a hard (non-"not exist") failure while walking the path's
// ancestors to realpath it (e.g. a permission error, or ENAMETOOLONG).
var ErrPathInvalid = errors.New("invalid path")

// ErrHandleReadOnly means a write-capable *PathHandle method (WriteFile,
// MkdirAll) was called on a handle ResolvePath built read-only at the type
// level (T2, type-design-analyzer finding on the 8-reviewer #920 gate):
// today, exactly the handle readConfinedMountHandle (resolvepath.go) builds
// for the Judge's read-confined FSOpRead/FSOpList reach into a workspace
// mount. No production call site was ever expected to write through one of
// these handles — readConfinedMountHandle only ever resolves FSOpRead/
// FSOpList — but that was previously an invariant held by caller discipline
// alone; PathHandle.readOnly and this sentinel make the type itself refuse.
var ErrHandleReadOnly = errors.New("resolvepath: this path handle is read-only")

// PermissionDeniedResult builds a structured *ToolResult for a filesystem
// resolution denial, sharing the ONE "permission_denied" wire producer
// (PermissionDeniedPayload, result.go — contracts/asyncapi.yaml's
// PermissionDenied schema) with pkg/agent's tool-policy denial path
// (tool_denial.go's denialPayloadJSON) so the LLM sees one consistent,
// schema-valid shape for every permission denial, whether it came from
// tool-policy (loop.go) or filesystem-scope (ResolvePath) enforcement.
//
// Before issue #618's fix this built the JSON by hand with fmt.Sprintf's
// %q verb — that is Go-string quoting, not JSON quoting, and broke on any
// path containing invalid UTF-8 or a C0/C1 control byte outside \n\t\r,
// producing unparseable output the gateway's whole-document json.Unmarshal
// would reject. It also carried no length budget at all: resolvepath.go's
// ErrOutsideScope error message embeds three path-shaped values (the raw
// path, its resolved form, and the working directory — only one of which is
// rawPath itself), so an ordinary ~830-character path (a fifth of Linux's
// 4096-byte PATH_MAX) already overflowed the downstream 2000-rune
// truncation cap before it stopped being valid JSON. Both defects are now
// closed by routing through PermissionDeniedPayload, which marshals with
// encoding/json and clamps to the same 1900-rune budget the other
// structured refusal producer in pkg/tools/result.go uses (this file has
// exactly one structured refusal producer of its own — PermissionDeniedResult
// below).
//
// classErr is the typed sentinel (ErrOutsideScope/ErrCarveOut/ErrPathInvalid/
// ...) ResolvePath returned; it is preserved on the result via WithError for
// logging but never serialized directly (mirrors DelegationDeniedResult's
// pattern in result.go). detail is an optional human-readable elaboration
// (typically classErr.Error()) included as the "reason" field; when both
// detail and classErr are empty/nil, PermissionDeniedPayload defaults reason
// to a non-empty placeholder rather than omitting the field, since the
// contract requires reason with minLength:1.
//
// permanent is always true here: a filesystem-scope denial is a property of
// the path and the effective scope, both fixed for the rest of the turn —
// unlike a tool-policy "saturated" approval-queue denial, retrying the same
// call cannot succeed.
func PermissionDeniedResult(toolName string, classErr error, detail string) *ToolResult {
	message := "Access to this path is denied by filesystem policy."
	if classErr != nil && errors.Is(classErr, ErrOutsideScope) && detail != "" {
		message = detail
	}

	reason := detail
	if reason == "" && classErr != nil {
		reason = classErr.Error()
	}

	encoded, err := PermissionDeniedPayload(toolName, message, reason, true, protectedCodeFor(classErr))
	if err != nil {
		// Fall back to a plain text error if marshaling somehow fails —
		// prose the caller can still read is better than nothing. reason
		// may still be "" here (detail=="" && classErr==nil): guard it so
		// the fallback never reads "Access to this path is denied by
		// filesystem policy. ()" — an empty parenthetical with nothing
		// inside it.
		warnStructuredFailureMarshalError("PermissionDeniedResult", toolName, PermissionDeniedCode, err)
		fallbackReason := reason
		if fallbackReason == "" {
			fallbackReason = "no additional detail available"
		}
		return ErrorResult(fmt.Sprintf("%s (%s)", message, fallbackReason)).WithError(classErr)
	}

	return (&ToolResult{
		ForLLM:  string(encoded),
		IsError: true,
	}).WithError(classErr)
}

// protectedCodeFor maps a filesystem-resolution sentinel to PermissionDenied's
// optional `code` marker (#1284 fix round 1): exactly the protected-internal
// -file value for ErrCarveOut — the refusal that is never grantable in any
// permission mode — and no marker for every other denial class.
func protectedCodeFor(classErr error) string {
	if errors.Is(classErr, ErrCarveOut) {
		return ProtectedInternalFileCode
	}
	return ""
}

// ProtectedInternalFileMessage is the one refusal text bash's protected-
// operand leg returns (guardCommandClassified's classified outcome), shared
// with ProtectedInternalFileResult so the plain-string guard callers and the
// structured tool-result producer always say the same thing.
func ProtectedInternalFileMessage(path string) string {
	return fmt.Sprintf(
		"Command blocked: %q is inside Omnipus's protected internal files, which no agent command may "+
			"read or change in any mode — God Mode included. This is never grantable; work inside the "+
			"workspace and use the dedicated internal tools where one exists.", path)
}

// ProtectedInternalFileResult is the structured tool result for bash's
// protected-internal-file refusal (#1284 fix round 1, chief Q1 A): the SAME
// PermissionDenied wire shape the file tools emit, carrying code
// protected_internal_file so a consumer never parses prose to recognise the
// never-grantable refusal. permanent is always true — no mode, grant, or
// approval can reopen the protected set within the turn or any other one.
func ProtectedInternalFileResult(toolName, reason string) *ToolResult {
	encoded, err := PermissionDeniedPayload(toolName, "", reason, true, ProtectedInternalFileCode)
	if err != nil {
		warnStructuredFailureMarshalError("ProtectedInternalFileResult", toolName, ProtectedInternalFileCode, err)
		return ErrorResult(reason)
	}
	return &ToolResult{
		ForLLM:  string(encoded),
		IsError: true,
		Err:     fmt.Errorf("%w: %s", ErrCarveOut, reason),
	}
}
