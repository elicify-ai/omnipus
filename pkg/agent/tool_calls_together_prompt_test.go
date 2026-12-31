package agent

import (
	"strings"
	"testing"
)

func TestToolCallsTogether_Guidance(t *testing.T) {
	prompt := NewContextBuilder(t.TempDir()).getWorkspaceAndRules()
	_, rest, found := strings.Cut(prompt, "### Working style\n")
	if !found {
		t.Fatal("native agent prompt is missing the Working style section")
	}
	style, _, _ := strings.Cut(rest, "\n### ")
	want := "not announcements for every routine tool call. " +
		"Send independent tool calls in one answer. " +
		"Use run_in_background for long commands."
	if !strings.Contains(strings.Join(strings.Fields(style), " "), want) {
		t.Errorf("Working style must include the tool-call and background guidance after the progress-update rule; got:\n%s", style)
	}
}
