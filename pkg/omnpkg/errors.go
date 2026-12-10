// Package omnpkg is the .omnpkg package-format engine (epic #1094, slice S1a,
// task T-2): the manifest, the bounded tar+zstd reader and writer, the
// universal path and entry-type checks, the agent layout checks, the
// import-side field mapping, the name suffix rule, the staging registry, the
// journal and the rollback compensation order.
//
// It is a leaf engine: it never imports pkg/gateway (or its sub-packages) and
// never reads the data folder around the stores. The gateway fills the store
// edges (ExportSource, ImportTarget, RollbackPlan).
//
// Spec: docs/internal/specs/export-import-s1-spec.md (revision 7);
// ADR: docs/internal/architecture/ADR-export-import-packages.md.
package omnpkg

import (
	"errors"
	"sort"
	"strings"
)

// Error codes (spec "Machine-Verifiable Constraints"; ErrorResponse.code).
const (
	CodeNotAPackage                = "not_a_package"
	CodePackageTooNew              = "package_too_new"
	CodeElementSchemaTooNew        = "element_schema_too_new"
	CodePackageTooLarge            = "package_too_large"
	CodeChecksumMismatch           = "checksum_mismatch"
	CodeManifestMismatch           = "manifest_mismatch"
	CodeUnsafePath                 = "unsafe_path"
	CodeUnsafeEntryType            = "unsafe_entry_type"
	CodeNoSupportedElement         = "no_supported_element"
	CodeTooManyAgents              = "too_many_agents"
	CodeElementTypeNotSupported    = "element_type_not_supported"
	CodeInvalidElement             = "invalid_element"
	CodeElementNotCreatable        = "element_not_creatable"
	CodeExternalWorkerNotSupported = "external_worker_not_supported_yet"
	CodeCoreAgentNotExportable     = "core_agent_not_exportable"
	CodeAgentFileUnreadable        = "agent_file_unreadable"
	CodeAgentPromptMissing         = "agent_prompt_missing"
	CodeExportSelectionInvalid     = "export_selection_invalid"
	CodeExportTooLarge             = "export_too_large"
	CodeStagingNotFound            = "staging_not_found"
	CodeTooManyStagedImports       = "too_many_staged_imports"
	CodeImportInProgress           = "import_in_progress"
	CodeNameSuffixExhausted        = "name_suffix_exhausted"
	CodeImportRolledBack           = "import_rolled_back"
	CodeImportRollbackIncomplete   = "import_rollback_incomplete"

	// B1 cancel lifecycle (spec "Cancel lifecycle"): a staging that is being
	// received, applied or kept for clean-up is never cancelled; a ready one
	// whose folder could not be removed is cancelled with removal pending.
	CodeStagingBusy          = "staging_busy"
	CodeStagingCleanupFailed = "staging_cleanup_failed"

	// Landing 1 base (epic #1094, contract 2.4): every kind of item.
	CodeAgentNotFound          = "agent_not_found"          // 404 (the gateway's code of B1, now raised by the resolver too)
	CodeWorkspaceNotFound      = "workspace_not_found"      // 404 (the gateway's code of B1, now a root's 404 too)
	CodeSkillNotFound          = "skill_not_found"          // 404, details.skill
	CodeConnectorNotFound      = "connector_not_found"      // 404, details.connector
	CodeSkillNotExportable     = "skill_not_exportable"     // 422, details.skill, file, reason
	CodeWorkspaceNotExportable = "workspace_not_exportable" // 422, details.reason, file (B6)
	CodeTooManyConnectors      = "too_many_connectors"      // 422, details.count, limit
	CodeTooManyElements        = "too_many_elements"        // 422, details.type, count, limit (KindInfo.MaxPerBundle, B6 R7)
	CodeTargetAmbiguous        = "target_ambiguous"         // 422, details.ref, reason (no_pick, picked_twice) (B8)
	CodePlanDigestMismatch     = "plan_digest_mismatch"     // 409 (B8; the B8 draft's plan_changed)
	CodeNotBuilt               = "not_built"                // 501; stubs of the interface commit only

	// r3 I17, I19 and B5 R-B5-6.
	CodePlanDigestRequired  = "plan_digest_required"  // 400 (replace/merge without plan_digest)
	CodeTargetNotAllowed    = "target_not_allowed"    // 422, details.ref, target_id
	CodeTargetChanged       = "target_changed"        // 409, undone details + details.target
	CodePlanStale           = "plan_stale"            // 409 (export no longer matches its review)
	CodePayloadChanged      = "payload_changed"       // 422, details.file
	CodeMemoryNotExportable = "memory_not_exportable" // 422, details.owner, file, reason (B5)

	// Founder Q128 (3 Dec 2026): one "Undo this import" for the whole import.
	CodeImportNotFound      = "import_not_found"      // 404, no committed import with this ID
	CodeImportAlreadyUndone = "import_already_undone" // 409
)

// Values of details.reason on memory_not_exportable (B5 R-B5-6).
const (
	MemoryReasonChangedWhileReading = "changed_while_reading"
	MemoryReasonFolderUnreadable    = "folder_unreadable"
)

