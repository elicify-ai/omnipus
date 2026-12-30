// schedule_failed_body_test.go — notifications spec T-30 / §13.6 + S-01 +
// §15.1: a schedule failure's centre entry never carries raw error text, and
// secrets registered on the config (RegisterSensitiveValues — replace-not-
// append: the complete current set) are masked in the body. The title is the
// neutral `Scheduled task "<name>" failed` (§13.6; the founder's agreed
// wording baseline). The raw error still goes to the gateway log (unchanged,
// landing 2 audits that surface) and to the channel alert (AF-6 boundary,
// pinned by part1_outbound_boundary_test.go).
//
// The failure reaches the bell through §8.1 R1: the runner stamps the
// schedule's creator as the session's owner (stampScheduledSessionOwner), so
// the failure's session has a READABLE owner and the entry is stored for that
// owner only — never for the creator via CreatedBy (FR-005a: attribution is
// not a recipient). A fixture with no session store stores nothing at all,
// which is why the mask asserts must run against a real owned session.
//
// The direct router case is the mutation-sensitive half. On the real onFailure
// path the body is agent.NotificationCauseSentence(runErr), which for an
// untyped error is a neutral catalogue sentence that never carries the raw
// text — so a masking regression there would be invisible in the stored body.
// §15.1 masks at the router boundary for EVERY event, so the second phase
// drives Store.Notify with the secret embedded in the event body itself and
// pins the masked result.

package gateway

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/session"
)

func TestScheduleFailureEntry_MasksRegisteredSecrets(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Gateway.Users = []config.UserConfig{{Username: "bob"}, {Username: "dana"}}
	const secret = "sk-test-abc12345xyz"
	// §15.1 / ADR-004 boot order: registered values are the mask set.
	cfg.RegisterSensitiveValues([]string{secret})

	store := notifications.NewStore(t.TempDir())
	// A real session store whose chat session is owned by bob: §8.1 R1 (owner
	// set and readable) decides the recipient — bob, never dana.
	sessions, err := session.NewUnifiedStore(t.TempDir())
	require.NoError(t, err)
	closeStoreAtCleanup(t, sessions)
	meta, err := sessions.NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	owner := "bob"
	require.NoError(t, sessions.SetMeta(meta.ID, session.MetaPatch{Owner: &owner}))

	runner := &scheduledRunner{
		exec:      &fakeExecutor{store: sessions, cfg: cfg},
		notifs:    store,
		getConfig: func() *config.Config { return cfg },
	}
	runner.onFailure(&cron.CronJob{ID: "job-9", Name: "Nightly report", AgentID: "mia", CreatedBy: "dana"},
		meta.ID, errors.New("provider call failed: auth rejected for key "+secret+" (ECONNRESET)"))

	// §8.1 R1 with a readable owner: the entry is stored for the owner only.
	list, err := store.ListForUser("bob")
	require.NoError(t, err)
	require.Len(t, list, 1,
		"the failure must still reach the bell for the session's owner — masking never drops the entry")
	entry := list[0]
	assert.NotContains(t, entry.Body, secret,
		"§15.1: a registered secret never appears in a centre body")
	assert.NotContains(t, entry.Body, "ECONNRESET",
		"§13.6/S-01: no raw provider error text in the body")
	assert.Equal(t, `Scheduled task "Nightly report" failed`, entry.Title,
		"§13.6: the neutral failure title, got %q", entry.Title)

	// FR-005a: the schedule's creator is attribution, never a recipient —
	// dana's centre stays empty on this path.
	danas, err := store.ListForUser("dana")
	require.NoError(t, err)
	assert.Empty(t, danas,
		"§8.1/FR-005a: CreatedBy is never a recipient of the session-scoped entry")

	// §15.1 mask boundary, the mutation-sensitive half: the cause sentence
	// never passes raw text for an untyped error, so the mask contract is
	// pinned on an event whose input body carries the secret. Whatever a
	// producer puts in an event body, the stored entry must not carry the
	// registered value.
	deliveries := store.Notify(notifications.Event{
		Kind:     notifications.TypeTaskFailed,
		Title:    `Task "import" failed`,
		Body:     "retry exhausted for token " + secret + " while importing ws-1",
		Target:   notifications.Target{Screen: notifications.ScreenTask, WorkspaceID: "ws-1", TaskID: "t-30"},
		Audience: notifications.Audience{Scope: notifications.AudienceEveryone, Accounts: []string{"bob"}},
	})
	require.NotEmpty(t, deliveries, "setup: task_failed ships notify on (§6), so the event stores")
	masked, err := store.ListForUser("bob")
	require.NoError(t, err)
	require.Len(t, masked, 2, "setup: the direct event stored beside the schedule failure")
	assert.NotContains(t, masked[0].Body, secret,
		"§15.1: the router masks a registered secret out of every event body before it is stored")
	assert.Contains(t, masked[0].Body, "[redacted]",
		"§15.1: the masked body shows the redaction marker")
}
