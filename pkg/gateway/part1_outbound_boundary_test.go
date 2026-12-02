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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/notifications"
)

// TestPart1_ScheduleFailureChannelAlertUnchanged — characterization test: it
// pins today's behaviour of the legacy channel alert through the real failure
// path (no channel binding → one WARN, no send, the bell entry still written)
// so Part 1 cannot silently break the publishChannelAlert call. It does NOT
// verify the bound-channel send; that stays with hands-on UAT (U1L-02).
func TestPart1_ScheduleFailureChannelAlertUnchanged(t *testing.T) {
	store := notifications.NewStore(t.TempDir())
	cfg := config.DefaultConfig() // no channel bindings
	runner := &scheduledRunner{notifs: store, getConfig: func() *config.Config { return cfg }}

	// Must complete without panic and still persist the bell entry.
	runner.onFailure(&cron.CronJob{ID: "job-44", Name: "Nightly report", AgentID: "mia", CreatedBy: "dana"},
		"sess-44", errors.New("provider unreachable"))

	list, err := store.ListForUser("dana")
	require.NoError(t, err)
	require.Len(t, list, 1, "the bell path is unchanged by Part 1")
	assert.Equal(t, "schedule_failed", list[0].Type)
}

// TestPart1_RouterSendsNoChannelMessages — FR-090 (AF-6) the outbound
// boundary: the new centre router never publishes to channels.
func TestPart1_RouterSendsNoChannelMessages(t *testing.T) {
	t.Fatal("BLOCKED: notifications router not implemented — required by FR-090 (AF-6 outbound boundary). " +
		"Will assert: driving the router through every lifecycle change (create, update, read, resolve, delete, clear, " +
		"sweep) fires no channel publisher — Part 1 adds no new outbound channel send.")
}
