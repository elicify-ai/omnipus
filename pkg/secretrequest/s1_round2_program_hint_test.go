package secretrequest_test

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/stretchr/testify/require"
)

// Oracle: #1960 RED round 2, C / Mac F-4. A program token must be
// requested with program=<id>, not as a private variable. Display names
// remain invalid recipients, but their refusal must identify the usable id.
func s1Round2AcmeRecipientConfig(id string) *config.Config {
	cfg := config.DefaultConfig()
	cfg.Programs.Entries = []config.ProgramEntryConfig{{
		ID: id, Kind: "custom", DisplayName: "Acme",
		ProgramWords: []string{"acme"}, TokenVariables: []string{"ACME_TOKEN"},
	}}
	cfg.Agents.List = []config.AgentConfig{{ID: "dev", Name: "Dev", Programs: []string{id}}}
	return cfg
}

func TestS1Round2ProgramTokenConflictNamesUsableCall(t *testing.T) {
	for _, id := range []string{"acme", "acme-production"} {
		t.Run(id, func(t *testing.T) {
			cfg := s1Round2AcmeRecipientConfig(id)
			_, _, _, err := secretrequest.ResolveRecipient(cfg, secretrequest.Input{
				Purpose: "connect Acme", Variable: "ACME_TOKEN", AgentID: "dev", WorkspaceID: "sales",
			})
			var conflict *programs.ValidationError
			require.ErrorAs(t, err, &conflict, "C-A: the enabled program still owns its token variable")
			require.True(t, conflict.Conflict, "C-A: this is a program/private-variable conflict")
			require.Contains(t, err.Error(), "ACME_TOKEN")
			require.Contains(t, err.Error(), "program="+id,
				"C-A: give the usable request_secret call with the stored id, not just switch-off advice")
			require.NotContains(t, err.Error(), "program=Acme", "the display name is not the recipient id")
		})
	}
}

func TestS1Round2ProgramDisplayNameRefusalHintsID(t *testing.T) {
	for _, id := range []string{"acme", "acme-production"} {
		t.Run(id, func(t *testing.T) {
			cfg := s1Round2AcmeRecipientConfig(id)
			// Positive control: the exact ID selects the real program recipient.
			recipients, _, display, err := secretrequest.ResolveRecipient(cfg, secretrequest.Input{Program: id})
			require.NoError(t, err)
			require.Len(t, recipients, 1)
			require.Equal(t, "program", recipients[0].Kind)
			require.NotNil(t, display.ProgramId)
			require.Equal(t, id, *display.ProgramId)

			for _, name := range []string{"Acme", "aCmE"} {
				t.Run(name, func(t *testing.T) {
					_, _, _, err := secretrequest.ResolveRecipient(cfg, secretrequest.Input{Program: name})
					require.Error(t, err, "C-B: ID-hint choice does not add display-name matching")
					require.Contains(t, err.Error(), id,
						"C-B: a unique display-name refusal must reveal the actual program id")
				})
			}
		})
	}
}
