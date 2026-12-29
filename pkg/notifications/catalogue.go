package notifications

import (
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
)

// Categories (notifications spec §6, R-NC-2).
const (
	CategoryNeedsYou   = "needs_you"
	CategoryTasksPlans = "tasks_plans"
	CategorySystemWide = "system_wide"
)

// Severity values mirror the Notification.severity contract enum (§7.1).
const (
	SeverityInfo     = "info"
	SeveritySuccess  = "success"
	SeverityWarning  = "warning"
	SeverityError    = "error"
	SeverityNeedsYou = "needs_you"
)

// Kind ids (§6). The contract enum gen.NotificationKind is the only list;
// these constants name the members producers use.
const (
	TypeApprovalRequested = string(gen.NotificationKindApprovalRequested)
	TypeQuestionAsked     = string(gen.NotificationKindQuestionAsked)
	TypeGoalPaused        = string(gen.NotificationKindGoalPaused)
	TypeTaskStarted       = string(gen.NotificationKindTaskStarted)
	TypeTaskFinished      = string(gen.NotificationKindTaskFinished)
	TypeTaskFailed        = string(gen.NotificationKindTaskFailed)
	TypeScheduleFinished  = string(gen.NotificationKindScheduleFinished)
	TypeScheduleFailed    = string(gen.NotificationKindScheduleFailed)
	TypeGoalReached       = string(gen.NotificationKindGoalReached)
	TypeGoalGivenUp       = string(gen.NotificationKindGoalGivenUp)
	TypeKnowledgeDrift    = string(gen.NotificationKindKnowledgeDrift)
	// TypeStopNotice is the existing Stop outcome notice. It stays until
	// landing 2 removes it with its §11.2 chat line (D68, spec §1.6 Out).
	TypeStopNotice = string(gen.NotificationKindStopNotice)
)

// Target screens (§7.6).
const (
	ScreenChat          = "chat"
	ScreenTask          = "task"
	ScreenPlan          = "plan"
	ScreenAgent         = "agent"
	ScreenKnowledgeBase = "knowledge_base"
)

// KindInfo is one catalogue row (§6): the kind's category, default severity,
// default switches and locks, and the centre label used when a title cannot be
// shown (§15.1 masking failure).
type KindInfo struct {
	Kind          string
	Category      string
	Severity      string
	Label         string
	DefaultNotify bool
	DefaultPopup  bool
	// Locked: both switches are on and cannot be turned off (D67, D69).
	Locked bool
	// CallerSeverity: the producer supplies the severity per event (the Stop
	// notice reports a warning or an error, as it does today).
	CallerSeverity bool
}

// WorkspaceOverridable reports whether a workspace may override this kind's
// switches: Tasks & plans and Needs-you kinds only; System-wide kinds are
// global only (§9.1, R-PREF-2).
func (k KindInfo) WorkspaceOverridable() bool {
	return k.Category != CategorySystemWide
}

// landingOneCatalogue is §6 restricted to the 11 kinds landing 1 produces
// (§1.6). The other 8 contract kinds (provider, connection, resources,
// concurrency) have no producer yet: they are not listed, cannot be configured
// (400 unknown_notification_kind) and the router rejects them.
var landingOneCatalogue = []KindInfo{
	{TypeApprovalRequested, CategoryNeedsYou, SeverityNeedsYou, "Agent needs your approval", true, true, true, false},
	{TypeQuestionAsked, CategoryNeedsYou, SeverityNeedsYou, "Agent asked a question and is waiting", true, true, true, false},
	{TypeGoalPaused, CategoryNeedsYou, SeverityNeedsYou, "Goal paused — waiting for you or blocked", true, true, true, false},
	{TypeTaskStarted, CategoryTasksPlans, SeverityInfo, "Task or plan started", false, false, false, false},
	{TypeTaskFinished, CategoryTasksPlans, SeveritySuccess, "Task or plan finished", false, false, false, false},
	{TypeTaskFailed, CategoryTasksPlans, SeverityError, "Task or plan failed", true, true, false, false},
	{TypeScheduleFinished, CategoryTasksPlans, SeveritySuccess, "Scheduled task finished", true, true, false, false},
	{TypeScheduleFailed, CategoryTasksPlans, SeverityError, "Scheduled task failed", true, true, false, false},
	{TypeGoalReached, CategoryTasksPlans, SeveritySuccess, "Goal reached", false, false, false, false},
	{TypeGoalGivenUp, CategoryTasksPlans, SeverityWarning, "Goal given up", false, false, false, false},
	{TypeKnowledgeDrift, CategorySystemWide, SeverityWarning, "Knowledge base search index rebuilt after drift", true, false, false, false},
}

// stopNoticeKind keeps the Stop outcome notice working as today during
// landing 1 (Chief Architect ruling 2026-12-02 on D68; spec §1.6). It is not a
// catalogue row: it has no preference switch, is not listed by GET
// /notification-preferences and cannot be named in a PATCH (400
// unknown_notification_kind). Its switches are fixed at today's behaviour: it
// is stored and pushed, with no pop-up. System-wide is its category because it
// is neither waiting on the user nor a task or plan result, and System-wide
// kinds take no workspace override.
var stopNoticeKind = KindInfo{
	Kind: TypeStopNotice, Category: CategorySystemWide, Severity: SeverityWarning,
	Label: "Stop outcome", DefaultNotify: true, DefaultPopup: false, CallerSeverity: true,
}

// Catalogue returns the produced kinds in §6 order. The slice is a copy.
func Catalogue() []KindInfo {
	return append([]KindInfo(nil), landingOneCatalogue...)
}

// LookupKind returns the row for a kind the router accepts: the 11 catalogue
// kinds and the Stop notice. ok is false for a string outside the contract
// enum and for a contract kind landing 1 does not produce.
func LookupKind(kind string) (KindInfo, bool) {
	if kind == TypeStopNotice && gen.NotificationKind(kind).Valid() {
		return stopNoticeKind, true
	}
	return lookupConfigurable(kind)
}

// lookupConfigurable returns the catalogue row of a kind a person can
// configure in preferences: the 11 landing-1 kinds, never stop_notice.
func lookupConfigurable(kind string) (KindInfo, bool) {
	if !gen.NotificationKind(kind).Valid() {
		return KindInfo{}, false
	}
	for _, k := range landingOneCatalogue {
		if k.Kind == kind {
			return k, true
		}
	}
	return KindInfo{}, false
}

// categoryOf returns a kind's category, or "" for an unknown kind.
func categoryOf(kind string) string {
	if k, ok := LookupKind(kind); ok {
		return k.Category
	}
	return ""
}

// validSeverity reports whether s is one of the wire-enum severity values.
func validSeverity(s string) bool {
	switch s {
	case SeverityInfo, SeveritySuccess, SeverityWarning, SeverityError, SeverityNeedsYou:
		return true
	default:
		return false
	}
}
