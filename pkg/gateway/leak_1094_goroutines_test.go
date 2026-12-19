//go:build linux && goolm && stdjson && !race

package gateway

// #2174: this leak check does not need the race detector. It runs the 316
// inherited #1094 cases a second time, so the race job (which already runs
// those cases under -race) would do the whole selection twice. It runs in the
// normal Go Tests job with its assertions unchanged (Chief Architect, 18 Dec 2026).
//
// #2174: fixtures from the inherited #1094 selection must release their own
// background goroutines. The oracle is issue #2174, not the observed leak count.
// This Linux diagnostic also records /proc/self/status, matching measure3.sh.
// Keep the actual tests, their assertions, and the real admission seam intact.

import (
	"os"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

// A small scheduling allowance, fixed before the first measurement (#2174).
// The whole-set assertion also catches small leaks accumulated across cases.
const leak1094GoroutineSlack = 2

// not-wire-format: local process measurements only.
type leak1094Snapshot struct {
	count    int
	creators map[string][]string
}

func leak1094SnapshotNow() leak1094Snapshot {
	buf := make([]byte, 64<<10)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, len(buf)*2)
	}
	return leak1094Snapshot{count: runtime.NumGoroutine(), creators: leak1094GroupCreators(string(buf))}
}

func leak1094GroupCreators(dump string) map[string][]string {
	grouped := make(map[string][]string)
	for _, stack := range strings.Split(strings.TrimSpace(dump), "\n\n") {
		if stack == "" {
			continue
		}
		creator := "runtime/root"
		for _, line := range strings.Split(stack, "\n") {
			if strings.HasPrefix(line, "created by ") {
				creator = strings.TrimPrefix(line, "created by ")
				// Goroutine IDs differ between snapshots; the creator does not.
				if at := strings.Index(creator, " in goroutine "); at >= 0 {
					creator = creator[:at]
				}
				break
			}
		}
		grouped[creator] = append(grouped[creator], stack)
	}
	return grouped
}

