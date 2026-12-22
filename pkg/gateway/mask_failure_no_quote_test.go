// mask_failure_no_quote_test.go — brief-22/23 silent-failure finding SF-N2,
// armed against the test-only seam the developer added (1583629aa): when
// masking fails for a task title, §15.1's last paragraph and S-94 require
// the NO-QUOTE sentence, never an empty quoted slot.
//
// Oracle (notifications spec, frozen at 8c23aef87):
//   - §15.1, last paragraph: "When masking fails (panic, invalid UTF-8 that
//     cannot be repaired), the text is **dropped**, not shown: the no-quote
//     sentence is used and one ERROR is logged without the text."
//   - S-94: "the no-quote sentence is used, the text appears nowhere, and
//     one ERROR is logged without it."
//   - §13.6's centre titles quote the task name — `Task "{task}" finished /
//     failed` — and the spec's no-quote pattern drops the quoted slot and
//     keeps the rest: `Task failed` (and `Scheduled task failed` for the
//     schedule producer, which shares this seam and this helper). The
//     defect this finding names was `Task "" failed` on the pre-fix
//     producers.
//
// The seam: notificationMasker (notifications_producers.go) is the masker
// maskBeforeShortening calls — always logger.MaskSecretTextOrFailure in
// production, a variable only so this test can arm the failure. The armed
// stub returns the same shape a real masking panic produces
// (*logger.MaskError with panic type and stack, never the text).
package gateway

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/plan"
)

// errorBuffer is a mutex-protected sink for the armed window's ERROR logs.
type errorBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *errorBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *errorBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestTaskTitleMaskingFailureUsesNoQuoteSentence_S94(t *testing.T) {
	_, store, _ := newNotificationsRESTAPI(t)
	cfg := producersConfig()
	notify := taskNotifier(store, nil, func() *config.Config { return cfg })
	producersEnable(t, store, "dana", "task_failed")
	producersEnable(t, store, "bob", "task_failed")

	// Arm the seam: masking fails the way a real panic inside a rule does —
	// a *logger.MaskError carrying the panic type and stack, never the text.
	original := notificationMasker
	notificationMasker = func(string) (string, *logger.MaskError) {
		return "", &logger.MaskError{PanicType: "x", Stack: "y"}
	}
	t.Cleanup(func() { notificationMasker = original })

	// The armed window captures ERROR-level records (maskBeforeShortening's
	// slog.Error); restored immediately after the call so the counted
	// window holds only the notify itself. Brief-24 nit: the swap is also
	// restored in t.Cleanup — like the masker above — so a panic mid-test
	// cannot leave the default logger swapped for the rest of the run.
	var errLog errorBuffer
	prevSlog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&errLog, &slog.HandlerOptions{Level: slog.LevelError})))
	t.Cleanup(func() { slog.SetDefault(prevSlog) })

	const taskTitle = "Nightly ingest sk-proj-review1340SECRET"
	notify(agent.TaskNotificationEvent{
		Kind: generated.NotificationKindTaskFailed, TaskID: "t-mask", TaskTitle: taskTitle,
		WorkspaceID: "ws-1", AgentID: "mia", Cause: "the model refused",
	})
	slog.SetDefault(prevSlog)

	// §15.1/S-94: the entry is still stored — the failure drops the TEXT,
	// not the notification — with the no-quote title, the text nowhere.
	entries := producersEntryFor(t, store, "dana")
	require.Len(t, entries, 1, "§15.1: the failed masking drops the title text, not the entry")
	entry := entries[0]
	assert.Equal(t, "Task failed", entry.Title,
		"§15.1 last paragraph: the no-quote sentence replaces the dropped title — never `Task %q failed` with an empty slot")
	assert.NotContains(t, entry.Title, "sk-proj", "the unmasked text appears nowhere in the title")
	assert.NotContains(t, entry.Title, "Nightly ingest", "the dropped text appears nowhere in the title")
	assert.NotContains(t, entry.Body, "Nightly ingest", "the dropped text appears nowhere in the body")
	assert.NotContains(t, entry.Title, `""`, "no empty quotes anywhere in the title")
	for _, user := range []string{"dana", "bob"} {
		for _, e := range producersEntryFor(t, store, user) {
			assert.NotContains(t, e.Title, "Nightly ingest", "the text reaches no recipient (%s)", user)
		}
	}

	// S-94: exactly ONE ERROR for the failure, and it carries no text —
	// the masker's own ERROR names kind, id, panic_type and stack only.
	captured := errLog.String()
	require.Equal(t, 1, strings.Count(captured, "could not be masked"),
		"§15.1: exactly one ERROR for the failed masking, log:\n%s", captured)
	assert.Contains(t, captured, "panic_type=x", "the ERROR names why masking failed")
	assert.Contains(t, captured, "id=t-mask", "§15.1: the ERROR names the task the text belonged to (brief-24 G2)")
	assert.Contains(t, captured, "kind=task_failed", "§15.1: the ERROR names the entry kind (brief-24 G2)")
	assert.NotContains(t, captured, "Nightly ingest", "the ERROR carries no text")
	assert.NotContains(t, captured, "sk-proj", "the ERROR carries no secret fragment")
}

