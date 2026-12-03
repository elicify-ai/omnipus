// mask_failure_no_quote_test.go — brief-22 silent-failure finding SF-N2
// (RED until the seam lands): when masking fails for a task or plan title,
// §15.1's last paragraph and S-94 require the NO-QUOTE sentence, never an
// empty quoted slot.
//
// Oracle (notifications spec, frozen at 8c23aef87):
//   - §15.1, last paragraph: "When masking fails (panic, invalid UTF-8 that
//     cannot be repaired), the text is **dropped**, not shown: the no-quote
//     sentence is used and one ERROR is logged without the text."
//   - S-94: "the no-quote sentence is used, the text appears nowhere, and
//     one ERROR is logged without it."
//   - §13.6's centre titles quote the task name — `Task "{task}" started /
//     finished / failed` — and the spec's no-quote pattern (§13.2's
//     no-quote forms; "it never shows empty quotes", skill hard rule) drops
//     the quoted slot and keeps the rest: `Task finished` / `Task failed`.
//     The defect this finding names is the current failure shape:
//     notifications_producers.go::maskBeforeShortening returns "" on
//     failure and the producer interpolates it into `%q`, rendering
//     `Task "" finished`.
//
// Why the test is BLOCKED and not green: the failure edge of
// logger.MaskSecretText is reachable ONLY through a recovered panic
// (pkg/logger/mask.go::MaskSecretText — ok=false comes from the recover;
// invalid UTF-8 is repaired, the rules cannot panic on input), and no test
// hook exists to arm that failure. Per the missing-implementation
// convention this is a loud BLOCKED, never a skip. The smallest test-only
// seam is proposed in the fatal message; no production seam was added by
// the test author.
package gateway

import "testing"

func TestTaskTitleMaskingFailureUsesNoQuoteSentence_S94(t *testing.T) {
	t.Fatal("BLOCKED: no seam can make logger.MaskSecretText fail for a test — " +
		"ok=false is reachable only through a recovered panic inside the masker (pkg/logger/mask.go::MaskSecretText) " +
		"and no input deterministically panics a rule. Proposed smallest test-only seam: " +
		"a package-level `var notificationMasker = logger.MaskSecretText` in pkg/gateway/notifications_producers.go, " +
		"read by maskBeforeShortening, so this test substitutes a failing masker and asserts the §15.1/S-94 oracle: " +
		"a task_failed event whose title cannot be masked stores the no-quote sentence (`Task failed` — no empty quotes, " +
		"no dropped text anywhere in the stored entry) and logs exactly one ERROR that does not carry the text. " +
		"Required by §15.1 last paragraph + S-94; the current failure shape is `Task \"\" failed`.")
}
