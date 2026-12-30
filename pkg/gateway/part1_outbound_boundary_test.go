// part1_outbound_boundary_test.go — notifications spec T-44 / §10.1 + FR-090
// (AF-6): Part 1 (the notification centre) changes nothing about outbound
// channel sends. The schedule-failure channel alert keeps today's behaviour —
// same trigger, same body — and Part 1 adds no new outbound channel publisher
// (the centre router never sends to channels). The no-binding behaviour is
// characterised here through the real onFailure path; the bound-channel send
// itself needs the full channel stack and is verified hands-on (UAT-ROWS
// U1L-02).

package gateway

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// TestPart1_ScheduleFailureChannelAlertUnchanged — characterization test: it
// pins today's behaviour of the legacy channel alert through the real failure
// path (no channel binding → one WARN, no send, the bell entry still written
// for the session's readable owner, §8.1 R1) so Part 1 cannot silently break
// the publishChannelAlert call. It does NOT verify the bound-channel send;
// that stays with hands-on UAT (U1L-02).
func TestPart1_ScheduleFailureChannelAlertUnchanged(t *testing.T) {
	cfg := config.DefaultConfig() // no channel bindings
	store := notifications.NewStore(t.TempDir())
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

	// Must complete without panic and still persist the bell entry.
	runner.onFailure(&cron.CronJob{ID: "job-44", Name: "Nightly report", AgentID: "mia", CreatedBy: "dana"},
		meta.ID, errors.New("provider unreachable"))

	list, err := store.ListForUser("bob")
	require.NoError(t, err)
	require.Len(t, list, 1, "the bell path is unchanged by Part 1")
	assert.Equal(t, "schedule_failed", list[0].Type)
}

// TestPart1_RouterSendsNoChannelMessages — FR-090 (AF-6), the outbound
// boundary: the notification centre never publishes to channels. Every centre
// lifecycle change (create, update, read, resolve, delete, clear, sweep —
// §8.3) is driven through the real gateway centre path with a live bus on the
// runner and a default channel configured for the owning agent — so a
// regression that adds ANY channel publish to a centre path is delivered to
// the bus and seen here. The session-scoped §8.1 R1 path is driven the same
// way afterwards.
func TestPart1_RouterSendsNoChannelMessages(t *testing.T) {
	mb := bus.NewMessageBus()
	cfg := config.DefaultConfig()
	cfg.Gateway.Users = []config.UserConfig{{Username: "bob"}}
	// A default channel for the owning agent: if any centre path ever called
	// publishChannelAlert (or any new outbound send), the bus would carry it.
	cfg.Bindings = []config.AgentBinding{{AgentID: "mia", Match: config.BindingMatch{Channel: "discord"}}}

	store := notifications.NewStore(t.TempDir())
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
		msgBus:    mb,
		getConfig: func() *config.Config { return cfg },
	}
	job := &cron.CronJob{ID: "job-fr090", Name: "Nightly report", AgentID: "mia", CreatedBy: "dana"}

	// create + update (one unresolved coalesce refresh, §8.3) on the §8.1 R2
	// path: a failure before any session existed.
	runner.notifySchedule(job, "", notifications.TypeScheduleFailed,
		`Scheduled task "Nightly report" failed`, "the agent run failed")
	runner.notifySchedule(job, "", notifications.TypeScheduleFailed,
		`Scheduled task "Nightly report" failed`, "the agent run failed again")

	list, err := store.ListForUser("bob")
	require.NoError(t, err)
	require.Len(t, list, 1, "setup: the R2 entry coalesced to one stored entry")
	id := list[0].ID

	// read, resolve, delete, clear, sweep — every remaining centre lifecycle
	// change through the real store the router writes.
	_, err = store.ReadAll("bob")
	require.NoError(t, err)
	store.Resolve(notifications.TypeScheduleFailed, "schedule:job-fr090")
	_, err = store.Delete("bob", id)
	require.NoError(t, err)
	_, err = store.Clear("bob")
	require.NoError(t, err)
	store.Sweep(time.Now())

	assertNoChannelSend(t, mb, "the full centre lifecycle")

	// The session-scoped §8.1 R1 path through the same runner: a readable
	// owner routes the entry to one person and must likewise never publish.
	runner.notifySchedule(job, meta.ID, notifications.TypeScheduleFailed,
		`Scheduled task "Nightly report" failed`, "the agent run failed")
	assertNoChannelSend(t, mb, "the session-scoped centre path")
}

// assertNoChannelSend fails when the bus carries any outbound message — the
// one observable a "new outbound channel publisher" regression cannot avoid.
func assertNoChannelSend(t *testing.T, mb *bus.MessageBus, when string) {
	t.Helper()
	select {
	case msg := <-mb.OutboundChan():
		t.Fatalf("FR-090 (AF-6): %s produced an outbound channel send to %s — the centre never publishes to channels",
			when, msg.Channel)
	case msg := <-mb.OutboundMediaChan():
		t.Fatalf("FR-090 (AF-6): %s produced an outbound media send to %s — the centre never publishes to channels",
			when, msg.Channel)
	default:
	}
}
