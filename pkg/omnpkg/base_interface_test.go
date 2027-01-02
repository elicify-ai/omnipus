package omnpkg_test

// base_interface_shape_test.go — BASE-T00 (epic #1094 landing 1, base spec
// Part 5 "INTERFACE DONE" item 4; BASE-04, BASE-05, BASE-13). It pins the
// interface every lane builds against: the Go declarations of Part 1 (by
// compile-time use and reflection) and the members of the frozen contract of
// Part 2 in the generated Go and TypeScript types (DBASE-7 examples decode
// strictly into the generated Go types).
//
// Oracle: the spec text (/workspace/logs/1094/spec-base.md r3: Parts 1 and 2
// and the interface changes I1–I21), with the B6 requests R2, R3, R4, R6, R7,
// the B3/B5 requests accepted in the interface report, the Chief Architect's
// base spec check and the ruling of 09:52Z (plan download link) folded in;
// never read off the implementation. The DBASE-8 consumer examples are Go
// values built against the declarations (base_interface_examples_test.go).

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// Compile-time use: these assignments fail to compile when a name or a
// signature of Part 1 changes.
var (
	_ func(string) (bool, string)                                                                 = omnpkg.SafeFileName
	_ func(string) (bool, string)                                                                 = omnpkg.SafePackagePath
	_ func(omnpkg.ItemKind)                                                                       = omnpkg.RegisterKind
	_ func() []omnpkg.ItemKind                                                                    = omnpkg.Kinds
	_ func(string) (omnpkg.ItemKind, bool)                                                        = omnpkg.KindOf
	_ func(omnpkg.Host, omnpkg.ExportSource, omnpkg.Selection) (*omnpkg.ResolvedSelection, error) = omnpkg.ResolveSelection
	_ func([]byte, string, omnpkg.ImportTarget, omnpkg.ImportRenames) (*omnpkg.AgentPlan, error)  = omnpkg.MapAgentForImport
	_ func(omnpkg.Host, string, string, int64) (omnpkg.BundleFile, error)                         = omnpkg.CaptureFile
	_ func(omnpkg.Host, string, []byte, int64) (omnpkg.BundleFile, error)                         = omnpkg.CaptureBytes
	_ func(string, string) string                                                                 = omnpkg.OwnedSourceID
	// r7 I38 and the target_name rule:
	_ func(omnpkg.UndoParts, omnpkg.UndoMarks, omnpkg.UndoParts, []string) error = omnpkg.CheckUndoParts
	_ func(omnpkg.ItemRow) error                                                 = omnpkg.CheckRowTargetName
	_ func(*omnpkg.RunContext, *omnpkg.JournalItem) omnpkg.ReceiptLog            = (*omnpkg.RunContext).Receipts
)

// methodSet returns "Name signature" for every method of the interface I.
func methodSet(t *testing.T, iface reflect.Type) []string {
	t.Helper()
	require.Equal(t, reflect.Interface, iface.Kind(), "%s must be an interface", iface)
	out := make([]string, 0, iface.NumMethod())
	for i := 0; i < iface.NumMethod(); i++ {
		m := iface.Method(i)
		out = append(out, m.Name+" "+m.Type.String())
	}
	sort.Strings(out)
	return out
}

// fieldSet returns "Name type `tag`" for every field of struct s.
func fieldSet(t *testing.T, s reflect.Type) []string {
	t.Helper()
	require.Equal(t, reflect.Struct, s.Kind(), "%s must be a struct", s)
	out := make([]string, 0, s.NumField())
	for i := 0; i < s.NumField(); i++ {
		f := s.Field(i)
		entry := f.Name + " " + f.Type.String()
		if tag, ok := f.Tag.Lookup("json"); ok {
			entry += " json:" + tag
		}
		out = append(out, entry)
	}
	sort.Strings(out)
	return out
}

