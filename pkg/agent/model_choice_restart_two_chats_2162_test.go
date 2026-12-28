package agent

import (
	"testing"
)

func TestModelChoice2162Row19_RestartKeepsOnlyTheChatThatPickedAModel(t *testing.T) {
	choiceRestartWithReports(t, false, true)
}
