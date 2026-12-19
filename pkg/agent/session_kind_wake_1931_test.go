package agent

// #1931 T-10..12: exact DS-1 and DS-1b values, not copies of the routing code.
import (
	"fmt"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/require"
)

type address1931Case struct {
	row                                          int
	kind                                         session.UnifiedSessionType
	place, peer, instance, wantChannel, wantPeer string
}

func address1931Cases() []address1931Case {
	return []address1931Case{
		{1, session.SessionTypeMain, "", "", "", "webchat", ""},
		{2, session.SessionTypeMain, "main", "", "", "webchat", ""},
		{11, session.SessionTypeChat, "main", "", "", "webchat", ""},
		{12, session.SessionTypeChannel, "telegram", "peer-9", "telegram.1", "telegram", "peer-9"},
		{13, session.SessionTypeChannel, "telegram", "", "telegram", "webchat", ""},
		{14, session.SessionTypeChannel, "webchat", "peer-web", "webchat.1", "webchat", ""},
		{15, session.SessionTypeChannel, "", "peer-x", "", "webchat", ""},
		{16, session.SessionTypeMain, "telegram", "peer-9", "telegram.1", "webchat", ""},
		{19, session.SessionTypeChannel, "telegram", "peer-9", "", "telegram", "peer-9"},
	}
}

func TestWakeAddress1931_FollowsOutsideReplyRule(t *testing.T) { // T-10 rows 1,2,11..16.
	for _, tc := range address1931Cases() {
		if tc.row == 19 {
			continue
		}
		t.Run(fmt.Sprintf("DS1_%02d", tc.row), func(t *testing.T) {
			al, _ := newSteerAL(t)
			m := seed1931Meta(t, al, tc.kind, tc.place, tc.peer, tc.instance, "", time.Time{})
			rec, err := al.ensureOrdinaryRootRecord(al.GetSessionLifecycleStore(), m.ID, al.GetSessionStore())
			require.NoError(t, err)
			ts, err := al.reconstructSteeredTurn(rec, nil)
			require.NoError(t, err)
			wantPeer := tc.wantPeer
			if wantPeer == "" {
				wantPeer = m.ID
			}
			require.Equal(t, [2]string{tc.wantChannel, wantPeer}, [2]string{ts.channel, ts.chatID}, "FR-003: reconstructed wake address")
			cold, err := session.NewUnifiedStore(al.GetSessionStore().BaseDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, cold.Close()) })
			after, err := cold.GetMeta(m.ID)
			require.NoError(t, err)
			require.Equal(t, tc.place, after.Channel, "FR-013: wake must not rewrite stored channel")
		})
	}
}

func TestReportingTarget1931_FollowsOutsideReplyRule(t *testing.T) { // T-11 rows 1,2,12,13,14,16.
	for _, tc := range address1931Cases() {
		switch tc.row {
		case 1, 2, 12, 13, 14, 16:
		default:
			continue
		}
		t.Run(fmt.Sprintf("DS1_%02d", tc.row), func(t *testing.T) {
			al, _ := newSteerAL(t)
			m := seed1931Meta(t, al, tc.kind, tc.place, tc.peer, tc.instance, "", time.Time{})
			launched, err := NewSteerLauncher(al).Launch(t.Context(), steer.LaunchRequest{
				SteeringSessionID: m.ID, TargetAgentID: testDefaultAgentID, Task: "report address control",
				Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: "1931-report"},
			})
			require.NoError(t, err)
			rec, err := al.GetSessionLifecycleStore().Load(launched.SessionID)
			require.NoError(t, err)
			require.NotNil(t, rec.SteeredBy)
			wantPeer := tc.wantPeer
			if wantPeer == "" {
				wantPeer = m.ID
			}
			require.Equal(t, session.ReportingTarget{SessionID: m.ID, Channel: tc.wantChannel, ChatID: wantPeer}, rec.SteeredBy.ReportingTarget, "FR-004: child's persisted reporting target")
		})
	}
}

func TestChannelIndex1931_RebuildIndexesOnlyOutsideAddresses(t *testing.T) { // T-12.
	t.Run("membership", func(t *testing.T) {
		al, _ := newSteerAL(t)
		want := map[string]string{}
		for _, tc := range address1931Cases() {
			switch tc.row {
			case 1, 2, 12, 13, 14, 16, 19:
			default:
				continue
			}
			m := seed1931Meta(t, al, tc.kind, tc.place, tc.peer, tc.instance, fmt.Sprintf("ds1-%02d", tc.row), time.Time{})
			if tc.row == 12 {
				want["telegram.1/peer-9"] = m.ID
			}
			if tc.row == 19 {
				want["telegram/peer-9"] = m.ID
			}
		}
		al.channelSessionIdx.Clear()
		al.rebuildChannelSessionIndex()
		got := map[string]string{}
		al.channelSessionIdx.Range(func(k, v any) bool {
			key, keyOK := k.(string)
			require.True(t, keyOK, "channel index key must be a string, got %T", k)
			value, valueOK := v.(string)
			require.True(t, valueOK, "channel index session id must be a string, got %T", v)
			got[key] = value
			return true
		})
		require.Equal(t, want, got, "FR-005: full membership, no Main candidate may enter index")
	})
	old := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	newer := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	newest := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		ids    []string
		dates  []time.Time
		kinds  []session.UnifiedSessionType
		winner string
	}{
		{"collision_newest", []string{"s-old", "s-new"}, []time.Time{old, newer}, []session.UnifiedSessionType{session.SessionTypeChannel, session.SessionTypeChannel}, "s-new"},
		{"collision_equal_time", []string{"s-aaa", "s-bbb"}, []time.Time{newer, newer}, []session.UnifiedSessionType{session.SessionTypeChannel, session.SessionTypeChannel}, "s-bbb"},
		{"collision_ineligible_main", []string{"s-new", "s-main"}, []time.Time{newer, newest}, []session.UnifiedSessionType{session.SessionTypeChannel, session.SessionTypeMain}, "s-new"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			al, _ := newSteerAL(t)
			for i, id := range tc.ids {
				seed1931Meta(t, al, tc.kinds[i], "telegram", "peer-9", "telegram.1", id, tc.dates[i])
			}
			al.channelSessionIdx.Clear()
			al.rebuildChannelSessionIndex()
			got := map[string]string{}
			al.channelSessionIdx.Range(func(k, v any) bool {
				key, keyOK := k.(string)
				require.True(t, keyOK, "channel index key must be a string, got %T", k)
				value, valueOK := v.(string)
				require.True(t, valueOK, "channel index session id must be a string, got %T", v)
				got[key] = value
				return true
			})
			require.Equal(t, map[string]string{"telegram.1/peer-9": tc.winner}, got, "DS-1b exact winning session")
		})
	}
}
