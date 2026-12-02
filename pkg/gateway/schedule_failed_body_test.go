// schedule_failed_body_test.go — notifications spec T-30 / §13.6 + S-01 +
// §15.1: a schedule failure's centre entry never carries raw error text, and
// secrets registered on the config (RegisterSensitiveValues — replace-not-
// append: the complete current set) are masked in the body. The title is the
// neutral `Scheduled task "<name>" failed` (§13.6; the founder's agreed
// wording baseline). The raw error still goes to the gateway log (unchanged,
// landing 2 audits that surface) and to the channel alert (AF-6 boundary,
// pinned by part1_outbound_boundary_test.go). RED today: onFailure stores the
// raw runErr.Error() verbatim and titles `Schedule "<name>" failed`.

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

func TestScheduleFailureEntry_MasksRegisteredSecrets(t *testing.T) {
	store := notifications.NewStore(t.TempDir())
	cfg := config.DefaultConfig()
	cfg.Gateway.Users = []config.UserConfig{{Username: "dana"}}
	const secret = "sk-test-abc12345xyz"
	// §15.1 / ADR-004 boot order: registered values are the mask set.
	cfg.RegisterSensitiveValues([]string{secret})

	runner := &scheduledRunner{notifs: store, getConfig: func() *config.Config { return cfg }}
	runner.onFailure(&cron.CronJob{ID: "job-9", Name: "Nightly report", AgentID: "mia", CreatedBy: "dana"},
		"sess-9", errors.New("provider call failed: auth rejected for key "+secret+" (ECONNRESET)"))

	list, err := store.ListForUser("dana")
	require.NoError(t, err)
	require.Len(t, list, 1, "the failure must still reach the bell — masking never drops the entry")
	entry := list[0]
	assert.NotContains(t, entry.Body, secret,
		"§15.1: a registered secret never appears in a centre body")
	assert.NotContains(t, entry.Body, "ECONNRESET",
		"§13.6/S-01: no raw provider error text in the body")
	assert.Equal(t, `Scheduled task "Nightly report" failed`, entry.Title,
		"§13.6: the neutral failure title, got %q", entry.Title)
}
