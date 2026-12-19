package agent

// NotificationCauseSentence is the neutral cause sentence a notification body
// carries for a failed run (notifications spec §13.6, §15.4): the plain
// catalogue message for err's typed code, never err's own text. It is the same
// translation task surfaces show (turnErrorUserText), so a centre entry and the
// task it points at say the same thing. A nil err has no cause sentence.
func NotificationCauseSentence(err error) string {
	if err == nil {
		return ""
	}
	return turnErrorUserText(err)
}
