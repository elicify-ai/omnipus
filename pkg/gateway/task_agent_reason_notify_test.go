package gateway

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

const neutralCause = "This run did not finish."

// agentReasonEntry sends one failed task through the real producer and returns
// the text of the stored entry.
func agentReasonEntry(t *testing.T, kind generated.NotificationKind, reason string) string {
	t.Helper()
	f := s2NewFixture(t, string(kind))
	taskNotifier(f.store, f.al, func() *config.Config { return f.cfg })(agent.TaskNotificationEvent{
		Kind: kind, TaskID: "t-1", TaskTitle: "Read account", WorkspaceID: "ws-1", AgentID: "mia",
		Cause: neutralCause, AgentReason: reason,
	})
	key := "task:t-1"
	if kind == generated.NotificationKindScheduleFailed {
		key = "schedule:t-1"
	}
	return s2AssertEntryAndFrame(t, f, string(kind), key, s2Secret, false).Body
}

func TestTaskNotice_AgentReason(t *testing.T) {
	// The secret starts at character 151 and would be cut at 160.
	acrossTheCut := strings.Repeat("abcde ", 25) + s2Secret + " and more words after it"
	for _, kind := range []generated.NotificationKind{
		generated.NotificationKindTaskFailed, generated.NotificationKindScheduleFailed,
	} {
		t.Run(string(kind), func(t *testing.T) {
			require.Equal(t, `"the login is not approved. Tick it."`,
				agentReasonEntry(t, kind, "  the login is\n\tnot approved.\r\nTick it. "), "one line, in quotation marks")
			exact := strings.Repeat("ab ", 53) + "c"
			require.Len(t, exact, 160)
			require.Equal(t, `"`+exact+`"`, agentReasonEntry(t, kind, exact), "160 characters stay whole")

			long := agentReasonEntry(t, kind, exact+"d")
			require.Len(t, []rune(long), 162, "160 characters and the quotation marks")
			require.True(t, strings.HasSuffix(long, `…"`), long)

			cut := agentReasonEntry(t, kind, acrossTheCut)
			require.LessOrEqual(t, len([]rune(cut)), 162)
			require.True(t, strings.HasPrefix(cut, `"abcde abcde`), cut)

			require.Equal(t, neutralCause, agentReasonEntry(t, kind, ""), "no reason")
			require.Equal(t, neutralCause, agentReasonEntry(t, kind, " \n "), "a blank reason")
		})
	}
}

func TestTaskNotice_AgentReasonThatCannotBeMaskedIsNotShown(t *testing.T) {
	original := notificationMasker
	t.Cleanup(func() { notificationMasker = original })
	notificationMasker = func(text string) (string, *logger.MaskError) {
		if strings.Contains(text, "unmaskable") {
			return "", &logger.MaskError{PanicType: "x", Stack: "y"}
		}
		return original(text)
	}
	require.Equal(t, neutralCause,
		agentReasonEntry(t, generated.NotificationKindTaskFailed, "unmaskable words"))
}
