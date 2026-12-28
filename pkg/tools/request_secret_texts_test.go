package tools

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The card is the question, and a one-time code is not a secret to keep.
func TestRequestSecret_DescriptionNamesTheCards(t *testing.T) {
	require.Contains(t, (*RequestSecretTool)(nil).Description(), "with login_label if you keep several logins there. "+
		"The card is the question: raise it also if your instructions say to ask before signing in. "+
		"Not for a one-time code: that is browser_type with ask_person.")
}