func sorted(in ...string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func TestBaseInterfaceShape(t *testing.T) {
	baseInterfaceKindAndHost(t)
	baseInterfaceSelectionAndJournal(t)
	baseInterfaceRowsAndContracts(t)
}

func baseInterfaceKindAndHost(t *testing.T) {
	t.Run("ItemKind_S3", func(t *testing.T) {
		require.Equal(t, sorted(
			"Info func() omnpkg.KindInfo",
			"Catalog func(omnpkg.Host) ([]omnpkg.CatalogItem, error)",
			"Dependencies func(omnpkg.Host, []omnpkg.ElementRef) ([]omnpkg.ElementRef, error)",
			"Owned func(omnpkg.Host, omnpkg.ElementRef, []string) ([]omnpkg.ElementRef, error)",
			"Collect func(context.Context, omnpkg.Host, []omnpkg.ElementRef) (omnpkg.KindCapture, error)",
			"Check func(omnpkg.ManifestElement, *omnpkg.Manifest, omnpkg.PayloadSource) error",
			"Plan func(context.Context, omnpkg.Host, []omnpkg.ManifestElement, omnpkg.PayloadSource, bool) (omnpkg.KindPlan, error)",
			"Write func(context.Context, omnpkg.Host, *omnpkg.JournalItem, omnpkg.PayloadSource) error",
			"Publish func(context.Context, omnpkg.Host, *omnpkg.JournalItem) error",
			"Undo func(context.Context, omnpkg.Host, omnpkg.JournalItem) error",
			"Present func(context.Context, omnpkg.Host, omnpkg.JournalItem) (bool, error)",
		), methodSet(t, reflect.TypeOf((*omnpkg.ItemKind)(nil)).Elem()))
		require.Equal(t, []string{"AfterCommit func(context.Context, omnpkg.Host, omnpkg.JournalItem) error"},
			methodSet(t, reflect.TypeOf((*omnpkg.AfterCommitter)(nil)).Elem()), "B6 R3 after-commit hook")
		require.Equal(t, []string{"WriteBatch func(context.Context, omnpkg.Host, []*omnpkg.JournalItem, omnpkg.PayloadSource) error"},
			methodSet(t, reflect.TypeOf((*omnpkg.BatchWriter)(nil)).Elem()), "r3 I6")
		require.Equal(t, []string{"CleanOwned func(context.Context, omnpkg.Host, omnpkg.ElementRef, string, *omnpkg.UndoGuard) error"},
			methodSet(t, reflect.TypeOf((*omnpkg.OwnedCleaner)(nil)).Elem()), "r3 I7, r7 I38 guard argument")
		require.Equal(t, []string{"Changed func(context.Context, omnpkg.Host, omnpkg.JournalItem) (bool, string, omnpkg.UndoParts, error)"},
			methodSet(t, reflect.TypeOf((*omnpkg.ChangeChecker)(nil)).Elem()), "r5 I30, parts per r7 U2f")
		require.Equal(t, "w1/notes", omnpkg.OwnedSourceID("w1", "notes"), "r3 I14: <owner id>/<local id>")
	})

	t.Run("KindInfo_KindPlan_KindCapture_S3", func(t *testing.T) {
		require.Equal(t, sorted(
			"Type string", "Schema int", "Prefix string", "MaxFileBytes int64",
			"MaxPerBundle int", // B6 R7
			"OwnerTypes []string", "Order int", "WritePhase int",
			"Phases []int", // B6 R2
			"PublishPhase int", "LabelOne string", "LabelMany string",
			"IncludeOption string", "ClaimsLeftOut []string", "FreeTextNoun string",
		), fieldSet(t, reflect.TypeOf(omnpkg.KindInfo{})))
		require.Equal(t, sorted(
			"Items []omnpkg.JournalItem", "Rows []omnpkg.ItemRow", "Warnings []omnpkg.Warning",
			"Renames omnpkg.ImportRenames", "Disclosures []omnpkg.PlanDisclosure",
			"JoinTargets map[string]string", // B6 R6
		), fieldSet(t, reflect.TypeOf(omnpkg.KindPlan{})))
		require.Equal(t, sorted(
			"Elements []omnpkg.BundleElement", "LeftOut []omnpkg.LeftOutItem",
			"NeedsSecret []omnpkg.NeedsSecret", "Disclosures []omnpkg.PlanDisclosure",
			"Rows []omnpkg.ItemRow",
		), fieldSet(t, reflect.TypeOf(omnpkg.KindCapture{})))
		require.Equal(t, sorted("Type string", "ID string"), fieldSet(t, reflect.TypeOf(omnpkg.ElementRef{})))
	})

	t.Run("Host_S4_and_WorkspaceAccess", func(t *testing.T) {
		require.Equal(t, sorted(
			"Home func() string",
			"ConfigPath func() string", // the file UpdateConfig writes
			"Actor func() string",
			"RunningConfig func() *config.Config",
			"UpdateConfig func(func(*config.Config) error) (omnpkg.WriteResult, error)", // I29, B4 R8
			"ReconcileMCP func() error",
			"CredentialNames func() ([]string, error)",
			"DeleteCredentials func([]string) (omnpkg.WriteResult, error)", // I29
			"CredentialInUse func(string) (bool, error)",                   // B4 R4, CA ruling 51 G1
			"AgentRecord func(string) ([]uint8, error)",
			"AgentHomeDir func(string) (string, error)",
			"IsBuiltinSkill func(string) bool",
			"IsCoreAgent func(string) bool",                              // B6 r4 RQ1
			"RemoveSkillGrants func(string) (omnpkg.WriteResult, error)", // I29
			"Workspaces func() omnpkg.WorkspaceAccess",
			"Agents func() omnpkg.AgentAccess",           // CA155 Q3 / CA159
			"Run func() *omnpkg.RunContext",              // r3 I1
			"Checkpoint func(*omnpkg.JournalItem) error", // r3 I2
		), methodSet(t, reflect.TypeOf((*omnpkg.Host)(nil)).Elem()))
		require.Equal(t, sorted(
			"Op string", "Selection *omnpkg.ResolvedSelection", "Mode string",
			"Decisions map[string]omnpkg.Decision", "Targets omnpkg.TargetLookup", "UndoPolicy string",
			"Private omnpkg.PrivateStore",   // I23
			"Renames omnpkg.ImportRenames",  // CA156 H3
			"DestinationWorkspaceID string", // CA159 Q2: no second JoinTargets map
			"Guard *omnpkg.UndoGuard",       // I38
			"unverified func(string) error", // CA ruling 78: KeepUnverified collector
		), fieldSet(t, reflect.TypeOf(omnpkg.RunContext{})), "r3 I1")
		require.Equal(t, sorted(
			"Create func(string) (io.WriteCloser, error)",
			"Open func(string) (io.ReadCloser, error)",
			"Remove func(string) error",
			"List func(string) ([]string, error)",  // I29
			"TempDir func(string) (string, error)", // CA154 option C
		), methodSet(t, reflect.TypeOf((*omnpkg.PrivateStore)(nil)).Elem()), "I23, I29, CA154")
		require.Equal(t, sorted(
			"Plan func([]string) error",
			"Done func([]string) error",
			"Planned func() ([]string, error)",
			"Completed func() ([]string, error)",
		), methodSet(t, reflect.TypeOf((*omnpkg.ReceiptLog)(nil)).Elem()), "I29")
		require.Equal(t, 20, omnpkg.MaxReceiptChunkEntries, "S8 W5: chunks of at most 20")
		require.Equal(t, omnpkg.Persistence("none"), omnpkg.PersistenceNone)
		require.Equal(t, omnpkg.Persistence("done"), omnpkg.PersistenceDone)
		require.Equal(t, omnpkg.Persistence("unknown"), omnpkg.PersistenceUnknown)
		require.Equal(t, sorted("Persistence omnpkg.Persistence", "Revision string"), fieldSet(t, reflect.TypeOf(omnpkg.WriteResult{})))
		require.Equal(t, sorted("Action string", "Ref string", "TargetID string"), fieldSet(t, reflect.TypeOf(omnpkg.Decision{})), "CA151 Q1 / CA157(b): manifest Ref reaches every decision reader")
		require.Equal(t, []string{"TargetOf func(string) (string, bool)"},
			methodSet(t, reflect.TypeOf((*omnpkg.TargetLookup)(nil)).Elem()))
		require.Equal(t, "automatic", omnpkg.UndoAutomatic)
		require.Equal(t, "person", omnpkg.UndoPerson)
		for got, want := range map[string]string{
			omnpkg.RunOpReview: "review", omnpkg.RunOpExport: "export", omnpkg.RunOpCatalog: "catalog",
			omnpkg.RunOpPreview: "preview", omnpkg.RunOpReplan: "replan", omnpkg.RunOpApply: "apply",
			omnpkg.RunOpUndo: "undo", omnpkg.RunOpRecover: "recover",
		} {
			require.Equal(t, want, got)
		}
		require.Equal(t, sorted(
			"TeamMemberCheck func(string) error",
			"IsWorkerAgent func(string) bool",
			"DelegationDepthCeiling func() int",
			"ValidateDelegation func(map[string]bool, []workspace.DelegationEdge) ([]workspace.DelegationEdge, error)",
			"DeleteWorkspace func(context.Context, string, string, []string, *omnpkg.UndoGuard) (omnpkg.WorkspaceDeleteOutcome, error)", // B6 D6-12 manifest, I41 guard
			"JoinWorkspaceTeam func(context.Context, string, string, string) (omnpkg.WriteResult, error)",                               // B6 D6-11, RB-4, W9
			"JoinTeam func(string, string) (bool, error)",                                                                               // CA159 Q4: added decided under lock
			"LeaveTeam func(string, string, *omnpkg.UndoGuard) (omnpkg.WriteResult, error)",                                             // guard checked under the same lock
			"WorkspaceCreated func(context.Context, string) error",
			"WorkspaceFootprint func(context.Context, string, []string) (omnpkg.UndoParts, error)", // CA ruling 111
		), methodSet(t, reflect.TypeOf((*omnpkg.WorkspaceAccess)(nil)).Elem()), "B6 R3, BE4 report 1")
		require.Equal(t, sorted("NotFound bool", "TasksRemoved int", "ChatsRemoved int"),
			fieldSet(t, reflect.TypeOf(omnpkg.WorkspaceDeleteOutcome{})))
		// B6 r4 RQ2: the two DeleteWorkspace sentinels are distinct errors.
		require.Error(t, omnpkg.ErrWorkspaceCleanupIncomplete)
		require.Error(t, omnpkg.ErrNeedsRunningGateway)
		require.NotErrorIs(t, omnpkg.ErrWorkspaceCleanupIncomplete, omnpkg.ErrNeedsRunningGateway)
		require.Equal(t, "instructions_unreadable", omnpkg.WorkspaceReasonInstructionsUnreadable)
		var _ *config.Config // keeps the config import tied to the Host signature above
	})
}

func baseInterfaceSelectionAndJournal(t *testing.T) {
	t.Run("Selection_S5", func(t *testing.T) {
		require.Equal(t, sorted(
			"Scope string", "AgentIDs []string", "Roots []omnpkg.ElementRef",
			"Exclude []omnpkg.ElementRef", "Types []string",
			"TypesGiven bool", // r3 I11
		), fieldSet(t, reflect.TypeOf(omnpkg.Selection{})))
		require.Equal(t, "agents", omnpkg.ScopeAgents)
		require.Equal(t, "pick", omnpkg.ScopePick)
		require.Equal(t, "workspace", omnpkg.ScopeWorkspace)
		require.Equal(t, "everything", omnpkg.ScopeEverything)
		require.Equal(t, 500, omnpkg.MaxSelectionRoots)
		require.Equal(t, 500, omnpkg.MaxBundleAgents, "founder Q125, I28")
		reasons := map[string]string{
			omnpkg.SelectionReasonNoRoots:              "no_roots",
			omnpkg.SelectionReasonTooManyAgents:        "too_many_agents",
			omnpkg.SelectionReasonDuplicateRoot:        "duplicate_root",
			omnpkg.SelectionReasonTooManyRoots:         "too_many_roots",
			omnpkg.SelectionReasonScopeRootsMismatch:   "scope_roots_mismatch",
			omnpkg.SelectionReasonRootTypeNotExport:    "root_type_not_exportable",
			omnpkg.SelectionReasonExcludeNotInSelected: "exclude_not_in_selection",
			omnpkg.SelectionReasonOwnerMissing:         "owner_missing",
			omnpkg.SelectionReasonBuiltInSkill:         "built_in_skill",
		}
		for got, want := range reasons {
			require.Equal(t, want, got)
		}
		require.Len(t, reasons, 9, "nine distinct reasons")
	})

	t.Run("Journal_S8", func(t *testing.T) {
		require.Equal(t, sorted(
			"Ref string json:ref",
			"Kind string json:kind",
			"Target string json:target",
			"Action string json:action",
			"Fingerprint string json:fingerprint,omitempty",
			"Before string json:before,omitempty",
			"State string json:state",
			"Phase int json:phase,omitempty",                 // B6 R2
			"Owner string json:owner,omitempty",              // B6 R4
			"OwnerTarget string json:owner_target,omitempty", // B6 R4
			// r3 I3:
			"Identity string json:identity,omitempty",
			"WrittenFingerprint string json:written_fingerprint,omitempty",
			"TargetRevision string json:target_revision,omitempty",
			"Unverified []string json:unverified,omitempty", // CA ruling 78
			// r7 S8 (Added replaced by the receipt log):
			"Receipts string json:receipts,omitempty",           // I29
			"Pending []string json:pending,omitempty",           // S8
			"Approved omnpkg.UndoParts json:approved,omitempty", // I37
			"Baseline omnpkg.UndoParts json:baseline,omitempty", // I40
			"KeptReason string json:kept_reason,omitempty",      // U2e reason of a kept item
			"Executable []string json:executable,omitempty",     // CA rulings 51 G2 and 52
		), fieldSet(t, reflect.TypeOf(omnpkg.JournalItem{})))
		jf := fieldSet(t, reflect.TypeOf(omnpkg.JournalFile{}))
		for _, want := range []string{
			"Version int json:version,omitempty",
			"Mode string json:mode,omitempty",
			"Items []omnpkg.JournalItem json:items,omitempty",
			"AgentIDs []string json:new_agent_ids,omitempty",
			"UndoPolicy string json:undo_policy,omitempty",         // I31
			"UndoMarks omnpkg.UndoMarks json:undo_marks,omitempty", // I37
		} {
			require.Contains(t, jf, want)
		}
		for got, want := range map[string]string{
			omnpkg.ItemStatePlanned: "planned", omnpkg.ItemStateApplying: "applying",
			omnpkg.ItemStateRefused: "refused", omnpkg.ItemStateUnchanged: "unchanged",
			omnpkg.ItemStateWritten: "written", omnpkg.ItemStatePublished: "published",
			omnpkg.ItemStateKept: "kept", omnpkg.ItemStateUndone: "undone",
			string(omnpkg.JournalCommitting): "committing", string(omnpkg.JournalRollingBack): "rolling_back",
			string(omnpkg.JournalRollbackIncomplete): "rollback_incomplete",
		} {
			require.Equal(t, want, got, "I22")
		}
		require.False(t, omnpkg.JournalCommitting.Terminal(), "committing is unfinished (K5)")
		require.False(t, omnpkg.JournalRollingBack.Terminal(), "rolling_back is continued backwards")
		require.Equal(t, 7*24*time.Hour, omnpkg.UndoWindow, "founder Q139 A")
		require.Equal(t, 5000, omnpkg.MaxUndoPartsPerItem, "L-V")
		require.Equal(t, 20000, omnpkg.MaxUndoPartsPerImport, "L-V")
		require.Equal(t, sorted("Approved omnpkg.UndoParts", "Marks omnpkg.UndoMarks", "Mark func(map[string]string) error"),
			fieldSet(t, reflect.TypeOf(omnpkg.UndoGuard{})), "I38")
		// A B2 journal encodes exactly as before: the new members are omitted.
		raw, err := json.Marshal(omnpkg.NewImportJournal(omnpkg.JournalStarted, "s", "ws", []string{"a", "b"}))
		require.NoError(t, err)
		require.JSONEq(t, `{"state":"started","new_agent_ids":["a","b"],"staging_id":"s","workspace_id":"ws"}`, string(raw))
	})

	t.Run("Renames_S7", func(t *testing.T) {
		require.Equal(t, sorted("Skills map[string]string", "Connectors map[string]string"),
			fieldSet(t, reflect.TypeOf(omnpkg.ImportRenames{})))
	})

	t.Run("Streaming_S6", func(t *testing.T) {
		require.Equal(t, sorted("Element omnpkg.ManifestElement", "Files []omnpkg.BundleFile"),
			fieldSet(t, reflect.TypeOf(omnpkg.BundleElement{})))
		require.Equal(t, sorted("Path string", "Mode int64", "Size int64", "SHA256 string", "Open func() (io.ReadCloser, error)", "ModTime time.Time"),
			fieldSet(t, reflect.TypeOf(omnpkg.BundleFile{})))
		require.Equal(t, sorted(
			"Open func(string) (io.ReadCloser, error)",
			"Size func(string) (int64, bool)",
			"Paths func() []string",
		), methodSet(t, reflect.TypeOf((*omnpkg.PayloadSource)(nil)).Elem()))
		var _ io.ReadCloser
	})

	t.Run("Manifest_fields_S2", func(t *testing.T) {
		el := fieldSet(t, reflect.TypeOf(omnpkg.ManifestElement{}))
		for _, want := range []string{
			"Ref string json:ref,omitempty",
			"Owner string json:owner,omitempty",
			"Requires []string json:requires,omitempty",
			"Executable []string json:executable,omitempty",
		} {
			require.Contains(t, el, want)
		}
		require.Contains(t, fieldSet(t, reflect.TypeOf(omnpkg.NeedsSecret{})), "UsedByRef string json:used_by_ref,omitempty")
		require.Contains(t, fieldSet(t, reflect.TypeOf(omnpkg.LeftOutItem{})), "Ref string json:ref,omitempty")
		require.Equal(t, 3, omnpkg.FormatVersionItems, "S1: landing 1 writes format 3")
	})
}

func baseInterfaceRowsAndContracts(t *testing.T) {
	t.Run("ItemRow_S10_mirrors_PackageItemRow", func(t *testing.T) {
		// Every wire member of PackageItemRow has an engine field (names in
		// Go form) so the gateway mapping is total.
		require.Equal(t, sorted(
			"Ref string", "Kind string", "KindLabel string", "SourceID string", "Name string",
			"Action string", "AgentKind string", "Owner string", "ProposedName string",
			"FinalName string", "Renamed bool", "NewID string", "WorkspaceID string",
			"TargetID string", "TargetName string", "TargetChoices []omnpkg.ItemTargetChoice",
			"Bytes int64", "Files []omnpkg.PlanFileEntry", "FileCount int",
			"Counts map[string]int", "Details []string", "RequiredBy []string",
			"Requires []string", "SecretNames []string", "AddressCheck bool", "OpenTarget string",
			"ExcludeEffect string", // r3 I12
			// Oracle corrected, CA ruling 107.
			"Overwrites []string",
			"OverwriteCount int",
		), fieldSet(t, reflect.TypeOf(omnpkg.ItemRow{})))
		require.Equal(t, sorted(
			"Ref string", "Kind string", "ID string", "Name string", "Exportable bool",
			"Reason string", "AgentKind string", "Requires []string", "Owner string",
			"ExcludeEffect string", "Bytes int64", // r3 I12, I13
			"EverythingOnly bool",
		), fieldSet(t, reflect.TypeOf(omnpkg.CatalogItem{})))
	})

	t.Run("Registry_S3", func(t *testing.T) {
		// CA155 Q3 supersedes Q-BASE-3 A for existing agents only: Replace
		// and Merge use one registered kind; Add stays on the landed path.
		// Old/new oracle recorded in authorB8a-plan-4-addendum-7.md.
		kind, ok := omnpkg.KindOf(omnpkg.ElementTypeAgent)
		if !ok {
			t.Fatal("BLOCKED: omnpkg agent kind registration not implemented — required by CA155 Q3; Replace/Merge use the generic journal, Add stays on the landed path")
		}
		require.Equal(t, "agent", kind.Info().Type)
		count := 0
		for _, k := range omnpkg.Kinds() {
			if k.Info().Type == "agent" {
				count++
			}
		}
		require.Equal(t, 1, count, "CA155: one agent kind, not duplicate journal protocols")
	})

	t.Run("Kind_order_owned_after_owner", func(t *testing.T) {
		// S3: an owned kind has a higher Order than each of its owner kinds.
		require.Less(t, omnpkg.OrderSkill, omnpkg.OrderConnector)
		require.Less(t, omnpkg.OrderConnector, omnpkg.OrderWorkspace)
		require.Less(t, omnpkg.OrderWorkspace, omnpkg.OrderAgentMemory, "agent_memory is owned by workspaces too (I36)")
		require.Less(t, omnpkg.OrderWorkspace, omnpkg.OrderWorkFiles)
		require.Less(t, omnpkg.OrderWorkspace, omnpkg.OrderKnowledge)
		for _, k := range omnpkg.Kinds() {
			info := k.Info()
			for _, ownerType := range info.OwnerTypes {
				if owner, ok := omnpkg.KindOf(ownerType); ok {
					require.Greater(t, info.Order, owner.Info().Order, "%s must sort after its owner %s", info.Type, ownerType)
				}
			}
		}
	})

	t.Run("Error_codes_2_4", func(t *testing.T) {
		codes := map[string]string{
			omnpkg.CodeExportSelectionInvalid:  "export_selection_invalid",
			omnpkg.CodeAgentNotFound:           "agent_not_found",
			omnpkg.CodeWorkspaceNotFound:       "workspace_not_found",
			omnpkg.CodeSkillNotFound:           "skill_not_found",
			omnpkg.CodeConnectorNotFound:       "connector_not_found",
			omnpkg.CodeSkillNotExportable:      "skill_not_exportable",
			omnpkg.CodeWorkspaceNotExportable:  "workspace_not_exportable",
			omnpkg.CodeTooManyConnectors:       "too_many_connectors",
			omnpkg.CodeTooManyElements:         "too_many_elements",
			omnpkg.CodeExportTooLarge:          "export_too_large",
			omnpkg.CodeInvalidElement:          "invalid_element",
			omnpkg.CodeElementNotCreatable:     "element_not_creatable",
			omnpkg.CodeManifestMismatch:        "manifest_mismatch",
			omnpkg.CodeElementTypeNotSupported: "element_type_not_supported",
			omnpkg.CodeNameSuffixExhausted:     "name_suffix_exhausted",
			omnpkg.CodeTargetAmbiguous:         "target_ambiguous",
			omnpkg.CodePlanDigestMismatch:      "plan_digest_mismatch",
			omnpkg.CodeNotBuilt:                "not_built",
			omnpkg.CodePlanDigestRequired:      "plan_digest_required",
			omnpkg.CodeTargetNotAllowed:        "target_not_allowed",
			omnpkg.CodeTargetChanged:           "target_changed",
			omnpkg.CodePlanStale:               "plan_stale",
			omnpkg.CodePayloadChanged:          "payload_changed",
			omnpkg.CodeMemoryNotExportable:     "memory_not_exportable",
			omnpkg.CodeImportNotFound:          "import_not_found",      // founder Q128
			omnpkg.CodeImportAlreadyUndone:     "import_already_undone", // founder Q128
		}
		for got, want := range codes {
			require.Equal(t, want, got)
		}
		require.Len(t, codes, 26, "twenty-six distinct frozen codes")
		require.Equal(t, "owner_mismatch", omnpkg.ManifestReasonOwnerMismatch, "B5 R-B5-3")
		require.Equal(t, "name_not_rewritable", omnpkg.CreateReasonNameNotRewritable, "B3 R-4")
		require.Equal(t, "target_changed", omnpkg.UndoneReasonTargetChanged)
		for got, want := range map[string]string{
			omnpkg.ManifestReasonRefMismatch:      "ref_mismatch",
			omnpkg.ManifestReasonDuplicateRef:     "duplicate_ref",
			omnpkg.ManifestReasonDanglingOwner:    "dangling_owner",
			omnpkg.ManifestReasonDanglingRequires: "dangling_requires",
			omnpkg.ManifestReasonOwnerNotAllowed:  "owner_not_allowed",
			omnpkg.WarnSkillRenamed:               "skill_renamed",
			omnpkg.WarnConnectorRenamed:           "connector_renamed",
			omnpkg.SkippedReasonTypeNotSupported:  "type_not_supported",
		} {
			require.Equal(t, want, got)
		}
	})

	// Founder Q124 (3 Dec 2026, "descope it completely"): no mounted-folder
	// type, catalog line or later-version text anywhere in the contract.
	t.Run("No_mounted_folders_Q124", func(t *testing.T) {
		files, err := filepath.Glob(filepath.Join(repoRoot(t), "contracts", "components", "schemas", "Package*.yaml"))
		require.NoError(t, err)
		require.NotEmpty(t, files)
		files = append(files,
			filepath.Join(repoRoot(t), "contracts", "components", "schemas", "ErrorResponse.yaml"),
			filepath.Join(repoRoot(t), "contracts", "openapi.yaml"))
		for _, f := range files {
			raw, err := os.ReadFile(f)
			require.NoError(t, err)
			low := strings.ToLower(string(raw))
			require.NotContains(t, low, "mounted_folder", f)
			require.NotContains(t, low, "mounted folders come", f)
			require.NotContains(t, low, "mount_not_found", f)
		}
	})

	t.Run("Generated_Go_carries_Part2", func(t *testing.T) {
		checkGeneratedGo(t)
	})

	t.Run("Generated_TS_carries_Part2", func(t *testing.T) {
		checkGeneratedTS(t)
	})

	t.Run("DBASE7_examples_decode_strictly", func(t *testing.T) {
		checkDBASE7(t)
	})

	t.Run("DBASE8_consumer_examples", func(t *testing.T) {
		checkDBASE8(t)
	})

	_ = context.Background
}

// jsonMembers returns the JSON member names of struct s (pointers dereferenced).
func jsonMembers(s reflect.Type) map[string]reflect.Type {
	for s.Kind() == reflect.Pointer || s.Kind() == reflect.Slice {
		s = s.Elem()
	}
	out := map[string]reflect.Type{}
	if s.Kind() != reflect.Struct {
		return out
	}
	for i := 0; i < s.NumField(); i++ {
		f := s.Field(i)
		name := strings.Split(f.Tag.Get("json"), ",")[0]
		if name != "" && name != "-" {
			out[name] = f.Type
		}
	}
	return out
}

func requireMembers(t *testing.T, what string, s reflect.Type, members ...string) {
	t.Helper()
	got := jsonMembers(s)
	for _, m := range members {
		_, ok := got[m]
		require.True(t, ok, "%s: generated Go type has no member %q", what, m)
	}
}

func member(t *testing.T, s reflect.Type, name string) reflect.Type {
	t.Helper()
	typ, ok := jsonMembers(s)[name]
	require.True(t, ok, "no member %q in %s", name, s)
	return typ
}

var rowMembers = []string{
	"ref", "kind", "kind_label", "source_id", "name", "action", "agent_kind", "owner",
	"proposed_name", "final_name", "renamed", "new_id", "workspace_id", "target_id",
	"target_name", "target_choices", "bytes", "files", "file_count", "counts", "details",
	"required_by", "requires", "secret_names", "address_check", "open_target",
	"exclude_effect",                // r3 I18
	"overwrites", "overwrite_count", // CA rulings 65 and 66, decisions/2026-12-03-ca-1094-b3-b5-rulings.md (coordination repo)
}

func checkGeneratedGo(t *testing.T) {
	requireMembers(t, "PackageElementRef", reflect.TypeOf(gen.PackageElementRef{}), "type", "id")
	requireMembers(t, "PackageImportDecision", reflect.TypeOf(gen.PackageImportDecision{}), "ref", "action", "target_id")
	requireMembers(t, "PackageItemRow", reflect.TypeOf(gen.PackageItemRow{}), rowMembers...)
	require.Len(t, jsonMembers(reflect.TypeOf(gen.PackageItemRow{})), len(rowMembers), "PackageItemRow has exactly the Part 2 members")
	requireMembers(t, "PackageItemRow.target_choices", member(t, reflect.TypeOf(gen.PackageItemRow{}), "target_choices"), "id", "name")
	requireMembers(t, "PackageItemRow.files", member(t, reflect.TypeOf(gen.PackageItemRow{}), "files"), "path", "size")

	cat := reflect.TypeOf(gen.PackageCatalog{})
	requireMembers(t, "PackageCatalog", cat, "scopes", "kinds", "items", "options")
	requireMembers(t, "PackageCatalog.scopes", member(t, cat, "scopes"), "scope", "label", "available", "unavailable_reason")
	requireMembers(t, "PackageCatalog.kinds", member(t, cat, "kinds"), "kind", "label_one", "label_many", "available", "unavailable_reason")
	requireMembers(t, "PackageCatalog.items", member(t, cat, "items"), "ref", "kind", "id", "name", "exportable", "reason", "agent_kind", "requires", "owner",
		"exclude_effect", "bytes") // r3 I18
	requireMembers(t, "PackageImportPlanRequest", reflect.TypeOf(gen.PackageImportPlanRequest{}), "mode", "decisions") // r3 I15
	requireMembers(t, "PackageExportRequest", reflect.TypeOf(gen.PackageExportRequest{}), "plan_id")                   // r3 I17
	undo := reflect.TypeOf(gen.PackageImportUndoResult{})                                                              // founder Q128
	requireMembers(t, "PackageImportUndoResult", undo, "staging_id", "removed_items", "kept_items")
	requireMembers(t, "PackageImportUndoResult.kept_items", member(t, undo, "kept_items"), "ref", "kind", "name", "target_id", "reason")
	requireMembers(t, "PackageCatalog.options", member(t, cat, "options"), "type", "label", "description", "available", "unavailable_reason", "owner_kinds")

	sel := []string{"scope", "agent_ids", "roots", "exclude", "types"}
	requireMembers(t, "PackageExportPlanRequest", reflect.TypeOf(gen.PackageExportPlanRequest{}), sel...)
	requireMembers(t, "PackageExportRequest", reflect.TypeOf(gen.PackageExportRequest{}), sel...)
	for _, tt := range []reflect.Type{reflect.TypeOf(gen.PackageExportPlanRequest{}), reflect.TypeOf(gen.PackageExportRequest{}), reflect.TypeOf(gen.PackageImportApplyRequest{})} {
		_, has := jsonMembers(tt)["mounts"]
		require.False(t, has, "%s must not carry mounts (B6 R5, CA base spec check)", tt)
	}
	_, has := jsonMembers(reflect.TypeOf(gen.PackageElementRef{}))["scope_id"]
	require.False(t, has, "PackageElementRef must not carry scope_id (B6 R5)")

	plan := reflect.TypeOf(gen.PackageExportPlan{})
	requireMembers(t, "PackageExportPlan", plan, "items", "size_estimate_bytes", "entry_count")
	requireMembers(t, "PackageExportPlan.left_out", member(t, plan, "left_out"), "ref", "exclude_effect")
	requireMembers(t, "PackageExportPlan.needs_secrets", member(t, plan, "needs_secrets"), "used_by_ref")
	requireMembers(t, "PackageExportPlan.disclosures", member(t, plan, "disclosures"), "items", "refs")

	pv := reflect.TypeOf(gen.PackageImportPreview{})
	requireMembers(t, "PackageImportPreview", pv, "items", "needs_target_workspace", "disclosures", "mode", "plan_digest")
	requireMembers(t, "PackageImportPreview.warnings", member(t, pv, "warnings"), "ref")
	requireMembers(t, "PackageImportPreview.skipped_elements", member(t, pv, "skipped_elements"), "ref", "reason")
	requireMembers(t, "PackageImportPreview.needs_secrets", member(t, pv, "needs_secrets"), "used_by_ref")

	requireMembers(t, "PackageImportApplyRequest", reflect.TypeOf(gen.PackageImportApplyRequest{}), "mode", "workspace_id", "plan_digest", "decisions")
	requireMembers(t, "PackageImportResult", reflect.TypeOf(gen.PackageImportResult{}), "items", "disclosures",
		"undo_until") // I33, Q139
	requireMembers(t, "PackageImportUndoneDetails", reflect.TypeOf(gen.PackageImportUndoneDetails{}), "removed_items", "failed_ref", "reason",
		"deferred") // I34, L-R
	requireMembers(t, "PackageImportState", reflect.TypeOf(gen.PackageImportState{}), "state", "result", "undo_until") // I33 readback
	// CA ruling 77 (decisions/2026-12-03-ca-1094-b3-b5-rulings.md, coordination
	// repo): partly_undone is a readback state.
	for _, st := range []string{"staging", "applying", "committed", "undone", "partly_undone", "expired"} {
		require.True(t, gen.PackageImportStateState(st).Valid(), "I33 readback state %s", st)
	}
	// CA ruling 78 (same file): the person's Undo answers leftovers, as the
	// automatic undo's details do.
	requireMembers(t, "PackageImportUndoResult", undo, "leftovers")
	requireMembers(t, "PackageImportUndoneDetails", reflect.TypeOf(gen.PackageImportUndoneDetails{}), "leftovers")
	// CA ruling 80 (same file): leftovers capped at 50 with the full number
	// beside it on both answers; the summary list carries partly_undone, and
	// CA ruling 81 adds expired, with the same meaning as the readback state.
	requireMembers(t, "PackageImportUndoResult", undo, "leftover_count")
	requireMembers(t, "PackageImportUndoneDetails", reflect.TypeOf(gen.PackageImportUndoneDetails{}), "leftover_count")
	for _, st := range []string{"applying", "committed", "undone", "partly_undone", "expired"} {
		require.True(t, gen.PackageImportSummaryState(st).Valid(), "rulings 80/81: summary state %s", st)
	}
	requireMembers(t, "PackageImportUndoResult.kept_items", member(t, undo, "kept_items"), "holds")
	// CA ruling 70 (decisions/2026-12-03-ca-1094-b3-b5-rulings.md, coordination
	// repo): Undo answers warnings with the apply result's item shape.
	requireMembers(t, "PackageImportUndoResult.warnings", member(t, undo, "warnings"), "code", "element_source_id", "message", "items")
	for _, r := range []string{
		omnpkg.UndoKeptChangedSinceImport, omnpkg.UndoKeptChangedDuringUndo, omnpkg.UndoKeptHoldsChangedItem,
		omnpkg.UndoKeptFinalStateMissing, omnpkg.UndoKeptRemovalInterrupted, omnpkg.UndoKeptTooManyParts,
		omnpkg.UndoKeptNoChangeChecker, omnpkg.UndoKeptUnverifiedItem,
	} {
		require.True(t, gen.PackageImportUndoResultKeptItemsReason(r).Valid(), "kept reason %s is in the contract (U2e, L-V)", r)
	}
	requireMembers(t, "PackageCatalog.scopes", member(t, cat, "scopes"), "default_types")                 // I32
	requireMembers(t, "PackageCatalog.kinds", member(t, cat, "kinds"), "root_eligible", "include_option") // I32
	requireMembers(t, "PackageCatalog.options", member(t, cat, "options"), "default_on")                  // I32
	requireMembers(t, "McpServer", reflect.TypeOf(gen.McpServer{}), "missing_secrets")

	man := reflect.TypeOf(gen.PackageManifest{})
	requireMembers(t, "PackageManifest.needs_secrets", member(t, man, "needs_secrets"), "used_by_ref")
	requireMembers(t, "PackageManifest.left_out", member(t, man, "left_out"), "ref")
	requireMembers(t, "PackageManifest.selection", member(t, man, "selection"), "scope", "agent_ids", "roots", "exclude", "types")
	requireMembers(t, "PackageManifest.elements", member(t, man, "elements"), "ref", "owner", "requires", "executable")
}

// repoRoot is the repository root (two levels above this file's package).
func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// tsBlock returns the body of `<name>: {` in the generated openapi-types.ts
// components block (brace-matched).
func tsBlock(t *testing.T, src, name string) string {
	t.Helper()
	re := regexp.MustCompile(`\n\s+` + regexp.QuoteMeta(name) + `: \{`)
	loc := re.FindStringIndex(src)
	require.NotNil(t, loc, "generated TS has no type %s", name)
	depth := 0
	for i := loc[1] - 1; i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return src[loc[1]:i]
			}
		}
	}
	t.Fatalf("unbalanced braces after %s", name)
	return ""
}

