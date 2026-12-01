package tools

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Oracle: #1960 RED round 2, C / Mac F-4: tell agents explicitly that a
// program's token variable is requested with program=<id>, not variable=.
// This reads the metadata sent to the model, not the Go source text.
func TestS1Round2RequestSecretDescriptionExplainsProgramTokenVariables(t *testing.T) {
	description := NewRequestSecretTool(nil, nil).Description()
	require.Contains(t, description, "program=<id>", "C: document the actual recipient argument with a program ID")
	require.Regexp(t, `(?i)token variables?`, description, "C: explain which recipient to use for a program's token variable")
}
