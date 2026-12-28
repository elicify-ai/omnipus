package bus

// StreamedResponseSettler consumes the identified turn's delivered outcome.
// Without a fallback send, it can also forget that turn's unsent identity.
// This is internal bookkeeping, not a gateway wire message or another send.
type StreamedResponseSettler interface {
	SettleStreamedResponse(channel, chatID, turnID string, noFallback bool) bool
}

func (mb *MessageBus) SettleStreamedResponse(channel, chatID, turnID string, noFallback bool) bool {
	if turnID == "" {
		return false
	}
	delegate := mb.streamDelegate.Load()
	if delegate == nil {
		return false
	}
	settler, ok := (*delegate).(StreamedResponseSettler)
	return ok && settler.SettleStreamedResponse(channel, chatID, turnID, noFallback)
}