func requireTSMembers(t *testing.T, block, what string, members ...string) {
	t.Helper()
	for _, m := range members {
		re := regexp.MustCompile(`(?m)^\s+(?:/\*\*[^\n]*\*/\s*)?` + regexp.QuoteMeta(m) + `\??: `)
		require.True(t, re.MatchString(block), "generated TS %s has no member %q", what, m)
	}
}

func checkGeneratedTS(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "src", "lib", "api", "generated", "openapi-types.ts"))
	require.NoError(t, err)
	src := string(raw)
	requireTSMembers(t, tsBlock(t, src, "PackageElementRef"), "PackageElementRef", "type", "id")
	requireTSMembers(t, tsBlock(t, src, "PackageImportDecision"), "PackageImportDecision", "ref", "action", "target_id")
	requireTSMembers(t, tsBlock(t, src, "PackageItemRow"), "PackageItemRow", rowMembers...)
	requireTSMembers(t, tsBlock(t, src, "PackageCatalog"), "PackageCatalog", "scopes", "kinds", "items", "options",
		"label_one", "label_many", "exportable", "owner_kinds", "unavailable_reason")
	requireTSMembers(t, tsBlock(t, src, "PackageExportPlanRequest"), "PackageExportPlanRequest", "scope", "agent_ids", "roots", "exclude", "types")
	requireTSMembers(t, tsBlock(t, src, "PackageExportRequest"), "PackageExportRequest", "scope", "agent_ids", "roots", "exclude", "types")
	requireTSMembers(t, tsBlock(t, src, "PackageExportPlan"), "PackageExportPlan", "items", "size_estimate_bytes", "entry_count", "used_by_ref", "refs")
	requireTSMembers(t, tsBlock(t, src, "PackageImportPreview"), "PackageImportPreview", "items", "needs_target_workspace", "disclosures", "mode", "plan_digest", "used_by_ref", "reason")
	requireTSMembers(t, tsBlock(t, src, "PackageImportApplyRequest"), "PackageImportApplyRequest", "plan_digest", "decisions")
	requireTSMembers(t, tsBlock(t, src, "PackageImportResult"), "PackageImportResult", "items", "disclosures")
	requireTSMembers(t, tsBlock(t, src, "PackageImportUndoneDetails"), "PackageImportUndoneDetails", "removed_items", "failed_ref", "reason")
	requireTSMembers(t, tsBlock(t, src, "McpServer"), "McpServer", "missing_secrets")
	requireTSMembers(t, tsBlock(t, src, "PackageImportPlanRequest"), "PackageImportPlanRequest", "mode", "decisions")
	requireTSMembers(t, tsBlock(t, src, "PackageExportRequest"), "PackageExportRequest", "plan_id")
	require.Contains(t, src, `"/packages/catalog"`, "TS paths carry GET /packages/catalog")
	require.Contains(t, src, `"/packages/import/{staging_id}/preview"`, "TS paths carry the replan (r3 I15)")
	require.Contains(t, src, `"/packages/export/plan/{plan_id}/file"`, "TS paths carry the plan download link (CA 09:52Z)")
	require.Contains(t, src, "replanPackageImport", "r3 I15 operationId")
	require.NotContains(t, src, "getPackageImportPreview", "r3 I15: the GET mode preview is replaced")
	require.Contains(t, src, "downloadPackageExport", "plan download operationId (base r5 K27)")
	require.NotContains(t, src, "downloadPackageExportPlanFile", "base r5 K27 renamed it")
	require.Contains(t, src, `"/packages/import/{staging_id}/undo"`, "TS paths carry Undo this import (founder Q128)")
	require.Contains(t, src, "undoPackageImport", "founder Q128 operationId")
	requireTSMembers(t, tsBlock(t, src, "PackageImportUndoResult"), "PackageImportUndoResult", "staging_id", "removed_items", "kept_items", "holds")
	// CA ruling 70: the apply result names audit_off among its warning codes,
	// and the Undo result carries a warnings list.
	requireTSMembers(t, tsBlock(t, src, "PackageImportUndoResult"), "PackageImportUndoResult", "warnings")
	// CA rulings 77 and 78 (same rulings file).
	requireTSMembers(t, tsBlock(t, src, "PackageImportUndoResult"), "PackageImportUndoResult", "leftovers")
	require.Contains(t, tsBlock(t, src, "PackageImportState"), `"partly_undone"`, "ruling 77: partly_undone in the readback states")
	require.Contains(t, tsBlock(t, src, "PackageImportUndoneDetails"), "unverified_addition:<ref>/<path>", "ruling 78: leftover names the item and the room path")
	require.Contains(t, tsBlock(t, src, "PackageImportUndoResult"), "unverified_addition:<ref>/<path>", "ruling 78: same leftover format on the person's Undo")
	// CA rulings 80 and 81 (same rulings file).
	requireTSMembers(t, tsBlock(t, src, "PackageImportUndoResult"), "PackageImportUndoResult", "leftover_count")
	for _, block := range []string{"PackageImportUndoResult", "PackageImportUndoneDetails"} {
		b := tsBlock(t, src, block)
		require.Contains(t, b, `A ref never contains "/"`, "ruling 80: %s documents the split at the first /", block)
		require.Contains(t, b, "leftover_count", "ruling 80: %s has the full number", block)
	}
	// The TS types carry no maxItems; the generated Zod schema does.
	zraw, err := os.ReadFile(filepath.Join(repoRoot(t), "src", "lib", "api", "generated", "schemas.ts"))
	require.NoError(t, err)
	zsrc := string(zraw)
	for _, name := range []string{"PackageImportUndoResult", "PackageImportUndoneDetails"} {
		head := "export const " + name + ": "
		i := strings.Index(zsrc, head)
		require.GreaterOrEqual(t, i, 0, "generated Zod has no schema %s", name)
		body := zsrc[i+len(head):]
		if j := strings.Index(body, "export const "); j >= 0 {
			body = body[:j]
		}
		require.Contains(t, body, "leftovers: z.array(z.string()).max(50)", "ruling 80: %s caps leftovers at 50", name)
	}
	for _, st := range []string{`"partly_undone"`, `"expired"`} {
		require.Contains(t, tsBlock(t, src, "PackageImportSummary"), st, "rulings 80/81: summary state %s", st)
	}
	require.Contains(t, tsBlock(t, src, "PackageImportResult"), "audit_off", "ruling 70: audit_off in the apply warning codes")
	// CA ruling 68 point 3 (same rulings file): the screen may leave out one
	// owned part, so the plan request says so.
	require.Contains(t, tsBlock(t, src, "PackageExportPlanRequest"), "An owned part may be excluded on its own", "ruling 68: exclude of one owned part")
	requireTSMembers(t, tsBlock(t, src, "PackageImportState"), "PackageImportState", "state", "result", "undo_until")
	requireTSMembers(t, tsBlock(t, src, "PackageImportResult"), "PackageImportResult", "undo_until")
	requireTSMembers(t, tsBlock(t, src, "PackageImportUndoneDetails"), "PackageImportUndoneDetails", "deferred")
	requireTSMembers(t, tsBlock(t, src, "PackageCatalog"), "PackageCatalog", "default_types", "root_eligible", "include_option", "default_on")
	require.Contains(t, src, "getPackageImport", "I33 readback operationId")
	require.Contains(t, src, "insufficient_disk", "I34 code in the error text")
	// Declared inversion of the I27 check, CA rulings 64 and 64a
	// (decisions/2026-12-03-ca-1094-b3-b5-rulings.md) on the founder's Q2 A
	// (decisions/2026-12-04-founder-nine-topics-and-export-q1-q2.md, both in
	// the coordination repo): no password on apply or undo. The package error
	// text and the apply and undo route texts no longer name reauth_required
	// or X-Reauth-Token.
	// Scoped to those blocks only, because other routes still use the token.
	for _, b := range []string{"ErrorResponse", `"/packages/import/{staging_id}/apply"`, "applyPackageImport",
		`"/packages/import/{staging_id}/undo"`, "undoPackageImport"} {
		block := tsBlock(t, src, b)
		require.NotContains(t, block, "reauth_required", "ruling 64: %s names no password code", b)
		require.NotContains(t, block, "X-Reauth-Token", "ruling 64: %s names no password header", b)
	}
	for _, b := range []string{`"/packages/import/{staging_id}/apply"`, `"/packages/import/{staging_id}/undo"`} {
		require.Contains(t, tsBlock(t, src, b), "No password is asked (founder, 4 Dec 2026)", "ruling 64a route text in %s", b)
	}
	require.Contains(t, strings.ToLower(src), "may now be the imported version", "Q-BASE-E result line")
}