func leak1094Settle(baseline int) leak1094Snapshot {
	// Cleanup has already run. This bounds only asynchronous goroutine exit,
	// not the semantic operation, and is never extended to swallow a leak.
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := leak1094SnapshotNow()
		if got.count <= baseline || time.Now().After(deadline) {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func leak1094LogGrowth(t *testing.T, before, after leak1094Snapshot) {
	t.Helper()
	var creators []string
	for creator, stacks := range after.creators {
		if len(stacks) > len(before.creators[creator]) {
			creators = append(creators, creator)
		}
	}
	sort.Strings(creators)
	for _, creator := range creators {
		stacks := after.creators[creator]
		t.Logf("LEAK1094 creator=%s before=%d after=%d delta=%+d\n%s", creator,
			len(before.creators[creator]), len(stacks), len(stacks)-len(before.creators[creator]), strings.Join(stacks, "\n\n"))
	}
}

func leak1094LogMemory(t *testing.T, label string) {
	t.Helper()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatalf("#2174: read process memory: %v", err)
	}
	var keep []string
	for _, line := range strings.Split(string(status), "\n") {
		if strings.HasPrefix(line, "VmHWM:") || strings.HasPrefix(line, "VmRSS:") || strings.HasPrefix(line, "Threads:") {
			keep = append(keep, strings.Join(strings.Fields(line), " "))
		}
	}
	t.Logf("LEAK1094 memory=%s goroutines=%d heap_alloc_mb=%d heap_inuse_mb=%d sys_mb=%d stack_inuse_mb=%d %s",
		label, runtime.NumGoroutine(), ms.HeapAlloc>>20, ms.HeapInuse>>20, ms.Sys>>20, ms.StackInuse>>20, strings.Join(keep, " "))
}

func Test1094GoroutinesReturnToBaseline(t *testing.T) {
	// Test the reporting instrument with two known creators before trusting it.
	synthetic := "goroutine 11 [select]:\nworker()\ncreated by fixture.one in goroutine 1\n\n" +
		"goroutine 12 [select]:\nworker()\ncreated by fixture.one in goroutine 2\n\n" +
		"goroutine 13 [select]:\nworker()\ncreated by fixture.two in goroutine 1\n"
	grouped := leak1094GroupCreators(synthetic)
	if len(grouped) != 2 || len(grouped["fixture.one"]) != 2 || len(grouped["fixture.two"]) != 1 {
		t.Fatalf("#2174: creator instrument failed known 2+1 control: %v", grouped)
	}
	// Initialize process-lifetime services through the SAME ordinary fixture
	// before each before/after campaign. This child must finish its real cleanup
	// before the baseline; no resource is pinned, and no creator is ignored.
	t.Run("process_baseline", func(t *testing.T) { packageAPI(t) })
	baseline := leak1094SnapshotNow()
	leak1094LogMemory(t, "baseline")
	measured := 0
	for _, tc := range leak1094Cases() {
		t.Run(tc.name, func(t *testing.T) {
			measured++
			before := leak1094SnapshotNow()
			t.Run("fixture", tc.run)
			after := leak1094Settle(before.count)
			t.Logf("LEAK1094 case=%s before=%d after=%d delta=%+d", tc.name, before.count, after.count, after.count-before.count)
			leak1094LogGrowth(t, before, after)
			if after.count > before.count+leak1094GoroutineSlack {
				t.Errorf("#2174: %s left goroutines after fixture cleanup: before=%d after=%d allowed=%d", tc.name,
					before.count, after.count, before.count+leak1094GoroutineSlack)
			}
		})
	}
	after := leak1094Settle(baseline.count)
	leak1094LogGrowth(t, baseline, after)
	leak1094LogMemory(t, "final")
	if after.count > baseline.count+leak1094GoroutineSlack {
		t.Errorf("#2174: set left goroutines after cleanup: baseline=%d final=%d allowed=%d", baseline.count, after.count,
			baseline.count+leak1094GoroutineSlack)
	}
	t.Logf("LEAK1094 total baseline=%d final=%d delta=%+d cases=%d", baseline.count, after.count, after.count-baseline.count, measured)
}

// not-wire-format: static references to the original 316 tests in measure3's
// names-1094.txt. Running them as children makes t.Cleanup complete before each
// observation; none of their semantic assertions is copied or replaced.
type leak1094Case struct {
	name string
	run  func(*testing.T)
}

func leak1094Cases() []leak1094Case {
	return append(leak1094CasesFirst(), leak1094CasesSecond()...)
}

func leak1094CasesFirst() []leak1094Case {
	return []leak1094Case{
		{"TestPackageUndoRace_T5TwentyUntouchedGrantedAgentsWithConnectorAreUndone", TestPackageUndoRace_T5TwentyUntouchedGrantedAgentsWithConnectorAreUndone},
		{"TestAppendWarningsOnce_Rulings187189204", TestAppendWarningsOnce_Rulings187189204},
		{"TestB5GatewayMemorySideChannels", TestB5GatewayMemorySideChannels},
		{"TestB5MemoryRowsNeverAdvertiseOverwritesOnWire", TestB5MemoryRowsNeverAdvertiseOverwritesOnWire},
		{"TestB6Access_DelegationDepthCeiling", TestB6Access_DelegationDepthCeiling},
		{"TestB6Access_IsWorkerAgent", TestB6Access_IsWorkerAgent},
		{"TestB6Access_NoConfigNeverAllows", TestB6Access_NoConfigNeverAllows},
		{"TestB6Access_TeamMemberCheck", TestB6Access_TeamMemberCheck},
		{"TestB6Access_ValidateDelegation", TestB6Access_ValidateDelegation},
		{"TestB6Access_WorkspaceCreated", TestB6Access_WorkspaceCreated},
		{"TestB6BootConfigRecoveryEditSurvivesRosterSave", TestB6BootConfigRecoveryEditSurvivesRosterSave},
		{"TestB6BootHostMethodsWithoutAPI", TestB6BootHostMethodsWithoutAPI},
		{"TestB6BootNilRunReusesConstructorContext", TestB6BootNilRunReusesConstructorContext},
		{"TestB6BootReconcileMCPNoAPIIsNoOp", TestB6BootReconcileMCPNoAPIIsNoOp},
		{"TestB6BootRecoveryExactlyOneExtraPassNeverLoops", TestB6BootRecoveryExactlyOneExtraPassNeverLoops},
		{"TestB6BootRecoveryOtherErrorStaysIncompleteAfterTwoAttempts", TestB6BootRecoveryOtherErrorStaysIncompleteAfterTwoAttempts},
		{"TestB6BootRecoverySecondPassAuditSaysPass2", TestB6BootRecoverySecondPassAuditSaysPass2},
		{"TestB6BootRecoverySecondPassBeforeListener", TestB6BootRecoverySecondPassBeforeListener},
		{"TestB6BootRecoverySecondPassLogSaysPass2", TestB6BootRecoverySecondPassLogSaysPass2},
		{"TestB6BootWorkspaceAccessNeedsRunningGateway", TestB6BootWorkspaceAccessNeedsRunningGateway},
		{"TestB6CheckBeforeRemovalOrdinaryDeleteNeedsNoIO", TestB6CheckBeforeRemovalOrdinaryDeleteNeedsNoIO},
		{"TestB6DeleteWorkspace", TestB6DeleteWorkspace},
		{"TestB6DeleteWorkspaceChangedSinceApproval", TestB6DeleteWorkspaceChangedSinceApproval},
		{"TestB6DeleteWorkspaceGuardOrder", TestB6DeleteWorkspaceGuardOrder},
		{"TestB6DeleteWorkspaceLeftovers", TestB6DeleteWorkspaceLeftovers},
		{"TestB6DeleteWorkspaceManifestCredentialExactKeys", TestB6DeleteWorkspaceManifestCredentialExactKeys},
		{"TestB6DeleteWorkspaceNeedsRunningGateway", TestB6DeleteWorkspaceNeedsRunningGateway},
		{"TestB6DeleteWorkspaceNilGuardRESTParity", TestB6DeleteWorkspaceNilGuardRESTParity},
		{"TestB6DeleteWorkspaceRecordGoneResumesManifest", TestB6DeleteWorkspaceRecordGoneResumesManifest},
		{"TestB6HostCredentialInUse", TestB6HostCredentialInUse},
		{"TestB6HostCredentialNames", TestB6HostCredentialNames},
		{"TestB6HostDeleteCredentials", TestB6HostDeleteCredentials},
		{"TestB6HostDeleteCredentialsRuling113", TestB6HostDeleteCredentialsRuling113},
		{"TestB6HostReconcileMCP", TestB6HostReconcileMCP},
		{"TestB6HostRemoveSkillGrants", TestB6HostRemoveSkillGrants},
		{"TestB6HostS2DD4PartialDeleteNeverReportsDone", TestB6HostS2DD4PartialDeleteNeverReportsDone},
		{"TestB6HostS2DR1aPropagatesRealPassFailure", TestB6HostS2DR1aPropagatesRealPassFailure},
		{"TestB6HostS2DR1bDeadlineNeedsExistingClockSeam", TestB6HostS2DR1bDeadlineNeedsExistingClockSeam},
		{"TestB6HostS2DR2NoLoopIsNoOp", TestB6HostS2DR2NoLoopIsNoOp},
		{"TestB6HostUpdateConfig", TestB6HostUpdateConfig},
		{"TestB6HostUpdateConfigRuling113", TestB6HostUpdateConfigRuling113},
		{"TestB6HostUpdateConfigS2APreservation", TestB6HostUpdateConfigS2APreservation},
		{"TestB6HostUpdateConfigS2AWriteFailure", TestB6HostUpdateConfigS2AWriteFailure},
		{"TestB6OverwritePlanDigestApplyBoundary", TestB6OverwritePlanDigestApplyBoundary},
		{"TestB6UndoCredentialAuditRuling114", TestB6UndoCredentialAuditRuling114},
		{"TestB8AgentKind_AddedAgentJoinsReplacedBundleWorkspace", TestB8AgentKind_AddedAgentJoinsReplacedBundleWorkspace},
		{"TestB8AgentKind_AddStaysOnLandedPath", TestB8AgentKind_AddStaysOnLandedPath},
		{"TestB8AgentKind_AgentRootStillNotExportable", TestB8AgentKind_AgentRootStillNotExportable},
		{"TestB8AgentKind_BundleWorkspaceAndDestinationSplit", TestB8AgentKind_BundleWorkspaceAndDestinationSplit},
		{"TestB8AgentKind_JoinReceiptAndPersonUndo", TestB8AgentKind_JoinReceiptAndPersonUndo},
		{"TestB8AgentKind_MapAgentUsesFinalRenamesAtWrite", TestB8AgentKind_MapAgentUsesFinalRenamesAtWrite},
		{"TestB8AgentKind_RecoveryRestoresOnlyWritten", TestB8AgentKind_RecoveryRestoresOnlyWritten},
		{"TestB8AgentKind_ReplanNoBundleAndNoDestinationNeedsWorkspace", TestB8AgentKind_ReplanNoBundleAndNoDestinationNeedsWorkspace},
		{"TestB8AgentKind_ToolPoliciesNeverLoosenExistingOrGlobal", TestB8AgentKind_ToolPoliciesNeverLoosenExistingOrGlobal},
		{"TestB8AgentRows_AddChoicesAtTwoCandidates", TestB8AgentRows_AddChoicesAtTwoCandidates},
		{"TestB8AgentRows_AddShowsEveryNotATargetReason", TestB8AgentRows_AddShowsEveryNotATargetReason},
		{"TestB8AgentRows_NewAddWithTargetIsNotACandidate", TestB8AgentRows_NewAddWithTargetIsNotACandidate},
		{"TestB8AgentRows_NewHasNoNotTargetNotes", TestB8AgentRows_NewHasNoNotTargetNotes},
		{"TestB8AutoUndo_ExactRawRestoreRequired", TestB8AutoUndo_ExactRawRestoreRequired},
		{"TestB8Canary_RealGatewayAnswersAuditLogsAndPrivateImages", TestB8Canary_RealGatewayAnswersAuditLogsAndPrivateImages},
		{"TestB8Chain_JoinUsesReturnedCombinedRevision", TestB8Chain_JoinUsesReturnedCombinedRevision},
		{"TestB8Changed_PostDigestPhaseControlsRequired", TestB8Changed_PostDigestPhaseControlsRequired},
		{"TestB8Check_KnowledgeNotesBelongToWorkFiles", TestB8Check_KnowledgeNotesBelongToWorkFiles},
		{"TestB8Consent_AllAddNewNeedsNoDigestAndNoSignInIs401", TestB8Consent_AllAddNewNeedsNoDigestAndNoSignInIs401},
		{"TestB8Consent_MissingAndChangedDigest", TestB8Consent_MissingAndChangedDigest},
		{"TestB8Consent_SecondSignedInPersonCanReplanAndApply", TestB8Consent_SecondSignedInPersonCanReplanAndApply},
		{"TestB8Contain_ApplyingWorkspaceReplaceKeptUnverified", TestB8Contain_ApplyingWorkspaceReplaceKeptUnverified},
		{"TestB8Contain_ExternalSessionDeletionAfterDecisionKeepsAgent", TestB8Contain_ExternalSessionDeletionAfterDecisionKeepsAgent},
		{"TestB8Contain_LaterSoleAgentChatKeepsImportedAgent", TestB8Contain_LaterSoleAgentChatKeepsImportedAgent},
		{"TestB8Contain_NewWorkspaceWithImportedWorkFile", TestB8Contain_NewWorkspaceWithImportedWorkFile},
		{"TestB8Contain_Phase10RecreatedAfterApproval", TestB8Contain_Phase10RecreatedAfterApproval},
		{"TestB8DigestAdapter_TargetFieldsAndEarliestPhase", TestB8DigestAdapter_TargetFieldsAndEarliestPhase},
		{"TestB8ExportFile_AuditBeforeBytesAndHTTPPlanStale", TestB8ExportFile_AuditBeforeBytesAndHTTPPlanStale},
		{"TestB8GenericKind_ReplaceMergeAndUndo", TestB8GenericKind_ReplaceMergeAndUndo},
		{"TestB8Locks_SameShardWorkspaceTargets", TestB8Locks_SameShardWorkspaceTargets},
		{"TestB8LongOp_CancelledContextNeverWrites", TestB8LongOp_CancelledContextNeverWrites},
		{"TestB8Matrix_AgentNameKeyAndAmbiguousPick", TestB8Matrix_AgentNameKeyAndAmbiguousPick},
		{"TestB8Matrix_InvalidDecisionDoesNotWrite", TestB8Matrix_InvalidDecisionDoesNotWrite},
		{"TestB8Matrix_ModeActionAtReplanAndApply", TestB8Matrix_ModeActionAtReplanAndApply},
		{"TestB8NewAgent_BindsBundledSkillAfterAllocation", TestB8NewAgent_BindsBundledSkillAfterAllocation},
		{"TestB8Owner_ExistingWorkspaceFilesAndKnowledge", TestB8Owner_ExistingWorkspaceFilesAndKnowledge},
		{"TestB8Present_RecoveryCompletionBoundary", TestB8Present_RecoveryCompletionBoundary},
		{"TestB8R10ExportFile_CaptureReservationRefusesWhenPackingFits", TestB8R10ExportFile_CaptureReservationRefusesWhenPackingFits},
		{"TestB8R10ExportFile_PackingReservationRefusesAfterCaptureFits", TestB8R10ExportFile_PackingReservationRefusesAfterCaptureFits},
		{"TestB8R8ExportFile_ChangedCapturedShapeRefuses409PlanStale", TestB8R8ExportFile_ChangedCapturedShapeRefuses409PlanStale},
		{"TestB8R8ExportFile_LowDiskRefuses507BeforePackageOrAudit", TestB8R8ExportFile_LowDiskRefuses507BeforePackageOrAudit},
		{"TestB8R9AgentKind_ChainRefusedJoinIsNotListedInUndo", TestB8R9AgentKind_ChainRefusedJoinIsNotListedInUndo},
		{"TestB8R9WorkspaceChain_DestinationPersonUndoRestoresExactPriorTeam", TestB8R9WorkspaceChain_DestinationPersonUndoRestoresExactPriorTeam},
		{"TestB8Recovery_RestartOwnProgressAndOutsideEdit", TestB8Recovery_RestartOwnProgressAndOutsideEdit},
		{"TestB8Recovery_ReverseIntentAndPersistedPolicy", TestB8Recovery_ReverseIntentAndPersistedPolicy},
		{"TestB8ReplanAuth_SignInBypassAndHiddenEdition", TestB8ReplanAuth_SignInBypassAndHiddenEdition},
		{"TestB8Replan_ReplaceDecisionBindsApplyDigest", TestB8Replan_ReplaceDecisionBindsApplyDigest},
		{"TestB8Replan_ReviewCeilingTenMinutes", TestB8Replan_ReviewCeilingTenMinutes},
		{"TestB8Replan_SweepsExpiredStagingBeforeReadiness", TestB8Replan_SweepsExpiredStagingBeforeReadiness},
		{"TestB8ResultMode_RealSkillReplaceAndMerge", TestB8ResultMode_RealSkillReplaceAndMerge},
		{"TestB8Retention_LostApplyReadbackNeverReapplies", TestB8Retention_LostApplyReadbackNeverReapplies},
		{"TestB8Retention_SevenDaysClosesAtEquality", TestB8Retention_SevenDaysClosesAtEquality},
		{"TestB8Retention_UnfinishedReverseReadbackNeverExpires", TestB8Retention_UnfinishedReverseReadbackNeverExpires},
		{"TestB8Size_FiveHundredAgentsOneHundredMatches", TestB8Size_FiveHundredAgentsOneHundredMatches},
		{"TestB8Size_TargetChoicesPublicCap", TestB8Size_TargetChoicesPublicCap},
		{"TestB8SkillOutside_PostDigestWriteControlRequired", TestB8SkillOutside_PostDigestWriteControlRequired},
		{"TestB8SkillRoutes_ReplacePreservesCaseAndUndo", TestB8SkillRoutes_ReplacePreservesCaseAndUndo},
		{"TestB8SkillRoutes_UnstampedMergeThenAgentGrantAndUndo", TestB8SkillRoutes_UnstampedMergeThenAgentGrantAndUndo},
		{"TestB8SkillSweep_UploadDuringApplyAndUndoKeepsLiveScratch", TestB8SkillSweep_UploadDuringApplyAndUndoKeepsLiveScratch},
		{"TestB8UndoAnswer_CompareRefusal409KeepsTargetAndUndoneDetails", TestB8UndoAnswer_CompareRefusal409KeepsTargetAndUndoneDetails},
		{"TestB8UndoAnswer_ReasonClassifiesTypedAndWrappedCauses", TestB8UndoAnswer_ReasonClassifiesTypedAndWrappedCauses},
		{"TestB8WorkspaceChain_AgentKindDestinationIsReplacedWorkspace", TestB8WorkspaceChain_AgentKindDestinationIsReplacedWorkspace},
		{"TestB8WorkspaceChain_NewWorkspaceListedAddedAgents", TestB8WorkspaceChain_NewWorkspaceListedAddedAgents},
		{"TestB8WorkspaceChain_OrdinaryDestinationUnchanged", TestB8WorkspaceChain_OrdinaryDestinationUnchanged},
		{"TestB8WorkspaceChain_OutsideEditRefusedBeforeJoin", TestB8WorkspaceChain_OutsideEditRefusedBeforeJoin},
		{"TestB8WorkspaceChain_ReplacedWorkspaceMixedAgentActions", TestB8WorkspaceChain_ReplacedWorkspaceMixedAgentActions},
		{"TestB8WorkspaceReplace_NonCandidateRefusedBeforeWrite", TestB8WorkspaceReplace_NonCandidateRefusedBeforeWrite},
		{"TestBaseCatalogExecutorCancelledContext", TestBaseCatalogExecutorCancelledContext},
		{"TestBaseCatalogT14", TestBaseCatalogT14},
		{"TestBaseCatalogT14ChildReceipt", TestBaseCatalogT14ChildReceipt},
		{"TestBaseCutSkillUnknownActionRefusedAtRoutes", TestBaseCutSkillUnknownActionRefusedAtRoutes},
		{"TestBaseNoStubAtCut", TestBaseNoStubAtCut},
		{"TestBaseNoStubAtCut_PositiveControl", TestBaseNoStubAtCut_PositiveControl},
		{"TestBaseStubRecoveryKeptAuditNamesUnverifiedItem", TestBaseStubRecoveryKeptAuditNamesUnverifiedItem},
		{"TestBootWipesExportRuns", TestBootWipesExportRuns},
		{"TestCA197AgentUndo_CheckInsideHold", TestCA197AgentUndo_CheckInsideHold},
		{"TestCA197AgentUndo_ConcurrentSessionWriteBeforeCascade", TestCA197AgentUndo_ConcurrentSessionWriteBeforeCascade},
		{"TestCA198AgentUndo_MarkedAbsentRecordIsRemoved", TestCA198AgentUndo_MarkedAbsentRecordIsRemoved},
		{"TestCA198AgentUndo_UnmarkedAbsentRecordKeepsEditedFile", TestCA198AgentUndo_UnmarkedAbsentRecordKeepsEditedFile},
		{"TestCA203AgentUndo_MarkedAbsentRecordKeepsEditedSoul", TestCA203AgentUndo_MarkedAbsentRecordKeepsEditedSoul},
		{"TestCA203AgentUndo_MarkedAbsentRecordRemovesApprovedSoul", TestCA203AgentUndo_MarkedAbsentRecordRemovesApprovedSoul},
		{"TestEditSkillDelete_StampsOnlyChangedAgentsUpdatedAt", TestEditSkillDelete_StampsOnlyChangedAgentsUpdatedAt},
		{"TestExportPlanFlow_DecodedBundleCanaries", TestExportPlanFlow_DecodedBundleCanaries},
		{"TestExportPlanFlow_ImportSideBundleProof", TestExportPlanFlow_ImportSideBundleProof},
		{"TestExportPlanHandler_BenchmarkFixtureWithin5s", TestExportPlanHandler_BenchmarkFixtureWithin5s},
		{"TestExportPlanHandler_Canaries", TestExportPlanHandler_Canaries},
		{"TestExportPlanHandler_CreateAndRead", TestExportPlanHandler_CreateAndRead},
		{"TestExportPlanHandler_Guards", TestExportPlanHandler_Guards},
		{"TestExportPlanHandler_NoSecretFileOpens", TestExportPlanHandler_NoSecretFileOpens},
		{"TestExportPlanHandler_RequestValidation", TestExportPlanHandler_RequestValidation},
		{"TestExportPlanHandler_StoreCap", TestExportPlanHandler_StoreCap},
		{"TestExportPlanHandler_WritesNothing", TestExportPlanHandler_WritesNothing},
		{"TestExportReview_AllKindsInResolvedOrderAndElementsOnlyAgents", TestExportReview_AllKindsInResolvedOrderAndElementsOnlyAgents},
		{"TestExportReview_ExcludedDependenciesLeaveNoRowEdgeOrSize", TestExportReview_ExcludedDependenciesLeaveNoRowEdgeOrSize},
		{"TestExportReview_HomeInstrumentDetectsAnAddedAgentLock", TestExportReview_HomeInstrumentDetectsAnAddedAgentLock},
		{"TestExportReview_InvalidSelectionHasCodeAndReason", TestExportReview_InvalidSelectionHasCodeAndReason},
		{"TestExportReview_PostAndGetWriteNothingUnderHome", TestExportReview_PostAndGetWriteNothingUnderHome},
		{"TestExportReview_RowsCarryKindOwnerSizeFileCountAndEdges", TestExportReview_RowsCarryKindOwnerSizeFileCountAndEdges},
		{"TestExportReview_SecretsAndConnectorDisclosureFollowCaptureAndExclusion", TestExportReview_SecretsAndConnectorDisclosureFollowCaptureAndExclusion},
		{"TestExportReview_SizeEstimateSumsItemsNotElements", TestExportReview_SizeEstimateSumsItemsNotElements},
		{"TestImportCreateParity", TestImportCreateParity},
		{"TestLongOpCeilingEndsTheOperation", TestLongOpCeilingEndsTheOperation},
		{"TestLongOpDeadlinesAndBodyWriter", TestLongOpDeadlinesAndBodyWriter},
		{"TestLongOpHeartbeatEndsWithTheHandler", TestLongOpHeartbeatEndsWithTheHandler},
		{"TestLongOpHeartbeatOutlastsServerWriteTimeout", TestLongOpHeartbeatOutlastsServerWriteTimeout},
		{"TestLongOpRollingReadDeadline", TestLongOpRollingReadDeadline},
		{"TestLongOpSpecNumbers", TestLongOpSpecNumbers},
		{"TestLongOpUnsupportedConnectionIs500", TestLongOpUnsupportedConnectionIs500},
		{"TestPackageAgentRow", TestPackageAgentRow},
		{"TestPackageApplyAuditEveryOutcome", TestPackageApplyAuditEveryOutcome},
		{"TestPackageApplyAudit_OffAndFailedNeverBoth", TestPackageApplyAudit_OffAndFailedNeverBoth},
		{"TestPackageApplyCommittedAt", TestPackageApplyCommittedAt},
		{"TestPackageApply_SessionRefusalsBeforeHandler", TestPackageApply_SessionRefusalsBeforeHandler},
		{"TestPackageApply_TwoStagingsSerialised", TestPackageApply_TwoStagingsSerialised},
		{"TestPackageApplyUndo_AuthAndCSRFUnchanged", TestPackageApplyUndo_AuthAndCSRFUnchanged},
		{"TestPackageDownloadAttachmentHeaders", TestPackageDownloadAttachmentHeaders},
		{"TestPackageDownloadDocumentNavigation_AuthAndPlanGuards", TestPackageDownloadDocumentNavigation_AuthAndPlanGuards},
		{"TestPackageDownloadDocumentNavigation_ExistingExemptions", TestPackageDownloadDocumentNavigation_ExistingExemptions},
		{"TestPackageDownloadDocumentNavigation_Registered", TestPackageDownloadDocumentNavigation_Registered},
		{"TestPackageDownloadDocumentNavigation_RejectsNearMatches", TestPackageDownloadDocumentNavigation_RejectsNearMatches},
		{"TestPackageExportDownload", TestPackageExportDownload},
		{"TestPackageExportDownload_Guards", TestPackageExportDownload_Guards},
		{"TestPackageExportDownload_PlanBinding", TestPackageExportDownload_PlanBinding},
		{"TestPackageExportLedger", TestPackageExportLedger},
		{"TestPackageExportSourceCaptureAgent", TestPackageExportSourceCaptureAgent},
		{"TestPackageExportUnknownAgentsRefusedWithoutLogging", TestPackageExportUnknownAgentsRefusedWithoutLogging},
		{"TestPackageGetReadback_CommittedResult", TestPackageGetReadback_CommittedResult},
		{"TestPackageGetReadback_CommittedResultMissingSourceID", TestPackageGetReadback_CommittedResultMissingSourceID},
		{"TestPackageGetReadback_ExpirySweep", TestPackageGetReadback_ExpirySweep},
		{"TestPackageGetReadback_ReadOnly", TestPackageGetReadback_ReadOnly},
		{"TestPackageGetReadback_SevenDayBoundary", TestPackageGetReadback_SevenDayBoundary},
		{"TestPackageGetReadback_States", TestPackageGetReadback_States},
		{"TestPackageGetReadback_UnfinishedUndoNotExpired", TestPackageGetReadback_UnfinishedUndoNotExpired},
		{"TestPackageGetReadback_UnknownID", TestPackageGetReadback_UnknownID},
		{"TestPackageHostCredentialInUseWithoutRunningConfigKeepsCredential", TestPackageHostCredentialInUseWithoutRunningConfigKeepsCredential},
		{"TestPackageHostReadSide", TestPackageHostReadSide},
	}
}

func leak1094CasesSecond() []leak1094Case {
	return []leak1094Case{
		{"TestPackageImportLoop_AgentsOnlyKeepsTheB2Journal", TestPackageImportLoop_AgentsOnlyKeepsTheB2Journal},
		{"TestPackageImportLoop_BaselineAfterAfterCommit", TestPackageImportLoop_BaselineAfterAfterCommit},
		{"TestPackageImportLoop_FailedItemUndoIsIncomplete", TestPackageImportLoop_FailedItemUndoIsIncomplete},
		{"TestPackageImportLoop_FirstItemRefusedWritesNothing", TestPackageImportLoop_FirstItemRefusedWritesNothing},
		{"TestPackageImportLoop_KindItemJournaledBeforeItsWrite", TestPackageImportLoop_KindItemJournaledBeforeItsWrite},
		{"TestPackageImportLoop_LaterFailureUndoesNewestFirst", TestPackageImportLoop_LaterFailureUndoesNewestFirst},
		{"TestPackageImportLoop_OwnerTargetAndJoinTarget", TestPackageImportLoop_OwnerTargetAndJoinTarget},
		{"TestPackageImportLoop_PreviewPlansKindsWithoutAgentIDs", TestPackageImportLoop_PreviewPlansKindsWithoutAgentIDs},
		{"TestPackageImportLoop_ResultRowsReporterAndAfterCommit", TestPackageImportLoop_ResultRowsReporterAndAfterCommit},
		{"TestPackageImportLoop_ResultRowWithoutReport", TestPackageImportLoop_ResultRowWithoutReport},
		{"TestPackageImportLoop_RollingBackNotWrittenDefers", TestPackageImportLoop_RollingBackNotWrittenDefers},
		{"TestPackageImportSkillOnly", TestPackageImportSkillOnly},
		{"TestPackageImportsList", TestPackageImportsList},
		{"TestPackageItemRowWire", TestPackageItemRowWire},
		{"TestPackageItemRowWireOverwritesPreservesCapAndFullCount", TestPackageItemRowWireOverwritesPreservesCapAndFullCount},
		{"TestPackageJournalTraversalIDsRefusedWithoutIO", TestPackageJournalTraversalIDsRefusedWithoutIO},
		{"TestPackageLongOpBodyCeilingCutsSlowReaderAndFreesSlot", TestPackageLongOpBodyCeilingCutsSlowReaderAndFreesSlot},
		{"TestPackageLongOpPinApplyTwoHoursNoRollingRead", TestPackageLongOpPinApplyTwoHoursNoRollingRead},
		{"TestPackageLongOpPinExportTwoHoursNoRollingRead", TestPackageLongOpPinExportTwoHoursNoRollingRead},
		{"TestPackageLongOpPinImportUploadTwoHoursRollingRead", TestPackageLongOpPinImportUploadTwoHoursRollingRead},
		{"TestPackageLongOpPinReviewTenMinutesNoRollingRead", TestPackageLongOpPinReviewTenMinutesNoRollingRead},
		{"TestPackageLongOpPinUndoTwoHoursNoRollingRead", TestPackageLongOpPinUndoTwoHoursNoRollingRead},
		{"TestPackageLongOpRouteApplyKeepsSlowWrite", TestPackageLongOpRouteApplyKeepsSlowWrite},
		{"TestPackageLongOpRouteExportKeepsSlowAudit", TestPackageLongOpRouteExportKeepsSlowAudit},
		{"TestPackageLongOpRouteImportKeepsSlowUpload", TestPackageLongOpRouteImportKeepsSlowUpload},
		{"TestPackageLongOpRouteReviewKeepsSlowCapture", TestPackageLongOpRouteReviewKeepsSlowCapture},
		{"TestPackageLongOpRouteUndoKeepsSlowInverse", TestPackageLongOpRouteUndoKeepsSlowInverse},
		{"TestPackagePlanRoute_Refusals", TestPackagePlanRoute_Refusals},
		{"TestPackagePlanRoute_RequestBecomesSelection", TestPackagePlanRoute_RequestBecomesSelection},
		{"TestPackagePlanToWire_Items", TestPackagePlanToWire_Items},
		{"TestPackageResultOrder", TestPackageResultOrder},
		{"TestPackageRoutes_ExistingWireUnchanged", TestPackageRoutes_ExistingWireUnchanged},
		{"TestPackages_AccessRules", TestPackages_AccessRules},
		{"TestPackagesApply_MainChatScope", TestPackagesApply_MainChatScope},
		{"TestPackagesApply_ModesConcurrency", TestPackagesApply_ModesConcurrency},
		{"TestPackagesApply_NativeWorkerReachable", TestPackagesApply_NativeWorkerReachable},
		{"TestPackagesApply_NewMode", TestPackagesApply_NewMode},
		{"TestPackagesApply_PostCommitWarnings", TestPackagesApply_PostCommitWarnings},
		{"TestPackagesApply_Rollback", TestPackagesApply_Rollback},
		{"TestPackagesAudit_OffIsHonoured", TestPackagesAudit_OffIsHonoured},
		{"TestPackagesB2AgentRecordOverLimit", TestPackagesB2AgentRecordOverLimit},
		{"TestPackagesB2BuiltBundleIsFormat2AndImports", TestPackagesB2BuiltBundleIsFormat2AndImports},
		{"TestPackagesB2ExportCarriesNoSecrets", TestPackagesB2ExportCarriesNoSecrets},
		{"TestPackagesB2ExportFileNameSeveralAgents", TestPackagesB2ExportFileNameSeveralAgents},
		{"TestPackagesB2FirstAgentRefusedByCreateRules", TestPackagesB2FirstAgentRefusedByCreateRules},
		{"TestPackagesB2GoldenV2Apply", TestPackagesB2GoldenV2Apply},
		{"TestPackagesB2NameSuffixExhausted", TestPackagesB2NameSuffixExhausted},
		{"TestPackagesB2PlanReviewAcceptsSeveralAgents", TestPackagesB2PlanReviewAcceptsSeveralAgents},
		{"TestPackagesB2PreviewAndApplyOrder", TestPackagesB2PreviewAndApplyOrder},
		{"TestPackagesB2RecordPrecedesPublish", TestPackagesB2RecordPrecedesPublish},
		{"TestPackagesB2SelectionRefusals", TestPackagesB2SelectionRefusals},
		{"TestPackagesB2SynchronousExportAndCap", TestPackagesB2SynchronousExportAndCap},
		{"TestPackages_ConfigUntouched", TestPackages_ConfigUntouched},
		{"TestPackagesExport_AuditFailure", TestPackagesExport_AuditFailure},
		{"TestPackagesExportPlanID_AbsentResolvesChangedSelectionAtExportTime", TestPackagesExportPlanID_AbsentResolvesChangedSelectionAtExportTime},
		{"TestPackagesExportPlanID_ChangedCaptureRefusesBeforeBundleOrAudit", TestPackagesExportPlanID_ChangedCaptureRefusesBeforeBundleOrAudit},
		{"TestPackagesExportPlanID_ContentOnlyChangeStillDownloadsCurrentBytes", TestPackagesExportPlanID_ContentOnlyChangeStillDownloadsCurrentBytes},
		{"TestPackagesExportPlanID_ExpiryBoundaryUsesPlanClock", TestPackagesExportPlanID_ExpiryBoundaryUsesPlanClock},
		{"TestPackagesExportPlanIDGaps_DigestMismatchWithoutExpiryIsStale", TestPackagesExportPlanIDGaps_DigestMismatchWithoutExpiryIsStale},
		{"TestPackagesExportPlanIDGaps_ExpiryWithoutDigestChangeIsStale", TestPackagesExportPlanIDGaps_ExpiryWithoutDigestChangeIsStale},
		{"TestPackagesExportPlanIDGaps_LeftOutOnlyDifferenceIsStale", TestPackagesExportPlanIDGaps_LeftOutOnlyDifferenceIsStale},
		{"TestPackagesExportPlanIDGaps_MalformedRefusesBeforeExportDiskAccess", TestPackagesExportPlanIDGaps_MalformedRefusesBeforeExportDiskAccess},
		{"TestPackagesExportPlanIDGaps_OnlyCreatingSessionMayExport", TestPackagesExportPlanIDGaps_OnlyCreatingSessionMayExport},
		{"TestPackagesExportPlanIDGaps_OwnerOnlyDifferenceIsStale", TestPackagesExportPlanIDGaps_OwnerOnlyDifferenceIsStale},
		{"TestPackagesExportPlanID_UnchangedDownloadsReviewedShapeNameAndAudit", TestPackagesExportPlanID_UnchangedDownloadsReviewedShapeNameAndAudit},
		{"TestPackagesExportPlanID_UnknownRefusesBeforeWritesOrAudit", TestPackagesExportPlanID_UnknownRefusesBeforeWritesOrAudit},
		{"TestPackagesExport_Route", TestPackagesExport_Route},
		{"TestPackagesImport_Route", TestPackagesImport_Route},
		{"TestPackagesLargeUploadStagesOnDisk", TestPackagesLargeUploadStagesOnDisk},
		{"TestPackages_ManualRecovery", TestPackages_ManualRecovery},
		{"TestPackagesPlanBindingDifferentUserCannotExportOrDownload", TestPackagesPlanBindingDifferentUserCannotExportOrDownload},
		{"TestPackagesPlanBindingNewSessionOfSameUserSharesPlan", TestPackagesPlanBindingNewSessionOfSameUserSharesPlan},
		{"TestPackagesPlanReadForeignUserMatchesUnknownAndOwnerGetsPlan", TestPackagesPlanReadForeignUserMatchesUnknownAndOwnerGetsPlan},
		{"TestPackages_ProductionSeamsAreNil", TestPackages_ProductionSeamsAreNil},
		{"TestPackagesRecoveryAuditLeftoverCap", TestPackagesRecoveryAuditLeftoverCap},
		{"TestPackages_RoutesRegisteredLocalOnly", TestPackages_RoutesRegisteredLocalOnly},
		{"TestPackages_S1aRefusals", TestPackages_S1aRefusals},
		{"TestPackagesS1b_UnknownElementsSkippedOnlyAfterUniversalChecks", TestPackagesS1b_UnknownElementsSkippedOnlyAfterUniversalChecks},
		{"TestPackages_StagingHTTP", TestPackages_StagingHTTP},
		{"TestPackages_StartupRecovery", TestPackages_StartupRecovery},
		{"TestPackages_StartupRecovery_WiredBeforeRoster", TestPackages_StartupRecovery_WiredBeforeRoster},
		{"TestPackageStagingIDs_ValidateBeforeJournalRead", TestPackageStagingIDs_ValidateBeforeJournalRead},
		{"TestPackages_TwoHomeRoundTrip", TestPackages_TwoHomeRoundTrip},
		{"TestPackageUndoAddon_AuditOperationAndOutcome", TestPackageUndoAddon_AuditOperationAndOutcome},
		{"TestPackageUndoAddon_AuditSuccessHasEmptyWarnings", TestPackageUndoAddon_AuditSuccessHasEmptyWarnings},
		{"TestPackageUndoAddon_CleanupRunningRefusesUndo", TestPackageUndoAddon_CleanupRunningRefusesUndo},
		{"TestPackageUndoAddon_DeadlineAnchoredAtCommit", TestPackageUndoAddon_DeadlineAnchoredAtCommit},
		{"TestPackageUndoAddon_GetCommittedAndExpired", TestPackageUndoAddon_GetCommittedAndExpired},
		{"TestPackageUndoAddon_GetDerivedUndoState", TestPackageUndoAddon_GetDerivedUndoState},
		{"TestPackageUndoAddon_InitialReverseWriteFailureCanRetry", TestPackageUndoAddon_InitialReverseWriteFailureCanRetry},
		{"TestPackageUndoAddon_KeepUnverifiedSucceeds", TestPackageUndoAddon_KeepUnverifiedSucceeds},
		{"TestPackageUndoAddon_KeptTargetID", TestPackageUndoAddon_KeptTargetID},
		{"TestPackageUndoAddon_LeftoversCapAndFullCount", TestPackageUndoAddon_LeftoversCapAndFullCount},
		{"TestPackageUndoAddon_ListDerivedUndoState", TestPackageUndoAddon_ListDerivedUndoState},
		{"TestPackageUndoAddon_MarksFailureDefersWithoutRemoval", TestPackageUndoAddon_MarksFailureDefersWithoutRemoval},
		{"TestPackageUndoAddon_UnverifiedLeftoversDoNotMakeIncomplete", TestPackageUndoAddon_UnverifiedLeftoversDoNotMakeIncomplete},
		{"TestPackageUndoAuditEveryOutcome", TestPackageUndoAuditEveryOutcome},
		{"TestPackageUndoAuditOffAndFailed", TestPackageUndoAuditOffAndFailed},
		{"TestPackageUndo_AuthAndCSRFNoPassword", TestPackageUndo_AuthAndCSRFNoPassword},
		{"TestPackageUndo_EditedItemIsKept", TestPackageUndo_EditedItemIsKept},
		{"TestPackageUndo_ExpiredAfterSevenDays", TestPackageUndo_ExpiredAfterSevenDays},
		{"TestPackageUndoGaps", TestPackageUndoGaps},
		{"TestPackageUndoIncompleteLeftovers_AutomaticRepairFirstAndFullCount", TestPackageUndoIncompleteLeftovers_AutomaticRepairFirstAndFullCount},
		{"TestPackageUndoIncompleteLeftovers_PersonRepairFirstAndFullCount", TestPackageUndoIncompleteLeftovers_PersonRepairFirstAndFullCount},
		{"TestPackageUndoLiveView", TestPackageUndoLiveView},
		{"TestPackageUndoObligations", TestPackageUndoObligations},
		{"TestPackageUndoRace_T1LiveUndoImmediatelyForgetsAgent", TestPackageUndoRace_T1LiveUndoImmediatelyForgetsAgent},
		{"TestPackageUndoRace_T2StartupRecoveryImmediatelyForgetsAgent", TestPackageUndoRace_T2StartupRecoveryImmediatelyForgetsAgent},
		{"TestPackageUndoRace_T3UndoEqualsNormalDelete", TestPackageUndoRace_T3UndoEqualsNormalDelete},
		{"TestPackageUndoRace_T4ReloadFailureAppearsInUndoAnswer", TestPackageUndoRace_T4ReloadFailureAppearsInUndoAnswer},
		{"TestPackageUndoRace_T5ConnectorWithoutSkillGrantIsUndone", TestPackageUndoRace_T5ConnectorWithoutSkillGrantIsUndone},
		{"TestPackageUndoRace_T5RecoveryUntouchedGrantedAgentIsUndone", TestPackageUndoRace_T5RecoveryUntouchedGrantedAgentIsUndone},
		{"TestPackageUndoRace_T5ThreeUntouchedGrantedAgentsAreUndone", TestPackageUndoRace_T5ThreeUntouchedGrantedAgentsAreUndone},
		{"TestPackageUndoRace_T6PersonChangesStillKeepAgent", TestPackageUndoRace_T6PersonChangesStillKeepAgent},
		{"TestPackageUndoRace_T6PersonGrantEditStillKeepsAgent", TestPackageUndoRace_T6PersonGrantEditStillKeepsAgent},
		{"TestPackageUndo_RemovesTheImport", TestPackageUndo_RemovesTheImport},
		{"TestPackageUndo_Serialized", TestPackageUndo_Serialized},
		{"TestPackageUndoUpdatedAt", TestPackageUndoUpdatedAt},
		{"TestPreviewPath_TokenNeverLogged", TestPreviewPath_TokenNeverLogged},
		{"TestR13Gateway_CommittingBoundaryDurability", TestR13Gateway_CommittingBoundaryDurability},
		{"TestR13Gateway_CommittingMissingKindAuditRetainsImport", TestR13Gateway_CommittingMissingKindAuditRetainsImport},
		{"TestR13Gateway_DiskExecutableListsKeepElementIdentityAndOrder", TestR13Gateway_DiskExecutableListsKeepElementIdentityAndOrder},
		{"TestR13Gateway_RealSkillImportRestoresOnlyListedExecutableModes", TestR13Gateway_RealSkillImportRestoresOnlyListedExecutableModes},
		{"TestReadStagedPackageAll", TestReadStagedPackageAll},
		{"TestRedactRequestPath_ControlCharactersCannotForgeRecords", TestRedactRequestPath_ControlCharactersCannotForgeRecords},
		{"TestRedactRequestPath_Idempotent", TestRedactRequestPath_Idempotent},
		{"TestRedactRequestPath_NeverReturnsRawOnATokenPrefix", TestRedactRequestPath_NeverReturnsRawOnATokenPrefix},
		{"TestRedactRequestPath_PrefixDriven", TestRedactRequestPath_PrefixDriven},
		{"TestRedactRequestPath_TokenPrefixTableMatchesSpec", TestRedactRequestPath_TokenPrefixTableMatchesSpec},
		{"TestRequestPathRedaction_EveryLoggingSite", TestRequestPathRedaction_EveryLoggingSite},
		{"TestRequestPathRedaction_ReporterClosureRedactsRoute", TestRequestPathRedaction_ReporterClosureRedactsRoute},
		{"TestRequestPathRedaction_SourceInventory", TestRequestPathRedaction_SourceInventory},
		{"TestRESTSkillDelete_StampsOnlyChangedAgentsUpdatedAt", TestRESTSkillDelete_StampsOnlyChangedAgentsUpdatedAt},
		{"TestStagingCancelHandler_InterleavedWithApply", TestStagingCancelHandler_InterleavedWithApply},
		{"TestStagingCancelHandler_ReadyBusyAndGone", TestStagingCancelHandler_ReadyBusyAndGone},
	}
}
