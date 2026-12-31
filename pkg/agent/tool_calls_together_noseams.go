//go:build !s1seams

package agent

type toolCallsTestMode struct{}

func (*AgentLoop) forceSerialToolCalls() bool { return false }
