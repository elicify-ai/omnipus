package images

import "net/http"

// setChatGPTHeaders adds what the ChatGPT backend expects beside the token. The
// account comes from the same read as the token (ADR D2).
func setChatGPTHeaders(h http.Header, accountID string) {
	h.Set("Originator", "codex_cli_rs")
	if accountID != "" {
		h.Set("Chatgpt-Account-Id", accountID)
	}
}

// chatGPTFailure: this backend is not documented. "usage_limit_reached" is what
// OpenAI's own Codex client reads as "plan used up".
func chatGPTFailure(status int, e errorAnswer) FailureCase {
	switch {
	case status == http.StatusUnauthorized:
		return CaseSignInEnded
	case status == http.StatusTooManyRequests && e.kind == "usage_limit_reached":
		return CasePlanUsedUp
	case status == http.StatusTooManyRequests:
		return CaseTooManyRequests
	default:
		return CaseProviderError
	}
}
