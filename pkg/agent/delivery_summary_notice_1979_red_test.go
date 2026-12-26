package agent

// The parent's summary of a helper's error message (#1979): a non-fatal one,
// such as the notice of what happened to an isolated copy (spec
// delegation-isolated-workspace-spec.md FR-038, its own parent notice), reads
// as a notice; a fatal one reads as an error.

import (
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
)

func TestDeliverySummaryNamesNoticeAndError(t *testing.T) {
	cases := []struct {
		name  string
		fatal bool
		text  string
		want  string
	}{
		{
			name:  "a non-fatal message is a notice",
			fatal: false,
			text:  "Its isolated copy stays at folder /tmp/copy.",
			want:  "A delegated session sent a notice: Its isolated copy stays at folder /tmp/copy.",
		},
		{
			name:  "a fatal message is an error",
			fatal: true,
			text:  "the run failed",
			want:  "A delegated session reported an error: the run failed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var msg generated.SessionMessage
			if err := msg.FromSessionMessageError(generated.SessionMessageError{
				MessageId:      "summary-1979",
				SessionId:      "helper-1979",
				CreatedAt:      time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC),
				Depth:          1,
				SenderIdentity: "helper",
				Direction:      generated.SessionMessageErrorDirectionChildToParent,
				Fatal:          tc.fatal,
				Text:           tc.text,
			}); err != nil {
				t.Fatalf("setup: build the message: %v", err)
			}
			if got := deliverySummary(msg); got != tc.want {
				t.Errorf("deliverySummary =\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}
