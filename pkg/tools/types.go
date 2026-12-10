package tools

// ExecResponse is the wire shape of the environment_setup tool's background
// dispatch/poll/read/action results (environment_setup_runner.go). The bash
// tool's background actions emit the generated BashSessionResult instead
// (DECISION-fc.md D2) — the same JSON keys plus startedAt — so this struct no
// longer produces bash bytes.
type ExecResponse struct {
	SessionID string        `json:"sessionId,omitempty"`
	Status    string        `json:"status,omitempty"`
	ExitCode  int           `json:"exitCode,omitempty"`
	Output    string        `json:"output,omitempty"`
	Error     string        `json:"error,omitempty"`
	Sessions  []SessionInfo `json:"sessions,omitempty"`
}