// TestPlanTitleMaskingFailureUsesNoQuoteSentence_S94 — brief-24 G2: the plan
// producer (planStateNotifier) shares the seam and quotedTitle with the task
// producer, so a masking failure on a plan title takes the same no-quote
// sentence (§15.1, last paragraph): `Task failed`, never `Task "" failed`.
// A plan entry carries a title only — there is no body to leak.
func TestPlanTitleMaskingFailureUsesNoQuoteSentence_S94(t *testing.T) {
	_, store, _ := newNotificationsRESTAPI(t)
	cfg := producersConfig()
	notify := planStateNotifier(store, nil, func() *config.Config { return cfg })
	producersEnable(t, store, "dana", "task_failed")
	producersEnable(t, store, "bob", "task_failed")

	original := notificationMasker
	notificationMasker = func(string) (string, *logger.MaskError) {
		return "", &logger.MaskError{PanicType: "x", Stack: "y"}
	}
	t.Cleanup(func() { notificationMasker = original })

	var errLog errorBuffer
	prevSlog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&errLog, &slog.HandlerOptions{Level: slog.LevelError})))
	t.Cleanup(func() { slog.SetDefault(prevSlog) })

	const planTitle = "Migrate billing sk-proj-plan1340SECRET"
	notify(&plan.Plan{
		ID:           "plan-mask",
		WorkspaceID:  "ws-1",
		Title:        planTitle,
		State:        plan.StateFailed,
		FailedReason: plan.FailedReasonJudgeRoundsExhausted,
		OwnerAgentID: "mia",
	}, plan.StateFailed, "")
	slog.SetDefault(prevSlog)

	entries := producersEntryFor(t, store, "dana")
	require.Len(t, entries, 1, "§15.1: the failed masking drops the title text, not the entry")
	entry := entries[0]
	assert.Equal(t, "Task failed", entry.Title,
		"§15.1 last paragraph: the plan producer's no-quote sentence replaces the dropped title — never `Task %q failed` with an empty slot")
	assert.NotContains(t, entry.Title, `""`, "no empty quotes anywhere in the plan title")
	assert.NotContains(t, entry.Title, "sk-proj", "the unmasked text appears nowhere")
	assert.NotContains(t, entry.Title, "Migrate billing", "the dropped text appears nowhere")
	for _, user := range []string{"dana", "bob"} {
		for _, e := range producersEntryFor(t, store, user) {
			assert.NotContains(t, e.Title, "Migrate billing", "the text reaches no recipient (%s)", user)
		}
	}

	// §15.1: one ERROR, naming the plan's kind and id, no text.
	captured := errLog.String()
	require.Equal(t, 1, strings.Count(captured, "could not be masked"),
		"§15.1: exactly one ERROR for the failed masking, log:\n%s", captured)
	assert.Contains(t, captured, "id=plan-mask", "§15.1: the ERROR names the plan the text belonged to")
	assert.Contains(t, captured, "kind=task_failed", "§15.1: the ERROR names the entry kind")
	assert.NotContains(t, captured, "Migrate billing", "the ERROR carries no text")
	assert.NotContains(t, captured, "sk-proj", "the ERROR carries no secret fragment")
}
