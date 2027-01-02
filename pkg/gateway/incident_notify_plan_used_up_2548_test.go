package gateway

// incident_notify_plan_used_up_2548_test.go — RED tests for issue #2548
// requirement (8) + Addition 1 (2 January 2027, 11:26Z):
//   - A used-up plan (HTTP 429 and mid-stream Status 0) opens the
//     TypeProviderQuotaExhausted ("balance or quota exhausted") notification,
//     NOT TypeProviderRateLimited ("is limiting requests").
//   - Both a used-up plan and missing credit share the exact title
//     "<provider>: balance or quota exhausted", with the provider's sentence
//     below it.
//   - Plain rate_limited 429 still opens TypeProviderRateLimited.
//
// Oracles: issue #2548, Chief Architect ruling (2 January 2027, 11:11Z),
// Addition 1 (2 January 2027, 11:26Z), and catalog display names.

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/notifications"
)

const (
	plan2548ZAISays     = "Usage limit reached for 5 hour. Your limit will reset at 2027-01-02 19:39:45"
	plan2548MiniMaxSays = "Token Plan usage limit reached: Upgrade your Token Plan or purchase Credits for more usage. (2056)"
)

type plan2548NotifEmitter struct {
	got []agent.NotificationPayload
}

func (e *plan2548NotifEmitter) EmitNotification(p agent.NotificationPayload) {
	e.got = append(e.got, p)
}

func plan2548NotifCfg() *config.Config {
	return &config.Config{
		Gateway: config.GatewayConfig{
			Users: []config.UserConfig{{Username: "dana"}},
		},
	}
}

func TestPlanUsedUp_2548_IncidentNotification_TitleAndBody(t *testing.T) {
	cases := []struct {
		name      string
		attempt   notifications.ProviderAttempt
		wantType  string
		wantTitle string
		wantBody  string
	}{
		{
			name: "Z.AI plan_used_up HTTP 429 opens balance or quota exhausted",
			attempt: notifications.ProviderAttempt{
				ProviderID:   "zai",
				Code:         "plan_used_up",
				Status:       429,
				Class:        "api",
				ChatID:       "chat-1",
				ProviderSays: plan2548ZAISays,
			},
			wantType:  notifications.TypeProviderQuotaExhausted,
			wantTitle: "Z.AI: balance or quota exhausted",
			wantBody:  `"` + plan2548ZAISays + `"`,
		},
		{
			name: "MiniMax real answer plan_used_up HTTP 429 opens balance or quota exhausted",
			attempt: notifications.ProviderAttempt{
				ProviderID:   "minimax-coding-plan",
				Code:         "plan_used_up",
				Status:       429,
				Class:        "api",
				ChatID:       "chat-1",
				ProviderSays: plan2548MiniMaxSays,
			},
			wantType:  notifications.TypeProviderQuotaExhausted,
			wantTitle: "MiniMax Token Plan (minimax.io): balance or quota exhausted",
			wantBody:  `"` + plan2548MiniMaxSays + `"`,
		},
		{
			name: "mid-stream plan_used_up Status 0 opens balance or quota exhausted",
			attempt: notifications.ProviderAttempt{
				ProviderID:   "zai",
				Code:         "plan_used_up",
				Status:       0,
				Class:        "api",
				ChatID:       "chat-1",
				ProviderSays: plan2548ZAISays,
			},
			wantType:  notifications.TypeProviderQuotaExhausted,
			wantTitle: "Z.AI: balance or quota exhausted",
			wantBody:  `"` + plan2548ZAISays + `"`,
		},
		{
			name: "missing credit quota_billing HTTP 402 uses same title with provider sentence",
			attempt: notifications.ProviderAttempt{
				ProviderID:   "openrouter",
				Code:         "quota_billing",
				Status:       402,
				Class:        "api",
				ChatID:       "chat-1",
				ProviderSays: "Your account has insufficient credits",
			},
			wantType:  notifications.TypeProviderQuotaExhausted,
			wantTitle: "OpenRouter: balance or quota exhausted",
			wantBody:  `"Your account has insufficient credits"`,
		},
		{
			name: "control plain rate_limited HTTP 429 still opens rate limited",
			attempt: notifications.ProviderAttempt{
				ProviderID:   "openrouter",
				Code:         "rate_limited",
				Status:       429,
				Class:        "api",
				ChatID:       "chat-1",
				ProviderSays: "Too many requests",
			},
			wantType:  notifications.TypeProviderRateLimited,
			wantTitle: "OpenRouter is limiting requests",
			wantBody:  "1 chat waiting",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := t.TempDir()
			store := notifications.NewStore(filepath.Join(data, "notifications"))
			em := &plan2548NotifEmitter{}
			n := newIncidentNotifier(store, em, plan2548NotifCfg, data, newIncidentTracker())

			n.handleAttempt(tc.attempt)

			items, err := store.ListForUser("dana")
			require.NoError(t, err)
			require.Len(t, items, 1, "expected exactly 1 notification entry")
			require.Equal(t, tc.wantType, items[0].Type, "notification type mismatch")
			require.Equal(t, tc.wantTitle, items[0].Title, "notification title mismatch")
			require.Equal(t, tc.wantBody, items[0].Body, "notification body mismatch")
			require.NotContains(t, items[0].Title, "account out of credit")
			require.Len(t, em.got, 1, "expected 1 emitted notification payload")
			require.Equal(t, tc.wantType, em.got[0].NotificationType)
			require.Equal(t, tc.wantTitle, em.got[0].Title)
			require.Equal(t, tc.wantBody, em.got[0].Body)
		})
	}
}

func TestPlanUsedUp_2548_IncidentText_SharedQuotaTitle(t *testing.T) {
	for _, tc := range []struct {
		name      string
		action    notifications.IncidentAction
		wantTitle string
		wantBody  string
	}{
		{
			name: "used-up plan Z.AI",
			action: notifications.IncidentAction{
				Kind:     notifications.TypeProviderQuotaExhausted,
				Provider: "Z.AI",
				Says:     plan2548ZAISays,
			},
			wantTitle: "Z.AI: balance or quota exhausted",
			wantBody:  `"` + plan2548ZAISays + `"`,
		},
		{
			name: "missing credit OpenRouter",
			action: notifications.IncidentAction{
				Kind:     notifications.TypeProviderQuotaExhausted,
				Provider: "OpenRouter",
				Says:     "Insufficient credits",
			},
			wantTitle: "OpenRouter: balance or quota exhausted",
			wantBody:  `"Insufficient credits"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			title, body := incidentText(tc.action)
			require.Equal(t, tc.wantTitle, title)
			require.Equal(t, tc.wantBody, body)
		})
	}
}
