package gateway

// SettleStreamedResponse consumes only the finishing webchat turn's state,
// not whichever turn most recently used the chat address.
func (h *WSHandler) SettleStreamedResponse(channel, chatID, turnID string, noFallback bool) bool {
	if channel != "webchat" || turnID == "" {
		return false
	}
	h.mu.Lock()
	webchat := h.webchatCh
	h.mu.Unlock()
	if webchat == nil {
		return false
	}
	return webchat.consumeStreamedState(chatID, turnID, noFallback)
}