// Values of details.reason on workspace_not_exportable (B6; BE4 report 1 F1
// adds instructions_unreadable: a link or non-regular instructions file is
// refused, never followed).
const (
	WorkspaceReasonInstructionsTooLarge   = "instructions_too_large"
	WorkspaceReasonInstructionsUnreadable = "instructions_unreadable"
	WorkspaceReasonRecordUnreadable       = "record_unreadable"
	WorkspaceReasonDelegationUnreadable   = "delegation_unreadable"
	WorkspaceReasonFileName               = "file_name"
	WorkspaceReasonFileChanged            = "file_changed"
)

// Values of details.reason on target_ambiguous (B8).
const (
	TargetReasonNoPick      = "no_pick"
	TargetReasonPickedTwice = "picked_twice"
)

// Values of details.reason on manifest_mismatch for format 3 refs (BASE-02).
const (
	ManifestReasonRefMismatch      = "ref_mismatch"
	ManifestReasonDuplicateRef     = "duplicate_ref"
	ManifestReasonDanglingOwner    = "dangling_owner"
	ManifestReasonDanglingRequires = "dangling_requires"
	ManifestReasonOwnerNotAllowed  = "owner_not_allowed"
	ManifestReasonOwnerMismatch    = "owner_mismatch" // B5 R-B5-3: an owned element whose source_id must equal its owner does not
)

// Value of details.reason on element_not_creatable when a kind cannot
// rewrite the item's name to a free one (B3 R-4).
const CreateReasonNameNotRewritable = "name_not_rewritable"

// invalid_element details.reason values of the workspace kinds (CA ruling on
// B6, 3 Dec 2026; contract ErrorResponse text).
const (
	InvalidReasonBuiltinClaim    = "builtin_claim"
	InvalidReasonDelegationCycle = "delegation_cycle"
	InvalidReasonOwnerPrefix     = "owner_prefix"
	InvalidReasonMarker          = "marker"
)

// Values of details.reason on skill_not_exportable.
const (
	SkillReasonLink        = "link"
	SkillReasonSpecialFile = "special_file"
	SkillReasonFileName    = "file_name"
	SkillReasonTooLarge    = "too_large"
)

// Values of details.limit on export_too_large (landing 1).
const (
	ExportLimitSize    = "size"
	ExportLimitEntries = "entries"
)

// Values of details.reason on an undone import (PackageImportUndoneDetails).
const (
	UndoneReasonStepFailed          = "step_failed"
	UndoneReasonChangedSincePreview = "changed_since_preview"
	UndoneReasonTargetChanged       = "target_changed"
)

// Value of skipped_elements[].reason for an element of a type this build
// does not import (BASE-03).
const SkippedReasonTypeNotSupported = "type_not_supported"

// Values of details.limit on a package_too_large refusal (FR-008).
const (
	LimitWindow    = "window"     // zstd frame asks for a window over MaxDecoderWindow
	LimitDecoded   = "decoded"    // decoded stream over MaxDecodedBytes
	LimitEntries   = "entries"    // more than MaxEntries tar entries
	LimitManifest  = "manifest"   // manifest.json over MaxManifestBytes
	LimitAgentFile = "agent_file" // an agent-owned file over MaxAgentFileBytes
)

// Values of details.check on an agent_file_unreadable refusal (Dataset D11).
const (
	CheckLink       = "link"
	CheckNotRegular = "not_regular"
	CheckUnreadable = "unreadable"
	CheckTooLarge   = "too_large"
)

// PackageError carries the wire error code plus the details.* entries the
// error table names (field, reason, limit, file, check).
type PackageError struct {
	Code   string
	Field  string
	Detail map[string]string
}

// Error implements the error interface. The message names the field and the
// details (sorted), so a refusal always names the failing file (FR-003).
func (e *PackageError) Error() string {
	var b strings.Builder
	b.WriteString("omnpkg: ")
	b.WriteString(e.Code)
	if e.Field != "" {
		b.WriteString(" (field ")
		b.WriteString(e.Field)
		b.WriteString(")")
	}
	if len(e.Detail) > 0 {
		keys := make([]string, 0, len(e.Detail))
		for k := range e.Detail {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString(" ")
			b.WriteString(k)
			b.WriteString("=")
			b.WriteString(e.Detail[k])
		}
	}
	return b.String()
}

// CodeOf returns the wire error code of err, or "" when err is nil or carries
// no code.
func CodeOf(err error) string {
	var pe *PackageError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// newErr builds a coded error with optional key/value detail pairs.
func newErr(code string, kv ...string) *PackageError {
	pe := &PackageError{Code: code}
	if len(kv) > 0 {
		pe.Detail = make(map[string]string, len(kv)/2)
		for i := 0; i+1 < len(kv); i += 2 {
			pe.Detail[kv[i]] = kv[i+1]
		}
	}
	return pe
}

// fieldErr builds a coded error naming a request/record field.
func fieldErr(code, field, reason string) *PackageError {
	pe := &PackageError{Code: code, Field: field}
	if reason != "" {
		pe.Detail = map[string]string{"reason": reason}
	}
	return pe
}

// tooLarge builds a package_too_large refusal naming the limit.
func tooLarge(limit string) *PackageError {
	return newErr(CodePackageTooLarge, "limit", limit)
}