// decodeStrict decodes raw into dst refusing unknown members.
func decodeStrict(raw string, dst any) error {
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

// checkDBASE7: one example per new or changed schema decodes strictly into the
// generated Go type (every member exists), and the negatives fail.
func checkDBASE7(t *testing.T) {
	row := `{"ref":"skill:notes","kind":"skill","kind_label":"Skills","source_id":"notes","name":"notes",` +
		`"action":"add","owner":"agent:a","proposed_name":"notes-imported","final_name":"notes-imported",` +
		`"renamed":true,"new_id":"n2","workspace_id":"ws","target_id":"t","target_name":"T",` +
		`"target_choices":[{"id":"t","name":"T"}],"bytes":10,"files":[{"path":"omnipus/skills/notes/SKILL.md","size":10}],` +
		`"file_count":1,"counts":{"notes":3},"details":["Will be added."],"required_by":["agent:a"],` +
		`"requires":[],"secret_names":["API_KEY"],"address_check":false,"open_target":"skills","agent_kind":"main"}`
	var r gen.PackageItemRow
	require.NoError(t, decodeStrict(row, &r))

	cases := []struct {
		name string
		raw  string
		dst  any
	}{
		{"PackageElementRef", `{"type":"skill","id":"notes"}`, &gen.PackageElementRef{}},
		{"PackageImportDecision", `{"ref":"skill:notes","action":"replace","target_id":"notes"}`, &gen.PackageImportDecision{}},
		{"PackageCatalog", `{"scopes":[{"scope":"everything","label":"Everything","available":true}],` +
			`"kinds":[{"kind":"skill","label_one":"skill","label_many":"Skills","available":false,"unavailable_reason":"Later."}],` +
			`"items":[{"ref":"agent:a","kind":"agent","id":"a","name":"A","exportable":true,"agent_kind":"main","requires":[]}],` +
			`"options":[{"type":"chat_history","label":"Chat history","description":"d","available":false,` +
			`"unavailable_reason":"Chat history comes in a later version.","owner_kinds":["agent"]}]}`, &gen.PackageCatalog{}},
		{"PackageExportPlanRequest", `{"scope":"pick","agent_ids":[],"roots":[{"type":"skill","id":"notes"}],` +
			`"exclude":[{"type":"connector","id":"github"}],"types":["memory","knowledge","files"]}`, &gen.PackageExportPlanRequest{}},
		{"PackageExportRequest", `{"scope":"everything","agent_ids":[],"types":["memory"]}`, &gen.PackageExportRequest{}},
		{"PackageImportApplyRequest", `{"mode":"replace","workspace_id":"ws","plan_digest":"` + strings.Repeat("a", 64) +
			`","decisions":[{"ref":"skill:notes","action":"merge"}]}`, &gen.PackageImportApplyRequest{}},
		{"PackageImportUndoneDetails", `{"staging_id":"s","removed_items":[` + row + `],"failed_ref":"skill:notes",` +
			`"reason":"step_failed","failed_step":"skill","leftovers":["skill_folder"]}`, &gen.PackageImportUndoneDetails{}},
	}
	for _, c := range cases {
		require.NoError(t, decodeStrict(c.raw, c.dst), "DBASE-7 example %s", c.name)
	}

	// Negatives: an unknown member of PackageItemRow is refused by the strict
	// decode (the schema's additionalProperties: false).
	require.Error(t, decodeStrict(strings.Replace(row, `"ref":`, `"colour":"x","ref":`, 1), &gen.PackageItemRow{}),
		"unknown member in PackageItemRow")
	// Enum checks: the generated enums do not list out-of-contract values.
	require.False(t, gen.PackageItemRowAction("export_all").Valid(), "action outside the enum")
	require.True(t, gen.PackageItemRowAction("restore").Valid(), "restore is in the enum")
	require.False(t, gen.PackageItemRowAction("skip").Valid(), "r3 I16: no skip row action")
	require.False(t, gen.PackageImportDecisionAction("skip").Valid(), "r3 I16: no skip decision")
	require.NoError(t, decodeStrict(`{"mode":"merge","decisions":[{"ref":"skill:notes","action":"merge","target_id":"notes"}]}`,
		&gen.PackageImportPlanRequest{}), "DBASE-7 PackageImportPlanRequest")
	require.NoError(t, decodeStrict(`{"agent_ids":[],"scope":"everything","plan_id":"5f0c1a2b-3d4e-4f5a-8b7c-9d0e1f2a3b4c"}`,
		&gen.PackageExportRequest{}), "DBASE-7 export with plan_id")
	var req gen.PackageExportPlanRequest
	require.NoError(t, decodeStrict(`{"scope":"agents","agent_ids":["a"],"types":["chat_history"]}`, &req))
	require.NotNil(t, req.Types)
	for _, ty := range *req.Types {
		require.False(t, ty.Valid(), "chat_history is not a types value (B9)")
	}
	// PackageElementRef.type "Skill" is refused by the contract's pattern
	// (the generated Go type carries no pattern; the schema file does).
	refYAML, err := os.ReadFile(filepath.Join(repoRoot(t), "contracts", "components", "schemas", "PackageElementRef.yaml"))
	require.NoError(t, err)
	m := regexp.MustCompile(`(?m)^\s+pattern: '([^']+)'`).FindSubmatch(refYAML)
	require.NotNil(t, m, "PackageElementRef.type has a pattern")
	pattern := regexp.MustCompile(string(m[1]))
	require.True(t, pattern.MatchString("skill"))
	require.True(t, pattern.MatchString("agent_memory"))
	require.False(t, pattern.MatchString("Skill"), "PackageElementRef.type pattern refuses Skill")
}
